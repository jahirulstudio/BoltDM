package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Parallel range segments for the direct fallback (item 34): when the
// server honors Range and the file is large, download 8 segments at
// once instead of one slow connection. Segments live in separate
// files so pause/resume never has to reason about holes; they merge
// into the final file at the end. Any doubt falls back to the plain
// single stream.

const (
	parallelMinSize  = 8 << 20 // 8 MB
	parallelSegments = 8
)

type segMeta struct {
	Total   int64 `json:"total"`
	SegSize int64 `json:"segSize"`
	Count   int   `json:"count"`
}

func segMetaPath(path string) string { return path + ".jdm-segs" }
func segPath(path string, i int) string {
	return fmt.Sprintf("%s.seg%d", path, i)
}

func (m *segMeta) segRange(i int) (start, end int64) {
	start = int64(i) * m.SegSize
	end = start + m.SegSize - 1
	if end >= m.Total {
		end = m.Total - 1
	}
	return start, end
}

func directRequest(ctx context.Context, job *directJob, rangeHeader string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, job.URL, nil)
	if err != nil {
		return nil, err
	}
	for _, h := range job.Headers {
		if k, v, ok := strings.Cut(h, ":"); ok {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", defaultBrowserUA)
	}
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	return directHTTPClient().Do(req)
}

// tryParallelDirect takes over the download when parallel segments
// apply. Returns false when the caller should run the single stream.
func tryParallelDirect(ctx context.Context, job *directJob, path string) (bool, string) {
	var meta *segMeta
	if data, err := os.ReadFile(segMetaPath(path)); err == nil {
		var m segMeta
		if json.Unmarshal(data, &m) == nil && m.Total > 0 && m.Count > 0 {
			meta = &m
		}
	}
	if meta == nil {
		// Existing single-stream partial: keep resuming it as-is.
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			return false, ""
		}
		resp, err := directRequest(ctx, job, "bytes=0-0")
		if err != nil {
			return false, ""
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent {
			return false, ""
		}
		var start, end, total int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); err != nil || total < parallelMinSize {
			return false, ""
		}
		meta = &segMeta{
			Total:   total,
			Count:   parallelSegments,
			SegSize: (total + parallelSegments - 1) / parallelSegments,
		}
		ensureDir(job.Dir)
		data, _ := json.Marshal(meta)
		if err := os.WriteFile(segMetaPath(path), data, 0o644); err != nil {
			return false, ""
		}
		_ = os.WriteFile(path+".jdm-part", []byte(job.URL), 0o644)
		log.Printf("direct fallback d-%s: parallel %d segments, %d bytes", job.ID, meta.Count, meta.Total)
	}
	return true, runParallelSegments(ctx, job, path, meta)
}

func runParallelSegments(ctx context.Context, job *directJob, path string, meta *segMeta) string {
	ensureDir(job.Dir)
	var downloaded int64
	for i := 0; i < meta.Count; i++ {
		if st, err := os.Stat(segPath(path, i)); err == nil {
			downloaded += st.Size()
		}
	}
	directMu.Lock()
	job.Downloaded = downloaded
	job.Total = meta.Total
	job.lastBytes = downloaded
	job.lastTime = time.Now()
	directMu.Unlock()
	saveDirectJobs()

	// Speed ticker, same cadence as the single stream.
	stopTicker := make(chan struct{})
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		lastSave := time.Now()
		for {
			select {
			case <-stopTicker:
				return
			case now := <-t.C:
				directMu.Lock()
				if elapsed := now.Sub(job.lastTime).Seconds(); elapsed >= 0.5 {
					job.Speed = int64(float64(job.Downloaded-job.lastBytes) / elapsed)
					job.lastBytes = job.Downloaded
					job.lastTime = now
				}
				directMu.Unlock()
				if time.Since(lastSave) > 5*time.Second {
					lastSave = now
					saveDirectJobs()
				}
			}
		}
	}()

	var wg sync.WaitGroup
	errs := make(chan error, meta.Count)
	for i := 0; i < meta.Count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := downloadSegment(ctx, job, path, meta, i); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(stopTicker)
	close(errs)

	if ctx.Err() != nil {
		directMu.Lock()
		stalled := job.stalled
		if !stalled {
			job.Status = "paused"
		}
		job.Speed = 0
		directMu.Unlock()
		if stalled {
			failDirect(job, fmt.Errorf("download stalled: no data for %s", directStallTimeout))
			return "error"
		}
		saveDirectJobs()
		return "paused"
	}
	for err := range errs {
		if err != nil {
			failDirect(job, err)
			return "error"
		}
	}
	// Verify every segment is full before merging.
	for i := 0; i < meta.Count; i++ {
		start, end := meta.segRange(i)
		st, err := os.Stat(segPath(path, i))
		if err != nil || st.Size() != end-start+1 {
			failDirect(job, fmt.Errorf("segment %d incomplete", i))
			return "error"
		}
	}
	if err := mergeSegments(path, meta); err != nil {
		failDirect(job, err)
		return "error"
	}
	directMu.Lock()
	job.Status = "complete"
	job.Speed = 0
	job.retries = 0
	job.Downloaded = meta.Total
	job.Total = meta.Total
	directMu.Unlock()
	saveDirectJobs()
	log.Printf("direct fallback download d-%s complete (parallel): %s (%d bytes)", job.ID, path, meta.Total)
	return "complete"
}

func downloadSegment(ctx context.Context, job *directJob, path string, meta *segMeta, i int) error {
	start, end := meta.segRange(i)
	want := end - start + 1
	sp := segPath(path, i)
	var have int64
	if st, err := os.Stat(sp); err == nil {
		have = st.Size()
	}
	if have > want {
		// Corrupt oversize segment: restart it.
		_ = os.Remove(sp)
		have = 0
	}
	if have == want {
		return nil
	}
	resp, err := directRequest(ctx, job, fmt.Sprintf("bytes=%d-%d", start+have, end))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("server returned %s for segment %d", resp.Status, i)
	}
	flags := os.O_CREATE | os.O_WRONLY
	if have > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(sp, flags, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 256*1024)
	remaining := want - have
	for remaining > 0 {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if int64(n) > remaining {
				n = int(remaining)
			}
			if _, err := f.Write(buf[:n]); err != nil {
				return err
			}
			remaining -= int64(n)
			directMu.Lock()
			job.Downloaded += int64(n)
			job.lastProgress = time.Now()
			directMu.Unlock()
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if remaining > 0 {
		return fmt.Errorf("segment %d ended %d bytes short", i, remaining)
	}
	return f.Sync()
}

func mergeSegments(path string, meta *segMeta) error {
	tmp := path + ".jdm-merge"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	for i := 0; i < meta.Count; i++ {
		in, err := os.Open(segPath(path, i))
		if err != nil {
			out.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		in.Close()
		if copyErr != nil {
			out.Close()
			return copyErr
		}
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Clean(path)); err != nil {
		return err
	}
	for i := 0; i < meta.Count; i++ {
		_ = os.Remove(segPath(path, i))
	}
	_ = os.Remove(segMetaPath(path))
	_ = os.Remove(path + ".jdm-part")
	return nil
}

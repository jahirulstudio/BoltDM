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
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Direct download fallback
//
// aria2 validates Content-Range totals strictly, so a server whose CDN
// nodes disagree on the total size (filecr.com, among others) kills the
// download with "Invalid range header" no matter the connection count.
// IDM survives such servers by trusting the bytes it receives. This
// fallback does the same: a plain HTTP stream that counts received
// bytes, resumes with a Range request when possible, and treats EOF
// as completion. It works on any website, not one host.
// ---------------------------------------------------------------------------

type directJob struct {
	ID         string
	URL        string
	Headers    []string
	Out        string
	Dir        string
	PostData   string
	Status     string // active, paused, complete, error
	Downloaded int64
	Total      int64
	Speed      int64
	Err        string
	cancel     context.CancelFunc
	lastBytes  int64
	lastTime   time.Time
}

var (
	directMu   sync.Mutex
	directJobs = map[string]*directJob{}
	directSeq  int
)

func directHTTPClient() *http.Client {
	return &http.Client{CheckRedirect: stripCrossHostHeaders}
}

func startDirectDownload(info *addInfo) string {
	directMu.Lock()
	directSeq++
	id := fmt.Sprintf("%d", directSeq)
	job := &directJob{
		ID: id, URL: info.url, Headers: info.headers,
		Out: info.out, Dir: info.dir, Status: "active", PostData: info.postData,
	}
	if job.Out == "" {
		job.Out = "download"
	}
	// Never overwrite an existing file: pick "name (1).ext" style
	// names, IDM-style. A partial file with our own .part marker is
	// ours to resume; anything else is someone else's file.
	job.Out = uniqueDirectName(job.Dir, job.Out)
	directJobs[id] = job
	directMu.Unlock()
	saveDirectJobs()
	go runDirectDownload(job)
	log.Printf("direct fallback download d-%s started for %s", id, redactURL(info.url))
	return "d-" + id
}

func uniqueDirectName(dir, name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	candidate := name
	for i := 1; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
			if !nameReserved(dir, candidate) {
				reserveName(dir, candidate)
				return candidate
			}
		}
		// A file with our resume marker belongs to an earlier
		// direct attempt of this same download.
		if _, err := os.Stat(filepath.Join(dir, candidate+".jdm-part")); err == nil {
			return candidate
		}
		candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
}

// Direct downloads persist across app restarts like the other
// engines: unfinished ones come back paused and resumable.
type persistedDirectJob struct {
	ID         string   `json:"id"`
	URL        string   `json:"url"`
	Headers    []string `json:"headers"`
	Out        string   `json:"out"`
	Dir        string   `json:"dir"`
	PostData   string   `json:"postData"`
	Status     string   `json:"status"`
	Downloaded int64    `json:"downloaded"`
	Total      int64    `json:"total"`
	Err        string   `json:"err"`
}

func directJobsPath() string {
	return filepath.Join(dataDir, "direct-jobs.json")
}

var directSaveMu sync.Mutex

func saveDirectJobs() {
	directSaveMu.Lock()
	defer directSaveMu.Unlock()
	directMu.Lock()
	list := make([]persistedDirectJob, 0, len(directJobs))
	for _, j := range directJobs {
		list = append(list, persistedDirectJob{
			ID: j.ID, URL: j.URL, Headers: j.Headers, Out: j.Out, Dir: j.Dir, PostData: j.PostData,
			Status: j.Status, Downloaded: j.Downloaded, Total: j.Total, Err: j.Err,
		})
	}
	directMu.Unlock()
	raw, err := json.Marshal(list)
	if err != nil {
		return
	}
	_ = os.WriteFile(directJobsPath(), raw, 0o644)
}

func loadDirectJobs() {
	raw, err := os.ReadFile(directJobsPath())
	if err != nil {
		return
	}
	var list []persistedDirectJob
	if json.Unmarshal(raw, &list) != nil {
		return
	}
	directMu.Lock()
	defer directMu.Unlock()
	for _, p := range list {
		job := &directJob{
			ID: p.ID, URL: p.URL, Headers: p.Headers, Out: p.Out, Dir: p.Dir, PostData: p.PostData,
			Status: p.Status, Downloaded: p.Downloaded, Total: p.Total, Err: p.Err,
		}
		if job.Status == "active" {
			job.Status = "paused"
		}
		if st, err := os.Stat(job.filePath()); err == nil && job.Status != "complete" {
			job.Downloaded = st.Size()
		}
		directJobs[job.ID] = job
		if n, err := strconv.Atoi(job.ID); err == nil && n > directSeq {
			directSeq = n
		}
	}
	if len(list) > 0 {
		log.Printf("restored %d direct downloads from last session", len(list))
	}
}

func (j *directJob) filePath() string {
	return filepath.Join(j.Dir, j.Out)
}

func runDirectDownload(job *directJob) {
	ctx, cancel := context.WithCancel(context.Background())
	directMu.Lock()
	job.cancel = cancel
	job.Status = "active"
	job.Err = ""
	job.lastBytes = job.Downloaded
	job.lastTime = time.Now()
	directMu.Unlock()
	defer cancel()

	path := job.filePath()
	// Parallel range segments for large GET downloads (item 34).
	if job.PostData == "" && tryParallelDirect(ctx, job, path) {
		return
	}
	// Resume from bytes already on disk when the server allows it.
	var offset int64
	if st, err := os.Stat(path); err == nil {
		offset = st.Size()
	}

	method := http.MethodGet
	var bodyReader io.Reader
	if job.PostData != "" {
		// POST form download: replay the captured form body.
		method = http.MethodPost
		bodyReader = strings.NewReader(job.PostData)
	}
	req, err := http.NewRequestWithContext(ctx, method, job.URL, bodyReader)
	if err != nil {
		failDirect(job, err)
		return
	}
	if job.PostData != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, h := range job.Headers {
		if k, v, ok := strings.Cut(h, ":"); ok {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", defaultBrowserUA)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	resp, err := directHTTPClient().Do(req)
	if err != nil {
		failDirect(job, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		failDirect(job, fmt.Errorf("server returned %s", resp.Status))
		return
	}
	if resp.StatusCode == http.StatusOK {
		offset = 0 // server ignored the Range request; start over
	}

	var total int64
	if resp.StatusCode == http.StatusPartialContent {
		// Parse the range end, but never trust the reported total:
		// completion is decided by EOF, not by the header.
		var start, end, tot int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &tot); err == nil {
			total = end + 1
		}
	}
	if total == 0 && resp.ContentLength > 0 {
		total = offset + resp.ContentLength
	}

	ensureDir(job.Dir)
	flags := os.O_CREATE | os.O_WRONLY
	if offset > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		failDirect(job, err)
		return
	}
	defer f.Close()
	// Marker so a later fallback for the same file knows this
	// partial file is ours to resume, not a stranger's file.
	_ = os.WriteFile(path+".jdm-part", []byte(job.URL), 0o644)
	saveDirectJobs()

	directMu.Lock()
	job.Downloaded = offset
	job.Total = total
	directMu.Unlock()

	buf := make([]byte, 512*1024)
	lastSave := time.Now()
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				failDirect(job, err)
				return
			}
			directMu.Lock()
			job.Downloaded += int64(n)
			now := time.Now()
			if elapsed := now.Sub(job.lastTime).Seconds(); elapsed >= 0.5 {
				job.Speed = int64(float64(job.Downloaded-job.lastBytes) / elapsed)
				job.lastBytes = job.Downloaded
				job.lastTime = now
			}
			directMu.Unlock()
			if time.Since(lastSave) > 5*time.Second {
				lastSave = time.Now()
				saveDirectJobs()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			if ctx.Err() != nil {
				directMu.Lock()
				job.Status = "paused"
				job.Speed = 0
				directMu.Unlock()
				saveDirectJobs()
				return
			}
			failDirect(job, readErr)
			return
		}
	}

	_ = f.Sync()
	_ = os.Remove(path + ".jdm-part")
	directMu.Lock()
	job.Status = "complete"
	job.Speed = 0
	if job.Total < job.Downloaded {
		job.Total = job.Downloaded
	}
	directMu.Unlock()
	saveDirectJobs()
	log.Printf("direct fallback download d-%s complete: %s (%d bytes)", job.ID, path, job.Downloaded)
}

func failDirect(job *directJob, err error) {
	directMu.Lock()
	job.Status = "error"
	job.Err = err.Error()
	job.Speed = 0
	directMu.Unlock()
	saveDirectJobs()
	log.Printf("direct fallback download d-%s failed: %s", job.ID, redactURLsInText(err.Error()))
}

func directJobsAsViews() []downloadView {
	directMu.Lock()
	defer directMu.Unlock()
	var views []downloadView
	for _, j := range directJobs {
		var eta *int64
		if j.Speed > 0 && j.Total > j.Downloaded {
			e := (j.Total - j.Downloaded) / j.Speed
			eta = &e
		}
		percent := 0.0
		if j.Total > 0 {
			percent = float64(j.Downloaded) / float64(j.Total) * 100
			if percent > 100 {
				percent = 100
			}
		}
		if j.Status == "complete" {
			percent = 100
		}
		views = append(views, downloadView{
			GID: "d-" + j.ID, Name: j.Out, URL: j.URL, Status: j.Status,
			TotalLength: j.Total, CompletedLength: j.Downloaded,
			DownloadSpeed: j.Speed, EtaSeconds: eta, Percent: percent,
			Dir: j.Dir, FilePath: j.filePath(), ErrorMessage: j.Err,
		})
	}
	return views
}

func directJobAction(id, action string, deleteFile bool) error {
	directMu.Lock()
	job := directJobs[id]
	directMu.Unlock()
	if job == nil {
		return fmt.Errorf("download not found")
	}
	switch action {
	case "pause":
		directMu.Lock()
		cancel := job.cancel
		directMu.Unlock()
		if cancel != nil {
			cancel()
		}
		return nil
	case "resume":
		directMu.Lock()
		status := job.Status
		directMu.Unlock()
		if status == "active" {
			return nil
		}
		go runDirectDownload(job)
		return nil
	case "remove":
		directMu.Lock()
		cancel := job.cancel
		delete(directJobs, id)
		directMu.Unlock()
		if cancel != nil {
			cancel()
		}
		if deleteFile {
			_ = os.Remove(job.filePath())
			_ = os.Remove(job.filePath() + ".jdm-part")
		}
		saveDirectJobs()
		return nil
	}
	return fmt.Errorf("unknown action %s", action)
}

// clearDirectHistory drops finished direct downloads (complete/error)
// from the list. Downloaded files stay on disk.
// stopAllDirectJobs cancels running direct transfers and records
// them as paused, used on app shutdown.
func stopAllDirectJobs() {
	directMu.Lock()
	var cancels []context.CancelFunc
	for _, job := range directJobs {
		if job.Status == "active" {
			job.Status = "paused"
			job.Speed = 0
			if job.cancel != nil {
				cancels = append(cancels, job.cancel)
			}
		}
	}
	directMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	saveDirectJobs()
}

func clearDirectHistory() int {
	directMu.Lock()
	removed := 0
	for id, job := range directJobs {
		if job.Status == "complete" || job.Status == "error" {
			delete(directJobs, id)
			removed++
		}
	}
	directMu.Unlock()
	if removed > 0 {
		saveDirectJobs()
	}
	return removed
}

func directJobPath(id string) (string, error) {
	directMu.Lock()
	job := directJobs[id]
	directMu.Unlock()
	if job == nil {
		return "", fmt.Errorf("download not found")
	}
	return job.filePath(), nil
}

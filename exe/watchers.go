package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// startCompletionWatcher runs the completion hook once per finished
// download: history record, Mark of the Web (so SmartScreen checks
// downloaded programs like browser downloads), optional checksum,
// Defender scan and notification sound. Errors are recorded too.
func startCompletionWatcher() {
	go func() {
		marked := map[string]bool{}
		for {
			time.Sleep(3 * time.Second)
			downloads, err := listDownloads()
			if err != nil {
				downloads = nil // video/direct still finish without aria2
			}
			all := append(append(downloads, videoJobsAsViews()...), directJobsAsViews()...)
			live := map[string]bool{}
			for _, d := range all {
				live[d.GID] = true
				// Key by gid+status: a direct download that errors,
				// auto-retries under the same gid and then completes
				// must fire the hook for both outcomes.
				key := d.GID + "|" + d.Status
				if (d.Status == "complete" || d.Status == "error") && !marked[key] {
					marked[key] = true
					onDownloadFinished(d)
				}
			}
			for key := range marked {
				gid := key
				if i := len(key) - len("|complete"); i > 0 && key[i:] == "|complete" {
					gid = key[:i]
				} else if i := len(key) - len("|error"); i > 0 && key[i:] == "|error" {
					gid = key[:i]
				}
				if !live[gid] {
					delete(marked, key)
				}
			}
		}
	}()
}

// ---------------------------------------------------------------------------
// Weekly video-engine auto-update. YouTube changes its rules often;
// yt-dlp fixes land fast, so BoltDM refreshes the engine on its own
// once a week instead of waiting for a broken download.
// ---------------------------------------------------------------------------

func startEngineAutoUpdate() {
	go func() {
		// First check shortly after startup, then daily; an actual
		// update runs at most once a week.
		time.Sleep(2 * time.Minute)
		for {
			maybeUpdateEngine()
			time.Sleep(24 * time.Hour)
		}
	}()
}

func maybeUpdateEngine() {
	// Never swap the engine binary under a running download
	// (Windows locks the file; the update would fail anyway).
	videoMu.Lock()
	for _, job := range videoJobs {
		if job.Status == "active" {
			videoMu.Unlock()
			return
		}
	}
	videoMu.Unlock()
	stampPath := filepath.Join(dataDir, "engine-update.stamp")
	if raw, err := os.ReadFile(stampPath); err == nil {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(raw))); err == nil && time.Since(t) < 7*24*time.Hour {
			return
		}
	}
	summary, err := updateVideoEngine()
	if err != nil {
		log.Printf("weekly video engine update failed: %v %s", err, summary)
		return
	}
	log.Printf("weekly video engine update: %s", summary)
	_ = os.WriteFile(stampPath, []byte(time.Now().Format(time.RFC3339)), 0o644)
}

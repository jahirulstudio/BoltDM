package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// startCompletionWatcher applies the Windows Mark of the Web to
// each download as it completes, so SmartScreen checks downloaded
// programs the same way it checks browser downloads.
func startCompletionWatcher() {
	go func() {
		marked := map[string]bool{}
		for {
			time.Sleep(3 * time.Second)
			downloads, err := listDownloads()
			if err != nil {
				continue
			}
			all := append(append(downloads, videoJobsAsViews()...), directJobsAsViews()...)
			live := map[string]bool{}
			for _, d := range all {
				live[d.GID] = true
				if d.Status == "complete" && !marked[d.GID] && d.FilePath != "" {
					marked[d.GID] = true
					applyMarkOfTheWeb(d.FilePath)
				}
			}
			for gid := range marked {
				if !live[gid] {
					delete(marked, gid)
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

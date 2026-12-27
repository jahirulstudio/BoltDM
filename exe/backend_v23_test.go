package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCategoryFor(t *testing.T) {
	cases := []struct {
		name, ct string
		video    bool
		want     string
	}{
		{"movie.mkv", "", false, "Video"},
		{"song.flac", "", false, "Music"},
		{"report.PDF", "", false, "Documents"},
		{"pack.zip", "", false, "Compressed"},
		{"setup.msi", "", false, "Programs"},
		{"photo.heic", "", false, "Images"},
		{"design.psd", "", false, "Design"},
		{"font.woff2", "", false, "Fonts"},
		{"noext", "image/png", false, "Images"},
		{"noext", "application/pdf", false, "Documents"},
		{"anything.bin", "", true, "Video"},
		{"mystery.xyz", "", false, "Others"},
	}
	for _, c := range cases {
		if got := categoryFor(c.name, c.ct, c.video); got != c.want {
			t.Errorf("categoryFor(%q,%q,%v)=%q want %q", c.name, c.ct, c.video, got, c.want)
		}
	}
}

func TestAllowedOriginExact(t *testing.T) {
	oldCfg := cfg
	defer func() { cfg = oldCfg }()
	cfg = defaultSettings()
	cfg.PairedExtensionIDs = []string{"abcdefghijklmnopabcdefghijklmnop"}
	cases := map[string]bool{
		"":                                  true,
		"http://127.0.0.1:16800":            true,
		"chrome-extension://" + extensionID: true,
		"chrome-extension://abcdefghijklmnopabcdefghijklmnop":  true, // paired unpacked
		"chrome-extension://pppppppppppppppppppppppppppppppp":  true, // unpacked id, token gates
		"chrome-extension://evil":                              true, // token gates
		"moz-extension://123e4567-e89b-12d3-a456-426614174000": true, // token gates
		"https://example.com":                                  false,
	}
	for origin, want := range cases {
		if got := allowedOrigin(origin); got != want {
			t.Errorf("allowedOrigin(%q)=%v want %v", origin, got, want)
		}
	}
	if !validExtensionID("abcdefghijklmnopabcdefghijklmnop") || validExtensionID("xyz") {
		t.Error("extension id validation wrong")
	}
}

func TestScheduleWindow(t *testing.T) {
	s := defaultSettings()
	s.ScheduleEnabled = true
	s.ScheduleStart, s.ScheduleStop = "22:00", "06:00" // overnight
	mon := time.Date(2026, 12, 28, 23, 0, 0, 0, time.Local)
	if !scheduleWindowOpen(s, mon) {
		t.Error("23:00 should be inside 22:00-06:00")
	}
	if scheduleWindowOpen(s, time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)) {
		t.Error("12:00 should be outside 22:00-06:00")
	}
	if !scheduleWindowOpen(s, time.Date(2026, 12, 28, 5, 59, 0, 0, time.Local)) {
		t.Error("05:59 should be inside overnight window")
	}
	s.ScheduleDays = []int{0} // Sunday only; 2026-12-28 is Monday
	if scheduleWindowOpen(s, mon) {
		t.Error("weekday filter ignored")
	}
	s.ScheduleEnabled = false
	if !scheduleWindowOpen(s, mon) {
		t.Error("disabled scheduler must always be open")
	}
}

func TestExtractClipboardURL(t *testing.T) {
	if got := extractClipboardURL("check this https://example.com/file.zip, please"); got != "https://example.com/file.zip" {
		t.Errorf("got %q", got)
	}
	if got := extractClipboardURL("no link here"); got != "" {
		t.Errorf("got %q", got)
	}
	if got := extractClipboardURL("http://127.0.0.1:16800/api/shutdown"); got != "" {
		t.Errorf("loopback clipboard link must be rejected, got %q", got)
	}
}

func TestFilterHistory(t *testing.T) {
	entries := []historyEntry{
		{GID: "1", Name: "poster.psd", URL: "https://a.example/poster", Status: "complete", Category: "Design"},
		{GID: "2", Name: "movie.mp4", URL: "https://b.example/movie", Status: "complete", Category: "Video"},
		{GID: "3", Name: "poster-final.psd", URL: "https://a.example/final", Status: "error", Category: "Design"},
	}
	got, total := filterHistory(entries, "poster", "", "", 100, 0)
	if total != 2 || got[0].GID != "3" {
		t.Errorf("search poster: total=%d first=%v", total, got)
	}
	got, total = filterHistory(entries, "", "complete", "Design", 100, 0)
	if total != 1 || got[0].GID != "1" {
		t.Errorf("filter complete/design: total=%d got=%v", total, got)
	}
}

func TestChecksumComputeAndStore(t *testing.T) {
	dir := t.TempDir()
	oldData := dataDir
	dataDir = dir
	defer func() { dataDir = oldData }()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("boltdm"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, size, err := computeSHA256(path)
	if err != nil || size != 6 || len(sum) != 64 {
		t.Fatalf("compute: %q %d %v", sum, size, err)
	}
	storeChecksum(path, "g1", sum, size)
	if e, ok := storedChecksum(path); !ok || e.SHA256 != sum {
		t.Errorf("stored checksum missing: %+v %v", e, ok)
	}
}

func TestUpdateCheckPrivateRepoGraceful(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	old := githubAPIBase
	githubAPIBase = srv.URL
	defer func() { githubAPIBase = old; updateCache = nil }()
	info := checkForUpdate(true)
	if !info.OK || info.UpdateAvailable || !strings.Contains(info.Note, "private") {
		t.Errorf("404 handling: %+v", info)
	}
}

func TestUpdateCheckNewer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v99.0.0","html_url":"https://example.com/r","assets":[{"name":"BoltDM-Setup.exe","browser_download_url":"https://example.com/s","size":10}]}`))
	}))
	defer srv.Close()
	old := githubAPIBase
	githubAPIBase = srv.URL
	defer func() { githubAPIBase = old; updateCache = nil }()
	info := checkForUpdate(true)
	if !info.UpdateAvailable || info.LatestVersion != "99.0.0" || len(info.Assets) != 1 {
		t.Errorf("newer release: %+v", info)
	}
}

func TestParseBatchItems(t *testing.T) {
	items := parseBatchItems(map[string]any{
		"text":  "https://a.example/1.zip\nhttps://a.example/1.zip, https://b.example/2.zip",
		"items": []any{map[string]any{"url": "https://c.example/3.zip", "filename": "three.zip"}},
		"urls":  []any{"https://d.example/4.zip"},
	})
	if len(items) != 4 {
		t.Fatalf("want 4 deduped items, got %d: %+v", len(items), items)
	}
}

func TestNoURIAndImageFallbackDetection(t *testing.T) {
	if !isNoURIError("No URI available.") || !isRetryableDownloadFailure("Download aborted.") {
		t.Error("no-URI detection failed")
	}
	if isNoURIError("some other error") {
		t.Error("false no-URI positive")
	}
	if !isImageDownload("", "image/jpeg", "https://cdn.example/x") {
		t.Error("image content type not detected")
	}
	if !isImageDownload("", "", "https://cdn.example/pic.webp?x=1") {
		t.Error("image extension not detected")
	}
	if isImageDownload("a.zip", "application/zip", "https://cdn.example/a.zip") {
		t.Error("zip misdetected as image")
	}
}

func TestNormalizeDownloadURL(t *testing.T) {
	got := normalizeDownloadURL("https://cdn.example/my photo (1).jpg?token=a%20b&x=1")
	want := "https://cdn.example/my%20photo%20(1).jpg?token=a%20b&x=1"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestApplySettingsBody(t *testing.T) {
	dir := t.TempDir()
	oldCfg, oldConfig, oldData := cfg, configPath, dataDir
	cfg = defaultSettings()
	configPath = filepath.Join(dir, "config.json")
	dataDir = dir
	defer func() { cfg, configPath, dataDir = oldCfg, oldConfig, oldData }()
	s, autostart, policy, errMsg := applySettingsBody(map[string]any{
		"downloadFolder": dir, "simultaneousDownloads": float64(5),
		"notifications": false, "sound": false, "autostart": true,
		"defaultVideoQuality": "1080", "duplicateBehavior": "skip",
		"clipboardMonitor": true, "browserExtensions": map[string]any{"brave": false},
		"scheduleEnabled": true, "scheduleStart": "22:00", "scheduleStop": "06:00",
	})
	if errMsg != "" {
		t.Fatal(errMsg)
	}
	if s.MaxConcurrent != 5 || s.Notifications || s.NotificationSound || s.DefaultVideoQuality != 1080 ||
		s.DuplicateBehavior != "skip" || !s.ClipboardMonitor || s.BrowserExtensions["brave"] {
		t.Errorf("settings not applied: %+v", s)
	}
	if autostart == nil || !*autostart || !policy {
		t.Errorf("side effects missing: autostart=%v policy=%v", autostart, policy)
	}
	if _, _, _, errMsg := applySettingsBody(map[string]any{"scheduleStart": "25:99"}); errMsg == "" {
		t.Error("bad clock accepted")
	}
	// No speed limit field exists by design; sending one is ignored.
	s, _, _, _ = applySettingsBody(map[string]any{"speedLimitKBps": float64(100)})
	if s.MaxConcurrent != 5 {
		t.Error("unknown field disturbed settings")
	}
}

func TestComputeStats(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.Local)
	views := []downloadView{
		{GID: "a", Name: "x.zip", Status: "active", DownloadSpeed: 1000},
		{GID: "b", Name: "y.mp4", Status: "complete", TotalLength: 500},
	}
	history := []historyEntry{
		{GID: "c", Name: "z.pdf", Status: "complete", Size: 700, CompletedAt: "2026-12-27T09:00:00+06:00"},
		{GID: "d", Name: "old.pdf", Status: "complete", Size: 900, CompletedAt: "2026-12-26T09:00:00+06:00"},
	}
	stats := computeStats(views, history, now)
	if stats["active"] != 1 || stats["totalSpeed"] != int64(1000) {
		t.Errorf("active/speed: %+v", stats)
	}
	if stats["todayCompleted"] != 2 || stats["todayBytes"] != int64(1200) {
		t.Errorf("today: %+v", stats)
	}
}

// A direct download whose server goes silent mid-body must stall-
// detect, retry, resume with Range and complete.
func TestDirectStallRetryResumes(t *testing.T) {
	data := []byte(strings.Repeat("BoltDM!", 1000))
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.Header().Set("Content-Length", "7000")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data[:100])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			// Go silent until the client gives up.
			<-r.Context().Done()
			return
		}
		http.ServeContent(w, r, "f.bin", time.Unix(0, 0), strings.NewReader(string(data)))
	}))
	defer srv.Close()
	dir := t.TempDir()
	oldData, oldStall := dataDir, directStallTimeout
	dataDir = dir
	directStallTimeout = 300 * time.Millisecond
	defer func() { dataDir, directStallTimeout = oldData, oldStall }()
	gid := startDirectDownload(&addInfo{url: srv.URL + "/f.bin", out: "f.bin", dir: dir})
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		for _, v := range directJobsAsViews() {
			if v.GID != gid {
				continue
			}
			if v.Status == "complete" {
				got, err := os.ReadFile(filepath.Join(dir, "f.bin"))
				if err != nil || string(got) != string(data) {
					t.Fatalf("content mismatch err=%v len=%d", err, len(got))
				}
				if attempts < 2 {
					t.Fatalf("expected a retry, attempts=%d", attempts)
				}
				return
			}
			if v.Status == "error" && attempts > directMaxRetries {
				t.Fatalf("gave up: %s", v.ErrorMessage)
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("stall-retry download did not complete")
}

// BoltDM v2.0 — single-file Windows app.
//
// One exe, no console window, no browser tab dependency: the manager runs
// in the system tray, drives a bundled aria2c engine over JSON-RPC, and
// serves the same local API (127.0.0.1:16800) the Chrome extension and the
// manager page already use. Closing the manager window never stops a
// download; only tray Exit (or the page Shutdown button) stops the app.
package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	host    = "127.0.0.1"
	port    = 16800
	rpcPortDefault = 16801
	uiURL   = "http://127.0.0.1:16800/"
	version = "2.4.0"
)

// rpcPort may move if a stale aria2c from a previous version still
// holds 16801 with an old RPC secret (#36).
var rpcPort = rpcPortDefault


// Developer links, shown in the manager page, extension popup and tray.
const (
	devName     = "Jahirul Islam"
	devStudio   = "Jahirul Studio"
	devGitHub   = "https://github.com/jahirulstudio"
	devFacebook = "https://www.facebook.com/jahirulstudio"
	devTelegram = "https://t.me/jahirulstudio"
)

//go:embed assets/ui.html
var uiHTML []byte

//go:embed assets/icon128.png
var iconPNG []byte

// Instrument Sans (OFL) for the manager UI, served locally so the page
// needs no network and the CSP stays self-only.
//
//go:embed assets/fonts/instrument-sans-400.woff2
var font400 []byte

//go:embed assets/fonts/instrument-sans-500.woff2
var font500 []byte

//go:embed assets/fonts/instrument-sans-600.woff2
var font600 []byte

//go:embed assets/fonts/instrument-sans-700.woff2
var font700 []byte

var uiFonts = map[string][]byte{
	"instrument-sans-400.woff2": font400,
	"instrument-sans-500.woff2": font500,
	"instrument-sans-600.woff2": font600,
	"instrument-sans-700.woff2": font700,
}

type settings struct {
	DownloadDir   string `json:"downloadDir"`
	Connections   int    `json:"connections"`
	MaxConcurrent int    `json:"maxConcurrent"`
	Categories    bool   `json:"categories"`
	FoldersBySite bool   `json:"foldersBySite"`
	// v2.3 settings. Pointer-free with load-time defaults: older
	// config files get the defaults in loadSettings.
	Notifications       bool            `json:"notifications"`
	NotificationSound   bool            `json:"notificationSound"`
	Autostart           bool            `json:"autostart"`
	BrowserExtensions   map[string]bool `json:"browserExtensions,omitempty"`
	DefaultVideoQuality int             `json:"defaultVideoQuality"` // height cap, 0 = best
	DuplicateBehavior   string          `json:"duplicateBehavior"`   // ask|skip|allow
	ClipboardMonitor    bool            `json:"clipboardMonitor"`
	DefenderScan        bool            `json:"defenderScan"`
	ChecksumOnComplete  bool            `json:"checksumOnComplete"`
	ScheduleEnabled     bool            `json:"scheduleEnabled"`
	ScheduleStart       string          `json:"scheduleStart"`          // HH:MM local
	ScheduleStop        string          `json:"scheduleStop"`           // HH:MM local
	ScheduleDays        []int           `json:"scheduleDays,omitempty"` // 0=Sunday, empty=all
	ShutdownWhenDone    bool            `json:"shutdownWhenDone"`
	PairedExtensionIDs  []string        `json:"pairedExtensionIds,omitempty"`
	// CertTrustDeclined remembers a refused certificate-trust prompt
	// so startup does not nag on every launch.
	CertTrustDeclined bool `json:"certTrustDeclined,omitempty"`
}

var (
	dataDir     string
	configPath  string
	sessionPath string
	logPath     string

	mu       sync.Mutex
	cfg      settings
	quitOnce sync.Once
	quitCh   = make(chan struct{})
)

func defaultDownloadDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "Downloads"
	}
	return filepath.Join(home, "Downloads")
}

// clampConnections bounds the per-download connection count. aria2
// rejects max-connection-per-server above 16 and refuses to start, so
// 16 is the hard ceiling (verified against the bundled aria2c).
func clampConnections(n int) int {
	if n < 1 {
		return 1
	}
	if n > 16 {
		return 16
	}
	return n
}

// redactURL strips the query string (signed-link tokens live there)
// before a URL is written to the log.
func redactURL(raw string) string {
	if i := strings.Index(raw, "?"); i >= 0 {
		return raw[:i] + "?…"
	}
	return raw
}

var urlQueryRe = regexp.MustCompile(`(https?://[^\s"'<>]+)\?[^\s"'<>]*`)

// redactURLsInText strips query strings from any URL inside an error
// message (Go's url.Error embeds the full signed URL).
func redactURLsInText(s string) string {
	return urlQueryRe.ReplaceAllString(s, "$1?…")
}

func humanSpeed(bps int64) string {
	switch {
	case bps >= 1024*1024:
		return fmt.Sprintf("%.1f MB/s", float64(bps)/(1024*1024))
	case bps >= 1024:
		return fmt.Sprintf("%.0f KB/s", float64(bps)/1024)
	default:
		return fmt.Sprintf("%d B/s", bps)
	}
}

func clampConcurrent(n int) int {
	if n < 1 {
		return 1
	}
	if n > 10 {
		return 10
	}
	return n
}

// categoryDirFor returns the folder a download belongs in. With
// categories on (IDM-style), files sort into Video, Music, Documents,
// Compressed, Programs, Images or Others under the download folder.
// hostFolderName turns a download URL into a tidy per-site folder
// name (Magnific, Envato, YouTube...), or "" when unknown. Freepik
// rebranded to Magnific, so both domains share one folder name.
func hostFolderName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	pretty := map[string]string{
		"youtube.com": "YouTube", "www.youtube.com": "YouTube", "youtu.be": "YouTube",
		"drive.google.com": "Google Drive", "dropbox.com": "Dropbox", "www.dropbox.com": "Dropbox",
		"freepik.com": "Magnific", "www.freepik.com": "Magnific", "magnific.com": "Magnific", "www.magnific.com": "Magnific",
		"envato.com": "Envato", "elements.envato.com": "Envato", "themeforest.net": "Envato",
		"behance.net": "Behance", "www.behance.net": "Behance",
		"unsplash.com": "Unsplash", "pexels.com": "Pexels", "www.pexels.com": "Pexels",
		"github.com": "GitHub", "mediafire.com": "MediaFire", "www.mediafire.com": "MediaFire",
		"gofile.io": "GoFile", "gumroad.com": "Gumroad", "creativemarket.com": "Creative Market",
		"fonts.google.com": "Google Fonts",
	}
	if p, ok := pretty[host]; ok {
		return p
	}
	host = strings.TrimPrefix(host, "www.")
	if net.ParseIP(host) != nil {
		return "" // bare IPs get no site folder
	}
	parts := strings.Split(host, ".")
	if len(parts) >= 2 {
		name := parts[len(parts)-2]
		if len(name) > 1 {
			return strings.ToUpper(name[:1]) + name[1:]
		}
		return name
	}
	return sanitizeFilename(host)
}

func categoryDirFor(baseDir, filename, contentType string, isVideo bool, pageURL string) string {
	s := getSettings()
	if s.FoldersBySite {
		if site := hostFolderName(pageURL); site != "" {
			baseDir = filepath.Join(baseDir, site)
			ensureDir(baseDir)
		}
	}
	if !s.Categories {
		return baseDir
	}
	cat := categoryFor(filename, contentType, isVideo)
	dir := filepath.Join(baseDir, cat)
	ensureDir(dir)
	return dir
}

func ensureDir(dir string) bool {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("could not create folder %s: %v", dir, err)
		return false
	}
	return true
}

func defaultSettings() settings {
	return settings{
		DownloadDir: defaultDownloadDir(), Connections: 16, MaxConcurrent: 3,
		Categories: true, Notifications: true, NotificationSound: true,
		DuplicateBehavior: "ask", DefenderScan: true,
		ScheduleStart: "00:00", ScheduleStop: "23:59",
		BrowserExtensions: map[string]bool{},
	}
}

func loadSettings() {
	cfg = defaultSettings()
	if raw, err := os.ReadFile(configPath); err == nil {
		// Pointer bools tell "not in the file yet" (older config)
		// apart from an explicit false, so new defaults apply on
		// upgrade instead of silently turning features off.
		var parsed struct {
			settings
			Categories        *bool `json:"categories"`
			Notifications     *bool `json:"notifications"`
			NotificationSound *bool `json:"notificationSound"`
			DefenderScan      *bool `json:"defenderScan"`
		}
		if json.Unmarshal(raw, &parsed) == nil {
			p := parsed.settings
			if strings.TrimSpace(p.DownloadDir) != "" {
				cfg.DownloadDir = p.DownloadDir
			}
			if p.Connections != 0 {
				cfg.Connections = clampConnections(p.Connections)
			}
			if p.MaxConcurrent != 0 {
				cfg.MaxConcurrent = clampConcurrent(p.MaxConcurrent)
			}
			cfg.FoldersBySite = p.FoldersBySite
			cfg.Autostart = p.Autostart
			cfg.ClipboardMonitor = p.ClipboardMonitor
			cfg.ChecksumOnComplete = p.ChecksumOnComplete
			cfg.ScheduleEnabled = p.ScheduleEnabled
			cfg.ShutdownWhenDone = p.ShutdownWhenDone
			cfg.CertTrustDeclined = p.CertTrustDeclined
			if parsed.Categories != nil {
				cfg.Categories = *parsed.Categories
			}
			if parsed.Notifications != nil {
				cfg.Notifications = *parsed.Notifications
			}
			if parsed.NotificationSound != nil {
				cfg.NotificationSound = *parsed.NotificationSound
			}
			if parsed.DefenderScan != nil {
				cfg.DefenderScan = *parsed.DefenderScan
			}
			if p.BrowserExtensions != nil {
				cfg.BrowserExtensions = p.BrowserExtensions
			}
			cfg.DefaultVideoQuality = clampVideoQuality(p.DefaultVideoQuality)
			if b := normalizeDuplicateBehavior(p.DuplicateBehavior); b != "" {
				cfg.DuplicateBehavior = b
			}
			if validClock(p.ScheduleStart) {
				cfg.ScheduleStart = p.ScheduleStart
			}
			if validClock(p.ScheduleStop) {
				cfg.ScheduleStop = p.ScheduleStop
			}
			cfg.ScheduleDays = sanitizeScheduleDays(p.ScheduleDays)
			cfg.PairedExtensionIDs = sanitizePairedIDs(p.PairedExtensionIDs)
		}
	}
	// The Run entry is the truth for autostart on Windows; keep the
	// stored preference in sync so settings/API never disagree.
	if autostartEnabled() {
		cfg.Autostart = true
	}
	ensureDir(cfg.DownloadDir)
	saveSettings()
}

func saveSettings() {
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	_ = os.WriteFile(configPath, append(raw, '\n'), 0o644)
}

func getSettings() settings {
	mu.Lock()
	defer mu.Unlock()
	out := cfg
	if cfg.BrowserExtensions != nil {
		out.BrowserExtensions = make(map[string]bool, len(cfg.BrowserExtensions))
		for k, v := range cfg.BrowserExtensions {
			out.BrowserExtensions[k] = v
		}
	}
	out.ScheduleDays = append([]int(nil), cfg.ScheduleDays...)
	out.PairedExtensionIDs = append([]string(nil), cfg.PairedExtensionIDs...)
	return out
}

// updateSettings mutates cfg under lock and persists it.
func updateSettings(fn func(*settings)) settings {
	mu.Lock()
	fn(&cfg)
	saveSettings()
	mu.Unlock()
	return getSettings()
}

func makeSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func setupLogging() {
	dataDir = appDataDir()
	_ = os.MkdirAll(dataDir, 0o755)
	configPath = filepath.Join(dataDir, "config.json")
	sessionPath = filepath.Join(dataDir, "aria2.session")
	logPath = filepath.Join(dataDir, "jdm.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		log.SetOutput(io.MultiWriter(f, os.Stderr))
	}
	log.SetFlags(log.LstdFlags)
	log.Printf("BoltDM v%s starting (data: %s)", version, dataDir)
	loadVideoJobs()
}

// runningInstance reports whether a healthy instance already owns the API,
// and which version it is. A missing version means a build from before the
// status endpoint carried one; that counts as an older version.
func runningInstance() (bool, string) {
	client := &http.Client{Timeout: 900 * time.Millisecond}
	resp, err := client.Get(uiURL + "api/status")
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	var body struct {
		OK         bool   `json:"ok"`
		AppVersion string `json:"appVersion"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return false, ""
	}
	return body.OK, body.AppVersion
}

// compareVersions orders dotted version strings ("2.1.1" style). It
// returns -1 when a is older than b, 0 when equal, and 1 when a is newer.
// A missing or unparseable version counts as older than any real one, so
// builds from before the status endpoint carried a version still lose a
// takeover to a current build.
func compareVersions(a, b string) int {
	parse := func(v string) ([]int, bool) {
		v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
		if v == "" {
			return nil, false
		}
		parts := strings.Split(v, ".")
		nums := make([]int, len(parts))
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil, false
			}
			nums[i] = n
		}
		return nums, true
	}
	av, aok := parse(a)
	bv, bok := parse(b)
	if !aok && !bok {
		return 0
	}
	if !aok {
		return -1
	}
	if !bok {
		return 1
	}
	for i := 0; i < len(av) || i < len(bv); i++ {
		var x, y int
		if i < len(av) {
			x = av[i]
		}
		if i < len(bv) {
			y = bv[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// takeOverFromOlderInstance asks an older running instance to shut down and
// waits for it to release the API port, so this newer build can take its
// place. Without this, launching a new version while the old one sits in
// the tray would silently keep serving the old version. The older instance
// saves its aria2 session on shutdown, so unfinished downloads resume here.
// Returns true when the port is free and startup may continue.
func takeOverFromOlderInstance(oldVersion string) bool {
	log.Printf("older instance v%s is running; asking it to shut down so v%s can take over", oldVersion, version)
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequest(http.MethodPost, uiURL+"api/shutdown", strings.NewReader("{}"))
	if err != nil {
		log.Printf("takeover shutdown request failed: %v", err)
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-JDM-Takeover-Version", version)
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("takeover shutdown request failed: %v", err)
		return false
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("takeover shutdown refused with status %d; leaving the running instance in place", resp.StatusCode)
		return false
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if running, _ := runningInstance(); !running {
			// Give the old aria2c a moment to release its RPC port too.
			time.Sleep(400 * time.Millisecond)
			log.Printf("older instance stopped; v%s taking over", version)
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	log.Printf("older instance did not stop in time; leaving it in place")
	return false
}

func quitApp() {
	quitOnce.Do(func() { close(quitCh) })
}

func shutdownAndExit() {
	quitApp()
	// Stop video and direct transfers cleanly: without this, Exit
	// (or a newer version taking over) orphans yt-dlp/ffmpeg
	// processes that keep writing files the next instance thinks
	// are paused.
	stopAllVideoJobs()
	stopAllDirectJobs()
	shutdownAria2()
	// Give the HTTP server a moment to flush the shutdown response.
	time.Sleep(150 * time.Millisecond)
	os.Exit(0)
}

func main() {
	setupLogging()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic recovered in main: %v\n%s", r, debug.Stack())
			os.Exit(1)
		}
	}()
	logMOTWHint()

	trayOnly := false
	for _, arg := range os.Args[1:] {
		if arg == "--tray" || arg == "--minimized" {
			trayOnly = true
			log.Printf("launched with %s (autostart or minimized start)", arg)
		}
	}
	if os.Getenv("JDM_NO_OPEN") == "1" {
		trayOnly = true
	}

	if running, runningVersion := runningInstance(); running {
		if runningVersion == version {
			log.Printf("instance v%s already running; opening manager page", version)
			openUI()
			return
		}
		// An older exe launched by mistake must never displace a newer
		// running one. Only a strictly newer build takes over; anything
		// else just opens the running instance's page.
		if compareVersions(version, runningVersion) < 0 {
			log.Printf("newer instance v%s is running; this build is v%s, opening its page instead of taking over", runningVersion, version)
			openUI()
			return
		}
		if !takeOverFromOlderInstance(runningVersion) {
			openUI()
			return
		}
	}

	refreshAutostartPath()
	loadSettings()
	ensureExtensionAllowlist()
	loadHostConns()
	loadDirectJobs()
	loadHistory()
	loadChecksums()
	startAria2()
	startRangeRetryWatcher()
	startCompletionWatcher()
	startSchedulerWatcher()
	startClipboardWatcher()
	startEngineAutoUpdate()

	srv := &http.Server{
		Addr: host + ":" + strconv.Itoa(port), Handler: routes(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 60 * time.Second,
		WriteTimeout: 120 * time.Second, IdleTimeout: 120 * time.Second,
		MaxHeaderBytes: 64 << 10,
	}
	go func() {
		log.Printf("manager page: %s", uiURL)
		log.Printf("download folder: %s", getSettings().DownloadDir)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("server error: %v", err)
			// Port taken between the probe and now: treat as already running.
			openUI()
			os.Exit(0)
		}
	}()

	// Wait briefly for aria2 so the first page load shows a ready engine.
	waitForAria2(8 * time.Second)

	if !trayOnly {
		openUI()
	}

	go trustCertificate(false)

	runTray() // blocks until Exit (Windows) or signal (other platforms)
	shutdownAria2()
}

package main

// BoltDM v2.3 backend: settings expansion, scheduler, searchable
// history, clipboard link detection, exact extension pairing,
// Defender scan hook, GitHub update check, SHA256 checksums,
// health/stats/about, categories and batch-add helpers.
//
// Everything here is additive: existing routes, fields and defaults
// keep their old meaning. New behaviour is opt-in through settings
// except Defender scanning (async, Windows-only, can be turned off)
// and the exact extension-origin rule (#19), where the shipped CRX
// id always works and unpacked builds pair once from the manager.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- helpers

func clampVideoQuality(n int) int {
	if n <= 0 {
		return 0 // best available
	}
	if n < 144 {
		return 144
	}
	if n > 4320 {
		return 4320
	}
	return n
}

// normalizeDuplicateBehavior maps user-facing spellings to the three
// stored values. "" means "not recognised / not set".
func normalizeDuplicateBehavior(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ask", "prompt":
		return "ask"
	case "skip", "ignore":
		return "skip"
	case "allow", "download-anyway", "download_anyway", "rename", "always":
		return "allow"
	}
	return ""
}

func validClock(s string) bool {
	_, ok := parseClock(s)
	return ok
}

// parseClock parses "HH:MM" into minutes since midnight.
func parseClock(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func sanitizeScheduleDays(days []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, d := range days {
		if d >= 0 && d <= 6 && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Ints(out)
	return out
}

var appStartTime = time.Now()

// allDownloadViews merges every engine's list. aria2 being down is
// not an error here: video/direct jobs still count.
func allDownloadViews() []downloadView {
	views := append(videoJobsAsViews(), directJobsAsViews()...)
	if aria2Running() {
		if dl, err := listDownloads(); err == nil {
			views = append(views, dl...)
		}
	}
	if views == nil {
		views = []downloadView{}
	}
	return views
}

func boolField(body map[string]any, key string) (bool, bool) {
	v, ok := body[key].(bool)
	return v, ok
}

func intField(body map[string]any, key string) (int, bool) {
	switch v := body[key].(type) {
	case float64:
		return int(v), true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n, true
		}
	}
	return 0, false
}

// ------------------------------------------------------------- categories

// categoryFor is the pure #16 auto-sort decision: extension first,
// content type as fallback. Folder names match the pre-2.3 set, with
// Design and Fonts added for designer files.
func categoryFor(filename, contentType string, isVideo bool) string {
	if isVideo {
		return "Video"
	}
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".mp4", ".mkv", ".webm", ".mov", ".avi", ".m4v", ".wmv", ".flv", ".mpg", ".mpeg", ".ts", ".3gp":
		return "Video"
	case ".mp3", ".m4a", ".ogg", ".wav", ".flac", ".aac", ".opus", ".wma", ".aiff":
		return "Music"
	case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".md", ".csv", ".epub", ".rtf", ".odt", ".ods", ".odp":
		return "Documents"
	case ".zip", ".rar", ".7z", ".tar", ".gz", ".bz2", ".xz", ".iso", ".tgz", ".zst":
		return "Compressed"
	case ".exe", ".msi", ".apk", ".dmg", ".deb", ".rpm", ".appimage", ".pkg":
		return "Programs"
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg", ".tiff", ".tif", ".heic", ".heif", ".avif", ".ico":
		return "Images"
	case ".psd", ".ai", ".eps", ".indd", ".fig", ".sketch", ".xd", ".cdr", ".afdesign", ".afphoto":
		return "Design"
	case ".ttf", ".otf", ".woff", ".woff2", ".eot":
		return "Fonts"
	}
	ct := strings.ToLower(contentType)
	switch {
	case strings.HasPrefix(ct, "video/"):
		return "Video"
	case strings.HasPrefix(ct, "audio/"):
		return "Music"
	case strings.HasPrefix(ct, "image/"):
		return "Images"
	case ct == "application/pdf" || strings.HasPrefix(ct, "text/"):
		return "Documents"
	case strings.Contains(ct, "zip") || strings.Contains(ct, "compressed") || strings.Contains(ct, "archive"):
		return "Compressed"
	case strings.Contains(ct, "font"):
		return "Fonts"
	}
	return "Others"
}

func handleCategories(w http.ResponseWriter, r *http.Request) {
	s := getSettings()
	names := []string{"Video", "Music", "Documents", "Compressed", "Programs", "Images", "Design", "Fonts", "Others"}
	cats := make([]map[string]any, 0, len(names))
	for _, n := range names {
		cats = append(cats, map[string]any{"name": n, "dir": filepath.Join(s.DownloadDir, n)})
	}
	sendJSON(w, http.StatusOK, map[string]any{
		"ok": true, "enabled": s.Categories, "foldersBySite": s.FoldersBySite,
		"downloadDir": s.DownloadDir, "categories": cats,
	})
}

// browserPolicyStatus is one Chromium browser's extension-policy
// state (#10/#4), reported in settings/health.
type browserPolicyStatus struct {
	Name     string `json:"name"`
	Key      string `json:"key"`
	Detected bool   `json:"detected"`
	Enabled  bool   `json:"enabled"`
	HKCU     bool   `json:"hkcu"`
	HKLM     bool   `json:"hklm"`
	Error    string `json:"error,omitempty"`
}

// --------------------------------------------------------------- settings

func settingsResponse(s settings) map[string]any {
	browsers := s.BrowserExtensions
	if browsers == nil {
		browsers = map[string]bool{}
	}
	days := s.ScheduleDays
	if days == nil {
		days = []int{}
	}
	paired := s.PairedExtensionIDs
	if paired == nil {
		paired = []string{}
	}
	return map[string]any{
		"ok": true,
		// Original fields, unchanged names.
		"downloadDir": s.DownloadDir, "connections": s.Connections,
		"maxConcurrent": s.MaxConcurrent,
		"categories":    s.Categories, "foldersBySite": s.FoldersBySite,
		// v2.3 fields (+ friendly aliases the future UI may use).
		"downloadFolder":         s.DownloadDir,
		"simultaneousDownloads":  s.MaxConcurrent,
		"notifications":          s.Notifications,
		"notificationSound":      s.NotificationSound,
		"sound":                  s.NotificationSound,
		"autostart":              autostartEnabled() || s.Autostart,
		"browserExtensions":      browsers,
		"browserExtensionStatus": browserPolicyStatuses(),
		"defaultVideoQuality":    s.DefaultVideoQuality,
		"duplicateBehavior":      s.DuplicateBehavior,
		"clipboardMonitor":       s.ClipboardMonitor,
		"defenderScan":           s.DefenderScan,
		"checksumOnComplete":     s.ChecksumOnComplete,
		"scheduleEnabled":        s.ScheduleEnabled,
		"scheduleStart":          s.ScheduleStart,
		"scheduleStop":           s.ScheduleStop,
		"scheduleDays":           days,
		"shutdownWhenDone":       s.ShutdownWhenDone,
		"pairedExtensionIds":     paired,
		"extensionId":            extensionID,
	}
}

// applySettingsBody applies a settings POST body. It returns the new
// settings plus side-effect requests (autostart, browser policy) the
// caller performs after releasing locks. No speed-limit field is
// accepted: that feature was removed by user decision.
func applySettingsBody(body map[string]any) (s settings, autostart *bool, policyChanged bool, errMsg string) {
	dir := strings.TrimSpace(strField(body, "downloadDir"))
	if dir == "" {
		dir = strings.TrimSpace(strField(body, "downloadFolder"))
	}
	if dir != "" && !ensureDir(dir) {
		return getSettings(), nil, false, "Could not create download folder: " + dir
	}
	if v := strings.TrimSpace(strField(body, "scheduleStart")); v != "" && !validClock(v) {
		return getSettings(), nil, false, "scheduleStart must be HH:MM."
	}
	if v := strings.TrimSpace(strField(body, "scheduleStop")); v != "" && !validClock(v) {
		return getSettings(), nil, false, "scheduleStop must be HH:MM."
	}
	if raw, ok := body["duplicateBehavior"]; ok {
		if b := normalizeDuplicateBehavior(toString(raw)); b == "" {
			return getSettings(), nil, false, "duplicateBehavior must be ask, skip or allow."
		}
	}
	s = updateSettings(func(cfg *settings) {
		if dir != "" {
			cfg.DownloadDir = dir
		}
		if n, ok := intField(body, "connections"); ok {
			cfg.Connections = clampConnections(n)
		}
		if n, ok := intField(body, "maxConcurrent"); ok {
			cfg.MaxConcurrent = clampConcurrent(n)
		}
		if n, ok := intField(body, "simultaneousDownloads"); ok {
			cfg.MaxConcurrent = clampConcurrent(n)
		}
		if b, ok := boolField(body, "categories"); ok {
			cfg.Categories = b
		}
		if b, ok := boolField(body, "foldersBySite"); ok {
			cfg.FoldersBySite = b
		}
		if b, ok := boolField(body, "notifications"); ok {
			cfg.Notifications = b
		}
		if b, ok := boolField(body, "notificationSound"); ok {
			cfg.NotificationSound = b
		}
		if b, ok := boolField(body, "sound"); ok {
			cfg.NotificationSound = b
		}
		if b, ok := boolField(body, "autostart"); ok {
			cfg.Autostart = b
			autostart = &b
		}
		if raw, ok := body["browserExtensions"].(map[string]any); ok {
			if cfg.BrowserExtensions == nil {
				cfg.BrowserExtensions = map[string]bool{}
			}
			for k, v := range raw {
				if b, ok := v.(bool); ok {
					cfg.BrowserExtensions[strings.ToLower(strings.TrimSpace(k))] = b
					policyChanged = true
				}
			}
		}
		if raw, ok := body["defaultVideoQuality"]; ok {
			if str, isStr := raw.(string); isStr && strings.EqualFold(strings.TrimSpace(str), "best") {
				cfg.DefaultVideoQuality = 0
			} else if n, ok := intField(body, "defaultVideoQuality"); ok {
				cfg.DefaultVideoQuality = clampVideoQuality(n)
			}
		}
		if b := normalizeDuplicateBehavior(strField(body, "duplicateBehavior")); b != "" {
			cfg.DuplicateBehavior = b
		}
		if b, ok := boolField(body, "clipboardMonitor"); ok {
			cfg.ClipboardMonitor = b
		}
		if b, ok := boolField(body, "defenderScan"); ok {
			cfg.DefenderScan = b
		}
		if b, ok := boolField(body, "checksumOnComplete"); ok {
			cfg.ChecksumOnComplete = b
		}
		if b, ok := boolField(body, "scheduleEnabled"); ok {
			cfg.ScheduleEnabled = b
		}
		if v := strings.TrimSpace(strField(body, "scheduleStart")); validClock(v) {
			cfg.ScheduleStart = v
		}
		if v := strings.TrimSpace(strField(body, "scheduleStop")); validClock(v) {
			cfg.ScheduleStop = v
		}
		if raw, ok := body["scheduleDays"].([]any); ok {
			var days []int
			for _, v := range raw {
				if f, ok := v.(float64); ok {
					days = append(days, int(f))
				}
			}
			cfg.ScheduleDays = sanitizeScheduleDays(days)
		}
		if b, ok := boolField(body, "shutdownWhenDone"); ok {
			cfg.ShutdownWhenDone = b
		}
	})
	if s.ShutdownWhenDone {
		armShutdownWhenDone()
	} else {
		disarmShutdownWhenDone()
	}
	return s, autostart, policyChanged, ""
}

// ------------------------------------------------- extension pairing (#19)

var (
	chromeExtIDRe  = regexp.MustCompile(`^[a-p]{32}$`)
	firefoxExtIDRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

func validExtensionID(id string) bool {
	id = strings.TrimSpace(id)
	return chromeExtIDRe.MatchString(id) || firefoxExtIDRe.MatchString(id)
}

func sanitizePairedIDs(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if validExtensionID(id) && id != extensionID && !seen[id] && len(out) < 16 {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// extensionOriginID extracts the id from an extension Origin, or "".
func extensionOriginID(origin string) string {
	for _, prefix := range []string{"chrome-extension://", "moz-extension://"} {
		if strings.HasPrefix(origin, prefix) {
			return strings.TrimSuffix(strings.TrimPrefix(origin, prefix), "/")
		}
	}
	return ""
}

func isPairedExtensionID(id string) bool {
	if id == extensionID {
		return true
	}
	for _, p := range getSettings().PairedExtensionIDs {
		if p == id {
			return true
		}
	}
	return false
}

// managerOriginOnly gates pairing: only the manager page itself (or a
// local caller already holding the session token, i.e. no Origin)
// may pair an unpacked extension id. An extension origin can never
// pair itself; the token remains the gate for every API call.
func managerOriginOnly(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin == "" || origin == "http://127.0.0.1:16800" || origin == "http://localhost:16800"
}

func handleExtensionPair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	if !managerOriginOnly(r) {
		sendError(w, http.StatusForbidden, "Pairing is only allowed from the BoltDM manager page.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	id := strings.TrimSpace(strField(body, "extensionId"))
	if id == "" {
		id = extensionOriginID(strings.TrimSpace(strField(body, "origin")))
	}
	if !validExtensionID(id) {
		sendError(w, http.StatusBadRequest, "A valid extension id is required (32 letters a-p, or a Firefox UUID).")
		return
	}
	s := updateSettings(func(cfg *settings) {
		cfg.PairedExtensionIDs = sanitizePairedIDs(append(cfg.PairedExtensionIDs, id))
	})
	log.Printf("extension id paired from manager: %s", id)
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "pairedExtensionIds": s.PairedExtensionIDs, "extensionId": extensionID})
}

func handleExtensionUnpair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	if !managerOriginOnly(r) {
		sendError(w, http.StatusForbidden, "Unpairing is only allowed from the BoltDM manager page.")
		return
	}
	body, _ := readJSONBody(r)
	id := strings.TrimSpace(strField(body, "extensionId"))
	s := updateSettings(func(cfg *settings) {
		var kept []string
		for _, p := range cfg.PairedExtensionIDs {
			if p != id {
				kept = append(kept, p)
			}
		}
		cfg.PairedExtensionIDs = kept
	})
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "pairedExtensionIds": s.PairedExtensionIDs})
}

func handleExtensionPaired(w http.ResponseWriter, r *http.Request) {
	s := getSettings()
	paired := s.PairedExtensionIDs
	if paired == nil {
		paired = []string{}
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "extensionId": extensionID, "pairedExtensionIds": paired})
}

// -------------------------------------------------------------- scheduler

// scheduleWindowOpen reports whether timed downloads may run at t.
// Overnight windows (22:00-06:00) and weekday filters are supported;
// start == stop means all day.
func scheduleWindowOpen(s settings, t time.Time) bool {
	if !s.ScheduleEnabled {
		return true
	}
	if len(s.ScheduleDays) > 0 {
		today := int(t.Weekday())
		found := false
		for _, d := range s.ScheduleDays {
			if d == today {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	start, ok1 := parseClock(s.ScheduleStart)
	stop, ok2 := parseClock(s.ScheduleStop)
	if !ok1 || !ok2 || start == stop {
		return true
	}
	now := t.Hour()*60 + t.Minute()
	if start < stop {
		return now >= start && now < stop
	}
	return now >= start || now < stop // overnight
}

var (
	schedulerMu       sync.Mutex
	schedulerWasOpen  *bool
	shutdownArmed     bool
	shutdownSawActive bool
)

func armShutdownWhenDone() {
	schedulerMu.Lock()
	if !shutdownArmed {
		shutdownArmed = true
		shutdownSawActive = false
	}
	schedulerMu.Unlock()
}

func disarmShutdownWhenDone() {
	schedulerMu.Lock()
	shutdownArmed = false
	shutdownSawActive = false
	schedulerMu.Unlock()
}

func schedulerState() map[string]any {
	s := getSettings()
	schedulerMu.Lock()
	armed, saw := shutdownArmed, shutdownSawActive
	schedulerMu.Unlock()
	days := s.ScheduleDays
	if days == nil {
		days = []int{}
	}
	return map[string]any{
		"ok": true, "enabled": s.ScheduleEnabled,
		"start": s.ScheduleStart, "stop": s.ScheduleStop, "days": days,
		"windowOpen":       scheduleWindowOpen(s, time.Now()),
		"shutdownWhenDone": s.ShutdownWhenDone,
		"shutdownArmed":    armed, "shutdownSawActive": saw,
	}
}

func handleScheduler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		sendJSON(w, http.StatusOK, schedulerState())
		return
	}
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "GET or POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	// Accept scheduler-shaped keys by translating to settings keys.
	translated := map[string]any{}
	for k, v := range body {
		translated[k] = v
	}
	if v, ok := body["enabled"]; ok {
		translated["scheduleEnabled"] = v
	}
	if v, ok := body["start"]; ok {
		translated["scheduleStart"] = v
	}
	if v, ok := body["stop"]; ok {
		translated["scheduleStop"] = v
	}
	if v, ok := body["days"]; ok {
		translated["scheduleDays"] = v
	}
	if _, _, _, errMsg := applySettingsBody(translated); errMsg != "" {
		sendError(w, http.StatusBadRequest, errMsg)
		return
	}
	if b, ok := boolField(body, "cancelShutdown"); ok && b {
		disarmShutdownWhenDone()
		updateSettings(func(cfg *settings) { cfg.ShutdownWhenDone = false })
		cancelSystemShutdown()
	}
	// Re-evaluate the window immediately instead of waiting a tick.
	schedulerMu.Lock()
	schedulerWasOpen = nil
	schedulerMu.Unlock()
	schedulerTick(time.Now())
	sendJSON(w, http.StatusOK, schedulerState())
}

// schedulerTick applies the timed-queue window on transitions only,
// so a manual pause inside the window is never fought by the watcher.
func schedulerTick(now time.Time) {
	s := getSettings()
	if s.ScheduleEnabled {
		open := scheduleWindowOpen(s, now)
		schedulerMu.Lock()
		changed := schedulerWasOpen == nil || *schedulerWasOpen != open
		schedulerWasOpen = &open
		schedulerMu.Unlock()
		if changed {
			if open {
				log.Printf("scheduler: window open (%s-%s), resuming downloads", s.ScheduleStart, s.ScheduleStop)
				resumeAllDownloads()
			} else {
				log.Printf("scheduler: window closed (%s-%s), pausing downloads", s.ScheduleStart, s.ScheduleStop)
				pauseAllDownloads()
			}
		}
	}
	// Shutdown-when-done: only after real work was seen, so arming
	// it while idle never shuts the PC down on the spot.
	schedulerMu.Lock()
	armed := shutdownArmed || s.ShutdownWhenDone
	schedulerMu.Unlock()
	if !armed {
		return
	}
	active := 0
	for _, d := range allDownloadViews() {
		if d.Status == "active" || d.Status == "waiting" {
			active++
		}
	}
	schedulerMu.Lock()
	if active > 0 {
		shutdownSawActive = true
	}
	ready := shutdownSawActive && active == 0
	if ready {
		shutdownArmed = false
		shutdownSawActive = false
	}
	schedulerMu.Unlock()
	if ready {
		log.Printf("scheduler: all downloads done; shutting down as requested")
		updateSettings(func(cfg *settings) { cfg.ShutdownWhenDone = false })
		shutdownSystemWhenDone()
	}
}

func startSchedulerWatcher() {
	if getSettings().ShutdownWhenDone {
		armShutdownWhenDone()
	}
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for t := range ticker.C {
			schedulerTick(t)
		}
	}()
}

// ---------------------------------------------------------------- history

type historyEntry struct {
	GID         string `json:"gid"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Status      string `json:"status"`
	FilePath    string `json:"filePath"`
	Dir         string `json:"dir"`
	Size        int64  `json:"size"`
	Category    string `json:"category"`
	SHA256      string `json:"sha256,omitempty"`
	Defender    string `json:"defender,omitempty"` // clean|threat|error|unsupported|scanning
	CompletedAt string `json:"completedAt"`        // RFC3339
}

var (
	historyMu      sync.Mutex
	historyEntries []historyEntry
)

func historyPath() string { return filepath.Join(dataDir, "history.json") }

func loadHistory() {
	raw, err := os.ReadFile(historyPath())
	if err != nil {
		return
	}
	var list []historyEntry
	if json.Unmarshal(raw, &list) == nil {
		historyMu.Lock()
		historyEntries = list
		historyMu.Unlock()
		log.Printf("loaded %d history entries", len(list))
	}
}

func saveHistoryLocked() {
	if len(historyEntries) > 5000 {
		historyEntries = historyEntries[len(historyEntries)-5000:]
	}
	raw, err := json.Marshal(historyEntries)
	if err != nil {
		return
	}
	tmp := historyPath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, historyPath())
	}
}

// recordHistory upserts by gid+filepath so retries/aliases do not
// duplicate rows, and later checksum/defender results attach.
func recordHistory(e historyEntry) {
	if e.CompletedAt == "" {
		e.CompletedAt = time.Now().Format(time.RFC3339)
	}
	if e.Category == "" {
		e.Category = categoryFor(e.Name, "", false)
	}
	historyMu.Lock()
	defer historyMu.Unlock()
	for i := range historyEntries {
		if historyEntries[i].GID == e.GID && historyEntries[i].FilePath == e.FilePath && e.GID != "" {
			if e.SHA256 == "" {
				e.SHA256 = historyEntries[i].SHA256
			}
			if e.Defender == "" {
				e.Defender = historyEntries[i].Defender
			}
			historyEntries[i] = e
			saveHistoryLocked()
			return
		}
	}
	historyEntries = append(historyEntries, e)
	saveHistoryLocked()
}

func updateHistoryFields(gid, filePath, sha, defender string) {
	historyMu.Lock()
	defer historyMu.Unlock()
	for i := range historyEntries {
		if (gid != "" && historyEntries[i].GID == gid) || (filePath != "" && historyEntries[i].FilePath == filePath) {
			if sha != "" {
				historyEntries[i].SHA256 = sha
			}
			if defender != "" {
				historyEntries[i].Defender = defender
			}
		}
	}
	saveHistoryLocked()
}

func historySnapshot() []historyEntry {
	historyMu.Lock()
	defer historyMu.Unlock()
	return append([]historyEntry(nil), historyEntries...)
}

// filterHistory is the pure searchable-history core (#17): free text
// over name/url/path/category, plus exact status/category filters.
// Newest first.
func filterHistory(entries []historyEntry, q, status, category string, limit, offset int) ([]historyEntry, int) {
	q = strings.ToLower(strings.TrimSpace(q))
	var matched []historyEntry
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if status != "" && e.Status != status {
			continue
		}
		if category != "" && !strings.EqualFold(e.Category, category) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(e.Name + "\n" + e.URL + "\n" + e.FilePath + "\n" + e.Category + "\n" + e.Status)
			ok := true
			for _, term := range strings.Fields(q) {
				if !strings.Contains(hay, term) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		matched = append(matched, e)
	}
	total := len(matched)
	if offset > total {
		offset = total
	}
	matched = matched[offset:]
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if len(matched) > limit {
		matched = matched[:limit]
	}
	if matched == nil {
		matched = []historyEntry{}
	}
	return matched, total
}

func handleHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query, status, category := q.Get("q"), q.Get("status"), q.Get("category")
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if r.Method == http.MethodPost {
		body, err := readJSONBody(r)
		if err != nil {
			sendError(w, http.StatusBadRequest, "Invalid JSON body.")
			return
		}
		if v := strField(body, "q"); v != "" {
			query = v
		}
		if v := strField(body, "query"); v != "" {
			query = v
		}
		if v := strField(body, "status"); v != "" {
			status = v
		}
		if v := strField(body, "category"); v != "" {
			category = v
		}
		if n, ok := intField(body, "limit"); ok {
			limit = n
		}
		if n, ok := intField(body, "offset"); ok {
			offset = n
		}
	} else if r.Method != http.MethodGet {
		sendError(w, http.StatusMethodNotAllowed, "GET or POST required.")
		return
	}
	entries, total := filterHistory(historySnapshot(), query, status, category, limit, offset)
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "history": entries, "total": total})
}

// onDownloadFinished is the single completion hook: history record,
// Mark of the Web (existing), optional checksum, Defender scan and
// notification sound, all async where they can block.
func onDownloadFinished(d downloadView) {
	recordHistory(historyEntry{
		GID: d.GID, Name: d.Name, URL: d.URL, Status: d.Status,
		FilePath: d.FilePath, Dir: d.Dir, Size: d.TotalLength,
		Category: categoryFor(d.Name, "", false),
	})
	if d.Status != "complete" || d.FilePath == "" {
		return
	}
	applyMarkOfTheWeb(d.FilePath)
	s := getSettings()
	if s.NotificationSound && s.Notifications {
		go playNotificationSound()
	}
	if s.ChecksumOnComplete {
		go func() {
			if sum, size, err := computeSHA256(d.FilePath); err == nil {
				storeChecksum(d.FilePath, d.GID, sum, size)
				updateHistoryFields(d.GID, d.FilePath, sum, "")
			}
		}()
	}
	if s.DefenderScan {
		startDefenderScan(d.GID, d.FilePath)
	}
}

// ---------------------------------------------------------------- checksum

type checksumEntry struct {
	Path      string `json:"path"`
	GID       string `json:"gid,omitempty"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updatedAt"`
}

var (
	checksumMu    sync.Mutex
	checksumStore = map[string]checksumEntry{}
)

func checksumsPath() string { return filepath.Join(dataDir, "checksums.json") }

func loadChecksums() {
	raw, err := os.ReadFile(checksumsPath())
	if err != nil {
		return
	}
	var m map[string]checksumEntry
	if json.Unmarshal(raw, &m) == nil && m != nil {
		checksumMu.Lock()
		checksumStore = m
		checksumMu.Unlock()
	}
}

func storeChecksum(path, gid, sum string, size int64) checksumEntry {
	e := checksumEntry{Path: filepath.Clean(path), GID: gid, SHA256: sum, Size: size, UpdatedAt: time.Now().Format(time.RFC3339)}
	checksumMu.Lock()
	checksumStore[e.Path] = e
	raw, _ := json.Marshal(checksumStore)
	checksumMu.Unlock()
	tmp := checksumsPath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, checksumsPath())
	}
	return e
}

func storedChecksum(path string) (checksumEntry, bool) {
	checksumMu.Lock()
	defer checksumMu.Unlock()
	e, ok := checksumStore[filepath.Clean(path)]
	return e, ok
}

func computeSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// resolveChecksumTarget accepts a gid (trusted, any folder) or a
// path that must live inside the download folder, like open-path.
func resolveChecksumTarget(body map[string]any) (path, gid string, err error) {
	gid = strings.TrimSpace(strField(body, "gid"))
	if gid != "" {
		p, err := resolveGidPath(gid)
		return p, gid, err
	}
	path = filepath.Clean(strings.TrimSpace(strField(body, "path")))
	if path == "." || path == "" {
		return "", "", fmt.Errorf("a gid or path is required")
	}
	base := filepath.Clean(getSettings().DownloadDir)
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("path is outside the download folder")
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return "", "", fmt.Errorf("file not found on disk")
	}
	return path, "", nil
}

func handleChecksum(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		gid := r.URL.Query().Get("gid")
		path := r.URL.Query().Get("path")
		body := map[string]any{"gid": gid, "path": path}
		p, g, err := resolveChecksumTarget(body)
		if err != nil {
			sendError(w, http.StatusNotFound, err.Error())
			return
		}
		if e, ok := storedChecksum(p); ok {
			sendJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": g, "path": p, "sha256": e.SHA256, "size": e.Size, "stored": true, "updatedAt": e.UpdatedAt})
			return
		}
		sendJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": g, "path": p, "sha256": "", "stored": false})
		return
	}
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "GET or POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	p, gid, err := resolveChecksumTarget(body)
	if err != nil {
		sendError(w, http.StatusNotFound, err.Error())
		return
	}
	sum, size, err := computeSHA256(p)
	if err != nil {
		sendError(w, http.StatusInternalServerError, "checksum failed: "+err.Error())
		return
	}
	storeChecksum(p, gid, sum, size)
	updateHistoryFields(gid, p, sum, "")
	resp := map[string]any{"ok": true, "gid": gid, "path": p, "sha256": sum, "size": size}
	if expected := strings.ToLower(strings.TrimSpace(strField(body, "expected"))); expected != "" {
		resp["expected"] = expected
		resp["match"] = expected == sum
	}
	sendJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------- defender

type defenderResult struct {
	GID       string `json:"gid,omitempty"`
	Path      string `json:"path"`
	Status    string `json:"status"` // scanning|clean|threat|error|unsupported
	Detail    string `json:"detail,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

var (
	defenderMu      sync.Mutex
	defenderResults = map[string]defenderResult{}
)

func defenderKey(gid, path string) string {
	if gid != "" {
		return "gid:" + gid
	}
	return "path:" + filepath.Clean(path)
}

// startDefenderScan runs the platform scan async (MpCmdRun can take
// minutes on a big archive; the HTTP server must never wait on it).
func startDefenderScan(gid, path string) defenderResult {
	res := defenderResult{GID: gid, Path: path, Status: "scanning", UpdatedAt: time.Now().Format(time.RFC3339)}
	defenderMu.Lock()
	defenderResults[defenderKey(gid, path)] = res
	defenderMu.Unlock()
	updateHistoryFields(gid, path, "", "scanning")
	go func() {
		status, detail := scanWithDefender(path)
		done := defenderResult{GID: gid, Path: path, Status: status, Detail: detail, UpdatedAt: time.Now().Format(time.RFC3339)}
		defenderMu.Lock()
		defenderResults[defenderKey(gid, path)] = done
		defenderMu.Unlock()
		updateHistoryFields(gid, path, "", status)
		log.Printf("defender scan %s: %s %s", path, status, detail)
	}()
	return res
}

func handleDefenderScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	p, gid, err := resolveChecksumTarget(body)
	if err != nil {
		sendError(w, http.StatusNotFound, err.Error())
		return
	}
	res := startDefenderScan(gid, p)
	sendJSON(w, http.StatusAccepted, map[string]any{"ok": true, "scan": res})
}

func handleDefenderStatus(w http.ResponseWriter, r *http.Request) {
	gid := r.URL.Query().Get("gid")
	path := r.URL.Query().Get("path")
	defenderMu.Lock()
	res, ok := defenderResults[defenderKey(gid, path)]
	defenderMu.Unlock()
	if !ok {
		sendJSON(w, http.StatusOK, map[string]any{"ok": true, "scan": nil})
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "scan": res})
}

// ---------------------------------------------------------------- clipboard

var clipboardURLRe = regexp.MustCompile(`https?://[^\s<>"']+`)

// extractClipboardURL pulls the first plausible download link out of
// clipboard text, trimming sentence punctuation glued to the end.
func extractClipboardURL(text string) string {
	for _, m := range clipboardURLRe.FindAllString(text, -1) {
		u := strings.TrimRight(m, ".,;:!?)]}")
		parsed, err := url.Parse(u)
		if err != nil || parsed.Host == "" {
			continue
		}
		if validateDownloadURL(u) != nil {
			continue
		}
		return u
	}
	return ""
}

type clipboardEvent struct {
	URL string `json:"url"`
	At  string `json:"at"`
}

var (
	clipboardMu   sync.Mutex
	clipboardLast *clipboardEvent
	clipboardSeq  uint32
	clipboardInit bool
	clipboardSeen string
)

func startClipboardWatcher() {
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if !getSettings().ClipboardMonitor {
				clipboardMu.Lock()
				clipboardInit = false
				clipboardMu.Unlock()
				continue
			}
			text, seq, ok := readClipboardText()
			if !ok {
				continue
			}
			clipboardMu.Lock()
			if !clipboardInit {
				// Baseline: never fire for whatever was copied
				// before monitoring started.
				clipboardInit = true
				clipboardSeq = seq
				clipboardSeen = text
				clipboardMu.Unlock()
				continue
			}
			if seq == clipboardSeq && text == clipboardSeen {
				clipboardMu.Unlock()
				continue
			}
			clipboardSeq = seq
			clipboardSeen = text
			clipboardMu.Unlock()
			if link := extractClipboardURL(text); link != "" {
				clipboardMu.Lock()
				clipboardLast = &clipboardEvent{URL: link, At: time.Now().Format(time.RFC3339)}
				clipboardMu.Unlock()
				log.Printf("clipboard link detected: %s", redactURL(link))
			}
		}
	}()
}

func handleClipboard(w http.ResponseWriter, r *http.Request) {
	clipboardMu.Lock()
	last := clipboardLast
	clipboardMu.Unlock()
	sendJSON(w, http.StatusOK, map[string]any{
		"ok": true, "enabled": getSettings().ClipboardMonitor, "event": last,
	})
}

func handleClipboardClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	clipboardMu.Lock()
	clipboardLast = nil
	clipboardMu.Unlock()
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleClipboardDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, _ := readJSONBody(r)
	target := strings.TrimSpace(strField(body, "url"))
	if target == "" {
		clipboardMu.Lock()
		if clipboardLast != nil {
			target = clipboardLast.URL
		}
		clipboardMu.Unlock()
	}
	if target == "" {
		sendError(w, http.StatusBadRequest, "No clipboard link detected.")
		return
	}
	gid, dupGid, dupName, status, errMsg := addOneDownload(map[string]any{"url": target})
	if dupGid != "" {
		sendJSON(w, http.StatusOK, map[string]any{"ok": false, "duplicate": true, "gid": dupGid, "name": dupName, "error": "This link is already in your download list."})
		return
	}
	if errMsg != "" {
		sendError(w, status, errMsg)
		return
	}
	clipboardMu.Lock()
	clipboardLast = nil
	clipboardMu.Unlock()
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": gid})
}

// ------------------------------------------------------------------- update

var githubAPIBase = "https://api.github.com" // test seam

type updateInfo struct {
	OK              bool             `json:"ok"`
	CurrentVersion  string           `json:"currentVersion"`
	LatestVersion   string           `json:"latestVersion,omitempty"`
	UpdateAvailable bool             `json:"updateAvailable"`
	ReleaseURL      string           `json:"releaseUrl,omitempty"`
	PublishedAt     string           `json:"publishedAt,omitempty"`
	Notes           string           `json:"notes,omitempty"`
	Assets          []map[string]any `json:"assets,omitempty"`
	Note            string           `json:"note,omitempty"`
	CheckedAt       string           `json:"checkedAt"`
}

var (
	updateMu    sync.Mutex
	updateCache *updateInfo
	updateAt    time.Time
)

// checkForUpdate queries GitHub releases. The repo is private today,
// so 401/403/404 are a normal "no public release" answer, never an
// error the UI has to handle.
func checkForUpdate(force bool) updateInfo {
	updateMu.Lock()
	if !force && updateCache != nil && time.Since(updateAt) < time.Hour {
		cached := *updateCache
		updateMu.Unlock()
		return cached
	}
	updateMu.Unlock()

	info := updateInfo{OK: true, CurrentVersion: version, CheckedAt: time.Now().Format(time.RFC3339)}
	client := &http.Client{Timeout: 8 * time.Second}
	req, err := http.NewRequest(http.MethodGet, githubAPIBase+"/repos/jahirulstudio/BoltDM/releases/latest", nil)
	if err == nil {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "BoltDM/"+version)
		var resp *http.Response
		resp, err = client.Do(req)
		if err == nil {
			defer resp.Body.Close()
			switch {
			case resp.StatusCode == http.StatusOK:
				var rel struct {
					TagName     string `json:"tag_name"`
					HTMLURL     string `json:"html_url"`
					PublishedAt string `json:"published_at"`
					Body        string `json:"body"`
					Assets      []struct {
						Name string `json:"name"`
						URL  string `json:"browser_download_url"`
						Size int64  `json:"size"`
					} `json:"assets"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel) == nil {
					info.LatestVersion = strings.TrimPrefix(rel.TagName, "v")
					info.ReleaseURL = rel.HTMLURL
					info.PublishedAt = rel.PublishedAt
					info.Notes = rel.Body
					info.UpdateAvailable = compareVersions(info.LatestVersion, version) > 0
					for _, a := range rel.Assets {
						info.Assets = append(info.Assets, map[string]any{"name": a.Name, "url": a.URL, "size": a.Size})
					}
				} else {
					info.Note = "Could not read the latest release info."
				}
			case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
				info.Note = "No public release found (the BoltDM repository may be private)."
			default:
				info.Note = fmt.Sprintf("Update check answered HTTP %d.", resp.StatusCode)
			}
		}
	}
	if err != nil {
		info.Note = "Update check could not reach GitHub."
	}
	updateMu.Lock()
	cached := info
	updateCache = &cached
	updateAt = time.Now()
	updateMu.Unlock()
	return info
}

func handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	if r.Method == http.MethodPost {
		body, _ := readJSONBody(r)
		if b, ok := boolField(body, "force"); ok && b {
			force = true
		}
	}
	sendJSON(w, http.StatusOK, checkForUpdate(force))
}

// ------------------------------------------------------- health/stats/about

func handleHealth(w http.ResponseWriter, r *http.Request) {
	aria2Mu.Lock()
	ready, ver, errText := aria2Ready, aria2Ver, aria2Err
	aria2Mu.Unlock()
	_, videoErr := ytdlpBinary()
	s := getSettings()
	_, dirErr := os.Stat(s.DownloadDir)
	sendJSON(w, http.StatusOK, map[string]any{
		"ok": true, "app": "BoltDM", "appVersion": version,
		"uptimeSeconds": int64(time.Since(appStartTime).Seconds()),
		"time":          time.Now().Format(time.RFC3339),
		"aria2":         map[string]any{"running": aria2Running(), "ready": ready, "version": ver, "error": errText},
		"videoEngine":   videoErr == nil,
		"downloadDir":   s.DownloadDir, "downloadDirOk": dirErr == nil,
		"scheduler":        schedulerState(),
		"clipboardMonitor": s.ClipboardMonitor,
		"extensionId":      extensionID,
	})
}

func computeStats(views []downloadView, history []historyEntry, now time.Time) map[string]any {
	byStatus := map[string]int{}
	byCategory := map[string]int{}
	var totalSpeed int64
	active := 0
	for _, d := range views {
		byStatus[d.Status]++
		byCategory[categoryFor(d.Name, "", false)]++
		if d.Status == "active" {
			active++
			totalSpeed += d.DownloadSpeed
		}
	}
	// Today = history completions dated today, plus live complete
	// rows not yet recorded (e.g. finished before this upgrade).
	today := now.Format("2006-01-02")
	seen := map[string]bool{}
	todayCount := 0
	var todayBytes int64
	for _, e := range history {
		if e.Status != "complete" {
			continue
		}
		seen[e.GID] = true
		if strings.HasPrefix(e.CompletedAt, today) {
			todayCount++
			todayBytes += e.Size
		}
	}
	for _, d := range views {
		if d.Status == "complete" && !seen[d.GID] {
			todayCount++
			todayBytes += d.TotalLength
		}
	}
	return map[string]any{
		"ok": true, "active": active, "totalSpeed": totalSpeed,
		"waiting": byStatus["waiting"], "paused": byStatus["paused"],
		"complete": byStatus["complete"], "error": byStatus["error"],
		"total": len(views), "byStatus": byStatus, "byCategory": byCategory,
		"todayCompleted": todayCount, "todayBytes": todayBytes,
		"historyTotal": len(history),
	}
}

func handleStats(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, http.StatusOK, computeStats(allDownloadViews(), historySnapshot(), time.Now()))
}

func handleAbout(w http.ResponseWriter, r *http.Request) {
	aria2Mu.Lock()
	ver := aria2Ver
	aria2Mu.Unlock()
	sendJSON(w, http.StatusOK, map[string]any{
		"ok": true, "app": "BoltDM", "version": version,
		"developer": devName, "studio": devStudio,
		"links": map[string]string{
			"github":   devGitHub,
			"facebook": devFacebook,
			"telegram": devTelegram,
			"repo":     "https://github.com/jahirulstudio/BoltDM",
		},
		"extensionId": extensionID,
		"engines":     map[string]any{"aria2": ver},
		"description": "Fast download manager with browser integration, video downloads and IDM-style queues.",
	})
}

func handleOpenManager(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	go openUI()
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// -------------------------------------------------------------------- batch

type batchItem struct {
	body map[string]any
	url  string
}

// parseBatchItems accepts {items:[{url,...}]}, {urls:[...]} and
// {text:"one link per line"} (also comma/space separated), dedupes
// within the batch and caps at 200 like before.
func parseBatchItems(body map[string]any) []batchItem {
	var items []batchItem
	seen := map[string]bool{}
	add := func(one map[string]any) {
		u := strings.TrimSpace(strField(one, "url"))
		if u == "" {
			return
		}
		key := normalizeForDuplicate(u)
		if seen[key] {
			return
		}
		seen[key] = true
		one["url"] = u
		items = append(items, batchItem{body: one, url: u})
	}
	if raw, ok := body["items"].([]any); ok {
		for _, v := range raw {
			if m, ok := v.(map[string]any); ok {
				one := map[string]any{}
				for k, val := range m {
					one[k] = val
				}
				for _, k := range []string{"referer", "cookies", "userAgent", "force"} {
					if _, has := one[k]; !has {
						if val, has := body[k]; has {
							one[k] = val
						}
					}
				}
				add(one)
			} else if s, ok := v.(string); ok {
				add(map[string]any{"url": s})
			}
		}
	}
	if raw, ok := body["urls"].([]any); ok {
		for _, v := range raw {
			if s, ok := v.(string); ok {
				one := map[string]any{"url": s}
				for _, k := range []string{"referer", "cookies", "userAgent", "force"} {
					if val, has := body[k]; has {
						one[k] = val
					}
				}
				add(one)
			}
		}
	}
	if text := strField(body, "text"); text != "" {
		for _, field := range strings.FieldsFunc(text, func(r rune) bool {
			return r == '\n' || r == '\r' || r == ',' || r == '\t' || r == ' '
		}) {
			add(map[string]any{"url": field})
		}
	}
	if len(items) > 200 {
		items = items[:200]
	}
	return items
}

// ------------------------------------------------------------ image/no-URI

// isImageDownload recognises image adds for the #7 fallback.
func isImageDownload(filename, contentType, rawURL string) bool {
	if strings.HasPrefix(strings.ToLower(contentType), "image/") {
		return true
	}
	name := filename
	if name == "" {
		name = nameFromURI(rawURL)
	}
	return categoryFor(name, "", false) == "Images"
}

// normalizeDownloadURL percent-encodes characters aria2 rejects in
// image/CDN links (spaces, non-ASCII, quotes) byte-by-byte, without
// reordering query parameters or double-encoding existing %XX
// sequences, so signed URLs keep their exact shape.
func normalizeDownloadURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if _, err := url.Parse(raw); err != nil {
		return raw
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= 0x20 || c >= 0x7f || strings.ContainsRune("<>\"{}|\\^`", rune(c)) {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

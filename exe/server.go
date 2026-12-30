package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", handleRoot)
	mux.HandleFunc("/api/session", handleSession)
	mux.HandleFunc("/api/status", handleStatus)
	mux.HandleFunc("/api/downloads", handleDownloads)
	mux.HandleFunc("/api/settings", handleSettings)
	mux.HandleFunc("/api/add", handleAdd)
	mux.HandleFunc("/api/add-batch", handleAddBatch)
	mux.HandleFunc("/api/folder-pick", handleFolderPick)
	mux.HandleFunc("/api/site-grab", handleSiteGrab)
	mux.HandleFunc("/api/update/install", handleUpdateInstall)
	mux.HandleFunc("/api/pause-all", handlePauseAll)
	mux.HandleFunc("/api/resume-all", handleResumeAll)
	mux.HandleFunc("/api/archive/list", handleArchiveList)
	mux.HandleFunc("/api/archive/extract", handleArchiveExtract)
	mux.HandleFunc("/api/open-path", handleOpenPath)
	mux.HandleFunc("/logo.png", handleLogo)
	mux.HandleFunc("/favicon.ico", handleLogo)
	mux.HandleFunc("/fonts/", handleFont)
	mux.HandleFunc("/api/pause", func(w http.ResponseWriter, r *http.Request) { handleGidAction(w, r, "pause") })
	mux.HandleFunc("/api/resume", func(w http.ResponseWriter, r *http.Request) { handleGidAction(w, r, "resume") })
	mux.HandleFunc("/api/remove", func(w http.ResponseWriter, r *http.Request) { handleGidAction(w, r, "remove") })
	mux.HandleFunc("/api/shutdown", handleShutdown)
	mux.HandleFunc("/api/video/formats", handleVideoFormats)
	mux.HandleFunc("/api/video/download", handleVideoDownload)
	mux.HandleFunc("/api/video/playlist", handleVideoPlaylist)
	mux.HandleFunc("/api/video/playlist-download", handlePlaylistDownload)
	mux.HandleFunc("/api/video/update", handleVideoUpdate)
	mux.HandleFunc("/api/probe", handleProbe)
	mux.HandleFunc("/api/open-file", handleOpenFile)
	mux.HandleFunc("/api/open-folder", handleOpenFolder)
	mux.HandleFunc("/api/clear-history", handleClearHistory)
	// v2.3 backend surface.
	mux.HandleFunc("/api/health", handleHealth)
	mux.HandleFunc("/api/about", handleAbout)
	mux.HandleFunc("/api/stats", handleStats)
	mux.HandleFunc("/api/history", handleHistory)
	mux.HandleFunc("/api/downloads/search", handleHistory)
	mux.HandleFunc("/api/categories", handleCategories)
	mux.HandleFunc("/api/scheduler", handleScheduler)
	mux.HandleFunc("/api/update/check", handleUpdateCheck)
	mux.HandleFunc("/api/checksum", handleChecksum)
	mux.HandleFunc("/api/defender/scan", handleDefenderScan)
	mux.HandleFunc("/api/defender/status", handleDefenderStatus)
	mux.HandleFunc("/api/clipboard", handleClipboard)
	mux.HandleFunc("/api/clipboard/clear", handleClipboardClear)
	mux.HandleFunc("/api/clipboard/download", handleClipboardDownload)
	mux.HandleFunc("/api/extension/pair", handleExtensionPair)
	mux.HandleFunc("/api/extension/unpair", handleExtensionUnpair)
	mux.HandleFunc("/api/extension/paired", handleExtensionPaired)
	mux.HandleFunc("/api/open-manager", handleOpenManager)
	return originGuard(mux)
}

// originGuard keeps websites out of the local API. Only the BoltDM
// extension, the manager page itself, and non-browser local callers
// (no Origin header) may use the API. A random website the user
// visits must never be able to start downloads or shut the app down.
func originGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// DNS-rebinding defense: a hostile site can make its own
		// domain resolve to 127.0.0.1, but it cannot fake the Host
		// header the browser sends. Only our own loopback names
		// may talk to this server.
		host := r.Host
		if host != "127.0.0.1:16800" && host != "localhost:16800" {
			log.Printf("blocked API request with foreign Host %q (%s %s)", host, r.Method, r.URL.Path)
			sendError(w, http.StatusForbidden, "This API only accepts requests from BoltDM itself.")
			return
		}
		// The manager page must never be framed or sniffed into
		// another content type by a hostile page.
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		origin := r.Header.Get("Origin")
		if !allowedOrigin(origin) {
			log.Printf("blocked API request from origin %s (%s %s)", origin, r.Method, r.URL.Path)
			sendError(w, http.StatusForbidden, "This API only accepts requests from BoltDM itself.")
			return
		}
		if strings.HasPrefix(origin, "chrome-extension://") || strings.HasPrefix(origin, "moz-extension://") {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-BoltDM-Token, X-BoltDM-Extension-Id, X-BoltDM-Extension-Version")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Per-session token on every API route except the session
		// handshake itself (already origin-gated above).
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/session" &&
			r.URL.Path != "/api/status" && r.URL.Path != "/api/health" && !validAPIToken(r) {
			sendError(w, http.StatusUnauthorized, "BoltDM session token required.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func sendJSON(w http.ResponseWriter, code int, obj any) {
	body, _ := json.Marshal(obj)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func sendError(w http.ResponseWriter, code int, msg string) {
	if msg == "" {
		msg = "Unknown error."
	}
	sendJSON(w, code, map[string]any{"ok": false, "error": msg})
}

func readJSONBody(r *http.Request) (map[string]any, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1024*1024))
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, nil
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	return body, nil
}

func strField(body map[string]any, key string) string {
	if v, ok := body[key].(string); ok {
		return v
	}
	return ""
}

func handleLogo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "max-age=86400")
	_, _ = w.Write(iconPNG)
}

func handleFont(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/fonts/")
	data, ok := uiFonts[name]
	if !ok {
		sendError(w, http.StatusNotFound, "Not found.")
		return
	}
	w.Header().Set("Content-Type", "font/woff2")
	w.Header().Set("Cache-Control", "max-age=86400")
	_, _ = w.Write(data)
}

func handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" && r.URL.Path != "/ui.html" {
		sendError(w, http.StatusNotFound, "Not found: "+r.Method+" "+r.URL.Path)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	page := strings.Replace(string(uiHTML), "__BOLTDM_TOKEN__", apiToken(), 1)
	_, _ = w.Write([]byte(page))
}

func handleSession(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "token": apiToken()})
}

func handleStatus(w http.ResponseWriter, r *http.Request) {
	var active, waiting, stopped, totalSpeed int64
	aria2OK := false

	if aria2Running() {
		if raw, err := rpc("aria2.getGlobalStat"); err == nil {
			var stat struct {
				NumActive     string `json:"numActive"`
				NumWaiting    string `json:"numWaiting"`
				NumStopped    string `json:"numStopped"`
				DownloadSpeed string `json:"downloadSpeed"`
			}
			_ = json.Unmarshal(raw, &stat)
			aria2OK = true
			active = toInt(stat.NumActive)
			waiting = toInt(stat.NumWaiting)
			stopped = toInt(stat.NumStopped)
			totalSpeed = toInt(stat.DownloadSpeed)
			aria2Mu.Lock()
			aria2Ready = true
			aria2Err = ""
			aria2Mu.Unlock()
		} else {
			aria2Mu.Lock()
			aria2Ready = false
			if aria2Err == "" {
				aria2Err = "aria2 RPC is not responding: " + err.Error()
			}
			aria2Mu.Unlock()
		}
	}

	aria2Mu.Lock()
	ver := aria2Ver
	errText := aria2Err
	aria2Mu.Unlock()

	var versionOut any
	var errorOut any
	if aria2OK {
		if ver != "" {
			versionOut = ver
		}
	} else {
		if errText == "" {
			errText = "aria2c is not running."
		}
		errorOut = errText
	}

	_, videoErr := ytdlpBinary()
	resp := map[string]any{
		"ok": true, "aria2": aria2OK,
		"active": active, "waiting": waiting, "stopped": stopped,
		"totalSpeed": totalSpeed, "version": versionOut, "error": errorOut,
		"appVersion": version, "video": videoErr == nil,
	}
	sendJSON(w, http.StatusOK, resp)
}

func handleDownloads(w http.ResponseWriter, r *http.Request) {
	if !aria2Running() {
		aria2Mu.Lock()
		errText := aria2Err
		aria2Mu.Unlock()
		if errText == "" {
			errText = "aria2c is not running."
		}
		// Video jobs run on their own engine, independent of aria2.
		// Keep them listed (and pausable) even while aria2 is down,
		// instead of making them vanish behind the aria2 error.
		sendJSON(w, http.StatusOK, map[string]any{
			"downloads": append(videoJobsAsViews(), directJobsAsViews()...), "aria2": false, "error": errText,
			"aliases": aliasesSnapshot(),
		})
		return
	}
	// The manager page and popups poll this every second or two; a
	// 1-second cache keeps aria2 RPC load flat no matter how many
	// surfaces are polling.
	downloadsCacheMu.Lock()
	if time.Since(downloadsCacheAt) < time.Second && downloadsCacheBody != nil {
		body := downloadsCacheBody
		downloadsCacheMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	downloadsCacheMu.Unlock()

	downloads, err := listDownloads()
	if err != nil {
		sendError(w, http.StatusBadGateway, "Could not list downloads: "+err.Error())
		return
	}
	merged := append(append(videoJobsAsViews(), directJobsAsViews()...), downloads...)
	raw, _ := json.Marshal(map[string]any{"downloads": merged, "aliases": aliasesSnapshot()})
	downloadsCacheMu.Lock()
	downloadsCacheBody = raw
	downloadsCacheAt = time.Now()
	downloadsCacheMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

var (
	downloadsCacheMu   sync.Mutex
	downloadsCacheBody []byte
	downloadsCacheAt   time.Time
)

// handleClearHistory removes finished downloads (complete/error) from
// the list in one click. Files on disk are never touched; active and
// paused downloads stay.
func handleClearHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	removed := 0
	if aria2Running() {
		if raw := rpcOrNull("aria2.tellStopped", 0, 1000); raw != nil {
			var stopped []aria2Download
			if err := json.Unmarshal(raw, &stopped); err == nil {
				removed += len(stopped)
			}
		}
		_, _ = rpc("aria2.purgeDownloadResult")
	}
	removed += clearVideoHistory()
	removed += clearDirectHistory()
	pruneDownloadBookkeeping()
	log.Printf("download history cleared: %d entries removed (files kept)", removed)
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

// sanitizeFilename makes a server- or user-supplied name safe to
// write on Windows: path parts stripped (a hostile
// Content-Disposition must never escape the download folder),
// illegal characters replaced, trailing dots/spaces removed, and
// reserved device names (CON, AUX, COM1...) defused.
func sanitizeFilename(name string) string {
	name = baseName(strings.ReplaceAll(name, "\\", "/"))
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || strings.ContainsRune(`<>:"/|?*`, r) {
			b.WriteRune('_')
		} else {
			b.WriteRune(r)
		}
	}
	name = strings.TrimRight(strings.TrimSpace(b.String()), ". ")
	if name == "" || name == "." || name == ".." {
		return ""
	}
	stem := name
	if ext := filepath.Ext(name); ext != "" {
		stem = strings.TrimSuffix(name, ext)
	}
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		name = "_" + name
	}
	if len(name) > 180 {
		ext := filepath.Ext(name)
		keep := 180 - len(ext)
		if keep < 1 {
			keep = 1
		}
		name = strings.TrimRight(name[:keep], ". ") + ext
	}
	return name
}

const defaultBrowserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

func buildHeaders(body map[string]any) []string {
	var headers []string
	// Present as the browser, not as aria2: some servers refuse
	// or throttle the default aria2 user agent. The extension
	// sends the real Chrome UA when it can.
	ua := strings.TrimSpace(strField(body, "userAgent"))
	if ua == "" {
		ua = defaultBrowserUA
	}
	headers = append(headers, "User-Agent: "+ua)
	if c := strings.TrimSpace(strField(body, "cookies")); c != "" {
		headers = append(headers, "Cookie: "+c)
	}
	if ref := strings.TrimSpace(strField(body, "referer")); ref != "" {
		headers = append(headers, "Referer: "+ref)
	}
	switch h := body["headers"].(type) {
	case []any:
		for _, item := range h {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				headers = append(headers, strings.TrimSpace(s))
			}
		}
	case map[string]any:
		for k, v := range h {
			if s := strings.TrimSpace(toString(v)); s != "" {
				headers = append(headers, k+": "+s)
			}
		}
	}
	return headers
}

func toString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		raw, _ := json.Marshal(t)
		return string(raw)
	}
}

// rewriteDownloadURL turns share-page links that have a known
// direct-download form into that form (Dropbox share links serve
// an HTML preview unless dl=1).
func rewriteDownloadURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	if host == "dropbox.com" || host == "www.dropbox.com" {
		q := u.Query()
		if q.Get("dl") != "1" {
			q.Set("dl", "1")
			q.Del("raw")
			u.RawQuery = q.Encode()
			return u.String()
		}
	}
	return raw
}

func handleAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	target := strings.TrimSpace(strField(body, "url"))
	if target == "" {
		sendError(w, http.StatusBadRequest, "A download url is required.")
		return
	}

	if err := validateDownloadURL(target); err != nil {
		sendError(w, http.StatusBadRequest, err.Error())
		return
	}
	gid, dupGid, dupName, status, errMsg := addOneDownload(body)
	if dupGid != "" {
		if getSettings().DuplicateBehavior == "skip" {
			sendJSON(w, http.StatusOK, map[string]any{
				"ok": true, "duplicate": true, "skipped": true, "gid": dupGid, "name": dupName,
			})
			return
		}
		sendJSON(w, http.StatusOK, map[string]any{
			"ok": false, "duplicate": true, "gid": dupGid, "name": dupName,
			"error": "This link is already in your download list.",
		})
		return
	}
	if errMsg != "" {
		sendError(w, status, errMsg)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": gid})
}

// addOneDownload is the shared add path for single and batch adds.
// It returns either a gid, a duplicate marker, or an error.
func addOneDownload(body map[string]any) (gid, dupGid, dupName string, status int, errMsg string) {
	target := normalizeDownloadURL(rewriteDownloadURL(strings.TrimSpace(strField(body, "url"))))
	if err := validateDownloadURL(target); err != nil {
		return "", "", "", http.StatusBadRequest, err.Error()
	}
	if force, _ := body["force"].(bool); !force && getSettings().DuplicateBehavior != "allow" {
		if dg, dn, found := findDuplicate(target); found {
			return "", dg, dn, http.StatusOK, ""
		}
	}

	// Video page links go to the video engine at the configured
	// default quality (0 = best, the pre-2.3 behaviour).
	if isVideoPageURL(target) {
		job, err := startVideoJob(target, "bv*+ba/b", getSettings().DefaultVideoQuality, false, strField(body, "cookies"), "", 0)
		if err != nil {
			return "", "", "", http.StatusServiceUnavailable, err.Error()
		}
		return "v-" + job.ID, "", "", http.StatusOK, ""
	}
	s := getSettings()
	ensureDir(s.DownloadDir)
	fn := sanitizeFilename(strField(body, "filename"))
	dir := categoryDirFor(s.DownloadDir, fn, strField(body, "contentType"), false, target)

	// POST form downloads cannot go through aria2; the direct
	// engine replays the captured form body. This path also works
	// while aria2 is down.
	if postData := strField(body, "postData"); postData != "" {
		if fn == "" {
			fn = nameFromURI(target)
		}
		gid := startDirectDownload(&addInfo{
			url: target, headers: buildHeaders(body), out: fn, dir: dir, postData: postData,
		})
		return gid, "", "", http.StatusOK, ""
	}

	if !aria2Running() {
		aria2Mu.Lock()
		errText := aria2Err
		aria2Mu.Unlock()
		if errText == "" {
			errText = "aria2c is not running."
		}
		return "", "", "", http.StatusServiceUnavailable, errText
	}
	connections := strconv.Itoa(connectionsForHost(s.Connections, target))
	options := map[string]any{
		"dir":                       dir,
		"split":                     connections,
		"max-connection-per-server": connections,
		"min-split-size":            "1M",
		"continue":                  "true",
	}
	if getSettings().ScheduleEnabled && !scheduleWindowOpen(getSettings(), time.Now()) {
		options["pause"] = "true" // timed queue: starts when the window opens
	}
	if fn == "" {
		// Always name the file ourselves: a server-chosen name
		// (Content-Disposition) must never decide the path.
		fn = sanitizeFilename(nameFromURI(target))
		if fn == "" {
			fn = "download"
		}
	}
	// Never silently overwrite a finished file with the same
	// name: use "name (1).ext", IDM-style. A partial file with
	// an aria2 control file is ours to resume.
	options["out"] = uniqueOutName(dir, fn)
	if headers := buildHeaders(body); len(headers) > 0 {
		options["header"] = headers
	}

	raw, err := rpc("aria2.addUri", []string{target}, options)
	var newGid string
	if err == nil {
		_ = json.Unmarshal(raw, &newGid)
	}
	if err != nil || newGid == "" {
		// #7: image links aria2 refuses (no-URI / bad range on a
		// CDN) fall back to the direct engine instead of failing.
		if isImageDownload(fn, strField(body, "contentType"), target) {
			out, _ := options["out"].(string)
			log.Printf("aria2 add failed for image %s (%v); direct fallback", redactURL(target), err)
			gid := startDirectDownload(&addInfo{url: target, headers: buildHeaders(body), out: out, dir: dir})
			return gid, "", "", http.StatusOK, ""
		}
		if err != nil {
			return "", "", "", http.StatusBadGateway, "aria2 could not add the download: " + err.Error()
		}
		return "", "", "", http.StatusBadGateway, "aria2 did not return a download id."
	}
	if newGid != "" {
		headers, _ := options["header"].([]string)
		out, _ := options["out"].(string)
		recordAdd(newGid, &addInfo{url: target, headers: headers, out: out, dir: dir})
	}
	return newGid, "", "", http.StatusOK, ""
}

// handleAddBatch adds many links at once (#24): {items:[{url,...}]},
// {urls:[...]} or {text:"one per line"}. Per-item results are
// returned alongside the original added/duplicates/failed counts.
func handleAddBatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	items := parseBatchItems(body)
	if len(items) == 0 {
		sendError(w, http.StatusBadRequest, "No links found.")
		return
	}
	added, duplicates, failed := 0, 0, 0
	results := make([]map[string]any, 0, len(items))
	for _, item := range items {
		gid, dupGid, dupName, _, errMsg := addOneDownload(item.body)
		switch {
		case gid != "":
			added++
			results = append(results, map[string]any{"url": item.url, "ok": true, "gid": gid})
		case dupGid != "":
			duplicates++
			results = append(results, map[string]any{"url": item.url, "ok": false, "duplicate": true, "gid": dupGid, "name": dupName})
		default:
			failed++
			results = append(results, map[string]any{"url": item.url, "ok": false, "error": errMsg})
		}
	}
	sendJSON(w, http.StatusOK, map[string]any{
		"ok": true, "added": added, "duplicates": duplicates, "failed": failed,
		"total": len(items), "results": results,
	})
}

// uniqueOutName returns a filename that does not clobber an existing
// finished file in dir.
// reservedNames guards the gap between picking a unique name and
// the file appearing on disk: two downloads added in the same
// moment with the same filename must not both pick the same name.
// Reservations expire after 60 seconds, by which time the file
// exists and the disk check takes over.
var (
	reservedMu    sync.Mutex
	reservedNames = map[string]time.Time{}
)

func nameReserved(dir, name string) bool {
	reservedMu.Lock()
	defer reservedMu.Unlock()
	key := dir + "\x00" + name
	at, ok := reservedNames[key]
	if !ok {
		return false
	}
	if time.Since(at) > 60*time.Second {
		delete(reservedNames, key)
		return false
	}
	return true
}

func reserveName(dir, name string) {
	reservedMu.Lock()
	reservedNames[dir+"\x00"+name] = time.Now()
	reservedMu.Unlock()
}

func uniqueOutName(dir, name string) string {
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
		if _, err := os.Stat(filepath.Join(dir, candidate+".aria2")); err == nil {
			return candidate
		}
		if _, err := os.Stat(filepath.Join(dir, candidate+".jdm-part")); err == nil {
			return candidate
		}
		candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
}

// findDuplicate reports whether the same URL is already in the
// download list (any engine), IDM-style.
// normalizeForDuplicate makes the same video reached through
// different URL shapes (youtu.be vs watch?v=, tracking params)
// count as one download.
func normalizeForDuplicate(raw string) string {
	raw = strings.TrimSpace(raw)
	if id := youtubeVideoID(raw); id != "" {
		return "youtube:" + id
	}
	if u, err := url.Parse(raw); err == nil {
		q := u.Query()
		for _, p := range []string{"si", "feature", "utm_source", "utm_medium", "utm_campaign", "fbclid", "gclid"} {
			q.Del(p)
		}
		u.RawQuery = q.Encode()
		u.Fragment = ""
		return u.String()
	}
	return raw
}

func findDuplicate(target string) (string, string, bool) {
	normalized := normalizeForDuplicate(target)
	if downloads, err := listDownloads(); err == nil {
		for _, d := range downloads {
			if normalizeForDuplicate(d.URL) == normalized && d.Status != "removed" {
				return d.GID, d.Name, true
			}
		}
	}
	for _, d := range videoJobsAsViews() {
		if normalizeForDuplicate(d.URL) == normalized {
			return d.GID, d.Name, true
		}
	}
	for _, d := range directJobsAsViews() {
		if normalizeForDuplicate(d.URL) == normalized {
			return d.GID, d.Name, true
		}
	}
	return "", "", false
}

func handleGidAction(w http.ResponseWriter, r *http.Request, action string) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	gid := strings.TrimSpace(strField(body, "gid"))
	if gid == "" {
		sendError(w, http.StatusBadRequest, "A gid is required.")
		return
	}
	if strings.HasPrefix(gid, "v-") {
		deleteFile, _ := body["deleteFile"].(bool)
		if err := videoJobAction(strings.TrimPrefix(gid, "v-"), action, deleteFile); err != nil {
			sendError(w, http.StatusBadGateway, "video "+action+" failed: "+err.Error())
			return
		}
		sendJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": gid})
		return
	}
	if strings.HasPrefix(gid, "d-") {
		deleteFile, _ := body["deleteFile"].(bool)
		if err := directJobAction(strings.TrimPrefix(gid, "d-"), action, deleteFile); err != nil {
			sendError(w, http.StatusBadGateway, "download "+action+" failed: "+err.Error())
			return
		}
		sendJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": gid})
		return
	}
	if !aria2Running() {
		sendError(w, http.StatusServiceUnavailable, "aria2c is not running.")
		return
	}

	switch action {
	case "pause":
		_, err = rpc("aria2.pause", gid)
	case "resume":
		// An errored download cannot be unpaused; re-add it (the
		// range-error ladder applies when that was the failure).
		if lastErrorFor(gid) != "" {
			var newGid string
			newGid, err = retryDownload(gid)
			if err == nil {
				sendJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": newGid})
				return
			}
		} else {
			_, err = rpc("aria2.unpause", gid)
		}
	case "remove":
		deleteFile, _ := body["deleteFile"].(bool)
		err = removeDownload(gid, deleteFile)
	}
	if err != nil {
		sendError(w, http.StatusBadGateway, "aria2 "+action+" failed: "+err.Error())
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": gid})
}

func handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		sendJSON(w, http.StatusOK, settingsResponse(getSettings()))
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
	s, autostart, policyChanged, errMsg := applySettingsBody(body)
	if errMsg != "" {
		sendError(w, http.StatusBadRequest, errMsg)
		return
	}
	if autostart != nil {
		setAutostart(*autostart)
	}
	if policyChanged {
		ensureExtensionAllowlist()
	}
	if aria2Running() {
		connections := strconv.Itoa(s.Connections)
		rpcOrNull("aria2.changeGlobalOption", map[string]any{
			"split":                     connections,
			"max-connection-per-server": connections,
			"dir":                       s.DownloadDir,
			"max-concurrent-downloads":  strconv.Itoa(clampConcurrent(s.MaxConcurrent)),
		})
	}
	sendJSON(w, http.StatusOK, settingsResponse(s))
}

func handleShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	// Shutdown comes from two legitimate places: the manager page's
	// Shutdown button (a browser request from this origin) and a newer
	// build taking over (it names its version in a header). An older
	// build's takeover attempt carries neither proof and is refused, so
	// launching an old exe by mistake can never displace this version.
	if takeoverVersion := r.Header.Get("X-JDM-Takeover-Version"); takeoverVersion != "" {
		if compareVersions(takeoverVersion, version) <= 0 {
			sendError(w, http.StatusForbidden, "A newer BoltDM version is running.")
			return
		}
	} else {
		origin := r.Header.Get("Origin")
		referer := r.Header.Get("Referer")
		if origin != "http://127.0.0.1:16800" && !strings.HasPrefix(referer, uiURL) {
			sendError(w, http.StatusForbidden, "Shutdown refused. Use the manager page Shutdown button or tray Exit.")
			return
		}
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
	go func() {
		time.Sleep(80 * time.Millisecond)
		shutdownAndExit()
	}()
}

// ---------------------------------------------------------------- video API

func handleVideoFormats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	target := strings.TrimSpace(strField(body, "url"))
	if target == "" {
		sendError(w, http.StatusBadRequest, "A video page url is required.")
		return
	}

	if err := validateDownloadURL(target); err != nil {
		sendError(w, http.StatusBadRequest, err.Error())
		return
	}
	title, duration, qualities, err := fetchVideoFormats(target, strField(body, "cookies"))
	if err != nil {
		sendError(w, http.StatusBadGateway, friendlyVideoError(err.Error(), err))
		return
	}
	resp := map[string]any{
		"ok": true, "title": title, "duration": duration, "qualities": qualities,
	}
	if playlistIDOf(target) != "" {
		if plTitle, entries, plErr := fetchPlaylist(target, strField(body, "cookies")); plErr == nil && len(entries) > 1 {
			resp["playlistTitle"] = plTitle
			resp["playlistCount"] = len(entries)
		}
	}
	sendJSON(w, http.StatusOK, resp)
}

func handleVideoPlaylist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	target := strings.TrimSpace(strField(body, "url"))
	if target == "" {
		sendError(w, http.StatusBadRequest, "A playlist url is required.")
		return
	}

	if err := validateDownloadURL(target); err != nil {
		sendError(w, http.StatusBadRequest, err.Error())
		return
	}
	title, entries, err := fetchPlaylist(target, strField(body, "cookies"))
	if err != nil {
		sendError(w, http.StatusBadGateway, friendlyVideoError(err.Error(), err))
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "title": title, "entries": entries})
}

func handlePlaylistDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	target := strings.TrimSpace(strField(body, "url"))
	if target == "" {
		sendError(w, http.StatusBadRequest, "A playlist url is required.")
		return
	}

	if err := validateDownloadURL(target); err != nil {
		sendError(w, http.StatusBadRequest, err.Error())
		return
	}
	_, entries, err := fetchPlaylist(target, strField(body, "cookies"))
	if err != nil {
		sendError(w, http.StatusBadGateway, friendlyVideoError(err.Error(), err))
		return
	}
	heightFloat, _ := body["height"].(float64)
	audioOnly, _ := body["audioOnly"].(bool)
	// Optional selection: entry URLs the user kept checked.
	selected := map[string]bool{}
	if raw, ok := body["selected"].([]any); ok {
		for _, v := range raw {
			if s, ok := v.(string); ok {
				selected[s] = true
			}
		}
	}
	spec := "bv*+ba/b"
	if audioOnly {
		spec = "ba/b"
	}
	started := 0
	skipped := 0
	for _, e := range entries {
		if len(selected) > 0 && !selected[e.URL] {
			continue
		}
		if _, _, dup := findDuplicate(e.URL); dup {
			skipped++
			continue
		}
		if _, err := startVideoJob(e.URL, spec, int(heightFloat), audioOnly, strField(body, "cookies"), e.Title, 0); err != nil {
			sendError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		started++
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "started": started, "skipped": skipped})
}

func handleVideoDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	target := strings.TrimSpace(strField(body, "url"))
	if target == "" {
		sendError(w, http.StatusBadRequest, "A video page url is required.")
		return
	}

	if err := validateDownloadURL(target); err != nil {
		sendError(w, http.StatusBadRequest, err.Error())
		return
	}
	if force, _ := body["force"].(bool); !force && getSettings().DuplicateBehavior != "allow" {
		if dupGid, dupName, found := findDuplicate(target); found {
			if getSettings().DuplicateBehavior == "skip" {
				sendJSON(w, http.StatusOK, map[string]any{
					"ok": true, "duplicate": true, "skipped": true, "gid": dupGid, "name": dupName,
				})
				return
			}
			sendJSON(w, http.StatusOK, map[string]any{
				"ok": false, "duplicate": true, "gid": dupGid, "name": dupName,
				"error": "This video is already in your download list.",
			})
			return
		}
	}
	audioOnly, _ := body["audioOnly"].(bool)
	heightFloat, _ := body["height"].(float64)
	if heightFloat == 0 && strField(body, "formatSpec") == "" && !audioOnly {
		heightFloat = float64(getSettings().DefaultVideoQuality)
	}
	approxFloat, _ := body["approxBytes"].(float64)
	job, err := startVideoJob(target, strings.TrimSpace(strField(body, "formatSpec")),
		int(heightFloat), audioOnly, strField(body, "cookies"), strings.TrimSpace(strField(body, "title")), int64(approxFloat))
	if err != nil {
		sendError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": "v-" + job.ID})
}

func handleVideoUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	summary, err := updateVideoEngine()
	if err != nil {
		sendError(w, http.StatusBadGateway, "video engine update failed: "+err.Error()+" "+summary)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "message": summary})
}

// handleProbe asks the server for a file's size and name without downloading
// it, so the confirmation popup can show IDM-style file info before Start.
func handleProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	target := strings.TrimSpace(strField(body, "url"))
	if target == "" {
		sendError(w, http.StatusBadRequest, "A download url is required.")
		return
	}

	if err := validateDownloadURL(target); err != nil {
		sendError(w, http.StatusBadRequest, err.Error())
		return
	}
	size, filename, contentType, resumable := probeURL(rewriteDownloadURL(target), body)
	// Show the folder the file will really land in (category
	// folder included), not just the base download folder.
	saveDir := categoryDirFor(getSettings().DownloadDir, filename, contentType, false, target)
	sendJSON(w, http.StatusOK, map[string]any{
		"ok": true, "size": size, "filename": filename, "contentType": contentType,
		"downloadDir": saveDir, "resumable": resumable,
	})
}

func probeURL(target string, body map[string]any) (int64, string, string, bool) {
	client := &http.Client{Timeout: 15 * time.Second}
	headers := buildHeaders(body)
	try := func(method string, rangeHeader bool) (*http.Response, error) {
		req, err := http.NewRequest(method, target, nil)
		if err != nil {
			return nil, err
		}
		for _, h := range headers {
			if k, v, ok := strings.Cut(h, ":"); ok {
				req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
			}
		}
		if req.Header.Get("User-Agent") == "" {
			req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36")
		}
		// Browser-like Accept headers: some CDNs reject bare
		// probe requests that do not look like a browser.
		if req.Header.Get("Accept") == "" {
			req.Header.Set("Accept", "*/*")
		}
		if req.Header.Get("Accept-Language") == "" {
			req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		}
		if rangeHeader {
			req.Header.Set("Range", "bytes=0-0")
		}
		return client.Do(req)
	}
	resp, err := try(http.MethodHead, false)
	if err != nil || resp.StatusCode >= 400 {
		if resp != nil {
			resp.Body.Close()
		}
		resp, err = try(http.MethodGet, true)
		if err != nil {
			return 0, "", "", false
		}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	var size int64
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.LastIndex(cr, "/"); i >= 0 {
			size, _ = strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64)
		}
	}
	if size == 0 && resp.ContentLength > 0 && resp.StatusCode != http.StatusPartialContent {
		size = resp.ContentLength
	}
	filename := filenameFromDisposition(resp.Header.Get("Content-Disposition"))
	if filename == "" {
		if u, err := url.Parse(resp.Request.URL.String()); err == nil {
			filename = nameFromURI(u.String())
		}
	}
	resumable := resp.StatusCode == http.StatusPartialContent ||
		strings.Contains(strings.ToLower(resp.Header.Get("Accept-Ranges")), "bytes")
	return size, sanitizeFilename(filename), resp.Header.Get("Content-Type"), resumable
}

func filenameFromDisposition(cd string) string {
	if cd == "" {
		return ""
	}
	for _, part := range strings.Split(cd, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "filename*=") {
			// RFC 5987: charset'lang'value, percent-encoded.
			v := strings.Trim(part[len("filename*="):], "\"")
			if i := strings.Index(v, "''"); i >= 0 {
				v = v[i+2:]
			} else if parts := strings.SplitN(v, "'", 3); len(parts) == 3 {
				v = parts[2]
			}
			if dec, err := url.PathUnescape(v); err == nil {
				return dec
			}
			return v
		}
		if strings.HasPrefix(strings.ToLower(part), "filename=") {
			return strings.Trim(part[len("filename="):], "\"")
		}
	}
	return ""
}

// resolveGidPath returns the downloaded file path for a gid, for the
// Open File / Open Folder actions.
func resolveGidPath(gid string) (string, error) {
	p, err := resolveGidPathRaw(gid)
	if err != nil {
		return "", err
	}
	// aria2 and yt-dlp paths can mix / and \ separators; Explorer
	// /select with a malformed path opens the Home folder instead
	// of the file. Normalize to one clean native path.
	p = filepath.Clean(p)
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return "", errText("the downloaded file is missing")
	}
	return p, nil
}

func resolveGidPathRaw(gid string) (string, error) {
	gid = resolveAlias(gid)
	if strings.HasPrefix(gid, "d-") {
		return directJobPath(strings.TrimPrefix(gid, "d-"))
	}
	if strings.HasPrefix(gid, "v-") {
		videoMu.Lock()
		job := videoJobs[strings.TrimPrefix(gid, "v-")]
		videoMu.Unlock()
		if job == nil {
			return "", errText("video download not found")
		}
		p := job.FilePath
		if p == "" {
			p = job.destPath
		}
		if resolved := resolveVideoFilePath(p); resolved != "" {
			p = resolved
		}
		if p == "" {
			return "", errText("file is not ready yet")
		}
		return p, nil
	}
	raw := rpcOrNull("aria2.tellStatus", gid)
	if raw == nil {
		return "", errText("download not found")
	}
	var info aria2Download
	if err := json.Unmarshal(raw, &info); err != nil || len(info.Files) == 0 || info.Files[0].Path == "" {
		return "", errText("file is not ready yet")
	}
	return info.Files[0].Path, nil
}

type errText string

func (e errText) Error() string { return string(e) }

func handleOpenFile(w http.ResponseWriter, r *http.Request) { handleOpen(w, r, false) }
func handleOpenFolder(w http.ResponseWriter, r *http.Request) {
	handleOpen(w, r, true)
}

func handleOpen(w http.ResponseWriter, r *http.Request, reveal bool) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	gid := strings.TrimSpace(strField(body, "gid"))
	if gid == "" {
		sendError(w, http.StatusBadRequest, "A gid is required.")
		return
	}
	path, err := resolveGidPath(gid)
	if err != nil {
		log.Printf("open request for gid %s failed: %v", gid, err)
		sendError(w, http.StatusNotFound, err.Error())
		return
	}
	if _, err := os.Stat(path); err != nil {
		log.Printf("open request for gid %s: file missing on disk: %s", gid, path)
		sendError(w, http.StatusNotFound, "file not found on disk")
		return
	}
	if reveal {
		err = revealFilePath(path)
	} else {
		err = openFilePath(path)
	}
	if err != nil {
		sendError(w, http.StatusInternalServerError, "could not open: "+err.Error())
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "path": path})
}

// handleOpenPath opens a known download path directly. It is the
// notification-button fallback for when the gid no longer resolves
// (aria2 result purged, service worker restarted). Only paths
// inside the download folder are accepted.
func handleOpenPath(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	path := filepath.Clean(strings.TrimSpace(strField(body, "path")))
	base := filepath.Clean(getSettings().DownloadDir)
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		sendError(w, http.StatusForbidden, "path is outside the download folder")
		return
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		sendError(w, http.StatusNotFound, "file not found on disk")
		return
	}
	if reveal, _ := body["reveal"].(bool); reveal {
		err = revealFilePath(path)
	} else {
		err = openFilePath(path)
	}
	if err != nil {
		sendError(w, http.StatusInternalServerError, "could not open: "+err.Error())
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "path": path})
}

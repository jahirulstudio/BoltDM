package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	rpcSecret    = makeSecret()
	aria2Mu      sync.Mutex
	aria2Cmd     *exec.Cmd
	aria2Ready   bool
	aria2Err     string
	aria2Ver     string
	respawnCount int
	shuttingDown bool
	rpcSeq       atomic.Int64
)

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      string `json:"id"`
	Method  string `json:"method"`
	Params  []any  `json:"params"`
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func rpc(method string, params ...any) (json.RawMessage, error) {
	aria2Mu.Lock()
	running := aria2Cmd != nil
	errText := aria2Err
	aria2Mu.Unlock()
	if !running {
		if errText == "" {
			errText = "aria2c is not running."
		}
		return nil, fmt.Errorf("%s", errText)
	}

	all := make([]any, 0, len(params)+1)
	all = append(all, "token:"+rpcSecret)
	all = append(all, params...)
	body, _ := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      strconv.FormatInt(rpcSeq.Add(1), 10),
		Method:  method,
		Params:  all,
	})

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(
		fmt.Sprintf("http://%s:%d/jsonrpc", host, rpcPort),
		"application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var parsed rpcResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("invalid response from aria2 RPC")
	}
	if parsed.Error != nil {
		return nil, fmt.Errorf("%s", parsed.Error.Message)
	}
	return parsed.Result, nil
}

func rpcOrNull(method string, params ...any) json.RawMessage {
	raw, err := rpc(method, params...)
	if err != nil {
		return nil
	}
	return raw
}

func startAria2() {
	if _, err := os.Stat(sessionPath); os.IsNotExist(err) {
		_ = os.WriteFile(sessionPath, nil, 0o644)
	}

	bin, err := aria2Binary()
	if err != nil {
		aria2Mu.Lock()
		aria2Err = err.Error()
		aria2Mu.Unlock()
		log.Printf("%s", aria2Err)
		return
	}

	// If a stale aria2c from a previous version still holds the RPC
	// port (old secret -> RPC never responds, #36), move to a free port.
	if ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, rpcPort)); err != nil {
		if ln2, err2 := net.Listen("tcp", host+":0"); err2 == nil {
			rpcPort = ln2.Addr().(*net.TCPAddr).Port
			ln2.Close()
			log.Printf("aria2 RPC port busy; using %d instead", rpcPort)
		}
	} else {
		ln.Close()
	}
	s := getSettings()
	connections := strconv.Itoa(s.Connections)
	args := []string{
		"--enable-rpc=true",
		"--rpc-listen-all=false",
		"--rpc-listen-port=" + strconv.Itoa(rpcPort),
		"--rpc-secret=" + rpcSecret,
		"--split=" + connections,
		"--max-connection-per-server=" + connections,
		"--min-split-size=1M",
		"--continue=true",
		"--max-concurrent-downloads=" + strconv.Itoa(clampConcurrent(s.MaxConcurrent)),
		"--file-allocation=none",
		"--disk-cache=256M",
		"--enable-http-pipelining=true",
		"--retry-wait=2",
		"--max-tries=5",
		"--connect-timeout=10",
		"--timeout=30",
		"--summary-interval=0",
		"--dir=" + s.DownloadDir,
		"--save-session=" + sessionPath,
		"--input-file=" + sessionPath,
		"--save-session-interval=5",
	}

	cmd := exec.Command(bin, args...)
	hideConsole(cmd)
	logFile, _ := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if logFile != nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}

	aria2Mu.Lock()
	aria2Cmd = cmd
	aria2Mu.Unlock()

	if err := cmd.Start(); err != nil {
		aria2Mu.Lock()
		aria2Cmd = nil
		aria2Err = "aria2c failed to start: " + err.Error()
		aria2Mu.Unlock()
		log.Printf("%s", aria2Err)
		return
	}
	spawnedAt := time.Now()

	go func() {
		err := cmd.Wait()
		aria2Mu.Lock()
		if aria2Cmd == cmd {
			aria2Cmd = nil
		}
		aria2Ready = false
		down := shuttingDown
		aria2Mu.Unlock()
		if logFile != nil {
			logFile.Close()
		}
		if down {
			return
		}
		msg := "aria2c exited unexpectedly"
		if err != nil {
			msg += ": " + err.Error()
		}
		aria2Mu.Lock()
		aria2Err = msg + "."
		aria2Mu.Unlock()
		log.Printf("%s", msg)
		// Fast exit usually means the RPC port was still held by a previous
		// aria2c that is shutting down. Retry a few times.
		if time.Since(spawnedAt) < 5*time.Second {
			aria2Mu.Lock()
			respawnCount++
			n := respawnCount
			aria2Mu.Unlock()
			if n <= 6 {
				log.Printf("retrying aria2c start (%d/6)", n)
				time.Sleep(time.Second)
				aria2Mu.Lock()
				down = shuttingDown
				running := aria2Cmd != nil
				aria2Mu.Unlock()
				if !down && !running {
					startAria2()
				}
			}
		}
	}()

	go pollAria2Ready()
}

func pollAria2Ready() {
	for i := 0; i < 40; i++ {
		aria2Mu.Lock()
		down := shuttingDown
		running := aria2Cmd != nil
		aria2Mu.Unlock()
		if down || !running {
			return
		}
		raw, err := rpc("aria2.getVersion")
		if err == nil {
			var v struct {
				Version string `json:"version"`
			}
			_ = json.Unmarshal(raw, &v)
			aria2Mu.Lock()
			aria2Ready = true
			aria2Err = ""
			aria2Ver = v.Version
			respawnCount = 0
			aria2Mu.Unlock()
			log.Printf("aria2c ready (version %s)", v.Version)
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	aria2Mu.Lock()
	if aria2Cmd != nil && !shuttingDown {
		aria2Err = "aria2c started but its RPC interface did not respond."
	}
	aria2Mu.Unlock()
}

func waitForAria2(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		aria2Mu.Lock()
		ready := aria2Ready
		aria2Mu.Unlock()
		if ready {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func aria2Running() bool {
	aria2Mu.Lock()
	defer aria2Mu.Unlock()
	return aria2Cmd != nil
}

func shutdownAria2() {
	aria2Mu.Lock()
	shuttingDown = true
	cmd := aria2Cmd
	aria2Mu.Unlock()
	if cmd == nil {
		return
	}
	rpcOrNull("aria2.saveSession")
	rpcOrNull("aria2.shutdown")
	done := make(chan struct{})
	go func() {
		// cmd.Wait is owned by the monitor goroutine; poll for exit instead.
		for {
			aria2Mu.Lock()
			gone := aria2Cmd == nil
			aria2Mu.Unlock()
			if gone {
				close(done)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	aria2Mu.Lock()
	aria2Ready = false
	aria2Mu.Unlock()
}

// ---------------------------------------------------------------- downloads

type aria2File struct {
	Path string `json:"path"`
	URIs []struct {
		URI string `json:"uri"`
	} `json:"uris"`
}

type aria2Download struct {
	GID             string      `json:"gid"`
	Status          string      `json:"status"`
	TotalLength     string      `json:"totalLength"`
	CompletedLength string      `json:"completedLength"`
	DownloadSpeed   string      `json:"downloadSpeed"`
	Dir             string      `json:"dir"`
	ErrorMessage    string      `json:"errorMessage"`
	Files           []aria2File `json:"files"`
}

type downloadView struct {
	GID             string  `json:"gid"`
	Name            string  `json:"name"`
	URL             string  `json:"url"`
	Status          string  `json:"status"`
	Phase           string  `json:"phase"`
	TotalLength     int64   `json:"totalLength"`
	CompletedLength int64   `json:"completedLength"`
	DownloadSpeed   int64   `json:"downloadSpeed"`
	EtaSeconds      *int64  `json:"etaSeconds"`
	Percent         float64 `json:"percent"`
	Dir             string  `json:"dir"`
	FilePath        string  `json:"filePath"`
	ErrorMessage    string  `json:"errorMessage"`
	SourceURL       string  `json:"sourceUrl"`
}

func toInt(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func baseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func nameFromURI(uri string) string {
	if uri == "" {
		return ""
	}
	// Strip query/fragment, take last path segment.
	u := uri
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	u = strings.TrimSuffix(u, "/")
	name := baseName(u)
	if decoded, err := decodePath(name); err == nil {
		return decoded
	}
	return name
}

func decodePath(s string) (string, error) {
	// Minimal percent-decoding for display names.
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String(), nil
}

func mapDownload(d aria2Download) downloadView {
	var file aria2File
	if len(d.Files) > 0 {
		file = d.Files[0]
	}
	uri := ""
	if len(file.URIs) > 0 {
		uri = file.URIs[0].URI
	}
	name := ""
	if file.Path != "" {
		name = baseName(file.Path)
	}
	if name == "" {
		name = nameFromURI(uri)
	}
	if name == "" {
		name = "download"
	}
	total := toInt(d.TotalLength)
	done := toInt(d.CompletedLength)
	speed := toInt(d.DownloadSpeed)
	var eta *int64
	if speed > 0 && total > done {
		v := (total - done + speed - 1) / speed
		eta = &v
	} else if total > 0 && done >= total {
		v := int64(0)
		eta = &v
	}
	status := d.Status
	if status == "" {
		status = "waiting"
	}
	dir := d.Dir
	if dir == "" {
		dir = getSettings().DownloadDir
	}
	pct := 0.0
	if total > 0 {
		pct = float64(done) * 100 / float64(total)
	}
	sourceURL := ""
	addInfoMu.Lock()
	if info := addInfoByGid[d.GID]; info != nil {
		for _, h := range info.headers {
			if k, v, ok := strings.Cut(h, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Referer") {
				sourceURL = strings.TrimSpace(v)
			}
		}
	}
	addInfoMu.Unlock()
	return downloadView{
		GID: d.GID, Name: name, URL: uri, Status: status,
		TotalLength: total, CompletedLength: done, DownloadSpeed: speed,
		EtaSeconds: eta, Percent: pct, Dir: dir, FilePath: file.Path, ErrorMessage: d.ErrorMessage,
		SourceURL: sourceURL,
	}
}

// ---------------------------------------------------------------------------
// Range-error auto-retry
//
// Some CDNs (filecr.com among them) answer range requests from different
// edge nodes whose reported total size disagrees by a few KB. aria2
// aborts with "Invalid range header" when the totals mismatch. IDM
// survives this by re-requesting; BoltDM retries automatically with
// fewer connections (one connection can only talk to one node, so the
// totals agree), and finally with a fresh single-connection download.
// ---------------------------------------------------------------------------

type addInfo struct {
	url           string
	headers       []string
	out           string
	dir           string
	retries       int
	sawRangeError bool
	postData      string
}

var (
	addInfoMu    sync.Mutex
	addInfoByGid = map[string]*addInfo{}
	gidAliases   = map[string]string{} // old gid -> replacement gid
)

func recordAdd(gid string, info *addInfo) {
	addInfoMu.Lock()
	addInfoByGid[gid] = info
	addInfoMu.Unlock()
}

func resolveAlias(gid string) string {
	addInfoMu.Lock()
	defer addInfoMu.Unlock()
	seen := map[string]bool{}
	for {
		next, ok := gidAliases[gid]
		if !ok || seen[gid] {
			return gid
		}
		seen[gid] = true
		gid = next
	}
}

// pruneDownloadBookkeeping drops alias and add-info records for
// downloads that no longer exist, so months of use do not grow the
// maps without bound.
func pruneDownloadBookkeeping() {
	live := map[string]bool{}
	if downloads, err := listDownloads(); err == nil {
		for _, d := range downloads {
			live[d.GID] = true
		}
	}
	addInfoMu.Lock()
	defer addInfoMu.Unlock()
	for gid := range addInfoByGid {
		if !live[gid] {
			delete(addInfoByGid, gid)
		}
	}
	for old := range gidAliases {
		if !live[resolveAliasLocked(old)] {
			delete(gidAliases, old)
		}
	}
}

func aliasesSnapshot() map[string]string {
	addInfoMu.Lock()
	defer addInfoMu.Unlock()
	out := map[string]string{}
	for old := range gidAliases {
		out[old] = resolveAliasLocked(old)
	}
	return out
}

func resolveAliasLocked(gid string) string {
	seen := map[string]bool{}
	for {
		next, ok := gidAliases[gid]
		if !ok || seen[gid] {
			return gid
		}
		seen[gid] = true
		gid = next
	}
}

func isRangeError(msg string) bool {
	return strings.Contains(msg, "Invalid range header")
}

// isRetryableRangeFailure covers the other ways servers refuse
// segmented resume: 416 (range not satisfiable) and 403 answers to
// Range requests. The ladder (fewer connections, then the direct
// engine) is the right response to all of them.
func isRetryableRangeFailure(msg string) bool {
	return isRangeError(msg) ||
		strings.Contains(msg, "416") ||
		strings.Contains(msg, "403") ||
		strings.Contains(msg, "Range Not Satisfiable")
}

// isNoURIError covers aria2 giving up on a link entirely (#7, seen
// on image CDN links): "No URI available" after its internal tries,
// or an aborted download with no usable URI. These retry through
// the ladder and end on the direct engine, which trusts bytes.
func isNoURIError(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "no uri available") ||
		strings.Contains(lower, "no uri") ||
		strings.Contains(lower, "download aborted")
}

func isRetryableDownloadFailure(msg string) bool {
	return isRetryableRangeFailure(msg) || isNoURIError(msg)
}

// retryDownload re-adds an errored download. Range errors walk a ladder
// (4 connections -> 1 connection -> fresh 1 connection); other errors
// re-add once with the original options. Returns the new gid.
func retryDownload(gid string) (string, error) {
	addInfoMu.Lock()
	info := addInfoByGid[gid]
	addInfoMu.Unlock()
	if info == nil {
		// No stored add info (e.g. restored session): rebuild from
		// the download's own record.
		raw := rpcOrNull("aria2.tellStatus", gid)
		if raw == nil {
			return "", fmt.Errorf("download not found")
		}
		var st aria2Download
		if err := json.Unmarshal(raw, &st); err != nil || len(st.Files) == 0 || len(st.Files[0].URIs) == 0 {
			return "", fmt.Errorf("download not found")
		}
		info = &addInfo{
			url: st.Files[0].URIs[0].URI,
			out: filepath.Base(st.Files[0].Path),
			dir: st.Dir,
		}
		if info.dir == "" {
			info.dir = getSettings().DownloadDir
		}
	}

	split := getSettings().Connections
	cont := "true"
	// aria2 sometimes replaces the range error with "No URI
	// available" after its own internal retries run out, so remember
	// that this download hit a range error earlier.
	lastErr := lastErrorFor(gid)
	if isRangeError(lastErr) {
		info.sawRangeError = true
	}
	if isNoURIError(lastErr) && info.retries >= 1 {
		// Second no-URI failure: aria2 will not take this link.
		// The direct engine usually can (fresh headers, one stream).
		_, _ = rpc("aria2.remove", gid)
		_, _ = rpc("aria2.removeDownloadResult", gid)
		newGid := startDirectDownload(info)
		info.retries++
		addInfoMu.Lock()
		addInfoByGid[newGid] = info
		gidAliases[gid] = newGid
		addInfoMu.Unlock()
		log.Printf("download %s moved to direct fallback as %s after no-URI error (retry #%d)", gid, newGid, info.retries)
		return newGid, nil
	}
	if info.sawRangeError {
		switch info.retries {
		case 0:
			split = 4
			recordHostCap(info.url, 4)
		case 1:
			split = 1
			recordHostCap(info.url, 1)
		default:
			// aria2 cannot survive this server's range headers at
			// any connection count. Hand over to the direct
			// downloader, which trusts received bytes instead.
			_, _ = rpc("aria2.removeDownloadResult", gid)
			if info.out != "" {
				_ = os.Remove(filepath.Join(info.dir, info.out+".aria2"))
			}
			newGid := startDirectDownload(info)
			info.retries++
			addInfoMu.Lock()
			addInfoByGid[newGid] = info
			gidAliases[gid] = newGid
			addInfoMu.Unlock()
			log.Printf("download %s moved to direct fallback as %s (retry #%d)", gid, newGid, info.retries)
			return newGid, nil
		}
	}
	options := map[string]any{
		"dir":                       info.dir,
		"split":                     strconv.Itoa(split),
		"max-connection-per-server": strconv.Itoa(split),
		"min-split-size":            "1M",
		"continue":                  cont,
	}
	if info.out != "" {
		options["out"] = info.out
	}
	if len(info.headers) > 0 {
		options["header"] = info.headers
	}
	// Stop the old entry first (stall restarts hit active
	// downloads; removeDownloadResult alone only clears stopped
	// ones), then clear its result and re-add.
	_, _ = rpc("aria2.remove", gid)
	_, _ = rpc("aria2.removeDownloadResult", gid)
	raw, err := rpc("aria2.addUri", []string{info.url}, options)
	if err != nil {
		return "", err
	}
	var newGid string
	_ = json.Unmarshal(raw, &newGid)
	if newGid == "" {
		return "", fmt.Errorf("aria2 did not return a gid")
	}
	info.retries++
	addInfoMu.Lock()
	addInfoByGid[newGid] = info
	gidAliases[gid] = newGid
	addInfoMu.Unlock()
	log.Printf("download %s retried as %s (split=%d, continue=%s, retry #%d)", gid, newGid, split, cont, info.retries)
	return newGid, nil
}

func lastErrorFor(gid string) string {
	raw := rpcOrNull("aria2.tellStatus", gid)
	if raw == nil {
		return ""
	}
	var st aria2Download
	if err := json.Unmarshal(raw, &st); err != nil {
		return ""
	}
	return st.ErrorMessage
}

// startRangeRetryWatcher retries range-error downloads automatically so
// a flaky CDN never leaves the user staring at a failed popup.
func startRangeRetryWatcher() {
	stallSince := map[string]time.Time{}
	stallBytes := map[string]int64{}
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if !aria2Running() {
				continue
			}
			downloads, err := listDownloads()
			if err != nil {
				continue
			}
			for _, d := range downloads {
				// Stall recovery: an active download with zero
				// speed for two minutes is a dead connection, not
				// a slow one. Restart it through the ladder.
				if d.Status == "active" {
					// Progress means bytes moved, not a nonzero
					// speed readout: a trickling dead connection
					// can report speed while completing nothing.
					if d.CompletedLength > stallBytes[d.GID] || d.CompletedLength >= d.TotalLength && d.TotalLength > 0 {
						stallBytes[d.GID] = d.CompletedLength
						delete(stallSince, d.GID)
						continue
					}
					since, ok := stallSince[d.GID]
					if !ok {
						stallSince[d.GID] = time.Now()
						continue
					}
					if time.Since(since) < 120*time.Second {
						continue
					}
					delete(stallSince, d.GID)
					addInfoMu.Lock()
					retries := 0
					if info := addInfoByGid[d.GID]; info != nil {
						info.sawRangeError = true
						retries = info.retries
					}
					addInfoMu.Unlock()
					if retries >= 4 {
						continue // ladder exhausted; leave it for the user
					}
					log.Printf("download %s stalled with no progress for 2m; restarting", d.GID)
					if _, err := retryDownload(d.GID); err != nil {
						log.Printf("stall restart for %s failed: %v", d.GID, err)
					}
					continue
				}
				delete(stallSince, d.GID)
				delete(stallBytes, d.GID)
				if d.Status != "error" {
					continue
				}
				addInfoMu.Lock()
				info := addInfoByGid[d.GID]
				retries := 0
				sawRange := false
				if info != nil {
					retries = info.retries
					sawRange = info.sawRangeError
					if isRetryableDownloadFailure(d.ErrorMessage) {
						info.sawRangeError = true
						sawRange = true
					}
				}
				addInfoMu.Unlock()
				if !isRetryableDownloadFailure(d.ErrorMessage) && !sawRange {
					continue
				}
				if retries >= 4 {
					continue
				}
				if _, err := retryDownload(d.GID); err != nil {
					log.Printf("range-error retry for %s failed: %v", d.GID, err)
				}
			}
		}
	}()
}

func listDownloads() ([]downloadView, error) {
	var all []aria2Download
	for _, call := range []struct {
		method string
		params []any
	}{
		{"aria2.tellActive", nil},
		{"aria2.tellWaiting", []any{0, 1000}},
		{"aria2.tellStopped", []any{0, 1000}},
	} {
		raw, err := rpc(call.method, call.params...)
		if err != nil {
			return nil, err
		}
		var part []aria2Download
		_ = json.Unmarshal(raw, &part)
		all = append(all, part...)
	}
	views := make([]downloadView, 0, len(all))
	for _, d := range all {
		views = append(views, mapDownload(d))
	}
	return views, nil
}

func removeDownload(gid string, deleteFile bool) error {
	var status, filePath string
	if raw := rpcOrNull("aria2.tellStatus", gid); raw != nil {
		var info aria2Download
		if json.Unmarshal(raw, &info) == nil {
			status = info.Status
			if len(info.Files) > 0 {
				filePath = info.Files[0].Path
			}
		}
	}
	if status == "complete" || status == "error" || status == "removed" {
		_, err := rpc("aria2.removeDownloadResult", gid)
		if err != nil {
			return err
		}
	} else {
		if _, err := rpc("aria2.remove", gid); err != nil {
			return err
		}
		rpcOrNull("aria2.removeDownloadResult", gid)
	}
	if deleteFile && filePath != "" {
		_ = os.Remove(filePath)
		_ = os.Remove(filePath + ".aria2")
	}
	return nil
}

var _ = filepath.Base

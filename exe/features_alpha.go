package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var hrefRe = regexp.MustCompile(`(?i)href=["']([^"']+)["']`)

func handleSiteGrab(w http.ResponseWriter, r *http.Request) {
	var body struct{ URL string `json:"url"`; Ext string `json:"ext"` }
	_ = json.NewDecoder(r.Body).Decode(&body)
	if !strings.HasPrefix(body.URL, "http") { sendError(w, 400, "Enter a site URL."); return }
	resp, err := http.Get(body.URL)
	if err != nil { sendError(w, 502, "Site could not be read."); return }
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	base, _ := url.Parse(body.URL)
	seen := map[string]bool{}
	var links []string
	for _, m := range hrefRe.FindAllStringSubmatch(string(data), -1) {
		u, err := base.Parse(m[1])
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") { continue }
		if body.Ext != "" && !strings.HasSuffix(strings.ToLower(u.Path), "."+strings.TrimPrefix(strings.ToLower(body.Ext), ".")) { continue }
		if seen[u.String()] { continue }
		seen[u.String()] = true
		links = append(links, u.String())
		if len(links) >= 200 { break }
	}
	sendJSON(w, 200, map[string]any{"ok": true, "links": links, "count": len(links)})
}

func handleUpdateInstall(w http.ResponseWriter, r *http.Request) {
	var body struct{ URL string `json:"url"` }
	_ = json.NewDecoder(r.Body).Decode(&body)
	if !strings.Contains(body.URL, "github.com/jahirulstudio/BoltDM/releases/download/") {
		sendError(w, 400, "Invalid update link."); return
	}
	resp, err := http.Get(body.URL)
	if err != nil { sendError(w, 502, "Update download failed."); return }
	defer resp.Body.Close()
	path := filepath.Join(os.TempDir(), "BoltDM-Setup-update.exe")
	f, err := os.Create(path)
	if err != nil { sendError(w, 500, "Could not save update."); return }
	_, err = io.Copy(f, resp.Body)
	f.Close()
	if err != nil { sendError(w, 502, "Update download failed."); return }
	cmd := exec.Command(path)
	if err := cmd.Start(); err != nil { sendError(w, 500, "Installer could not start."); return }
	sendJSON(w, 200, map[string]any{"ok": true})
}

func handleFolderPick(w http.ResponseWriter, r *http.Request) {
	cmd := exec.Command("powershell", "-NoProfile", "-Command", "Add-Type -AssemblyName System.Windows.Forms; $d=New-Object System.Windows.Forms.FolderBrowserDialog; if($d.ShowDialog() -eq 'OK'){$d.SelectedPath}")
	out, _ := cmd.Output()
	sendJSON(w, 200, map[string]any{"ok": true, "path": strings.TrimSpace(string(out))})
}

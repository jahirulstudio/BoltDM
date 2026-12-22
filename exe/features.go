package main

import (
	"archive/zip"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// ---------------------------------------------------------------------------
// Pause all / resume all
// ---------------------------------------------------------------------------

func pauseAllDownloads() {
	if aria2Running() {
		_, _ = rpc("aria2.pauseAll")
	}
	videoMu.Lock()
	ids := make([]string, 0, len(videoJobs))
	for id, job := range videoJobs {
		if job.Status == "active" {
			ids = append(ids, id)
		}
	}
	videoMu.Unlock()
	for _, id := range ids {
		_ = videoJobAction(id, "pause", false)
	}
	directMu.Lock()
	dids := make([]string, 0, len(directJobs))
	for id, job := range directJobs {
		if job.Status == "active" {
			dids = append(dids, id)
		}
	}
	directMu.Unlock()
	for _, id := range dids {
		_ = directJobAction(id, "pause", false)
	}
}

func resumeAllDownloads() {
	if aria2Running() {
		_, _ = rpc("aria2.unpauseAll")
	}
	videoMu.Lock()
	ids := make([]string, 0, len(videoJobs))
	for id, job := range videoJobs {
		if job.Status == "paused" {
			ids = append(ids, id)
		}
	}
	videoMu.Unlock()
	for _, id := range ids {
		_ = videoJobAction(id, "resume", false)
	}
	directMu.Lock()
	dids := make([]string, 0, len(directJobs))
	for id, job := range directJobs {
		if job.Status == "paused" {
			dids = append(dids, id)
		}
	}
	directMu.Unlock()
	for _, id := range dids {
		_ = directJobAction(id, "resume", false)
	}
}

func handlePauseAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	pauseAllDownloads()
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleResumeAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	resumeAllDownloads()
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------------------------------------------------------------------------
// SHA256 checksum
// ---------------------------------------------------------------------------
// Zip contents + extract (zip-slip safe)
// ---------------------------------------------------------------------------

func handleArchiveList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	path, err := resolveGidPath(strField(body, "gid"))
	if err != nil {
		sendError(w, http.StatusNotFound, err.Error())
		return
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Only .zip archives can be listed.")
		return
	}
	defer zr.Close()
	type entry struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		Dir  bool   `json:"dir"`
	}
	entries := []entry{}
	for _, f := range zr.File {
		entries = append(entries, entry{Name: f.Name, Size: int64(f.UncompressedSize64), Dir: f.FileInfo().IsDir()})
		if len(entries) >= 500 {
			break
		}
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true, "entries": entries, "total": len(zr.File)})
}

func handleArchiveExtract(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendError(w, http.StatusMethodNotAllowed, "POST required.")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	path, err := resolveGidPath(strField(body, "gid"))
	if err != nil {
		sendError(w, http.StatusNotFound, err.Error())
		return
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		sendError(w, http.StatusBadRequest, "Only .zip archives can be extracted.")
		return
	}
	defer zr.Close()
	dest := strings.TrimSuffix(path, filepath.Ext(path))
	if !ensureDir(dest) {
		sendError(w, http.StatusInternalServerError, "Could not create the extract folder.")
		return
	}
	// Zip-bomb guard: cap the total extracted size. A designer zip is
	// never legitimately larger than this; a crafted archive is.
	const maxExtractBytes = 4 << 30 // 4 GiB
	var totalDeclared uint64
	for _, f := range zr.File {
		totalDeclared += f.UncompressedSize64
		if totalDeclared > maxExtractBytes {
			break
		}
	}
	capped := totalDeclared > maxExtractBytes
	extracted := 0
	var written int64
	for _, f := range zr.File {
		// Zip-slip guard: every entry must stay inside dest.
		target := filepath.Join(dest, f.Name)
		rel, err := filepath.Rel(dest, target)
		if err != nil || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
			log.Printf("archive extract skipped unsafe entry %q", f.Name)
			continue
		}
		if f.FileInfo().IsDir() {
			ensureDir(target)
			continue
		}
		if !ensureDir(filepath.Dir(target)) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			continue
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, maxExtractBytes-written))
		out.Close()
		rc.Close()
		written += n
		if copyErr == nil && n == int64(f.UncompressedSize64) {
			extracted++
			applyMarkOfTheWeb(target)
		} else if n < int64(f.UncompressedSize64) {
			// Partial file (cap hit or a corrupt entry): drop it.
			// Only call it capped when the byte limit actually bit.
			_ = os.Remove(target)
			if written >= maxExtractBytes {
				capped = true
				break
			}
			log.Printf("archive extract skipped corrupt entry %q: %v", f.Name, copyErr)
		}
		if written >= maxExtractBytes {
			capped = true
			break
		}
	}
	resp := map[string]any{"ok": true, "extracted": extracted, "folder": dest}
	if capped {
		resp["capped"] = true
		resp["note"] = "Extraction stopped at the 4 GB safety limit."
		log.Printf("archive extract capped at %d bytes for %s", written, path)
	}
	sendJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Font preview + install

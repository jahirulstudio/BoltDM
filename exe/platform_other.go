//go:build !windows

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
)

func appDataDir() string {
	if v := os.Getenv("JDM_DATA_DIR"); v != "" {
		return v
	}
	cfg, err := os.UserConfigDir()
	if err != nil || cfg == "" {
		home, _ := os.UserHomeDir()
		cfg = filepath.Join(home, ".config")
	}
	return filepath.Join(cfg, "JahirulDM")
}

func hideConsole(cmd *exec.Cmd) {}

// aria2Binary finds a system aria2c for non-Windows test builds.
func aria2Binary() (string, error) {
	if v := os.Getenv("JDM_ARIA2"); v != "" {
		if _, err := os.Stat(v); err == nil {
			return v, nil
		}
		return "", fmt.Errorf("JDM_ARIA2 points to a missing file: %s", v)
	}
	if exe, err := os.Executable(); err == nil {
		beside := filepath.Join(filepath.Dir(exe), "aria2c")
		if _, err := os.Stat(beside); err == nil {
			return beside, nil
		}
	}
	if p, err := exec.LookPath("aria2c"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("aria2c not found (set JDM_ARIA2 or install aria2)")
}

func findTool(envKey, name string) (string, error) {
	if v := os.Getenv(envKey); v != "" {
		if _, err := os.Stat(v); err == nil {
			return v, nil
		}
		return "", fmt.Errorf("%s points to a missing file: %s", envKey, v)
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("%s not found (set %s or install it)", name, envKey)
}

func ytdlpBinary() (string, error)  { return findTool("JDM_YTDLP", "yt-dlp") }
func ffmpegBinary() (string, error) { return findTool("JDM_FFMPEG", "ffmpeg") }

func openUI() {
	log.Printf("manager page: %s", uiURL)
	if os.Getenv("JDM_NO_OPEN") == "1" {
		return
	}
	_ = exec.Command("xdg-open", uiURL).Start()
}

func openFolder(path string) {
	_ = exec.Command("xdg-open", path).Start()
}

func openURL(url string) {
	_ = exec.Command("xdg-open", url).Start()
}

func killProcessTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

// openFilePath opens a downloaded file with its default app. revealFilePath
// opens the containing folder (Linux has no portable "select file" call).
// JDM_OPENER overrides the opener command for tests.
func openFilePath(path string) error {
	opener := os.Getenv("JDM_OPENER")
	if opener == "" {
		opener = "xdg-open"
	}
	return exec.Command(opener, path).Start()
}

func revealFilePath(path string) error {
	opener := os.Getenv("JDM_OPENER")
	if opener == "" {
		opener = "xdg-open"
	}
	return exec.Command(opener, filepath.Dir(path)).Start()
}

func autostartEnabled() bool { return false }
func setAutostart(on bool)   {}
func refreshAutostartPath()  {}
func logMOTWHint()           {}
func trustCertificate(bool)  {}

func ensureExtensionAllowlist() {}

// v2.3 platform hooks (non-Windows test builds): honest stubs.
func browserPolicyStatuses() []browserPolicyStatus { return []browserPolicyStatus{} }
func readClipboardText() (string, uint32, bool)    { return "", 0, false }
func playNotificationSound()                       {}
func scanWithDefender(path string) (string, string) {
	return "unsupported", "Windows Defender is only available on Windows"
}
func shutdownSystemWhenDone() {
	// Never shut down a dev/test machine by surprise.
	if os.Getenv("JDM_ALLOW_SYSTEM_SHUTDOWN") == "1" {
		_ = exec.Command("shutdown", "-h", "+1").Start()
		return
	}
	log.Printf("shutdown-when-done reached (no-op on this platform)")
}
func cancelSystemShutdown() {}

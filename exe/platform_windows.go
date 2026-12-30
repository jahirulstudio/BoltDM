//go:build windows

package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

//go:embed assets/aria2c.exe
var aria2ExeBytes []byte

//go:embed assets/yt-dlp.exe
var ytdlpExeBytes []byte

//go:embed assets/ffmpeg.exe
var ffmpegExeBytes []byte

func appDataDir() string {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "JahirulDM")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "JahirulDM")
}

func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// extractTool writes a bundled tool into the data folder. With refresh, a
// size change rewrites it; without refresh an existing copy is kept (so
// yt-dlp self-updates survive restarts).
func extractTool(name string, data []byte, refresh bool) (string, error) {
	dst := filepath.Join(dataDir, name)
	info, err := os.Stat(dst)
	need := err != nil || (refresh && info.Size() != int64(len(data)))
	if need {
		if err := os.WriteFile(dst, data, 0o755); err != nil {
			return "", fmt.Errorf("could not write %s: %w", name, err)
		}
		log.Printf("%s extracted to %s", name, dst)
	}
	return dst, nil
}

func aria2Binary() (string, error)  { return extractTool("aria2c.exe", aria2ExeBytes, true) }
func ytdlpBinary() (string, error)  { return extractTool("yt-dlp.exe", ytdlpExeBytes, false) }
func ffmpegBinary() (string, error) { return extractTool("ffmpeg.exe", ffmpegExeBytes, true) }

// chromiumBrowsers lists app-mode capable browsers in preference
// order: Edge ships with Windows, then Chrome, then the rest.
var chromiumBrowsers = []struct {
	name string
	exe  string
	dirs []string
}{
	{"edge", "msedge.exe", []string{`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, `C:\Program Files\Microsoft\Edge\Application\msedge.exe`}},
	{"chrome", "chrome.exe", []string{`C:\Program Files\Google\Chrome\Application\chrome.exe`, `C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`}},
	{"brave", "brave.exe", []string{`C:\Program Files\BraveSoftware\Brave-Browser\Application\brave.exe`, `C:\Program Files (x86)\BraveSoftware\Brave-Browser\Application\brave.exe`}},
	{"vivaldi", "vivaldi.exe", []string{`C:\Program Files\Vivaldi\Application\vivaldi.exe`, `C:\Program Files (x86)\Vivaldi\Application\vivaldi.exe`}},
	{"opera", "opera.exe", []string{`C:\Program Files\Opera\opera.exe`, `C:\Program Files (x86)\Opera\opera.exe`}},
}

// browserExePath finds a browser via known folders, per-user install
// folders and the App Paths registry (covers custom install dirs).
func browserExePath(exe string, dirs []string) string {
	candidates := append([]string{}, dirs...)
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		switch exe {
		case "chrome.exe":
			candidates = append(candidates, filepath.Join(local, `Google\Chrome\Application\chrome.exe`))
		case "brave.exe":
			candidates = append(candidates, filepath.Join(local, `BraveSoftware\Brave-Browser\Application\brave.exe`))
		case "vivaldi.exe":
			candidates = append(candidates, filepath.Join(local, `Vivaldi\Application\vivaldi.exe`))
		case "opera.exe":
			candidates = append(candidates, filepath.Join(local, `Programs\Opera\opera.exe`))
		case "msedge.exe":
			candidates = append(candidates, filepath.Join(local, `Microsoft\Edge\Application\msedge.exe`))
		}
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, `Software\Microsoft\Windows\CurrentVersion\App Paths\`+exe, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("")
		k.Close()
		if err == nil && v != "" {
			if _, err := os.Stat(v); err == nil {
				return v
			}
		}
	}
	return ""
}

// findBrowserApp returns a Chromium browser plus app-mode args for
// the dedicated BoltDM window (#13): its own profile folder (so it
// never merges into the user's browsing session or steals their
// tabs), a fixed size, no first-run prompts. Closing the window
// never stops the tray app or any download.
func findBrowserApp() (string, []string) {
	for _, b := range chromiumBrowsers {
		if exe := browserExePath(b.exe, b.dirs); exe != "" {
			profile := filepath.Join(dataDir, "app-profile")
			_ = os.MkdirAll(profile, 0o755)
			return exe, []string{
				"--app=" + uiURL,
				"--user-data-dir=" + profile,
				"--window-size=900,640",
				"--no-first-run",
				"--no-default-browser-check",
				"--disable-extensions",
			}
		}
	}
	return "", nil
}

func openUI() {
	if openNativeWindow() {
		return
	}
	if browser, args := findBrowserApp(); browser != "" {
		cmd := exec.Command(browser, args...)
		hideConsole(cmd)
		if err := cmd.Start(); err == nil {
			return
		} else {
			log.Printf("browser app window failed, falling back: %v", err)
		}
	}
	// No Chromium browser found: default-browser tab fallback.
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", uiURL)
	hideConsole(cmd)
	_ = cmd.Start()
}

// killProcessTree stops a process and its children (yt-dlp spawns aria2c
// and ffmpeg; killing only the parent would leave the transfer running).
func killProcessTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	hideConsole(kill)
	if err := kill.Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// openURL opens a web link in the default browser (developer links).
func openURL(url string) {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	hideConsole(cmd)
	_ = cmd.Start()
}

var (
	shell32DLL                     = syscall.NewLazyDLL("shell32.dll")
	procILCreateFromPathW          = shell32DLL.NewProc("ILCreateFromPathW")
	procSHOpenFolderAndSelectItems = shell32DLL.NewProc("SHOpenFolderAndSelectItems")
	procILFree                     = shell32DLL.NewProc("ILFree")
	procILFindLastID               = shell32DLL.NewProc("ILFindLastID")
	procShellExecuteW              = shell32DLL.NewProc("ShellExecuteW")
	ole32DLL                       = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx             = ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize             = ole32DLL.NewProc("CoUninitialize")
	user32DLL                      = syscall.NewLazyDLL("user32.dll")
	procEnumWindows                = user32DLL.NewProc("EnumWindows")
	procGetClassNameW              = user32DLL.NewProc("GetClassNameW")
	procIsWindowVisible            = user32DLL.NewProc("IsWindowVisible")
	procSetForegroundWindow        = user32DLL.NewProc("SetForegroundWindow")
	procBringWindowToTop           = user32DLL.NewProc("BringWindowToTop")
	procAttachThreadInput          = user32DLL.NewProc("AttachThreadInput")
	procGetWindowThreadProcessId   = user32DLL.NewProc("GetWindowThreadProcessId")
	procGetCurrentThreadId         = syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentThreadId")
	procAllowSetForegroundWindow   = user32DLL.NewProc("AllowSetForegroundWindow")
	procSetWindowPos               = user32DLL.NewProc("SetWindowPos")
)

const swShowNormal = 1

// shellOpen opens a file or folder with the shell's "open" verb and
// a normal visible window (#6). COM is initialised on a locked OS
// thread (ShellExecute can fail or silently no-op without it when
// called from a Go HTTP goroutine), and the result code is checked:
// <=32 is an error, with 31 meaning "no app associated".
func shellOpen(path string) error {
	return shellExecuteVerb(path, "open")
}

func shellExecuteVerb(path, verb string) error {
	path = filepath.Clean(path)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hrInit, _, _ := procCoInitializeEx.Call(0, 0x2) // COINIT_APARTMENTTHREADED
	if hrInit == 0 || hrInit == 1 {
		defer procCoUninitialize.Call()
	}
	var verbPtr *uint16
	if verb != "" {
		verbPtr, _ = syscall.UTF16PtrFromString(verb)
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	dir, _ := syscall.UTF16PtrFromString(filepath.Dir(path))
	r, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verbPtr)), uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(dir)), swShowNormal)
	if r <= 32 {
		return fmt.Errorf("ShellExecute %q failed for %s (code %d)", verb, path, r)
	}
	return nil
}

func openFolder(path string) {
	if err := shellOpen(path); err != nil {
		log.Printf("open folder failed: %v", err)
		return
	}
	go bringExplorerForward()
}

// bringExplorerForward fixes Explorer opening behind other windows
// with a flashing taskbar button (item 30): BoltDM is a background
// tray process, so Windows foreground-lock denies Explorer focus.
// Find the newest visible CabinetWClass window and force it forward.
func bringExplorerForward() {
	for _, delay := range []time.Duration{250 * time.Millisecond, 600 * time.Millisecond, 1200 * time.Millisecond} {
		time.Sleep(delay)
		hwnd := findExplorerWindow()
		if hwnd == 0 {
			continue
		}
		procAllowSetForegroundWindow.Call(^uintptr(0)) // ASFW_ANY
		fgThread, _, _ := procGetWindowThreadProcessId.Call(hwnd, 0)
		myThread, _, _ := procGetCurrentThreadId.Call()
		attached := false
		if fgThread != 0 && fgThread != myThread {
			r, _, _ := procAttachThreadInput.Call(myThread, fgThread, 1)
			attached = r != 0
		}
		procBringWindowToTop.Call(hwnd)
		procSetForegroundWindow.Call(hwnd)
		const (
			hwndTopmost   = ^uintptr(0)              // -1
			hwndNoTopmost = ^uintptr(1)              // -2
			swpFlags      = 0x0001 | 0x0002 | 0x0040 // NOSIZE|NOMOVE|SHOWWINDOW
		)
		procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpFlags)
		procSetWindowPos.Call(hwnd, hwndNoTopmost, 0, 0, 0, 0, swpFlags)
		if attached {
			procAttachThreadInput.Call(myThread, fgThread, 0)
		}
		return
	}
}

func findExplorerWindow() uintptr {
	var found uintptr
	cb := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if found != 0 {
			return 0
		}
		visible, _, _ := procIsWindowVisible.Call(hwnd)
		if visible == 0 {
			return 1
		}
		buf := make([]uint16, 64)
		n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 && syscall.UTF16ToString(buf[:n]) == "CabinetWClass" {
			found = hwnd
			return 0
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return found
}

// openFilePath opens a downloaded file directly with its default
// app, IDM-style (#6) — never via Explorer. Fallbacks, in order:
// "open" verb, default verb, then the Windows Open-With picker when
// no app is associated with the extension.
func openFilePath(path string) error {
	path = filepath.Clean(path)
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return fmt.Errorf("file not found on disk: %s", path)
	}
	if err := shellExecuteVerb(path, "open"); err == nil {
		return nil
	} else {
		log.Printf("open file %s: %v; trying default verb", path, err)
	}
	if err := shellExecuteVerb(path, ""); err == nil {
		return nil
	} else {
		log.Printf("open file %s default verb: %v; trying Open-With picker", path, err)
	}
	cmd := exec.Command("rundll32", "shell32.dll,OpenAs_RunDLL", path)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not open %s: %w", path, err)
	}
	return nil
}

// revealFilePath opens Explorer with the file selected. The Shell API
// needs COM initialized on the calling thread: without it the call
// fails with CO_E_NOTINITIALIZED (0x800401F0) and the /select fallback
// lands on the Home folder. Lock to one OS thread, initialize COM,
// and pass the parent folder pidl plus the child pidl explicitly.
func revealFilePath(path string) error {
	path = filepath.Clean(path)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hrInit, _, _ := procCoInitializeEx.Call(0, 0x2) // COINIT_APARTMENTTHREADED
	if hrInit == 0 || hrInit == 1 {                 // S_OK or S_FALSE (already initialized)
		defer procCoUninitialize.Call()
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	filePidl, _, _ := procILCreateFromPathW.Call(uintptr(unsafe.Pointer(p)))
	if filePidl == 0 {
		return revealViaExplorer(path)
	}
	defer procILFree.Call(filePidl)
	parentPidl, _, _ := procILCreateFromPathW.Call(uintptr(unsafe.Pointer(mustUTF16(filepath.Dir(path)))))
	if parentPidl == 0 {
		return revealViaExplorer(path)
	}
	defer procILFree.Call(parentPidl)
	childPidl, _, _ := procILFindLastID.Call(filePidl)
	hr, _, _ := procSHOpenFolderAndSelectItems.Call(parentPidl, 1, uintptr(unsafe.Pointer(&childPidl)), 0)
	if hr != 0 {
		log.Printf("SHOpenFolderAndSelectItems failed for %s: hr=%#x", path, hr)
		return revealViaExplorer(path)
	}
	go bringExplorerForward()
	return nil
}

func mustUTF16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func revealViaExplorer(path string) error {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	if err := cmd.Start(); err != nil {
		log.Printf("open folder failed for %s: %v", path, err)
		return err
	}
	go bringExplorerForward()
	return nil
}

const runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
const startupApprovedRunKeyPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
const runValueName = "JahirulDM"

// autostartCommand builds the Run value with plain quoting. Go's %q
// doubles every backslash, and Windows does not launch a Run entry
// whose path is written that way (confirmed on the user's PC: entry
// present and Enabled, app never started at boot).
func autostartCommand() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return `"` + exe + `" --tray`
}

// startupApprovedDisabled reports whether Windows (Task Manager >
// Startup apps) has disabled our Run entry. The Run value can exist
// and look enabled while this flag silently blocks the launch.
func startupApprovedDisabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, startupApprovedRunKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	data, _, err := k.GetBinaryValue(runValueName)
	if err != nil || len(data) == 0 {
		return false
	}
	// First byte: 0x02 = enabled, 0x03 = disabled.
	return data[0]&1 == 1
}

func clearStartupApproved() {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, startupApprovedRunKeyPath, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	_ = k.DeleteValue(runValueName)
}

// autostartEntry returns the current Run value, if any.
func autostartEntry() (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	value, _, err := k.GetStringValue(runValueName)
	if err != nil || strings.TrimSpace(value) == "" {
		return "", false
	}
	return value, true
}

// autostartEnabled reports whether Start with Windows will really
// launch: a Run entry exists and Windows has not disabled it. A
// leftover entry pointing at an older version's exe still means the
// user turned it on; refreshAutostartPath repoints it at this exe.
func autostartEnabled() bool {
	if _, ok := autostartEntry(); !ok {
		return false
	}
	return !startupApprovedDisabled()
}

// refreshAutostartPath keeps "Start with Windows" pointing at the exe that
// is actually running. After an upgrade the Run entry would otherwise keep
// launching the old version from its old folder at every sign-in.
func setAutostart(on bool) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		log.Printf("autostart: open Run key failed: %v", err)
		return
	}
	defer k.Close()
	if on {
		cmd := autostartCommand()
		if err := k.SetStringValue(runValueName, cmd); err != nil {
			log.Printf("autostart: set failed: %v", err)
			return
		}
		clearStartupApproved()
		if back, ok := autostartEntry(); ok {
			log.Printf("autostart: Run entry set to %s", back)
		}
	} else {
		_ = k.DeleteValue(runValueName)
	}
}

func refreshAutostartPath() {
	value, ok := autostartEntry()
	if !ok {
		return
	}
	if startupApprovedDisabled() {
		log.Printf("autostart: Run entry exists but Windows has it disabled (StartupApproved); clearing the disabled flag")
		clearStartupApproved()
	}
	if value != autostartCommand() {
		log.Printf("autostart: repointing Run entry from %s to this exe", value)
		setAutostart(true)
	}
}

// logMOTWHint notes in the log when this exe carries Mark of the Web,
// so a SmartScreen autostart block is diagnosable from jdm.log alone.
func logMOTWHint() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if _, err := os.Stat(exe + ":Zone.Identifier"); err == nil {
		log.Printf("note: this exe carries Mark of the Web; if Start with Windows does not launch it, unblock the exe or trust the BoltDM certificate")
	}
}

// Extension policy for every Chromium browser (#10/#4): Chrome,
// Edge, Brave, Vivaldi, Opera, Chromium and Arc all honour
// ExtensionInstallAllowlist under their own Policies key, and
// without it they disable the off-store BoltDM extension. The
// installer writes Chrome's; the app self-heals all detected
// browsers at startup and whenever the per-browser toggles change,
// writing HKCU always and HKLM where the process is allowed
// (admin installs). A toggle set to false removes our HKCU entry.

type browserPolicy struct {
	name    string
	policy  string // Policies subkey
	exe     string
	dirs    []string
	vendorK string // vendor registry key proving presence
}

var browserPolicies = []browserPolicy{
	{"chrome", `Software\Policies\Google\Chrome`, "chrome.exe",
		[]string{`C:\Program Files\Google\Chrome\Application\chrome.exe`, `C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`}, `Software\Google\Chrome`},
	{"edge", `Software\Policies\Microsoft\Edge`, "msedge.exe",
		[]string{`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, `C:\Program Files\Microsoft\Edge\Application\msedge.exe`}, `Software\Microsoft\Edge`},
	{"brave", `Software\Policies\BraveSoftware\Brave`, "brave.exe",
		[]string{`C:\Program Files\BraveSoftware\Brave-Browser\Application\brave.exe`, `C:\Program Files (x86)\BraveSoftware\Brave-Browser\Application\brave.exe`}, `Software\BraveSoftware\Brave-Browser`},
	{"vivaldi", `Software\Policies\Vivaldi`, "vivaldi.exe",
		[]string{`C:\Program Files\Vivaldi\Application\vivaldi.exe`, `C:\Program Files (x86)\Vivaldi\Application\vivaldi.exe`}, `Software\Vivaldi`},
	{"opera", `Software\Policies\Opera Software\Opera`, "opera.exe",
		[]string{`C:\Program Files\Opera\opera.exe`, `C:\Program Files (x86)\Opera\opera.exe`}, `Software\Opera Software`},
	{"chromium", `Software\Policies\Chromium`, "chromium.exe",
		[]string{`C:\Program Files\Chromium\Application\chrome.exe`}, `Software\Chromium`},
	{"arc", `Software\Policies\Arc`, "Arc.exe", nil, `Software\Arc`},
}

const allowlistKeyPath = `Software\Policies\Google\Chrome\ExtensionInstallAllowlist`

var (
	policyMu       sync.Mutex
	policyStatuses []browserPolicyStatus
)

func browserDetected(b browserPolicy) bool {
	if b.exe != "" && browserExePath(b.exe, b.dirs) != "" {
		return true
	}
	if b.vendorK != "" {
		for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
			if k, err := registry.OpenKey(root, b.vendorK, registry.QUERY_VALUE); err == nil {
				k.Close()
				return true
			}
		}
	}
	return false
}

// allowlistHas reports whether our id is already in one hive's list.
func allowlistHas(root registry.Key, policy string) bool {
	key, err := registry.OpenKey(root, policy+`\ExtensionInstallAllowlist`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	names, err := key.ReadValueNames(0)
	if err != nil {
		return false
	}
	for _, name := range names {
		if v, _, err := key.GetStringValue(name); err == nil && v == extensionID {
			return true
		}
	}
	return false
}

func allowlistWrite(root registry.Key, policy string) error {
	key, _, err := registry.CreateKey(root, policy+`\ExtensionInstallAllowlist`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	names, err := key.ReadValueNames(0)
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, name := range names {
		used[name] = true
		if v, _, err := key.GetStringValue(name); err == nil && v == extensionID {
			return nil
		}
	}
	for i := 1; ; i++ {
		slot := strconv.Itoa(i)
		if !used[slot] {
			return key.SetStringValue(slot, extensionID)
		}
	}
}

func allowlistRemove(root registry.Key, policy string) {
	key, err := registry.OpenKey(root, policy+`\ExtensionInstallAllowlist`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	names, _ := key.ReadValueNames(0)
	for _, name := range names {
		if v, _, err := key.GetStringValue(name); err == nil && v == extensionID {
			_ = key.DeleteValue(name)
		}
	}
}

func ensureExtensionAllowlist() {
	s := getSettings()
	var statuses []browserPolicyStatus
	for _, b := range browserPolicies {
		detected := browserDetected(b)
		enabled := true
		if v, ok := s.BrowserExtensions[b.name]; ok {
			enabled = v
		}
		st := browserPolicyStatus{Name: b.name, Key: b.policy, Detected: detected, Enabled: enabled}
		// Explicitly enabled in settings counts as intent even if
		// detection missed a portable install.
		_, explicitlySet := s.BrowserExtensions[b.name]
		if enabled && (detected || explicitlySet) {
			if err := allowlistWrite(registry.CURRENT_USER, b.policy); err != nil {
				st.Error = err.Error()
				log.Printf("extension allowlist %s HKCU: %v", b.name, err)
			}
			// HKLM is best-effort: standard users cannot write it,
			// and HKCU policy is honoured by all these browsers.
			_ = allowlistWrite(registry.LOCAL_MACHINE, b.policy)
		}
		if !enabled {
			allowlistRemove(registry.CURRENT_USER, b.policy)
		}
		st.HKCU = allowlistHas(registry.CURRENT_USER, b.policy)
		st.HKLM = allowlistHas(registry.LOCAL_MACHINE, b.policy)
		statuses = append(statuses, st)
	}
	policyMu.Lock()
	policyStatuses = statuses
	policyMu.Unlock()
}

func browserPolicyStatuses() []browserPolicyStatus {
	policyMu.Lock()
	defer policyMu.Unlock()
	if policyStatuses == nil {
		return []browserPolicyStatus{}
	}
	return append([]browserPolicyStatus(nil), policyStatuses...)
}

// ------------------------------------------------------------ clipboard

var (
	procGetClipboardSequenceNumber = user32DLL.NewProc("GetClipboardSequenceNumber")
	procOpenClipboard              = user32DLL.NewProc("OpenClipboard")
	procCloseClipboard             = user32DLL.NewProc("CloseClipboard")
	procGetClipboardData           = user32DLL.NewProc("GetClipboardData")
	procGlobalLock                 = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalLock")
	procGlobalSize                 = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalSize")
	procRtlMoveMemory              = syscall.NewLazyDLL("kernel32.dll").NewProc("RtlMoveMemory")
	procGlobalUnlock               = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalUnlock")
	procMessageBeep                = user32DLL.NewProc("MessageBeep")
)

// readClipboardText returns CF_UNICODETEXT plus the clipboard
// sequence number, so the watcher only parses on real changes.
func readClipboardText() (string, uint32, bool) {
	seq, _, _ := procGetClipboardSequenceNumber.Call()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := procOpenClipboard.Call(0); r == 0 {
		return "", uint32(seq), false
	}
	defer procCloseClipboard.Call()
	const cfUnicodeText = 13
	handle, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if handle == 0 {
		return "", uint32(seq), true // clipboard holds non-text
	}
	ptr, _, _ := procGlobalLock.Call(handle)
	if ptr == 0 {
		return "", uint32(seq), false
	}
	defer procGlobalUnlock.Call(handle)
	// Copy up to 128KB of UTF-16 into a Go buffer (RtlMoveMemory
	// keeps the foreign pointer as uintptr, no unsafe conversion).
	size, _, _ := procGlobalSize.Call(handle)
	if size == 0 {
		return "", uint32(seq), true
	}
	if size > 128*1024 {
		size = 128 * 1024
	}
	buf := make([]byte, size)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), ptr, size)
	var units []uint16
	for i := 0; i+1 < len(buf); i += 2 {
		u := uint16(buf[i]) | uint16(buf[i+1])<<8
		if u == 0 {
			break
		}
		units = append(units, u)
	}
	return syscall.UTF16ToString(units), uint32(seq), true
}

func playNotificationSound() {
	procMessageBeep.Call(0x40) // MB_ICONINFORMATION
}

// -------------------------------------------------------------- defender

// scanWithDefender runs MpCmdRun custom scan on one file (#20).
// Exit 0 = clean, 2 = threat found. No remediation switch is passed,
// so Defender's own configured action applies to threats.
func scanWithDefender(path string) (string, string) {
	candidates := []string{
		`C:\Program Files\Windows Defender\MpCmdRun.exe`,
	}
	if platform := `C:\Program Files\Windows Defender\Platform`; true {
		if entries, err := os.ReadDir(platform); err == nil {
			// Newest platform folder last alphabetically.
			for i := len(entries) - 1; i >= 0; i-- {
				if entries[i].IsDir() {
					candidates = append([]string{filepath.Join(platform, entries[i].Name(), "MpCmdRun.exe")}, candidates...)
					break
				}
			}
		}
	}
	var exe string
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			exe = c
			break
		}
	}
	if exe == "" {
		return "unsupported", "Windows Defender command-line scanner not found"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-Scan", "-ScanType", "3", "-File", path)
	hideConsole(cmd)
	out, err := cmd.CombinedOutput()
	detail := strings.TrimSpace(string(out))
	if len(detail) > 500 {
		detail = detail[len(detail)-500:]
	}
	if err == nil {
		return "clean", detail
	}
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 2 {
		return "threat", detail
	}
	if ctx.Err() != nil {
		return "error", "scan timed out"
	}
	return "error", detail
}

// -------------------------------------------------------------- shutdown

func shutdownSystemWhenDone() {
	cmd := exec.Command("shutdown.exe", "/s", "/t", "60", "/c", "BoltDM: downloads finished. Save your work.")
	hideConsole(cmd)
	if err := cmd.Start(); err != nil {
		log.Printf("shutdown-when-done failed: %v", err)
	}
}

func cancelSystemShutdown() {
	cmd := exec.Command("shutdown.exe", "/a")
	hideConsole(cmd)
	_ = cmd.Run()
}

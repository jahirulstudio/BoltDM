//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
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

func findBrowserApp() (string, []string) {
	candidates := []string{
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates, filepath.Join(local, `Google\Chrome\Application\chrome.exe`))
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			// --app gives a clean standalone window: closing it does not
			// stop the tray app or any download.
			return c, []string{"--app=" + uiURL, "--window-size=980,780"}
		}
	}
	return "", nil
}

func openUI() {
	if browser, args := findBrowserApp(); browser != "" {
		cmd := exec.Command(browser, args...)
		hideConsole(cmd)
		err := cmd.Start()
		if err == nil {
			return
		}
		log.Printf("browser app window failed, falling back: %v", err)
	}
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

// shellOpen opens a file or folder with the shell's "open" verb and a
// normal visible window. Explorer is a GUI process: launching it with
// HideWindow (SW_HIDE) can leave the folder window hidden, which is
// why tray "Open Log Folder" appeared to do nothing.
func shellOpen(path string) error {
	path = filepath.Clean(path)
	verb, _ := syscall.UTF16PtrFromString("open")
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	dir, _ := syscall.UTF16PtrFromString(filepath.Dir(path))
	r, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(dir)), swShowNormal)
	if r <= 32 {
		return fmt.Errorf("ShellExecute failed for %s (code %d)", path, r)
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

// openFilePath opens a downloaded file with its default app, IDM-style.
func openFilePath(path string) error {
	if err := shellOpen(path); err != nil {
		log.Printf("open file failed: %v", err)
		return err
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

// ensureExtensionAllowlist keeps Chrome from disabling the off-store
// extension (item 28): Chrome disables registry-installed CRX
// extensions unless the ID is in ExtensionInstallAllowlist. The
// installer writes it; the app self-heals it at startup so zip
// installs and policy cleanups recover on their own.
const extensionID = "ohldboliageoknhjodjbaedcgppdhpam"
const allowlistKeyPath = `Software\Policies\Google\Chrome\ExtensionInstallAllowlist`

func ensureExtensionAllowlist() {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, allowlistKeyPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		log.Printf("extension allowlist: %v", err)
		return
	}
	defer key.Close()
	names, err := key.ReadValueNames(0)
	if err != nil {
		log.Printf("extension allowlist read: %v", err)
		return
	}
	used := map[string]bool{}
	for _, name := range names {
		used[name] = true
		if v, _, err := key.GetStringValue(name); err == nil && v == extensionID {
			return
		}
	}
	for i := 1; ; i++ {
		slot := strconv.Itoa(i)
		if !used[slot] {
			if err := key.SetStringValue(slot, extensionID); err != nil {
				log.Printf("extension allowlist write: %v", err)
			} else {
				log.Printf("extension allowlist entry written (slot %s)", slot)
			}
			return
		}
	}
}

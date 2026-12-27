//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/systray"
)

// pngToICO wraps PNG bytes in a minimal ICO container (supported since
// Windows Vista) so the tray and taskbar show the app icon.
func pngToICO(png []byte) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))  // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // type: icon
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // count
	buf.WriteByte(128)                                      // width
	buf.WriteByte(128)                                      // height
	buf.WriteByte(0)                                        // palette
	buf.WriteByte(0)                                        // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // planes
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32)) // bit count
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(png)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(6+16)) // offset
	buf.Write(png)
	return buf.Bytes()
}

var trayExitRequested atomic.Bool
var trayMenuOnce sync.Once

// runTray keeps the tray alive across transient failures. At logon the
// shell tray may not be ready yet; if systray.Run returns without an
// Exit request, the server must keep running and the tray retries
// instead of the whole app dying silently.
func runTray() {
	for {
		systray.Run(onTrayReady, func() {})
		if trayExitRequested.Load() {
			return
		}
		log.Printf("tray exited unexpectedly; server keeps running, retrying tray in 5s")
		time.Sleep(5 * time.Second)
	}
}

func onTrayReady() {
	systray.SetIcon(pngToICO(iconPNG))
	systray.SetTitle("BoltDM")
	systray.SetTooltip("BoltDM — click to open")

	systray.SetOnTapped(func() { openUI() })

	trayMenuOnce.Do(func() {
		setupTrayMenu()
		// Keep the tray tooltip live: active count and total speed, so a
		// hover answers "is it downloading?" without opening the manager.
		go trayTooltipLoop()
	})
}

func trayTooltipLoop() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("tray tooltip loop recovered from panic: %v", r)
		}
	}()
	{
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			active := 0
			var speed int64
			if downloads, err := listDownloads(); err == nil {
				for _, d := range downloads {
					if d.Status == "active" {
						active++
						speed += d.DownloadSpeed
					}
				}
			}
			for _, d := range videoJobsAsViews() {
				if d.Status == "active" {
					active++
					speed += d.DownloadSpeed
				}
			}
			for _, d := range directJobsAsViews() {
				if d.Status == "active" {
					active++
					speed += d.DownloadSpeed
				}
			}
			if active == 0 {
				systray.SetTooltip("BoltDM — click to open")
			} else {
				systray.SetTooltip(fmt.Sprintf("BoltDM — %d downloading, %s", active, humanSpeed(speed)))
			}
		}
	}
}

func setupTrayMenu() {
	mOpen := systray.AddMenuItem("Open Manager", "Open the download manager window")
	mDownloads := systray.AddMenuItem("Open Downloads Folder", "Open the folder downloads go to")
	mLog := systray.AddMenuItem("Open Log Folder", "Open the folder with jdm.log")
	systray.AddSeparator()
	mAutostart := systray.AddMenuItemCheckbox("Start with Windows", "Run the manager automatically when Windows starts", autostartEnabled())
	mUpdate := systray.AddMenuItem("Update Video Engine", "Update yt-dlp (use if YouTube downloads stop working)")
	mTrust := systray.AddMenuItem("Trust BoltDM certificate", "Trust the BoltDM signing certificate so Windows stops warning about updates")
	systray.AddSeparator()
	mAbout := systray.AddMenuItem("About BoltDM", "Developer: Jahirul Islam (Jahirul Studio)")
	mGitHub := systray.AddMenuItem("GitHub", "Developer on GitHub")
	mFacebook := systray.AddMenuItem("Facebook", "Developer on Facebook")
	mTelegram := systray.AddMenuItem("Telegram", "Developer on Telegram")
	systray.AddSeparator()
	mExit := systray.AddMenuItem("Exit", "Stop the manager and the download engine")

	go func() {
		for {
			select {
			case <-mOpen.ClickedCh:
				openUI()
			case <-mDownloads.ClickedCh:
				openFolder(getSettings().DownloadDir)
			case <-mLog.ClickedCh:
				openFolder(dataDir)
			case <-mAbout.ClickedCh:
				openUI()
			case <-mGitHub.ClickedCh:
				openURL(devGitHub)
			case <-mFacebook.ClickedCh:
				openURL(devFacebook)
			case <-mTelegram.ClickedCh:
				openURL(devTelegram)
			case <-mAutostart.ClickedCh:
				on := !mAutostart.Checked()
				setAutostart(on)
				updateSettings(func(cfg *settings) { cfg.Autostart = on })
				if on {
					mAutostart.Check()
				} else {
					mAutostart.Uncheck()
				}
				log.Printf("start with windows: %v", on)
			case <-mUpdate.ClickedCh:
				go func() {
					summary, err := updateVideoEngine()
					if err != nil {
						log.Printf("video engine update failed: %v %s", err, summary)
					} else {
						log.Printf("video engine updated: %s", summary)
					}
				}()
			case <-mTrust.ClickedCh:
				go trustCertificate(true)
			case <-mExit.ClickedCh:
				log.Printf("exit chosen from tray")
				trayExitRequested.Store(true)
				shutdownAria2()
				systray.Quit()
				return
			case <-quitCh:
				trayExitRequested.Store(true)
				systray.Quit()
				return
			}
		}
	}()
}

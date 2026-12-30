# BoltDM next-version queue

Minor changes wait here and batch into the next real version
(user rule, 18 Dec 2026: no new version/test for one small item).
No bug-fix work starts without Jahirul's approval (user, 18 Dec 2026
11:46): list first, discuss, fix only on his go.

## For v2.1.17 (or the next real update)

1. **Remove subtitle download** (user, 18 Dec 2026 11:34: "সাবটাইটেল জিনিসটা আমার লাগে না... এটা list করে রাখো next version এর জন্য").
   - Remove: popup Subtitles checkbox + language select (download-popup.js), `subtitles` field in /api/video/download + playlist-download payloads, `fetchSubtitles` + `subtitleLangs` + ytInfo subtitle parsing (video.go), Subtitles field in videoJob/persistedVideoJob (keep JSON field harmless or drop; old video-jobs.json unmarshal ignores missing fields), formats response `subtitles`.
   - Keep: nothing subtitle-related. Video download itself unchanged.

2. **Behance image download fix** (user, 18 Dec 2026 11:36: Behance designs cannot be downloaded; make Download all images work there).
   - Verified live 18 Dec 2026: Behance project images are `mir-s3-cdn-cf.behance.net/project_modules/max_1200_webp/{hash}.jpg` (1200px webp, not full size). Size segment variants: `fs` works (full size, HTTP 206), `1400` works, `original` 404s on the tested image (302→404), `source` exists on some. Page also carries profile/tool/sidebar images (noise).
   - Collector changes (video-grabber.js): auto-scroll the page stepwise before collecting so lazy images load; also read `<picture><source srcset>`; on behance.net gallery pages keep only `/project_modules/` images; dedupe by image hash (same image at several sizes = one entry).
   - App-side upgrade (server.go): for Behance project_modules URLs, probe candidates in order `fs` → `source` → `1400` → URL as-is at add time and download the first that answers, so full-size JPEG lands instead of 1200px webp. Apply in addOneDownload (covers single-image menu and all-images picker).
   - Test: Behance gallery page (e.g. /gallery/95380589/B02) collects 3 project images, downloads land as full-size fs JPEGs; Ads of the World still works.

3. **Remove speed limiter** (user, 18 Dec 2026 11:39).
   - Remove: SpeedLimitKBps setting + manager field, aria2 `--max-overall-download-limit` start arg + changeGlobalOption, video external-downloader `--max-download-limit`, direct-download throttle code, speedLimitArg helper.

4. **Remove MP3 conversion** (user, 18 Dec 2026 11:39). Audio-only (M4A) download stays.
   - Remove: popup "Audio MP3" quality option + playlist MP3 choice, mp3 flag in /api/video/download + playlist-download payloads, yt-dlp `-x --audio-format mp3` branch, "converting" phase (extractRe + applyProgress MP3 branch), MP3 field in videoJob/persistedVideoJob.

Kept by user decision (18 Dec 2026 11:39): playlist download stays (helpful for downloading a saved playlist at once).

5. **Bug: Start with Windows does not start BoltDM after PC restart; extension shows OFF** (user, 18 Dec 2026 11:43).
   - Root cause verified in code: `autostartEnabled()` is true only when the Run entry equals the current exe's command, and `refreshAutostartPath()` rewrites only when enabled. After extracting a new version to a new folder, the Run entry still points at the old exe path, enabled() reads false, refresh does nothing, and at sign-in Windows launches the old (possibly deleted) path. Tray checkbox also shows unchecked although an entry exists.
   - Fix: refreshAutostartPath rewrites the entry whenever a JahirulDM Run value exists (any path), pointing it at the running exe; tray checkbox reflects entry-exists; log the rewrite.

6. **Bug: YouTube tab left idle loses the quality list until reload** (user, 18 Dec 2026 11:43: watch in another tab, return to the old YouTube tab, qualities do not load until page reload).
   - Likely causes in code: (a) app formats cache expires after 15 min, so the click pays a fresh extraction that can fail or crawl, while reload re-prefetches and warms the cache; (b) `pendingDownloads` is an in-memory Map, lost when the MV3 service worker restarts; (c) if YouTube rebuilds the player DOM, our button wrap can be removed while `video.dataset.jdmAttached` stays set, so scan() never re-attaches.
   - Fix: persist pending downloads in chrome.storage (same pattern as watchedDownloads); on tab visibility return, re-prefetch formats and verify the button wrap is still connected (clear the attached flag and re-attach if not); popup retries the formats request once before showing the fallback.

## Performance + security (user approved all, 18 Dec 2026 11:49)

7. **Manager polling cache** — cache /api/downloads server-side for ~1s so the manager page's 1-2s polling costs less CPU.
8. **Video concurrent fragments 8 → 16** — faster fragmented (HLS/DASH) video transfers where the server allows.
9. **Zip extract size cap** — limit total extracted bytes (zip-bomb defense) in handleArchiveExtract; stop with a clear error past the cap.
10. **Redact signed-URL tokens in jdm.log** — strip query strings from URLs before logging.
11. **Self-signed code signing for his PC** — sign BoltDM.exe with a self-signed certificate and give him the one-time trust step so Windows stops warning on his own PC. (No paid cert; personal use only.)

Evaluated and skipped: local API token. A token the extension can fetch can also be fetched by any local process faking an extension Origin, so it would not actually stop local callers; real protection needs native messaging, out of scope for personal use. Origin + Host guards already block websites.

12. **New UI: Liquid Glass style** (user, 18 Dec 2026 15:18). Current UI stays as-is for now. The new UI launches only after the known bug fixes above are done and verified; 3.0 then ships with bugs fixed + new UI together. Liquid Glass direction: frosted translucent surfaces, backdrop blur, specular edge highlights, layered depth — applied to the manager page and the extension popups (CSS backdrop-filter over a designed gradient backdrop, since the app window has no desktop behind it). Scope clarified by user 15:20: the glass UI lives inside the software only (manager + download popup), nothing on the desktop/background. Typography: as minimal and modern as possible — clean sans (his brand font Instrument Sans for Latin), tight hierarchy, less text, more whitespace. The download progress itself becomes a Liquid Glass liquid effect (user, 18 Dec 2026 15:22): liquid fill with a moving wave surface inside a glass track, in both manager rows and the popup. A design preview was delivered the same day (Space `boltdm-liquid-glass-ui-preview`, 18 Dec 2026 15:25 Dhaka: manager + popup Confirm/Progress/Complete/Video quality, animated liquid progress, light/dark toggle); Jahirul said he will give feedback later (15:26), so the design is unapproved and implementation into BoltDM still waits for bug fixes + his approval. Preview coverage gap found 18 Dec 2026 by matching the preview against the real v2.1.16 UI code (`exe/assets/ui.html`, `extension/download-popup.js`): the preview does not yet show the Error state (Retry + Open Source Page), the duplicate "Download anyway" state, the program-file warning, the playlist picker, the all-images picker, the offline Queued state, or the manager's batch Add All, Pause All/Resume All, Clear History and zip Contents/Extract controls. Those states must be designed in the same glass language before implementation, or the shipped UI will be inconsistent; feedback checklist: `~/workspace/proactivity/boltdm-liquid-glass-feedback/liquid-glass-feedback-checklist.md`. Performance guardrails agreed: blur only on static surfaces (header, cards, popup panels), never on scrolling rows; transform/opacity animations only; moderate blur radius with semi-opaque fallback. Design discussion with Jahirul before building; no work starts without his approval. Design preview (Space `boltdm-liquid-glass-ui-preview`): v1 colors rejected by him ("color sense khub e baje", layout fine); v2 faithful Apple Liquid Glass + HyperOS 4 copy (Apple system colors, Light/Dark, specular rim, HyperOS tiles) approved by him 18 Dec 2026 18:05 ("sundor ache") with one correction: the liquid progress fill becomes a blue→iPhone-green gradient. Implementation into BoltDM still waits for v2.1.17 bug fixes verified + his build approval. Progress bar direction settled 18 Dec 2026: he rejected the liquid wave/bubble rendering and two-shade splits; the bar is Windows 10 style — flat track, one smooth green gradient (no bands), periodic shine sweep; he approved it ("yes good") and asked for six improvements (leading edge glow, Connecting indeterminate segment, gradient dithering, completion flash, rounded leading cap, speed-reactive shine), applied to the preview the same day. Backup: preview v5 (Win10 bar, pre-improvements) exported to `~/workspace/download-manager/ui-backups/boltdm-ui-preview-v5-win10-bar-approved-2026-12-18.html`; artifact versions v1-v5 also remain restorable. He directed keeping a backup of the current version to roll back if needed (18 Dec 2026). Design APPROVED by Jahirul 18 Dec 2026 18:22 after the percent-typography fix (popup percent 45px/600, % sign 20px with 2px gap; manager percent 13px/600). Approved preview backed up at `~/workspace/download-manager/ui-backups/boltdm-ui-preview-APPROVED-2026-12-18.html`. This approved design is the build target for the UI step after v2.1.17 bug fixes are verified.

## 3.0 gate (agreed direction, 18 Dec 2026)

Sequence updated by Jahirul 18 Dec 2026 19:09: v2.1.16 retest first; then v2.1.17 ships items 1-11 (bug fixes, removals, performance, security) AND the approved Liquid Glass UI (item 12) together in one version; then one week of testing on v2.1.17 (full checklist on his PC + daily use, feature freeze, bug fixes only); if the week passes clean with no new bug, that code becomes 3.0 with the private GitHub repo and final guide. v2.1.17 build starts after his v2.1.16 retest feedback and his go.

## Token-cost working rules (his instruction 21 Dec 2026: follow strongly)

Full 18-rule hard rule: L24 in `~/workspace/RULES.md` (read only that entry when needed). This file follows it: entries are cause/fix/test in 3 lines; bug reports collect here first, fixes ship together in one version on his go.

## For the v2.1.18 fix round (his PC test findings; fix together on his go)

Test results 21 Dec 2026 11:16 (his PC): Restart autostart PASS (BoltDM starts itself after restart — item 24 fix confirmed). Download all images PASS (item 21 fix confirmed). 4K Merging text and Playlist download NOT checked yet — internet billing issue, running on mobile data; he will report both before 2.1.19 work starts. Fix round waits for his word after internet returns.

34. **Download speed: parallel range fallback (item 19e, now approved)** (his go 23 Dec 2026 00:34: "Download speed barate ja lage kor... token cost komate hobe, je way te kom consumption hoy sevabe korbi"). Main speed work already shipped in 2.1.18 (yt-dlp chunk 10M, fragments 32, aria2 disk-cache 256M, pipelining, 16 connections = aria2 ceiling). Remaining: direct/POST fallback downloads are single-connection; make them 4-8 parallel ranges. Token-cheapest route: no separate build; ships inside the 2.1.19 batch (items 27-33) on his build go. Custom 32-connection engine NOT approved (big token, uncertain gain on his 100 Mbps line).

33. **Approved-UI elements missing in the app** (his reports 21 Dec 2026 09:47-09:48: approved UI pieces not in the app; "Right side er download popup to current version e nai"). Muse's check 21 Dec 2026 against the approved preview: CSS design features all present; concrete visible gaps: (a) Confirm popup: approved design has "NEW DOWNLOAD" kicker, filename heading, "size · host" subline, Size/Type/Save to info card, and a combined Cancel + Start download pill bar; current confirm uses a "Download File Info" title, editable filename input and a plain info grid. (b) Manager rows: no file-type icon chips (archive/image/video/doc/audio). CORRECTION 21 Dec 2026 (gap audit): time-left DOES exist in the manager meta line (size · speed · ETA left) — the earlier "no time left" note was wrong. Full element audit 21 Dec 2026 (`~/workspace/proactivity/boltdm-ui-gap-audit-2026-12-21/boltdm-ui-gap-audit.md`): also missing — program-file Type "Windows program" line; duplicate card with Existing file date + Open existing button; complete popup Average speed + "Saved to" label; error popup "Downloaded X of Y · kept for resume" + Error code line; Queued popup state (Position in queue, Retry now — offline is notification-only now); all-images Select all + "N selected · X MB" summary. Present already: progress stats (Downloaded/Speed/Time left), video quality sizes, Open File/Folder on complete. Fix in 2.1.19 to match the approved preview (rename stays available in confirm); preview screenshots for his approval before shipping. His direction 21 Dec 2026 10:07: the approved UI must be implemented exactly as approved, element for element and state for state — not reinterpreted Muse's own way; merely listing the gaps is not enough. Verification standard: side-by-side screenshots of the app vs the approved preview for every popup state and manager element, shown to him before shipping; his 10:13 screenshots are samples confirming the gaps, and the approved HTML file is the sole source (his correction: "reference hobe keno, HTML file kholo"). His sample screenshots 21 Dec 2026 10:13 confirm the gaps: Confirm (NEW DOWNLOAD kicker, size·host subline, Size/Type/Save to card, Cancel + Start download pill bar — current buttons wrong/missing), Duplicate (ALREADY DOWNLOADED, Existing file date row, New file row, Open existing + Download anyway), Video quality (VIDEO DOWNLOAD kicker, host·duration subline, centered two-line quality tiles with 4K/QHD/Full HD/HD labels, selected tile blue, "Download 1080p" button), Complete (green check-circle icon, Saved to + Average speed rows, Open folder + Open file pill bar); pause-state icon also missing per his words; progress popup buttons not as approved. His summary: only the progress-bar style was carried over; the other popup designs were not placed. His direction 21 Dec 2026 10:13: not just the sampled states — every section and every popup design from the approved UI must be taken and coded exactly; no old conventional popup may remain; nothing missing, so no further UI feedback is needed from him (bug feedback may still come). The main agent ensures this personally; no subagents for the UI implementation, and no "agent made a mistake" explanations. His acceptance bar 21 Dec 2026 10:14: the approved UI file is the only source — nothing from outside it may be included; verification is by direct matching against it; on the new version he will discuss UI bugs only, and the question "why is a UI feature missing" must not arise. Ship gate built at `~/workspace/proactivity/boltdm-ui-gate-2026-12-21/boltdm-ui-gate.md` (10 popup panels + progress sub-states + manager sections, per-panel must-haves and current status); gate scope and functional extras (confirm rename, connections 8/16 only, complete-row path + Open File) approved by him 21 Dec 2026 11:13. No panel ships failing the gate; side-by-side screenshots shown for his approval before shipping. Ship gate built 21 Dec 2026: `~/workspace/proactivity/boltdm-ui-gate-2026-12-21/boltdm-ui-gate.md` — all 10 popup panels + progress sub-states (paused/connecting/merging) + every manager section with approved elements, current status, the 3 allowed deviations (popup edge-to-edge, manager frames minimal, completed rows plain), functional extras needing his one-time approval (inline rename, skip-confirm moved to Settings, connections 8/16 only, complete-row path + Open File, error line, settings controls + toolbar popup in the same language), and the ship check (side-by-side screenshots light+dark, no ship with a failing panel, his approval before shipping).

32. **Remove rounded glass card borders; everything edge-to-edge** (his direction 21 Dec 2026 09:43-10:10, final form 10:10: "round glass ta thakbe na, border ta thakbe na; border uitha oita purapuri edge to edge hoibe, baki design ja ache tai thakbe"). Scope split by surface: POPUP — the rounded glass border goes, the popup runs fully edge-to-edge, everything else exactly as approved (his 10:10 direction was given on the popup samples). MANAGER — the link-paste frame and other frames become minimal (not eye-catching), completed rows plain with no glass card (he clears history); active rows and all other approved design (layout, elements, typography, Liquid Glass material, progress bar) stay exactly as approved. Applies together with item 33's exact-approved-UI implementation. Ship gate: `~/workspace/proactivity/boltdm-ui-gate-2026-12-21/boltdm-ui-gate.md`. Show side-by-side screenshots for his approval before shipping.

31. **Chrome notification before BoltDM takeover; file downloads in BoltDM but looks "not found"** (his reports 20 Dec 2026 22:57-22:58: Pinterest 2nd time that day, once more probably Drive; file DID download in BoltDM; he called it noticeable).
    - Cause: same pre-cancel awaits as item 27 let Chrome show its bubble first; harm is confusion/double notification, plus a hardening gap: cancel+erase before popup confirmation could lose a download silently if the popup is missed.
    - Fix: item 27 cancel-first; completion notification always fires with Open File/Open Folder; popup-closed recovery (windows.onRemoved → "Download not started" notification with Download action).
    - Test: Pinterest image + Drive captures show no Chrome bubble (or sub-second flash); completion notification appears; Open File opens from the BoltDM folder.

30. **Open File / Open Folder opens Explorer behind other windows, taskbar flashes** (his report 19 Dec 2026 20:46).
    - Cause: Windows foreground-lock denial; BoltDM is a background tray process, so Explorer opens without foreground rights and the taskbar button flashes.
    - Fix: after opening, bring Explorer forward (AllowSetForegroundWindow; find the CabinetWClass window; AttachThreadInput + SetForegroundWindow; HWND_TOPMOST→HWND_NOTOPMOST toggle fallback). Applies to Open File/Folder, tray folder items, completion-notification buttons.
    - Test: Chrome maximized in front → Open File/Folder shows Explorer in front, file selected, no flash.

29. **Popup window height wrong on his PC: scrollbar + empty space + stretchable** (his screenshots/words 19 Dec 2026 18:49; his decision 18:50: next version, batched into 2.1.19; checklist A6 FAIL).
    - Cause (code read 19 Dec 2026): fitWindow measures once per render before the Instrument Sans webfont loads; after the font swap heights shift a few px, no refit (no document.fonts.ready hook) → overflow shows a scrollbar + dead space. Headless proof (365px fit) does not reproduce on his PC.
    - Fix: measure panel.scrollHeight; refit on document.fonts.ready + one delayed refit (250ms) after each render; overflow hidden when content fits; keep maxH cap. Refit runs on every render, so it covers the progress popup too — his answer on which view stretches is not needed.
    - Test: headless Chrome at 100%/125%/150% DPI with slow font load simulated: no scrollbar, window height == content + chrome within 4px; both video-confirm and progress views.

28. **Major: Chrome disabled the registry-installed extension** (his screenshot 19 Dec 2026 18:18: toggle Off/greyed, off-store warning).
    - Cause: Chrome disables off-store CRX installs by default; toggle cannot be turned on manually (research 19 Dec 2026). Workaround done: he ran the HKCU ExtensionInstallAllowlist reg add at 18:20 (success); extension confirmed working by 18:49 (video popup with formats). Side effect: Chrome shows "Managed by your organization" (harmless).
    - Fix: installer writes the allowlist entry (free numeric slot or reuse); uninstaller removes only our entry; app self-heals the entry at startup (zip installs too); guide explains the "Managed" line. Web Store unlisted listing only if policy ever breaks (not planned).
    - Test: fresh install → extension enabled with no manual steps, survives Chrome restart; uninstall → entry and extension gone.

27. **1 of 12 Google Drive downloads escaped BoltDM capture** (his v2.1.17 test, reported 19 Dec 2026 18:05; escaped file ~3-4 MB, corrected by him 18:10; BoltDM detected it late).
    - Cause: onCreated awaits isInterceptEnabled (storage) + checkHealth (fetch, 3s cache, 1500ms timeout) BEFORE cancel; on a busy PC cancel can lag ~1.5s + SW wake, enough for a 3-4 MB file to complete in Chrome (cancel no-ops, file stays, late popup can duplicate). Secondary: popup-open failure under 12 simultaneous popups falls back to Chrome. Local repro 19 Dec 2026 (33 downloads, 0 escaped) did not trigger it; mechanism is real in code, his PC evidence (items 27+31) decides.
    - Fix: cancel-first (in-memory intercept cache via storage.onChanged; cancel+erase immediately; health decides queue vs handoff after cancel); already-completed → removeFile + erase + still hand off; popup-open failure retries once before Chrome fallback; capture-outcome log per download id; Drive confirm=t handling + knownSize sanity (far-below size → error + one auto-retry).
    - Test: rapid-fire 12 incl. tiny files headless: all 12 in BoltDM, zero Chrome-completed; his Drive multi-file retest confirms on the real surface.

## For v2.1.18 — SHIPPED 19 Dec 2026 17:30 (his go 17:15: "bugs gulo fix kore felo and exe kore felo", "proper ekta windows tool banao")

All items 13-26 shipped in v2.1.18 + extension 0.4.5 + signed NSIS installer.
Delivery: BoltDM-Setup-v2.1.18.exe (58,257,520 bytes, sha256 054b0eb7c90b13208df1647d23ee4f3641dbd084d4e2530e1298401141be7134, Drive id 1OaGUvZ7sjkv6YOpgb6zXmlepOLl-pISP) and BoltDM-v2.1.18.zip (70,194,227 bytes, sha256 a5d624aa5816afc4433e8d9f29e92ba2263415aa5c21ae1514a8e259f628f26d, Drive id 1Z2_cc27CFS0UhKxsnIt7qn67hMjGhXSC). Packaged BoltDM.exe sha256 b989cba00e1d79d129526a3ffacd2bc020eba7406c210dfd59719002d6d5d455; signature verified ok from the zip copy. Self-check: go test pass (incl. new merging-latch, clamp, sanitize, Magnific tests), Linux+Windows vet clean, node --check clean, functional tests 19/19 (merging phase observed live, playlistCount=2 via watch+list URL), extension browser test 7/7 (images Download Selected works, popup edge-to-edge 720x560 square corners). Speed item 19(e) parallel direct fallback deferred (low priority per his judgment rule). The 3.0 bug-free week restarts from this build: fresh daily-use week + full checklist on his PC, then 3.0 + private repo. His PC verification still owed: installer run, Chrome Add-extension prompt, old unpacked extension removal, autostart after restart (tonight's reg-fix proof is superseded by the installer/code fix), Open File/Folder select, tray Open Log Folder, AOTW images, 4K merging text, playlist button, Behance unsupported notice.

13. **Certificate trust inside the app** (user asked 19 Dec 2026 00:41: "certificate trust tumi software e add kore dite parona?").
    - BoltDM embeds its signing certificate (DER) and, on Windows startup, checks the CurrentUser Root + TrustedPublisher stores by thumbprint; if missing, it adds the cert itself (crypt32 CertAddCertificateContextToStore via syscall, platform_windows.go). Windows shows its own one-time confirmation dialog for the Root store; after Yes, no certutil commands ever needed and every future version signed with the same cert opens without warnings.
    - Honest limit: the very first run of an untrusted build still shows SmartScreen once, because trust must exist before launch; the app can only install trust after it starts. After that first run, all later runs and updates are clean.
    - If he declines the Windows dialog, remember it in config (do not nag every launch) and keep a tray menu item "Trust BoltDM certificate" to retry manually.
    - Status: his decision 19 Dec 2026 00:42 — batch into the next version (2.1.18 after the test week), not an immediate update.

14. **Proper Windows installer instead of zip pack** (user asked 19 Dec 2026 00:43: "ei tool ta ki other software er moto device e install kora jayna evabe alada pack na kore?").
    - Build BoltDM-Setup.exe with NSIS (makensis runs on Linux, so the installer can be built here). Per-user install to %LOCALAPPDATA%\Programs\BoltDM (no admin/UAC prompt), Start Menu + Desktop shortcuts, uninstaller in Settings > Apps, autostart entry set to the stable install path, in-place upgrade for future versions, data folder stays %LOCALAPPDATA%\JahirulDM.
    - Extension: package as signed .crx and register via HKCU\Software\Google\Chrome\Extensions\<id> (external extension method). Chrome then offers a one-click "Add extension" prompt on next start; no Developer mode, no Load unpacked, fixed path so it never breaks. Chrome does not allow fully silent extension installs outside the Web Store, so that one click remains.
    - Certificate trust (item 13) can happen inside the installer with a consent checkbox, even cleaner than in-app.
    - First installer run still shows SmartScreen once (same trust limit as item 13); after trust, future installers open clean.
    - Status: Jahirul chose "next version" 19 Dec 2026 00:44. Muse then wrongly started building the installer immediately (NSIS script + a test BoltDM-Setup.exe wrapping v2.1.17 in installer/, CRX packed, extension id ohldboliageoknhjodjbaedcgppdhpam); Jahirul corrected this at 00:46 — he had not approved building now. Work stopped; the prepared files stay unused until his go for 2.1.18. Lesson restated: preparation/building counts as work and needs his approval first, same as fixes.

15. **Bug (his test, 19 Dec 2026 00:53, screenshot): download popup has huge blank space below the glass card.** His words: "eto blank space ken niche? khub baje lagche, card er size popup er sathe fixed thakbe, no negative space."
    - Root cause confirmed in code: new popup CSS sets `body { min-height:100vh }`, so `fitWindow()`'s `document.body.scrollHeight` always equals the full window height and the window never shrinks to the card (initial popup height up to 560 from background.js).
    - Fix plan: panel fills the popup exactly (body height 100vh, panel height 100% with overflow-y auto) so no blank space can appear at any window size; fitWindow measures the content's natural height via getBoundingClientRect (content bottom minus panel top plus paddings plus real window chrome height) instead of body.scrollHeight.
    - Added by Jahirul 19 Dec 2026 00:55: no rounded floating card either ("card e emon round shape lagbe na, ulta kharap dekhay"). The popup UI goes edge-to-edge filling the whole window with square corners, no margin gap around a rounded panel. This overrides the approved preview's rounded popup panel for the popup surface. His decision 00:57: popup only; manager page cards keep the approved rounded glass design.
    - Status: his decision 19 Dec 2026 00:54 — stays in the test-week bug list, fixed together with the other test bugs in 2.1.18 on his go.

16. **Bug (his test, 19 Dec 2026 00:59): file download popup's Open Folder only opens Explorer, does not go to the file's location.**
17. **Bug (his test, 19 Dec 2026 00:59): download-complete popup options do not work — Open File / Open Folder only open Explorer, never reach the downloaded file's location.**
    - Code review 19 Dec 2026: path resolution is sound (resolveGidPath stats the real file; popup would show an error otherwise, and he saw none). Background forwards gid correctly to /api/open-file and /api/open-folder. Suspect is the Windows execution layer in platform_windows.go: revealFilePath calls SHOpenFolderAndSelectItems(filePidl, 0, 0, 0) from a Go HTTP goroutine thread with no COM initialization, and openFilePath launches the file via explorer.exe "path" instead of ShellExecute. Both can degrade to "Explorer opens, nothing selected/opened."
    - Fix plan: reveal via LockOSThread + CoInitializeEx, parent-folder pidl + child pidl form SHOpenFolderAndSelectItems(parent, 1, &child, 0), keep /select fallback, log hr + path taken; open file via ShellExecuteW "open" verb. Root cause CONFIRMED by his jdm.log 19 Dec 2026: "SHOpenFolderAndSelectItems failed ... hr=2147746288" = 0x800401F0 CO_E_NOTINITIALIZED (COM never initialized on the HTTP goroutine thread), on both the video file and the Magnific zip; the /select fallback then landed on Home. Also from the log: a downloaded video filename kept leading spaces ("        [5qoUdhFY77c].mp4") — trim leading/trailing spaces and dots in filename sanitization as part of this fix.
    - Status: listed 19 Dec 2026. Jahirul confirmed 01:00: Explorer opens at Home — the reveal instruction fails outright and Explorer falls back to its default, matching the suspected Shell-call failure + /select fallback failure. Fix together with test bugs on his go; jdm.log would pinpoint which step failed, but the fix covers both paths.

18. **Freepik name is outdated (his test, 19 Dec 2026 01:01): "manager e freepik likha, now freepik bole kichu nai"** — Freepik rebranded to Magnific.
    - Two spots: Settings label "Folder per website (Freepik, Envato...)" in ui.html, and the site-folder map in main.go (freepik.com → "Freepik"). magnific.com already resolves to "Magnific" via the generic fallback.
    - Fix: label becomes "(Magnific, Envato...)", map freepik.com and magnific.com both to "Magnific" so old and new links land in one folder. His existing Freepik folder on disk stays untouched; new downloads go to Magnific.
    - Status: listed 19 Dec 2026, batched with test fixes on his go.

19. **Download speed improvements for next version** (Jahirul asked 19 Dec 2026 01:02 to look into it; analysis done same night, awaiting his go to include).
    - Current state: aria2 split/connections 16, min-split-size 1M, disk-cache 64M, file-allocation none; video via aria2 -x16 -s16, fragments 16; no yt-dlp http-chunk-size.
    - Hard ceilings verified with the bundled aria2c: max-connection-per-server must be 1-16, min-split-size must be >= 1M. So 16 connections per server is the aria2 ceiling (IDM reaches 32 with its own engine); beating it needs a custom multi-connection engine, big work, only worth it if servers throttle per connection.
    - Proposed: (a) yt-dlp --http-chunk-size 10M (chunked requests defeat YouTube per-connection throttling, the biggest likely win); (b) concurrent-fragments 16 → 32; (c) aria2 disk-cache 64M → 256M (fewer disk stalls on large files); (d) --enable-http-pipelining=true (helps some servers, test before keeping); (e) parallel range-based direct fallback (4-8 ranges) so POST/fallback downloads are not single-connection slow — medium work, fallback cases only.
    - Jahirul's decision 19 Dec 2026 01:05: keep only if useful ("eta kajer kina jodi kajer hoy rakho"). Muse's judgment applied: (a) keep — real win against YouTube throttling; (b) keep — helps fragmented formats, low risk; (c) keep — cheap, helps on slower disks; (d) keep test-gated — ship only if testing shows no server misbehavior; (e) keep in list at low priority — useful but rare cases, after core fixes. Item 20 (clamp bug) kept unconditionally.
    - Honest expectation: his test screenshot showed 8.9 MB/s (~71 Mbps) on a 1.4 GB YouTube video; chunk-size + fragments can recover throttled speed on YouTube, but total speed still caps at his line and the server.
20. **Bug found during speed analysis: Settings Connections can be set to 32, but aria2 rejects max-connection-per-server above 16 and fails to start.** clampConnections allows 32; aria2c verified to error "max-connection-per-server must be between 1 and 16". Setting 17-32 would break aria2 on next app launch (and RPC adds). Fix: clamp connections to 16 everywhere (settings clamp + aria2 args + RPC options). Latent bug, not yet triggered (default 16).

21. **Bug (his test, 19 Dec 2026 01:08, screenshot): all-images picker shows "getPending is not defined" and Download Selected does nothing.**
    - Root cause confirmed in code: background.js line 769 (jdm-download-images handler) calls getPending(msg.token), a helper that no longer exists after the v2.1.17 pending-persistence rework; every other handler uses pendingDownloads.get(msg.token). The ReferenceError is caught and returned to the popup, so no selected image downloads. The picker itself works (14 images found on the Ads of the World Surreal Winter page).
    - Fix: line 769 → pendingDownloads.get(msg.token); also delete the pending entry + savePending() after the images download, matching other handlers. Add a handler-path exercise (images download) to the next self-check; the v2.1.17 headless check loaded the extension but never pressed this button.
    - Status: listed 19 Dec 2026, batched with test fixes on his go.

22. **Bug (his test, 19 Dec 2026 01:09): all-images does not work on Behance at all ("behance e kaj e korena").**
    - Code review: content script matches all URLs (all_frames, document_idle); background sends jdm-collect-images to frame 0; Behance branch auto-scrolls, reads picture/source srcset, keeps /project_modules/ URLs, dedupes by hash. Live Behance gallery page checked 19 Dec 2026: project images are /project_modules/max_1200_webp/ URLs, so the filter targets the right URLs.
    - Symptom confirmed 19 Dec 2026 01:10: nothing happens at all — no picker, no notification. Likely causes: the long auto-scroll collection on tall Behance pages outlives the MV3 service worker (~30s), killing the handler silently; or the Behance tab predates the extension update so no content script answers (notification may have been missed). Either way the click gives zero feedback, which is itself the defect.
    - Fix plan: (1) collect from DOM first without scrolling (Behance embeds picture/source srcset in the HTML), scroll only if the DOM pass finds fewer than 2 project images, with a ~6s hard cap and incremental collection during scroll; (2) open the picker popup immediately in a "Collecting images…" state so a click never looks dead; (3) keep total collection well under worker lifetime, background timeout falls back to partial results; (4) add the scripting permission and, if sendMessage fails, inject the collector via chrome.scripting.executeScript and retry once (stale tabs work without manual refresh); (5) failures land in the picker as a clear error state, not only a notification.
    - Status: superseded 19 Dec 2026 01:10 — Jahirul put the Behance image-download feature on the remove list instead of fixing it ("behance theke image download er ei feature remove list e rakho"). Final scope confirmed 01:11: remove ALL Behance image conveniences. His added reason 01:12: single-image download from Behance also does not work on his PC, so the feature is dead weight ("ojotha tools vari korar dorkar nai"). Removal list: (1) extension Behance collector branch (auto-scroll, /project_modules/ filter, hash dedupe) deleted; Behance pages excluded from all-images with a clear "not supported" message instead of silence; generic all-images on other sites stays (item 21 fix still applies). (2) app-side upgradeBehanceURL + segment cache + its tests removed; Behance image URLs download as-is like any other site, no fs/1400 full-size probing. (3) No Behance-specific image code remains anywhere. Note: if generic single-image download still fails on Behance after removal, suspect CDN header requirements (referer/UA) as a generic robustness issue, not a Behance feature.

23. **Bug (his test, 19 Dec 2026 01:16): "Merging" text does not appear during video merge (checklist 20).**
    - Code review: merging phase is set two ways — state-based (DownloadedBytes >= overall estimate and current stream done → Phase=merging, skipped for audio-only jobs) and [Merger] output-line detection; popup and manager both render the phase.
    - Confirmed real 19 Dec 2026 01:16: his test was 4K (separate video+audio streams, real merge), still no Merging text, and percent sat stuck at 99 (the 99.9 cap) during the merge. Code review: both yt-dlp stdout and stderr feed handleVideoLine, so the [Merger] line should be seen; likely failure is the phase being cleared again — applyProgress resets Phase to "" whenever a later progress line shows overall > DownloadedBytes (estimate overshoot from approximate format sizes), and stdout/stderr scanner ordering lets a late progress line erase the merger flip within the 1s UI cache window.
    - Fix direction: latch the merging phase — once set by the [Merger] line or by all expected streams being banked (stream-count completion, not byte-estimate equality), never clear it until the job completes or errors; remove the estimate-based phase reset.
    - Status: confirmed bug, listed 19 Dec 2026; batched with test fixes on his go.

24. **Bug (his test, 19 Dec 2026 09:27): Start with Windows still does not work — PC on, BoltDM did not start (checklist 2 FAIL).**
    - Code review: Run entry written with quoted path + --tray, refreshAutostartPath repoints on every manual start (he ran v2.1.17 last night), tray toggle logic correct. Likely causes: no Run entry exists (never enabled or toggled off under v2.1.16's misleading checkbox), or Windows disabled the entry via StartupApproved (Task Manager Startup) which our code never checks — checkbox would still show ticked while Windows silently skips it. Minor: autostartCommand uses Go %q (doubled backslashes); works but should be plain quoting.
    - Fix plan: plain quoting; read StartupApproved\Run state, checkbox reflects real launchability, enabling clears the disabled flag; log entry value + approval state at startup; read back after writing.
    - Diagnosis from his jdm.log (19 Dec 2026 09:37): Windows never launched BoltDM at boot — no "starting" line between 01:19 and his manual 09:22 start. His v2.1.17 exe is on local disk (C:\Users\jahirul\Downloads\BoltDM-v2.1.17, confirmed 09:47), so the Google Drive mount theory is dead (the old v2.1.15 entry pointed at I:\My Drive, but the 00:49 repoint moved it to the local v2.1.17 exe). Mark of the Web theory also dead: his Properties screenshot 09:49 shows no Unblock section on the exe. ROOT CAUSE CONFIRMED 19 Dec 2026 10:02 by his reg query screenshot: the Run value literally reads "C:\\Users\\jahirul\\Downloads\\BoltDM-v2.1.17\\BoltDM.exe" --tray with doubled backslashes (Go %q quoting in autostartCommand), and Windows 11 (build 26300) does not launch it. Fix: plain quoting ("\"" + exe + "\" --tray"), read back and log the written value. Interim workaround given: reg add the single-backslash value, restart without manually starting BoltDM first (any start rewrites the doubled form until the fix ships); persistent interim option: Startup-folder shortcut + tray toggle off. Restart test deferred by Jahirul 19 Dec 2026 10:03 (heavy work, restart in ~12-14 hours); he ran the reg add at 10:04 anyway (operation completed successfully, screenshot). Warned: do not exit/reopen BoltDM before the restart or the entry reverts to doubled form; if reopened, re-run the reg command right before restarting.
    - Fix plan: the installer (item 14) solves this permanently (installed exe carries no MOTW, local path, plain quoting). App hardening: plain quoting (no %q); detect own-exe MOTW at startup and log + tray-hint the unblock/cert-trust step; decouple server lifetime from tray (retry tray init instead of exiting); log tray Run return + --tray launch marker; panic recovery into jdm.log.
25. **Bug (his test, 19 Dec 2026 09:27, screenshot): after PC on, "Download queued" notifications fired 2-3 per second for ~2 minutes (+19 stacked) though he queued nothing.**
    - Mechanism: autostart failed → app offline → Chrome restored/retried downloads at startup → each downloads.onCreated cancels + queues + notifies with a unique notification ID (boltdm-queued-<timestamp>), no throttle, no URL dedupe; Chrome's resume retries multiply events. Queue itself fills with duplicates.
    - Fix plan: stable notification ID with 5-minute throttle (like the offline notice); dedupe queue by URL; repeat onCreated for a recently queued URL cancels silently without re-queue/notify (breaks the resume loop); cap queue length; drain faster when the app opens.
    - Immediate relief: opening BoltDM manually drains the queue (app duplicate detection drops repeats) and stops the spam. Checklist 13 (Queued) therefore partial: queueing works, notification behavior fails.
    - Status: items 24-25 listed 19 Dec 2026; batched with test fixes on his go.

26. **Bug (his test, 19 Dec 2026 09:35; he notes it is an old bug): tray "Open Log Folder" does not open.**
    - Code review: openFolder launches explorer with hideConsole (SysProcAttr HideWindow=true → SW_HIDE). Explorer is a GUI process with no console to hide; SW_HIDE can make the folder window open hidden, so nothing appears. Errors from cmd.Start are also swallowed. Same hideConsole is used by openFilePath/revealViaExplorer (items 16-17 family).
    - Fix: launch Explorer/ShellExecute with SW_SHOWNORMAL (no HideWindow for GUI launches), log failures. Covers Open Log Folder, Open Downloads Folder, and the explorer fallback in reveal.
    - Workaround given: File Explorer address bar %LOCALAPPDATA%\JahirulDM.
    - Status: listed 19 Dec 2026; batched with test fixes on his go.

## Test-week results so far (v2.1.17, from 19 Dec 2026)

- PASS: category sorting — zip downloaded from Magnific landed in Compressed; Jahirul confirmed 01:06 that current behavior is what he wants (no per-website folder change).
- FAIL (item 15): popup blank space below card + rounded floating card; fix = edge-to-edge square popup, batched.
- FAIL (items 16-17): Open File / Open Folder only open Explorer at Home, never reach the file.
- Note (item 18): Freepik name outdated in manager; rename to Magnific queued.
- PARTIAL (item 21): all-images picker found 14 images on Ads of the World, but Download Selected fails with "getPending is not defined".
- PASS (checklist 9, pause half): YouTube video pause works (his test, 19 Dec 2026 01:12). Resume half still to confirm.
- PASS (checklist 3): idle YouTube tab works (his test, 19 Dec 2026 01:16).
- PASS (checklist 24, audio half): audio-only download arrives as M4A (his test, 19 Dec 2026 01:16).
- FAIL/PARTIAL (checklist 20): Merging text does not appear (item 23, confirmed: 4K, percent stuck at 99).
- PENDING (checklist 25): playlist — he saw the single-video quality list from a playlist page and asked how playlist download works; flow explained (playlist button above quality list → picker). He will test later (19 Dec 2026 01:17).
- FAIL (checklist 2): Start with Windows did not start BoltDM on PC boot 19 Dec 2026 (item 24).
- PARTIAL (checklist 13): offline queueing works but spams "Download queued" notifications (item 25).
- PARTIAL (checklist 29): Clear History works (jdm.log 09:31: 1 entry removed, files kept); search/filter still to confirm.
- Log evidence 19 Dec 2026: autostart never launched at boot (item 24, root cause confirmed 10:02: doubled-backslash Run value from Go %q quoting; exe is on local C:, reg fix applied 10:04, restart proof pending tonight); SHOpenFolderAndSelectItems hr=0x800401F0 CO_E_NOTINITIALIZED confirms items 16-17; video retry ladder recovered from aria2c code 22 to complete; weekly yt-dlp update hit GitHub 403 rate limit (harmless, retries next week).
- Checklist mapping after night 1: done/known — 8 (downloading UI seen, blank-space bug item 15), 9 pause PASS, 11/18 FAIL (items 16-17), 19 category half PASS, 21 FAIL (item 21), 22 partial (settings opens, Freepik label item 18). Void by removal decision: 4, 5 (Behance). Remaining: 1, 2, 3, 6, 7, 9-resume, 10, 12 (remaining popups), 13, 14, 15, 16, 17, 19 (per-website half), 20, 22 (save half), 23, 24, 25, 26, 27, 28, 29.

## v2.1.17 delivered 18 Dec 2026 (23:58 Dhaka)

Jahirul gave the build go at 23:44 ("ok start now") before v2.1.16 retest feedback, so v2.1.17 carries the v2.1.16 fixes unverified on his PC; the one-week test is the verification gate. All 12 items above shipped. Muse self-verified before delivery (his 23:47 instruction: Muse checks itself, fixes bugs first, one combined report): go test + vet (Linux/Windows) pass; node --check pass; functional Linux tests 22/22 + 5/5 (Behance fs upgrade proven: 1,156,856-byte JPEG 1517x1920; batch/duplicate/clear-history/settings clamp pass); visual checks of manager (light/dark/mobile), popup (active/complete/error/file-confirm/video/playlist/images), toolbar popup; 6 bugs found and fixed during self-check (popup complete/error header speed, pending-restore race, non-video prefetch, log URL redaction in error text, zip corrupt-entry mislabel, popup grid/playlist/Add-All layout). Signed with self-signed cert CN=Jahirul Islam (signing/boltdm-signing.pfx, password in signing/pfx-password.txt, cert shipped as BoltDM-Certificate.cer with certutil trust step in guide); osslsigncode verify ok with cert trusted. Zip: ~/workspace/your_files/BoltDM-v2.1.17.zip (70,184,730 bytes, sha256 6490f019e272ff4627dae01c366ca30984161077513bbe03664d575a334d86cd); Drive backup verified, file id 1BMv2UaLjItPvZBwbJMaZ6hHposr5o2nx. Extension 0.4.4. Next: his one-week test; bugs → list first, discuss, fix together in 2.1.18; clean week → 3.0 + private GitHub repo.

- UI note (23 Dec 2026): dark only, no light version (theme toggle removed). Popup action bar: ghost buttons get own glass fill so Pause/Cancel read as two buttons.
- UI note (23 Dec 2026): no outer shape box around popup buttons; buttons stand alone.

## v2.1.19 shipped 23 Dec 2026
- Items 27-34 done. Setup 58,270,344 B sha256 7d1f9dd5...cf00, Drive id 1WKJGXvHbmLU7H5JS_QOHOQk4ntVlZ1AH. Zip 70,053,969 B sha256 957be055...a7ba, Drive id 1yfasI_W5lA8RTc6olSjgKyuLEWN3JBgd. Extension 0.4.6.
- Update report format (user, 23 Dec 2026): What's new / Bug fix / Instructions, professional coding words.
- GitHub: local repo committed (938776c, signing excluded), push pending gh login by user.
- Security hardening to 10/10 requested 23 Dec 2026: analysis first, list, fix on approval.
- Release rule (23 Dec 2026, hard): 2.1.19 to GitHub untested; bug reports become GitHub issues; update per 20 bugs unless major.

## v2.1.20 shipped 23 Dec 2026 (security hardening)
- Session API token, exact extension origin, SSRF guard, redirect header strip, server timeouts. Setup sha256 ec8ee472...f0f9 Drive 1-Mqi-nNskne06KkUJnoLIS85yNp6SZZS; zip 50020a15...7489 Drive 1Y4CcGeN3vBTK2CPviWi-uCL8_ADut2CF. Extension 0.4.7.
- GitHub access: gh CLI logged in as jahirulstudio on this VM (device-code approval by user, 23 Dec 2026). Repo: jahirulstudio/BoltDM (private). If login is ever lost, run: gh auth login --hostname github.com --git-protocol https --web, give user the one-time code + https://github.com/login/device, wait for his approval, then gh auth setup-git.
- Terminology (user, 23 Dec 2026): say "hotfix", never "emergency fix".

## Rust note (25 Dec 2026)
Mainul suggested Rust (trend, apps faster). Jahirul: note it, no move without his approval. Code is fairly stable now; if Rust ever, likely after stable 3.0 release. Muse to raise it proactively only when Rust trend is clearly strong and a version is being planned. Estimate given: full rewrite 1.5–2.5M tokens, 2–4 weeks incl. test/bugfix.
## Feature list
- #12 Social media video download button/popup beside video (FB/IG), download goes direct to BoltDM (Mainul, 27 Dec 2026)

## v2.3.0 shipped 27 Dec 2026
- All 28 open issues (#1-4, #6-29) implemented in one batch on Jahirul's go. Extension 0.5.0.
- Setup 58,349,992 B sha256 231c2338e9a45b512cd313b75789191ff622c67a414ad0d8ec4ccfa4e2efdb1d Drive id 1MwvDifv5H8Odx_WmZlgFejmLV9iKxV7U.
- Zip 70,334,002 B sha256 8959f7254e520b41295bf22db28ed6092575446b54c9e797ae66a47488ffec93 Drive id 1yvsCWrGy0CzOS0y6CeFQVzJxBnBgkDyr.
- Gaps: Buy Me a Coffee account/link to confirm; Opera/Arc registry paths unverified; HKLM policy needs elevation; no live Windows/Chrome/Brave/FB/IG test yet (his PC test next); update check needs public GitHub release.

## v2.3.1 hotfix shipped 27 Dec 2026
- Fixes #30-36 from Jahirul PC test: aria2 RPC stale-port fallback + installer kills stale aria2c (#36), manager token refresh on 401 (#32), extension origin token-gated again for unpacked ids + forcelist/local update.xml (#35), installer non-solid compression progress (#30), dark welcome/finish bitmap, finish link removed (#31), Scheduler/Settings/About/Exit in 3-dot menu, power button removed (#33/#34). Extension 0.5.1.
- Setup 70,420,672 B sha256 343329d3...b8bb4 Drive 1ceFKXCByWs7pkXmsQ6WgHepct6draIQW. Zip 70,331,266 B sha256 0ea38b90...0057 Drive 1fEgCphtr-5mCwsmV429sEUqTByB3UKAh.
- Tests: go test pass, vet linux+windows pass, node --check pass. No live Windows test yet.

## v2.4.0 shipped 27 Dec 2026
- Fixes #37-45: installer reverted original light NSIS (#45/#37), 3-dot menu opaque+stacking (#38), extension folder+CRX in pack with guided Load unpacked (Chrome blocks off-store auto-install; no Web Store) (#39), merging latch at 99% final stream (#40), progress popup font reduced (#41), cancel-first capture, no double Save As; offline queues (#42), filename selection excludes extension (#43), newest first (#44). Extension 0.6.0.
- Setup 70,561,112 B sha256 76713fa9...48b7 Drive 1JtsPx0_SVCZ771bcBadzokngPP2bFe2m. Zip 70,473,026 B sha256 9916aa14...7893 Drive 1RcvdAxrfxN-Nq2FUZttJjcFNfAs7qZh6.
- Tests: go test pass, vet linux+windows pass, node --check pass, signatures verify. Live Windows test his.

- Packaging rule (Jahirul 28 Dec 2026): zip contains ONLY extension from now on.
- Bug notes per version separate list, numbering restart each version for Jahirul report. GitHub issue numbers are total history.
- Guide only at public release, not for Jahirul/Mainul.

## v2.4.1 hotfix shipped 29 Dec 2026
- Fixes #46-50: double Download button dedupe, FB feed permalink broaden, Chrome download UI/notification off, captured request headers forwarded (PDF 403), 3-dot menu z-index/overlap. Animation transitions smoother (menu/page/buttons). Extension 0.6.1.
- Setup 70,562,192 B sha256 342485f5...226a Drive id 1ItxyYznWTsCBWEUpXPF9XK5fXE_sZgTg. Zip extension-only 143,921 B sha256 c6eed388...647 Drive id 1N8mblNhJa6toFl9WRVb7P-hZts-KKsoQ.
- Tests: go test pass, vet linux+windows pass, node --check pass.

## v2.4.2 hotfix shipped 29 Dec 2026
- Fix downloads.ui permission missing (setUiOptions error in extension). Extension 0.6.2.

## v2.4.3 final pack shipped 29 Dec 2026
- Extension 0.6.3 headers fix packed into Setup. SmartScreen #51 and PDF 403 #49 awaiting retest.

## v2.5.0 shipped 29 Dec 2026
- Category folders removed, flat selected folder. Categories UI removed, filters All/Downloading/Paused/Complete/Error only. Manager compact laptop size. Extension 0.6.6 (403 retry wait, Chrome completed popup erase, parent-domain cookies).

## Continue from here (Jahirul 29 Dec 2026 night)
- Extension 0.6.7: download button fixed on body above page Save buttons (#55). Not yet in a Setup; next version pack must include 0.6.7+ and continue from this state, no rollback.
- Open: #49 PDF 403 retest, #51 SmartScreen, #55 button test.

## v2.5.1 shipped 30 Dec 2026
- Link button contrast fix, manager more compact (zoom .88, max-width 860), extension 0.6.7 button-above-page included.
- Next version: Check for updates into 3-dot menu (Jahirul 30 Dec 2026).
- Next version bug: manager huge blank space below list, empty state far down (30 Dec 2026).
- Stable release: support via Polar (BD payout, guest card checkout), not Buy Me a Coffee (no BD payout). Jahirul 30 Dec 2026.

## v2.5.2 shipped 30 Dec 2026 (public beta)
- Blank space fix (window 900x640), Check for updates in 3-dot menu, auto update notification Update now/Not now, update-check endpoint fixed.
- APPROVED 30 Dec 2026: two compact Liquid Glass popup cards (latest-version Congratulations/Finish; update-available with What's new + Bug fix changelog, Update now/Not now) for next version. Neutral glass, no blue wash.
- Blank space below manager: 3rd feedback, must actually remove in next version.
- Update flow (30 Dec 2026): app downloads update itself (no browser tab), then installer runs automatically after download, IDM style, permission first.
- Remove B logo icon from update popups (no need, Jahirul 30 Dec 2026). Popup glass less transparent.
- Delete footer layer below Developed by line entirely (negative space layer), Jahirul 30 Dec 2026.
- Fixed window size like IDM, no fullscreen/maximize. Measure and set fixed pixels.
- Manager fixed to download-popup size, everything compact inside like IDM, Apple glass retained. No fullscreen.
- Stable release: publish BoltDM on Microsoft Store (free, Store signs, no SmartScreen warning). Polar support also at stable.
- Torrent support required for public release (Jahirul 30 Dec 2026, reverses earlier no-torrent).
- Next version ALL gaps: torrent, site grabber, speed limiter, queue management, shutdown after download, ZIP preview, Firefox/Edge extension.
- Store plan later when paid plan: Microsoft Store app + Chrome Web Store extension ($5). Not now, cost limitation.
- Release channels (30 Dec 2026): Alpha = Jahirul test only, never GitHub. Beta = Mainul test + GitHub. Stable later.
- Remove maximize button: only minimize + close. Chrome app window cannot do this; needs native window wrapper.
- Download folder: click to change with folder picker, not text typing.
- Remove Check for updates from Settings (already in 3-dot menu).
- Settings needs back/close option to return to manager without closing app.
- Time picker dropdown white/unreadable in dark UI, fix styling.
- Schedule saved text in accent colour so user notices.
- Latest-version Congratulations popup not showing on update check in Alpha, fix.
- v2.6.1 Alpha: manager hangs, fullscreen still possible, window fix failed.
- Scheduler time icon black/invisible, must be white/accent.
- Check for updates popup still not showing.
- Setup installer required, portable exe not acceptable.
- Installer must not show extract/log details like other apps.
- Download folder Change button beside path, same row.
- Settings Back button beside Save settings at bottom, not header.
- Study IDM every option placement before next build.
- Manager header bottom colour blend cut, fix.
- Video merging size grows beyond total (18GB/20GB), percent stuck 99.9.
- Download folder: icon only instead of Change text, beside path.
- Native title bar white, must be dark like app.
- Bottom colour blend two colours visible, fix.

# Test Report — Jahirul Download Manager prototype

Date: 17 Dec 2026. Tested on Linux VM with aria2 1.37.0 (Ubuntu noble build, extracted locally) and Node v24. Windows binaries verified by hash + PE headers (cannot execute on Linux).

## Segmentation speed (the IDM-strength test)

Local test server throttles each connection to 2 MB/s, file 64 MB (67,108,864 bytes), Range support on.

| Setting | Time | Effective speed | SHA256 |
|---|---|---|---|
| 1 connection | 32.4 s | ~2.0 MB/s | match |
| 16 connections | 2.3 s | ~29 MB/s | match |

16 connections finished about 14x faster. Segmented downloading works as intended: on a server that limits per-connection speed (most file hosts do), the manager pulls with many connections at once, same technique as IDM.

Expected source SHA256: `8bb7390b79b48ca24354ca16de9a869c75ded3bb9a24a01befdd53481d4309fe`. Both downloads matched.

## Resume across restart

- Started download at 1 connection, paused at 12,713,984 bytes (~19%).
- Shut the server down via API, restarted it. The paused download reappeared from the aria2 session file with the same gid.
- Resumed: completed in 26.3 s (remaining ~54 MB at 2 MB/s, so it continued from the pause point, not from zero).
- Final SHA256 matched the source.

## API (all via curl)

- `GET /api/status` — ok, aria2 version reported.
- `GET /api/downloads` — list merges active/waiting/stopped correctly.
- `POST /api/add` — returns gid, download starts.
- `POST /api/pause` / `/api/resume` — state transitions verified.
- `POST /api/remove` with `deleteFile:true` — entry removed, file and control file deleted.
- `GET/POST /api/settings` — downloadDir and connections persist to config.json and apply live.
- `POST /api/shutdown` — session saved, aria2 and server exit cleanly.

## Bugs found during testing and fixed

1. **Rapid restart port race:** restarting immediately after shutdown made aria2 fail to bind RPC port 16801 (old aria2 still exiting) and the HTTP server fail to bind 16800. Fixed: aria2 spawn retries up to 6 times on fast exit; HTTP listen retries up to 10 times on EADDRINUSE. Verified: shutdown + immediate restart now self-heals and status returns healthy.

## Extension verification

- `node --check` passes on background.js, popup.js, generate-icons.js.
- manifest.json parses; all referenced files exist; PNG icons verified (magic bytes, IHDR 16/48/128).
- Intercept logic read end to end: app offline → browser download untouched (early return before any cancel); POST failure after cancel → fallback re-download via chrome.downloads.download with a loop guard; blob:/data: URLs skipped.
- **Not verified:** a real Chrome load test. This VM has no GUI Chrome session for the extension. First real check happens on Jahirul's PC: load unpacked, click a download, confirm the manager grabs it and Chrome does not download.

## Windows binaries (official sources only)

- aria2 1.37.0 win-64bit: `aria2c.exe` 5,649,408 bytes, SHA256 `be2099c214f63a3cb4954b09a0becd6e2e34660b886d4c898d260febfe9d70c2`, PE32+ x86-64 verified. Source: github.com/aria2/aria2 release-1.37.0. GPL license included.
- Node.js v26.15.0 LTS win-x64: `node.exe` 99,895,112 bytes, SHA256 `833569f1bb586ea2e7547383f02b5f1fc3fb70fd9204399c40625603c3794588`, matches official SHASUMS256.txt. PE32+ x86-64 verified. License included.

## Known limits

- No video grabber (streaming HLS/DASH not captured), per scope.
- Very small files can finish in Chrome before cancel lands; file may exist twice.
- Authenticated downloads rely on forwarded cookies + referer; a few sites may still refuse.
- Windows package not executed on real Windows here; start.bat flow is standard (bundled node.exe runs server.js) but first run on his PC is the true test.

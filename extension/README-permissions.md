# Jahirul DM — permission justification

This extension is a personal prototype. It talks only to the local companion
app at `http://127.0.0.1:16800`. Every permission below exists for one concrete
job in `background.js`; there are no content scripts and no remote servers.

## `permissions`

- **`downloads`** — The core feature. The extension listens to
  `chrome.downloads.onCreated`, cancels and erases a browser download once the
  local app accepts it, and re-triggers it with `chrome.downloads.download`
  if the handoff fails so nothing is lost. Also used for the context-menu
  fallback when the app is offline.
- **`cookies`** — Many downloads sit behind a login or a signed session. The
  extension reads cookies for the exact download URL with
  `chrome.cookies.getAll({ url })` and passes them to the local app so aria2
  can fetch the file the same way the browser would. Cookies are sent only to
  `127.0.0.1:16800` on the same machine, never to any remote host.
- **`contextMenus`** — Adds the "Download with Jahirul DM" entry for links,
  images, video, and audio, so a file can be sent to the manager without
  starting a browser download first.
- **`webRequest`** — Observation only. `chrome.webRequest.onBeforeSendHeaders`
  with the `requestHeaders` extraInfoSpec records the `Referer` of outgoing
  requests so a handed-off download can replay with the same referer. The
  extension never blocks, redirects, or modifies a request.
- **`storage`** — Stores the "Intercept downloads" toggle (`interceptEnabled`,
  default on) and the timestamp of the last offline notification so the
  offline warning shows at most once every 5 minutes.
- **`notifications`** — Tells the user when the local app is offline (downloads
  fall back to Chrome) and when a handoff failed after a cancel (the download
  was re-started in Chrome). No other notifications are shown.
- **`alarms`** — Wakes the MV3 service worker periodically to refresh the
  toolbar badge with the active-download count from `/api/status`. Chrome
  enforces a minimum alarm period, so a 5-second interval in the worker does
  the frequent polling while the worker is alive and the alarm is the
  wake-up backstop.
- **`scripting`** — Used only to re-inject the extension's own
  `video-grabber.js` content script into a tab that was opened before the
  extension loaded, so "Download all images" works without a page refresh.
  It never injects any other code.

## `host_permissions`

- **`http://127.0.0.1/*`** — Required to call the companion app API
  (`GET /api/status`, `POST /api/add`) from the service worker and popup.
- **`<all_urls>`** — Downloads can start on any site. Host access to the
  download origin is required for two API calls the browser gates on host
  permission: `chrome.cookies.getAll({ url })` for an arbitrary download URL,
  and observing that request's headers (the `Referer`) via `webRequest`.
  Without it, authenticated downloads and hotlink-protected files would fail
  in the manager. The access is used read-only: read cookies for the one URL
  being downloaded, read its referer, hand both to the local app.

## What the extension does not do

- One content script (`video-grabber.js`): adds the video Download button
  and collects page images for "Download all images". It reads the page
  only; it never sends page content anywhere except image URLs to the
  local app when the user picks them.
- No blocking or modification of web requests.
- No data leaves the machine: the only network calls are to
  `http://127.0.0.1:16800`.
- `blob:` and `data:` downloads are never intercepted, because they exist
  only inside the browser and the local app cannot fetch them.

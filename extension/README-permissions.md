# BoltDM extension — permission justification (v0.5.0)

This extension is a personal prototype. It talks only to the local companion
app at `http://127.0.0.1:16800`. Every permission below exists for one concrete
job; there are no remote servers. No new permissions were added in v0.5.0.

## `permissions`

- **`downloads`** — The core feature. The extension listens to
  `chrome.downloads.onCreated` and checks app health BEFORE cancelling
  (fresh cache or one 700ms-capped probe). If the app is offline the
  browser download is left completely untouched — Chrome keeps it, and
  nothing is queued unless the user clicks "Queue for BoltDM" on a
  notification. Only when the app is online is the browser copy
  cancelled/erased and handed off; a failed handoff re-triggers the
  download in Chrome so nothing is lost.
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
- **`storage`** — Stores extension preferences (intercept toggle,
  skip-confirm, default video quality, duplicate behaviour, notifications
  on/off, copied-link prompt on/off), pending popup requests, explicitly
  queued downloads, and the offline-notification throttle timestamp.
- **`notifications`** — Download complete (Open File / Open Folder),
  offline/queue offers, and handoff failures. All can be turned off in
  the toolbar popup.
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

## v0.5.0 notes

- **No `clipboardRead` permission.** The optional copied-link prompt
  (off by default) listens for the page `copy` event and reads only the
  text the user just copied; the clipboard is never read directly.
- **Exact-origin identification.** Every API call to the local app
  carries `X-BoltDM-Extension-Id: <chrome.runtime.id>` (plus the
  extension version), so the app can allowlist this exact extension
  instead of any `chrome-extension://` origin. Server-side CORS
  `Access-Control-Allow-Headers` must include these headers.
- **Settings.** The toolbar popup shows extension preferences (stored
  locally, work offline) and, when the app is reachable, read-only app
  settings from `GET /api/settings` (save folder, connections,
  concurrent downloads). Changing app settings stays in the manager.

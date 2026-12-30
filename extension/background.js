// BoltDM — background service worker (Manifest V3), extension v0.5.0
// Companion app API: http://127.0.0.1:16800
//   GET  /api/status   -> { ok, aria2, active, waiting, stopped, totalSpeed }
//   GET  /api/settings -> { downloadDir, connections, maxConcurrent, ... }
//   POST /api/add      { url, cookies?, referer?, filename? } -> { gid }
// Every API call carries X-BoltDM-Extension-Id (chrome.runtime.id) so the
// app can allowlist this exact extension origin instead of any extension.

const API_BASE = "http://127.0.0.1:16800";
const STATUS_URL = `${API_BASE}/api/status`;
const ADD_URL = `${API_BASE}/api/add`;

const HEALTH_CACHE_MS = 6000; // online verdicts stay fresh ~6s (badge poll is 5s)
const HEALTH_OFFLINE_CACHE_MS = 1200; // offline verdicts expire sooner: app may just have opened
const OFFLINE_NOTIFY_THROTTLE_MS = 5 * 60 * 1000; // at most once per 5 minutes
const CONTEXT_TTL_MS = 5 * 60 * 1000; // request-context entries live 5 minutes
const HEALTH_TIMEOUT_MS = 700; // fast pre-cancel check (#28): never stall a browser download
const ADD_TIMEOUT_MS = 5000;

// ---------------------------------------------------------------------------
// Request-context tracking (referer + request headers per URL)
// ---------------------------------------------------------------------------
// MV3 note: chrome.webRequest.onBeforeSendHeaders with the "requestHeaders"
// extraInfoSpec is supported for *observation* (non-blocking) in MV3 when the
// extension holds host_permissions for the origin. We never modify or block
// requests; we only read the Referer header so the companion app can replay
// the download with the same context. Blocking webRequest would require
// webRequestBlocking / declarativeNetRequest and is not needed here.

/** @type {Map<string, {referer: string, requestHeaders: Array, ts: number}>} */
const requestContext = new Map();

function cleanupRequestContext(now = Date.now()) {
  for (const [url, entry] of requestContext) {
    if (now - entry.ts > CONTEXT_TTL_MS) requestContext.delete(url);
  }
}

// Periodic TTL cleanup. setInterval in a service worker only runs while the
// worker is alive, which is fine: cleanup also runs opportunistically on
// every new entry and every lookup, so stale entries never survive a lookup.
setInterval(() => cleanupRequestContext(), 60 * 1000);

if (chrome.webRequest && chrome.webRequest.onBeforeSendHeaders) {
  chrome.webRequest.onBeforeSendHeaders.addListener(
    (details) => {
      try {
        const headers = details.requestHeaders || [];
        let referer = "";
        for (const h of headers) {
          if (h.name && h.name.toLowerCase() === "referer") {
            referer = h.value || "";
            break;
          }
        }
        cleanupRequestContext();
        requestContext.set(details.url, {
          referer,
          requestHeaders: headers,
          ts: Date.now(),
        });
      } catch (_) {
        // Observation only; never let tracking break a request.
      }
    },
    { urls: ["<all_urls>"] },
    ["requestHeaders"]
  );
}

// POST form downloads (many file hosts and "download" buttons POST
// a form): capture the request body so BoltDM can replay the same
// POST instead of a GET that the server would reject.
const postContext = new Map();
if (chrome.webRequest && chrome.webRequest.onBeforeRequest) {
  chrome.webRequest.onBeforeRequest.addListener(
    (details) => {
      try {
        if (details.method !== "POST" || !details.requestBody) return;
        let postData = "";
        if (details.requestBody.formData) {
          const params = new URLSearchParams();
          for (const [k, values] of Object.entries(details.requestBody.formData)) {
            for (const v of values) params.append(k, v);
          }
          postData = params.toString();
        } else if (details.requestBody.raw && details.requestBody.raw.length) {
          const parts = [];
          let total = 0;
          for (const part of details.requestBody.raw) {
            if (part.bytes) {
              total += part.bytes.byteLength;
              parts.push(new Uint8Array(part.bytes));
            }
          }
          if (total > 0 && total <= 65536) {
            const merged = new Uint8Array(total);
            let off = 0;
            for (const p of parts) { merged.set(p, off); off += p.length; }
            postData = new TextDecoder().decode(merged);
          }
        }
        if (postData) {
          cleanupRequestContext();
          postContext.set(details.url, { postData, ts: Date.now() });
        }
      } catch (_) {}
    },
    { urls: ["<all_urls>"] },
    ["requestBody"]
  );
}

function getPostData(url) {
  const entry = postContext.get(url);
  if (!entry) return "";
  if (Date.now() - entry.ts > CONTEXT_TTL_MS) {
    postContext.delete(url);
    return "";
  }
  return entry.postData;
}

function getRequestContext(url) {
  let entry = requestContext.get(url);
  if (!entry) {
    // Redirect chain: finalUrl differs from the captured request URL.
    // Fall back to the freshest context for the same host.
    try {
      const host = new URL(url).host;
      let best = null;
      for (const [u, e] of requestContext) {
        try { if (new URL(u).host === host && (!best || e.ts > best.ts)) best = e; } catch (_) {}
      }
      if (best && Date.now() - best.ts < 60000) entry = best;
    } catch (_) {}
  }
  if (!entry) return null;
  if (Date.now() - entry.ts > CONTEXT_TTL_MS) {
    requestContext.delete(url);
    return null;
  }
  return entry;
}

// ---------------------------------------------------------------------------
// Health check (cached) + badge polling
// ---------------------------------------------------------------------------

let healthCache = { ts: 0, online: false, status: null };

let apiToken = "";
function extHeaders(extra = {}) {
  // #19 exact-origin compatibility: identify this extension install.
  const headers = { ...extra };
  try {
    headers["X-BoltDM-Extension-Id"] = chrome.runtime.id;
    headers["X-BoltDM-Extension-Version"] = chrome.runtime.getManifest().version;
  } catch (_) {}
  return headers;
}
async function refreshApiToken() {
  try {
    const res = await fetch(`${API_BASE}/api/session`, { headers: extHeaders() });
    const data = await res.json().catch(() => ({}));
    if (data && data.token) apiToken = data.token;
  } catch (_) {}
  return apiToken;
}

async function fetchWithTimeout(url, options = {}, timeoutMs = 3000) {
  const attempt = async () => {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeoutMs);
    try {
      const headers = extHeaders(options.headers || {});
      if (apiToken) headers["X-BoltDM-Token"] = apiToken;
      return await fetch(url, { ...options, headers, signal: controller.signal });
    } finally {
      clearTimeout(timer);
    }
  };
  let res = await attempt();
  if (res.status === 401 && !url.endsWith("/api/session")) {
    await refreshApiToken();
    res = await attempt();
  }
  return res;
}

function healthCacheFresh() {
  const ttl = healthCache.online ? HEALTH_CACHE_MS : HEALTH_OFFLINE_CACHE_MS;
  return healthCache.ts > 0 && Date.now() - healthCache.ts < ttl;
}

async function checkHealth(force = false, timeoutMs = HEALTH_TIMEOUT_MS) {
  if (!force && healthCacheFresh()) {
    return healthCache;
  }
  try {
    const res = await fetchWithTimeout(STATUS_URL, { method: "GET" }, timeoutMs);
    if (!res.ok) throw new Error(`status ${res.status}`);
    const status = await res.json();
    healthCache = { ts: Date.now(), online: true, status };
  } catch (_) {
    // Any fetch failure (refused, timeout, non-200, bad JSON) = offline.
    healthCache = { ts: Date.now(), online: false, status: null };
  }
  return healthCache;
}

function hasVideoEngine(status) {
  // Builds before the video engine have no "video" field in /api/status.
  return !!(status && status.video === true);
}

async function updateBadge() {
  const { online, status } = await checkHealth(true, 1500);
  if (!online) {
    // Queued downloads waiting for BoltDM outrank the plain OFF.
    const data = await chrome.storage.local.get(QUEUE_KEY).catch(() => ({}));
    const queued = Array.isArray(data[QUEUE_KEY]) ? data[QUEUE_KEY].length : 0;
    await chrome.action.setBadgeText({ text: queued > 0 ? String(queued) : "OFF" });
    await chrome.action.setBadgeBackgroundColor({ color: "#b3261e" });
    return;
  }
  if (!hasVideoEngine(status)) {
    // An older BoltDM is serving: file downloads still work, but the
    // video button cannot. Say so on the badge instead of failing quietly.
    await chrome.action.setBadgeText({ text: "OLD" });
    await chrome.action.setBadgeBackgroundColor({ color: "#b26a00" });
    return;
  }
  const active = Number(status && status.active) || 0;
  await chrome.action.setBadgeText({ text: active > 0 ? String(active) : "" });
  await chrome.action.setBadgeBackgroundColor({ color: "#1b7f4d" });
  // BoltDM is reachable: drain the offline queue right away instead
  // of waiting for the next queue-check alarm.
  processOfflineQueue().catch(() => {});
}

// Poll every 5s while the service worker is alive, and also via an alarm so
// polling resumes after the worker is woken. Chrome enforces a minimum alarm
// period (30s), so the alarm is a wake-up backstop, not the primary ticker.
setInterval(() => {
  updateBadge().catch(() => {});
}, 5000);

chrome.alarms.create("jahirul-dm-poll", { periodInMinutes: 0.5 });
chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === "jahirul-dm-poll") updateBadge().catch(() => {});
});

// ---------------------------------------------------------------------------
// Notifications (offline notice throttled to once per 5 minutes)
// ---------------------------------------------------------------------------

// Extension-local preferences (#14 settings integration, #18 clipboard).
// App-side settings (folder/connections/...) live in the app and are read
// via GET /api/settings; these prefs are the extension's own behaviour and
// keep working while the app is offline.
const PREF_DEFAULTS = {
  defaultQuality: "1080", // best | 2160 | 1440 | 1080 | 720 | 480 | audio
  duplicateBehavior: "ask", // ask | anyway | skip
  notificationsEnabled: true,
  clipboardPrompt: false, // #18: off by default, opt-in in the toolbar popup
};
async function getPrefs() {
  const stored = await chrome.storage.local.get(Object.keys(PREF_DEFAULTS)).catch(() => ({}));
  const prefs = { ...PREF_DEFAULTS };
  for (const k of Object.keys(PREF_DEFAULTS)) {
    if (stored && stored[k] !== undefined) prefs[k] = stored[k];
  }
  return prefs;
}
async function notificationsOn() {
  const { notificationsEnabled } = await chrome.storage.local.get("notificationsEnabled").catch(() => ({}));
  return notificationsEnabled !== false;
}

async function notify(id, title, message) {
  if (!(await notificationsOn())) return;
  try {
    await chrome.notifications.create(id, {
      type: "basic",
      iconUrl: "icons/icon128.png",
      title,
      message,
      priority: 0,
    });
  } catch (_) {
    // Notifications are best-effort.
  }
}

async function notifyOfflineThrottled() {
  const { lastOfflineNotifyAt } = await chrome.storage.local.get("lastOfflineNotifyAt");
  const now = Date.now();
  if (lastOfflineNotifyAt && now - lastOfflineNotifyAt < OFFLINE_NOTIFY_THROTTLE_MS) {
    return;
  }
  await chrome.storage.local.set({ lastOfflineNotifyAt: now });
  await notify(
    "jahirul-dm-offline",
    "BoltDM is offline",
    "The local download manager app is not reachable. Downloads will use Chrome normally."
  );
}

// ---------------------------------------------------------------------------
// Handoff to the companion app
// ---------------------------------------------------------------------------

async function isInterceptEnabled() {
  const { interceptEnabled } = await chrome.storage.local.get("interceptEnabled");
  // Default true when unset.
  return interceptEnabled !== false;
}

// In-memory intercept cache (item 27): onCreated must cancel before
// any await, or a small file finishes in Chrome while storage/health
// checks run. Kept current via storage.onChanged.
let interceptCache = true;
chrome.storage.local.get("interceptEnabled").then(({ interceptEnabled }) => {
  interceptCache = interceptEnabled !== false;
}).catch(() => {});
chrome.storage.onChanged.addListener((changes, area) => {
  if (area === "local" && changes.interceptEnabled) {
    interceptCache = changes.interceptEnabled.newValue !== false;
  }
});

async function gatherCookies(url) {
  try {
    const seen = new Map();
    const add = (list) => { for (const c of list || []) seen.set(c.name, c.value); };
    add(await chrome.cookies.getAll({ url }));
    // Cloudflare clearance (cf_clearance) often sits on the parent
    // domain (e.g. bmcollege.gov.bd) while the file is on a subdomain
    // (colfiles.bmcollege.gov.bd); getAll({url}) can miss it.
    try {
      const host = new URL(url).hostname;
      const parts = host.split(".");
      for (let i = 1; i < parts.length - 1; i++) {
        add(await chrome.cookies.getAll({ domain: parts.slice(i).join(".") }));
      }
    } catch (_) {}
    if (!seen.size) return "";
    return [...seen].map(([n, v]) => `${n}=${v}`).join("; ");
  } catch (_) {
    return "";
  }
}

function basename(path) {
  if (!path) return "";
  const parts = String(path).split(/[\\/]/);
  return parts[parts.length - 1] || "";
}

async function postAdd(payload) {
  const res = await fetchWithTimeout(
    ADD_URL,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    },
    ADD_TIMEOUT_MS
  );
  if (!res.ok) throw new Error(`add failed: ${res.status}`);
  return res.json().catch(() => ({}));
}

/**
 * Hand a URL off to the companion app.
 * Returns true on success. On failure the caller is responsible for any
 * fallback (re-download), because only the caller knows whether a browser
 * download was already cancelled.
 */
function capturedHeaders(url) {
  const ctx = getRequestContext(url);
  if (!ctx || !Array.isArray(ctx.requestHeaders)) return [];
  const skip = new Set(["host","content-length","connection","accept-encoding","cookie","user-agent","referer"]);
  const out = [];
  for (const h of ctx.requestHeaders) {
    if (!h.name || skip.has(h.name.toLowerCase()) || h.name.startsWith(":")) continue;
    if (h.value) out.push(`${h.name}: ${h.value}`);
  }
  return out;
}

async function handoffToApp({ url, referer, filename, force, postData, headers }) {
  const cookies = await gatherCookies(url);
  const payload = { url, userAgent: navigator.userAgent };
  const hdrs = headers && headers.length ? headers : capturedHeaders(url);
  if (hdrs.length) payload.headers = hdrs;
  if (cookies) payload.cookies = cookies;
  if (referer) payload.referer = referer;
  if (filename) payload.filename = filename;
  if (force) payload.force = true;
  const pd = postData || getPostData(url);
  if (pd) payload.postData = pd;
  const result = await postAdd(payload);
  // Invalidate the health cache so the badge reflects the new download soon.
  healthCache = { ts: 0, online: healthCache.online, status: healthCache.status };
  updateBadge().catch(() => {});
  if (result && result.gid) watchForCompletion(result.gid, filename || url);
  return result;
}

// ---------------------------------------------------------------------------
// IDM-style download popup (confirmation -> progress -> complete)
// ---------------------------------------------------------------------------

const pendingDownloads = new Map(); // token -> {kind, url, referer, filename, gid}
let pendingSeq = 0;

// Pending popups must survive MV3 service-worker restarts: a tab left
// idle kills the worker, and an in-memory-only pending map then makes
// the next Download click fail until the page is reloaded.
const PENDING_KEY = "pendingDownloads";
async function savePending() {
  await pendingReady; // never overwrite restored entries before they load
  const cutoff = Date.now() - 60 * 60 * 1000;
  for (const [token, data] of [...pendingDownloads]) {
    if ((data.at || 0) < cutoff) pendingDownloads.delete(token);
  }
  await chrome.storage.local.set({ [PENDING_KEY]: [...pendingDownloads.entries()] }).catch(() => {});
}
async function restorePending() {
  try {
    const data = await chrome.storage.local.get(PENDING_KEY).catch(() => ({}));
    const entries = Array.isArray(data && data[PENDING_KEY]) ? data[PENDING_KEY] : [];
    const cutoff = Date.now() - 60 * 60 * 1000;
    for (const [token, item] of entries) {
      if (item && (item.at || 0) >= cutoff) pendingDownloads.set(token, item);
    }
  } catch (_) {}
}
const pendingReady = restorePending();

function newPending(data) {
  pendingSeq += 1;
  const token = `p${Date.now()}-${pendingSeq}`;
  pendingDownloads.set(token, { ...data, at: Date.now() });
  savePending();
  return token;
}

// Popup-closed recovery (item 31): if a confirmation popup is closed
// before the download starts, offer one notification to bring it back
// instead of losing the download silently.
const popupWindows = new Map(); // windowId -> token
chrome.windows.onRemoved.addListener(async (windowId) => {
  const token = popupWindows.get(windowId);
  if (!token) return;
  popupWindows.delete(windowId);
  await pendingReady;
  const pending = pendingDownloads.get(token);
  if (!pending || pending.gid || pending.kind !== "file") return;
  if (!(await notificationsOn())) return;
  try {
    await chrome.notifications.create(`jdm-notstarted-${token}`, {
      type: "basic",
      iconUrl: "icons/icon128.png",
      title: "Download not started",
      message: pending.filename || pending.url,
      buttons: [{ title: "Download" }],
      priority: 1,
    });
  } catch (_) {}
});

async function openDownloadPopup(token) {
  // Size the popup to the browser window it came from: wide screens
  // get the full landscape layout, narrow ones a compact popup whose
  // content reflows (responsive quality grid and stats).
  // Compact popup (#2): IDM-sized, content refits the height afterwards.
  let width = 600;
  let height = 420;
  try {
    const opener = await chrome.windows.getCurrent();
    if (opener && opener.width) {
      width = Math.round(Math.min(640, Math.max(400, opener.width * 0.45)));
    }
    if (opener && opener.height) {
      height = Math.round(Math.min(500, Math.max(340, opener.height * 0.52)));
    }
  } catch (_) {}
  const win = await chrome.windows.create({
    url: chrome.runtime.getURL(`download-popup.html?token=${encodeURIComponent(token)}`),
    type: "popup",
    width,
    height,
    focused: true,
  });
  if (win && win.id) popupWindows.set(win.id, token);
}

async function skipConfirmEnabled() {
  const { skipConfirm } = await chrome.storage.local.get("skipConfirm");
  return skipConfirm === true;
}

// Start a captured file download, either through the confirmation popup
// (IDM default) or immediately when the user turned confirmation off.
// The progress popup opens either way.
async function startCapturedDownload({ url, referer, filename, postData, knownSize, knownMime, headers }) {
  const hdrs = headers && headers.length ? headers : capturedHeaders(url);
  const pd = postData || getPostData(url);
  if (await skipConfirmEnabled()) {
    const result = await handoffToApp({ url, referer, filename, postData: pd, headers: hdrs });
    const token = newPending({ kind: "file", url, referer, filename, gid: result && result.gid, postData: pd, headers: hdrs, knownSize: knownSize || 0, knownMime: knownMime || "" });
    await openDownloadPopup(token).catch(() => {});
    return result;
  }
  const token = newPending({ kind: "file", url, referer, filename, gid: "", postData: pd, headers: hdrs, knownSize: knownSize || 0, knownMime: knownMime || "" });
  await openDownloadPopup(token);
  return { pending: true };
}

// Completion watcher: one notification per finished download, with
// Open File / Open Folder buttons, IDM-style.
const watchedDownloads = new Map(); // gid -> name
let watchTimer = null;

// Watched downloads persist in storage: the MV3 service worker can
// be killed and restarted mid-download, and the completion
// notification must still fire.
const WATCH_KEY = "watchedDownloads";
async function persistWatched() {
  await chrome.storage.local.set({ [WATCH_KEY]: [...watchedDownloads.entries()] }).catch(() => {});
}
async function restoreWatched() {
  const data = await chrome.storage.local.get(WATCH_KEY).catch(() => ({}));
  const entries = Array.isArray(data[WATCH_KEY]) ? data[WATCH_KEY] : [];
  for (const [gid, name] of entries) watchedDownloads.set(gid, name);
  if (watchedDownloads.size) startWatchTimer();
}

function watchForCompletion(gid, name) {
  watchedDownloads.set(gid, name || "Download");
  persistWatched();
  startWatchTimer();
}

function startWatchTimer() {
  if (watchTimer) return;
  watchTimer = setInterval(async () => {
    if (watchedDownloads.size === 0) {
      clearInterval(watchTimer);
      watchTimer = null;
      return;
    }
    try {
      const res = await fetchWithTimeout(`${API_BASE}/api/downloads`, { method: "GET" }, 3000);
      if (!res.ok) return;
      const data = await res.json();
      const byGid = new Map((data.downloads || []).map((d) => [d.gid, d]));
      for (const [gid, name] of [...watchedDownloads]) {
        const currentGid = (data.aliases && data.aliases[gid]) || gid;
        const d = byGid.get(currentGid);
        if (!d) {
          watchedDownloads.delete(gid);
          continue;
        }
        if (d.status === "complete") {
          watchedDownloads.delete(gid);
          // Remember the file path: the notification button must
          // still work after the gid stops resolving.
          if (d.filePath) {
            const stored = await chrome.storage.local.get("donePaths").catch(() => ({}));
            const donePaths = stored.donePaths || {};
            donePaths[gid] = d.filePath;
            const keys = Object.keys(donePaths);
            if (keys.length > 50) delete donePaths[keys[0]];
            await chrome.storage.local.set({ donePaths }).catch(() => {});
          }
          if (await notificationsOn()) await chrome.notifications.create(`jdm-done-${gid}`, {
            type: "basic",
            iconUrl: "icons/icon128.png",
            title: "Download complete",
            message: d.name || name,
            buttons: [{ title: "Open File" }, { title: "Open Folder" }],
            priority: 1,
          }).catch(() => {});
        } else if (d.status === "error") {
          watchedDownloads.delete(gid);
          await notify(`jdm-error-${gid}`, "Download failed", `${d.name || name}: ${d.errorMessage || "error"}`);
        }
      }
      persistWatched();
    } catch (_) {}
  }, 2000);
}

restoreWatched().catch(() => {});

chrome.notifications.onButtonClicked.addListener(async (notificationId, buttonIndex) => {
  if (notificationId.startsWith("jdm-queue-offer-")) {
    const data = await chrome.storage.local.get(QUEUE_OFFERS_KEY).catch(() => ({}));
    const offers = (data && data[QUEUE_OFFERS_KEY]) || {};
    const item = offers[notificationId];
    delete offers[notificationId];
    await chrome.storage.local.set({ [QUEUE_OFFERS_KEY]: offers }).catch(() => {});
    if (item) await queueOfflineDownload(item); // explicit user choice (#28)
    await chrome.notifications.clear(notificationId).catch(() => {});
    return;
  }
  if (notificationId.startsWith("jdm-notstarted-")) {
    const token = notificationId.slice("jdm-notstarted-".length);
    await pendingReady;
    if (pendingDownloads.has(token)) openDownloadPopup(token).catch(() => {});
    return;
  }
  if (!notificationId.startsWith("jdm-done-")) return;
  const gid = notificationId.slice("jdm-done-".length);
  const reveal = buttonIndex !== 0;
  const post = (path, body) => fetchWithTimeout(`${API_BASE}${path}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  }, 5000);
  let ok = false;
  try {
    const res = await post(reveal ? "/api/open-folder" : "/api/open-file", { gid });
    ok = res.ok;
  } catch (_) {}
  if (!ok) {
    // Gid no longer resolves: fall back to the stored file path.
    const stored = await chrome.storage.local.get("donePaths").catch(() => ({}));
    const filePath = stored.donePaths && stored.donePaths[gid];
    if (filePath) {
      try {
        const res = await post("/api/open-path", { path: filePath, reveal });
        ok = res.ok;
      } catch (_) {}
    }
  }
  if (!ok) {
    await notify(`jdm-openfail-${gid}`, "BoltDM", "Could not open the file. Open BoltDM to see where it was saved.");
  }
  await chrome.notifications.clear(notificationId).catch(() => {});
});

// URLs we deliberately re-started in Chrome after a failed handoff. The
// re-started download fires onCreated again; without this guard it would be
// intercepted again and loop (cancel -> POST fail -> re-download -> ...).
const fallbackDownloads = new Map(); // url -> timestamp

function markFallback(url) {
  fallbackDownloads.set(url, Date.now());
  // Opportunistic cleanup of stale marks.
  for (const [u, ts] of fallbackDownloads) {
    if (Date.now() - ts > 30000) fallbackDownloads.delete(u);
  }
}

function isFallback(url) {
  const ts = fallbackDownloads.get(url);
  if (!ts) return false;
  fallbackDownloads.delete(url); // one-shot: only the immediate re-download is exempt
  return Date.now() - ts <= 30000;
}

async function fallbackDownload(url) {
  markFallback(url);
  try {
    await chrome.downloads.download({ url });
  } catch (_) {}
}

function isHandoffable(url) {
  if (!url) return false;
  // blob: and data: URLs exist only inside the browser; the companion app
  // cannot fetch them. Let Chrome handle those downloads.
  if (url.startsWith("blob:") || url.startsWith("data:")) return false;
  return url.startsWith("http://") || url.startsWith("https://") || url.startsWith("ftp://");
}

// ---------------------------------------------------------------------------
// Offline queue (#28): ONLY downloads the user explicitly queued via
// the "Queue for BoltDM" notification button land here. Intercepted
// browser downloads are never queued or cancelled while the app is
// offline — Chrome keeps them. Queued items start when BoltDM opens.
// ---------------------------------------------------------------------------

const QUEUE_KEY = "offlineQueue";
const QUEUE_MAX = 50;
const QUEUED_NOTIFY_THROTTLE_MS = 5 * 60 * 1000;
let lastQueuedNotifyAt = 0;

// Queue one offline download. Chrome retries interrupted downloads
// at startup and each retry fires onCreated again; dedupe by URL
// and throttle the notification so a boot-time retry storm cannot
// spam "Download queued" several times a second.
async function queueOfflineDownload(item) {
  const data = await chrome.storage.local.get(QUEUE_KEY);
  const queue = Array.isArray(data[QUEUE_KEY]) ? data[QUEUE_KEY] : [];
  if (queue.some((q) => q.url === item.url)) return; // already queued: silent
  queue.push({ ...item, queuedAt: Date.now() });
  while (queue.length > QUEUE_MAX) queue.shift();
  await chrome.storage.local.set({ [QUEUE_KEY]: queue });
  await chrome.action.setBadgeText({ text: String(queue.length) });
  await chrome.action.setBadgeBackgroundColor({ color: "#b3261e" });
  const now = Date.now();
  if (now - lastQueuedNotifyAt >= QUEUED_NOTIFY_THROTTLE_MS) {
    lastQueuedNotifyAt = now;
    await notify(
      "boltdm-queued",
      "Download queued",
      "BoltDM is not running. Queued downloads will start automatically when BoltDM opens."
    );
  }
}

// #28: queueing is opt-in only. When the app is offline we offer a
// "Queue for BoltDM" notification button; nothing is queued (and no
// browser download is cancelled) unless the user clicks it.
const QUEUE_OFFERS_KEY = "queueOffers";
async function offerQueue(item) {
  if (!(await notificationsOn())) return false;
  const id = `jdm-queue-offer-${Date.now()}-${Math.floor(Math.random() * 1e6)}`;
  const data = await chrome.storage.local.get(QUEUE_OFFERS_KEY).catch(() => ({}));
  const offers = (data && data[QUEUE_OFFERS_KEY]) || {};
  offers[id] = item;
  const keys = Object.keys(offers);
  while (keys.length > 20) delete offers[keys.shift()];
  await chrome.storage.local.set({ [QUEUE_OFFERS_KEY]: offers }).catch(() => {});
  try {
    await chrome.notifications.create(id, {
      type: "basic",
      iconUrl: "icons/icon128.png",
      title: "BoltDM is offline",
      message: item.filename || item.url,
      buttons: [{ title: "Queue for BoltDM" }],
      priority: 1,
    });
    return true;
  } catch (_) {
    return false;
  }
}

let processingQueue = false;
async function processOfflineQueue() {
  if (processingQueue) return;
  const data = await chrome.storage.local.get(QUEUE_KEY);
  const queue = Array.isArray(data[QUEUE_KEY]) ? data[QUEUE_KEY] : [];
  if (!queue.length) return;
  const { online } = await checkHealth(true);
  if (!online) return;
  processingQueue = true;
  try {
    const remaining = [];
    let started = 0;
    for (const item of queue) {
      if (started >= 5) {
        remaining.push(item);
        continue;
      }
      try {
        if (item.kind === "video") {
          const token = newPending({ kind: "video", url: item.url, referer: item.referer || "", filename: "", gid: "" });
          await openDownloadPopup(token);
        } else {
          await startCapturedDownload({ url: item.url, referer: item.referer || "", filename: item.filename || "" });
        }
        started += 1;
      } catch (_) {
        remaining.push(item);
      }
    }
    await chrome.storage.local.set({ [QUEUE_KEY]: remaining });
    if (remaining.length) {
      await chrome.action.setBadgeText({ text: String(remaining.length) });
    } else {
      updateBadge().catch(() => {});
    }
  } finally {
    processingQueue = false;
  }
}

chrome.alarms.create("boltdm-queue-check", { periodInMinutes: 0.5 });
chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === "boltdm-queue-check") {
    processOfflineQueue().catch(() => {});
  }
});

// BoltDM shows its own complete popup; hide Chrome's download bubble/shelf
// so no duplicate Chrome completed notification appears.
function hideChromeDownloadUi() {
  try { chrome.downloads.setUiOptions({ enabled: false }).catch(() => {}); } catch (_) {}
}
hideChromeDownloadUi();
chrome.runtime.onInstalled.addListener(hideChromeDownloadUi);
chrome.runtime.onStartup.addListener(hideChromeDownloadUi);
// Erase any Chrome-side completed item instantly so Chrome's own
// "download complete" bubble never shows; BoltDM popup replaces it.
chrome.downloads.onChanged.addListener((delta) => {
  if (delta.state && delta.state.current === "complete") {
    chrome.downloads.erase({ id: delta.id }).catch(() => {});
  }
});

chrome.downloads.onCreated.addListener(async (download) => {
  try {
    const url = download.finalUrl || download.url;
    if (isFallback(url) || isFallback(download.url)) return; // our own fallback re-download
    if (!isHandoffable(url)) return; // blob:/data:/etc: let Chrome handle it
    if (!interceptCache) return; // interception off: untouched

    const id = download.id;
    const ctx = getRequestContext(url) || getRequestContext(download.url);
    const referer = (ctx && ctx.referer) || download.referrer || "";
    const filename = basename(download.filename);

    // #42: cancel FIRST, before any await, so Chrome's Save As dialog
    // never appears alongside BoltDM's popup. Health is checked after;
    // if BoltDM is offline the download is queued (drained when the app
    // opens) instead of being left to Chrome with a double dialog.
    const healthPromise = healthCacheFresh()
      ? Promise.resolve(healthCache)
      : checkHealth(false, HEALTH_TIMEOUT_MS);
    let alreadyComplete = download.state === "complete";
    try {
      await chrome.downloads.cancel(id);
    } catch (_) {
      alreadyComplete = true; // finished before cancel landed
    }
    if (alreadyComplete) {
      try { await chrome.downloads.removeFile(id); } catch (_) {}
    }
    try { await chrome.downloads.erase({ id }); } catch (_) {}

    const payload = {
      url, referer, filename, headers: capturedHeaders(url),
      knownSize: download.fileSize > 0 ? download.fileSize : 0,
      knownMime: download.mime || "",
    };
    const { online } = await healthPromise;
    if (!online) {
      await queueOfflineDownload(payload);
      return;
    }
    try {
      await startCapturedDownload(payload);
    } catch (_) {
      try {
        await startCapturedDownload(payload); // one retry (popup-open race)
      } catch (err) {
        // Handoff failed after cancel: give the download back to Chrome.
        await fallbackDownload(url);
        await notify(
          `jahirul-dm-fallback-${id}`,
          "BoltDM handoff failed",
          "The download manager could not accept the download, so Chrome is downloading it instead."
        );
      }
    }
  } catch (_) {
    // Last-resort guard: if anything unexpected happens before cancel, the
    // browser download simply proceeds untouched.
  }
});

// ---------------------------------------------------------------------------
// Context menus
// ---------------------------------------------------------------------------

const MENU_ID = "jahirul-dm-download";

async function ensureMenus() {
  await chrome.contextMenus.removeAll().catch(() => {});
  chrome.contextMenus.create({
    id: MENU_ID,
    title: "Download with BoltDM",
    contexts: ["link", "image", "video", "audio"],
  });
  chrome.contextMenus.create({
    id: "boltdm-all-images",
    title: "Download all images with BoltDM",
    contexts: ["page", "image"],
  });
  // Seed defaults so popup toggles have concrete values.
  const stored = await chrome.storage.local.get(["interceptEnabled", ...Object.keys(PREF_DEFAULTS)]);
  const seed = {};
  if (stored.interceptEnabled === undefined) seed.interceptEnabled = true;
  for (const [k, v] of Object.entries(PREF_DEFAULTS)) {
    if (stored[k] === undefined) seed[k] = v;
  }
  if (Object.keys(seed).length) await chrome.storage.local.set(seed);
  // #10 (Brave greyed/off icon): explicitly enable the action.
  try { await chrome.action.enable(); } catch (_) {}
  updateBadge().catch(() => {});
}
chrome.runtime.onInstalled.addListener(() => { ensureMenus().catch(() => {}); });
chrome.runtime.onStartup.addListener(() => {
  // Menus/action state can be lost on browser restart (Brave especially).
  ensureMenus().catch(() => {});
});

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  if (info.menuItemId === "boltdm-all-images") {
    if (!tab || !tab.id) return;
    // Behance image collection was removed (user decision): say so
    // plainly instead of failing silently.
    try {
      const host = new URL(tab.url || "").hostname;
      if (host.endsWith("behance.net")) {
        await notify("jdm-no-images", "BoltDM", "Downloading images from Behance is not supported in BoltDM.");
        return;
      }
    } catch (_) {}
    try {
      let resp;
      try {
        resp = await chrome.tabs.sendMessage(tab.id, { type: "jdm-collect-images" }, { frameId: 0 });
      } catch (_) {
        // Tab opened before the extension loaded (or the content
        // script was evicted): inject it once and retry.
        await chrome.scripting.executeScript({ target: { tabId: tab.id, frameIds: [0] }, files: ["video-grabber.js"] });
        resp = await chrome.tabs.sendMessage(tab.id, { type: "jdm-collect-images" }, { frameId: 0 });
      }
      const images = (resp && resp.images) || [];
      if (!images.length) {
        await notify("jdm-no-images", "BoltDM", "No downloadable images found on this page.");
        return;
      }
      const token = newPending({ kind: "images", url: tab.url || "", referer: tab.url || "", images });
      await openDownloadPopup(token);
    } catch (_) {
      await notify("jdm-no-images", "BoltDM", "Could not read images on this page. Refresh the page and try again.");
    }
    return;
  }
  if (info.menuItemId !== MENU_ID) return;
  const url = info.linkUrl || info.srcUrl;
  if (!url) return;

  if (!isHandoffable(url)) {
    // blob:/data: media cannot be handed off; let Chrome download it.
    await fallbackDownload(url);
    return;
  }

  const referer = (tab && tab.url) || info.pageUrl || "";

  const { online } = await checkHealth();
  if (!online) {
    // Explicit click, but queueing is still the user's choice (#28).
    await offerQueue({ kind: "file", url, referer, filename: "" });
    return;
  }

  try {
    await startCapturedDownload({ url, referer, filename: "" });
  } catch (_) {
    await fallbackDownload(url);
    await notify(
      "jahirul-dm-context-fallback",
      "BoltDM handoff failed",
      "The download manager could not accept the download, so Chrome is downloading it instead."
    );
  }
});

// Initial badge state when the worker (re)starts.
updateBadge().catch(() => {});

// ---------------------------------------------------------------------------
// Video grabber messages (from video-grabber.js content script)
// ---------------------------------------------------------------------------

async function postJsonToApp(path, payload) {
  const res = await fetchWithTimeout(
    `${API_BASE}${path}`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    },
    130000
  );
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data && data.error ? data.error : `request failed: ${res.status}`);
  return data;
}

chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  if (!msg || typeof msg.type !== "string" || !msg.type.startsWith("jdm-")) return;

  (async () => {
    try {
      await pendingReady;
      if (msg.type === "jdm-open-manager") {
        await fetch(`${API_BASE}/api/open-manager`, {method:"POST"});
        sendResponse({ ok: true });
        return;
      }

      if (msg.type === "jdm-download-images") {
        const pending = pendingDownloads.get(msg.token);
        const referer = (pending && pending.referer) || "";
        const { online } = await checkHealth(true, 1500);
        if (!online) {
          sendResponse({ ok: false, offline: true, error: "BoltDM is offline." });
          return;
        }
        // #7: one bad image URL (spaces, stray encoding, dead host) must
        // not abort the batch. Normalize, retry once with re-encoded URI,
        // count failures and keep going.
        let added = 0, duplicates = 0, failed = 0;
        for (const raw of msg.urls || []) {
          const candidates = [];
          try {
            const u = new URL(String(raw).trim());
            if (/^https?:$/.test(u.protocol)) candidates.push(u.href);
          } catch (_) {}
          if (!candidates.length) { failed++; continue; }
          try {
            const reEncoded = encodeURI(decodeURI(candidates[0]));
            if (reEncoded !== candidates[0]) candidates.push(reEncoded);
          } catch (_) {}
          let settled = false;
          for (const u of candidates) {
            try {
              const result = await handoffToApp({ url: u, referer, filename: "" });
              if (result && result.ok) {
                added++;
                if (result.gid) watchForCompletion(result.gid, u);
                settled = true;
                break;
              }
              if (result && result.duplicate) { duplicates++; settled = true; break; }
            } catch (_) { /* try next candidate */ }
          }
          if (!settled) failed++;
        }
        pendingDownloads.delete(msg.token);
        savePending();
        sendResponse({ ok: true, added, duplicates, failed });
        return;
      }

      // Local-only messages must work while the app is offline (popup
      // boot, prefs, cancel) — handle them before the health gate.
      if (msg.type === "jdm-get-pending") {
        const pending = pendingDownloads.get(msg.token);
        if (!pending) {
          sendResponse({ ok: false, error: "This download request expired. Click the link again." });
          return;
        }
        sendResponse({ ok: true, pending });
        return;
      }
      if (msg.type === "jdm-cancel-pending") {
        pendingDownloads.delete(msg.token);
        savePending();
        sendResponse({ ok: true });
        return;
      }
      if (msg.type === "jdm-get-settings") {
        // #14: extension prefs always; app settings when reachable,
        // graceful null while offline (popup shows prefs only).
        let appSettings = null;
        try {
          const res = await fetchWithTimeout(`${API_BASE}/api/settings`, { method: "GET" }, 1200);
          if (res.ok) appSettings = await res.json().catch(() => null);
        } catch (_) {}
        sendResponse({
          ok: true,
          skipConfirm: await skipConfirmEnabled(),
          prefs: await getPrefs(),
          appSettings,
        });
        return;
      }
      if (msg.type === "jdm-set-settings") {
        const patch = {};
        if (msg.skipConfirm !== undefined) patch.skipConfirm = !!msg.skipConfirm;
        if (["best", "2160", "1440", "1080", "720", "480", "audio"].includes(msg.defaultQuality)) {
          patch.defaultQuality = msg.defaultQuality;
        }
        if (["ask", "anyway", "skip"].includes(msg.duplicateBehavior)) {
          patch.duplicateBehavior = msg.duplicateBehavior;
        }
        if (msg.notificationsEnabled !== undefined) patch.notificationsEnabled = !!msg.notificationsEnabled;
        if (msg.clipboardPrompt !== undefined) patch.clipboardPrompt = !!msg.clipboardPrompt;
        if (Object.keys(patch).length) await chrome.storage.local.set(patch);
        sendResponse({ ok: true, prefs: await getPrefs() });
        return;
      }

      const { online, status } = await checkHealth(true, 1500);
      if (!online) {
        await chrome.action.setBadgeText({ text: "OFF" });
        await chrome.action.setBadgeBackgroundColor({ color: "#b3261e" });
        if (msg.type === "jdm-add" || msg.type === "jdm-open-file-popup") {
          const offered = await offerQueue({ kind: "file", url: msg.url, referer: msg.referer || "", filename: msg.filename || "" });
          sendResponse({ ok: false, offline: true, queued: false, queueOffered: offered });
        } else if (msg.type === "jdm-open-video-popup") {
          const offered = await offerQueue({ kind: "video", url: msg.url, referer: msg.referer || "", filename: "" });
          sendResponse({ ok: false, offline: true, queued: false, queueOffered: offered });
        } else {
          sendResponse({ ok: false, offline: true, error: "BoltDM is offline." });
        }
        return;
      }

      if ((msg.type === "jdm-video-formats" || msg.type === "jdm-video-download") && !hasVideoEngine(status)) {
        sendResponse({
          ok: false,
          error: "An old BoltDM version is running in the tray. Right-click the tray icon, choose Exit, then run the new BoltDM.exe.",
        });
        return;
      }

      if (msg.type === "jdm-add") {
        await handoffToApp({ url: msg.url, referer: msg.referer || "", filename: "" });
        sendResponse({ ok: true });
        return;
      }

      if (msg.type === "jdm-video-formats") {
        const cookies = await gatherCookies(msg.url);
        const data = await postJsonToApp("/api/video/formats", { url: msg.url, cookies });
        sendResponse({
          ok: true, title: data.title, duration: data.duration, qualities: data.qualities,
          playlistTitle: data.playlistTitle || "",
          playlistCount: data.playlistCount || 0,
        });
        return;
      }

      if (msg.type === "jdm-playlist") {
        const cookies = await gatherCookies(msg.url);
        const data = await postJsonToApp("/api/video/playlist", { url: msg.url, cookies });
        sendResponse({ ok: true, title: data.title, entries: data.entries || [] });
        return;
      }

      if (msg.type === "jdm-playlist-download") {
        const cookies = await gatherCookies(msg.url);
        const data = await postJsonToApp("/api/video/playlist-download", {
          url: msg.url,
          height: msg.height || 0,
          audioOnly: !!msg.audioOnly,
          selected: msg.selected || [],
          cookies,
        });
        sendResponse({ ok: true, started: data.started || 0, skipped: data.skipped || 0 });
        return;
      }

      if (msg.type === "jdm-video-download") {
        const cookies = await gatherCookies(msg.url);
        const data = await postJsonToApp("/api/video/download", {
          url: msg.url,
          formatSpec: msg.formatSpec || "",
          height: msg.height || 0,
          audioOnly: !!msg.audioOnly,
          title: msg.title || "",
          approxBytes: msg.approxBytes || 0,
          force: !!msg.force,
          cookies,
        });
        if (data.duplicate) {
          sendResponse({ ok: false, duplicate: true, gid: data.gid, name: data.name, error: data.error });
          return;
        }
        if (data.gid) watchForCompletion(data.gid, msg.title || "Video download");
        sendResponse({ ok: true, gid: data.gid });
        return;
      }

      if (msg.type === "jdm-prefetch-formats") {
        // Warm the app's formats cache so the quality list opens
        // instantly when the user clicks Download.
        const cookies = await gatherCookies(msg.url);
        postJsonToApp("/api/video/formats", { url: msg.url, cookies }).catch(() => {});
        sendResponse({ ok: true });
        return;
      }

      if (msg.type === "jdm-open-video-popup") {
        const token = newPending({ kind: "video", url: msg.url, referer: msg.referer || "", filename: "", gid: "" });
        await openDownloadPopup(token);
        sendResponse({ ok: true });
        return;
      }

      if (msg.type === "jdm-open-file-popup") {
        await startCapturedDownload({ url: msg.url, referer: msg.referer || "", filename: msg.filename || "" });
        sendResponse({ ok: true });
        return;
      }

      if (msg.type === "jdm-probe") {
        const pending = pendingDownloads.get(msg.token);
        if (!pending) {
          sendResponse({ ok: false, error: "This download request expired." });
          return;
        }
        if (pending.postData) {
          // A GET probe would not match this POST download; skip it.
          sendResponse({ ok: true, size: 0, filename: pending.filename || "", contentType: "", downloadDir: "" });
          return;
        }
        const cookies = await gatherCookies(pending.url);
        const data = await postJsonToApp("/api/probe", { url: pending.url, cookies, referer: pending.referer || "", userAgent: navigator.userAgent, headers: pending.headers && pending.headers.length ? pending.headers : capturedHeaders(pending.url) });
        sendResponse({ ok: true, size: data.size, filename: data.filename, contentType: data.contentType, downloadDir: data.downloadDir });
        return;
      }

      if (msg.type === "jdm-start-file") {
        const pending = pendingDownloads.get(msg.token);
        if (!pending) {
          sendResponse({ ok: false, error: "This download request expired. Click the link again." });
          return;
        }
        const result = await handoffToApp({
          url: pending.url,
          referer: pending.referer || "",
          filename: msg.filename || pending.filename || "",
          force: !!msg.force,
          postData: pending.postData || "",
          headers: pending.headers || [],
        });
        if (result && result.duplicate) {
          sendResponse({ ok: false, duplicate: true, gid: result.gid, name: result.name, error: result.error });
          return;
        }
        pending.gid = (result && result.gid) || "";
        savePending();
        sendResponse({ ok: true, gid: pending.gid });
        return;
      }

      if (msg.type === "jdm-download-status") {
        const res = await fetchWithTimeout(`${API_BASE}/api/downloads`, { method: "GET" }, 3000);
        const data = await res.json().catch(() => ({}));
        // A retried download gets a new gid; follow the alias chain
        // so the popup keeps tracking the same download.
        const currentGid = (data.aliases && data.aliases[msg.gid]) || msg.gid;
        const found = (data.downloads || []).find((d) => d.gid === currentGid) || null;
        sendResponse({ ok: true, download: found, gid: currentGid });
        return;
      }

      if (msg.type === "jdm-action") {
        const data = await postJsonToApp(`/api/${msg.action}`, { gid: msg.gid, deleteFile: !!msg.deleteFile });
        sendResponse({ ok: true, data });
        return;
      }

      if (msg.type === "jdm-open-file" || msg.type === "jdm-open-folder") {
        // #6: gid may stop resolving (history cleared, app restarted);
        // fall back to the file path the popup/notification remembered.
        const reveal = msg.type === "jdm-open-folder";
        const path = reveal ? "/api/open-folder" : "/api/open-file";
        try {
          const data = await postJsonToApp(path, { gid: msg.gid });
          sendResponse({ ok: true, path: data.path || msg.filePath || "" });
          return;
        } catch (err) {
          const filePath = typeof msg.filePath === "string" ? msg.filePath : "";
          if (!filePath) throw err;
          const data = await postJsonToApp("/api/open-path", { path: filePath, reveal });
          sendResponse({ ok: true, path: data.path || filePath });
          return;
        }
      }

      sendResponse({ ok: false, error: "Unknown BoltDM message." });
    } catch (err) {
      sendResponse({ ok: false, error: String(err && err.message ? err.message : err) });
    }
  })();

  return true; // async sendResponse
});

// BoltDM — toolbar popup (extension v0.5.1)
// #14 settings integration: extension prefs (default quality, duplicate
// behaviour, notifications, copied-link prompt) live in chrome.storage
// and work offline; app settings (folder/connections/concurrent) are
// read from GET /api/settings when the app is reachable and shown
// read-only here — changing them stays in the manager, gracefully
// absent while offline. #19: every API call sends the extension id.
const API_BASE = "http://127.0.0.1:16800";
const STATUS_URL = `${API_BASE}/api/status`;

document.documentElement.setAttribute("data-theme", "dark"); // dark only

const el = (id) => document.getElementById(id);
const statusDot = el("status-dot");
const statusText = el("status-text");
const activeCount = el("active-count");
const totalSpeed = el("total-speed");
const toggle = el("intercept-toggle");
const offlineNote = el("offline-note");
const openButton = el("open-manager");
const appSettingsEl = el("app-settings");

try { el("ext-version").textContent = "v" + chrome.runtime.getManifest().version; } catch (_) {}

function extHeaders(extra = {}) {
  const headers = { ...extra };
  try {
    headers["X-BoltDM-Extension-Id"] = chrome.runtime.id;
    headers["X-BoltDM-Extension-Version"] = chrome.runtime.getManifest().version;
  } catch (_) {}
  return headers;
}

function formatSpeed(bytesPerSecond) {
  const bps = Number(bytesPerSecond) || 0;
  if (bps <= 0) return "0 MB/s";
  const mbps = bps / (1024 * 1024);
  if (mbps >= 1) return `${mbps.toFixed(2)} MB/s`;
  const kbps = bps / 1024;
  if (kbps >= 1) return `${kbps.toFixed(1)} KB/s`;
  return `${bps} B/s`;
}

let apiToken = "";
async function apiGet(path, timeoutMs = 2000) {
  if (!apiToken) {
    const sess = await fetch(`${API_BASE}/api/session`, { headers: extHeaders() })
      .then((r) => r.json()).catch(() => ({}));
    if (sess && sess.token) apiToken = sess.token;
  }
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const headers = extHeaders(apiToken ? { "X-BoltDM-Token": apiToken } : {});
    let res = await fetch(`${API_BASE}${path}`, { method: "GET", signal: controller.signal, headers });
    if (res.status === 401) {
      apiToken = "";
      const sess = await fetch(`${API_BASE}/api/session`, { headers: extHeaders() })
        .then((r) => r.json()).catch(() => ({}));
      if (sess && sess.token) apiToken = sess.token;
      res = await fetch(`${API_BASE}${path}`, {
        method: "GET", signal: controller.signal,
        headers: extHeaders(apiToken ? { "X-BoltDM-Token": apiToken } : {}),
      });
    }
    if (!res.ok) throw new Error(`status ${res.status}`);
    return res.json();
  } finally {
    clearTimeout(timer);
  }
}

async function refreshStatus() {
  try {
    const status = await apiGet("/api/status");
    statusDot.className = "dot online";
    statusText.textContent = "Online";
    activeCount.textContent = String(Number(status.active) || 0);
    totalSpeed.textContent = formatSpeed(status.totalSpeed);
    offlineNote.classList.remove("visible");
    refreshAppSettings();
  } catch (_) {
    statusDot.className = "dot offline";
    statusText.textContent = "Offline";
    activeCount.textContent = "-";
    totalSpeed.textContent = "-";
    offlineNote.classList.add("visible");
    appSettingsEl.textContent = "App offline — extension settings above still apply.";
  }
}

let appSettingsLoaded = false;
async function refreshAppSettings() {
  if (appSettingsLoaded) return;
  try {
    const s = await apiGet("/api/settings");
    appSettingsLoaded = true;
    const bits = [];
    if (s.downloadDir) bits.push("Save to: " + s.downloadDir);
    if (s.connections) bits.push(s.connections + " connections");
    if (s.maxConcurrent) bits.push(s.maxConcurrent + " at a time");
    appSettingsEl.textContent = bits.length
      ? bits.join(" · ") + " (change in the manager)"
      : "App settings are managed in the manager.";
  } catch (_) {
    appSettingsEl.textContent = "App settings load when BoltDM is online.";
  }
}

async function initToggle() {
  const { interceptEnabled } = await chrome.storage.local.get("interceptEnabled");
  toggle.checked = interceptEnabled !== false; // default true
  toggle.addEventListener("change", async () => {
    await chrome.storage.local.set({ interceptEnabled: toggle.checked });
  });
}

async function initSkipConfirm() {
  const skipToggle = el("skip-confirm-toggle");
  const { skipConfirm } = await chrome.storage.local.get("skipConfirm");
  skipToggle.checked = skipConfirm === true;
  skipToggle.addEventListener("change", async () => {
    await chrome.storage.local.set({ skipConfirm: skipToggle.checked });
  });
}

// #14/#18 prefs, stored under the same keys background.js reads.
async function initPrefs() {
  const stored = await chrome.storage.local.get([
    "defaultQuality", "duplicateBehavior", "notificationsEnabled", "clipboardPrompt",
  ]);
  const quality = el("default-quality");
  quality.value = stored.defaultQuality || "1080";
  quality.addEventListener("change", () =>
    chrome.storage.local.set({ defaultQuality: quality.value }));

  const duplicate = el("duplicate-behavior");
  duplicate.value = stored.duplicateBehavior || "ask";
  duplicate.addEventListener("change", () =>
    chrome.storage.local.set({ duplicateBehavior: duplicate.value }));

  const notifications = el("notifications-toggle");
  notifications.checked = stored.notificationsEnabled !== false;
  notifications.addEventListener("change", () =>
    chrome.storage.local.set({ notificationsEnabled: notifications.checked }));

  const clipboard = el("clipboard-toggle");
  clipboard.checked = stored.clipboardPrompt === true; // opt-in, default off
  clipboard.addEventListener("change", () =>
    chrome.storage.local.set({ clipboardPrompt: clipboard.checked }));
}

openButton.addEventListener("click", () => {
  fetch(`${API_BASE}/api/open-manager`, {method:"POST"});
});

initToggle();
initSkipConfirm();
initPrefs();
refreshStatus();
setInterval(refreshStatus, 3000);

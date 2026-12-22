// BoltDM — popup
const API_BASE = "http://127.0.0.1:16800";
const STATUS_URL = `${API_BASE}/api/status`;

const statusDot = document.getElementById("status-dot");

// Dark only (user, 23 Dec 2026).
document.documentElement.setAttribute("data-theme", "dark");
const statusText = document.getElementById("status-text");
const activeCount = document.getElementById("active-count");
const totalSpeed = document.getElementById("total-speed");
const toggle = document.getElementById("intercept-toggle");
const offlineNote = document.getElementById("offline-note");
const openButton = document.getElementById("open-manager");

function formatSpeed(bytesPerSecond) {
  const bps = Number(bytesPerSecond) || 0;
  if (bps <= 0) return "0 MB/s";
  const mbps = bps / (1024 * 1024);
  if (mbps >= 1) return `${mbps.toFixed(2)} MB/s`;
  const kbps = bps / 1024;
  if (kbps >= 1) return `${kbps.toFixed(1)} KB/s`;
  return `${bps} B/s`;
}

async function refreshStatus() {
  try {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 2000);
    let res;
    try {
      const sess = await fetch(`${API_BASE}/api/session`).then((r) => r.json()).catch(() => ({}));
      res = await fetch(STATUS_URL, { method: "GET", signal: controller.signal,
        headers: sess.token ? { "X-BoltDM-Token": sess.token } : {} });
    } finally {
      clearTimeout(timer);
    }
    if (!res.ok) throw new Error(`status ${res.status}`);
    const status = await res.json();

    statusDot.className = "dot online";
    statusText.textContent = "Online";
    activeCount.textContent = String(Number(status.active) || 0);
    totalSpeed.textContent = formatSpeed(status.totalSpeed);
    offlineNote.classList.remove("visible");
  } catch (_) {
    statusDot.className = "dot offline";
    statusText.textContent = "Offline";
    activeCount.textContent = "-";
    totalSpeed.textContent = "-";
    offlineNote.classList.add("visible");
  }
}

async function initToggle() {
  const { interceptEnabled } = await chrome.storage.local.get("interceptEnabled");
  // Default true when unset (matches background.js).
  toggle.checked = interceptEnabled !== false;
  toggle.addEventListener("change", async () => {
    await chrome.storage.local.set({ interceptEnabled: toggle.checked });
  });
}

openButton.addEventListener("click", () => {
  chrome.tabs.create({ url: `${API_BASE}/` });
});

async function initSkipConfirm() {
  const skipToggle = document.getElementById("skip-confirm-toggle");
  const { skipConfirm } = await chrome.storage.local.get("skipConfirm");
  skipToggle.checked = skipConfirm === true;
  skipToggle.addEventListener("change", async () => {
    await chrome.storage.local.set({ skipConfirm: skipToggle.checked });
  });
}

initToggle();
initSkipConfirm();
refreshStatus();
// Keep the popup live while it is open.
setInterval(refreshStatus, 3000);

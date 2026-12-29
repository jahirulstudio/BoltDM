// BoltDM — IDM-style download popup.
// Markup and classes are the approved UI file verbatim
// (boltdm-ui-preview-APPROVED-2026-12-18.html), edge-to-edge.
// Flow: confirmation (file info / quality list) -> progress -> complete
// with Open File / Open Folder, like IDM's download dialogs.

const params = new URLSearchParams(location.search);
const token = params.get("token") || "";
// #14 extension prefs (default quality / duplicate behaviour), loaded at
// boot from the background; defaults match background PREF_DEFAULTS.
let prefs = { defaultQuality: "1080", duplicateBehavior: "ask" };

const el = (id) => document.getElementById(id);
const content = el("content");
// Dark only (user, 23 Dec 2026).
document.documentElement.setAttribute("data-theme", "dark");

function send(msg) {
  return new Promise((resolve) => {
    chrome.runtime.sendMessage(msg, (resp) => {
      if (chrome.runtime.lastError) resolve({ ok: false, error: chrome.runtime.lastError.message });
      else resolve(resp || { ok: false, error: "No response." });
    });
  });
}

function formatBytes(n) {
  n = Number(n) || 0;
  if (n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return (i === 0 ? String(n) : n.toFixed(1).replace(/\.0$/, "")) + " " + units[i];
}

function formatSpeed(bps) {
  bps = Number(bps) || 0;
  if (bps <= 0) return "0 B/s";
  return formatBytes(bps) + "/s";
}

function formatEta(sec) {
  if (sec == null || sec < 0) return "--";
  sec = Math.round(sec);
  if (sec < 60) return sec + " sec";
  const m = Math.floor(sec / 60), s = sec % 60;
  if (m < 60) return m + " min " + s + " sec";
  return Math.floor(m / 60) + " hr " + (m % 60) + " min";
}

function formatDuration(sec) {
  sec = Math.round(Number(sec) || 0);
  if (sec <= 0) return "";
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
  const mm = h > 0 ? String(m).padStart(2, "0") : String(m);
  return (h > 0 ? h + ":" : "") + mm + ":" + String(s).padStart(2, "0");
}

function mk(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}

function svgIcon(paths, strokeWidth) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", strokeWidth || "2");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  for (const d of [].concat(paths)) {
    const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
    p.setAttribute("d", d);
    svg.appendChild(p);
  }
  return svg;
}

// One approved panel (.p-state.on) inside .p-inner.
function panel() {
  stopPoll();
  content.textContent = "";
  const p = mk("div", "p-state on");
  content.appendChild(p);
  return p;
}

function actions(p, buttons) {
  const bar = mk("div", "p-actions glass");
  for (const b of buttons) bar.appendChild(b);
  p.appendChild(bar);
  return bar;
}

function ghostBtn(text, onClick) {
  const b = mk("button", "btn-ghost", text);
  b.type = "button";
  b.addEventListener("click", onClick);
  return b;
}

function primaryBtn(text, onClick, danger) {
  const b = mk("button", "btn-primary" + (danger ? " danger" : ""), text);
  b.type = "button";
  b.addEventListener("click", onClick);
  return b;
}

function card(p, rows, extraCls) {
  const dl = mk("dl", "p-card glass" + (extraCls ? " " + extraCls : ""));
  for (const [k, v] of rows) {
    const row = mk("div", "kv");
    row.appendChild(mk("dt", "", k));
    const dd = mk("dd", "", v);
    dd.title = v;
    row.appendChild(dd);
    dl.appendChild(row);
  }
  p.appendChild(dl);
  return dl;
}

function ring(p, kind, paths, strokeWidth) {
  const wrap = mk("div", "check-wrap");
  const r = mk("div", "state-ring " + kind);
  r.appendChild(svgIcon(paths, strokeWidth));
  wrap.appendChild(r);
  p.appendChild(wrap);
}

function hostOf(url) {
  try { return new URL(url).host; } catch (_) { return ""; }
}

let pollTimer = null;
function stopPoll() {
  if (pollTimer) { clearInterval(pollTimer); pollTimer = null; }
}

// Fit the popup window to its content exactly (item 29: refit after
// the webfont swaps in, plus one delayed refit).
function fitWindow() {
  measureFit();
  if (document.fonts && document.fonts.ready) document.fonts.ready.then(measureFit).catch(() => {});
  setTimeout(measureFit, 250);
}
function measureFit() {
  requestAnimationFrame(() => {
    const inner = document.querySelector(".p-inner");
    if (!inner || !inner.lastElementChild) return;
    const innerRect = inner.getBoundingClientRect();
    const state = inner.lastElementChild;
    const last = state.lastElementChild || state;
    const lastRect = last.getBoundingClientRect();
    const contentH = Math.max(inner.scrollHeight, (lastRect.bottom - innerRect.top) + 20);
    const chromeH = Math.max(0, window.outerHeight - window.innerHeight);
    const needed = Math.ceil(contentH + chromeH);
    const maxH = Math.max(280, Math.min(920, (window.screen.availHeight || 920) * 0.94));
    const height = Math.max(220, Math.min(maxH, needed));
    try {
      chrome.windows.getCurrent((win) => {
        if (win && Math.abs(win.height - height) > 4) {
          chrome.windows.update(win.id, { height });
        }
      });
    } catch (_) {}
  });
}

// ---------------------------------------------------------------- progress

function showProgress(initialGid, nameHint) {
  let gid = initialGid;
  const speedSamples = [];
  const startedAt = Date.now();
  let startBytes = null;
  const p = panel();
  document.title = "Downloading";

  const kicker = mk("p", "p-kicker", "Connecting…");
  const title = mk("h2", "p-title", nameHint || "Download");
  title.style.fontSize = "16.5px";
  const bigPct = mk("p", "big-pct");
  const pctNum = mk("span", "", "—");
  bigPct.appendChild(pctNum);
  bigPct.appendChild(mk("small", "", "%"));

  const liquid = mk("div", "liquid big");
  const fill = mk("div", "liquid-fill");
  const clip = mk("div", "liquid-clip");
  clip.appendChild(mk("div", "liquid-shine"));
  fill.appendChild(clip);
  fill.appendChild(mk("div", "liquid-cap"));
  liquid.appendChild(fill);
  liquid.appendChild(mk("div", "liquid-indet"));
  liquid.appendChild(mk("div", "liquid-flash"));

  const stats = mk("div", "p-stats");
  const statVals = {};
  for (const [key, label] of [["speed", "Speed"], ["eta", "Time left"], ["downloaded", "Downloaded"]]) {
    const cell = mk("div", "");
    cell.appendChild(mk("small", "", label));
    statVals[key] = mk("span", "", "--");
    cell.appendChild(statVals[key]);
    stats.appendChild(cell);
  }
  const statusline = mk("div", "statusline", "");

  const pauseBtn = ghostBtn("Pause", async () => {
    pauseBtn.disabled = true;
    await send({ type: "jdm-action", gid, action: pauseBtn.dataset.mode || "pause" });
    pauseBtn.disabled = false;
    tick();
  });
  const cancelBtn = ghostBtn("Cancel", async () => {
    cancelBtn.disabled = true;
    await send({ type: "jdm-action", gid, action: "remove", deleteFile: false });
    stopPoll();
    showMessage("Download cancelled", "This download was removed from the list.");
  });

  p.appendChild(kicker);
  p.appendChild(title);
  p.appendChild(bigPct);
  p.appendChild(liquid);
  p.appendChild(stats);
  p.appendChild(statusline);
  actions(p, [pauseBtn, cancelBtn]);
  fitWindow();

  let finished = false;
  let errorTicks = 0;
  // #9 interpolation: polls land ~1s apart and the bar used to jump.
  // Ease the displayed percent/bytes toward each poll's target every
  // animation frame; snap on pause/complete/reduced-motion.
  const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  let dispPct = 0, targetPct = 0, dispDone = 0, targetDone = 0, targetTotal = 0;
  let rafId = null, lastFrame = 0, connectingNow = true, frozen = false;
  function renderProgress() {
    if (connectingNow) return;
    pctNum.textContent = dispPct.toFixed(1).replace(/\.0$/, "");
    fill.style.width = dispPct + "%";
    statVals.downloaded.textContent = targetTotal > 0
      ? `${formatBytes(dispDone)} / ${formatBytes(targetTotal)}`
      : formatBytes(dispDone);
  }
  function animate(now) {
    rafId = null;
    const dt = Math.min(100, now - (lastFrame || now));
    lastFrame = now;
    if (!frozen && !reducedMotion) {
      const k = 1 - Math.exp(-dt / 280); // ~280ms time constant
      dispPct += (targetPct - dispPct) * k;
      dispDone += (targetDone - dispDone) * k;
      if (Math.abs(targetPct - dispPct) < 0.05) dispPct = targetPct;
      if (Math.abs(targetDone - dispDone) < 1024) dispDone = targetDone;
    } else {
      dispPct = targetPct;
      dispDone = targetDone;
    }
    renderProgress();
    if (!finished && (dispPct !== targetPct || dispDone !== targetDone)) {
      rafId = requestAnimationFrame(animate);
    }
  }
  function nudgeAnimation() {
    if (!rafId) { lastFrame = 0; rafId = requestAnimationFrame(animate); }
  }
  async function tick() {
    const resp = await send({ type: "jdm-download-status", gid });
    if (resp && resp.gid && resp.gid !== gid) gid = resp.gid;
    const d = resp && resp.download;
    if (!d) {
      if (!finished) statusline.textContent = "Waiting for the download to appear…";
      return;
    }
    if (d.name) title.textContent = d.name;
    const total = Number(d.totalLength) || 0;
    const done = Number(d.completedLength) || 0;
    if (startBytes === null) startBytes = done;
    let pct = Number(d.percent) || 0;
    if (!pct && total > 0) pct = (done / total) * 100;
    pct = Math.max(0, Math.min(100, pct));
    if (d.status === "complete") pct = 100;
    if (d.phase === "merging" && d.status !== "complete") pct = Math.min(pct, 99.9);
    targetPct = Math.max(targetPct, pct); // never run backwards
    targetDone = Math.max(targetDone, done);
    targetTotal = total;
    frozen = d.status === "paused" || d.status === "error";
    if (frozen || reducedMotion) { dispPct = targetPct; dispDone = targetDone; }
    nudgeAnimation();
    speedSamples.push(Number(d.downloadSpeed) || 0);
    if (speedSamples.length > 3) speedSamples.shift();
    const smoothSpeed = speedSamples.reduce((a, b) => a + b, 0) / speedSamples.length;
    statVals.speed.textContent = formatSpeed(smoothSpeed);
    const mbps = Math.max(0, Math.min(30, smoothSpeed / (1024 * 1024)));
    fill.style.setProperty("--glow", Math.max(.2, Math.min(1, .35 + (mbps - 10) / 15 * .65)).toFixed(2));
    fill.style.setProperty("--shine-dur", Math.max(2, Math.min(5.5, 5.5 - (mbps - 10) * .233)).toFixed(2) + "s");
    statVals.eta.textContent = formatEta(d.etaSeconds);

    const connecting = (d.status === "active" || d.status === "waiting") && done === 0 && d.phase !== "merging";
    connectingNow = connecting;
    if (!connecting) renderProgress();
    liquid.classList.toggle("is-connecting", connecting);
    liquid.classList.toggle("is-paused", d.status === "paused");
    liquid.classList.toggle("is-done", d.status === "complete");
    if (connecting) {
      pctNum.textContent = "—";
      kicker.textContent = "Connecting…";
      statusline.textContent = "";
    } else if (d.phase === "merging" && d.status !== "complete") {
      kicker.textContent = "Merging";
      statusline.textContent = "Download finished. Merging video and audio…";
    } else {
      const labels = { active: "Downloading", paused: "Paused", complete: "Complete", error: "Failed", waiting: "Waiting" };
      kicker.textContent = labels[d.status] || d.status || "Downloading";
      if (d.status === "active" || d.status === "paused") statusline.textContent = "";
    }
    if (d.status === "paused") {
      pauseBtn.textContent = "Resume";
      pauseBtn.dataset.mode = "resume";
    } else {
      pauseBtn.textContent = "Pause";
      pauseBtn.dataset.mode = "pause";
    }

    if (d.status === "complete" && !finished) {
      finished = true;
      stopPoll();
      dispPct = 100; // land exactly on 100 before the complete panel
      renderProgress();
      liquid.classList.add("is-done", "flash");
      setTimeout(() => showComplete(d, gid, startedAt, startBytes), 650);
    } else if (d.status === "error" && !finished) {
      errorTicks += 1;
      const retryable = /403|416|range|no uri/i.test(d.errorMessage || "");
      if (errorTicks < (retryable ? 45 : 9)) {
        statusline.textContent = "Connection problem. Retrying…";
        return;
      }
      finished = true;
      stopPoll();
      showError(d, gid, () => showProgress(gid, d.name || nameHint));
    }
  }

  tick();
  pollTimer = setInterval(tick, 1000);
}

function showComplete(d, gid, startedAt, startBytes) {
  const p = panel();
  document.title = "Download complete";
  ring(p, "ring-green", "M4 12.5 9.5 18 20 6.5", "2.6");
  const title = mk("h2", "p-title center", "Download complete");
  title.style.marginTop = "12px";
  p.appendChild(title);
  const total = Number(d.totalLength) || Number(d.completedLength) || 0;
  p.appendChild(mk("p", "p-sub center",
    (d.name || "Download") + (total > 0 ? " · " + formatBytes(total) : "")));
  const elapsed = Math.max(1, (Date.now() - startedAt) / 1000);
  const moved = Math.max(0, (Number(d.completedLength) || total) - (startBytes || 0));
  const avg = moved > 0 ? formatSpeed(moved / elapsed) : "--";
  let savedTo = d.dir || "";
  if (!savedTo && d.filePath) savedTo = d.filePath.replace(/[\\/][^\\/]*$/, "");
  card(p, [
    ["Saved to", savedTo || "Downloads folder"],
    ["Average speed", avg],
  ]);
  const statusline = mk("div", "statusline", "");
  p.appendChild(statusline);
  const folderBtn = ghostBtn("Open folder", () => openWith("jdm-open-folder", folderBtn));
  const fileBtn = primaryBtn("Open file", () => openWith("jdm-open-file", fileBtn));
  const openWith = async (type, btn) => {
    if (btn.disabled) return;
    folderBtn.disabled = true;
    fileBtn.disabled = true;
    statusline.className = "statusline";
    statusline.textContent = type === "jdm-open-file" ? "Opening file…" : "Opening folder…";
    // Pass the remembered path too: background falls back to it when
    // the gid no longer resolves (#6).
    const resp = await send({ type, gid, filePath: d.filePath || "" });
    folderBtn.disabled = false;
    fileBtn.disabled = false;
    if (resp && resp.ok) {
      statusline.className = "statusline ok";
      statusline.textContent = type === "jdm-open-file" ? "Opened." : "Folder opened.";
    } else {
      statusline.className = "statusline err";
      statusline.textContent = "Could not open: " + ((resp && resp.error) || "BoltDM did not answer.") +
        (d.filePath ? " The file is at " + d.filePath : "");
    }
    fitWindow();
  };
  actions(p, [folderBtn, fileBtn]);
  fitWindow();
}

function showError(d, gid, onRetry) {
  const p = panel();
  document.title = "Download failed";
  ring(p, "ring-red", ["M12 6v8", "M12 17.5v.5"], "2.4");
  const title = mk("h2", "p-title center", "Download failed");
  title.style.marginTop = "12px";
  p.appendChild(title);
  let reason = (d.errorMessage || "The download failed.")
    .replace(/^HTTP\s*\d{3}\s*[—-]\s*/i, "");
  if (/403/.test(reason) && d.sourceUrl) {
    reason = "This link looks expired. Open the source page to get a fresh download link.";
  }
  p.appendChild(mk("p", "p-sub center", reason));
  const total = Number(d.totalLength) || 0;
  const done = Number(d.completedLength) || 0;
  const codeMatch = (d.errorMessage || "").match(/HTTP\s*\d{3}/i);
  card(p, [
    ["File", d.name || "Download"],
    ["Downloaded", (total > 0 ? `${formatBytes(done)} of ${formatBytes(total)}` : formatBytes(done)) + " · kept for resume"],
    ["Error", codeMatch ? codeMatch[0].toUpperCase().replace(/\s+/, " ") : (d.errorMessage || "Failed")],
  ]);
  const retryBtn = primaryBtn("Retry", async () => {
    retryBtn.disabled = true;
    await send({ type: "jdm-action", gid, action: "resume" });
    onRetry();
  });
  const leftBtn = d.sourceUrl
    ? ghostBtn("Open source page", () => chrome.tabs.create({ url: d.sourceUrl }))
    : ghostBtn("Close", () => window.close());
  actions(p, [leftBtn, retryBtn]);
  fitWindow();
}

function showMessage(titleText, subText) {
  const p = panel();
  document.title = titleText;
  p.appendChild(mk("p", "p-kicker", "BoltDM"));
  p.appendChild(mk("h2", "p-title", titleText));
  if (subText) p.appendChild(mk("p", "p-sub", subText));
  actions(p, [primaryBtn("Close", () => window.close())]);
  fitWindow();
}

function showQueued(filename, onRetry) {
  const p = panel();
  document.title = "Queued";
  ring(p, "ring-neutral",
    ["M6.5 19a4.5 4.5 0 0 1-.4-9A6 6 0 0 1 17.8 8.6 4.2 4.2 0 0 1 17.5 17", "m4 4 16 16"], "2");
  const title = mk("h2", "p-title center", "Queued");
  title.style.marginTop = "12px";
  p.appendChild(title);
  const sub = mk("p", "p-sub center");
  sub.appendChild(document.createTextNode("No connection. This download will start"));
  sub.appendChild(document.createElement("br"));
  sub.appendChild(document.createTextNode("automatically when you are back online."));
  p.appendChild(sub);
  card(p, [
    ["File", filename || "Download"],
    ["Position in queue", "1 of 1"],
  ]);
  const statusline = mk("div", "statusline", "");
  p.appendChild(statusline);
  actions(p, [
    ghostBtn("Cancel", () => window.close()),
    primaryBtn("Retry now", async (ev) => {
      ev.target.disabled = true;
      const ok = await onRetry();
      if (!ok) {
        ev.target.disabled = false;
        statusline.textContent = "Still offline — will retry automatically.";
        fitWindow();
      }
    }),
  ]);
  fitWindow();
}

// ------------------------------------------------------------- file confirm

const EXEC_RE = /\.(exe|msi|bat|cmd|scr|com|ps1|vbs|js|jar|hta|apk)$/i;

function fileTypeLabel(name, ctype) {
  if (EXEC_RE.test(name || "")) return "Windows program";
  const ext = (String(name || "").match(/\.([a-z0-9]{2,5})$/i) || [])[1];
  const known = {
    zip: "ZIP archive", rar: "RAR archive", "7z": "7z archive", tar: "TAR archive",
    gz: "GZ archive", pdf: "PDF document", mp4: "MP4 video", mkv: "MKV video",
    mp3: "MP3 audio", jpg: "JPEG image", jpeg: "JPEG image", png: "PNG image",
    gif: "GIF image", webp: "WebP image", psd: "Photoshop document",
    ai: "Illustrator document", doc: "Word document", docx: "Word document",
    xls: "Excel spreadsheet", xlsx: "Excel spreadsheet", iso: "ISO image",
  };
  if (ext && known[ext.toLowerCase()]) return known[ext.toLowerCase()];
  if (ext) return ext.toUpperCase() + " file";
  return ctype ? ctype.split(";")[0] : "File";
}

async function showFileConfirm(pending) {
  const p = panel();
  document.title = "New download";
  p.appendChild(mk("p", "p-kicker", "New download"));
  p.appendChild(mk("p", "p-sub", "Getting file info…"));
  fitWindow();

  const probe = await send({ type: "jdm-probe", token });
  if (probe && probe.offline) {
    showQueued(pending.filename || "Download", async () => {
      const r = await send({ type: "jdm-probe", token });
      if (r && !r.offline) { showFileConfirm(pending); return true; }
      return false;
    });
    return;
  }
  renderFileConfirm(pending, probe);
}

function renderFileConfirm(pending, probe) {
  const p = panel();
  const host = hostOf(pending.url);
  const size = (probe && probe.size > 0) ? probe.size : (pending.knownSize || 0);
  const filename = (probe && probe.filename) || pending.filename || "download";
  const isProgram = EXEC_RE.test(filename);

  p.appendChild(mk("p", "p-kicker", "New download"));
  // Rename lives inside the filename heading (approved functional extra).
  const nameInput = document.createElement("input");
  nameInput.type = "text";
  nameInput.className = "p-title-input";
  nameInput.value = filename;
  nameInput.setAttribute("aria-label", "File name");
  p.appendChild(nameInput);
  p.appendChild(mk("p", "p-sub",
    [size > 0 ? formatBytes(size) : "", host].filter(Boolean).join(" · ")));

  if (isProgram) {
    const banner = mk("div", "warn-banner");
    banner.setAttribute("role", "alert");
    banner.appendChild(svgIcon(["M12 3 2.5 20h19L12 3Z", "M12 10v4", "M12 17.5v.5"], "2"));
    const txt = mk("div", "");
    txt.appendChild(mk("strong", "", "Program file"));
    const ext = (filename.match(/\.[a-z0-9]+$/i) || [".exe"])[0];
    txt.appendChild(mk("p", "", ext + " files can harm your PC. Only download programs from sources you trust."));
    banner.appendChild(txt);
    p.appendChild(banner);
  }

  const ctype = (probe && probe.contentType) || pending.knownMime || "";
  const rows = [];
  if (!isProgram) rows.push(["Size", size > 0 ? formatBytes(size) : "Unknown"]);
  rows.push(["Type", fileTypeLabel(filename, ctype)]);
  rows.push(["Save to", (probe && probe.downloadDir) || "Downloads folder"]);
  card(p, rows);

  const statusline = mk("div", "statusline", "");
  p.appendChild(statusline);

  const start = async (force, btn) => {
    btn.disabled = true;
    statusline.className = "statusline";
    statusline.textContent = "Starting…";
    const resp = await send({
      type: "jdm-start-file", token,
      filename: nameInput.value.trim(), force: !!force,
    });
    if (resp && resp.ok && resp.gid) {
      showProgress(resp.gid, nameInput.value.trim());
    } else if (resp && resp.duplicate && prefs.duplicateBehavior === "anyway" && !force) {
      await start(true, btn); // #14: user chose "always download anyway"
    } else if (resp && resp.duplicate && prefs.duplicateBehavior === "skip") {
      showMessage("Already downloaded", "Skipped — this file is already in your downloads.");
    } else if (resp && resp.duplicate) {
      renderDuplicate(pending, probe, resp, nameInput.value.trim());
    } else if (resp && resp.offline) {
      showQueued(nameInput.value.trim(), async () => {
        const r = await send({ type: "jdm-probe", token });
        if (r && !r.offline) { renderFileConfirm(pending, probe); return true; }
        return false;
      });
    } else {
      btn.disabled = false;
      statusline.className = "statusline err";
      statusline.textContent = (resp && resp.error) || "Could not start the download.";
      fitWindow();
    }
  };
  const startBtn = primaryBtn(isProgram ? "Download anyway" : "Start download",
    () => start(false, startBtn), isProgram);
  actions(p, [
    ghostBtn("Cancel", async () => {
      await send({ type: "jdm-cancel-pending", token });
      window.close();
    }),
    startBtn,
  ]);
  fitWindow();
  nameInput.focus();
  const dot = nameInput.value.lastIndexOf(".");
  nameInput.setSelectionRange(0, dot > 0 ? dot : nameInput.value.length);
}

function renderDuplicate(pending, probe, resp, filename) {
  const p = panel();
  document.title = "Already downloaded";
  const host = hostOf(pending.url);
  const size = (probe && probe.size > 0) ? probe.size : (pending.knownSize || 0);
  p.appendChild(mk("p", "p-kicker amber", "Already downloaded"));
  p.appendChild(mk("h2", "p-title", resp.name || filename));
  p.appendChild(mk("p", "p-sub", "This file is already in your downloads."));
  card(p, [
    ["Existing file", [resp.name || filename, size > 0 ? formatBytes(size) : ""].filter(Boolean).join(" · ")],
    ["Save to", (probe && probe.downloadDir) || "Downloads folder"],
    ["New file", [size > 0 ? formatBytes(size) : "Unknown size", host].filter(Boolean).join(" · ")],
  ], "amber");
  const statusline = mk("div", "statusline", "");
  p.appendChild(statusline);
  const anywayBtn = primaryBtn("Download anyway", async () => {
    anywayBtn.disabled = true;
    statusline.textContent = "Starting…";
    const r2 = await send({ type: "jdm-start-file", token, filename, force: true });
    if (r2 && r2.ok && r2.gid) showProgress(r2.gid, filename);
    else {
      anywayBtn.disabled = false;
      statusline.className = "statusline err";
      statusline.textContent = (r2 && r2.error) || "Could not start the download.";
      fitWindow();
    }
  });
  anywayBtn.className = "btn-primary btn-amber";
  actions(p, [
    ghostBtn("Open existing", async () => {
      if (!resp.gid) { window.close(); return; }
      const r = await send({ type: "jdm-open-file", gid: resp.gid });
      if (!r || !r.ok) {
        statusline.className = "statusline err";
        statusline.textContent = "Could not open the existing file.";
        fitWindow();
      }
    }),
    anywayBtn,
  ]);
  fitWindow();
}

// ------------------------------------------------------------ video confirm

function qualityParts(q) {
  if (q.audioOnly || /audio/i.test(q.label || "")) {
    return { strong: "Audio", tag: "M4A" };
  }
  const h = q.height || parseInt(q.label, 10) || 0;
  const tags = { 2160: "4K", 1440: "QHD", 1080: "Full HD", 720: "HD" };
  return { strong: h ? h + "p" : (q.label || "Video"), tag: tags[h] || "" };
}

async function showVideoConfirm(pending) {
  const p = panel();
  document.title = "Video download";
  p.appendChild(mk("p", "p-kicker", "Video download"));
  p.appendChild(mk("p", "p-sub", "Loading qualities…"));
  fitWindow();

  let resp = await send({ type: "jdm-video-formats", url: pending.url });
  if (!resp || !resp.ok) {
    await new Promise((r) => setTimeout(r, 1200));
    const retry = await send({ type: "jdm-video-formats", url: pending.url });
    if (retry && retry.ok) resp = retry;
  }
  if (!resp || !resp.ok) {
    if (resp && resp.offline) {
      showQueued("Video download", async () => {
        const r = await send({ type: "jdm-video-formats", url: pending.url });
        if (r && r.ok) { showVideoConfirm(pending); return true; }
        return false;
      });
      return;
    }
    const p2 = panel();
    p2.appendChild(mk("p", "p-kicker", "Video download"));
    p2.appendChild(mk("h2", "p-title", "No downloadable video found"));
    const statusline = mk("div", "statusline err", (resp && resp.error) || "No downloadable video found here.");
    p2.appendChild(statusline);
    const bestBtn = primaryBtn("Download best quality", async () => {
      bestBtn.disabled = true;
      const r = await send({
        type: "jdm-video-download", url: pending.url,
        formatSpec: "", height: 0, audioOnly: false, title: "",
      });
      if (r && r.ok && r.gid) showProgress(r.gid, "Video download");
      else {
        bestBtn.disabled = false;
        statusline.textContent = (r && r.error) || "Could not start the download.";
        fitWindow();
      }
    });
    actions(p2, [ghostBtn("Close", () => window.close()), bestBtn]);
    fitWindow();
    return;
  }
  renderQuality(pending, resp);
}

// #14: preselect the user's default quality (closest at or below the
// chosen height, else the lowest video quality; audio/best honoured).
function pickDefaultQuality(qualities) {
  if (!qualities.length) return -1;
  const want = prefs.defaultQuality || "1080";
  if (want === "audio") {
    const i = qualities.findIndex((q) => q.audioOnly);
    return i >= 0 ? i : 0;
  }
  const videos = qualities.map((q, i) => ({ q, i })).filter(({ q }) => !q.audioOnly);
  if (!videos.length) return 0;
  if (want === "best") {
    return videos.reduce((a, b) => ((b.q.height || 0) > (a.q.height || 0) ? b : a)).i;
  }
  const target = parseInt(want, 10) || 1080;
  const atOrBelow = videos.filter(({ q }) => (q.height || 0) <= target);
  if (atOrBelow.length) {
    return atOrBelow.reduce((a, b) => ((b.q.height || 0) > (a.q.height || 0) ? b : a)).i;
  }
  return videos.reduce((a, b) => ((b.q.height || 0) < (a.q.height || 0) ? b : a)).i;
}

function renderQuality(pending, resp) {
  const p = panel();
  const host = hostOf(pending.url);
  p.appendChild(mk("p", "p-kicker", "Video download"));
  const title = mk("h2", "p-title", resp.title || "Video download");
  title.style.fontSize = "16.5px";
  p.appendChild(title);
  p.appendChild(mk("p", "p-sub",
    [host, formatDuration(resp.duration)].filter(Boolean).join(" · ")));

  if (resp.playlistCount > 1) {
    const head = mk("div", "pick-head");
    const plBtn = mk("button", "select-all",
      `Playlist · ${resp.playlistCount} videos`);
    plBtn.type = "button";
    plBtn.addEventListener("click", () => showPlaylist(pending, resp));
    head.appendChild(plBtn);
    p.appendChild(head);
  }

  const grid = mk("div", "quality-grid");
  const qualities = resp.qualities || [];
  let selected = pickDefaultQuality(qualities);
  if (selected < 0) selected = 0;
  const chips = [];
  qualities.forEach((q, i) => {
    const parts = qualityParts(q);
    const chip = mk("button", "q-chip" + (i === selected ? " on" : ""));
    chip.type = "button";
    chip.appendChild(mk("strong", "", parts.strong));
    chip.appendChild(mk("span", "",
      [parts.tag, q.approxBytes ? formatBytes(q.approxBytes) : ""].filter(Boolean).join(" · ")));
    chip.addEventListener("click", () => {
      selected = i;
      chips.forEach((c, j) => c.classList.toggle("on", j === i));
      updateBtn();
    });
    chips.push(chip);
    grid.appendChild(chip);
  });
  p.appendChild(grid);

  const statusline = mk("div", "statusline", "");
  p.appendChild(statusline);

  let forceNext = false;
  const dlBtn = primaryBtn("Download", async () => {
    const q = qualities[selected];
    if (!q) return;
    dlBtn.disabled = true;
    statusline.className = "statusline";
    statusline.textContent = "Starting…";
    const r = await send({
      type: "jdm-video-download",
      url: pending.url,
      formatSpec: q.formatSpec || "",
      height: q.height || 0,
      audioOnly: !!q.audioOnly,
      title: resp.title || "",
      approxBytes: q.approxBytes || 0,
      force: forceNext,
    });
    if (r && r.ok && r.gid) {
      showProgress(r.gid, resp.title || "Video download");
    } else if (r && r.duplicate && prefs.duplicateBehavior === "skip") {
      showMessage("Already downloaded", "Skipped — this video is already in your downloads.");
    } else if (r && r.duplicate && prefs.duplicateBehavior === "anyway" && !forceNext) {
      forceNext = true;
      dlBtn.disabled = false;
      dlBtn.click(); // #14: retry forced, per user setting
    } else if (r && r.duplicate) {
      forceNext = true;
      dlBtn.disabled = false;
      dlBtn.textContent = "Download anyway";
      statusline.textContent = "This video is already in your download list.";
      fitWindow();
    } else {
      dlBtn.disabled = false;
      statusline.className = "statusline err";
      statusline.textContent = (r && r.error) || "Could not start the download.";
      fitWindow();
    }
  });
  function updateBtn() {
    const q = qualities[selected];
    if (q) dlBtn.textContent = "Download " + qualityParts(q).strong;
  }
  updateBtn();
  actions(p, [ghostBtn("Cancel", () => window.close()), dlBtn]);
  fitWindow();
}

// ------------------------------------------------------------ playlist

async function showPlaylist(pending, formatsResp) {
  const p = panel();
  document.title = "Playlist download";
  p.appendChild(mk("p", "p-kicker", "Playlist download"));
  p.appendChild(mk("p", "p-sub", "Loading playlist…"));
  fitWindow();
  const resp = await send({ type: "jdm-playlist", url: pending.url });
  if (!resp || !resp.ok || !(resp.entries || []).length) {
    const p2 = panel();
    p2.appendChild(mk("p", "p-kicker", "Playlist download"));
    p2.appendChild(mk("h2", "p-title", "Could not load this playlist"));
    p2.appendChild(mk("div", "statusline err", (resp && resp.error) || "Could not load this playlist."));
    actions(p2, [
      ghostBtn("Back", () => showVideoConfirm(pending)),
      primaryBtn("Close", () => window.close()),
    ]);
    fitWindow();
    return;
  }
  renderPlaylist(pending, resp);
}

function renderPlaylist(pending, resp) {
  const p = panel();
  const host = hostOf(pending.url);
  p.appendChild(mk("p", "p-kicker", "Playlist download"));
  const title = mk("h2", "p-title", resp.title || "Playlist");
  title.style.fontSize = "16.5px";
  p.appendChild(title);
  p.appendChild(mk("p", "p-sub", `${host} · ${resp.entries.length} videos`));

  const list = mk("div", "pick-list glass");
  const items = [];
  resp.entries.forEach((e, i) => {
    const item = mk("button", "pick-item");
    item.type = "button";
    item.setAttribute("aria-pressed", "true");
    const check = mk("span", "pick-check");
    check.appendChild(svgIcon("M4 12.5 9.5 18 20 6.5", "3"));
    item.appendChild(check);
    const main = mk("span", "pick-main");
    main.appendChild(mk("strong", "", e.title || e.url));
    main.appendChild(mk("span", "", "Video " + (i + 1)));
    item.appendChild(main);
    if (e.duration) item.appendChild(mk("span", "pick-dur", formatDuration(e.duration)));
    item.addEventListener("click", () => {
      const on = item.getAttribute("aria-pressed") !== "true";
      item.setAttribute("aria-pressed", String(on));
      updateBtn();
    });
    items.push({ item, url: e.url });
    list.appendChild(item);
  });
  p.appendChild(list);

  const head = mk("div", "pick-head");
  const qLabel = mk("span", "p-sub", "Quality");
  qLabel.style.margin = "0";
  head.appendChild(qLabel);
  const seg = mk("div", "mini-seg");
  seg.setAttribute("role", "group");
  seg.setAttribute("aria-label", "Playlist quality");
  const choices = [
    { label: "4K", height: 2160, audioOnly: false },
    { label: "1080p", height: 1080, audioOnly: false },
    { label: "720p", height: 720, audioOnly: false },
    { label: "Audio", height: 0, audioOnly: true },
  ];
  const prefIdx = { best: 0, "2160": 0, "1440": 0, "1080": 1, "720": 2, "480": 2, audio: 3 }[prefs.defaultQuality];
  let choice = choices[prefIdx == null ? 1 : prefIdx];
  const segBtns = choices.map((c, i) => {
    const b = mk("button", c === choice ? "on" : "", c.label);
    b.type = "button";
    b.addEventListener("click", () => {
      choice = c;
      segBtns.forEach((x, j) => x.classList.toggle("on", j === i));
    });
    seg.appendChild(b);
    return b;
  });
  head.appendChild(seg);
  p.appendChild(head);

  const statusline = mk("div", "statusline", "");
  p.appendChild(statusline);
  const dlBtn = primaryBtn("Download videos", async () => {
    const selected = items
      .filter((x) => x.item.getAttribute("aria-pressed") === "true")
      .map((x) => x.url);
    if (!selected.length) {
      statusline.className = "statusline err";
      statusline.textContent = "Select at least one video.";
      fitWindow();
      return;
    }
    dlBtn.disabled = true;
    statusline.className = "statusline";
    statusline.textContent = "Starting…";
    const r = await send({
      type: "jdm-playlist-download",
      url: pending.url,
      height: choice.height,
      audioOnly: choice.audioOnly,
      selected,
    });
    if (r && r.ok) {
      statusline.className = "statusline ok";
      statusline.textContent = `${r.started} downloads started${r.skipped ? `, ${r.skipped} skipped (already in list)` : ""}. Track them in the manager.`;
      dlBtn.textContent = "Open Manager";
      dlBtn.disabled = false;
      dlBtn.onclick = async () => {
        await send({ type: "jdm-open-manager" });
        window.close();
      };
    } else {
      dlBtn.disabled = false;
      statusline.className = "statusline err";
      statusline.textContent = (r && r.error) || "Could not start the playlist download.";
    }
    fitWindow();
  });
  function updateBtn() {
    const n = items.filter((x) => x.item.getAttribute("aria-pressed") === "true").length;
    dlBtn.textContent = `Download ${n} video${n === 1 ? "" : "s"}`;
  }
  updateBtn();
  actions(p, [ghostBtn("Cancel", () => window.close()), dlBtn]);
  fitWindow();
}

// ------------------------------------------------------------- all images

function showImagesPicker(pending) {
  const p = panel();
  document.title = "All images";
  const images = pending.images || [];
  const host = hostOf(pending.url);
  p.appendChild(mk("p", "p-kicker", "All images"));
  const title = mk("h2", "p-title", pending.title || "Page images");
  title.style.fontSize = "16.5px";
  p.appendChild(title);
  p.appendChild(mk("p", "p-sub", `${host} · ${images.length} images, full size`));

  const head = mk("div", "pick-head");
  head.style.marginTop = "12px";
  const selectAll = mk("button", "select-all", "Select all");
  selectAll.type = "button";
  const count = mk("span", "p-sub", "");
  count.style.margin = "0 0 0 auto";
  head.appendChild(selectAll);
  head.appendChild(count);
  p.appendChild(head);

  const grid = mk("div", "img-grid");
  const tiles = [];
  const sizes = new Map();
  images.forEach((u) => {
    const tile = mk("button", "img-tile");
    tile.type = "button";
    tile.setAttribute("aria-pressed", "true");
    const img = document.createElement("img");
    img.className = "thumb-img";
    img.src = u;
    img.loading = "lazy";
    img.alt = "";
    const sizeLabel = mk("span", "img-size", "");
    img.addEventListener("load", () => {
      if (img.naturalWidth) sizeLabel.textContent = img.naturalWidth + "×" + img.naturalHeight;
    });
    let thumbRetried = false;
    img.addEventListener("error", () => {
      // #7: hotlink-protected thumbs often load once the referer is
      // dropped; retry once that way before giving up on the preview.
      if (!thumbRetried) {
        thumbRetried = true;
        img.referrerPolicy = "no-referrer";
        img.src = u;
      } else {
        img.style.visibility = "hidden";
      }
    });
    tile.appendChild(img);
    const check = mk("span", "pick-check");
    check.appendChild(svgIcon("M4 12.5 9.5 18 20 6.5", "3"));
    tile.appendChild(check);
    tile.appendChild(sizeLabel);
    tile.addEventListener("click", () => {
      const on = tile.getAttribute("aria-pressed") !== "true";
      tile.setAttribute("aria-pressed", String(on));
      updateCount();
    });
    tiles.push({ tile, url: u });
    grid.appendChild(tile);
  });
  // Size probes: limited concurrency, one retry, failures just leave
  // the label to the natural-size readout (#7).
  (async () => {
    const queue = [...tiles];
    const worker = async () => {
      while (queue.length) {
        const { url: u } = queue.shift();
        for (let attempt = 0; attempt < 2; attempt++) {
          try {
            const r = await fetch(u, { method: "HEAD", referrerPolicy: attempt ? "no-referrer" : "" });
            const len = Number(r.headers.get("content-length")) || 0;
            if (len > 0) {
              sizes.set(u, len);
              const t = tiles.find((x) => x.url === u);
              const label = t && t.tile.querySelector(".img-size");
              if (label) label.textContent = formatBytes(len);
              updateCount();
              break;
            }
          } catch (_) { /* retry once */ }
        }
      }
    };
    await Promise.all([worker(), worker(), worker(), worker(), worker(), worker()]);
  })();
  p.appendChild(grid);

  const statusline = mk("div", "statusline", "");
  p.appendChild(statusline);

  const dlBtn = primaryBtn("Download images", async () => {
    const urls = tiles
      .filter((t) => t.tile.getAttribute("aria-pressed") === "true")
      .map((t) => t.url);
    if (!urls.length) {
      statusline.className = "statusline err";
      statusline.textContent = "Pick at least one image.";
      fitWindow();
      return;
    }
    dlBtn.disabled = true;
    statusline.className = "statusline";
    statusline.textContent = "Adding " + urls.length + " images...";
    const resp = await send({ type: "jdm-download-images", token, urls });
    if (resp && resp.ok) {
      statusline.className = "statusline ok";
      statusline.textContent = "Added " + resp.added + " images" +
        (resp.duplicates ? " (" + resp.duplicates + " already in list)" : "") +
        (resp.failed ? " (" + resp.failed + " could not be added)" : "") + ".";
      dlBtn.textContent = "Open Manager";
      dlBtn.disabled = false;
      dlBtn.onclick = async () => {
        await send({ type: "jdm-open-manager" });
        window.close();
      };
    } else if (resp && resp.offline) {
      dlBtn.disabled = false;
      statusline.className = "statusline err";
      statusline.textContent = "BoltDM is offline. Start BoltDM and try again.";
    } else {
      dlBtn.disabled = false;
      statusline.className = "statusline err";
      statusline.textContent = (resp && resp.error) || "Could not add the images. Is BoltDM running?";
    }
    fitWindow();
  });
  function updateCount() {
    const selected = tiles.filter((t) => t.tile.getAttribute("aria-pressed") === "true");
    let bytes = 0, known = 0;
    for (const t of selected) {
      if (sizes.has(t.url)) { bytes += sizes.get(t.url); known++; }
    }
    count.textContent = selected.length + " selected" +
      (known === selected.length && bytes > 0 ? " · " + formatBytes(bytes) : "");
    dlBtn.textContent = `Download ${selected.length} image${selected.length === 1 ? "" : "s"}`;
    selectAll.textContent = selected.length === tiles.length ? "Select none" : "Select all";
  }
  selectAll.addEventListener("click", () => {
    const allOn = tiles.every((t) => t.tile.getAttribute("aria-pressed") === "true");
    tiles.forEach((t) => t.tile.setAttribute("aria-pressed", String(!allOn)));
    updateCount();
  });
  updateCount();
  actions(p, [ghostBtn("Cancel", () => window.close()), dlBtn]);
  fitWindow();
}

// ------------------------------------------------------------------- boot

(async () => {
  const settings = await send({ type: "jdm-get-settings" }).catch(() => null);
  if (settings && settings.prefs) prefs = { ...prefs, ...settings.prefs };
  if (!token) {
    showMessage("Download", "No download request found.");
    return;
  }
  const resp = await send({ type: "jdm-get-pending", token });
  if (!resp || !resp.ok) {
    if (resp && resp.offline) {
      showQueued("Download", async () => {
        const r = await send({ type: "jdm-get-pending", token });
        if (r && r.ok) { location.reload(); return true; }
        return false;
      });
      return;
    }
    showMessage("Download", (resp && resp.error) || "This download request expired.");
    return;
  }
  const pending = resp.pending;
  if (pending.gid) {
    showProgress(pending.gid, pending.filename || "");
  } else if (pending.kind === "video") {
    showVideoConfirm(pending);
  } else if (pending.kind === "images") {
    showImagesPicker(pending);
  } else {
    showFileConfirm(pending);
  }
})();

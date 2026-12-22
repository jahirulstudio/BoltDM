// BoltDM — IDM-style download popup.
// Flow: confirmation (file info / quality list) -> progress -> complete
// with Open File / Open Folder, like IDM's download dialogs.

const params = new URLSearchParams(location.search);
const token = params.get("token") || "";

const el = (id) => document.getElementById(id);
const content = el("content");
// Follow the manager's theme choice when present, else the system.
(async () => {
  try {
    const { theme } = await chrome.storage.local.get("theme");
    if (theme === "light" || theme === "dark") document.documentElement.setAttribute("data-theme", theme);
    else if (window.matchMedia("(prefers-color-scheme: light)").matches) document.documentElement.setAttribute("data-theme", "light");
  } catch (_) {}
})();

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
  return (i === 0 ? String(n) : n.toFixed(1)) + " " + units[i];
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

function mk(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}

function button(text, primary, onClick) {
  const b = mk("button", primary ? "primary" : "", text);
  b.type = "button";
  b.addEventListener("click", onClick);
  return b;
}

function setTitle(t, sub) {
  el("title").textContent = t;
  el("subtitle").textContent = sub || "";
  document.title = t;
}

let pollTimer = null;
function stopPoll() {
  if (pollTimer) { clearInterval(pollTimer); pollTimer = null; }
}

// Fit the popup window to its content exactly. The panel fills the
// window (height:100%), so body.scrollHeight always equals the
// window height and cannot drive sizing; measure the natural
// content height from the last child's bottom edge instead.
function fitWindow() {
  measureFit();
  // Refit after the webfont swaps in and once more shortly after:
  // measuring before Instrument Sans loads leaves a scrollbar and
  // dead space on real PCs (item 29).
  if (document.fonts && document.fonts.ready) document.fonts.ready.then(measureFit).catch(() => {});
  setTimeout(measureFit, 250);
}
function measureFit() {
  requestAnimationFrame(() => {
    const panel = document.querySelector(".panel");
    if (!panel || !panel.lastElementChild) return;
    const panelRect = panel.getBoundingClientRect();
    const lastRect = panel.lastElementChild.getBoundingClientRect();
    const contentH = Math.max(panel.scrollHeight, (lastRect.bottom - panelRect.top) + 20);
    const chromeH = Math.max(0, window.outerHeight - window.innerHeight);
    const needed = Math.ceil(contentH + chromeH);
    const maxH = Math.max(280, Math.min(920, (window.screen.availHeight || 920) * 0.94));
    const height = Math.max(240, Math.min(maxH, needed));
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
  stopPoll();
  setTitle("Downloading", nameHint || "");
  content.textContent = "";

  const headrow = mk("div", "headrow");
  const pctWrap = mk("div", "");
  const kicker = mk("div", "kicker", "Connecting…");
  const pct = mk("div", "pct");
  const pctNum = mk("span", "", "—");
  const pctSign = mk("small", "", "%");
  pct.appendChild(pctNum);
  pct.appendChild(pctSign);
  pctWrap.appendChild(kicker);
  pctWrap.appendChild(pct);
  const headSpeed = mk("div", "head-speed", "");
  headrow.appendChild(pctWrap);
  headrow.appendChild(headSpeed);

  const barwrap = mk("div", "bar");
  const bar = mk("div", "bar-fill");
  bar.appendChild(mk("div", "bar-dither"));
  bar.appendChild(mk("div", "bar-shine"));
  bar.appendChild(mk("div", "bar-cap"));
  barwrap.appendChild(bar);
  barwrap.appendChild(mk("div", "bar-indet"));
  barwrap.appendChild(mk("div", "bar-flash"));

  const stats = mk("div", "stats");
  const rows = {};
  const addStat = (key, label, span) => {
    stats.appendChild(mk("div", "k", label));
    const v = mk("div", "v", key === "file" ? (nameHint || "") : "--");
    if (span) v.style.gridColumn = "span 3";
    rows[key] = v;
    stats.appendChild(v);
  };
  addStat("file", "File", true);
  addStat("downloaded", "Downloaded");
  addStat("speed", "Speed");
  addStat("eta", "Time left");
  addStat("status", "Status");

  const statusline = mk("div", "statusline", "");
  const btns = mk("div", "btns");
  const pauseBtn = button("Pause", false, async () => {
    pauseBtn.disabled = true;
    await send({ type: "jdm-action", gid, action: pauseBtn.dataset.mode || "pause" });
    pauseBtn.disabled = false;
    tick();
  });
  const cancelBtn = button("Cancel", false, async () => {
    cancelBtn.disabled = true;
    await send({ type: "jdm-action", gid, action: "remove", deleteFile: false });
    stopPoll();
    setTitle("Download cancelled", "");
    statusline.textContent = "This download was removed from the list.";
    btns.textContent = "";
    btns.appendChild(button("Close", true, () => window.close()));
  });
  btns.appendChild(pauseBtn);
  btns.appendChild(cancelBtn);

  content.appendChild(headrow);
  content.appendChild(barwrap);
  content.appendChild(stats);
  content.appendChild(statusline);
  content.appendChild(btns);
  fitWindow();

  let finished = false;
  let errorTicks = 0;
  async function tick() {
    const resp = await send({ type: "jdm-download-status", gid });
    if (resp && resp.gid && resp.gid !== gid) gid = resp.gid;
    const d = resp && resp.download;
    if (!d) {
      if (!finished) {
        statusline.textContent = "Waiting for the download to appear…";
      }
      return;
    }
    rows.file.textContent = d.name || nameHint || "";
    const total = Number(d.totalLength) || 0;
    const done = Number(d.completedLength) || 0;
    // The server's percent is the overall figure (it accounts for
    // the separate video and audio streams); done/total alone can
    // overshoot when the size estimate is off. Clamp either way.
    let p = Number(d.percent) || 0;
    if (!p && total > 0) p = (done / total) * 100;
    if (p < 0) p = 0;
    if (p > 100) p = 100;
    if (d.status === "complete") p = 100;
    pctNum.textContent = p.toFixed(1);
    bar.style.width = Math.min(100, p) + "%";
    rows.downloaded.textContent = total > 0
      ? `${formatBytes(done)} of ${formatBytes(total)}`
      : `${formatBytes(done)} downloaded`;
    // Smooth the displayed speed over the last few polls so the
    // ramp does not jump between zero and full speed.
    speedSamples.push(Number(d.downloadSpeed) || 0);
    if (speedSamples.length > 3) speedSamples.shift();
    const smoothSpeed = speedSamples.reduce((a, b) => a + b, 0) / speedSamples.length;
    rows.speed.textContent = formatSpeed(smoothSpeed);
    headSpeed.textContent = "";
    headSpeed.appendChild(mk("strong", "", formatSpeed(smoothSpeed)));
    // Speed-reactive glow + shine pace (locked preview formulas).
    const mbps = Math.max(0, Math.min(30, smoothSpeed / (1024 * 1024)));
    bar.style.setProperty("--glow", Math.max(.2, Math.min(1, .35 + (mbps - 10) / 15 * .65)).toFixed(2));
    bar.style.setProperty("--shine-dur", Math.max(2, Math.min(5.5, 5.5 - (mbps - 10) * .233)).toFixed(2) + "s");
    rows.eta.textContent = formatEta(d.etaSeconds);
    const labels = { active: "Downloading", paused: "Paused", complete: "Complete", error: "Failed", waiting: "Waiting" };
    const connecting = (d.status === "active" || d.status === "waiting") && done === 0 && d.phase !== "merging";
    barwrap.classList.toggle("is-connecting", connecting);
    barwrap.classList.toggle("is-paused", d.status === "paused");
    barwrap.classList.toggle("is-done", d.status === "complete");
    if (connecting) {
      pctNum.textContent = "—";
      kicker.textContent = "Connecting…";
      rows.status.textContent = "Connecting…";
      statusline.textContent = "Connecting to the server…";
    } else if (d.phase === "merging") {
      kicker.textContent = "Merging";
      rows.status.textContent = "Merging video and audio";
      statusline.textContent = "Download finished. Merging video and audio…";
    } else {
      kicker.textContent = labels[d.status] || d.status || "Downloading";
      rows.status.textContent = labels[d.status] || d.status;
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
      setTitle("Download complete", d.name || "");
      bar.style.width = "100%";
      barwrap.classList.add("is-done", "flash");
      setTimeout(() => barwrap.classList.remove("flash"), 700);
      pctNum.textContent = "100";
      kicker.textContent = "Complete";
      rows.speed.textContent = "0 B/s";
      headSpeed.textContent = "";
      headSpeed.appendChild(mk("strong", "", "0 B/s"));
      rows.eta.textContent = "0 sec";
      statusline.className = "statusline ok";
      statusline.textContent = "Download complete.";
      if (d.filePath) {
        rows.file.textContent = d.filePath;
        rows.file.title = d.filePath;
      }
      btns.textContent = "";
      const openWith = async (type) => {
        const resp = await send({ type, gid });
        if (!resp || !resp.ok) {
          statusline.className = "statusline err";
          statusline.textContent = "Could not open: " + ((resp && resp.error) || "BoltDM did not answer.") +
            (d.filePath ? " The file is at " + d.filePath : "");
        }
      };
      btns.appendChild(button("Open File", true, () => openWith("jdm-open-file")));
      btns.appendChild(button("Open Folder", false, () => openWith("jdm-open-folder")));
      btns.appendChild(button("Close", false, () => window.close()));
      fitWindow();
    } else if (d.status === "error" && !finished) {
      // BoltDM auto-retries some failures (flaky CDN range errors);
      // give it a few seconds to come back before showing the error.
      errorTicks += 1;
      if (errorTicks < 9) {
        statusline.textContent = "Connection problem. Retrying…";
        return;
      }
      finished = true;
      stopPoll();
      headSpeed.textContent = "";
      headSpeed.appendChild(mk("strong", "", "0 B/s"));
      rows.speed.textContent = "0 B/s";
      kicker.textContent = "Failed";
      barwrap.classList.add("is-error");
      setTitle("Download failed", d.name || "");
      statusline.className = "statusline err";
      statusline.textContent = d.errorMessage || "The download failed.";
      btns.textContent = "";
      btns.appendChild(button("Retry", true, async () => {
        finished = false;
        barwrap.classList.remove("is-error");
        statusline.className = "statusline";
        statusline.textContent = "Retrying…";
        await send({ type: "jdm-action", gid, action: "resume" });
        btns.textContent = "";
        btns.appendChild(pauseBtn);
        btns.appendChild(cancelBtn);
        pollTimer = setInterval(tick, 1000);
        tick();
      }));
      if (d.sourceUrl) {
        // Expired signed links (Gumroad, Envato...) need a fresh
        // link from the source page; take the user straight there.
        btns.appendChild(button("Open Source Page", false, () => {
          chrome.tabs.create({ url: d.sourceUrl });
        }));
        if (/403/.test(d.errorMessage || "")) {
          statusline.textContent = "This link looks expired. Open the source page to get a fresh download link.";
        }
      }
      btns.appendChild(button("Close", false, () => window.close()));
    }
  }

  tick();
  pollTimer = setInterval(tick, 1000);
}

// ------------------------------------------------------------- file confirm

function showImagesPicker(pending) {
  setTitle("Download Images", pending.url || "");
  content.textContent = "";
  const images = pending.images || [];
  content.appendChild(mk("div", "spinner", images.length + " images found. Pick the ones you want."));

  const grid = mk("div", "img-grid");
  const boxes = [];
  images.forEach((u) => {
    const cell = mk("label", "img-cell");
    const img = document.createElement("img");
    img.src = u;
    img.loading = "lazy";
    img.alt = "";
    img.addEventListener("error", () => { img.style.visibility = "hidden"; });
    const box = document.createElement("input");
    box.type = "checkbox";
    box.checked = true;
    boxes.push({ box, url: u });
    cell.appendChild(img);
    cell.appendChild(box);
    grid.appendChild(cell);
  });
  content.appendChild(grid);

  const btns = mk("div", "btns");
  const status = mk("div", "statusline");
  const allBtn = button("Select All", false, () => boxes.forEach((b) => { b.box.checked = true; }));
  const noneBtn = button("Select None", false, () => boxes.forEach((b) => { b.box.checked = false; }));
  const dlBtn = button("Download Selected", true, async () => {
    const urls = boxes.filter((b) => b.box.checked).map((b) => b.url);
    if (!urls.length) { status.textContent = "Pick at least one image."; return; }
    dlBtn.disabled = true;
    status.textContent = "Adding " + urls.length + " images...";
    const resp = await send({ type: "jdm-download-images", token, urls });
    if (resp && resp.ok) {
      status.className = "statusline ok";
      status.textContent = "Added " + resp.added + " images" + (resp.duplicates ? " (" + resp.duplicates + " already in list)" : "") + ".";
      btns.appendChild(button("Open Manager", true, () => send({ type: "jdm-open-manager" })));
      btns.appendChild(button("Close", false, () => window.close()));
    } else {
      dlBtn.disabled = false;
      status.className = "statusline err";
      status.textContent = (resp && resp.error) || "Could not add the images. Is BoltDM running?";
    }
  });
  btns.appendChild(allBtn);
  btns.appendChild(noneBtn);
  btns.appendChild(button("Cancel", false, () => window.close()));
  btns.appendChild(dlBtn);
  content.appendChild(btns);
  content.appendChild(status);
  fitWindow();
}

async function showFileConfirm(pending) {
  setTitle("Download File Info", pending.url);
  content.textContent = "";
  content.appendChild(mk("div", "spinner", "Getting file info…"));

  const probe = await send({ type: "jdm-probe", token });
  content.textContent = "";

  const nameLabel = mk("label", "", "File name");
  const nameInput = document.createElement("input");
  nameInput.type = "text";
  nameInput.value = (probe && probe.filename) || pending.filename || "download";
  content.appendChild(nameLabel);
  content.appendChild(nameInput);

  const info = mk("div", "info");
  const addRow = (k, v, span) => {
    const key = mk("div", "k", k);
    const val = mk("div", "v", v);
    if (span) {
      // Full-width rows start at column 1 so the value never wraps
      // onto its own line away from its label.
      key.style.gridColumn = "1";
      val.style.gridColumn = "2 / span 3";
    }
    info.appendChild(key);
    info.appendChild(val);
  };
  let host = "";
  try { host = new URL(pending.url).host; } catch (_) {}
  if (host) addRow("From", host, true);
  // Chrome often already knows the size/type; the server probe is
  // only a fallback because many CDNs refuse probe requests.
  const size = (probe && probe.size > 0) ? probe.size : (pending.knownSize || 0);
  addRow("Size", size > 0 ? formatBytes(size) : "Unknown");
  const ctype = (probe && probe.contentType) || pending.knownMime || "";
  if (ctype) addRow("Type", ctype.split(";")[0]);
  if (probe && probe.resumable) addRow("Resume", "Yes");
  addRow("Save to", (probe && probe.downloadDir) || "Downloads folder", true);
  content.appendChild(info);

  // Programs deserve a second look before they land on the PC.
  const execRe = /\.(exe|msi|bat|cmd|scr|com|ps1|vbs|js|jar|hta|apk)$/i;
  if (execRe.test(nameInput.value || "")) {
    const warn = mk("div", "warn",
      "This is a program file. Only download it if you trust " + (host || "this site") + ".");
    content.appendChild(warn);
  }

  const checkrow = mk("div", "checkrow");
  const skipBox = document.createElement("input");
  skipBox.type = "checkbox";
  skipBox.id = "skipConfirm";
  const skipLabel = mk("label", "", "Start downloads without asking");
  skipLabel.htmlFor = "skipConfirm";
  skipLabel.style.margin = "0";
  checkrow.appendChild(skipBox);
  checkrow.appendChild(skipLabel);
  content.appendChild(checkrow);

  const statusline = mk("div", "statusline", "");
  const btns = mk("div", "btns");
  const startBtn = button("Start Download", true, async () => {
    startBtn.disabled = true;
    statusline.textContent = "Starting…";
    if (skipBox.checked) await send({ type: "jdm-set-settings", skipConfirm: true });
    const resp = await send({ type: "jdm-start-file", token, filename: nameInput.value.trim() });
    if (resp && resp.ok && resp.gid) {
      showProgress(resp.gid, nameInput.value.trim());
    } else if (resp && resp.duplicate) {
      statusline.className = "statusline";
      statusline.textContent = `Already in your download list (${resp.name || "download"}).`;
      startBtn.disabled = false;
      startBtn.textContent = "Download anyway";
      startBtn.onclick = async () => {
        startBtn.disabled = true;
        statusline.textContent = "Starting…";
        const r2 = await send({ type: "jdm-start-file", token, filename: nameInput.value.trim(), force: true });
        if (r2 && r2.ok && r2.gid) showProgress(r2.gid, nameInput.value.trim());
        else {
          startBtn.disabled = false;
          statusline.className = "statusline err";
          statusline.textContent = (r2 && r2.error) || "Could not start the download.";
        }
      };
    } else {
      startBtn.disabled = false;
      statusline.className = "statusline err";
      statusline.textContent = (resp && resp.error) || "Could not start the download.";
    }
  });
  const cancelBtn = button("Cancel", false, async () => {
    await send({ type: "jdm-cancel-pending", token });
    window.close();
  });
  btns.appendChild(startBtn);
  btns.appendChild(cancelBtn);
  content.appendChild(statusline);
  content.appendChild(btns);
  fitWindow();
  nameInput.focus();
  nameInput.select();
}

// ------------------------------------------------------------ video confirm

async function showVideoConfirm(pending) {
  setTitle("Download Video", pending.url);
  content.textContent = "";
  content.appendChild(mk("div", "spinner", "Loading qualities…"));

  let resp = await send({ type: "jdm-video-formats", url: pending.url });
  if (!resp || !resp.ok) {
    // One retry: an idle tab's first extraction can fail while the
    // engine warms up; the second attempt usually lands.
    await new Promise((r) => setTimeout(r, 1200));
    const retry = await send({ type: "jdm-video-formats", url: pending.url });
    if (retry && retry.ok) resp = retry;
  }
  content.textContent = "";

  if (!resp || !resp.ok) {
    const statusline = mk("div", "statusline err", (resp && resp.error) || "No downloadable video found here.");
    content.appendChild(statusline);
    if (!(resp && resp.offline)) {
      const btns = mk("div", "btns");
      btns.appendChild(button("Download best quality", true, async (ev) => {
        ev.target.disabled = true;
        const r = await send({
          type: "jdm-video-download", url: pending.url,
          formatSpec: "", height: 0, audioOnly: false, title: "",
        });
        if (r && r.ok && r.gid) showProgress(r.gid, "Video download");
        else {
          ev.target.disabled = false;
          statusline.textContent = (r && r.error) || "Could not start the download.";
        }
      }));
      btns.appendChild(button("Close", false, () => window.close()));
      content.appendChild(btns);
    } else {
      const btns = mk("div", "btns");
      btns.appendChild(button("Close", true, () => window.close()));
      content.appendChild(btns);
    }
    return;
  }

  if (resp.title) setTitle(resp.title, pending.url);


  if (resp.playlistCount > 1) {
    const plBtns = mk("div", "btns");
    plBtns.style.justifyContent = "flex-start";
    plBtns.appendChild(button(`Download playlist (${resp.playlistCount} videos)`, false, () => {
      showPlaylist(pending, resp);
    }));
    content.appendChild(plBtns);
  }

  content.appendChild(mk("label", "", "Choose quality"));
  const statusline = mk("div", "statusline", "");
  const qgrid = mk("div", "qgrid");
  content.appendChild(qgrid);

  const startVideo = async (q, force, btn) => {
    const r = await send({
      type: "jdm-video-download",
      url: pending.url,
      formatSpec: q.formatSpec || "",
      height: q.height || 0,
      audioOnly: !!q.audioOnly,
      title: resp.title || "",
      approxBytes: q.approxBytes || 0,
      force: !!force,
    });
    if (r && r.ok && r.gid) {
      showProgress(r.gid, resp.title || "Video download");
    } else if (r && r.duplicate) {
      statusline.className = "statusline";
      statusline.textContent = "This video is already in your download list. Click the quality again to download anyway.";
      btn.dataset.force = "1";
      btn.disabled = false;
    } else {
      btn.disabled = false;
      statusline.className = "statusline err";
      statusline.textContent = (r && r.error) || "Could not start the download.";
    }
  };

  for (const q of resp.qualities || []) {
    const b = mk("button", "quality");
    b.type = "button";
    b.appendChild(mk("span", "", q.label));
    b.appendChild(mk("span", "size", q.approxBytes ? formatBytes(q.approxBytes) : ""));
    b.addEventListener("click", async () => {
      b.disabled = true;
      statusline.className = "statusline";
      statusline.textContent = "Starting…";
      await startVideo(q, b.dataset.force === "1", b);
    });
    qgrid.appendChild(b);
  }
  content.appendChild(statusline);
  const btns = mk("div", "btns");
  btns.appendChild(button("Cancel", false, () => window.close()));
  content.appendChild(btns);
  fitWindow();
}

// ------------------------------------------------------------ playlist

async function showPlaylist(pending, formatsResp) {
  setTitle("Download Playlist", pending.url);
  content.textContent = "";
  content.appendChild(mk("div", "spinner", "Loading playlist…"));
  const resp = await send({ type: "jdm-playlist", url: pending.url });
  content.textContent = "";
  if (!resp || !resp.ok || !(resp.entries || []).length) {
    content.appendChild(mk("div", "statusline err", (resp && resp.error) || "Could not load this playlist."));
    const btns = mk("div", "btns");
    btns.appendChild(button("Back", true, () => showVideoConfirm(pending)));
    btns.appendChild(button("Close", false, () => window.close()));
    content.appendChild(btns);
    fitWindow();
    return;
  }
  if (resp.title) setTitle(resp.title, pending.url);
  content.appendChild(mk("label", "", `${resp.entries.length} videos — choose quality, then Download`));

  const qrow = mk("div", "checkrow");
  qrow.style.alignItems = "center";
  const qLabel = mk("label", "", "Quality");
  qLabel.style.margin = "0";
  const qSelect = document.createElement("select");
  for (const [label, height, audioOnly] of [
    ["Best quality", 0, false],
    ["1080p", 1080, false],
    ["720p", 720, false],
    ["480p", 480, false],
    ["360p", 360, false],
    ["Audio (M4A)", 0, true],
  ]) {
    const opt = document.createElement("option");
    opt.value = JSON.stringify({ height, audioOnly });
    opt.textContent = label;
    qSelect.appendChild(opt);
  }
  qrow.appendChild(qLabel);
  qrow.appendChild(qSelect);
  content.appendChild(qrow);

  const list = mk("div", "pl-list");
  const boxes = [];
  resp.entries.forEach((e, i) => {
    const row = mk("label", "pl-row");
    const box = document.createElement("input");
    box.type = "checkbox";
    box.checked = true;
    box.value = e.url;
    boxes.push(box);
    row.appendChild(box);
    row.appendChild(mk("span", "", `${i + 1}. ${e.title || e.url}`));
    list.appendChild(row);
  });
  content.appendChild(list);

  const statusline = mk("div", "statusline", "");
  const btns = mk("div", "btns");
  const dlBtn = button("Download selected", true, async () => {
    const selected = boxes.filter((b) => b.checked).map((b) => b.value);
    if (!selected.length) {
      statusline.className = "statusline err";
      statusline.textContent = "Select at least one video.";
      return;
    }
    dlBtn.disabled = true;
    statusline.className = "statusline";
    statusline.textContent = "Starting…";
    const choice = JSON.parse(qSelect.value);
    const r = await send({
      type: "jdm-playlist-download",
      url: pending.url,
      height: choice.height,
      audioOnly: choice.audioOnly,
      selected,
    });
    if (r && r.ok) {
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
  });
  btns.appendChild(dlBtn);
  btns.appendChild(button("Back", false, () => showVideoConfirm(pending)));
  btns.appendChild(button("Close", false, () => window.close()));
  content.appendChild(statusline);
  content.appendChild(btns);
  fitWindow();
}

// ------------------------------------------------------------------- boot

(async () => {
  if (!token) {
    setTitle("Download", "");
    content.appendChild(mk("div", "statusline err", "No download request found."));
    return;
  }
  const resp = await send({ type: "jdm-get-pending", token });
  if (!resp || !resp.ok) {
    setTitle("Download", "");
    content.appendChild(mk("div", "statusline err", (resp && resp.error) || "This download request expired."));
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

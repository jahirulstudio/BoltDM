// BoltDM — video grabber content script (extension v0.5.0).
// Adds an IDM-style "Download" button beside videos. Clicking it opens
// the IDM-style download popup (quality list, then progress, then
// Open File / Open Folder on completion).
//
// #12 social (Facebook/Instagram/Threads/X/TikTok): feeds are SPAs that
// recycle <video> nodes and bury them under overlay layers, so on those
// hosts the button is a fixed-position overlay tracking the video rect
// (always on top, repositioned on scroll/resize), the click resolves
// the video's permalink from surrounding anchors (a feed URL is not a
// downloadable video), and a ticker re-attaches buttons the SPA removed.
// #18 clipboard: optional, off by default — when enabled in the toolbar
// popup, copying a URL shows a small "Download with BoltDM?" prompt.
// This uses the copy event's selection only; no clipboard-read
// permission is requested and nothing is read without a copy action.

(() => {
  if (window.__jdmVideoGrabber) return;
  window.__jdmVideoGrabber = true;

  const DIRECT_EXT = /\.(mp4|webm|mkv|mov|m4v|mp3|m4a|ogg|wav)(\?|#|$)/i;
  const SOCIAL_HOST = /(^|\.)(facebook\.com|instagram\.com|threads\.net|threads\.com|x\.com|twitter\.com|tiktok\.com)$/i;
  const PERMALINK_RE = /\/(videos?|reel|reels|watch|p|status|photo|share\/v|groups\/[^/]+\/permalink)\b|[?&](v|video_id)=/i;

  function send(msg) {
    return new Promise((resolve) => {
      try {
        chrome.runtime.sendMessage(msg, (resp) => {
          if (chrome.runtime.lastError) resolve({ ok: false, error: chrome.runtime.lastError.message });
          else resolve(resp || { ok: false, error: "No response from BoltDM." });
        });
      } catch (e) {
        resolve({ ok: false, error: String(e) });
      }
    });
  }

  function isYouTube() {
    return /(^|\.)youtube\.com$/.test(location.hostname) || location.hostname === "youtu.be";
  }
  function isSocial() {
    return SOCIAL_HOST.test(location.hostname);
  }

  // ---- "Download all images" collector -------------------------------
  // Largest srcset candidate; parser tolerates commas inside URLs and
  // x-descriptors, and skips data:/blob: URIs the app cannot fetch (#7).
  function largestFromSrcset(srcset) {
    if (!srcset || /^\s*data:/i.test(srcset)) return "";
    let best = "", bestScore = 0;
    for (const part of srcset.split(/,\s+(?=\S+\s+\d)/)) {
      const bits = part.trim().split(/\s+/);
      const cand = bits[0];
      const desc = bits[1] || "";
      let score = 0;
      if (desc.endsWith("w")) score = parseInt(desc, 10) || 0;
      else if (desc.endsWith("x")) score = (parseFloat(desc) || 0) * 1000;
      if (cand && score >= bestScore) { bestScore = score; best = cand; }
    }
    return best;
  }

  chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
    if (!msg || msg.type !== "jdm-collect-images") return;
    (async () => {
      const seen = new Set();
      const images = [];
      const push = (u) => {
        if (!u) return;
        let href;
        try { href = new URL(u, location.href).href; } catch (_) { return; }
        if (!/^https?:/i.test(href) || seen.has(href)) return;
        seen.add(href);
        images.push(href);
      };
      for (const img of document.images) {
        const w = img.naturalWidth || img.width || 0;
        const h = img.naturalHeight || img.height || 0;
        if (w > 0 && (w < 100 || h < 100)) continue;
        const lazy = img.getAttribute("data-src") || img.getAttribute("data-lazy-src") ||
          img.getAttribute("data-original") || "";
        let best = lazy || img.currentSrc || img.src || "";
        if (!lazy) {
          const pic = img.closest("picture");
          const fromPicture = pic
            ? [...pic.querySelectorAll("source")].map((s) => largestFromSrcset(s.srcset)).filter(Boolean)[0] || ""
            : "";
          best = fromPicture || largestFromSrcset(img.srcset) || best;
        }
        push(best);
        if (images.length >= 200) break;
      }
      for (const video of document.querySelectorAll("video[poster]")) {
        push(video.poster);
        if (images.length >= 200) break;
      }
      sendResponse({ images });
    })();
    return true; // async response
  });

  // ---- video button ---------------------------------------------------
  function pageUrl() { return location.href; }

  function directSrc(video) {
    const src = video.currentSrc || video.src || "";
    return /^https?:\/\//i.test(src) ? src : "";
  }

  // Social feeds: the page URL is the feed, not the video. Walk up from
  // the <video> looking for a permalink anchor (FB /reel/…, IG /p/…).
  function permalinkFor(video) {
    let node = video;
    for (let depth = 0; node && depth < 9; depth++) {
      if (node.querySelectorAll) {
        for (const a of node.querySelectorAll("a[href]")) {
          const href = a.href || "";
          if (href && PERMALINK_RE.test(href) && !/\/profile|photo\.php/i.test(href)) {
            return href.split("#")[0];
          }
        }
      }
      node = node.parentElement;
    }
    // On a permalink page itself the page URL is the video.
    return PERMALINK_RE.test(location.pathname + location.search) ? pageUrl() : "";
  }

  function makeEl(tag, style, text) {
    const el = document.createElement(tag);
    if (style) el.style.cssText = style;
    if (text != null) el.textContent = text;
    return el;
  }

  const attached = new Map(); // video -> {wrap, btn, fixed}
  if (!window.__jdmPrefetched) window.__jdmPrefetched = new Set();

  function prefetch(url) {
    if (!url || window.__jdmPrefetched.has(url)) return;
    window.__jdmPrefetched.add(url);
    send({ type: "jdm-prefetch-formats", url }).catch(() => {});
  }

  function positionFixed(video, wrap) {
    const r = video.getBoundingClientRect();
    const visible = r.width >= 160 && r.height >= 90 &&
      r.bottom > 0 && r.right > 0 &&
      r.top < window.innerHeight && r.left < window.innerWidth;
    wrap.style.display = visible ? "" : "none";
    if (!visible) return;
    // Beside the video: top-right corner, just inside the frame.
    wrap.style.top = Math.max(8, r.top + 10) + "px";
    wrap.style.left = Math.max(8, r.right - wrap.offsetWidth - 10) + "px";
  }

  function attach(video) {
    // Dedupe: SPA feeds stack duplicate <video> nodes at the same rect;
    // only one Download button per visible video area.
    const vr = video.getBoundingClientRect();
    for (const [other, rec] of attached) {
      if (other === video || !rec.wrap.isConnected) continue;
      const or = other.getBoundingClientRect();
      if (Math.abs(or.left - vr.left) < 24 && Math.abs(or.top - vr.top) < 24 &&
          Math.abs(or.width - vr.width) < 40) return;
    }
    if (attached.has(video)) {
      const rec = attached.get(video);
      if (rec.wrap.isConnected) return;
      attached.delete(video); // SPA removed it: re-attach below
    }
    const yt = isYouTube();
    const social = isSocial();
    const r = video.getBoundingClientRect();
    const minW = social ? 160 : 240;
    const minH = social ? 90 : 135;
    if (!yt && (r.width < minW || r.height < minH)) return;

    let container = null;
    if (yt) container = document.getElementById("movie_player") || video.parentElement;
    else if (!social) container = video.parentElement;
    if (!social && !container) return;
    if (container) {
      const cs = getComputedStyle(container);
      if (cs.position === "static") container.style.position = "relative";
    }

    // Always fixed on body: page stacking contexts (Pinterest Save
    // button etc.) can trap an in-container button below page UI
    // no matter its z-index.
    const wrap = makeEl("div",
      "position:fixed;top:10px;left:10px;" +
      "z-index:2147483647;pointer-events:auto;font-family:'Instrument Sans',-apple-system,'Segoe UI',Arial,sans-serif;");
    wrap.dataset.jdmWrap = "1";

    const btn = makeEl("button",
      "background:rgba(10,132,255,.88);color:#fff;border:1px solid rgba(255,255,255,.35);border-radius:999px;padding:8px 16px;font-size:13px;font-weight:600;cursor:pointer;box-shadow:inset 0 1px 0 rgba(255,255,255,.5),0 6px 20px rgba(0,0,0,.4);display:flex;align-items:center;gap:6px;backdrop-filter:blur(16px) saturate(180%);-webkit-backdrop-filter:blur(16px) saturate(180%);pointer-events:auto;",
      "Download");
    btn.type = "button";
    btn.title = "Download this video with BoltDM";
    btn.insertBefore(makeEl("span", "font-size:12px;", "▼"), btn.firstChild);

    let busy = false;
    btn.addEventListener("click", async (ev) => {
      ev.stopPropagation();
      ev.preventDefault();
      if (busy) return;
      busy = true;
      const label = btn.lastChild;
      const setLabel = (t) => { if (label) label.textContent = t; };
      setLabel("Opening…");
      try {
        const src = directSrc(video);
        const link = social ? permalinkFor(video) : pageUrl();
        let resp;
        if (!yt && src && DIRECT_EXT.test(src)) {
          resp = await send({ type: "jdm-open-file-popup", url: src, referer: link || pageUrl() });
        } else if (link) {
          resp = await send({ type: "jdm-open-video-popup", url: link, referer: pageUrl() });
        } else if (src) {
          resp = await send({ type: "jdm-open-file-popup", url: src, referer: pageUrl() });
        } else {
          setLabel("Open video first");
          setTimeout(() => setLabel("Download"), 2500);
          return;
        }
        if (resp && resp.ok) setLabel("Download");
        else if (resp && resp.offline) {
          setLabel(resp.queueOffered ? "BoltDM offline" : "DM offline");
          setTimeout(() => setLabel("Download"), 2500);
        } else {
          setLabel("Try again");
          setTimeout(() => setLabel("Download"), 2500);
        }
      } finally {
        busy = false;
        if (label && label.textContent === "Opening…") setLabel("Download");
      }
    });

    wrap.appendChild(btn);
    document.body.appendChild(wrap);
    attached.set(video, { wrap, btn, fixed: true });
    positionFixed(video, wrap);

    // Warm the quality list only where the URL is a real video page
    // (never for every feed item — that would spam the app).
    if (yt) prefetch(pageUrl());
    else if (social) { const link = permalinkFor(video); if (link && link === pageUrl()) prefetch(link); }
  }

  function scan() {
    // Remove orphan wraps left by SPA re-renders (double button source).
    const known = new Set([...attached.values()].map((r) => r.wrap));
    document.querySelectorAll("[data-jdm-wrap]").forEach((w) => {
      if (!known.has(w)) w.remove();
    });
    document.querySelectorAll("video").forEach(attach);
  }

  // One ticker: re-attach SPA-removed buttons, track fixed overlays,
  // drop dead videos, follow SPA URL changes for prefetch.
  let lastUrl = pageUrl();
  function tick() {
    for (const [video, rec] of [...attached]) {
      if (!document.contains(video)) {
        rec.wrap.remove();
        attached.delete(video);
      } else if (rec.fixed) {
        positionFixed(video, rec.wrap);
      }
    }
    scan();
    const now = pageUrl();
    if (now !== lastUrl) {
      lastUrl = now;
      if (isYouTube()) prefetch(now);
    }
  }

  scan();
  setInterval(tick, 1500);
  window.addEventListener("scroll", () => {
    for (const [video, rec] of attached) if (rec.fixed) positionFixed(video, rec.wrap);
  }, { passive: true, capture: true });
  window.addEventListener("resize", tick, { passive: true });
  window.addEventListener("popstate", () => setTimeout(tick, 400));

  let scanQueued = false;
  const observer = new MutationObserver(() => {
    if (scanQueued) return;
    scanQueued = true;
    setTimeout(() => { scanQueued = false; tick(); }, 500);
  });
  observer.observe(document.documentElement, { childList: true, subtree: true });
  document.addEventListener("yt-navigate-finish", () => setTimeout(tick, 800));

  // A tab left idle can lose the button (player rebuilt) and the app's
  // quality cache expires. On return, re-attach and re-warm.
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState !== "visible") return;
    tick();
    if (isYouTube() && document.querySelector("video")) {
      window.__jdmPrefetched.delete(pageUrl());
      prefetch(pageUrl());
    }
  });

  // ---- #18 clipboard copy prompt (opt-in) ----------------------------
  let clipboardPromptOn = false;
  try {
    chrome.storage.local.get("clipboardPrompt").then(({ clipboardPrompt }) => {
      clipboardPromptOn = clipboardPrompt === true;
    }).catch(() => {});
    chrome.storage.onChanged.addListener((changes, area) => {
      if (area === "local" && changes.clipboardPrompt) {
        clipboardPromptOn = changes.clipboardPrompt.newValue === true;
      }
    });
  } catch (_) {}

  let copyChip = null;
  let copyChipTimer = null;
  function hideCopyChip() {
    if (copyChip) copyChip.remove();
    copyChip = null;
    if (copyChipTimer) clearTimeout(copyChipTimer);
  }
  document.addEventListener("copy", () => {
    if (!clipboardPromptOn) return;
    const text = String(window.getSelection ? window.getSelection() : "").trim();
    const match = text.match(/https?:\/\/[^\s"'<>]+/i);
    if (!match) return;
    let url;
    try { url = new URL(match[0]).href; } catch (_) { return; }
    hideCopyChip();
    copyChip = makeEl("div",
      "position:fixed;right:16px;bottom:16px;z-index:2147483647;display:flex;gap:8px;align-items:center;background:rgba(16,22,35,.92);color:#fff;border:1px solid rgba(255,255,255,.22);border-radius:999px;padding:8px 8px 8px 16px;font-family:'Instrument Sans',-apple-system,'Segoe UI',Arial,sans-serif;font-size:13px;font-weight:600;box-shadow:0 12px 32px rgba(0,0,0,.45);backdrop-filter:blur(18px) saturate(180%);-webkit-backdrop-filter:blur(18px) saturate(180%);");
    copyChip.appendChild(makeEl("span", "", "Download with BoltDM?"));
    const go = makeEl("button",
      "background:#0a84ff;color:#fff;border:0;border-radius:999px;padding:7px 14px;font:inherit;font-weight:650;cursor:pointer;",
      "Download");
    go.type = "button";
    go.addEventListener("click", async () => {
      go.textContent = "Opening…";
      const isVideoPage = isYouTube() || SOCIAL_HOST.test(new URL(url).hostname) ||
        /\/(watch|reel|reels|videos?|p)\b/i.test(new URL(url).pathname);
      const resp = DIRECT_EXT.test(url) || !isVideoPage
        ? await send({ type: "jdm-open-file-popup", url, referer: pageUrl() })
        : await send({ type: "jdm-open-video-popup", url, referer: pageUrl() });
      go.textContent = resp && resp.ok ? "Started" : (resp && resp.offline ? "BoltDM offline" : "Try again");
      setTimeout(hideCopyChip, 1600);
    });
    const dismiss = makeEl("button",
      "background:rgba(255,255,255,.14);color:#fff;border:0;border-radius:50%;width:30px;height:30px;font:inherit;cursor:pointer;",
      "×");
    dismiss.type = "button";
    dismiss.title = "Dismiss";
    dismiss.addEventListener("click", hideCopyChip);
    copyChip.appendChild(go);
    copyChip.appendChild(dismiss);
    document.body.appendChild(copyChip);
    copyChipTimer = setTimeout(hideCopyChip, 7000);
  });
})();

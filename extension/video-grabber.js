// BoltDM — video grabber content script.
// Adds an IDM-style "Download" button at the top-right of videos.
// Clicking it opens the IDM-style download popup (quality list, then
// progress, then Open File / Open Folder on completion).

(() => {
  if (window.__jdmVideoGrabber) return;
  window.__jdmVideoGrabber = true;

  const DIRECT_EXT = /\.(mp4|webm|mkv|mov|m4v|mp3|m4a|ogg|wav)(\?|#|$)/i;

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

  // "Download all images": collect real content images from the
  // page (skip tiny icons/trackers), largest srcset candidate.
  // Behance is excluded by the background script before this runs
  // (Behance image support was removed).
  chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
    if (!msg || msg.type !== "jdm-collect-images") return;
    (async () => {
      const seen = new Set();
      const images = [];
      const push = (u) => {
        if (!u || seen.has(u)) return;
        if (!/^https?:/i.test(u)) return;
        seen.add(u);
        images.push(u);
      };
      const largestFromSrcset = (srcset) => {
        let best = "", bestW = 0;
        for (const part of (srcset || "").split(",")) {
          const bits = part.trim().split(/\s+/);
          const cand = bits[0];
          const desc = bits[1] || "";
          const cw = desc.endsWith("w") ? parseInt(desc, 10) : 0;
          if (cand && cw > bestW) { bestW = cw; best = cand; }
        }
        return best;
      };
      for (const img of document.images) {
        const w = img.naturalWidth || img.width || 0;
        const h = img.naturalHeight || img.height || 0;
        if (w > 0 && (w < 100 || h < 100)) continue;
        const lazy = img.getAttribute("data-src") || img.getAttribute("data-lazy-src") ||
          img.getAttribute("data-original") || "";
        let best = lazy || img.currentSrc || img.src || "";
        if (!lazy) {
          const fromPicture = img.closest("picture") ? largestFromSrcset((img.closest("picture").querySelector("source") || {}).srcset) : "";
          const fromImg = largestFromSrcset(img.srcset);
          best = fromPicture || fromImg || best;
        }
        try { push(new URL(best, location.href).href); } catch (_) {}
        if (images.length >= 200) break;
      }
      sendResponse({ images });
    })();
    return true; // async response
  });

  function pageUrl() {
    return location.href;
  }

  function isYouTube() {
    return /(^|\.)youtube\.com$/.test(location.hostname) || location.hostname === "youtu.be";
  }

  function directSrc(video) {
    const src = video.currentSrc || video.src || "";
    return /^https?:\/\//i.test(src) ? src : "";
  }

  function makeEl(tag, style, text) {
    const el = document.createElement(tag);
    if (style) el.style.cssText = style;
    if (text != null) el.textContent = text;
    return el;
  }

  function attach(video) {
    if (video.dataset.jdmAttached) return;

    const isYT = isYouTube();
    let container = null;
    if (isYT) {
      container = document.getElementById("movie_player") || video.parentElement;
    } else {
      const r = video.getBoundingClientRect();
      if (r.width < 280 || r.height < 150) return;
      container = video.parentElement;
    }
    if (!container) return;
    video.dataset.jdmAttached = "1";

    const cs = getComputedStyle(container);
    if (cs.position === "static") container.style.position = "relative";

    const wrap = makeEl("div",
      "position:absolute;top:12px;right:12px;z-index:2147483000;font-family:'Instrument Sans',-apple-system,'Segoe UI',Arial,sans-serif;");
    wrap.dataset.jdmWrap = "1";

    const btn = makeEl("button",
      "background:rgba(10,132,255,.82);color:#fff;border:1px solid rgba(255,255,255,.35);border-radius:999px;padding:8px 16px;font-size:13px;font-weight:600;cursor:pointer;box-shadow:inset 0 1px 0 rgba(255,255,255,.5),0 6px 20px rgba(0,0,0,.4);display:flex;align-items:center;gap:6px;backdrop-filter:blur(16px) saturate(180%);-webkit-backdrop-filter:blur(16px) saturate(180%);",
      "Download");
    btn.type = "button";
    btn.title = "Download this video with BoltDM";

    const arrow = makeEl("span", "font-size:12px;", "▼");
    btn.insertBefore(arrow, btn.firstChild);

    let busy = false;
    btn.addEventListener("click", async (ev) => {
      ev.stopPropagation();
      ev.preventDefault();
      if (busy) return;
      busy = true;
      const oldText = btn.textContent;
      btn.textContent = "Opening…";
      try {
        const src = directSrc(video);
        let resp;
        if (!isYT && src && DIRECT_EXT.test(src)) {
          resp = await send({ type: "jdm-open-file-popup", url: src, referer: pageUrl() });
        } else {
          resp = await send({ type: "jdm-open-video-popup", url: pageUrl(), referer: pageUrl() });
        }
        if (resp && resp.ok) {
          btn.textContent = "Download";
        } else if (resp && resp.offline) {
          btn.textContent = resp.queued ? "Queued" : "DM offline";
          setTimeout(() => (btn.textContent = "Download"), 2500);
        } else {
          btn.textContent = "Try again";
          setTimeout(() => (btn.textContent = "Download"), 2500);
        }
      } finally {
        busy = false;
        if (btn.textContent === "Opening…") btn.textContent = oldText;
      }
    });

    wrap.appendChild(btn);
    container.appendChild(wrap);

    // Prefetch the quality list in the background so clicking Download
    // feels instant, IDM-style.
    const prefetchUrl = pageUrl();
    if (!window.__jdmPrefetched) window.__jdmPrefetched = new Set();
    if (!window.__jdmPrefetched.has(prefetchUrl)) {
      window.__jdmPrefetched.add(prefetchUrl);
      send({ type: "jdm-prefetch-formats", url: prefetchUrl }).catch(() => {});
    }

    const cleanupTimer = setInterval(() => {
      if (!document.contains(video)) {
        wrap.remove();
        clearInterval(cleanupTimer);
      }
    }, 3000);

    // SPA navigation (YouTube especially) reuses the same <video>
    // element for the next video, so attach() never runs again.
    // Watch the URL and prefetch the new video's qualities so the
    // list stays instant after in-page navigation.
    let lastUrl = pageUrl();
    const urlTimer = setInterval(() => {
      if (!document.contains(video)) {
        clearInterval(urlTimer);
        return;
      }
      const now = pageUrl();
      if (now !== lastUrl) {
        lastUrl = now;
        if (!window.__jdmPrefetched.has(now)) {
          window.__jdmPrefetched.add(now);
          send({ type: "jdm-prefetch-formats", url: now }).catch(() => {});
        }
      }
    }, 1000);
  }

  function scan() {
    document.querySelectorAll("video").forEach(attach);
  }

  scan();
  setInterval(scan, 2000);

  let scanQueued = false;
  const observer = new MutationObserver(() => {
    if (scanQueued) return;
    scanQueued = true;
    setTimeout(() => {
      scanQueued = false;
      scan();
    }, 600);
  });
  observer.observe(document.documentElement, { childList: true, subtree: true });

  document.addEventListener("yt-navigate-finish", () => setTimeout(scan, 800));

  // A tab left idle can lose the button (YouTube rebuilds the player)
  // and the app's 15-minute quality cache expires. On return, verify
  // the button is still attached and warm the quality list again so
  // the first click works without a page reload.
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState !== "visible") return;
    document.querySelectorAll("video").forEach((video) => {
      if (video.dataset.jdmAttached) {
        const wrap = video.parentElement && video.parentElement.querySelector("[data-jdm-wrap]");
        const playerWrap = document.querySelector("[data-jdm-wrap]");
        if (!wrap && !playerWrap) delete video.dataset.jdmAttached;
      }
    });
    scan();
    if (!document.querySelector("video")) return; // nothing to warm on non-video pages
    const url = pageUrl();
    if (window.__jdmPrefetched) window.__jdmPrefetched.delete(url);
    send({ type: "jdm-prefetch-formats", url }).catch(() => {});
    if (window.__jdmPrefetched) window.__jdmPrefetched.add(url);
  });
})();

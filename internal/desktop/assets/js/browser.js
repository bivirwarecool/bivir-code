"use strict";

/* ==========================================================================
   Built-in browser (workspace preview)
   ========================================================================== */

const BROWSER_BLANK = "data:text/html;charset=utf-8,%3C!doctype%20html%3E%3Chtml%3E%3Cbody%20style%3D%22margin%3A0%3Bbackground%3A%23fff%22%3E%3C%2Fbody%3E%3C%2Fhtml%3E";

const BrowserUI = {
  open: false,
  full: false,
  baseUrl: "",
  url: "",
  history: [],
  index: -1,
  loading: false,
  autoTimer: 0,
  autoQueue: [],
  loadSeq: 0,
};

function browserById(id) {
  return document.getElementById(id);
}

function isHttpUrl(u) {
  return /^https?:\/\//i.test(String(u || ""));
}

async function ensurePreviewBase(force) {
  if (!force && BrowserUI.baseUrl) return BrowserUI.baseUrl;
  const res = await Bivir.call("preview.info");
  let base = res && res.base_url ? String(res.base_url) : "";
  if (!base) throw new Error(t("browser.error"));
  if (base.charAt(base.length - 1) !== "/") base += "/";
  BrowserUI.baseUrl = base;
  return base;
}

function encodePreviewPath(path) {
  const parts = String(path || "").replace(/\\/g, "/").split("/");
  return parts.map(function (seg, i) {
    if (seg === "" && i === parts.length - 1) return "";
    return encodeURIComponent(seg);
  }).join("/");
}

function workspaceRelativePath(raw) {
  const s = String(raw || "").replace(/\\/g, "/");
  const rawWs = typeof currentWorkspacePath === "function" ? currentWorkspacePath() : (S.app && S.app.workspace);
  const ws = rawWs ? String(rawWs).replace(/\\/g, "/").replace(/\/+$/, "") : "";
  if (!/^[a-zA-Z]:\//.test(s) && !s.startsWith("//")) return "";
  if (ws && s.toLowerCase().indexOf(ws.toLowerCase() + "/") === 0) return s.slice(ws.length + 1);
  return "";
}

// resolveBrowserTarget turns whatever the user typed (or a workspace-relative
// file path) into a URL the iframe can load.
function resolveBrowserTarget(raw) {
  let s = String(raw == null ? "" : raw).trim();
  if (!s) return BrowserUI.baseUrl || "";
  if (BrowserUI.baseUrl && s.indexOf(BrowserUI.baseUrl) === 0) return s;
  if (/^https?:\/\//i.test(s)) return s;
  if (/^(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(\/|$)/i.test(s)) return "http://" + s;
  const absRel = workspaceRelativePath(s);
  if (absRel) s = absRel;
  if (/^[a-z][a-z0-9+.-]*:/i.test(s)) return "";
  if (!BrowserUI.baseUrl) return "";
  s = s.replace(/\\/g, "/").replace(/^\/+/, "").replace(/^\.\//, "");
  return BrowserUI.baseUrl + encodePreviewPath(s);
}

function browserIsLocalUrl(url) {
  if (!url) return false;
  try {
    const base = new URL(BrowserUI.baseUrl);
    return new URL(url).origin === base.origin;
  } catch (_) {
    return false;
  }
}

function browserLoadUrl(url, opts) {
  if (!url) return;
  const frame = browserById("browser-frame");
  BrowserUI.url = url;
  BrowserUI.loading = true;
  if (!opts || !opts.fromHistory) {
    const atEnd = BrowserUI.index >= BrowserUI.history.length - 1;
    if (!(opts && opts.replace) || BrowserUI.index < 0) {
      BrowserUI.history = BrowserUI.history.slice(0, BrowserUI.index + 1);
      BrowserUI.history.push(url);
      BrowserUI.index = BrowserUI.history.length - 1;
    } else if (!atEnd || BrowserUI.history[BrowserUI.index] !== url) {
      BrowserUI.history = BrowserUI.history.slice(0, BrowserUI.index + 1);
      BrowserUI.history[BrowserUI.index] = url;
    }
  }
  BrowserUI.loadSeq++;
  if (frame) frame.src = url;
  renderBrowserChrome(true);
}

function renderBrowserChrome(forceAddress) {
  const app = document.getElementById("app");
  if (app) {
    app.classList.toggle("browser-open", !!BrowserUI.open);
    app.classList.toggle("browser-full", !!(BrowserUI.open && BrowserUI.full));
  }
  const fab = browserById("fab-browser-btn");
  if (fab) {
    fab.classList.toggle("active", !!BrowserUI.open);
    fab.setAttribute("aria-pressed", BrowserUI.open ? "true" : "false");
  }
  const addr = browserById("browser-address");
  if (addr && (forceAddress || document.activeElement !== addr)) {
    addr.value = BrowserUI.url || "";
  }
  const view = browserById("browser-view");
  if (view) {
    view.classList.toggle("has-page", !!BrowserUI.url);
    view.classList.toggle("is-loading", !!BrowserUI.loading);
  }
  const live = browserById("browser-live");
  if (live) live.classList.toggle("on", !!BrowserUI.url);
  const back = browserById("browser-back-btn");
  if (back) back.disabled = BrowserUI.index <= 0;
  const fwd = browserById("browser-fwd-btn");
  if (fwd) fwd.disabled = BrowserUI.index < 0 || BrowserUI.index >= BrowserUI.history.length - 1;
  const reload = browserById("browser-reload-btn");
  if (reload) reload.disabled = !BrowserUI.url;
  const ext = browserById("browser-external-btn");
  if (ext) ext.disabled = !BrowserUI.url;
  const expand = browserById("browser-expand-btn");
  if (expand) {
    const label = BrowserUI.full ? t("browser.collapse") : t("browser.expand");
    expand.title = label;
    expand.setAttribute("aria-label", label);
    expand.setAttribute("aria-pressed", BrowserUI.full ? "true" : "false");
    const ico = browserById("ico-br-expand");
    if (ico) ico.innerHTML = icon(BrowserUI.full ? "minimize-2" : "maximize-2", 16);
  }
  const empty = browserById("browser-empty");
  if (empty) empty.setAttribute("aria-hidden", BrowserUI.url ? "true" : "false");
}

async function openPreview(raw, opts) {
  opts = opts || {};
  const s = String(raw == null ? "" : raw).trim() || "index.html";
  const directHttp = isHttpUrl(s);
  if (!directHttp) {
    try {
      await ensurePreviewBase();
    } catch (err) {
      if (!opts.auto) toast(err.message, "err");
      return false;
    }
  }
  const url = resolveBrowserTarget(s);
  if (!url) {
    if (!opts.auto) toast(t("browser.error"), "err");
    return false;
  }
  BrowserUI.open = true;
  if (opts.resetFull) BrowserUI.full = false;
  renderBrowserChrome(false);
  if (!opts.replace && !opts.fromHistory) {
    browserLoadUrl(url, {});
  } else {
    browserLoadUrl(url, { replace: !!opts.replace, fromHistory: !!opts.fromHistory });
  }
  if (opts.toastName) toast(t("browser.opened", { name: opts.toastName }), "ok", 2400);
  return true;
}

function openPreviewFile(path, opts) {
  opts = opts || {};
  const clean = String(path || "index.html").replace(/\\/g, "/");
  const name = baseName(clean.split(/[?#]/)[0]) || "index.html";
  return openPreview(clean, Object.assign({}, opts, { toastName: opts.toastName ? name : "" }));
}

function goPreviewFromInput() {
  const inp = browserById("browser-address");
  const raw = inp ? inp.value : "";
  openPreview(raw, {});
  if (inp && inp.blur) inp.blur();
}

function previewHistoryGo(delta) {
  const ni = BrowserUI.index + delta;
  if (ni < 0 || ni >= BrowserUI.history.length) return;
  BrowserUI.index = ni;
  browserLoadUrl(BrowserUI.history[ni], { fromHistory: true });
}

function reloadPreview() {
  if (!BrowserUI.url) return;
  const frame = browserById("browser-frame");
  if (!frame) return;
  BrowserUI.loading = true;
  renderBrowserChrome(true);
  let target = BrowserUI.url;
  let local = browserIsLocalUrl(target);
  try {
    const u = new URL(target);
    if (!local && /^(localhost|127\.0\.0\.1|\[::1\])$/i.test(u.hostname)) local = true;
    if (local) {
      u.searchParams.set("_bivir", String(Date.now()));
      target = u.toString();
    }
  } catch (_) { /* ignore */ }
  if (local) {
    frame.src = target;
  } else {
    try {
      frame.contentWindow.location.reload();
    } catch (_) {
      frame.src = target;
    }
  }
}

async function toggleBrowser(force) {
  const next = typeof force === "boolean" ? force : !BrowserUI.open;
  if (next === BrowserUI.open && !next) return;
  if (next) {
    if (!BrowserUI.url) {
      try {
        await ensurePreviewBase();
      } catch (err) {
        toast(err.message, "err");
        return;
      }
    }
    BrowserUI.open = true;
    renderBrowserChrome(false);
    if (!BrowserUI.url) {
      setTimeout(function () {
        const inp = browserById("browser-address");
        if (inp && BrowserUI.open && !BrowserUI.url) { try { inp.focus(); } catch (_) {} }
      }, 260);
    }
  } else {
    BrowserUI.open = false;
    BrowserUI.full = false;
    renderBrowserChrome(false);
  }
}

function closeBrowser() {
  toggleBrowser(false);
}

function toggleBrowserExpand() {
  if (!BrowserUI.open) return;
  BrowserUI.full = !BrowserUI.full;
  renderBrowserChrome(true);
}

function openBrowserExternal() {
  if (!BrowserUI.url) return;
  openExternalUrl(BrowserUI.url);
}

function resetPreviewForWorkspace() {
  if (BrowserUI.autoTimer) { clearTimeout(BrowserUI.autoTimer); BrowserUI.autoTimer = 0; }
  BrowserUI.autoQueue = [];
  // The preview server serves the open chat's project folder; reload the base
  // URL lazily for the next local navigation.
  const wasLocal = !!BrowserUI.url && browserIsLocalUrl(BrowserUI.url);
  BrowserUI.baseUrl = "";
  if (!BrowserUI.url) return;
  if (!wasLocal) return;
  const frame = browserById("browser-frame");
  BrowserUI.url = "";
  BrowserUI.history = [];
  BrowserUI.index = -1;
  BrowserUI.loading = false;
  if (frame) frame.src = BROWSER_BLANK;
  renderBrowserChrome(true);
}

function onBrowserFrameLoad() {
  BrowserUI.loading = false;
  renderBrowserChrome(false);
}

/* --- Automatic preview of sites built by the AI ---------------------------- */

function scheduleAutoPreview(target) {
  if (!target) return;
  if (target.path) {
    const p = String(target.path).replace(/\\/g, "/").replace(/^\.\//, "");
    if (!p || /(^|\/)node_modules\//i.test(p)) return;
    BrowserUI.autoQueue.push({ kind: "file", value: p });
  } else if (target.url) {
    BrowserUI.autoQueue.push({ kind: "url", value: target.url });
  } else if (target.reload) {
    BrowserUI.autoQueue.push({ kind: "reload", value: "" });
  }
  if (BrowserUI.autoQueue.length > 16) BrowserUI.autoQueue.splice(0, BrowserUI.autoQueue.length - 16);
  if (BrowserUI.autoTimer) clearTimeout(BrowserUI.autoTimer);
  BrowserUI.autoTimer = setTimeout(function () {
    BrowserUI.autoTimer = 0;
    flushAutoPreview();
  }, 520);
}

function flushAutoPreview() {
  const q = BrowserUI.autoQueue.splice(0);
  if (!q.length) return;
  let file = "";
  let url = "";
  let reload = false;
  for (const it of q) {
    if (it.kind === "file" && /(^|\/)index\.html?$/i.test(it.value)) file = it.value;
  }
  if (!file) {
    for (const it of q) if (it.kind === "file") file = it.value;
  }
  for (const it of q) {
    if (it.kind === "url") url = it.value;
    if (it.kind === "reload") reload = true;
  }
  if (file) {
    runAutoPreview(file, baseName(file));
  } else if (url) {
    runAutoPreview(url, url);
  } else if (reload && BrowserUI.open && BrowserUI.url && browserIsLocalUrl(BrowserUI.url)) {
    reloadPreview();
  }
}

async function runAutoPreview(value, name) {
  try {
    const s = String(value || "").trim();
    const directHttp = isHttpUrl(s);
    let url = "";
    if (directHttp) {
      url = s;
    } else {
      await ensurePreviewBase();
      url = resolveBrowserTarget(s);
    }
    if (!url) return;
    if (url === BrowserUI.url) {
      // The AI updated the file that is already open: refresh the preview in place.
      if (!BrowserUI.open) {
        BrowserUI.open = true;
        renderBrowserChrome(false);
      }
      reloadPreview();
      return;
    }
    await openPreview(s, { auto: true, toastName: name });
  } catch (err) {
    toast(localizeError(cleanErr(err)), "err");
  }
}

function extractLocalPreviewUrls(text) {
  const s = String(text || "").replace(/\x1b\[[0-9;]*m/g, "");
  const re = /https?:\/\/(?:localhost|127\.0\.0\.1|\[::1\])(?::\d+)?(?:\/[^\s"'<>)\]]*)?/gi;
  const out = [];
  let m;
  while ((m = re.exec(s))) {
    const u = m[0].replace(/[.,;:!?]+$/, "");
    if (u && out.indexOf(u) < 0) out.push(u);
  }
  return out;
}

// maybeAutoPreviewFromTool inspects a finished tool call: HTML files written or
// edited by the AI open in the built-in browser automatically; other web assets
// refresh an already-open preview; local dev-server URLs from bash output open too.
function maybeAutoPreviewFromTool(tool) {
  if (!tool || tool.status !== "done") return;
  const name = tool.name || "";
  if (name === "bash") {
    const urls = extractLocalPreviewUrls(tool.output || "");
    if (urls.length) scheduleAutoPreview({ url: urls[urls.length - 1] });
    return;
  }
  if (name !== "write_file" && name !== "edit_file") return;
  const args = parseArgs(tool.args);
  const meta = tool.meta && typeof tool.meta === "object" ? tool.meta : {};
  const path = String(meta.path || args.path || "").replace(/\\/g, "/").replace(/^\.\//, "");
  if (!path) return;
  if (/\.html?$/i.test(path)) {
    scheduleAutoPreview({ path: path });
    return;
  }
  if (BrowserUI.open && BrowserUI.url && browserIsLocalUrl(BrowserUI.url) && /\.(css|m?js|jsx|tsx?|json|svg|vue|svelte)$/i.test(path)) {
    scheduleAutoPreview({ reload: true });
  }
}

function initBrowser() {
  const frame = browserById("browser-frame");
  if (frame) {
    frame.addEventListener("load", onBrowserFrameLoad);
    if (!frame.getAttribute("src") || frame.getAttribute("src") === "about:blank") frame.src = BROWSER_BLANK;
  }
  const addr = browserById("browser-address");
  if (addr) {
    addr.addEventListener("keydown", function (e) {
      if (e.key === "Enter" && !e.isComposing) {
        e.preventDefault();
        goPreviewFromInput();
      } else if (e.key === "Escape") {
        e.preventDefault();
        addr.value = BrowserUI.url || "";
        addr.blur();
      }
    });
    addr.addEventListener("focus", function () {
      setTimeout(function () { try { addr.select(); } catch (_) {} }, 0);
    });
  }
  renderBrowserChrome(true);
}

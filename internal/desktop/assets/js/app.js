"use strict";

/* ==========================================================================
   Bridge
   ========================================================================== */

const Bivir = {
  call: async function (method, payload) {
    if (typeof window.bivirInvoke !== "function") {
      throw new Error(t("err.bridge"));
    }
    try {
      return await window.bivirInvoke(method, payload === undefined ? null : payload);
    } catch (err) {
      throw new Error(cleanErr(err));
    }
  },
};

function cleanErr(err) {
  let text = "";
  if (typeof err === "string") text = err;
  else if (err && typeof err.message === "string") text = err.message;
  else { try { text = JSON.stringify(err); } catch (_) { text = String(err); } }
  text = String(text || t("err.unknown")).replace(/^(Error:\s*)+/i, "").trim();
  return localizeError(text || t("err.unknown"));
}

/* ==========================================================================
   Application state
   ========================================================================== */

function loadProjectsCollapsed() {
  try {
    const raw = window.localStorage.getItem("bivir.projects.collapsed");
    const arr = raw ? JSON.parse(raw) : [];
    return new Set(Array.isArray(arr) ? arr.filter(function (x) { return typeof x === "string"; }) : []);
  } catch (_) { return new Set(); }
}

const S = {
  ready: false,
  app: null,
  config: { theme: "foundry", language: "en", opacity: 94, blur: 10, default_provider: "", default_model: "", permission_mode: "ask", always_allow: [] },
  providers: [],
  skills: [],
  jailbreaks: [],
  projects: [],
  collapsedProjects: loadProjectsCollapsed(),
  update: { current: "", latest: "", available: false, url: "", notes: "", checking: false, busy: false, phase: "", progress: 0, error: "", checkedAt: 0, announced: false },
  sessions: [],
  cur: null,
  voice: { active: false, starting: false, transcribing: false, downloading: false, progress: 0, engine: "", culture: "", base: null, committed: "", interim: "", fallbackToasted: false },
  sideCollapsed: false,
  viewPending: 0,
  orphan: {},          // session id -> events buffered while a view RPC is in flight
  streamRaf: 0,
  sending: false,
  chat: { rendered: null, pinned: true, live: null },
  attach: { items: [], reading: 0 },
  background: { url: "", name: "", file: "", kind: "", pending: false },
};

const openTools = new Set();

/* ==========================================================================
   Small domain helpers
   ========================================================================== */

const PERM_ICONS = { ask: "shield", auto: "zap", readonly: "lock" };

function permMode(id) {
  const key = PERM_ICONS[id] ? id : "ask";
  return {
    id: key,
    icon: PERM_ICONS[key],
    label: t("perm." + key + ".label"),
  };
}

function providerKind(kind) {
  return t("provkind." + (kind || "openai"));
}

const TOOL_ICONS = {
  read_file: "file-text",
  write_file: "file-plus",
  edit_file: "pencil",
  list_dir: "folder",
  glob: "search",
  grep: "list",
  bash: "terminal",
  web_fetch: "globe",
  skill: "sparkles",
};

function toolInfo(name) {
  if (name && TOOL_ICONS[name]) {
    return { verb: t("tool." + name), icon: TOOL_ICONS[name] };
  }
  return { verb: name ? t("tool.genericNamed", { name: name }) : t("tool.generic"), icon: "wrench" };
}
function toolVerb(name) { return toolInfo(name).verb; }
function toolIcon(name) { return toolInfo(name).icon; }

function parseArgs(argsJSON) {
  if (!argsJSON) return {};
  if (typeof argsJSON === "object") return argsJSON;
  try { const v = JSON.parse(argsJSON); return v && typeof v === "object" ? v : {}; } catch (_) { return {}; }
}

function clipStr(s, max) {
  s = String(s == null ? "" : s);
  if (s.length <= max) return s;
  return s.slice(0, Math.max(1, max - 1)).trimEnd() + "…";
}

function orDot(s) {
  s = String(s == null ? "" : s).trim();
  return s === "" ? "." : clipStr(s, 90);
}

// Mirrors agent.ToolSummary on the Go side.
function toolSummary(name, argsJSON) {
  const args = parseArgs(argsJSON);
  const str = function (k) { return args[k] == null ? "" : String(args[k]); };
  switch (name) {
    case "read_file": case "write_file": case "edit_file": case "list_dir":
      return orDot(str("path"));
    case "glob": {
      let s = str("pattern");
      const p = str("path");
      if (p && p !== ".") s += " " + t("tool.inPath", { path: p });
      return clipStr(s, 90);
    }
    case "grep": {
      let s = "/" + str("pattern") + "/";
      const p = str("path");
      if (p && p !== ".") s += " " + t("tool.inPath", { path: p });
      return clipStr(s, 90);
    }
    case "bash":
      return clipStr((str("command").trim().split("\n")[0] || "").trim(), 90);
    case "web_fetch":
      return clipStr(str("url"), 90);
    case "skill":
      return clipStr(str("name"), 60);
  }
  return clipStr(typeof argsJSON === "string" ? argsJSON : JSON.stringify(args || {}), 80);
}

function metaInt(meta, key) {
  if (!meta || typeof meta !== "object") return null;
  const v = meta[key];
  if (typeof v === "number" && isFinite(v)) return Math.trunc(v);
  if (typeof v === "string" && /^-?\d+$/.test(v.trim())) return parseInt(v, 10);
  return null;
}

function metaBool(meta, key) {
  return !!(meta && typeof meta === "object" && meta[key] === true);
}

function statusFromToolMsg(m) {
  if (metaBool(m.meta, "error")) return "error";
  if (metaBool(m.meta, "denied")) return "denied";
  if (metaBool(m.meta, "cancelled")) return "cancelled";
  const code = metaInt(m.meta, "exit_code");
  if (code !== null && code !== 0) return "error";
  return "done";
}

function toolMetaText(name, tool) {
  if (!tool) return "";
  const m = tool.meta || null;
  const parts = [];
  if (tool.duration > 0) parts.push(fmtDuration(tool.duration));
  const n = function (k) { return metaInt(m, k); };
  switch (name) {
    case "read_file":
      if (n("lines") !== null) parts.push(tp("count.lines", n("lines"), { n: fmtInt(n("lines")) }));
      break;
    case "write_file":
      if (n("lines") !== null) {
        parts.push(t(metaBool(m, "created") ? "tool.meta.created" : "tool.meta.overwritten", { lines: tp("count.lines", n("lines"), { n: fmtInt(n("lines")) }) }));
      }
      break;
    case "edit_file":
      if (n("added") !== null || n("removed") !== null) parts.push("+" + (n("added") || 0) + " −" + (n("removed") || 0));
      if ((n("replaced") || 0) > 1) parts.push(tp("count.replacements", n("replaced"), { n: fmtInt(n("replaced")) }));
      break;
    case "list_dir":
      if (n("entries") !== null) parts.push(tp("count.entries", n("entries"), { n: fmtInt(n("entries")) }));
      break;
    case "glob":
      if (n("count") !== null) parts.push(tp("count.files", n("count"), { n: fmtInt(n("count")) }));
      break;
    case "grep":
      if (n("matches") !== null) parts.push(tp("count.matches", n("matches"), { n: fmtInt(n("matches")) }));
      break;
    case "bash": {
      const c = n("exit_code");
      if (c !== null && c !== 0) parts.push(t("tool.meta.exitCode", { code: c }));
      break;
    }
    case "web_fetch":
      if (n("status") !== null) parts.push("HTTP " + n("status"));
      break;
  }
  return parts.join(" · ");
}

function usageText(usage) {
  const u = usage || {};
  const input = Number(u.input) || 0, output = Number(u.output) || 0;
  if (input <= 0 && output <= 0) return "";
  return t("usage.tokens", { input: "<b>" + fmtInt(input) + "</b>", output: "<b>" + fmtInt(output) + "</b>" });
}

function usageTotal(usage) {
  const u = usage || {};
  return Math.max(0, Number(u.input) || 0) + Math.max(0, Number(u.output) || 0);
}

function usageCompact(n) {
  n = Math.max(0, Number(n) || 0);
  if (n < 1000) return fmtInt(n);
  if (n < 1000000) {
    const v = n / 1000;
    const s = v >= 100 ? v.toFixed(0) : (v >= 10 ? v.toFixed(0) : v.toFixed(1).replace(/\.0$/, ""));
    return s + "K";
  }
  const m = n / 1000000;
  return (m >= 100 ? m.toFixed(0) : m.toFixed(1).replace(/\.0$/, "")) + "M";
}

// Cached tokens are a subset of input tokens; never let them exceed input.
function usageCached(usage) {
  const u = usage || {};
  const input = Math.max(0, Number(u.input) || 0);
  const cached = Math.max(0, Number(u.cached) || 0);
  return input > 0 ? Math.min(cached, input) : cached;
}

function usageCachePct(usage) {
  const input = Math.max(0, Number(usage && usage.input) || 0);
  if (input <= 0) return 0;
  return Math.round((usageCached(usage) / input) * 1000) / 10;
}

function usageCachePctText(usage) {
  const pct = usageCachePct(usage);
  const sep = (lang() === "ru" || lang() === "uk") ? "," : ".";
  return String(pct).replace(".", sep) + "%";
}

function providerById(id) {
  for (const p of S.providers) if (p.id === id) return p;
  return null;
}

function skillById(id) {
  for (const s of S.skills) if (s.id === id) return s;
  return null;
}

function sessionById(id) {
  for (const s of S.sessions) if (s.id === id) return s;
  return null;
}

function currentProvider() { return S.cur ? providerById(S.cur.provider) : null; }

function providerDisplayName(id) {
  const p = providerById(id);
  return p ? p.name : (id || "—");
}

function modelDisplayName(id, model) {
  return model || t("model.none");
}

/* ==========================================================================
   Session view & runtime state
   ========================================================================== */

function emptyPartial() { return { text: "", reasoning: "", tools: [] }; }

function normPartial(p) {
  return {
    text: (p && typeof p.text === "string") ? p.text : "",
    reasoning: (p && typeof p.reasoning === "string") ? p.reasoning : "",
    tools: (p && Array.isArray(p.tools)) ? p.tools.slice() : [],
  };
}

function makeView(raw) {
  const v = raw || {};
  const view = {
    id: v.id || "",
    draft: !!v.draft,
    title: v.title || "",
    provider: v.provider || "",
    model: v.model || "",
    workspace: v.workspace || "",
    project_id: v.project_id || "",
    skills: Array.isArray(v.skills) ? v.skills.slice() : [],
    messages: Array.isArray(v.messages) ? v.messages.slice() : [],
    usage: v.usage ? { input: Number(v.usage.input) || 0, output: Number(v.usage.output) || 0, cached: Number(v.usage.cached) || 0 } : { input: 0, output: 0, cached: 0 },
    created_at: Number(v.created_at) || 0,
    updated_at: Number(v.updated_at) || 0,
    running: !!v.running,
    partial: normPartial(v.partial),
    retry: null,
    approvals: Array.isArray(v.approvals) ? v.approvals.slice() : [],
    seq: Number(v.seq) || 0,
    tools: {},
    toolOrder: [],
  };
  rebuildTools(view);
  return view;
}

function ensureTool(view, callId, init) {
  const key = callId || "_anon";
  let t = view.tools[key];
  if (!t) {
    t = { name: "", args: "", summary: "", status: "queued", output: "", meta: null, duration: 0 };
    view.tools[key] = t;
    view.toolOrder.push(key);
  }
  if (init) {
    if (init.name && !t.name) t.name = init.name;
    if (init.args && !t.args) t.args = init.args;
    if (init.summary && !t.summary) t.summary = init.summary;
    if (init.status && !t.touched) t.status = init.status;
  }
  return t;
}

function rebuildTools(view) {
  view.tools = {};
  view.toolOrder = [];
  for (const m of view.messages) {
    if (!m) continue;
    if (m.role === "assistant" && Array.isArray(m.tool_calls)) {
      for (const tc of m.tool_calls) {
        if (!tc || !tc.id) continue;
        const t = ensureTool(view, tc.id, { name: tc.name, args: tc.args || "", status: "queued" });
        t.name = tc.name || t.name;
        t.args = tc.args || t.args;
      }
    } else if (m.role === "tool") {
      const t = ensureTool(view, m.tool_call_id, { name: m.tool_name || "", status: "queued" });
      if (m.tool_name) t.name = m.tool_name;
      t.output = m.content || "";
      t.meta = m.meta || null;
      t.duration = Number(m.duration_ms) || 0;
      t.status = statusFromToolMsg(m);
      t.touched = true;
    }
  }
  for (const ap of view.approvals) {
    if (!ap) continue;
    const t = ensureTool(view, ap.call_id, { name: ap.name, args: ap.args, summary: ap.summary, status: "approval" });
    t.name = ap.name || t.name;
    t.args = ap.args || t.args;
    t.summary = ap.summary || t.summary || "";
    t.status = "approval";
  }
  if (view.running) {
    for (const key of view.toolOrder) {
      const t = view.tools[key];
      if (t.status === "queued" && !t.touched) t.status = "running";
    }
  }
}

/* ==========================================================================
   Views: adopting snapshots & buffering events
   ========================================================================== */

function resetChatViewState(keepAnim) {
  openTools.clear();
  S.chat.pinned = true;
  if (!keepAnim) {
    S.chat.rendered = null;
    S.chat.live = null;
  }
  const chat = document.getElementById("chat");
  if (chat) chat.scrollTop = 0;
}

// adoptView installs a snapshot from the backend (possibly a different session)
// and replays any events that arrived while the request was in flight.
function adoptView(raw) {
  const view = makeView(raw);
  const prevKey = S.cur ? (S.cur.draft ? "__draft" : (S.cur.id || "__none")) : "";
  const nextKey = view.draft ? "__draft" : (view.id || "__none");
  const switched = prevKey !== nextKey;
  const prevWs = S.cur && S.cur.workspace ? S.cur.workspace : "";
  const buffered = S.orphan[view.id] || [];
  S.cur = view;
  resetChatViewState(false);
  if (prevWs && view.workspace && prevWs !== view.workspace && typeof resetPreviewForWorkspace === "function") {
    resetPreviewForWorkspace();
  }
  for (const ev of buffered) {
    if (!ev) continue;
    if ((ev.session_id || "") !== view.id) continue;
    if (ev.seq && ev.seq <= S.cur.seq) continue;
    applyEventToCur(ev, true);
  }
  delete S.orphan[view.id];
  syncTitle();
  renderAll();
  refreshOverlaysFromState();
  // A light fade on the freshly installed transcript; no cross-document
  // snapshot and no stale scroll position to replay.
  if (switched && !prefersReducedMotion()) {
    const inner = document.getElementById("chat-inner");
    if (inner) {
      inner.classList.remove("chat-enter");
      void inner.offsetWidth;
      inner.classList.add("chat-enter");
    }
  }
}

// mergeSnapshot applies a response for the session that is already open. If
// newer events have been applied locally the snapshot's metadata (title,
// model, skills) is still taken, but the newer transcript is kept.
function mergeSnapshot(raw) {
  if (!S.cur || !raw) { if (raw) adoptView(raw); return; }
  const sameSession = S.cur.id === (raw.id || "") && S.cur.draft === !!raw.draft;
  if (!sameSession) { adoptView(raw); return; }
  const view = makeView(raw);
  if (view.seq >= S.cur.seq) {
    S.cur = view;
    resetChatViewState(true);
  } else {
    if (raw.title !== undefined) S.cur.title = raw.title || "";
    if (raw.provider) S.cur.provider = raw.provider;
    if (raw.model) S.cur.model = raw.model;
    if (raw.workspace) S.cur.workspace = raw.workspace;
    if (Array.isArray(raw.skills)) S.cur.skills = raw.skills.slice();
    if (Number(raw.updated_at) > S.cur.updated_at) S.cur.updated_at = Number(raw.updated_at);
  }
  syncTitle();
  renderAll();
  refreshOverlaysFromState();
}

function syncTitle() {
  const cur = S.cur;
  const title = cur && cur.title ? cur.title : "";
  document.title = title ? t("app.titleWith", { title: title }) : "bivir code";
}

/* ==========================================================================
   Push channel (Go -> JS)
   ========================================================================== */

function installBridge() {
  window.__bivirOnPush = function (value) {
    if (typeof value === "string") {
      try { value = JSON.parse(value); } catch (_) { return; }
    }
    handlePush(value);
  };
  const queue = window.__bivirQueue || [];
  window.__bivirQueue = [];
  for (const item of queue) window.__bivirOnPush(item);
}

function handlePush(msg) {
  if (!msg || typeof msg !== "object") return;
  if (msg.type === "agent") { onAgentEvent(msg.event); return; }
  if (msg.type === "sessions") {
    S.sessions = Array.isArray(msg.sessions) ? msg.sessions : [];
    renderSidebar();
    return;
  }
  if (msg.type === "config") {
    if (msg.config) {
      const nextLang = normalizeLang(msg.config.language);
      S.config = msg.config;
      applyBlur(S.config.blur);
      applyTheme(S.config.theme || "foundry");
      if (S.config.theme === "custom" && bgFileName() && (!S.background.url || S.background.file !== bgFileName())) ensureBackgroundLoaded(false);
      applyBackgroundLayer();
      applySnowLayer();
      applyPetsLayer();
      if (nextLang !== lang()) {
        applyLanguage(nextLang);
        renderAll();
        renderBaseModals();
        refreshApprovalModal();
        return;
      }
    }
    renderTopbar();
    refreshOverlaysFromState();
    return;
  }
  if (msg.type === "provider_test") {
    if (Array.isArray(msg.providers)) S.providers = msg.providers;
    onProviderTestResult(msg);
    return;
  }
  if (msg.type === "provider_search") {
    if (typeof onProviderSearchResult === "function") onProviderSearchResult(msg);
    return;
  }
  if (msg.type === "voice") {
    onVoiceEvent(msg.event || {});
    return;
  }
  if (msg.type === "projects") {
    S.projects = Array.isArray(msg.projects) ? msg.projects : [];
    renderSidebar();
    return;
  }
  if (msg.type === "update") {
    onUpdateEvent(msg);
    return;
  }
}

function onAgentEvent(ev) {
  if (!ev || !S.cur) return;
  const id = ev.session_id || "";
  const cur = S.cur;
  if (id && id === cur.id) {
    if (ev.seq && ev.seq <= cur.seq) return;
    applyEventToCur(ev, false);
    return;
  }
  // Events for a session that is not open yet: keep them while a view request
  // is in flight (session opening, first message in a draft, …).
  if (id && (S.viewPending > 0 || cur.draft)) {
    const list = S.orphan[id] || (S.orphan[id] = []);
    if (list.length < 600) list.push(ev);
  }
}

function applyEventToCur(ev, silent) {
  const cur = S.cur;
  if (!cur) return;
  if (ev.seq && ev.seq <= cur.seq) return;
  let structural = false;
  let liveOnly = false;
  let changedToolId = "";
  if (ev.seq) cur.seq = ev.seq;

  switch (ev.type) {
    case "sync": {
      const s = ev.session;
      if (s) {
        cur.title = s.title || cur.title;
        if (s.provider) cur.provider = s.provider;
        if (s.model) cur.model = s.model;
        if (s.workspace) cur.workspace = s.workspace;
        if (s.project_id !== undefined) cur.project_id = s.project_id || "";
        if (Array.isArray(s.skills)) cur.skills = s.skills.slice();
        cur.messages = Array.isArray(s.messages) ? s.messages.slice() : [];
        cur.usage = s.usage ? { input: Number(s.usage.input) || 0, output: Number(s.usage.output) || 0, cached: Number(s.usage.cached) || 0 } : cur.usage;
        cur.created_at = Number(s.created_at) || cur.created_at;
        cur.updated_at = Number(s.updated_at) || cur.updated_at;
      }
      cur.running = !!ev.running;
      cur.partial = normPartial(ev.partial);
      if (!cur.running) cur.retry = null;
      cur.approvals = Array.isArray(ev.approvals) ? ev.approvals.slice() : [];
      rebuildTools(cur);
      structural = true;
      break;
    }
    case "run_start":
      cur.running = true;
      cur.retry = null;
      cur.partial = emptyPartial();
      cur.approvals = [];
      structural = true;
      break;
    case "retry":
      // A transient failure: the backend cleared its partial turn and will try
      // again after a short backoff. Drop streamed text so the retry is clean.
      cur.retry = {
        attempt: Number(ev.attempt) || 0,
        max: Number(ev.max_attempts) || 0,
        wait_ms: Number(ev.wait_ms) || 0,
        error: ev.error || "",
      };
      cur.partial = emptyPartial();
      liveOnly = true;
      break;
    case "text_delta":
      cur.retry = null;
      cur.partial.text += ev.delta || "";
      liveOnly = true;
      break;
    case "reasoning_delta":
      cur.retry = null;
      cur.partial.reasoning += ev.delta || "";
      liveOnly = true;
      break;
    case "tool_hint":
      cur.retry = null;
      if (ev.name && cur.partial.tools.indexOf(ev.name) < 0) cur.partial.tools.push(ev.name);
      liveOnly = true;
      break;
    case "message": {
      const m = ev.message;
      if (m) {
        if (typeof ev.index === "number" && ev.index >= 0) {
          while (cur.messages.length < ev.index) cur.messages.push({ role: "assistant", content: "" });
          if (cur.messages.length === ev.index) cur.messages.push(m);
          else cur.messages[ev.index] = m;
        } else {
          cur.messages.push(m);
        }
        if (m.role === "tool") {
          const t = ensureTool(cur, m.tool_call_id, { name: m.tool_name || "", status: "queued" });
          if (m.tool_name) t.name = m.tool_name;
          t.output = m.content || "";
          t.meta = m.meta || null;
          t.duration = Number(m.duration_ms) || 0;
          t.status = statusFromToolMsg(m);
          t.touched = true;
        } else if (m.role === "assistant" && Array.isArray(m.tool_calls)) {
          for (const tc of m.tool_calls) {
            if (!tc || !tc.id) continue;
            const t = ensureTool(cur, tc.id, { name: tc.name, args: tc.args || "", status: "queued" });
            t.name = tc.name || t.name;
            t.args = tc.args || t.args;
            if (cur.running && t.status === "queued" && !t.touched) t.status = "running";
          }
        }
      }
      if (ev.reset) cur.partial = emptyPartial();
      if (ev.title) {
        cur.title = ev.title;
        if (cur.id) updateSessionTitle(cur.id, ev.title);
      }
      structural = true;
      break;
    }
    case "tool_start": {
      const t = ensureTool(cur, ev.call_id, { status: "queued" });
      if (ev.name) t.name = ev.name;
      if (ev.args) t.args = ev.args;
      t.summary = ev.summary || "";
      const terminal = t.status === "done" || t.status === "error" || t.status === "denied" || t.status === "cancelled";
      if (!terminal) t.status = "running";
      changedToolId = ev.call_id || "_anon";
      structural = true;
      break;
    }
    case "approval_request": {
      const ap = ev.approval;
      if (ap) {
        if (!cur.approvals.some(function (a) { return a.id === ap.id; })) cur.approvals.push(ap);
        const t = ensureTool(cur, ap.call_id, { status: "approval" });
        if (ap.name) t.name = ap.name;
        if (ap.args) t.args = ap.args;
        t.summary = ap.summary || t.summary || "";
        t.status = "approval";
        changedToolId = ap.call_id || "_anon";
      }
      structural = true;
      break;
    }
    case "approval_resolved": {
      const ap = cur.approvals.find(function (a) { return a.id === ev.approval_id; });
      cur.approvals = cur.approvals.filter(function (a) { return a.id !== ev.approval_id; });
      if (ap) {
        const t = cur.tools[ap.call_id];
        if (t) {
          if (ev.decision === "deny" || !ev.decision) t.status = "denied";
          else if (t.status === "approval") t.status = "running";
        }
        changedToolId = ap.call_id;
      }
      structural = true;
      break;
    }
    case "tool_end": {
      const t = ensureTool(cur, ev.call_id, { status: "queued" });
      t.output = ev.output || "";
      t.meta = ev.meta || null;
      t.duration = Number(ev.duration_ms) || 0;
      if (ev.ok) t.status = "done";
      else if (metaBool(ev.meta, "denied")) t.status = "denied";
      else if (metaBool(ev.meta, "cancelled")) t.status = "cancelled";
      else t.status = "error";
      t.touched = true;
      changedToolId = ev.call_id || "_anon";
      if (typeof maybeAutoPreviewFromTool === "function") maybeAutoPreviewFromTool(t);
      structural = true;
      break;
    }
    case "usage": {
      const prev = cur.usage || { input: 0, output: 0, cached: 0 };
      cur.usage = {
        input: ev.in != null ? Number(ev.in) : prev.input,
        output: ev.out != null ? Number(ev.out) : prev.output,
        cached: ev.cached != null ? Number(ev.cached) : (Number(prev.cached) || 0),
      };
      if (cur.id) {
        const sum = sessionById(cur.id);
        if (sum) { sum.updated_at = Date.now(); }
      }
      structural = true;
      break;
    }
    case "error":
      // The error text is persisted in the assistant message that precedes this event.
      break;
    case "done": {
      cur.running = false;
      cur.retry = null;
      cur.partial = emptyPartial();
      cur.approvals = [];
      for (const key of cur.toolOrder) {
        const t = cur.tools[key];
        if (t && (t.status === "queued" || t.status === "approval" || t.status === "running")) {
          t.status = "cancelled";
          changedToolId = key;
        }
      }
      structural = true;
      break;
    }
    default:
      break;
  }

  if (silent) return;

  if (structural) {
    if (changedToolId && changedToolId !== "_anon") {
      // Approval requests open the card automatically so the arguments are visible.
      if (ev.type === "approval_request") openTools.add(changedToolId);
    }
    renderChatAndChrome({ keepScroll: true });
    refreshApprovalModal();
    if (ev.type === "done" || ev.type === "run_start") refreshSettingsFromState();
  } else if (liveOnly) {
    scheduleLiveRender();
  }
}

function updateSessionTitle(id, title) {
  const s = sessionById(id);
  if (s) s.title = title;
}

/* ==========================================================================
   View requests
   ========================================================================== */

async function withViewCall(fn) {
  S.viewPending++;
  let res;
  try {
    res = await fn();
  } catch (err) {
    S.viewPending = Math.max(0, S.viewPending - 1);
    if (S.viewPending === 0) S.orphan = {};
    throw err;
  }
  S.viewPending = Math.max(0, S.viewPending - 1);
  return res;
}

async function openSession(id) {
  if (!id || (S.cur && S.cur.id === id && !S.cur.draft)) { closePopoverSafe(); return; }
  try {
    const res = await withViewCall(function () { return Bivir.call("sessions.open", { id: id }); });
    closePopoverSafe();
    if (res && res.sessions) S.sessions = res.sessions;
    if (S.attach.items.length) S.attach.items = [];
    adoptView(res.current);
    if (S.viewPending === 0) S.orphan = {};
    const input = document.getElementById("input");
    if (input) input.focus();
  } catch (err) {
    if (S.viewPending === 0) S.orphan = {};
    toast(err.message, "err");
    // The session might have vanished; refresh the list.
    refreshSessionsQuietly();
  }
}

async function refreshSessionsQuietly() {
  try {
    const res = await Bivir.call("sessions.list");
    if (res && Array.isArray(res.sessions)) { S.sessions = res.sessions; renderSidebar(); }
  } catch (_) { /* ignore */ }
}

async function newSession() {
  closePopoverSafe();
  closeSettingsAndPalette();
  try {
    const res = await withViewCall(function () { return Bivir.call("sessions.new"); });
    if (res && res.sessions) S.sessions = res.sessions;
    if (S.attach.items.length) S.attach.items = [];
    adoptView(res.current);
    if (S.viewPending === 0) S.orphan = {};
    const input = document.getElementById("input");
    if (input) input.focus();
  } catch (err) {
    if (S.viewPending === 0) S.orphan = {};
    toast(err.message, "err");
  }
}

const ATTACH_MAX = 10;

function attachKindFromFile(file) {
  const mime = String((file && file.type) || "").toLowerCase();
  const name = String((file && file.name) || "").toLowerCase();
  if (/^image\//.test(mime) || /\.(png|jpe?g|webp|gif)$/.test(name)) return "image";
  return "text";
}

function pendingAttachments() {
  return S.attach.items.filter(function (a) { return !!a.id; }).map(function (a) {
    return { id: a.id, name: a.name, mime: a.mime || "", size: a.size || 0, kind: a.kind || "text" };
  });
}

function readFileAsDataURL(file) {
  return new Promise(function (resolve, reject) {
    const reader = new FileReader();
    reader.onload = function () { resolve(String(reader.result || "")); };
    reader.onerror = function () { reject(new Error(t("attach.readFailed"))); };
    reader.readAsDataURL(file);
  });
}

async function addAttachmentFiles(fileList) {
  const files = Array.from(fileList || []);
  if (!files.length) return;
  const items = S.attach.items;
  const room = ATTACH_MAX - items.length;
  if (room <= 0) {
    toast(t("attach.limit", { n: ATTACH_MAX }), "info", 3600);
    return;
  }
  const batch = files.slice(0, room);
  if (files.length > room) toast(t("attach.limit", { n: ATTACH_MAX }), "info", 3600);
  const batchItems = [];
  for (const file of batch) {
    const kind = attachKindFromFile(file);
    const pending = { key: "pending_" + Math.random().toString(36).slice(2), name: file.name || "file", kind: kind, size: file.size || 0, mime: file.type || "", preview: "" };
    items.push(pending);
    batchItems.push(pending);
    S.attach.reading++;
  }
  renderComposerState();
  let next = 0;
  const worker = async function () {
    while (next < batch.length) {
      const i = next++;
      const file = batch[i];
      const pending = batchItems[i];
      try {
        const dataUrl = await readFileAsDataURL(file);
        if (pending.kind === "image") pending.preview = dataUrl;
        const res = await Bivir.call("attachments.add", { name: file.name || "file", mime: file.type || "", data: dataUrl });
        const att = res && res.attachment ? res.attachment : null;
        if (!att || !att.id) throw new Error(t("attach.failed"));
        pending.id = att.id;
        pending.name = att.name || pending.name;
        pending.mime = att.mime || pending.mime || "";
        pending.size = att.size || pending.size || 0;
        pending.kind = att.kind || pending.kind;
        delete pending.key;
      } catch (err) {
        const idx = items.indexOf(pending);
        if (idx >= 0) items.splice(idx, 1);
        toast((file && file.name ? file.name + ": " : "") + (err && err.message ? err.message : t("attach.failed")), "err", 5600);
      } finally {
        S.attach.reading = Math.max(0, S.attach.reading - 1);
        renderComposerState();
      }
    }
  };
  const workers = [];
  for (let w = 0; w < Math.min(3, batch.length); w++) workers.push(worker());
  await Promise.all(workers);
  const input = document.getElementById("input");
  if (input) input.focus();
}

function openAttachDialog() {
  const el = document.getElementById("attach-file");
  if (el) el.click();
}

function removeAttachment(id) {
  if (!id) return;
  S.attach.items = S.attach.items.filter(function (a) { return a.id !== id; });
  renderComposerState();
  const input = document.getElementById("input");
  if (input) input.focus();
}

function renderAttachTray() {
  const tray = document.getElementById("attach-tray");
  if (!tray) return;
  const items = S.attach.items;
  let html = "";
  for (const a of items) {
    const reading = !a.id;
    const isImage = a.kind === "image";
    const thumb = isImage
      ? '<span class="attach-thumb">' + (a.preview ? '<img src="' + esc(a.preview) + '" alt="">' : icon("image", 16)) + '</span>'
      : '<span class="attach-ico">' + icon("file-text", 16) + '</span>';
    const name = '<span class="attach-name">' + esc(a.name || "file") + '</span>';
    const size = '<span class="attach-size">' + esc(reading ? t("attach.reading") : (isImage ? t("attach.image") : attSizeText(a.size))) + '</span>';
    html += '<div class="attach-chip' + (reading ? " reading" : "") + '" data-att="' + esc(a.id || a.key || "") + '" title="' + esc(a.name || "") + '">' +
      thumb + '<span class="attach-meta">' + name + size + '</span>' +
      (reading ? '' : '<button class="attach-x" type="button" data-action="attach-remove" data-id="' + esc(a.id) + '" title="' + esc(t("composer.attachRemove")) + '" aria-label="' + esc(t("composer.attachRemoveAria", { name: a.name || "" })) + '">' + icon("x", 12) + '</button>') +
    '</div>';
  }
  tray.innerHTML = html;
}

async function sendMessage(text) {
  text = String(text == null ? "" : text);
  if (S.sending) return;
  if (S.attach.reading > 0) { toast(t("attach.waitReading"), "info", 2400); return; }
  const atts = pendingAttachments();
  if (!text.trim() && !atts.length) return;
  if (S.cur && S.cur.running) { toast(t("toast.alreadyRunning"), "info"); return; }
  S.sending = true;
  renderComposerState();
  try {
    const res = await withViewCall(function () { return Bivir.call("chat.send", { text: text, attachments: atts }); });
    if (res && res.sessions) S.sessions = res.sessions;
    S.attach.items = [];
    if (res && res.current) mergeSnapshot(res.current);
    if (S.viewPending === 0) S.orphan = {};
    const input = document.getElementById("input");
    if (input) { input.value = ""; autoGrowInput(); input.focus(); }
    S.chat.pinned = true;
    scrollToBottom();
    renderComposerState();
  } catch (err) {
    if (S.viewPending === 0) S.orphan = {};
    toast(err.message, "err");
  } finally {
    S.sending = false;
    renderComposerState();
  }
}

async function cancelRun() {
  try {
    const res = await Bivir.call("chat.cancel");
    if (res && res.ok) toast(t("toast.stopping"), "info", 1800);
  } catch (err) {
    toast(err.message, "err");
  }
}

/* ==========================================================================
   Rendering — sidebar
   ========================================================================== */

function projectById(id) {
  for (const p of S.projects) if (p.id === id) return p;
  return null;
}

function projectChats(projectId) {
  const out = [];
  for (const s of S.sessions) if (s.project_id === projectId) out.push(s);
  return out;
}

function ungroupedChats() {
  const out = [];
  for (const s of S.sessions) {
    if (!s.project_id || !projectById(s.project_id)) out.push(s);
  }
  return out;
}

function saveProjectsCollapsed() {
  try { window.localStorage.setItem("bivir.projects.collapsed", JSON.stringify(Array.from(S.collapsedProjects))); } catch (_) { /* ignore */ }
}

function projectIsCollapsed(id) { return S.collapsedProjects.has(id); }

function toggleProjectCollapsed(id, forceOpen) {
  if (!id) return;
  if (forceOpen) S.collapsedProjects.delete(id);
  else if (S.collapsedProjects.has(id)) S.collapsedProjects.delete(id);
  else S.collapsedProjects.add(id);
  saveProjectsCollapsed();
  renderSidebar();
}

function sessionItemHtml(s, cur, compact) {
  const active = cur && !cur.draft && cur.id === s.id;
  const running = active && cur.running;
  const title = s.title || t("sidebar.untitled");
  const cnt = Number(s.message_count) || 0;
  const meta = running ? t("sidebar.running") : shortTime(s.updated_at || s.created_at) + " · " + tp("count.messages", cnt, { n: fmtInt(cnt) });
  return '<div class="session-item' + (active ? " active" : "") + (running ? " running" : "") + (compact ? " sub" : "") + '" role="listitem" data-session="' + esc(s.id) + '">' +
    '<button class="session-main" type="button" data-action="open-session" data-id="' + esc(s.id) + '" title="' + esc(title) + '">' +
      '<span class="session-lead">' + icon(running ? "loader" : "message", compact ? 14 : 15, running ? "spin" : "") + '</span>' +
      '<span class="session-text"><span class="session-name">' + esc(title) + '</span><span class="session-time">' + esc(meta) + '</span></span>' +
    '</button>' +
    '<span class="session-actions">' +
      '<button class="session-action" type="button" data-action="session-rename" data-id="' + esc(s.id) + '" title="' + esc(t("sidebar.rename")) + '" aria-label="' + esc(t("sidebar.rename")) + '">' + icon("pencil", 13) + '</button>' +
      '<button class="session-action danger" type="button" data-action="session-delete" data-id="' + esc(s.id) + '" title="' + esc(t("sidebar.delete")) + '" aria-label="' + esc(t("sidebar.delete")) + '">' + icon("trash", 13) + '</button>' +
    '</span></div>';
}

function draftItemHtml(compact) {
  return '<div class="session-item draft active' + (compact ? " sub" : "") + '" role="listitem">' +
    '<span class="session-main">' +
      '<span class="session-lead">' + icon("plus", compact ? 14 : 15) + '</span>' +
      '<span class="session-text"><span class="session-name">' + esc(t("sidebar.untitled")) + '</span></span>' +
    '</span></div>';
}

function projectItemHtml(p, cur) {
  const chats = projectChats(p.id);
  const collapsed = projectIsCollapsed(p.id);
  const activeSession = !!(cur && !cur.draft && chats.some(function (s) { return s.id === cur.id; }));
  const runningIn = activeSession && !!cur.running;
  const draftHere = !!(cur && cur.draft && cur.project_id === p.id);
  // A fresh draft in this project always reveals its list, even when collapsed.
  const open = !collapsed || draftHere;
  let inner = "";
  if (open) {
    if (draftHere) inner += draftItemHtml(true);
    for (const s of chats) inner += sessionItemHtml(s, cur, true);
  }
  const n = chats.length;
  const meta = n ? tp("count.chats", n, { n: fmtInt(n) }) : "";
  const live = (collapsed && activeSession)
    ? '<span class="project-live' + (runningIn ? " running" : "") + '">' + icon(runningIn ? "loader" : "message", 13, runningIn ? "spin" : "") + '</span>'
    : "";
  return '<div class="project-item' + (open ? " open" : "") + (activeSession || draftHere ? " has-active" : "") + '" role="listitem" data-project="' + esc(p.id) + '">' +
    '<div class="project-row">' +
      '<button class="project-main" type="button" data-action="project-toggle" data-id="' + esc(p.id) + '" title="' + esc(p.path || p.name) + '" aria-expanded="' + (open ? "true" : "false") + '">' +
        '<span class="project-caret">' + icon(open ? "chevron-down" : "chevron-right", 13) + '</span>' +
        '<span class="project-ico">' + icon("folder", 15) + '</span>' +
        '<span class="project-name">' + esc(p.name) + '</span>' +
      '</button>' +
      '<span class="project-meta">' + live + (meta ? '<span class="project-count">' + esc(meta) + '</span>' : '') + '</span>' +
      '<span class="project-actions">' +
        '<button class="session-action project-add" type="button" data-action="project-new-chat" data-id="' + esc(p.id) + '" title="' + esc(t("projects.newChat")) + '" aria-label="' + esc(t("projects.newChatAria", { name: p.name })) + '">' + icon("plus", 15) + '</button>' +
        '<button class="session-action project-edit" type="button" data-action="project-edit" data-id="' + esc(p.id) + '" title="' + esc(t("projects.edit")) + '" aria-label="' + esc(t("projects.editAria", { name: p.name })) + '">' + icon("pencil", 13) + '</button>' +
        '<button class="session-action danger project-del" type="button" data-action="project-delete" data-id="' + esc(p.id) + '" title="' + esc(t("projects.delete")) + '" aria-label="' + esc(t("projects.deleteAria", { name: p.name })) + '">' + icon("trash", 13) + '</button>' +
      '</span>' +
    '</div>' +
    (open && inner ? '<div class="project-chats" role="list">' + inner + '</div>' : '') +
  '</div>';
}

// syncSidebarList patches a sidebar list in place, keyed by item id. Untouched
// rows keep their DOM nodes, so rebuilding the sidebar (session push, agent
// event, chat switch) never kills hover, focus, transitions or scroll position
// while the user is browsing the lists.
function syncSidebarList(container, items) {
  if (!container) return;
  const pool = new Map();
  for (const ch of Array.from(container.children)) {
    const key = ch.getAttribute ? (ch.getAttribute("data-side-key") || "") : "";
    if (key && !pool.has(key)) pool.set(key, ch);
    else ch.remove();
  }
  const nodes = new Array(items.length);
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    let node = pool.get(item.key) || null;
    if (node) pool.delete(item.key);
    if (!node || node._bivirSideSig !== item.sig) {
      const next = nodeFromHtml(item.html);
      if (!next) { nodes[i] = null; continue; }
      next.setAttribute("data-side-key", item.key);
      next._bivirSideSig = item.sig;
      if (node && node.parentNode === container) node.replaceWith(next);
      node = next;
    }
    nodes[i] = node;
  }
  for (const leftover of pool.values()) {
    if (leftover.parentNode === container) leftover.remove();
  }
  let cursor = container.firstElementChild;
  for (const node of nodes) {
    if (!node) continue;
    if (node === cursor) {
      cursor = cursor.nextElementSibling;
      continue;
    }
    container.insertBefore(node, cursor);
  }
}

function renderSidebar() {
  const app = document.getElementById("app");
  if (!app) return;
  app.classList.toggle("side-collapsed", S.sideCollapsed);
  const list = document.getElementById("session-list");
  const count = document.getElementById("session-count");
  const plist = document.getElementById("project-list");
  const pcount = document.getElementById("project-count");
  const chatsBlock = document.getElementById("chats-block");
  if (!list) return;
  const scroller = document.getElementById("side-scroll");
  const scrollTop = scroller ? scroller.scrollTop : 0;
  const projects = S.projects || [];
  const cur = S.cur;
  // Forget collapsed ids of projects that no longer exist.
  if (S.collapsedProjects && S.collapsedProjects.size) {
    let changed = false;
    for (const id of Array.from(S.collapsedProjects)) {
      if (!projectById(id)) { S.collapsedProjects.delete(id); changed = true; }
    }
    if (changed) saveProjectsCollapsed();
  }
  if (pcount) pcount.textContent = projects.length ? String(projects.length) : "";
  if (plist) {
    const projectItems = [];
    for (const p of projects) {
      const html = projectItemHtml(p, cur);
      projectItems.push({ key: "p:" + p.id, html: html, sig: html });
    }
    syncSidebarList(plist, projectItems);
  }
  const loose = ungroupedChats();
  // With projects present, an empty "Chats" block is hidden so the sidebar
  // stays tidy; with no projects it still shows the empty state.
  const showChats = loose.length > 0 || projects.length === 0;
  if (chatsBlock) chatsBlock.classList.toggle("hidden", !showChats);
  if (count) count.textContent = loose.length ? String(loose.length) : "";
  if (!loose.length) {
    const emptyHtml = '<div class="session-empty">' + esc(t("sidebar.empty")) + '</div>';
    syncSidebarList(list, [{ key: "empty", html: emptyHtml, sig: emptyHtml }]);
  } else {
    const sessionItems = [];
    for (const s of loose) {
      const html = sessionItemHtml(s, cur, false);
      sessionItems.push({ key: "s:" + s.id, html: html, sig: html });
    }
    syncSidebarList(list, sessionItems);
  }
  if (scroller && scroller.scrollTop !== scrollTop) scroller.scrollTop = scrollTop;
}

/* ==========================================================================
   Rendering — top bar
   ========================================================================== */

function renderTopbar() {
  const cur = S.cur;
  if (!cur) return;
  const titleEl = document.getElementById("chat-title");
  const title = cur.draft ? t("topbar.newChat") : (cur.title || t("topbar.untitled"));
  if (titleEl) { titleEl.textContent = title; titleEl.title = title; }
  if (typeof updateMaxButton === "function") updateMaxButton();
}

/* ==========================================================================
   Custom window title bar
   ========================================================================== */

let windowMaximized = false;

function updateMaxButton() {
  const iconEl = document.getElementById("ico-win-max");
  if (iconEl) iconEl.innerHTML = icon(windowMaximized ? "restore" : "square", 12);
  const btn = document.getElementById("win-toggle-btn");
  if (btn) {
    const label = windowMaximized ? t("win.restore") : t("win.maximize");
    btn.title = label;
    btn.setAttribute("aria-label", label);
  }
  document.documentElement.classList.toggle("win-maximized", windowMaximized);
}

async function windowControl(action) {
  try {
    const res = await Bivir.call("window.control", { action: action });
    if (res && typeof res.maximized === "boolean") {
      windowMaximized = res.maximized;
      updateMaxButton();
    }
    return res;
  } catch (_) {
    return null;
  }
}

function installWindowChrome() {
  const interactive = function (target) {
    return !!(target && target.closest && target.closest("button, a, input, textarea, select, [data-no-drag]"));
  };
  const dragZone = function (target) {
    return target && target.closest ? target.closest(".topbar, .side-head") : null;
  };
  document.addEventListener("mousedown", function (e) {
    if (e.button !== 0 || e.detail > 1) return;
    if (interactive(e.target) || !dragZone(e.target)) return;
    windowControl("drag");
  });
  document.addEventListener("dblclick", function (e) {
    if (interactive(e.target) || !dragZone(e.target)) return;
    windowControl("toggle_maximize");
  });
  // Invisible resize grips along the window edges. They trigger the native
  // Win32 resize loop through the bridge, so a frameless window stays resizable.
  if (!document.querySelector(".win-resize-n")) {
    const edges = ["n", "s", "e", "w", "ne", "nw", "se", "sw"];
    for (const edge of edges) {
      const grip = document.createElement("div");
      grip.className = "win-resize win-resize-" + edge;
      grip.setAttribute("aria-hidden", "true");
      grip.addEventListener("mousedown", function (ev) {
        if (ev.button !== 0) return;
        ev.preventDefault();
        ev.stopPropagation();
        if (windowMaximized) return;
        windowControl("resize:" + edge);
      });
      document.body.appendChild(grip);
    }
  }
  windowControl("state");
}

/* ==========================================================================
   Rendering — chat
   ========================================================================== */

function greetingKey() {
  const hour = new Date().getHours();
  if (hour >= 5 && hour < 12) return "welcome.greeting.morning";
  if (hour >= 12 && hour < 17) return "welcome.greeting.afternoon";
  if (hour >= 17 && hour < 23) return "welcome.greeting.evening";
  return "welcome.greeting.night";
}

function welcomeHtml() {
  return '<div class="welcome welcome-minimal">' +
    '<div class="welcome-glyph">' + logoGlyph(96) + '</div>' +
    '<h1>' + esc(t(greetingKey())) + '</h1>' +
  '</div>';
}

// Attachment payloads (image data URLs / text) are fetched lazily and cached
// in memory; session messages carry metadata only.
const ATT_CACHE = {};

function attSizeText(n) {
  n = Number(n) || 0;
  if (n <= 0) return "";
  if (n < 1024) return n + " B";
  if (n < 1024 * 1024) {
    const kb = n / 1024;
    return (kb < 10 ? kb.toFixed(1).replace(/\.0$/, "") : String(Math.round(kb))) + " KB";
  }
  return (n / (1024 * 1024)).toFixed(1).replace(/\.0$/, "") + " MB";
}

async function loadAttachmentData(id) {
  if (!id) return null;
  if (ATT_CACHE[id]) return ATT_CACHE[id];
  const res = await Bivir.call("attachments.data", { id: id });
  const entry = {
    url: res && res.data_url ? String(res.data_url) : "",
    text: res && typeof res.text === "string" ? res.text : "",
  };
  ATT_CACHE[id] = entry;
  return entry;
}

function userAttsHtml(m, index) {
  const list = Array.isArray(m.attachments) ? m.attachments : [];
  if (!list.length) return "";
  let imgs = "";
  let files = "";
  for (let k = 0; k < list.length; k++) {
    const a = list[k];
    if (!a || !a.id) continue;
    const name = a.name || "file";
    if (a.kind === "image") {
      const cached = ATT_CACHE[a.id];
      const src = cached && cached.url ? cached.url : "";
      imgs += '<button class="msg-att-img' + (src ? " loaded" : "") + '" type="button" data-action="open-attachment" data-id="' + esc(a.id) + '" data-index="' + index + '" data-att-index="' + k + '" title="' + esc(name) + '" aria-label="' + esc(t("attach.openImageAria", { name: name })) + '">' +
        (src ? '<img src="' + esc(src) + '" alt="' + esc(name) + '">' : '<span class="msg-att-ph">' + icon("image", 20) + '</span>') +
        '</button>';
    } else {
      files += '<button class="msg-att-file" type="button" data-action="open-attachment" data-id="' + esc(a.id) + '" data-index="' + index + '" data-att-index="' + k + '" title="' + esc(t("attach.openFileAria", { name: name })) + '">' +
        icon("file-text", 14) + '<span class="msg-att-name">' + esc(name) + '</span>' +
        (a.size ? '<span class="msg-att-size">' + esc(attSizeText(a.size)) + '</span>' : '') +
        '</button>';
    }
  }
  let out = "";
  if (imgs) out += '<div class="msg-atts-imgs">' + imgs + '</div>';
  if (files) out += '<div class="msg-atts-files">' + files + '</div>';
  return out ? '<div class="msg-atts">' + out + '</div>' : "";
}

// hydrateChatImages fetches image payloads for newly rendered bubbles and
// fills their thumbnails without touching the rest of the message DOM.
function hydrateChatImages() {
  const nodes = document.querySelectorAll("#chat-inner .msg-att-img:not(.loaded)");
  for (const el of nodes) {
    const id = el.getAttribute("data-id") || "";
    if (!id || el.dataset.loading === "1") continue;
    el.dataset.loading = "1";
    loadAttachmentData(id).then(function (data) {
      delete el.dataset.loading;
      if (!data || !data.url) return;
      el.innerHTML = '<img src="' + esc(data.url) + '" alt="' + esc(el.title || "") + '">';
      el.classList.add("loaded");
    }).catch(function () { delete el.dataset.loading; });
  }
}

function userMsgHtml(m, index, cls, animIndex) {
  const time = m.created_at ? '<span>' + esc(shortTime(m.created_at)) + '</span>' : '';
  const extra = cls ? ' class="msg user' + cls + '"' : ' class="msg user"';
  const style = cls ? ' style="--i:' + animIndex + '"' : '';
  const hasText = !!(m.content && String(m.content).trim());
  const atts = userAttsHtml(m, index);
  const copy = hasText
    ? '<button class="msg-copy" type="button" data-action="copy-msg" data-index="' + index + '" title="' + esc(t("msg.copyMessageTitle")) + '">' + icon("copy", 12) + '<span>' + esc(t("common.copy")) + '</span></button>'
    : '';
  return '<div' + extra + ' data-msg="' + index + '"' + style + '>' +
    (atts ? '<div class="msg-atts-wrap">' + atts + '</div>' : '') +
    (hasText ? '<div class="bubble">' + esc(m.content || "") + '</div>' : '') +
    '<div class="msg-foot">' + time + copy +
    '</div></div>';
}

function assistantMsgHtml(cur, m, index, calls, results, cls, animIndex) {
  const time = m.created_at ? '<span>' + esc(shortTime(m.created_at)) + '</span>' : '';
  const copy = m.content
    ? '<button class="msg-copy" type="button" data-action="copy-msg" data-index="' + index + '" title="' + esc(t("msg.copyReplyTitle")) + '">' + icon("copy", 12) + '<span>' + esc(t("common.copy")) + '</span></button>'
    : '';
  let body = '<div class="msg-head"><b>bivir</b>' + time + copy + '</div>';
  if (m.reasoning) {
    const tag = clipStr(m.reasoning.replace(/\s+/g, " ").trim(), 64);
    body += '<details class="reason"><summary>' + icon("chevron-right", 13) +
      '<span>' + esc(t("msg.reasoning")) + '</span><span class="reason-tag">' + esc(tag) + '</span></summary>' +
      '<div class="reason-body md">' + BivirMD.render(m.reasoning) + '</div></details>';
  }
  if (m.content) body += '<div class="md">' + BivirMD.render(m.content) + '</div>';
  if (calls && calls.length) {
    let tools = "";
    for (const tc of calls) {
      if (!tc || !tc.id) continue;
      tools += toolCardHtml(cur, tc.id, tc, results[tc.id] || null);
    }
    if (tools) body += '<div class="tools">' + tools + '</div>';
  }
  if (m.error) {
    body += '<div class="msg-error">' + icon("alert", 16) + '<div><b>' + esc(t("msg.errorTitle")) + '</b>' + esc(localizeError(m.error)) + '</div></div>';
  }
  const extra = cls ? ' class="msg assistant' + cls + '"' : ' class="msg assistant"';
  const style = cls ? ' style="--i:' + animIndex + '"' : '';
  return '<div' + extra + ' data-msg="' + index + '"' + style + '><div class="avatar">' + logoGlyph(28) + '</div>' +
    '<div class="msg-body">' + body + '</div></div>';
}

function hashStr(s) {
  let h = 5381;
  for (let i = 0; i < s.length; i++) h = ((h << 5) + h + s.charCodeAt(i)) | 0;
  return (h >>> 0).toString(36) + ":" + s.length;
}

function nodeFromHtml(html) {
  const tpl = document.createElement("template");
  tpl.innerHTML = String(html || "").trim();
  return tpl.content.firstElementChild;
}

// withFreshClass marks a newly appended message so only fresh nodes play the
// entrance animation; existing nodes are never re-animated.
function withFreshClass(html, animIndex) {
  return String(html).replace(/^<div class="msg (user|assistant)"/, '<div class="msg $1 msg-new" style="--i:' + (animIndex || 0) + '"');
}

// toolCardSig fingerprints the inputs toolCardHtml renders. Comparing it is
// much cheaper than rebuilding every tool card's HTML (and avoids touching the
// markdown renderer on unrelated transcript updates).
function toolCardSig(view, callId, tc, toolMsg) {
  const st = view.tools[callId] || {};
  const name = st.name || (tc && tc.name) || (toolMsg && toolMsg.tool_name) || "";
  const args = st.args || (tc && tc.args) || "";
  const summary = st.summary || toolSummary(name, args);
  const status = st.status || (toolMsg ? statusFromToolMsg(toolMsg) : "queued");
  const meta = st.meta || (toolMsg && toolMsg.meta) || null;
  let output = st.output || "";
  if (!output && toolMsg && toolMsg.content) output = toolMsg.content;
  const duration = st.duration || (toolMsg && Number(toolMsg.duration_ms)) || 0;
  const open = openTools.has(callId);
  return hashStr(JSON.stringify([name, args, summary, status, meta, output, duration, open]));
}

// buildChatBlocks turns the transcript into top-level message blocks: a user
// bubble, or an assistant reply together with its tool cards/results. HTML is
// rendered lazily by blockHtml only for blocks whose signature changed.
function buildChatBlocks(cur) {
  const msgs = cur.messages || [];
  const blocks = [];
  let i = 0;
  while (i < msgs.length) {
    const m = msgs[i];
    if (!m) { i++; continue; }
    if (m.role === "user") {
      const sig = hashStr(JSON.stringify([i, m.created_at || 0, m.content || "", m.attachments || null]));
      blocks.push({ idx: i, kind: "user", msg: m, html: null, sig: sig });
      i++;
      continue;
    }
    if (m.role === "assistant") {
      const calls = Array.isArray(m.tool_calls) ? m.tool_calls : [];
      const ids = {};
      for (const tc of calls) if (tc && tc.id) ids[tc.id] = true;
      const results = {};
      let j = i + 1;
      while (j < msgs.length && msgs[j] && msgs[j].role === "tool") {
        if (!calls.length || ids[msgs[j].tool_call_id]) results[msgs[j].tool_call_id] = msgs[j];
        j++;
      }
      const head = JSON.stringify([i, m.created_at || 0, m.content || "", m.reasoning || "", m.error || ""]);
      const tools = [];
      const tcById = {};
      const msgById = {};
      const seen = {};
      for (const tc of calls) {
        if (!tc || !tc.id || seen[tc.id]) continue;
        seen[tc.id] = true;
        tcById[tc.id] = tc;
        const toolMsg = results[tc.id] || null;
        msgById[tc.id] = toolMsg;
        tools.push({ id: tc.id, sig: toolCardSig(cur, tc.id, tc, toolMsg) });
      }
      let sig = hashStr(head);
      for (const t of tools) sig += "|" + t.id + ":" + t.sig;
      blocks.push({
        idx: i, kind: "assistant", msg: m, calls: calls, results: results,
        baseSig: hashStr(head), tools: tools, tcById: tcById, msgById: msgById,
        html: null, sig: sig,
      });
      i = j;
      continue;
    }
    i++;
  }
  return blocks;
}

// blockHtml renders (and memoizes) the full HTML of one transcript block.
function blockHtml(cur, block) {
  if (block.html == null) {
    block.html = block.kind === "user"
      ? userMsgHtml(block.msg, block.idx, "", 0)
      : assistantMsgHtml(cur, block.msg, block.idx, block.calls, block.results, "", 0);
  }
  return block.html;
}

function applyBlockMeta(node, block) {
  if (!node) return;
  node.dataset.sig = block.sig;
  if (block.kind === "assistant") {
    node._bivirBase = block.baseSig;
    const map = {};
    for (const t of block.tools) map[t.id] = t.sig;
    node._bivirTools = map;
  }
}

// patchAssistantNode updates an existing assistant block in place. When only
// tool cards changed, only those cards are replaced — the reasoning panel,
// reply text and untouched cards (including hover/open state) stay untouched.
function patchAssistantNode(node, cur, block) {
  if (node._bivirBase !== block.baseSig || !node.querySelector(".msg-body")) {
    const next = nodeFromHtml(blockHtml(cur, block));
    applyBlockMeta(next, block);
    node.replaceWith(next);
    return;
  }
  const body = node.querySelector(".msg-body");
  let wrap = body.querySelector(":scope > .tools");
  const prev = node._bivirTools || {};
  const nextMap = {};
  for (const t of block.tools) {
    nextMap[t.id] = t.sig;
    if (prev[t.id] === t.sig) continue;
    const html = toolCardHtml(cur, t.id, block.tcById[t.id] || null, block.msgById[t.id] || null);
    const sel = '.tool[data-tool="' + cssEscape(t.id) + '"]';
    const existing = wrap ? wrap.querySelector(sel) : null;
    if (existing) {
      const card = nodeFromHtml(html);
      existing.replaceWith(card);
      continue;
    }
    if (!wrap) {
      wrap = document.createElement("div");
      wrap.className = "tools";
      const errEl = body.querySelector(":scope > .msg-error");
      if (errEl) body.insertBefore(wrap, errEl); else body.appendChild(wrap);
    }
    const card = nodeFromHtml(html);
    // Keep the original call order when a card is added later.
    let anchor = null;
    let seenThis = false;
    for (const other of block.tools) {
      if (other.id === t.id) { seenThis = true; continue; }
      if (!seenThis) continue;
      const el = wrap.querySelector('.tool[data-tool="' + cssEscape(other.id) + '"]');
      if (el) { anchor = el; break; }
    }
    if (anchor) wrap.insertBefore(card, anchor); else wrap.appendChild(card);
  }
  const rendered = wrap ? wrap.querySelectorAll(".tool").length : 0;
  if (rendered !== block.tools.length) {
    const next = nodeFromHtml(blockHtml(cur, block));
    applyBlockMeta(next, block);
    node.replaceWith(next);
    return;
  }
  node.dataset.sig = block.sig;
  node._bivirTools = nextMap;
}

function resetLiveBlock(lb) {
  if (!lb) return;
  if (lb.firstChild || lb.dataset.skel === "1") {
    lb.innerHTML = "";
    delete lb.dataset.skel;
  }
}

function renderChat(opts) {
  const cur = S.cur;
  const inner = document.getElementById("chat-inner");
  const chat = document.getElementById("chat");
  if (!cur || !inner || !chat) return;
  const keepScroll = !!(opts && opts.keepScroll);
  const pinned = keepScroll ? isNearBottom() : true;
  const msgs = cur.messages || [];
  const empty = msgs.length === 0 && !cur.running;
  inner.classList.toggle("is-welcome", empty);
  const key = cur.draft ? "__draft" : (cur.id || "__none");
  const prev = S.chat.rendered;
  const sameSession = !!(prev && prev.key === key);
  const prevCount = sameSession && !prev.welcome ? prev.count : 0;

  if (empty) {
    if (!sameSession || !prev.welcome || !inner.querySelector(".welcome")) {
      inner.innerHTML = welcomeHtml();
    }
    S.chat.rendered = { key: key, count: 0, welcome: true };
    updateScrollDown();
    return;
  }

  const blocks = buildChatBlocks(cur);
  const live = document.getElementById("live-block");
  const fullRebuild = !sameSession || !!prev.welcome || !live || live.dataset.built !== "1";

  if (fullRebuild) {
    let html = "";
    let animStep = 0;
    const nextAnim = function () { return Math.min(animStep++, 9); };
    // Only messages appended to the session already on screen animate in.
    // Switching chats or rebuilding a transcript renders it fully visible at
    // once so nothing lags, flashes or shifts while the user browses.
    const animateFresh = sameSession;
    for (const b of blocks) {
      const fresh = animateFresh && b.idx >= prevCount;
      html += fresh ? withFreshClass(blockHtml(cur, b), nextAnim()) : blockHtml(cur, b);
    }
    html += '<div id="live-block" class="live-block"></div>';
    inner.innerHTML = html;
    const nodes = inner.querySelectorAll(":scope > [data-msg]");
    for (let k = 0; k < nodes.length && k < blocks.length; k++) applyBlockMeta(nodes[k], blocks[k]);
    const lb = inner.querySelector("#live-block");
    if (lb) lb.dataset.built = "1";
    S.chat.rendered = { key: key, count: msgs.length, welcome: false };
    if (cur.running) updateLiveBlock(); else resetLiveBlock(lb);
    hydrateChatImages();
    if (pinned) scrollToBottom(); else updateScrollDown();
    return;
  }

  // Incremental reconciliation: untouched message nodes and the live block
  // stay in the DOM, so hover, open reasoning/tool panels and scroll survive.
  const liveBlock = live;
  const existingByIdx = {};
  for (const child of Array.from(inner.children)) {
    if (child === liveBlock) continue;
    if (child.hasAttribute && child.hasAttribute("data-msg")) {
      existingByIdx[child.getAttribute("data-msg")] = child;
    } else {
      child.remove();
    }
  }
  let animStep = 0;
  const nextAnim = function () { return Math.min(animStep++, 9); };
  for (const b of blocks) {
    const idxKey = String(b.idx);
    let node = existingByIdx[idxKey];
    delete existingByIdx[idxKey];
    if (!node) {
      node = nodeFromHtml(withFreshClass(blockHtml(cur, b), nextAnim()));
      applyBlockMeta(node, b);
      inner.insertBefore(node, liveBlock);
      continue;
    }
    if (node.dataset.sig !== b.sig) {
      if (b.kind === "assistant" && node.classList.contains("assistant")) {
        const patched = patchAssistantNode(node, cur, b);
        // patchAssistantNode may have replaced the node; re-read it for ordering.
        node = inner.querySelector(':scope > [data-msg="' + b.idx + '"]') || patched || node;
      } else {
        const next = nodeFromHtml(blockHtml(cur, b));
        applyBlockMeta(next, b);
        inner.replaceChild(next, node);
      }
    }
  }
  for (const k of Object.keys(existingByIdx)) {
    const n = existingByIdx[k];
    if (n && n.parentNode === inner) n.remove();
  }
  // Keep the message blocks in transcript order and the live block last.
  let cursor = inner.firstElementChild;
  for (const b of blocks) {
    const node = inner.querySelector(':scope > [data-msg="' + b.idx + '"]');
    if (!node) continue;
    if (node === cursor) {
      cursor = cursor.nextElementSibling;
      continue;
    }
    inner.insertBefore(node, cursor || liveBlock);
  }
  if (liveBlock.parentNode !== inner || inner.lastElementChild !== liveBlock) {
    inner.appendChild(liveBlock);
  }
  if (liveBlock.dataset.built !== "1") liveBlock.dataset.built = "1";
  S.chat.rendered = { key: key, count: msgs.length, welcome: false };
  if (cur.running) updateLiveBlock(); else resetLiveBlock(liveBlock);
  hydrateChatImages();
  if (pinned) scrollToBottom(); else updateScrollDown();
}

function renderChatAndChrome(opts) {
  renderChat(opts);
  renderTopbar();
  renderSidebar();
  renderComposerState();
}

// ---------------------------------------------------------------------------
// Tool cards
// ---------------------------------------------------------------------------

const TOOL_STATUS_ICON = { queued: "loader", running: "loader", approval: "flag", done: "check", error: "x", denied: "ban", cancelled: "ban" };

function toolStatusText(status) {
  const keys = { queued: "queued", running: "running", approval: "approval", done: "done", error: "error", denied: "denied", cancelled: "cancelled" };
  return keys[status] ? t("tool.status." + keys[status]) : status;
}

function trimToolOutput(output, meta) {
  let s = String(output || "").replace(/\r\n/g, "\n");
  const code = metaInt(meta, "exit_code");
  if (code !== null && code !== 0) s = s.replace(/\n\n\[exit code -?\d+\]\s*$/, "");
  return s.replace(/\s+$/, "");
}

function prettyArgs(args, argsObj) {
  if (argsObj && Object.keys(argsObj).length) {
    try { return JSON.stringify(argsObj, null, 2); } catch (_) { /* fallthrough */ }
  }
  if (typeof args === "string" && args.trim()) {
    try { return JSON.stringify(JSON.parse(args), null, 2); } catch (_) { return args; }
  }
  return "";
}

function diffHtml(diff, meta, path) {
  const added = metaInt(meta, "added");
  const removed = metaInt(meta, "removed");
  const lines = metaInt(meta, "lines");
  let plus = added;
  if (plus === null && metaBool(meta, "created") && lines !== null) plus = lines;
  let rows = "";
  for (const d of diff) {
    if (!d) continue;
    const cls = d.t === "+" ? "add" : d.t === "-" ? "del" : "ctx";
    const sign = cls === "add" ? "+" : cls === "del" ? "−" : " ";
    rows += '<div class="diff-row ' + cls + '"><span class="diff-sign">' + sign + '</span>' +
      '<span class="diff-text">' + (esc(d.s || "") || " ") + '</span></div>';
  }
  let head = '<div class="diff-head">';
  if (path) head += '<span class="path">' + esc(path) + '</span>';
  if (plus !== null) head += '<span class="add">+' + plus + '</span>';
  if (removed !== null) head += '<span class="del">−' + removed + '</span>';
  if (metaBool(meta, "diff_truncated")) head += '<span>' + esc(t("tool.diffTruncated")) + '</span>';
  head += '</div>';
  return '<div class="diff">' + head + '<div class="diff-lines">' + (rows || '<div class="diff-empty">' + esc(t("tool.diffEmpty")) + '</div>') + '</div></div>';
}

function toolBodyHtml(name, args, argsObj, status, meta, output) {
  const parts = [];
  if (status === "approval") parts.push('<div class="tool-note warn">' + icon("flag", 13) + '<span>' + esc(t("tool.note.approval")) + '</span></div>');
  if (status === "denied") parts.push('<div class="tool-note">' + icon("ban", 13) + '<span>' + esc(t("tool.note.denied")) + '</span></div>');
  if (status === "cancelled") parts.push('<div class="tool-note">' + icon("ban", 13) + '<span>' + esc(t("tool.note.cancelled")) + '</span></div>');

  const isBash = name === "bash";
  if (isBash) {
    const cmd = String(argsObj && argsObj.command != null ? argsObj.command : "").replace(/\r\n/g, "\n");
    if (cmd) parts.push('<div class="tool-cmd"><span class="prompt">$</span><span>' + esc(cmd) + '</span></div>');
  }

  const diff = meta && Array.isArray(meta.diff) ? meta.diff : null;
  let hasOutput = false;
  if ((name === "edit_file" || name === "write_file") && diff) {
    parts.push(diffHtml(diff, meta || {}, (argsObj && argsObj.path) || (meta && meta.path) || ""));
    hasOutput = true;
  } else if (output && status !== "denied" && status !== "cancelled" && status !== "approval") {
    const text = trimToolOutput(output, meta);
    if (text) {
      parts.push('<pre class="tool-out">' + esc(text) + '</pre>');
      hasOutput = true;
    }
  }

  if (!isBash) {
    const pretty = prettyArgs(args, argsObj);
    if (pretty) {
      const open = !hasOutput && status !== "done" && status !== "error";
      parts.push('<details class="tool-args"' + (open ? " open" : "") + '><summary>' + esc(t("tool.args")) + '</summary><pre>' + esc(pretty) + '</pre></details>');
    }
  }
  return parts.join("");
}

function toolCardHtml(view, callId, tc, toolMsg) {
  const st = view.tools[callId] || {};
  const name = st.name || (tc && tc.name) || (toolMsg && toolMsg.tool_name) || "";
  const args = st.args || (tc && tc.args) || "";
  const argsObj = parseArgs(args);
  const summary = st.summary || toolSummary(name, args);
  const status = st.status || (toolMsg ? statusFromToolMsg(toolMsg) : "queued");
  const meta = st.meta || (toolMsg && toolMsg.meta) || null;
  let output = st.output || "";
  if (!output && toolMsg && toolMsg.content) output = toolMsg.content;
  const duration = st.duration || (toolMsg && Number(toolMsg.duration_ms)) || 0;
  const info = toolInfo(name);
  const open = openTools.has(callId);
  const metaText = toolMetaText(name, { meta: meta, duration: duration });
  const stateIcon = TOOL_STATUS_ICON[status] || "circle";
  const stateTitle = toolStatusText(status);
  const target = summary || "";
  const body = toolBodyHtml(name, args, argsObj, status, meta, output);
  return '<div class="tool" data-status="' + esc(status) + '" data-open="' + (open ? "1" : "0") + '" data-tool="' + esc(callId) + '">' +
    '<button class="tool-head" type="button" data-action="toggle-tool" data-tool="' + esc(callId) + '" aria-expanded="' + (open ? "true" : "false") + '" title="' + esc(summary ? summary + " — " + stateTitle : stateTitle) + '">' +
      '<span class="tool-ico">' + icon(info.icon, 14) + '</span>' +
      '<span class="tool-verb">' + esc(info.verb) + '</span>' +
      '<span class="tool-target">' + esc(target) + '</span>' +
      (metaText ? '<span class="tool-meta">' + esc(metaText) + '</span>' : '') +
      '<span class="tool-state" title="' + esc(stateTitle) + '">' + icon(stateIcon, 14) + '</span>' +
      icon("chevron-right", 14, "tool-chev") +
    '</button>' +
    '<div class="tool-body"><div class="tool-body-in"><div class="tool-body-pad">' + body + '</div></div></div>' +
  '</div>';
}

// ---------------------------------------------------------------------------
// Live (streaming) block
// ---------------------------------------------------------------------------

function renderStreamingMd(text) {
  let html = BivirMD.render(text);
  if (/<\/p>\s*$/.test(html)) return html.replace(/<\/p>\s*$/, '<span class="caret"></span></p>');
  if (/<\/(li|h[1-6]|blockquote)>\s*$/.test(html)) return html.replace(/<\/(li|h[1-6]|blockquote)>\s*$/, function (m) { return m + '<span class="caret"></span>'; });
  return html + '<span class="caret"></span>';
}

let liveReasonTimer = 0;
let liveReasonLast = 0;

// The live block skeleton is created once per run. Streaming updates only
// patch the parts that changed, so the reasoning panel keeps its open state,
// scroll position and hover state instead of being rebuilt on every token.
function ensureLiveSkeleton(lb) {
  if (lb.dataset.skel === "1" && lb.firstElementChild) return;
  lb.dataset.skel = "1";
  lb.innerHTML = '<div class="msg assistant live"><div class="avatar">' + logoGlyph(28) + '</div>' +
    '<div class="msg-body">' +
      '<div class="live-retry"></div>' +
      '<details class="reason hidden" open><summary>' + icon("chevron-right", 13) +
        '<span>' + esc(t("msg.reasoning")) + '</span></summary>' +
        '<div class="reason-body md"></div></details>' +
      '<div class="hint-chips hidden"></div>' +
      '<div class="live-text md hidden"></div>' +
    '</div></div>';
  const rb = lb.querySelector(".reason-body");
  const rd = lb.querySelector("details.reason");
  rb.addEventListener("scroll", function () {
    const near = rb.scrollHeight - rb.scrollTop - rb.clientHeight < 28;
    rb.dataset.follow = near ? "1" : "0";
  });
  // Re-render deferred updates when the reader re-opens the panel or moves
  // the pointer away; while hovered the panel is left untouched (no flicker).
  rd.addEventListener("toggle", function () {
    const c = S.cur;
    if (rd.open && c && c.running) {
      // Render the latest text once right when the panel opens, even though
      // the pointer is still over it; streaming updates after that pause
      // again while hovered so the content never flickers.
      const rb2 = rd.querySelector(".reason-body");
      rd.dataset.stale = "";
      if (rb2) { rb2.dataset.len = ""; rb2.dataset.follow = "1"; }
      renderLiveReasoning(rd, (c.partial && c.partial.reasoning) || "");
      updateLiveBlock();
    }
  });
  rd.addEventListener("mouseleave", function () {
    const c = S.cur;
    if (c && c.running) updateLiveBlock();
  });
}

function renderLiveRetry(slot, r) {
  const secs = r ? Math.max(1, Math.round((Number(r.wait_ms) || 0) / 1000)) : 0;
  const sig = r ? [r.attempt || 1, r.max || 1, secs, r.error || ""].join("|") : "";
  if (slot.dataset.sig === sig) return;
  slot.dataset.sig = sig;
  if (!r) { slot.innerHTML = ""; return; }
  slot.innerHTML = '<div class="retry-banner" role="status">' +
    '<span class="retry-ico">' + icon("rotate-ccw", 14, "spin") + '</span>' +
    '<div class="retry-text"><b>' + esc(t("live.retrying", { attempt: r.attempt || 1, max: r.max || 1, sec: secs })) + '</b>' +
    (r.error ? '<span>' + esc(t("live.retryError", { error: clipStr(localizeError(r.error), 180) })) + '</span>' : '') +
    '</div></div>';
}

function renderLiveReasoning(rd, text) {
  const rb = rd.querySelector(".reason-body");
  if (!text) {
    if (!rd.classList.contains("hidden")) {
      rd.classList.add("hidden");
      rd.open = true;
      rb.innerHTML = "";
      rb.dataset.len = "";
      rb.dataset.follow = "1";
    }
    return;
  }
  if (rd.classList.contains("hidden")) {
    rd.classList.remove("hidden");
    rd.open = true;
    rb.dataset.follow = "1";
    rb.dataset.len = "";
  }
  if (!rd.open) { rd.dataset.stale = "1"; return; }
  if (rb.dataset.len === String(text.length)) return;
  rb.dataset.len = String(text.length);
  rd.dataset.stale = "";
  // Keep the reader's position when they scrolled up; otherwise follow the
  // newest reasoning text so the panel never looks frozen.
  const follow = rb.dataset.follow !== "0";
  const prevTop = rb.scrollTop;
  rb.innerHTML = BivirMD.render(text);
  rb.scrollTop = follow ? rb.scrollHeight : prevTop;
}

function updateLiveBlock() {
  const cur = S.cur;
  const lb = document.getElementById("live-block");
  if (!cur || !lb || !cur.running) return;
  ensureLiveSkeleton(lb);
  const p = cur.partial || emptyPartial();

  renderLiveRetry(lb.querySelector(".live-retry"), cur.retry || null);

  const rd = lb.querySelector("details.reason");
  const rb = rd.querySelector(".reason-body");
  const reasoning = p.reasoning || "";
  if (!reasoning) {
    renderLiveReasoning(rd, "");
  } else if (rd.open) {
    const needShow = rd.classList.contains("hidden");
    if (needShow || (rb.dataset.len !== String(reasoning.length) && rd.dataset.stale !== "1")) {
      const now = Date.now();
      const hoverHold = !needShow && !!(rd.matches && rd.matches(":hover"));
      if (needShow || (!hoverHold && now - liveReasonLast >= 90)) {
        liveReasonLast = now;
        renderLiveReasoning(rd, reasoning);
      } else if (!hoverHold && !liveReasonTimer) {
        liveReasonTimer = setTimeout(function () {
          liveReasonTimer = 0;
          const c = S.cur;
          if (c && c.running) updateLiveBlock();
        }, 90);
      }
    }
  } else if (rb.dataset.len !== String(reasoning.length) || rb.dataset.len === "") {
    // Collapsed by the reader while text is still streaming: keep the state
    // stale so the toggle handler renders the full text when reopened.
    if (!rd.classList.contains("hidden")) rd.dataset.stale = "1";
  }

  const chipsWrap = lb.querySelector(".hint-chips");
  const tools = p.tools || [];
  const toolsSig = tools.join(",");
  if (chipsWrap.dataset.sig !== toolsSig) {
    chipsWrap.dataset.sig = toolsSig;
    if (tools.length) {
      let chips = "";
      for (const n of tools) chips += '<span class="hint-chip pulse">' + icon(toolIcon(n), 13) + '<span>' + esc(toolVerb(n)) + '</span></span>';
      chipsWrap.innerHTML = chips;
      chipsWrap.classList.remove("hidden");
    } else {
      chipsWrap.innerHTML = "";
      chipsWrap.classList.add("hidden");
    }
  }

  const textWrap = lb.querySelector(".live-text");
  const text = p.text || "";
  if (textWrap.dataset.text !== text) {
    textWrap.dataset.text = text;
    if (text) {
      textWrap.innerHTML = renderStreamingMd(text);
      textWrap.classList.remove("hidden");
    } else {
      textWrap.innerHTML = "";
      textWrap.classList.add("hidden");
    }
  }
}

function scheduleLiveRender() {
  if (S.streamRaf) return;
  S.streamRaf = requestAnimationFrame(function () {
    S.streamRaf = 0;
    const cur = S.cur;
    const inner = document.getElementById("chat-inner");
    if (!cur || !inner || !cur.running) return;
    if (inner.classList.contains("is-welcome")) {
      renderChat({ keepScroll: true });
      return;
    }
    const pinned = isNearBottom();
    let lb = document.getElementById("live-block");
    if (!lb) {
      lb = document.createElement("div");
      lb.id = "live-block";
      lb.className = "live-block";
      inner.appendChild(lb);
    }
    updateLiveBlock();
    if (pinned) scrollToBottom(); else updateScrollDown();
  });
}

/* ==========================================================================
   Scrolling
   ========================================================================== */

function isNearBottom() {
  const chat = document.getElementById("chat");
  if (!chat) return true;
  return chat.scrollHeight - chat.scrollTop - chat.clientHeight < 90;
}

function scrollToBottom() {
  const chat = document.getElementById("chat");
  if (!chat) return;
  chat.scrollTop = chat.scrollHeight;
  updateScrollDown();
}

function updateScrollDown() {
  const btn = document.getElementById("scroll-down");
  const chat = document.getElementById("chat");
  if (!btn || !chat) return;
  const show = !isNearBottom() && S.cur && (S.cur.messages.length > 0 || S.cur.running);
  btn.classList.toggle("show", !!show);
}

/* ==========================================================================
   Rendering — composer
   ========================================================================== */

function autoGrowInput() {
  const input = document.getElementById("input");
  if (!input) return;
  input.style.height = "auto";
  input.style.height = Math.min(Math.max(input.scrollHeight, 36), 208) + "px";
}

function currentWorkspacePath() {
  const ws = (S.cur && S.cur.workspace) || (S.app && S.app.workspace) || "";
  return String(ws || "");
}

function pathBaseName(p) {
  const s = String(p || "").replace(/[\\/]+$/, "");
  if (!s) return "";
  const i = Math.max(s.lastIndexOf("\\"), s.lastIndexOf("/"));
  return i >= 0 ? s.slice(i + 1) : s;
}

function renderComposerState() {
  const cur = S.cur;
  if (!cur) return;
  const input = document.getElementById("input");
  const btn = document.getElementById("send-btn");
  const running = !!cur.running;
  const hasAtts = S.attach.items.length > 0;
  const hasText = !!(input && input.value.trim());
  const canSend = !S.sending && S.attach.reading === 0 && (hasText || hasAtts);
  if (btn) {
    btn.classList.toggle("stop", running);
    btn.classList.toggle("idle", !running && !canSend);
    btn.innerHTML = icon(running ? "stop" : "arrow-up", running ? 14 : 18);
    btn.title = running ? t("composer.stopTitle") : (S.sending ? t("composer.sending") : t("composer.sendTitle"));
    btn.setAttribute("aria-label", running ? t("composer.stopTitle") : t("composer.sendAria"));
  }
  renderAttachTray();
  const attachCount = document.getElementById("attach-count");
  if (attachCount) {
    attachCount.classList.toggle("hidden", !hasAtts);
    attachCount.textContent = String(S.attach.items.length);
  }
  const attachBtn = document.getElementById("attach-btn");
  if (attachBtn) {
    const active = hasAtts || S.attach.reading > 0;
    attachBtn.classList.toggle("has-files", active);
    attachBtn.title = hasAtts ? t("composer.attachTitleCount", { n: S.attach.items.length }) : t("composer.attachTitle");
  }
  if (input) {
    input.placeholder = running ? t("composer.placeholderRunning") : t("composer.placeholder");
  }
  const chips = document.getElementById("skill-chips");
  if (chips) {
    let html = "";
    const attached = cur.skills || [];
    for (const id of attached) {
      const sk = skillById(id);
      if (!sk) continue;
      html += '<span class="chip" title="' + esc(sk.name) + '">' + icon("sparkles", 12) +
        '<span>' + esc(sk.name) + '</span>' +
        '<button class="chip-x" type="button" data-action="detach-skill" data-id="' + esc(id) + '" title="' + esc(t("composer.detachSkill")) + '" aria-label="' + esc(t("composer.detachSkillAria", { name: sk.name })) + '">' + icon("x", 11) + '</button></span>';
    }
    chips.innerHTML = html;
  }
  const badge = document.getElementById("skills-count");
  const n = (cur.skills || []).length;
  if (badge) { badge.classList.toggle("hidden", n === 0); badge.textContent = String(n); }
  const skillsBtn = document.getElementById("skills-btn");
  if (skillsBtn) {
    skillsBtn.title = n ? t("composer.skillsBtnTitleCount", { n: n }) : t("composer.skillsBtnTitle");
    skillsBtn.setAttribute("aria-label", t("composer.skillsBtnTitle"));
  }
  const usageBtn = document.getElementById("fab-usage-btn");
  const usageCount = document.getElementById("fab-usage-count");
  const usageTotalNow = usageTotal(cur.usage);
  if (usageCount) usageCount.textContent = usageCompact(usageTotalNow);
  if (usageBtn) {
    usageBtn.classList.toggle("has-usage", usageTotalNow > 0);
    const u = cur.usage || {};
    const inN = Math.max(0, Number(u.input) || 0);
    const outN = Math.max(0, Number(u.output) || 0);
    const ut = usageTotalNow > 0
      ? (inN > 0
        ? t("usage.fabTitleCached", { input: fmtInt(inN), output: fmtInt(outN), percent: usageCachePctText(u) })
        : t("usage.fabTitle", { input: fmtInt(inN), output: fmtInt(outN) }))
      : t("usage.title");
    usageBtn.title = ut;
    usageBtn.setAttribute("aria-label", ut);
  }
  const permBtn = document.getElementById("perm-btn");
  if (permBtn) {
    const mode = S.config.permission_mode || "ask";
    const m = permMode(mode);
    permBtn.setAttribute("data-mode", mode);
    permBtn.innerHTML = icon(m.icon, 17);
    const label = t("perm.btnTitle", { mode: m.label });
    permBtn.title = label;
    permBtn.setAttribute("aria-label", label);
    permBtn.classList.toggle("open", !!(ui.popover && ui.popover.type === "perm"));
    permBtn.setAttribute("aria-expanded", ui.popover && ui.popover.type === "perm" ? "true" : "false");
  }
  const voiceBtn = document.getElementById("voice-btn");
  if (voiceBtn) {
    const active = !!S.voice.active;
    const transcribing = active && !!S.voice.transcribing;
    voiceBtn.classList.toggle("recording", active && !transcribing);
    voiceBtn.classList.toggle("transcribing", transcribing);
    voiceBtn.disabled = !!S.voice.starting;
    voiceBtn.setAttribute("aria-pressed", active ? "true" : "false");
    voiceBtn.innerHTML = icon(transcribing ? "loader" : (active ? "mic-off" : "mic"), 17, transcribing ? "spin" : "");
    const label = transcribing
      ? (S.voice.downloading ? t("voice.preparing", { progress: Math.max(0, Math.min(100, Number(S.voice.progress) || 0)) }) : t("voice.transcribing"))
      : (active ? t("voice.recordingTitle") : t("voice.btnTitle"));
    voiceBtn.title = label;
    voiceBtn.setAttribute("aria-label", label);
  }
  if (ui.popover && ui.popover.type === "usage") {
    const pop = document.querySelector("#popover-root .popover");
    if (pop) pop.innerHTML = usagePopoverHtml();
  }
  const wsPath = currentWorkspacePath();
  const folderBtn = document.getElementById("composer-folder-btn");
  const folderLabel = document.getElementById("folder-pick-label");
  if (folderLabel) folderLabel.textContent = pathBaseName(wsPath) || "—";
  if (folderBtn) {
    folderBtn.title = t("composer.folderTitlePath", { path: wsPath });
    folderBtn.setAttribute("aria-label", t("composer.folderTitle"));
    folderBtn.classList.toggle("busy", running);
  }
  const modelBtn = document.getElementById("composer-model-btn");
  const modelLabel = document.getElementById("model-pick-label");
  const prov = providerById(cur.provider);
  const provName = prov ? prov.name : (cur.provider || t("topbar.providerFallback"));
  const modelName = cur.model || t("model.none");
  if (modelLabel) modelLabel.textContent = provName + " / " + modelName;
  if (modelBtn) {
    modelBtn.title = t("composer.modelPickTitle", { provider: provName, model: modelName });
    modelBtn.setAttribute("aria-label", t("html.modelAria"));
    modelBtn.dataset.configured = (prov ? !!prov.configured : false) ? "1" : "0";
  }
}

function renderAll() {
  renderSidebar();
  renderTopbar();
  renderChat();
  renderComposerState();
  renderUpdateUI();
  refreshOverlaysFromState();
}

/* ==========================================================================
   Input handling
   ========================================================================== */

function installInputHandlers() {
  const input = document.getElementById("input");
  if (input) {
    input.addEventListener("input", function () {
      autoGrowInput();
      renderComposerState();
    });
    input.addEventListener("keydown", function (e) {
      if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.ctrlKey || e.altKey || e.metaKey) return;
      e.preventDefault();
      submitFromInput();
    });
    initialPasteHandler(input);
  }
  const attachInput = document.getElementById("attach-file");
  if (attachInput) {
    attachInput.addEventListener("change", function () {
      const files = Array.from(attachInput.files || []);
      attachInput.value = "";
      if (files.length) addAttachmentFiles(files);
    });
  }
  installWindowDrop();
  const chat = document.getElementById("chat");
  if (chat) chat.addEventListener("scroll", updateScrollDown, { passive: true });
}

function initialPasteHandler(input) {
  input.addEventListener("paste", function (e) {
    const cd = e.clipboardData;
    if (!cd || !cd.files || !cd.files.length) return;
    const files = Array.from(cd.files).filter(function (f) { return f && f.size > 0; });
    if (!files.length) return;
    e.preventDefault();
    const txt = cd.getData ? cd.getData("text/plain") : "";
    if (txt) {
      const start = input.selectionStart == null ? input.value.length : input.selectionStart;
      const end = input.selectionEnd == null ? input.value.length : input.selectionEnd;
      input.value = input.value.slice(0, start) + txt + input.value.slice(end);
      try { input.setSelectionRange(start + txt.length, start + txt.length); } catch (_) { /* ignore */ }
      autoGrowInput();
    }
    addAttachmentFiles(files);
  });
}

/*
 * installWindowDrop makes the whole window a drop target for files dragged
 * from Explorer (or any other app): the overlay appears wherever the cursor
 * is, and dropping attaches the files/photos to the open chat.
 */
function installWindowDrop() {
  let depth = 0;
  let hideTimer = 0;
  const overlay = document.getElementById("drop-overlay");
  const composer = document.getElementById("composer");
  const hasFiles = function (e) {
    const dt = e.dataTransfer;
    if (!dt) return false;
    if (dt.types && Array.from(dt.types).indexOf("Files") >= 0) return true;
    return !!(dt.files && dt.files.length);
  };
  // A dialog on top of the chat owns the screen: dropping files must not
  // silently attach them behind it.
  const blocked = function () {
    return typeof ui !== "undefined" && !!(ui.settings || ui.palette || ui.folderPicker || ui.modelPicker || ui.providerPicker || ui.rename || ui.remove || ui.project || ui.viewer);
  };
  const setActive = function (on) {
    if (overlay) overlay.classList.toggle("show", !!on);
    if (composer) composer.classList.toggle("dragover", !!on);
  };
  const keepAlive = function () {
    if (hideTimer) clearTimeout(hideTimer);
    // Dragging out of the window ends without a drop and without a reliable
    // dragleave, so the overlay also hides when drag events stop arriving.
    hideTimer = setTimeout(function () { depth = 0; setActive(false); }, 600);
  };
  const reset = function () {
    depth = 0;
    if (hideTimer) { clearTimeout(hideTimer); hideTimer = 0; }
    setActive(false);
  };
  window.addEventListener("dragenter", function (e) {
    if (!hasFiles(e)) return;
    if (blocked()) { reset(); return; }
    depth++;
    setActive(true);
    keepAlive();
  }, true);
  window.addEventListener("dragover", function (e) {
    if (!hasFiles(e)) return;
    e.preventDefault();
    const isBlocked = blocked();
    if (e.dataTransfer) e.dataTransfer.dropEffect = isBlocked ? "none" : "copy";
    if (!isBlocked) { setActive(true); keepAlive(); }
  }, true);
  window.addEventListener("dragleave", function (e) {
    if (!hasFiles(e)) return;
    depth = Math.max(0, depth - 1);
    if (!depth) setActive(false);
  }, true);
  window.addEventListener("drop", function (e) {
    if (!hasFiles(e)) return;
    e.preventDefault();
    e.stopPropagation();
    reset();
    if (blocked()) return;
    const dt = e.dataTransfer;
    const files = [];
    const folders = [];
    if (dt && dt.items && dt.items.length) {
      for (const item of Array.from(dt.items)) {
        if (item.kind && item.kind !== "file") continue;
        let entry = null;
        try { entry = item.webkitGetAsEntry ? item.webkitGetAsEntry() : null; } catch (_) { entry = null; }
        if (entry && entry.isDirectory) { folders.push(entry.name || ""); continue; }
        const f = item.getAsFile ? item.getAsFile() : null;
        if (f) files.push(f);
      }
    }
    if (!files.length && !folders.length && dt && dt.files && dt.files.length) {
      for (const f of Array.from(dt.files)) files.push(f);
    }
    if (folders.length) toast(t("attach.dropFolders"), "info", 3800);
    if (files.length) addAttachmentFiles(files);
  }, true);
  window.addEventListener("dragend", reset, true);
  window.addEventListener("blur", reset);
  window.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && overlay && overlay.classList.contains("show")) reset();
  }, true);
}

function submitFromInput() {
  const input = document.getElementById("input");
  if (!input) return;
  const text = input.value;
  if (S.sending) return;
  if (!text.trim() && !S.attach.items.length) return;
  if (S.cur && S.cur.running) {
    toast(t("toast.alreadyRunningHint"), "info");
    return;
  }
  sendMessage(text);
}

function onSendClick() {
  const cur = S.cur;
  if (cur && cur.running) { cancelRun(); return; }
  submitFromInput();
}

function onSuggestion(prompt) {
  const input = document.getElementById("input");
  if (!input) return;
  input.value = prompt;
  autoGrowInput();
  renderComposerState();
  input.focus();
}

/* ==========================================================================
   Actions & event delegation
   ========================================================================== */

function bindStaticIcons() {
  const set = function (id, html) {
    const el = document.getElementById(id);
    if (el) el.innerHTML = html;
  };
  set("brand-glyph", logoGlyph(28));
  set("ico-collapse", icon("panel", 18));
  set("ico-expand", icon("panel", 18));
  set("ico-new", icon("plus", 16));
  set("ico-project-new", icon("plus", 15));
  set("ico-drop", icon("paperclip", 26));
  set("ico-update", icon("download", 16));
  set("ico-settings-link", icon("settings", 16));
  set("ico-folder-pick", icon("folder", 14));
  set("ico-folder-chev", icon("chevron-down", 12));
  set("ico-model-pick", icon("atom", 14));
  set("ico-model-chev", icon("chevron-down", 12));
  set("ico-scroll-down", icon("arrow-down", 16));
  set("ico-skills", icon("sparkles", 18));
  set("ico-attach", icon("paperclip", 17));
  set("ico-send", icon("arrow-up", 18));
  set("ico-voice", icon("mic", 17));
  set("ico-win-min", icon("minus", 14));
  set("ico-win-max", icon("square", 12));
  set("ico-win-close", icon("x", 15));
  set("ico-fab-browser", icon("browser", 18));
  set("ico-fab-usage", icon("coins", 16));
  set("ico-browser-title", icon("browser", 16));
  set("ico-br-back", icon("chevron-left", 16));
  set("ico-br-fwd", icon("chevron-right", 16));
  set("ico-br-reload", icon("refresh", 15));
  set("ico-br-lock", icon("globe", 14));
  set("ico-br-go", icon("arrow-right", 15));
  set("ico-br-external", icon("external", 15));
  set("ico-br-close", icon("x", 16));
  set("ico-br-empty", icon("browser", 30));
  const expandIco = document.getElementById("ico-br-expand");
  if (expandIco) expandIco.innerHTML = icon("maximize-2", 16);
}

function onDocumentClick(e) {
  const target = e.target;
  if (!target || !target.closest) { overlayPassiveClick(e); return; }
  const link = target.closest("a[href]");
  if (link) {
    const href = link.getAttribute("href") || "";
    if (/^(https?:|mailto:)/i.test(href)) {
      e.preventDefault();
      openExternalUrl(href);
      return;
    }
  }
  const el = target.closest("[data-action]");
  if (el) {
    if (el.disabled) return;
    e.preventDefault();
    runAction(el.getAttribute("data-action"), el, e);
    return;
  }
  overlayPassiveClick(e);
}

function runAction(action, el, e) {
  if (overlayAction(action, el, e)) return;
  switch (action) {
    case "brand": openSettings("about"); break;
    case "win-minimize": windowControl("minimize"); break;
    case "win-toggle": windowControl("toggle_maximize"); break;
    case "win-close": windowControl("close"); break;
    case "toggle-sidebar": S.sideCollapsed = !S.sideCollapsed; renderSidebar(); break;
    case "new-session": newSession(); break;
    case "open-settings":
      openSettings(el.getAttribute("data-tab") || "providers", { providerId: el.getAttribute("data-provider") || undefined });
      break;
    case "open-workspace": openWorkspace(); break;
    case "choose-folder": openFolderPicker(); break;
    case "update-install": installUpdate(); break;
    case "update-check": manualUpdateCheck(); break;
    case "open-session": openSession(el.getAttribute("data-id")); break;
    case "session-rename": openRenameDialog(el.getAttribute("data-id")); break;
    case "session-delete": openDeleteDialog(el.getAttribute("data-id")); break;
    case "cycle-permission": cyclePermission(); break;
    case "attach-open": openAttachDialog(); break;
    case "attach-remove": removeAttachment(el.getAttribute("data-id") || ""); break;
    case "open-attachment": openAttachmentViewer(el.getAttribute("data-id") || ""); break;
    case "voice-toggle": toggleVoiceInput(); break;
    case "open-providers": openProviderPicker(); break;
    case "open-models": openModelPicker(); break;
    case "toggle-theme-pop": toggleThemePopover(el); break;
    case "toggle-skills-pop": toggleSkillsPopover(el); break;
    case "send": onSendClick(); break;
    case "scroll-bottom": scrollToBottom(); break;
    case "suggestion": onSuggestion(el.getAttribute("data-prompt") || ""); break;
    case "toggle-tool": toggleToolOpen(el.getAttribute("data-tool") || ""); break;
    case "copy-code": copyCodeBlock(el); break;
    case "copy-msg": copyMessage(el); break;
    case "detach-skill": toggleSkill(el.getAttribute("data-id") || ""); break;
    case "open-url": openExternalUrl(el.getAttribute("data-url") || ""); break;
    case "toggle-usage-pop": toggleUsagePopover(el); break;
    case "toggle-browser": toggleBrowser(); break;
    case "browser-close": closeBrowser(); break;
    case "browser-back": previewHistoryGo(-1); break;
    case "browser-forward": previewHistoryGo(1); break;
    case "browser-reload": reloadPreview(); break;
    case "browser-external": openBrowserExternal(); break;
    case "browser-expand": toggleBrowserExpand(); break;
    case "browser-go": goPreviewFromInput(); break;
  }
}

function onGlobalKeydown(e) {
  if (overlayKeyDown(e)) return;
  const mod = e.ctrlKey || e.metaKey;
  if (mod && !e.altKey) {
    const k = String(e.key || "").toLowerCase();
    if (k === "n") { e.preventDefault(); newSession(); return; }
    if (k === "k") { e.preventDefault(); openPalette(); return; }
    if (k === "p") { e.preventDefault(); openModelPicker(); return; }
    if (k === ",") { e.preventDefault(); openSettings(); return; }
    if (k === "b") { e.preventDefault(); S.sideCollapsed = !S.sideCollapsed; renderSidebar(); return; }
  }
}

function toggleToolOpen(id) {
  if (!id) return;
  const open = !openTools.has(id);
  if (open) openTools.add(id); else openTools.delete(id);
  const cards = document.querySelectorAll('.tool[data-tool="' + cssEscape(id) + '"]');
  for (const card of cards) {
    card.setAttribute("data-open", open ? "1" : "0");
    const head = card.querySelector(".tool-head");
    if (head) head.setAttribute("aria-expanded", open ? "true" : "false");
  }
}

function copyCodeBlock(el) {
  const block = el && el.closest ? el.closest(".code-block") : null;
  const code = block ? block.querySelector("pre code") : null;
  if (!code) return;
  const text = code.textContent || "";
  const done = function () {
    if (el._restore) clearTimeout(el._restore);
    el.classList.add("ok");
    el.innerHTML = icon("check", 13) + "<span>" + esc(t("common.copied")) + "</span>";
    el._restore = setTimeout(function () {
      el.classList.remove("ok");
      el.innerHTML = icon("copy", 13) + "<span>" + esc(t("common.copy")) + "</span>";
      el._restore = null;
    }, 1500);
  };
  copyText(text).then(done).catch(function (err) { toast(localizeError(cleanErr(err)), "err"); });
}

function copyMessage(el) {
  const idx = Number(el.getAttribute("data-index"));
  const m = S.cur && S.cur.messages ? S.cur.messages[idx] : null;
  if (!m) return;
  const done = function () {
    if (el._restore) clearTimeout(el._restore);
    el.innerHTML = icon("check", 12) + "<span>" + esc(t("common.copied")) + "</span>";
    el._restore = setTimeout(function () {
      el.innerHTML = icon("copy", 12) + "<span>" + esc(t("common.copy")) + "</span>";
      el._restore = null;
    }, 1500);
  };
  copyText(m.content || "").then(done).catch(function (err) { toast(localizeError(cleanErr(err)), "err"); });
}

async function toggleSkill(skillId) {
  if (!skillId || !S.cur) return;
  try {
    const res = await Bivir.call("session.toggle_skill", { skill_id: skillId });
    if (res && res.current) mergeSnapshot(res.current);
  } catch (err) {
    toast(err.message, "err");
  }
}

function applyBlur(px) {
  const n = Math.max(1, Math.min(30, Math.round(Number(px) || 10)));
  document.documentElement.style.setProperty("--ui-blur", n + "px");
  if (S.config) S.config.blur = n;
}

function activeThemeObj() {
  return themeById((S.config && S.config.theme) || "foundry");
}

function applySnowLayer() {
  if (typeof SnowFX === "undefined") return;
  SnowFX.setEnabled(!!(S.config && S.config.snow), activeThemeObj());
}

function applyPetsLayer() {
  if (typeof PetsFX === "undefined") return;
  PetsFX.setEnabled(!!(S.config && S.config.pets !== false), activeThemeObj(), (S.config && S.config.pet) || "claude");
}

function applyThemeHooks(theme) {
  const th = theme || activeThemeObj();
  if (typeof PetsFX !== "undefined") PetsFX.setTheme(th);
  if (typeof SnowFX !== "undefined") SnowFX.setTheme(th);
}

function bgFileName() {
  return (S.config && S.config.custom_theme && S.config.custom_theme.background_image) || "";
}

function bgIsVideo(url, kind) {
  if (kind === "video") return true;
  const u = String(url || "");
  return /^data:video\//i.test(u) || /\.(mp4|webm)(?:[?#]|$)/i.test(u);
}

function removeBackgroundVideo(layer) {
  if (!layer) return;
  const old = layer.querySelector("video.app-bg-video");
  if (!old) return;
  try { old.pause(); } catch (_) { /* ignore */ }
  old.removeAttribute("src");
  try { old.load(); } catch (_) { /* ignore */ }
  old.remove();
}

function applyBackgroundLayer() {
  const layer = document.getElementById("app-bg");
  const root = document.documentElement;
  const bg = S.background || {};
  const active = !!(S.config && S.config.theme === "custom" && bgFileName() && bg.url);
  root.classList.toggle("has-bg", active);
  if (!layer) return active;
  if (!active) {
    layer.classList.remove("show");
    layer.style.backgroundImage = "";
    delete layer.dataset.kind;
    removeBackgroundVideo(layer);
    return false;
  }
  const video = bgIsVideo(bg.url, bg.kind);
  layer.dataset.kind = video ? "video" : "image";
  if (!video) {
    removeBackgroundVideo(layer);
    layer.style.backgroundImage = 'url("' + bg.url.replace(/"/g, "%22") + '")';
    layer.classList.add("show");
    return true;
  }
  layer.style.backgroundImage = "";
  let v = layer.querySelector("video.app-bg-video");
  if (!v) {
    v = document.createElement("video");
    v.className = "app-bg-video";
    v.muted = true;
    v.defaultMuted = true;
    v.loop = true;
    v.playsInline = true;
    v.autoplay = true;
    v.preload = "auto";
    v.setAttribute("muted", "");
    v.setAttribute("playsinline", "");
    v.setAttribute("aria-hidden", "true");
    v.disablePictureInPicture = true;
    layer.appendChild(v);
  }
  if (v.getAttribute("src") !== bg.url) {
    v.setAttribute("src", bg.url);
    try { v.load(); } catch (_) { /* ignore */ }
  }
  if (prefersReducedMotion()) {
    try { v.pause(); } catch (_) { /* ignore */ }
  } else {
    try {
      const p = v.play();
      if (p && p.catch) p.catch(function () { /* autoplay may be blocked until interaction */ });
    } catch (_) { /* ignore */ }
  }
  layer.classList.add("show");
  return true;
}

async function ensureBackgroundLoaded(force) {
  const file = bgFileName();
  if (!file) {
    S.background = { url: "", name: "", file: "", kind: "", pending: false };
    applyBackgroundLayer();
    return "";
  }
  if (!force && S.background.file === file && S.background.url) return S.background.url;
  if (S.background.pending && S.background.file === file) return S.background.url || "";
  S.background.pending = true;
  S.background.file = file;
  try {
    const res = await Bivir.call("background.get");
    if (bgFileName() === file) {
      const url = res && res.url ? res.url : (res && res.data_url ? res.data_url : "");
      S.background = {
        url: url,
        name: res && res.name ? res.name : "",
        file: file,
        kind: (res && res.kind) || (bgIsVideo(url) ? "video" : "image"),
        pending: false,
      };
    }
  } catch (_) {
    S.background.pending = false;
  }
  applyBackgroundLayer();
  return S.background.url || "";
}

function flashThemeTransition() {
  const root = document.documentElement;
  root.classList.add("theme-anim");
  if (flashThemeTransition._t) clearTimeout(flashThemeTransition._t);
  flashThemeTransition._t = setTimeout(function () {
    root.classList.remove("theme-anim");
    flashThemeTransition._t = 0;
  }, 520);
}

function setTheme(id) {
  const theme = themeById(id);
  const prev = S.config.theme;
  if (prev === theme.id) { refreshOverlaysFromState(); return; }
  flashThemeTransition();
  S.config.theme = theme.id;
  applyTheme(theme.id);
  applyBackgroundLayer();
  if (theme.id === "custom" && bgFileName() && (!S.background.url || S.background.file !== bgFileName())) {
    ensureBackgroundLoaded(false);
  }
  renderTopbar();
  refreshOverlaysFromState();
  Bivir.call("config.set_theme", { theme: theme.id }).then(function (res) {
    if (res && res.config) { S.config = res.config; applyTheme(S.config.theme); applyBackgroundLayer(); }
  }).catch(function (err) {
    S.config.theme = prev;
    applyTheme(prev);
    applyBackgroundLayer();
    refreshOverlaysFromState();
    toast(err.message, "err");
  });
}

function applyLanguage(next) {
  applyLanguageGlobal(next);
  if (S.config) S.config.language = normalizeLang(next);
  // Localized labels inside already rendered messages/tool cards must be
  // rebuilt in the new language.
  if (S.chat) S.chat.rendered = null;
}

function setLanguage(id) {
  const next = normalizeLang(id);
  const prev = normalizeLang(S.config.language);
  if (prev === next) { refreshOverlaysFromState(); return; }
  S.config.language = next;
  applyLanguage(next);
  syncTitle();
  renderAll();
  renderBaseModals();
  refreshApprovalModal();
  Bivir.call("config.set_language", { language: next }).then(function (res) {
    if (res && res.config) S.config = res.config;
    toast(t("toast.languageChanged"), "ok", 2000);
  }).catch(function (err) {
    S.config.language = prev;
    applyLanguage(prev);
    syncTitle();
    renderAll();
    renderBaseModals();
    refreshApprovalModal();
    toast(err.message, "err");
  });
}

function setPermissionMode(mode) {
  if (!PERM_ICONS[mode]) return;
  const prev = S.config.permission_mode;
  if (prev === mode) { refreshOverlaysFromState(); return; }
  S.config.permission_mode = mode;
  renderTopbar();
  refreshSettingsFromState();
  refreshOverlaysFromState();
  Bivir.call("session.set_permission_mode", { mode: mode }).then(function (res) {
    if (res && res.config) S.config = res.config;
    toast(t("toast.permMode", { label: permMode(mode).label }), "ok", 2200);
  }).catch(function (err) {
    S.config.permission_mode = prev;
    toast(err.message, "err");
  }).then(function () {
    renderTopbar();
    refreshSettingsFromState();
    refreshOverlaysFromState();
  });
}

function cyclePermission() {
  const order = ["ask", "auto", "readonly"];
  const i = order.indexOf(S.config.permission_mode);
  setPermissionMode(order[(i + 1) % order.length]);
}

/* ==========================================================================
   Voice input (Windows speech recognition through the backend helper)
   ========================================================================== */

const VOICE_CULTURES = {
  ru: "ru-RU", en: "en-US", es: "es-ES", zh: "zh-CN", hi: "hi-IN", ar: "ar-SA",
  pt: "pt-BR", fr: "fr-FR", de: "de-DE", ja: "ja-JP", ko: "ko-KR", it: "it-IT",
  tr: "tr-TR", vi: "vi-VN", id: "id-ID", pl: "pl-PL", uk: "uk-UA", nl: "nl-NL",
};

function voiceCulture() {
  return VOICE_CULTURES[lang()] || "";
}

function voiceJoin(parts) {
  let out = "";
  for (const part of parts) {
    const s = String(part || "").trim();
    if (!s) continue;
    if (out && !/\s$/.test(out)) out += " ";
    out += s;
  }
  return out;
}

// applyVoicePreview rebuilds the composer text from the snapshot taken when
// dictation started, the finalized phrases and the live interim hypothesis.
function applyVoicePreview() {
  const v = S.voice;
  const input = document.getElementById("input");
  if (!input) return;
  const base = v.base == null ? input.value : v.base;
  const text = voiceJoin([base, v.committed, v.interim]);
  if (input.value !== text) {
    input.value = text;
    try { input.setSelectionRange(text.length, text.length); } catch (_) { /* ignore */ }
  }
  autoGrowInput();
  renderComposerState();
}

function resetVoiceState(v) {
  v.starting = false;
  v.active = false;
  v.transcribing = false;
  v.downloading = false;
  v.progress = 0;
  v.engine = "";
  v.culture = "";
  v.base = null;
  v.committed = "";
  v.interim = "";
}

function commitVoiceInterim(v) {
  if (!v.interim) return;
  v.committed = voiceJoin([v.committed, v.interim]);
  v.interim = "";
  applyVoicePreview();
}

async function toggleVoiceInput() {
  const v = S.voice;
  if (v.starting) return;
  if (v.active) {
    commitVoiceInterim(v);
    if (v.transcribing || v.engine === "cloud") {
      // Cloud recording is finalized and transcribed by the backend; the
      // button stays active until the transcribing/result/stopped events.
      try { await Bivir.call("voice.stop"); } catch (_) { /* ignore */ }
      return;
    }
    v.active = false;
    renderComposerState();
    try { await Bivir.call("voice.stop"); } catch (_) { /* ignore */ }
    return;
  }
  const input = document.getElementById("input");
  v.starting = true;
  v.transcribing = false;
  v.downloading = false;
  v.progress = 0;
  v.engine = "";
  v.base = input ? input.value : "";
  v.committed = "";
  v.interim = "";
  renderComposerState();
  try {
    await Bivir.call("voice.start", { culture: voiceCulture() });
  } catch (err) {
    resetVoiceState(v);
    renderComposerState();
    toast(cleanErr(err), "err");
  }
}

function onVoiceEvent(ev) {
  const v = S.voice;
  switch (ev.state) {
    case "listening":
      v.starting = false;
      v.active = true;
      v.transcribing = false;
      v.downloading = false;
      v.progress = 0;
      v.engine = ev.engine || "local";
      v.culture = ev.culture || "";
      if (v.base == null) {
        const input = document.getElementById("input");
        v.base = input ? input.value : "";
        v.committed = "";
        v.interim = "";
      }
      renderComposerState();
      if (ev.fallback && !v.fallbackToasted) {
        v.fallbackToasted = true;
        toast(t("voice.fallback", { culture: ev.culture || "en-US" }), "info", 5200);
      }
      focusEl("#input");
      break;
    case "interim":
      v.interim = ev.text || "";
      applyVoicePreview();
      break;
    case "transcribing":
      v.active = true;
      v.transcribing = true;
      v.downloading = false;
      v.progress = 0;
      v.interim = "";
      applyVoicePreview();
      break;
    case "downloading":
      // The local speech model is being downloaded/prepared (first run or
      // offline). The phrase is kept and transcribed as soon as it is ready.
      v.active = true;
      v.transcribing = true;
      v.downloading = true;
      v.progress = Number(ev.progress) || 0;
      v.interim = "";
      applyVoicePreview();
      break;
    case "result":
      if (ev.text) {
        v.committed = voiceJoin([v.committed, ev.text]);
        v.interim = "";
        applyVoicePreview();
      }
      break;
    case "error":
      commitVoiceInterim(v);
      applyVoicePreview();
      resetVoiceState(v);
      renderComposerState();
      if (ev.code === "no_recognizer") toast(t("voice.noRecognizer"), "err", 8000);
      else if (ev.code === "no_microphone") toast(t("voice.noMicrophone"), "err", 7000);
      else if (ev.code === "model_download_failed") toast(t("voice.modelDownloadFailed"), "err", 9000);
      else toast(t("voice.failed", { error: localizeError(ev.message || "unknown error") }), "err", 6000);
      break;
    case "stopped":
      commitVoiceInterim(v);
      applyVoicePreview();
      resetVoiceState(v);
      renderComposerState();
      break;
    default:
      break;
  }
}

async function openExternalUrl(url) {
  const raw = String(url || "").trim();
  if (!/^(https?:|mailto:)/i.test(raw)) { toast(t("toast.urlUnsupported"), "err"); return; }
  try { await Bivir.call("app.open_url", { url: raw }); }
  catch (err) { toast(err.message, "err"); }
}

async function openWorkspace() {
  try { await Bivir.call("app.open_workspace"); }
  catch (err) { toast(err.message, "err"); }
}

/* ==========================================================================
   App updates (GitHub releases)
   ========================================================================== */

const UPDATE_RECHECK_MS = 3 * 60 * 60 * 1000;
const UPDATE_FOCUS_MS = 30 * 60 * 1000;

function versionLabel(v) {
  v = String(v || "").trim();
  if (!v) return "";
  return /^v/i.test(v) ? v : "v" + v;
}

function updateBusyPhase() {
  const p = S.update.phase;
  return p === "starting" || p === "downloading" || p === "installing" || p === "restarting";
}

function applyUpdateInfo(res) {
  const u = S.update;
  if (!res) return;
  if (res.current) u.current = res.current;
  if (res.error) {
    u.error = res.error;
    u.checkedAt = Date.now();
    renderUpdateUI();
    return;
  }
  u.error = "";
  u.latest = res.latest || "";
  u.available = !!res.available;
  u.url = res.url || "";
  u.notes = res.notes || "";
  u.checkedAt = Date.now();
  if (!u.available && !u.busy) { u.phase = ""; u.progress = 0; }
  if (u.available && !u.announced) {
    u.announced = true;
    toast(t("update.toast.available", { version: versionLabel(u.latest) }), "info", 6500);
  }
  renderUpdateUI();
}

async function checkForUpdate(force) {
  const u = S.update;
  if (u.checking || u.busy) return { current: u.current, latest: u.latest, available: u.available };
  u.checking = true;
  renderUpdateUI();
  let res;
  try {
    res = await Bivir.call("update.check", { force: !!force });
  } catch (err) {
    res = { error: err.message || String(err), current: u.current, available: false };
  }
  u.checking = false;
  applyUpdateInfo(res);
  return res;
}

async function manualUpdateCheck() {
  const u = S.update;
  if (u.checking || u.busy) return;
  const res = await checkForUpdate(true);
  if (!res) return;
  if (res.error) { toast(t("update.checkFailed", { error: localizeError(res.error) }), "err", 6500); return; }
  if (res.available) toast(t("update.toast.available", { version: versionLabel(res.latest) }), "info", 5000);
  else toast(t("update.upToDate", { version: versionLabel(res.current || (S.app && S.app.version) || "") }), "ok", 3000);
}

function updateLabel() {
  const u = S.update;
  const ver = versionLabel(u.latest);
  if (u.phase === "starting") return t("update.starting");
  if (u.phase === "downloading") return t("update.downloading", { progress: Math.max(0, Math.min(100, Math.round(Number(u.progress) || 0))) });
  if (u.phase === "installing") return t("update.installing");
  if (u.phase === "restarting") return t("update.restarting");
  return t("update.install", { version: ver });
}

// aboutUpdateHtml renders the update row of Settings → About.
function aboutUpdateHtml() {
  const u = S.update;
  const cur = versionLabel(u.current || (S.app && S.app.version) || "");
  let status = cur;
  if (updateBusyPhase() || u.busy) status = updateLabel();
  else if (u.available) status = t("update.aboutAvailable", { version: versionLabel(u.latest) });
  else if (u.checking) status = t("update.checking");
  else if (u.error) status = t("update.checkFailed", { error: localizeError(u.error) });
  else if (u.checkedAt) status = t("update.upToDate", { version: cur });
  const busy = u.checking || u.busy || updateBusyPhase();
  let action;
  if (u.available && !busy) {
    action = '<button class="btn small primary-soft" type="button" data-action="update-install">' + icon("download", 13) + esc(t("update.install", { version: versionLabel(u.latest) })) + '</button>';
  } else {
    action = '<button class="btn small" type="button" data-action="update-check"' + (busy ? ' disabled' : '') + '>' + icon(u.checking ? "loader" : "refresh", 13, u.checking ? "spin" : "") + esc(t("update.check")) + '</button>';
  }
  return '<div class="about-row about-update-row"><span class="about-key">' + esc(t("update.aboutTitle")) + '</span>' +
    '<span class="about-val">' + esc(status) + '</span>' + action + '</div>';
}

// renderUpdateUI shows the "Install update" button in the sidebar footer while
// a newer release is available and reflects download/install progress.
function renderUpdateUI() {
  const u = S.update;
  const btn = document.getElementById("update-btn");
  if (btn) {
    btn.classList.toggle("hidden", !(u.available || u.busy));
    const labelEl = document.getElementById("update-label");
    const text = updateLabel();
    if (labelEl) labelEl.textContent = text;
    const busy = updateBusyPhase();
    btn.disabled = busy;
    const title = busy ? text : t("update.availableTitle", { version: versionLabel(u.latest) });
    btn.title = title;
    btn.setAttribute("aria-label", busy ? text : title);
    btn.dataset.phase = u.phase || "";
    const ico = document.getElementById("ico-update");
    if (ico) ico.innerHTML = icon(busy ? "loader" : "download", 16, busy ? "spin" : "");
  }
  const about = document.getElementById("about-update");
  if (about) about.innerHTML = aboutUpdateHtml();
}

async function installUpdate() {
  const u = S.update;
  if (!u.available || u.busy || updateBusyPhase()) return;
  u.busy = true;
  u.phase = "starting";
  u.progress = 0;
  u.error = "";
  renderUpdateUI();
  try {
    const res = await Bivir.call("update.install", { version: u.latest });
    if (res && res.started === false) {
      u.busy = false;
      u.phase = "";
      renderUpdateUI();
    }
  } catch (err) {
    u.busy = false;
    u.phase = "";
    u.error = err.message || String(err);
    renderUpdateUI();
    toast(t("update.failed", { error: localizeError(u.error) }), "err", 8000);
  }
}

function onUpdateEvent(msg) {
  const u = S.update;
  const phase = msg.phase || "";
  if (msg.version) u.latest = msg.version;
  if (phase === "downloading") {
    u.busy = true;
    u.phase = "downloading";
    u.progress = Math.max(0, Math.min(100, Number(msg.progress) || 0));
    renderUpdateUI();
    return;
  }
  if (phase === "installing" || phase === "restarting") {
    u.busy = true;
    u.phase = phase;
    renderUpdateUI();
    return;
  }
  if (phase === "error") {
    u.busy = false;
    u.phase = "";
    u.progress = 0;
    u.error = msg.message || "";
    renderUpdateUI();
    toast(t("update.failed", { error: localizeError(u.error) }), "err", 9000);
  }
}

let updateWatchStarted = false;

function startUpdateWatcher() {
  if (updateWatchStarted) return;
  updateWatchStarted = true;
  checkForUpdate(false);
  setInterval(function () {
    if (!document.hidden && !S.update.busy) checkForUpdate(false);
  }, UPDATE_RECHECK_MS);
  window.addEventListener("focus", function () {
    if (S.update.busy) return;
    if (Date.now() - (S.update.checkedAt || 0) > UPDATE_FOCUS_MS) checkForUpdate(false);
  });
}

/* ==========================================================================
   Toasts
   ========================================================================== */

function toast(message, kind, ms) {
  const root = document.getElementById("toast-root");
  if (!root) return;
  const k = kind === "err" || kind === "error" ? "err" : (kind === "ok" ? "ok" : "info");
  while (root.children.length >= 4) root.removeChild(root.firstChild);
  const el = document.createElement("div");
  el.className = "toast " + k;
  el.innerHTML = icon(k === "ok" ? "check" : (k === "err" ? "alert" : "info"), 16) + '<div class="toast-msg">' + esc(message) + "</div>";
  root.appendChild(el);
  const life = ms || (k === "err" ? 5600 : 3400);
  setTimeout(function () {
    el.classList.add("out");
    setTimeout(function () { if (el.parentNode) el.parentNode.removeChild(el); }, 260);
  }, life);
}

/* ==========================================================================
   Boot
   ========================================================================== */

async function bootApp() {
  bindStaticIcons();
  installInputHandlers();
  installBridge();
  installWindowChrome();
  try {
    const res = await Bivir.call("bootstrap");
    S.app = res.app || null;
    S.config = res.config || S.config;
    if (!S.config.language) S.config.language = "en";
    S.providers = Array.isArray(res.providers) ? res.providers : [];
    S.skills = Array.isArray(res.skills) ? res.skills : [];
    S.jailbreaks = Array.isArray(res.jailbreaks) ? res.jailbreaks : [];
    S.projects = Array.isArray(res.projects) ? res.projects : [];
    S.sessions = Array.isArray(res.sessions) ? res.sessions : [];
    applyLanguage(S.config.language);
    applyBlur(S.config.blur || 10);
    applyTheme(S.config.theme || "foundry");
    if (S.config.theme === "custom" && bgFileName()) await ensureBackgroundLoaded(true);
    applyBackgroundLayer();
    S.cur = makeView(res.current);
    S.ready = true;
    applySnowLayer();
    applyPetsLayer();
    syncTitle();
    initOverlays();
    initBrowser();
    renderAll();
    startUpdateWatcher();
    const input = document.getElementById("input");
    if (input) input.focus();
  } catch (err) {
    const inner = document.getElementById("chat-inner");
    if (inner) {
      inner.classList.remove("is-welcome");
      inner.innerHTML = '<div class="msg-error">' + icon("alert", 18) +
        '<div><b>' + esc(t("boot.failedTitle")) + '</b>' + esc(localizeError(cleanErr(err))) + '</div></div>';
    }
  }
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", function () { bootApp(); });
} else {
  bootApp();
}

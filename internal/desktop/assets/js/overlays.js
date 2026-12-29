"use strict";

/* ==========================================================================
   Overlay state
   ========================================================================== */

const ui = {
  popover: null,        // { type: "theme" | "skills", rect }
  settings: null,       // object while the settings window is open
  modelPicker: null,    // small "connect a provider" dialog
  providerPicker: null, // { providerId, drafts, errors, saving, testing, testResult, searching, searchResults, keyBusy }
  providerCollapsed: { settings: {}, pp: {} }, // provider id -> true while its section is collapsed
  folderPicker: null,   // { path, name, parent, dirs, roots, places, input, loading, error, busy }
  palette: null,        // { query, active }
  approvalBusy: "",     // approval id currently being sent
  rename: null,         // { id, value, error, busy }
  remove: null,         // { kind, id, title, busy, error }
  project: null,        // { mode: "create" | "edit", id, name, path, error, busy }
  viewer: null,         // { id, name, url, text, kind, loading, error } — attachment preview
};

function focusEl(selector) {
  const el = document.querySelector(selector);
  if (el && el.focus) { try { el.focus(); } catch (_) { /* ignore */ } }
  return el;
}

/* ==========================================================================
   Popovers: themes & skills
   ========================================================================== */

function closePopover() {
  if (!ui.popover) return;
  ui.popover = null;
  const root = document.getElementById("popover-root");
  if (root) root.innerHTML = "";
  if (typeof renderComposerState === "function") renderComposerState();
}

function openPopover(type, anchor) {
  if (!anchor || !anchor.getBoundingClientRect) return;
  const r = anchor.getBoundingClientRect();
  ui.popover = { type: type, rect: { left: r.left, right: r.right, top: r.top, bottom: r.bottom } };
  renderPopover();
  if (typeof renderComposerState === "function") renderComposerState();
}

function toggleThemePopover(el) {
  if (ui.popover && ui.popover.type === "theme") { closePopover(); return; }
  openPopover("theme", el);
}

function toggleSkillsPopover(el) {
  if (ui.popover && ui.popover.type === "skills") { closePopover(); return; }
  openPopover("skills", el || document.getElementById("skills-btn"));
}

function toggleUsagePopover(el) {
  if (ui.popover && ui.popover.type === "usage") { closePopover(); return; }
  openPopover("usage", el || document.getElementById("fab-usage-btn"));
}

function togglePermPopover(el) {
  if (ui.popover && ui.popover.type === "perm") { closePopover(); return; }
  openPopover("perm", el || document.getElementById("perm-btn"));
}

function usagePopoverHtml() {
  const cur = S.cur || {};
  const u = cur.usage || {};
  const input = Math.max(0, Number(u.input) || 0);
  const output = Math.max(0, Number(u.output) || 0);
  const total = input + output;
  const prov = providerById(cur.provider);
  const modelText = (prov ? prov.name : (cur.provider || "—")) + " / " + (cur.model || t("model.none"));
  let body = "";
  if (total <= 0) {
    body = '<div class="pop-note usage-empty">' + esc(t("usage.empty")) + '</div>';
  } else {
    const cached = usageCached(u);
    const pctText = usageCachePctText(u);
    const cacheRow = input > 0
      ? '<div class="usage-row usage-row-cache" title="' + esc(t("usage.cacheHint")) + '">' +
          '<span class="usage-dot cache"></span><span>' + esc(t("usage.cached")) + '</span>' +
          '<b>' + esc(fmtInt(cached)) + ' <em>' + esc(pctText) + '</em></b></div>'
      : '';
    body = '<div class="usage-total">' +
        '<span class="usage-total-ico">' + icon("coins", 18) + '</span>' +
        '<div class="usage-total-text"><b>' + esc(fmtInt(total)) + '</b><small>' + esc(t("usage.total")) + '</small></div>' +
      '</div>' +
      '<div class="usage-rows">' +
        '<div class="usage-row"><span class="usage-dot in"></span><span>' + esc(t("usage.input")) + '</span><b>' + esc(fmtInt(input)) + '</b></div>' +
        '<div class="usage-row"><span class="usage-dot out"></span><span>' + esc(t("usage.output")) + '</span><b>' + esc(fmtInt(output)) + '</b></div>' +
        cacheRow +
      '</div>';
  }
  return '<div class="pop-head usage-pop-head">' + icon("coins", 14) + '<span>' + esc(t("usage.title")) + '</span></div>' +
    body +
    '<div class="pop-sep"></div>' +
    '<div class="usage-model"><span>' + esc(t("usage.model")) + '</span><b title="' + esc(modelText) + '">' + esc(modelText) + '</b></div>';
}

function renderPopover() {
  const root = document.getElementById("popover-root");
  if (!root) return;
  if (!ui.popover) { root.innerHTML = ""; return; }
  const p = ui.popover;
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  let pos;
  if (p.type === "theme") {
    pos = "top:" + Math.round(p.rect.bottom + 8) + "px; right:" + Math.max(12, Math.round(vw - p.rect.right)) + "px;";
  } else if (p.type === "usage") {
    const left = clamp(p.rect.right - 270, 12, Math.max(12, vw - 270 - 12));
    pos = "left:" + Math.round(left) + "px; bottom:" + Math.round(vh - p.rect.top + 10) + "px; width:270px;";
  } else if (p.type === "perm") {
    const left = clamp(p.rect.left - 6, 12, Math.max(12, vw - 352));
    pos = "left:" + Math.round(left) + "px; bottom:" + Math.round(vh - p.rect.top + 10) + "px;";
  } else {
    const left = clamp(p.rect.left - 6, 12, Math.max(12, vw - 332));
    pos = "left:" + Math.round(left) + "px; bottom:" + Math.round(vh - p.rect.top + 10) + "px;";
  }
  const prev = root.querySelector(".skills-pop .pop-scroll");
  const scroll = prev ? prev.scrollTop : 0;
  const html = p.type === "theme" ? themePopoverHtml()
    : (p.type === "usage" ? usagePopoverHtml()
      : (p.type === "perm" ? permPopoverHtml() : skillsPopoverHtml()));
  const cls = p.type === "theme" ? "theme-pop width-fixed"
    : (p.type === "usage" ? "usage-pop"
      : (p.type === "perm" ? "perm-pop" : "skills-pop"));
  root.innerHTML = '<div class="popover ' + cls + '" style="' + pos + '" role="dialog">' + html + "</div>";
  const next = root.querySelector(".skills-pop .pop-scroll");
  if (next) next.scrollTop = scroll;
}

function themePopoverHtml() {
  let items = "";
  for (const th of allThemes()) {
    const c = th.colors;
    const active = th.id === S.config.theme;
    items += '<button class="pop-item theme-opt" type="button" data-action="theme-pick" data-theme="' + esc(th.id) + '" role="menuitemradio" aria-checked="' + (active ? "true" : "false") + '">' +
      '<span class="swatches">' +
        '<span class="sw" style="background:' + c.bg + '"></span>' +
        '<span class="sw" style="background:' + c.panel3 + '"></span>' +
        '<span class="sw" style="background:' + c.accent + '"></span>' +
        '<span class="sw" style="background:' + c.text + '"></span>' +
      '</span>' +
      '<span>' + esc(th.name) + '</span>' +
      (active
        ? '<span class="check">' + icon("check", 14) + '</span>'
        : '<span class="theme-meta">' + esc(t(th.light ? "theme.light" : "theme.dark")) + '</span>') +
    '</button>';
  }
  return '<div class="pop-head">' + esc(t("pop.theme.head")) + '</div>' + items +
    '<div class="pop-sep"></div>' +
    '<button class="pop-item" type="button" data-action="open-themes-all">' + icon("palette", 15) +
      '<span>' + esc(t("pop.theme.all")) + '</span></button>';
}

function skillsPopoverHtml() {
  const cur = S.cur;
  const attached = cur && cur.skills ? cur.skills : [];
  let list = "";
  if (!S.skills.length) {
    list = '<div class="pop-note">' + t("pop.skills.empty") + '</div>';
  } else {
    for (const sk of S.skills) {
      const on = attached.indexOf(sk.id) >= 0;
      const sub = skillSourceLabel(sk);
      list += '<button class="pop-item skill-opt" type="button" role="menuitemcheckbox" aria-checked="' + (on ? "true" : "false") + '" data-action="skill-toggle" data-skill="' + esc(sk.id) + '">' +
        '<span class="skill-check">' + icon("check", 11) + '</span>' +
        '<span class="skill-opt-text"><span class="skill-opt-name">' + esc(sk.name) + '</span>' +
        '<span class="skill-opt-src">' + esc(clipStr(sub || sk.id, 70)) + '</span></span>' +
      '</button>';
    }
  }
  return '<div class="pop-title">' + icon("sparkles", 14) + ' ' + esc(t("pop.skills.title")) + '</div>' +
    '<div class="pop-scroll">' + list + '</div>' +
    '<div class="pop-sep"></div>' +
    '<div class="pop-foot"><button class="pop-item" type="button" data-action="skills-create">' + icon("plus", 15) +
      '<span>' + esc(t("pop.skills.create")) + '</span></button></div>';
}

// Permission mode and always-allowed tools live in a composer popover now that
// the Behavior settings tab is gone. Same actions: behavior-mode / allow-remove.
function permPopoverHtml() {
  const mode = S.config.permission_mode || "ask";
  const order = ["ask", "auto", "readonly"];
  let modes = "";
  for (const id of order) {
    const m = permMode(id);
    const active = mode === id;
    modes += '<button class="pop-item perm-opt' + (active ? " active" : "") + '" type="button" role="menuitemradio" aria-checked="' + (active ? "true" : "false") + '" data-action="behavior-mode" data-mode="' + id + '">' +
      icon(m.icon, 15) +
      '<span class="perm-opt-text"><span class="perm-opt-name">' + esc(m.label) + '</span></span>' +
      (active ? '<span class="check">' + icon("check", 14) + '</span>' : '') +
    '</button>';
  }
  const allow = Array.isArray(S.config.always_allow) ? S.config.always_allow : [];
  let allowSection = "";
  if (allow.length) {
    let chips = "";
    for (const tool of allow) {
      const name = tool === "*" ? t("behavior.allowAllTools") : tool;
      chips += '<span class="allow-chip">' + icon("shield-check", 13) + '<span>' + esc(name) + '</span>' +
        '<button type="button" data-action="allow-remove" data-tool="' + esc(tool) + '" title="' + esc(t("behavior.allowRemoveTitle")) + '" aria-label="' + esc(t("behavior.allowRemoveAria", { name: name })) + '">' + icon("x", 12) + '</button></span>';
    }
    allowSection = '<div class="pop-sep"></div>' +
      '<div class="perm-allow-head">' + esc(t("behavior.allowTitle")) + '</div>' +
      '<div class="allow-list perm-allow-list">' + chips + '</div>';
  }
  return '<div class="pop-title">' + icon("shield", 14) + ' ' + esc(t("perm.popTitle")) + '</div>' +
    '<div class="perm-modes">' + modes + '</div>' +
    allowSection;
}

/* ==========================================================================
   Modal root: base overlays + approval overlay
   ========================================================================== */

function renderBaseModals() {
  const base = document.getElementById("modal-base");
  if (!base) return;
  let html = "";
  if (ui.settings) html += settingsOverlayHtml();
  if (ui.providerPicker) html += providerPickerOverlayHtml();
  if (ui.modelPicker) html += modelPickerOverlayHtml();
  if (ui.project) html += projectOverlayHtml();
  if (ui.folderPicker) html += folderPickerOverlayHtml();
  if (ui.rename) html += renameOverlayHtml();
  if (ui.remove) html += removeOverlayHtml();
  if (ui.palette) html += paletteOverlayHtml();
  if (ui.viewer) html += viewerOverlayHtml();
  base.innerHTML = html;
  if (typeof afterBaseModalsRendered === "function") afterBaseModalsRendered();
}

function closeTopModal() {
  if (ui.viewer) { closeViewer(); return; }
  if (ui.palette) { closePalette(); return; }
  if (ui.folderPicker) { closeFolderPicker(); return; }
  if (ui.project) { closeProjectDialog(); return; }
  if (ui.providerPicker) { closeProviderPicker(); return; }
  if (ui.modelPicker) { closeModelPicker(); return; }
  if (ui.settings) { closeSettings(); return; }
  if (ui.rename) { closeRename(); return; }
  if (ui.remove) { closeRemove(); return; }
}

function closeModelPicker() {
  if (!ui.modelPicker) return;
  ui.modelPicker = null;
  renderBaseModals();
  focusEl("#input");
}

function closeProviderPicker() {
  if (!ui.providerPicker) return;
  ui.providerPicker = null;
  renderBaseModals();
  focusEl("#input");
}

function closeFolderPicker() {
  if (!ui.folderPicker) return;
  ui.folderPicker = null;
  renderBaseModals();
  focusEl("#input");
}

function closeSettings() {
  if (!ui.settings) return;
  ui.settings = null;
  renderBaseModals();
  focusEl("#input");
}

function closeRename() {
  if (!ui.rename) return;
  ui.rename = null;
  renderBaseModals();
  focusEl("#input");
}

function closeRemove() {
  if (!ui.remove) return;
  ui.remove = null;
  renderBaseModals();
  focusEl("#input");
}

function closeViewer() {
  if (!ui.viewer) return;
  ui.viewer = null;
  renderBaseModals();
}

function closeProjectDialog() {
  if (!ui.project) return;
  ui.project = null;
  renderBaseModals();
  focusEl("#input");
}

function closeSettingsAndPalette() {
  if (ui.palette) ui.palette = null;
  if (ui.settings) ui.settings = null;
  if (ui.modelPicker) ui.modelPicker = null;
  if (ui.providerPicker) ui.providerPicker = null;
  if (ui.folderPicker) ui.folderPicker = null;
  if (ui.rename) ui.rename = null;
  if (ui.remove) ui.remove = null;
  if (ui.project) ui.project = null;
  if (ui.viewer) ui.viewer = null;
  renderBaseModals();
}

function closePopoverSafe() { closePopover(); }

function overlayPassiveClick(e) {
  const target = e.target;
  if (ui.popover) {
    if (!(target && target.closest && target.closest(".popover"))) closePopover();
  }
  if (target && target.classList && target.classList.contains("overlay")) {
    const which = target.getAttribute("data-modal") || "";
    if (which === "palette") closePalette();
    else if (which === "settings") closeSettings();
    else if (which === "model") closeModelPicker();
    else if (which === "provider") closeProviderPicker();
    else if (which === "folder") closeFolderPicker();
    else if (which === "project") closeProjectDialog();
    else if (which === "rename") closeRename();
    else if (which === "remove") closeRemove();
    else if (which === "viewer") closeViewer();
  }
}

/* ==========================================================================
   Attachment viewer (images and text files from chat messages)
   ========================================================================== */

function viewerOverlayHtml() {
  const v = ui.viewer;
  if (!v) return "";
  let body = "";
  if (v.loading) {
    body = '<div class="viewer-loading">' + icon("loader", 22, "spin") + '</div>';
  } else if (v.error) {
    body = '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(v.error) + '</span></div>';
  } else if (v.url) {
    body = '<img src="' + esc(v.url) + '" alt="' + esc(v.name || "") + '">';
  } else {
    body = '<pre class="viewer-text">' + esc(v.text || "") + '</pre>';
  }
  return '<div class="overlay z-viewer" data-modal="viewer">' +
    '<div class="modal viewer-modal" role="dialog" aria-modal="true" aria-label="' + esc(v.name || t("attach.viewerTitle")) + '">' +
      '<div class="modal-head">' +
        '<span class="modal-ico">' + icon(v.url || v.kind === "image" ? "image" : "file-text", 18) + '</span>' +
        '<h2 class="modal-title">' + esc(v.name || t("attach.viewerTitle")) + '</h2>' +
        '<span class="viewer-meta">' + esc(v.kind === "image" ? t("attach.image") : t("attach.textFile")) + '</span>' +
        '<button class="icon-btn" type="button" data-action="close-modal" title="' + esc(t("common.closeEsc")) + '" aria-label="' + esc(t("common.close")) + '">' + icon("x", 18) + '</button>' +
      '</div>' +
      '<div class="viewer-body">' + body + '</div>' +
    '</div>' +
  '</div>';
}

async function openAttachmentViewer(id) {
  if (!id) return;
  // Look up the metadata in the open chat first so the modal can show a name.
  let meta = null;
  const cur = S.cur;
  if (cur && Array.isArray(cur.messages)) {
    for (const m of cur.messages) {
      const list = m && Array.isArray(m.attachments) ? m.attachments : null;
      if (!list) continue;
      for (const a of list) if (a && a.id === id) { meta = a; break; }
      if (meta) break;
    }
  }
  closePopover();
  ui.viewer = { id: id, name: meta ? meta.name || "" : "", kind: meta ? meta.kind || "text" : "text", url: "", text: "", loading: true, error: "" };
  renderBaseModals();
  try {
    const data = await loadAttachmentData(id);
    if (!ui.viewer || ui.viewer.id !== id) return;
    ui.viewer.loading = false;
    if (data && data.url) { ui.viewer.url = data.url; ui.viewer.kind = "image"; }
    else { ui.viewer.text = data && typeof data.text === "string" ? data.text : ""; ui.viewer.kind = "text"; }
    renderBaseModals();
  } catch (err) {
    if (!ui.viewer || ui.viewer.id !== id) return;
    ui.viewer.loading = false;
    ui.viewer.error = err && err.message ? err.message : t("attach.loadFailed");
    renderBaseModals();
  }
}

/* ==========================================================================
   Model picker
   ========================================================================== */

function configuredModelCount() {
  let n = 0;
  for (const p of S.providers) {
    if (p.configured && Array.isArray(p.models)) n += p.models.length;
  }
  return n;
}

function openModelPicker() {
  if (ui.palette) ui.palette = null;
  if (ui.providerPicker) ui.providerPicker = null;
  if (ui.folderPicker) ui.folderPicker = null;
  closePopover();
  ui.settings = null;
  ui.rename = null;
  ui.remove = null;
  ui.modelPicker = { query: "", active: -1, busy: "", error: "", collapsed: {} };
  renderBaseModals();
  renderModelPickerList();
  if (configuredModelCount() > 6) focusEl("#mp-search");
  else if (!focusEl(".model-modal .mp-item.active")) focusEl(".model-modal .mp-item");
}

function mpIsCollapsed(providerId) {
  return !!(ui.modelPicker && ui.modelPicker.collapsed && ui.modelPicker.collapsed[providerId]);
}

function mpFocusGroup(providerId) {
  const el = document.getElementById("mp-head-" + providerId);
  if (!el || !el.focus) return;
  try { el.focus({ preventScroll: true }); } catch (_) { try { el.focus(); } catch (_) { /* ignore */ } }
}

function mpToggleGroup(providerId) {
  if (!ui.modelPicker || !providerId) return;
  const mp = ui.modelPicker;
  if (!mp.collapsed) mp.collapsed = {};
  const before = mpFlatItems(mpFilteredGroups()).nav;
  const activeBefore = mp.active >= 0 ? before[mp.active] : null;
  if (mp.collapsed[providerId]) delete mp.collapsed[providerId];
  else mp.collapsed[providerId] = true;
  const after = mpFlatItems(mpFilteredGroups()).nav;
  if (activeBefore) {
    const idx = after.findIndex(function (it) { return it.provider === activeBefore.provider && it.model === activeBefore.model; });
    mp.active = idx >= 0 ? idx : -1;
  }
  renderModelPickerList({ preserveScroll: true });
  mpFocusGroup(providerId);
}

function mpFilteredGroups() {
  const q = (ui.modelPicker && ui.modelPicker.query ? ui.modelPicker.query : "").trim().toLowerCase();
  const tokens = q ? q.split(/\s+/).filter(Boolean) : [];
  const match = function (text) {
    if (!tokens.length) return true;
    const lower = text.toLowerCase();
    for (const tok of tokens) {
      if (lower.indexOf(tok) >= 0) continue;
      let matched = 0;
      for (let j = 0; j < lower.length && matched < tok.length; j++) if (lower.charAt(j) === tok.charAt(matched)) matched++;
      if (matched < tok.length) return false;
    }
    return true;
  };
  const groups = [];
  for (const p of S.providers) {
    const models = Array.isArray(p.models) ? p.models : [];
    if (!p.configured || !models.length) continue;
    const provMatches = match(p.name + " " + p.id + " " + providerKind(p.kind));
    const list = [];
    for (const m of models) {
      if (provMatches || match(m)) list.push(m);
    }
    if (list.length) groups.push({ provider: p, models: list });
  }
  return groups;
}

function mpFlatItems(groups) {
  const cur = S.cur || {};
  const items = [];
  for (const g of groups) {
    const p = g.provider;
    if (mpIsCollapsed(p.id)) continue;
    for (const m of g.models) {
      items.push({
        provider: p.id, model: m, enabled: true,
        current: cur.provider === p.id && cur.model === m,
      });
    }
  }
  return { all: items, nav: items };
}

function modelPickerOverlayHtml() {
  const mp = ui.modelPicker || { query: "" };
  const showSearch = configuredModelCount() > 6;
  return '<div class="overlay" data-modal="model">' +
    '<div class="modal model-modal" role="dialog" aria-modal="true" aria-label="' + esc(t("mp.title")) + '">' +
      '<div class="modal-head">' +
        '<span class="modal-ico">' + icon("atom", 18) + '</span>' +
        '<h2 class="modal-title">' + esc(t("mp.title")) + '</h2>' +
        '<button class="icon-btn" type="button" data-action="close-modal" title="' + esc(t("common.closeEsc")) + '" aria-label="' + esc(t("common.close")) + '">' + icon("x", 18) + '</button>' +
      '</div>' +
      (showSearch
        ? '<div class="mp-top"><div class="mp-search">' + icon("search", 16) +
            '<input class="input" id="mp-search" type="text" placeholder="' + esc(t("mp.searchPh")) + '" value="' + esc(mp.query) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(t("mp.searchAria")) + '">' +
          '</div></div>'
        : '') +
      '<div class="mp-list" id="mp-list" role="listbox" aria-label="' + esc(t("mp.listAria")) + '"></div>' +
      '<div class="mp-foot" id="mp-foot"></div>' +
    '</div>' +
  '</div>';
}

function renderModelPickerList(opts) {
  if (!ui.modelPicker) return;
  const list = document.getElementById("mp-list");
  const foot = document.getElementById("mp-foot");
  if (!list || !foot) { renderBaseModals(); return; }
  const mp = ui.modelPicker;
  const cur = S.cur || {};
  const groups = mpFilteredGroups();
  const flat = mpFlatItems(groups);
  const preserveScroll = !!(opts && opts.preserveScroll);
  const prevScrollTop = list.scrollTop;
  if (mp.active < 0 || mp.active >= flat.nav.length) {
    const idx = flat.nav.findIndex(function (it) { return it.current; });
    mp.active = idx >= 0 ? idx : (flat.nav.length ? 0 : -1);
  }
  const activeItem = mp.active >= 0 ? flat.nav[mp.active] : null;
  let html = "";
  if (mp.error) html += '<div class="form-error" style="margin:10px 6px 4px">' + icon("alert", 14) + '<span>' + esc(mp.error) + '</span></div>';
  if (!groups.length) {
    const anyConfigured = configuredModelCount() > 0;
    html += '<div class="mp-empty"><b>' + esc(t(anyConfigured ? "mp.emptyTitle" : "mp.noModelsTitle")) + '</b></div>';
  } else {
    for (const g of groups) {
      const p = g.provider;
      const collapsed = mpIsCollapsed(p.id);
      html += '<div class="mp-group' + (collapsed ? " collapsed" : "") + '" data-provider="' + esc(p.id) + '">' +
        '<button class="mp-group-head" id="mp-head-' + esc(p.id) + '" type="button" data-action="mp-toggle-group" data-provider="' + esc(p.id) + '" aria-expanded="' + (collapsed ? "false" : "true") + '" aria-controls="mp-models-' + esc(p.id) + '">' +
          '<span class="mp-chev">' + icon(collapsed ? "chevron-right" : "chevron-down", 14) + '</span>' +
          '<span class="mp-prov">' + esc(p.name) + '</span>' +
          '<span class="mp-state"><span class="dot"></span>' + esc(t("common.configured")) + '</span>' +
          '<span class="mp-count">' + esc(tp("count.models", g.models.length, { n: fmtInt(g.models.length) })) + '</span>' +
        '</button>' +
        '<div class="mp-group-body" id="mp-models-' + esc(p.id) + '"' + (collapsed ? ' hidden' : '') + '>';
      if (!collapsed) {
        for (const m of g.models) {
          const isCurrent = cur.provider === p.id && cur.model === m;
          const isDefault = S.config.default_provider === p.id && S.config.default_model === m;
          const isActive = !!(activeItem && activeItem.provider === p.id && activeItem.model === m);
          const navIndex = flat.nav.findIndex(function (it) { return it.provider === p.id && it.model === m; });
          html += '<button class="mp-item' + (isCurrent ? " current" : "") + (isActive ? " active" : "") + '" type="button" role="option" aria-selected="' + (isCurrent ? "true" : "false") + '" ' +
            'data-action="mp-select" data-provider="' + esc(p.id) + '" data-model="' + esc(m) + '" data-nav="' + navIndex + '">' +
            '<span class="mp-name">' + esc(m) + '</span>' +
            (isDefault ? '<span class="mp-badge def">' + esc(t("mp.defaultBadge")) + '</span>' : '') +
            (isCurrent ? '<span class="mp-check">' + icon("check", 15) + '</span>' : '') +
          '</button>';
        }
      }
      html += '</div></div>';
    }
  }
  list.innerHTML = html;
  if (preserveScroll) list.scrollTop = prevScrollTop;
  else {
    const activeEl = list.querySelector(".mp-item.active");
    if (activeEl && activeEl.scrollIntoView) activeEl.scrollIntoView({ block: "nearest" });
  }

  const prov = providerById(cur.provider);
  const isDef = cur.provider && cur.model && S.config.default_provider === cur.provider && S.config.default_model === cur.model;
  foot.innerHTML =
    '<div class="mp-current"><b>' + esc((prov ? prov.name : (cur.provider || "—")) + " / " + (cur.model || t("model.none"))) + '</b>' + esc(t("mp.currentLabel")) + '</div>' +
    '<div class="mp-foot-btns">' +
      (cur.model ? '<button class="btn small ghost" type="button" data-action="mp-set-default"' + (isDef ? " disabled" : "") + ' title="' + esc(t("mp.setDefaultTitle")) + '">' +
        icon("check", 13) + esc(isDef ? t("mp.isDefault") : t("mp.makeDefault")) + '</button>' : '') +
      '<button class="btn small primary-soft" type="button" data-action="mp-connect">' + icon("plug", 13) + esc(t("mp.connectProvider")) + '</button>' +
    '</div>';
}

async function selectModel(provider, model) {
  if (!provider || !model) return;
  const p = providerById(provider);
  if (p && !p.configured) {
    toast(t("toast.providerNotConfigured", { provider: providerDisplayName(provider) }), "info");
    return;
  }
  if ((ui.modelPicker && ui.modelPicker.busy) || (ui.providerPicker && ui.providerPicker.busy)) return;
  if (ui.modelPicker) { ui.modelPicker.busy = "1"; ui.modelPicker.error = ""; }
  if (ui.providerPicker) ui.providerPicker.busy = true;
  try {
    const res = await Bivir.call("session.set_model", { provider: provider, model: model });
    ui.modelPicker = null;
    ui.providerPicker = null;
    if (res && res.config) S.config = res.config;
    if (res && res.current) mergeSnapshot(res.current); else renderAll();
    renderBaseModals();
    toast(t("toast.modelSet", { provider: providerDisplayName(provider), model: modelDisplayName(provider, model) }), "ok", 2200);
    focusEl("#input");
  } catch (err) {
    if (ui.modelPicker) { ui.modelPicker.busy = ""; ui.modelPicker.error = err.message; renderModelPickerList(); }
    if (ui.providerPicker) { ui.providerPicker.busy = false; ppSetError(ui.providerPicker, provider, err.message); renderProviderPickerDetail(); }
    toast(err.message, "err");
  }
}

async function setDefaultToCurrent() {
  const cur = S.cur;
  if (!cur || !cur.provider || !cur.model) return;
  try {
    const res = await Bivir.call("config.set_default_model", { provider: cur.provider, model: cur.model });
    if (res && res.config) S.config = res.config;
    renderModelPickerList();
    toast(t("toast.defaultModelSet", { model: modelDisplayName(cur.provider, cur.model) }), "ok", 2200);
  } catch (err) {
    if (ui.modelPicker) { ui.modelPicker.error = err.message; renderModelPickerList(); }
    toast(err.message, "err");
  }
}

function mpMove(delta) {
  if (!ui.modelPicker) return;
  const flat = mpFlatItems(mpFilteredGroups());
  const n = flat.nav.length;
  if (!n) { ui.modelPicker.active = -1; renderModelPickerList(); return; }
  let i = ui.modelPicker.active;
  if (i < 0) i = delta > 0 ? -1 : 0;
  ui.modelPicker.active = ((i + delta) % n + n) % n;
  renderModelPickerList();
}

function mpSelectActive() {
  if (!ui.modelPicker || ui.modelPicker.busy) return;
  const flat = mpFlatItems(mpFilteredGroups());
  const it = flat.nav[ui.modelPicker.active];
  if (it) selectModel(it.provider, it.model);
}

function providerTestSummary(msg) {
  if (msg.ok) {
    const n = Array.isArray(msg.models) ? msg.models.length : 0;
    return n > 0 ? t("provider.test.okCount", { n: fmtInt(n) }) : t("provider.test.okNoModels");
  }
  let err = msg.error || "";
  if (!err) err = String(msg.message || "").replace(/^Не удалось подключиться:\s*/i, "").replace(/^Failed to connect:\s*/i, "");
  return t("provider.test.failed", { error: localizeError(err || t("err.unknown")) });
}

function onProviderTestResult(msg) {
  if (Array.isArray(msg.providers)) S.providers = msg.providers;
  const id = msg.id || "";
  const summary = providerTestSummary(msg);
  if (ui.settings) {
    ui.settings.testing = "";
    if (ui.settings.drafts && ui.settings.drafts[id]) delete ui.settings.drafts[id];
    ui.settings.testResult = { id: id, ok: !!msg.ok, message: summary };
    if (ui.settings.tab === "providers") renderSettingsBody(false);
  }
  if (ui.providerPicker) {
    if (ui.providerPicker.drafts && ui.providerPicker.drafts[id]) delete ui.providerPicker.drafts[id];
    ui.providerPicker.testing = "";
    ui.providerPicker.testResult = { id: id, ok: !!msg.ok, message: summary };
    renderProviderPickerDetail();
  }
  if (ui.modelPicker) renderModelPickerList();
  toast(providerDisplayName(id) + ": " + summary, msg.ok ? "ok" : "err", 4600);
}

/* ==========================================================================
   Shared provider helpers: saved keys & draft model search
   ========================================================================== */

function savedKeysHtml(p, ns) {
  const count = Number(p.key_count) || 0;
  if (count <= 0) return "";
  const hints = Array.isArray(p.key_hints) ? p.key_hints : [];
  const removeAction = ns === "pp" ? "pp-remove-key" : "prov-remove-key";
  let rows = "";
  for (let i = 0; i < hints.length; i++) {
    rows += '<div class="key-row' + (i === 0 ? " primary" : "") + '" style="--i:' + i + '">' +
      '<span class="key-ico">' + icon("key", 13) + '</span>' +
      '<code class="key-hint" title="' + esc(hints[i]) + '">' + esc(hints[i]) + '</code>' +
      (i === 0 ? '<span class="badge active-model">' + esc(t("keys.primary")) + '</span>' : '') +
      '<button class="icon-btn key-remove" type="button" data-action="' + removeAction + '" data-id="' + esc(p.id) + '" data-index="' + i + '" title="' + esc(t("keys.removeTitle")) + '" aria-label="' + esc(t("keys.removeTitle")) + '">' + icon("x", 13) + '</button>' +
    '</div>';
  }
  return '<div class="keys-box">' +
    '<div class="keys-head"><span class="keys-title">' + icon("key", 13) + esc(t("keys.title")) + '</span><span class="keys-count">' + esc(fmtInt(count)) + '</span></div>' +
    '<div class="keys-list">' + rows + '</div>' +
  '</div>';
}

function draftSearchBlockId(ns, id) {
  return "draft-search-block-" + ns + "-" + id;
}

function draftSearchZoneId(ns, id) {
  return "draft-search-zone-" + ns + "-" + id;
}

function draftSearchResultHtml(p, ns, searching, result) {
  if (!p) return "";
  const foundAction = ns === "pp" ? "pp-draft-model" : "prov-draft-model";
  const blockId = ' id="' + esc(draftSearchBlockId(ns, p.id)) + '"';
  if (searching) {
    return '<div class="draft-search-block searching"' + blockId + '>' +
      '<div class="draft-search-status">' + icon("loader", 14, "spin") + '<span>' + esc(t("pp.searching")) + '</span></div>' +
      '<div class="draft-search-skeleton"><i></i><i></i><i></i></div>' +
    '</div>';
  }
  if (!result) return "";
  if (!result.ok) {
    return '<div class="draft-search-block"' + blockId + '>' +
      '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(t("pp.searchFailed", { error: localizeError(result.error || t("err.unknown")) })) + '</span></div>' +
    '</div>';
  }
  const models = Array.isArray(result.models) ? result.models : [];
  if (!models.length) {
    return '<div class="draft-search-block"' + blockId + '><div class="pp-note">' + icon("info", 14) + '<span>' + esc(t("pp.searchEmpty")) + '</span></div></div>';
  }
  let rows = "";
  for (const m of models) {
    rows += '<button class="pp-model found" type="button" data-action="' + foundAction + '" data-id="' + esc(p.id) + '" data-model="' + esc(m) + '" title="' + esc(t("provider.foundBtnTitle", { model: m })) + '">' +
      '<span class="pp-model-ico">' + icon("atom", 15) + '</span>' +
      '<span class="pp-model-name">' + esc(m) + '</span>' +
      '<span class="badge live">' + esc(t("pp.draftBadge")) + '</span>' +
      '<span class="pp-model-go">' + icon("arrow-right", 14) + '</span>' +
    '</button>';
  }
  return '<div class="draft-search-block"' + blockId + '>' +
    '<div class="draft-search-head">' + icon("sparkles", 13) + '<span>' + esc(t("pp.foundModels", { n: fmtInt(models.length) })) + '</span></div>' +
    '<div class="pp-models">' + rows + '</div>' +
  '</div>';
}

function draftSearchScrollIntoView(ns, id) {
  if (!id) return;
  setTimeout(function () {
    const el = document.getElementById(draftSearchBlockId(ns, id));
    if (el && el.scrollIntoView) { try { el.scrollIntoView({ block: "nearest", behavior: "smooth" }); } catch (_) {} }
  }, 40);
}

function ppDraftCanSearch(p, draft) {
  if (!p) return false;
  const base = String((draft && draft.base_url) || "").trim();
  if (p.id === "custom" && !base) return false;
  const key = String((draft && draft.api_key) || "").trim();
  if (p.needs_key && !key && !p.has_key) return false;
  return true;
}

function ppUpdateSearchUI(id) {
  const pp = ui.providerPicker;
  if (!pp || !id) return;
  const p = providerById(id);
  if (!p) return;
  const searching = !!(pp.searching && pp.searching[p.id]);
  const sres = (pp.searchResults && pp.searchResults[p.id]) || null;
  const zone = document.getElementById(draftSearchZoneId("pp", p.id));
  if (zone) zone.innerHTML = draftSearchResultHtml(p, "pp", searching, sres);
  const btn = document.querySelector('#pp-section-' + p.id + ' [data-action="pp-search"]');
  if (btn) {
    btn.disabled = (pp.saving === p.id) || searching;
    btn.innerHTML = icon(searching ? "loader" : "search", 15, searching ? "spin" : "") + esc(searching ? t("pp.searching") : t("pp.findModels"));
  }
}

function providerUpdateSearchUI(id) {
  const st = ui.settings;
  if (!st || !id) return;
  const p = providerById(id);
  if (!p) return;
  const searching = !!(st.searching && st.searching[p.id]);
  const sres = (st.searchResults && st.searchResults[p.id]) || null;
  const zone = document.getElementById(draftSearchZoneId("settings", p.id));
  if (zone) zone.innerHTML = draftSearchResultHtml(p, "settings", searching, sres);
  const btn = document.querySelector('#prov-section-' + p.id + ' [data-action="prov-search"]');
  if (btn) {
    btn.disabled = (st.saving === p.id) || searching;
    btn.innerHTML = icon(searching ? "loader" : "search", 15, searching ? "spin" : "") + esc(searching ? t("pp.searching") : t("pp.findModels"));
  }
}

function ppOnFieldChange(id, field) {
  const pp = ui.providerPicker;
  if (!pp) return;
  if (field !== "api_key" && field !== "base_url") return;
  const p = providerById(id);
  if (!p) return;
  if (!pp.searchResults) pp.searchResults = {};
  delete pp.searchResults[id];
  const draft = ppEnsureDraft(p);
  if (ppDraftCanSearch(p, draft)) {
    providerPickerSearch(id, { auto: true });
  } else {
    ppUpdateSearchUI(id);
  }
}

function providerOnFieldChange(id, field) {
  const st = ui.settings;
  if (!st) return;
  if (field !== "api_key" && field !== "base_url") return;
  const p = providerById(id);
  if (!p) return;
  if (!st.searchResults) st.searchResults = {};
  delete st.searchResults[id];
  const draft = ensureDraft(p);
  if (ppDraftCanSearch(p, draft)) {
    providerSearch(id, { auto: true });
  } else if (st.tab === "providers") {
    providerUpdateSearchUI(id);
  }
}

function onProviderSearchResult(msg) {
  const id = msg.id || "";
  if (!id) return;
  const result = {
    ok: !!msg.ok,
    models: Array.isArray(msg.models) ? msg.models.slice() : [],
    error: msg.error || "",
  };
  const notify = function (state) {
    if (!state || state === "silent") return;
    if (result.ok && result.models.length) toast(t("pp.foundModels", { n: fmtInt(result.models.length) }), "ok", 2400);
    else if (!result.ok) toast(t("pp.searchFailed", { error: localizeError(result.error || t("err.unknown")) }), "err", 4200);
  };
  if (ui.providerPicker) {
    const pp = ui.providerPicker;
    const state = pp.searching && pp.searching[id];
    if (pp.searching) delete pp.searching[id];
    if (!pp.searchResults) pp.searchResults = {};
    pp.searchResults[id] = result;
    ppUpdateSearchUI(id);
    notify(state);
  }
  if (ui.settings) {
    const st = ui.settings;
    const state = st.searching && st.searching[id];
    if (st.searching) delete st.searching[id];
    if (!st.searchResults) st.searchResults = {};
    st.searchResults[id] = result;
    if (st.tab === "providers") providerUpdateSearchUI(id);
    notify(state);
  }
}

async function applyDraftModel(ns, id, model) {
  const p = providerById(id);
  if (!p || !model) return;
  const pp = ns === "pp" ? ui.providerPicker : null;
  const st = ns === "settings" ? ui.settings : null;
  const draft = ns === "pp" ? (pp ? ppEnsureDraft(p) : null) : (st ? ensureDraft(p) : null);
  if (!draft) return;
  const baseURL = String(draft.base_url || "").trim();
  if (p.id === "custom" && !baseURL) {
    if (ns === "pp" && pp) { ppSetError(pp, p.id, t("provider.errCustomBase")); renderProviderPickerDetail(); focusEl("#pp-base-" + p.id); }
    else if (st) { setProviderError(p.id, t("provider.errCustomBase")); renderSettingsBody(false); focusEl("#prov-base-" + p.id); }
    return;
  }
  if (ns === "pp" && pp) {
    if (pp.saving) return;
    pp.saving = p.id;
    ppSetError(pp, p.id, "");
    renderProviderPickerDetail();
  } else if (st) {
    if (st.saving) return;
    st.saving = p.id;
    setProviderError(p.id, "");
    renderSettingsBody(false);
  }
  try {
    const res = await Bivir.call("providers.save", { id: p.id, api_key: draft.api_key, base_url: draft.base_url, model: model });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    if (ns === "pp" && ui.providerPicker) {
      const cur = ui.providerPicker;
      delete cur.drafts[p.id];
      delete cur.searchResults[p.id];
      delete cur.searching[p.id];
      cur.saving = "";
      ppSetError(cur, p.id, "");
      renderProviderPickerDetail();
    } else if (ns === "settings" && ui.settings) {
      const cur = ui.settings;
      delete cur.drafts[p.id];
      if (cur.searchResults) delete cur.searchResults[p.id];
      if (cur.searching) delete cur.searching[p.id];
      cur.saving = "";
      setProviderError(p.id, "");
      renderSettingsBody(false);
    }
    await selectModel(p.id, model);
  } catch (err) {
    if (ns === "pp" && ui.providerPicker) {
      ui.providerPicker.saving = "";
      ppSetError(ui.providerPicker, p.id, err.message);
      renderProviderPickerDetail();
    } else if (ns === "settings" && ui.settings) {
      ui.settings.saving = "";
      setProviderError(p.id, err.message);
      renderSettingsBody(false);
    }
    toast(err.message, "err");
  }
}

/* ==========================================================================
   Provider picker
   ========================================================================== */

function preferredModelForProvider(p) {
  if (!p) return "";
  const models = Array.isArray(p.models) ? p.models : [];
  if (!models.length) return "";
  const curModel = S.cur && S.cur.provider === p.id ? S.cur.model : "";
  if (curModel && models.indexOf(curModel) >= 0) return curModel;
  if (S.config.default_provider === p.id && models.indexOf(S.config.default_model) >= 0) return S.config.default_model;
  return models[0];
}

function ppSetError(pp, id, message) {
  if (!pp) return;
  if (!pp.errors) pp.errors = {};
  if (message) pp.errors[id] = message;
  else delete pp.errors[id];
}

function ppHasError(pp, id) {
  return (pp && pp.errors && pp.errors[id]) || "";
}

function openProviderPicker(providerId) {
  closePopover();
  if (ui.palette) ui.palette = null;
  if (ui.modelPicker) ui.modelPicker = null;
  if (ui.folderPicker) ui.folderPicker = null;
  ui.settings = null;
  ui.rename = null;
  ui.remove = null;
  const curId = S.cur && S.cur.provider ? S.cur.provider : "";
  let active = providerId || curId || (S.providers[0] && S.providers[0].id) || "";
  if (!providerById(active)) active = S.providers.length ? S.providers[0].id : "";
  if (!ui.providerCollapsed) ui.providerCollapsed = { settings: {}, pp: {} };
  ui.providerCollapsed.pp = {};
  if (providerId && active) providerSetCollapsed("pp", active, false);
  ui.providerPicker = {
    providerId: active, drafts: {}, errors: {}, saving: "", testing: "", testResult: null,
    searching: {}, searchResults: {}, keyBusy: "",
  };
  renderBaseModals();
  for (const p of S.providers) ppMaybeAutoSearch(p.id, 180, p.id === active);
  if (providerId) {
    revealProviderSection("pp-section-", active);
  } else {
    focusEl(".pp-section .pp-model.current") || focusEl(".pp-section .pp-model");
    const ae = document.activeElement;
    if (!ae || ae === document.body) focusEl(".modal.provider-modal .modal-head .icon-btn");
  }
}

function ppEnsureDraft(p) {
  const pp = ui.providerPicker;
  if (!pp) return null;
  let d = pp.drafts[p.id];
  if (!d) {
    d = {
      api_key: "",
      base_url: p.base_url || p.default_base_url || "",
      model: "",
      showKey: false,
    };
    pp.drafts[p.id] = d;
  }
  return d;
}

// ppMaybeAutoSearch kicks off a draft model lookup without saving when the
// provider can already be queried (env/stored key, local server, etc.) and has
// no model list yet — so models simply appear for every provider.
function ppMaybeAutoSearch(id, delay, allowLocal) {
  const pp = ui.providerPicker;
  if (!pp) return;
  const p = providerById(id);
  if (!p) return;
  if (p.local && !allowLocal) return;
  if ((p.models || []).length) return;
  const draft = ppEnsureDraft(p);
  if (!ppDraftCanSearch(p, draft)) return;
  if (pp.searching[p.id] || pp.searchResults[p.id]) return;
  setTimeout(function () {
    if (ui.providerPicker !== pp) return;
    const cur = providerById(p.id);
    if (!cur || (cur.models || []).length) return;
    if (cur.local && !allowLocal) return;
    const d = ppEnsureDraft(cur);
    if (!ppDraftCanSearch(cur, d)) return;
    if (pp.searching[cur.id] || pp.searchResults[cur.id]) return;
    providerPickerSearch(cur.id, { auto: true, silent: true });
  }, delay || 150);
}

async function providerPickerSearch(id, opts) {
  opts = opts || {};
  const pp = ui.providerPicker;
  if (!pp) return;
  const p = providerById(id || pp.providerId);
  if (!p) return;
  if (!pp.searching) pp.searching = {};
  if (!pp.searchResults) pp.searchResults = {};
  if (pp.searching[p.id]) return;
  const draft = ppEnsureDraft(p);
  ppSetError(pp, p.id, "");
  if (p.id === "custom" && !String(draft.base_url || "").trim()) {
    if (!opts.auto) {
      ppSetError(pp, p.id, t("provider.errCustomBase"));
      renderProviderPickerDetail();
      focusEl("#pp-base-" + p.id);
    }
    return;
  }
  if (p.needs_key && !String(draft.api_key || "").trim() && !p.has_key) {
    if (!opts.auto) {
      ppSetError(pp, p.id, t("provider.keyNeeded"));
      renderProviderPickerDetail();
      focusEl("#pp-key-" + p.id);
    }
    return;
  }
  pp.searching[p.id] = opts.silent ? "silent" : (opts.auto ? "auto" : true);
  delete pp.searchResults[p.id];
  ppUpdateSearchUI(p.id);
  if (!opts.silent) draftSearchScrollIntoView("pp", p.id);
  try {
    await Bivir.call("providers.search", { id: p.id, api_key: draft.api_key, base_url: draft.base_url });
  } catch (err) {
    if (ui.providerPicker === pp) {
      delete pp.searching[p.id];
      pp.searchResults[p.id] = { ok: false, models: [], error: err.message };
      ppUpdateSearchUI(p.id);
    }
  }
}

function ppItemMeta(p) {
  if (p.testing) return t("provider.testingShort");
  if (p.configured) {
    if (p.local) return t("provider.list.local");
    if (p.has_key) return t("provider.list.keySaved");
    return t("provider.list.configured");
  }
  return t("provider.list.notConfigured");
}

function providerPickerOverlayHtml() {
  const pp = ui.providerPicker;
  if (!pp) return "";
  return '<div class="overlay" data-modal="provider">' +
    '<div class="modal provider-modal" role="dialog" aria-modal="true" aria-label="' + esc(t("pp.title")) + '">' +
      '<div class="modal-head">' +
        '<span class="modal-ico">' + icon("plug", 18) + '</span>' +
        '<h2 class="modal-title">' + esc(t("pp.title")) + '</h2>' +
        '<button class="icon-btn" type="button" data-action="close-modal" title="' + esc(t("common.closeEsc")) + '" aria-label="' + esc(t("common.close")) + '">' + icon("x", 18) + '</button>' +
      '</div>' +
      '<div class="pp-toolbar">' +
        '<div class="pp-side-title">' + esc(t("pp.providers")) + '</div>' +
        '<button class="pp-add" type="button" data-action="pp-custom">' + icon("plus", 14) + '<span>' + esc(t("pp.addCustom")) + '</span></button>' +
      '</div>' +
      '<div class="pp-body" id="pp-body">' + providerPickerListHtml() + '</div>' +
    '</div>' +
  '</div>';
}

function providerPickerModelsHtml(p) {
  const models = Array.isArray(p.models) ? p.models : [];
  if (!models.length) return "";
  const presetSet = {}, customSet = {}, liveSet = {};
  for (const m of (p.preset_models || [])) presetSet[m] = true;
  for (const m of (p.custom_models || [])) customSet[m] = true;
  for (const m of (p.live_models || [])) liveSet[m] = true;
  let rows = "";
  for (const m of models) {
    const isCurrent = S.cur && S.cur.provider === p.id && S.cur.model === m;
    const isDef = S.config.default_provider === p.id && S.config.default_model === m;
    let badges = "";
    if (isDef) badges += '<span class="badge active-model">' + esc(t("provider.models.badge.default")) + '</span>';
    if (customSet[m]) badges += '<span class="badge custom">' + esc(t("provider.models.badge.custom")) + '</span>';
    else if (presetSet[m]) badges += '<span class="badge preset">' + esc(t("provider.models.badge.preset")) + '</span>';
    if (liveSet[m]) badges += '<span class="badge live">' + esc(t("provider.models.badge.live")) + '</span>';
    rows += '<button class="pp-model' + (isCurrent ? " current" : "") + '" type="button" data-action="pp-model" data-provider="' + esc(p.id) + '" data-model="' + esc(m) + '">' +
      '<span class="pp-model-ico">' + icon("atom", 15) + '</span>' +
      '<span class="pp-model-name">' + esc(m) + '</span>' + badges +
      (isCurrent ? '<span class="pp-model-check">' + icon("check", 15) + '</span>' : '<span class="pp-model-go">' + icon("arrow-right", 14) + '</span>') +
    '</button>';
  }
  return '<div class="pp-section-title">' + esc(t("pp.models")) + '</div>' +
    '<div class="pp-models">' + rows + '</div>';
}

function providerPickerSectionHtml(p) {
  const pp = ui.providerPicker;
  if (!pp) return "";
  const draft = ppEnsureDraft(p);
  const isCurrent = S.cur && S.cur.provider === p.id;
  const dotCls = p.err ? "err" : (p.configured || p.testing ? "on" : "");
  const collapsed = providerIsCollapsed("pp", p.id);
  let html = '<section class="pp-section' + (collapsed ? " collapsed" : "") + '" id="pp-section-' + esc(p.id) + '" data-provider="' + esc(p.id) + '">';
  html += '<button class="pp-head" type="button" data-action="provider-toggle" data-ns="pp" data-id="' + esc(p.id) + '" aria-expanded="' + (collapsed ? "false" : "true") + '" aria-controls="pp-body-' + esc(p.id) + '">' +
    '<span class="pp-chev">' + icon(collapsed ? "chevron-right" : "chevron-down", 15) + '</span>' +
    '<span class="pp-head-text">' +
      '<span class="prov-dot ' + dotCls + (p.testing ? " pulse" : "") + '"></span>' +
      '<span class="pd-name">' + esc(p.name) + '</span>' +
      '<span class="pd-kind">' + esc(providerKindLabel(p)) + '</span>' +
      (isCurrent ? '<span class="pp-now">' + icon("check", 12) + esc(t("pp.currentTag")) + '</span>' : '') +
    '</span>' +
    '<span class="pp-section-meta">' + esc(ppItemMeta(p)) + '</span>' +
  '</button>';
  html += '<div class="pp-section-body" id="pp-body-' + esc(p.id) + '"' + (collapsed ? ' hidden' : '') + '>';
  const err = ppHasError(pp, p.id);
  if (err) {
    html += '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(err) + '</span></div>';
  }
  html += providerStatusBlock(p, pp.testResult && pp.testResult.id === p.id ? pp.testResult : null, pp.testing === p.id);

  const searching = !!(pp.searching && pp.searching[p.id]);
  const sres = (pp.searchResults && pp.searchResults[p.id]) || null;
  html += providerPickerModelsHtml(p);

  const busy = pp.saving === p.id;
  const keyBusy = pp.keyBusy === p.id;
  const testing = pp.testing === p.id || !!p.testing;
  const keyCount = Number(p.key_count) || 0;
  const keyPlaceholder = keyCount > 0
    ? t("keys.addPh")
    : (p.has_key ? t("provider.keyPhStored") : (p.env_key ? t("provider.keyPhEnv", { env: p.env_key }) : t("provider.keyPh")));
  const basePh = p.id === "custom" ? "https://api.example.com/v1" : (p.default_base_url || "https://…");
  const modelLabel = t("pp.modelOptional");

  html += '<div class="pd-card pp-connect"><div class="pd-card-title">' + icon("key", 14) + esc(t("pp.connectTitle")) + '</div>';
  html += '<div class="field"><label for="pp-key-' + esc(p.id) + '">' + esc(p.needs_key ? t("provider.apiKey") : t("provider.apiKeyOptional")) + '</label>' +
    '<div class="input-wrap">' +
      '<input class="input mono" id="pp-key-' + esc(p.id) + '" type="' + (draft.showKey ? "text" : "password") + '" data-pp-field="api_key" data-id="' + esc(p.id) + '" value="' + esc(draft.api_key) + '" placeholder="' + esc(keyPlaceholder) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(t("provider.apiKey")) + '">' +
      '<button class="eye-btn" type="button" data-action="pp-toggle-key" data-id="' + esc(p.id) + '" title="' + esc(draft.showKey ? t("provider.hideKey") : t("provider.showKey")) + '" aria-label="' + esc(draft.showKey ? t("provider.hideKey") : t("provider.showKey")) + '">' + icon(draft.showKey ? "eye-off" : "eye", 16) + '</button>' +
    '</div>' +
    '<div class="key-add-line">' +
      '<button class="btn small primary-soft" type="button" data-action="pp-add-key" data-id="' + esc(p.id) + '"' + ((busy || keyBusy) ? ' disabled' : '') + '>' +
        icon(keyBusy ? "loader" : "plus", 13, keyBusy ? "spin" : "") + esc(t("keys.addBtn")) + '</button>' +
    '</div>' +
    savedKeysHtml(p, "pp") +
    '</div>';
  html += '<div class="field"><label for="pp-base-' + esc(p.id) + '">Base URL</label>' +
    '<input class="input mono" id="pp-base-' + esc(p.id) + '" type="text" data-pp-field="base_url" data-id="' + esc(p.id) + '" value="' + esc(draft.base_url) + '" placeholder="' + esc(basePh) + '" autocomplete="off" spellcheck="false" aria-label="Base URL"></div>';
  html += '<div class="field"><label for="pp-model-' + esc(p.id) + '">' + esc(modelLabel) + '</label>' +
    '<input class="input mono" id="pp-model-' + esc(p.id) + '" type="text" data-pp-field="model" data-id="' + esc(p.id) + '" value="' + esc(draft.model) + '" placeholder="' + esc(t("pp.modelPh")) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(modelLabel) + '"></div>';
  html += '<div class="pd-actions">' +
    '<button class="btn primary" type="button" data-action="pp-save" data-id="' + esc(p.id) + '"' + ((busy || testing) ? ' disabled' : '') + '>' +
      icon(busy ? "loader" : "check", 15, busy ? "spin" : "") + esc(busy ? t("common.saving") : t("pp.saveUse")) + '</button>' +
    '<button class="btn" type="button" data-action="pp-search" data-id="' + esc(p.id) + '"' + ((busy || searching) ? ' disabled' : '') + '>' +
      icon(searching ? "loader" : "search", 15, searching ? "spin" : "") + esc(searching ? t("pp.searching") : t("pp.findModels")) + '</button>' +
    '<button class="btn" type="button" data-action="pp-test" data-id="' + esc(p.id) + '"' + ((busy || testing) ? ' disabled' : '') + '>' +
      icon(testing ? "loader" : "zap", 15, testing ? "spin" : "") + esc(testing ? t("provider.testing") : t("provider.test")) + '</button>' +
    (p.docs ? '<button class="btn ghost" type="button" data-action="provider-docs" data-url="' + esc(p.docs) + '" title="' + esc(p.docs) + '">' + icon("external", 14) + esc(t("provider.docs")) + '</button>' : '') +
    (p.key_source === "config" ? '<button class="btn ghost" type="button" data-action="pp-clear-key" data-id="' + esc(p.id) + '" title="' + esc(t("provider.clearKeyTitle")) + '">' + icon("trash", 14) + esc(keyCount > 1 ? t("keys.clearAll") : t("provider.clearKey")) + '</button>' : '') +
  '</div>';
  html += '<div id="' + esc(draftSearchZoneId("pp", p.id)) + '">' + draftSearchResultHtml(p, "pp", searching, sres) + '</div>';
  html += '</div>';
  html += '</div>';
  html += '</section>';
  return html;
}

function providerPickerListHtml() {
  if (!ui.providerPicker) return "";
  if (!S.providers.length) return '<div class="mp-empty">' + esc(t("pp.missing")) + '</div>';
  let html = '<div class="pp-stack">';
  for (const p of S.providers) html += providerPickerSectionHtml(p);
  html += '</div>';
  return html;
}

function providerPickerDetailHtml() {
  return providerPickerListHtml();
}

function renderProviderPickerDetail() {
  if (!ui.providerPicker) return;
  const host = document.getElementById("pp-body");
  if (!host) { renderBaseModals(); return; }
  const scrollTop = host.scrollTop;
  host.innerHTML = providerPickerListHtml();
  host.scrollTop = scrollTop;
}

function renderProviderPickerShell() {
  if (!ui.providerPicker) return;
  renderBaseModals();
}

function ppSelectProvider(id) {
  const pp = ui.providerPicker;
  if (!pp || !providerById(id)) return;
  pp.providerId = id;
  ppSetError(pp, id, "");
  const wasCollapsed = providerIsCollapsed("pp", id);
  providerSetCollapsed("pp", id, false);
  if (wasCollapsed) renderProviderPickerDetail();
  revealProviderSection("pp-section-", id, id === "custom" ? "#pp-base-" + id : "#pp-key-" + id);
  ppMaybeAutoSearch(id, 180, true);
}

async function providerPickerSave(id) {
  const pp = ui.providerPicker;
  if (!pp || pp.saving) return;
  const p = providerById(id || pp.providerId);
  if (!p) return;
  const draft = ppEnsureDraft(p);
  const model = String(draft.model || "").trim();
  const baseURL = String(draft.base_url || "").trim();
  const found = (pp.searchResults && pp.searchResults[p.id]) || null;
  ppSetError(pp, p.id, "");
  if (p.id === "custom" && !baseURL) {
    ppSetError(pp, p.id, t("provider.errCustomBase"));
    renderProviderPickerDetail();
    focusEl("#pp-base-" + p.id);
    return;
  }
  pp.saving = p.id;
  pp.testResult = null;
  renderProviderPickerDetail();
  try {
    const res = await Bivir.call("providers.save", {
      id: p.id, api_key: draft.api_key, base_url: draft.base_url, model: model,
    });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    delete pp.drafts[p.id];
    delete pp.searchResults[p.id];
    delete pp.searching[p.id];
    pp.saving = "";
    ppSetError(pp, p.id, "");
    const updated = providerById(p.id);
    let target = model;
    if (!target) target = preferredModelForProvider(updated);
    if (!target && found && found.ok && Array.isArray(found.models) && found.models.length) target = found.models[0];
    if (target) {
      await selectModel(p.id, target);
      return;
    }
    // No model yet: save happened, now discover models automatically from the API.
    renderProviderPickerDetail();
    renderTopbar();
    toast(t("toast.savedSearching"), "info", 2000);
    await providerPickerTest(p.id);
  } catch (err) {
    pp.saving = "";
    ppSetError(pp, p.id, err.message);
    renderProviderPickerDetail();
  }
}

async function providerPickerAddKey(id) {
  const pp = ui.providerPicker;
  if (!pp || pp.keyBusy) return;
  const p = providerById(id || pp.providerId);
  if (!p) return;
  const draft = ppEnsureDraft(p);
  const key = String(draft.api_key || "").trim();
  ppSetError(pp, p.id, "");
  if (!key) {
    ppSetError(pp, p.id, t("keys.enter"));
    renderProviderPickerDetail();
    focusEl("#pp-key-" + p.id);
    return;
  }
  pp.keyBusy = p.id;
  renderProviderPickerDetail();
  try {
    const res = await Bivir.call("providers.add_key", { id: p.id, api_key: key });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    if (ui.providerPicker !== pp) return;
    pp.keyBusy = "";
    draft.api_key = "";
    draft.showKey = false;
    delete pp.searchResults[p.id];
    ppSetError(pp, p.id, "");
    renderProviderPickerDetail();
    renderTopbar();
    if (ui.modelPicker) renderModelPickerList();
    toast(t("keys.added"), "ok", 2200);
  } catch (err) {
    if (ui.providerPicker === pp) {
      pp.keyBusy = "";
      ppSetError(pp, p.id, err.message);
      renderProviderPickerDetail();
    }
    toast(err.message, "err");
  }
}

async function providerPickerRemoveKey(id, index) {
  const pp = ui.providerPicker;
  if (!pp || pp.keyBusy) return;
  const p = providerById(id || pp.providerId);
  if (!p) return;
  const idx = Number(index);
  if (!isFinite(idx) || idx < 0) return;
  pp.keyBusy = p.id;
  ppSetError(pp, p.id, "");
  renderProviderPickerDetail();
  try {
    const res = await Bivir.call("providers.remove_key", { id: p.id, index: idx });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    if (ui.providerPicker !== pp) return;
    pp.keyBusy = "";
    delete pp.searchResults[p.id];
    ppSetError(pp, p.id, "");
    renderProviderPickerDetail();
    renderTopbar();
    if (ui.modelPicker) renderModelPickerList();
    toast(t("keys.removed"), "ok", 2200);
  } catch (err) {
    if (ui.providerPicker === pp) {
      pp.keyBusy = "";
      ppSetError(pp, p.id, err.message);
      renderProviderPickerDetail();
    }
    toast(err.message, "err");
  }
}

async function providerPickerTest(id) {
  const pp = ui.providerPicker;
  if (!pp || pp.testing) return;
  const p = providerById(id || pp.providerId);
  if (!p) return;
  if (p.testing) return;
  ppSetError(pp, p.id, "");
  pp.testResult = null;
  const draft = ppEnsureDraft(p);
  const payload = { id: p.id, api_key: draft.api_key, base_url: draft.base_url, model: String(draft.model || "").trim() };
  if (p.id === "custom" && !String(payload.base_url || "").trim()) {
    ppSetError(pp, p.id, t("provider.errCustomBase"));
    renderProviderPickerDetail();
    focusEl("#pp-base-" + p.id);
    return;
  }
  pp.testing = p.id;
  renderProviderPickerDetail();
  try {
    const res = await Bivir.call("providers.test", payload);
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    if (res && res.started === false) toast(t("provider.testAlreadyRunning"), "info", 1800);
    delete pp.drafts[p.id];
    if (ui.providerPicker === pp) {
      pp.testing = "";
      renderProviderPickerDetail();
    }
  } catch (err) {
    const cur = providerById(p.id);
    if (cur) cur.testing = false;
    if (ui.providerPicker === pp) {
      pp.testing = "";
      ppSetError(pp, p.id, err.message);
      renderProviderPickerDetail();
    }
  }
}

async function providerPickerClearKey(id) {
  const pp = ui.providerPicker;
  if (!pp || pp.saving) return;
  const p = providerById(id || pp.providerId);
  if (!p) return;
  pp.saving = p.id;
  ppSetError(pp, p.id, "");
  pp.testResult = null;
  renderProviderPickerDetail();
  try {
    const res = await Bivir.call("providers.clear_key", { id: p.id });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    delete pp.drafts[p.id];
    delete pp.searchResults[p.id];
    delete pp.searching[p.id];
    pp.saving = "";
    ppSetError(pp, p.id, "");
    renderProviderPickerDetail();
    renderTopbar();
    toast(t("toast.keyCleared", { provider: p.name }), "ok", 2400);
  } catch (err) {
    pp.saving = "";
    ppSetError(pp, p.id, err.message);
    renderProviderPickerDetail();
  }
}

/* ==========================================================================
   Custom folder picker
   ========================================================================== */

function folderListHtml(fp) {
  if (fp.loading) {
    return '<div class="folder-empty"><span class="folder-loading">' + icon("loader", 16, "spin") + '<span>' + esc(t("folder.loading")) + '</span></span></div>';
  }
  if (!fp.path) {
    return '<div class="folder-empty"><b>' + esc(t("folder.pickDrive")) + '</b></div>';
  }
  if (!fp.dirs.length) {
    return '<div class="folder-empty"><b>' + esc(t("folder.emptyTitle")) + '</b></div>';
  }
  let rows = "";
  for (const d of fp.dirs) {
    rows += '<button class="folder-row" type="button" role="option" data-action="folder-open" data-path="' + esc(d.path) + '" title="' + esc(d.path) + '">' +
      '<span class="folder-row-ico">' + icon("folder", 16) + '</span>' +
      '<span class="folder-row-name">' + esc(d.name) + '</span>' +
      icon("chevron-right", 14, "folder-row-chev") +
    '</button>';
  }
  return rows;
}

function folderSideHtml(fp) {
  let html = '<div class="folder-side-title">' + esc(t("folder.places")) + '</div>';
  if (fp.places.length) {
    for (const p of fp.places) {
      const active = fp.path && p.path === fp.path;
      html += '<button class="folder-side-item' + (active ? " active" : "") + '" type="button" data-action="folder-open" data-path="' + esc(p.path) + '" title="' + esc(p.path) + '">' +
        icon(p.id === "home" ? "home" : p.id === "pictures" ? "image" : p.id === "downloads" ? "arrow-down" : "folder", 15) +
        '<span>' + esc(t("folder.place." + p.id)) + '</span></button>';
    }
  }
  html += '<div class="folder-side-title" style="margin-top:10px">' + esc(t("folder.drives")) + '</div>';
  for (const r of fp.roots) {
    const active = fp.path && r.path === fp.path;
    html += '<button class="folder-side-item' + (active ? " active" : "") + '" type="button" data-action="folder-open" data-path="' + esc(r.path) + '" title="' + esc(r.path) + '">' +
      icon("hard-drive", 15) + '<span>' + esc(r.name) + '</span></button>';
  }
  return html;
}

function folderPickerOverlayHtml() {
  const fp = ui.folderPicker;
  const pathText = fp.path || t("folder.noPath");
  return '<div class="overlay" data-modal="folder">' +
    '<div class="modal folder-modal" role="dialog" aria-modal="true" aria-label="' + esc(t("folder.title")) + '">' +
      '<div class="modal-head">' +
        '<span class="modal-ico">' + icon("folder", 18) + '</span>' +
        '<h2 class="modal-title">' + esc(t("folder.title")) + '</h2>' +
        '<button class="icon-btn" type="button" data-action="close-modal" title="' + esc(t("common.closeEsc")) + '" aria-label="' + esc(t("common.close")) + '">' + icon("x", 18) + '</button>' +
      '</div>' +
      '<div class="folder-layout">' +
        '<div class="folder-side">' + folderSideHtml(fp) + '</div>' +
        '<div class="folder-main">' +
          '<div class="folder-bar">' +
            '<button class="icon-btn" type="button" data-action="folder-up"' + (fp.parent && !fp.busy ? '' : ' disabled') + ' title="' + esc(t("folder.up")) + '" aria-label="' + esc(t("folder.up")) + '">' + icon("arrow-up", 16) + '</button>' +
            '<div class="folder-path-wrap">' +
              icon("folder", 14) +
              '<input id="folder-path-input" class="input mono folder-path-input" type="text" value="' + esc(fp.input) + '" placeholder="' + esc(t("folder.pathPh")) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(t("folder.pathLabel")) + '"' + (fp.busy ? ' disabled' : '') + '>' +
              '<button class="btn tiny" type="button" data-action="folder-go"' + (fp.busy ? ' disabled' : '') + '>' + esc(t("folder.go")) + '</button>' +
            '</div>' +
          '</div>' +
          '<div class="folder-new">' +
            '<button class="btn small ghost folder-new-btn" type="button" data-action="folder-new-open"' + ((fp.busy || fp.loading || !fp.path || fp.creating) ? ' disabled' : '') + '>' +
              icon("folder-plus", 14) + esc(t("folder.newFolder")) +
            '</button>' +
            (fp.newOpen ? '<div class="folder-new-form">' +
              '<input id="folder-new-input" class="input folder-new-input" type="text" value="' + esc(fp.newName || "") + '" placeholder="' + esc(t("folder.newFolderPh")) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(t("folder.newFolderPh")) + '"' + (fp.creating ? ' disabled' : '') + '>' +
              '<button class="btn small primary-soft" type="button" data-action="folder-new-create"' + (fp.creating ? ' disabled' : '') + '>' + icon(fp.creating ? "loader" : "check", 13, fp.creating ? "spin" : "") + esc(t("folder.create")) + '</button>' +
              '<button class="btn small ghost folder-new-cancel" type="button" data-action="folder-new-cancel" title="' + esc(t("common.cancel")) + '" aria-label="' + esc(t("common.cancel")) + '"' + (fp.creating ? ' disabled' : '') + '>' + icon("x", 13) + '</button>' +
            '</div>' : '') +
          '</div>' +
          (fp.newError ? '<div class="form-error folder-new-error">' + icon("alert", 15) + '<span>' + esc(fp.newError) + '</span></div>' : '') +
          (fp.error ? '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(fp.error) + '</span></div>' : '') +
          '<div class="folder-list" id="folder-list" role="listbox" aria-label="' + esc(t("folder.listAria")) + '">' + folderListHtml(fp) + '</div>' +
        '</div>' +
      '</div>' +
      '<div class="modal-foot folder-foot">' +
        '<div class="folder-current" title="' + esc(pathText) + '">' + icon("folder", 14) + '<span>' + esc(pathText) + '</span></div>' +
        '<div class="foot-btns">' +
          '<button class="btn ghost" type="button" data-action="close-modal"' + (fp.busy ? ' disabled' : '') + '>' + esc(t("common.cancel")) + '</button>' +
          '<button class="btn primary" type="button" data-action="folder-choose"' + ((fp.busy || fp.loading || !fp.path) ? ' disabled' : '') + '>' +
            icon(fp.busy ? "loader" : "check", 15, fp.busy ? "spin" : "") + esc(fp.busy ? t("folder.choosing") : t("folder.choose")) + '</button>' +
        '</div>' +
      '</div>' +
    '</div>' +
  '</div>';
}

function newFolderPickerState(target) {
  return {
    path: "", name: "", parent: "", isRoot: false, dirs: [], roots: [], places: [],
    input: "", loading: true, error: "", busy: false, seq: 0,
    newOpen: false, newName: "", newError: "", creating: false,
    target: target || "chat", // "chat" changes the open chat folder, "project" fills the project dialog
  };
}

function openFolderPicker() {
  if (S.cur && S.cur.running) {
    toast(t("toast.waitBeforeFolder"), "info");
    return;
  }
  closePopover();
  ui.settings = null;
  ui.providerPicker = null;
  ui.modelPicker = null;
  ui.palette = null;
  ui.rename = null;
  ui.remove = null;
  ui.project = null;
  ui.folderPicker = newFolderPickerState("chat");
  renderBaseModals();
  // Start browsing from the open chat's own project folder.
  const start = typeof currentWorkspacePath === "function" ? currentWorkspacePath() : ((S.app && S.app.workspace) || "");
  loadFolderPicker(start);
}

// openProjectFolderPicker browses for a project folder while keeping the
// project dialog (with its typed name) underneath.
function openProjectFolderPicker() {
  const pj = ui.project;
  if (!pj || pj.busy) return;
  const cur = S.cur || {};
  const start = String(pj.path || "").trim() || cur.workspace || (S.app && S.app.workspace) || "";
  ui.folderPicker = newFolderPickerState("project");
  renderBaseModals();
  loadFolderPicker(start);
}

async function loadFolderPicker(path) {
  const fp = ui.folderPicker;
  if (!fp) return;
  fp.loading = true;
  fp.error = "";
  fp.newOpen = false;
  fp.newName = "";
  fp.newError = "";
  fp.creating = false;
  fp.seq = (fp.seq || 0) + 1;
  const seq = fp.seq;
  renderBaseModals();
  try {
    const res = await Bivir.call("fs.list_dirs", { path: path || "" });
    if (!ui.folderPicker || ui.folderPicker !== fp || fp.seq !== seq) return;
    fp.path = res && res.path ? res.path : "";
    fp.name = res && res.name ? res.name : "";
    fp.parent = res && res.parent ? res.parent : "";
    fp.isRoot = !!(res && res.is_root);
    fp.dirs = res && Array.isArray(res.dirs) ? res.dirs : [];
    fp.roots = res && Array.isArray(res.roots) ? res.roots : [];
    fp.places = res && Array.isArray(res.places) ? res.places : [];
    fp.input = fp.path;
    fp.loading = false;
    renderBaseModals();
    const inp = focusEl("#folder-path-input");
    if (inp && inp.select) { try { inp.select(); } catch (_) { /* ignore */ } }
  } catch (err) {
    if (!ui.folderPicker || ui.folderPicker !== fp) return;
    fp.loading = false;
    fp.error = err.message;
    renderBaseModals();
  }
}

function folderNavigate(path) {
  if (!ui.folderPicker || ui.folderPicker.busy || ui.folderPicker.creating) return;
  loadFolderPicker(path || "");
}

function folderGo(value) {
  const fp = ui.folderPicker;
  if (!fp || fp.busy || fp.creating) return;
  const raw = String(value == null ? fp.input : value).trim();
  loadFolderPicker(raw);
}

function openNewFolderForm() {
  const fp = ui.folderPicker;
  if (!fp || fp.busy || fp.loading || fp.creating || !fp.path) return;
  fp.newOpen = true;
  fp.newName = "";
  fp.newError = "";
  renderBaseModals();
  focusEl("#folder-new-input");
}

function cancelNewFolderForm() {
  const fp = ui.folderPicker;
  if (!fp || fp.creating) return;
  fp.newOpen = false;
  fp.newName = "";
  fp.newError = "";
  renderBaseModals();
  focusEl('[data-action="folder-new-open"]');
}

async function createFolderInPicker() {
  const fp = ui.folderPicker;
  if (!fp || fp.creating || fp.loading || fp.busy || !fp.path) return;
  const parent = fp.path;
  fp.creating = true;
  fp.newError = "";
  renderBaseModals();
  focusEl("#folder-new-input");
  try {
    await Bivir.call("fs.create_dir", { path: parent, name: String(fp.newName || "") });
    if (!ui.folderPicker || ui.folderPicker !== fp) return;
    fp.creating = false;
    fp.newOpen = false;
    fp.newName = "";
    fp.newError = "";
    await loadFolderPicker(parent);
  } catch (err) {
    if (!ui.folderPicker || ui.folderPicker !== fp) return;
    fp.creating = false;
    fp.newError = (err && err.message) ? err.message : t("folder.createFailed");
    renderBaseModals();
    focusEl("#folder-new-input");
  }
}

async function chooseCurrentFolder() {
  const fp = ui.folderPicker;
  if (!fp || fp.busy || fp.loading || fp.creating || !fp.path) return;
  if (fp.target === "project") {
    // Picking a folder for a project only fills the project dialog field.
    if (ui.project) {
      ui.project.path = fp.path;
      ui.project.error = "";
    }
    ui.folderPicker = null;
    renderBaseModals();
    focusEl("#project-path-input");
    return;
  }
  if (S.cur && S.cur.running) {
    toast(t("toast.waitBeforeFolder"), "info");
    return;
  }
  fp.busy = true;
  fp.error = "";
  renderBaseModals();
  try {
    const res = await Bivir.call("app.set_workspace", { path: fp.path });
    if (res && Array.isArray(res.jailbreaks)) S.jailbreaks = res.jailbreaks;
    if (res && res.app) S.app = res.app;
    if (res && Array.isArray(res.skills)) S.skills = res.skills;
    if (res && Array.isArray(res.sessions)) S.sessions = res.sessions;
    ui.folderPicker = null;
    if (res && res.current) adoptView(res.current); else renderAll();
    if (typeof resetPreviewForWorkspace === "function") resetPreviewForWorkspace();
    renderBaseModals();
    const ws = (res && res.current && res.current.workspace) || (res && res.path) || "";
    const wsName = typeof pathBaseName === "function" ? pathBaseName(ws) : ws;
    toast(t("toast.workspaceChanged", { name: wsName }), "ok", 2400);
    focusEl("#input");
  } catch (err) {
    if (ui.folderPicker) {
      ui.folderPicker.busy = false;
      ui.folderPicker.error = err.message;
      renderBaseModals();
    }
  }
}

/* ==========================================================================
   Projects: create / edit dialog, new chat in project, delete
   ========================================================================== */

function projectOverlayHtml() {
  const pj = ui.project;
  const isEdit = pj.mode === "edit";
  const title = isEdit ? t("projects.dialog.editTitle") : t("projects.dialog.createTitle");
  const cur = S.cur || {};
  // Creating a project defaults to the open chat's folder; editing shows the
  // project's own folder (an empty field keeps it).
  const basePath = isEdit ? (pj.path || "") : (cur.workspace || (S.app && S.app.workspace) || "");
  const hint = basePath
    ? t(isEdit ? "projects.dialog.pathHintEdit" : "projects.dialog.pathHintCreate", { path: basePath })
    : t("projects.dialog.pathHintDefault");
  return '<div class="overlay" data-modal="project">' +
    '<div class="modal modal-sm project-modal" role="dialog" aria-modal="true" aria-label="' + esc(title) + '">' +
      '<div class="modal-head">' +
        '<span class="modal-ico">' + icon(isEdit ? "pencil" : "folder-plus", 17) + '</span>' +
        '<h2 class="modal-title">' + esc(title) + '</h2>' +
        '<button class="icon-btn" type="button" data-action="close-modal" title="' + esc(t("common.closeEsc")) + '" aria-label="' + esc(t("common.close")) + '"' + (pj.busy ? ' disabled' : '') + '>' + icon("x", 18) + '</button>' +
      '</div>' +
      '<div class="modal-body">' +
        (pj.error ? '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(pj.error) + '</span></div>' : '') +
        '<div class="field"><label for="project-name-input">' + esc(t("projects.dialog.nameLabel")) + '</label>' +
          '<input class="input" id="project-name-input" type="text" maxlength="60" value="' + esc(pj.name) + '" autocomplete="off" spellcheck="false" placeholder="' + esc(t("projects.dialog.namePh")) + '" aria-label="' + esc(t("projects.dialog.nameLabel")) + '"></div>' +
        '<div class="field"><label for="project-path-input">' + esc(t("projects.dialog.pathLabel")) + '</label>' +
          '<div class="project-path-row">' +
            '<input class="input mono" id="project-path-input" type="text" value="' + esc(pj.path) + '" autocomplete="off" spellcheck="false" placeholder="' + esc(basePath || t("projects.dialog.pathPh")) + '" aria-label="' + esc(t("projects.dialog.pathLabel")) + '">' +
            '<button class="btn small" type="button" data-action="project-choose-folder" title="' + esc(t("projects.dialog.chooseFolderTitle")) + '">' + icon("folder", 14) + esc(t("projects.dialog.chooseFolder")) + '</button>' +
          '</div>' +
          '<div class="field-hint">' + esc(hint) + '</div>' +
        '</div>' +
      '</div>' +
      '<div class="modal-foot">' +
        '<button class="btn ghost" type="button" data-action="close-modal"' + (pj.busy ? ' disabled' : '') + '>' + esc(t("common.cancel")) + '</button>' +
        '<button class="btn primary" type="button" data-action="project-save"' + (pj.busy ? ' disabled' : '') + '>' + icon(pj.busy ? "loader" : (isEdit ? "check" : "folder-plus"), 15, pj.busy ? "spin" : "") + esc(pj.busy ? t("common.saving") : (isEdit ? t("common.save") : t("projects.create"))) + '</button>' +
      '</div>' +
    '</div></div>';
}

function clearProjectError() {
  if (!ui.project || !ui.project.error) return;
  ui.project.error = "";
  const box = document.querySelector(".project-modal .form-error");
  if (box && box.parentNode) box.parentNode.removeChild(box);
}

function openProjectDialog(mode, project) {
  if (mode === "edit") {
    if (!project) { toast(t("projects.toast.notFound"), "err"); return; }
    ui.project = { mode: "edit", id: project.id, name: project.name || "", path: project.path || "", error: "", busy: false };
  } else {
    ui.project = { mode: "create", id: "", name: "", path: "", error: "", busy: false };
  }
  closePopover();
  ui.settings = null;
  ui.providerPicker = null;
  ui.modelPicker = null;
  ui.palette = null;
  ui.rename = null;
  ui.remove = null;
  ui.folderPicker = null;
  renderBaseModals();
  const input = focusEl("#project-name-input");
  if (input && input.select) { try { input.select(); } catch (_) { /* ignore */ } }
}

async function submitProjectDialog() {
  const pj = ui.project;
  if (!pj || pj.busy) return;
  const name = String(pj.name || "").trim();
  const path = String(pj.path || "").trim();
  if (!name) {
    pj.error = t("projects.dialog.nameRequired");
    renderBaseModals();
    focusEl("#project-name-input");
    return;
  }
  const editing = pj.mode === "edit";
  pj.busy = true;
  pj.error = "";
  renderBaseModals();
  try {
    const res = editing
      ? await Bivir.call("projects.update", { id: pj.id, name: name, path: path })
      : await Bivir.call("projects.create", { name: name, path: path });
    if (res && Array.isArray(res.projects)) S.projects = res.projects;
    const savedName = (res && res.project && res.project.name) || name;
    ui.project = null;
    renderAll();
    renderBaseModals();
    focusEl("#input");
    toast(t(editing ? "projects.toast.updated" : "projects.toast.created", { name: savedName }), "ok", 2400);
  } catch (err) {
    if (ui.project === pj) {
      pj.busy = false;
      pj.error = err.message;
      renderBaseModals();
      focusEl("#project-name-input");
    }
  }
}

// newProjectChat opens a fresh draft chat that belongs to the project: it
// starts in the project's folder and is grouped under the project once sent.
async function newProjectChat(id) {
  const p = projectById(id);
  if (!p) { toast(t("projects.toast.notFound"), "err"); return; }
  closePopover();
  closeSettingsAndPalette();
  try {
    const res = await withViewCall(function () { return Bivir.call("projects.new_chat", { id: id }); });
    if (res && Array.isArray(res.projects)) S.projects = res.projects;
    if (res && Array.isArray(res.sessions)) S.sessions = res.sessions;
    if (res && res.app) S.app = res.app;
    if (res && Array.isArray(res.skills)) S.skills = res.skills;
    if (res && Array.isArray(res.jailbreaks)) S.jailbreaks = res.jailbreaks;
    if (S.attach.items.length) S.attach.items = [];
    // The project is expanded so the new draft chat is visible right away.
    if (S.collapsedProjects.has(id)) { S.collapsedProjects.delete(id); saveProjectsCollapsed(); }
    adoptView(res.current);
    if (S.viewPending === 0) S.orphan = {};
    if (typeof resetPreviewForWorkspace === "function") resetPreviewForWorkspace();
    const scroller = document.getElementById("side-scroll");
    if (scroller && scroller.scrollTop > 0) scroller.scrollTop = 0;
    const input = document.getElementById("input");
    if (input) input.focus();
  } catch (err) {
    if (S.viewPending === 0) S.orphan = {};
    toast(err.message, "err");
  }
}

function openProjectDelete(id) {
  const p = projectById(id);
  if (!p) { toast(t("projects.toast.notFound"), "err"); return; }
  closePopover();
  ui.remove = { kind: "project", id: id, title: p.name || id, busy: false, error: "" };
  renderBaseModals();
  focusEl(".remove-modal .btn.danger");
}

/* ==========================================================================
   Approval dialog
   ========================================================================== */

function approvalOverlayHtml(ap, count) {
  const busy = ui.approvalBusy === ap.id;
  const name = ap.name || "";
  const info = toolInfo(name);
  const summary = ap.summary || toolSummary(name, ap.args || "");
  const args = prettyJSON(ap.args || "{}");
  return '<div class="overlay z-approval" data-modal="approval">' +
    '<div class="modal approval" role="alertdialog" aria-modal="true" aria-label="' + esc(t("approval.title")) + '">' +
      '<div class="modal-head">' +
        '<span class="modal-ico">' + icon("shield-check", 19) + '</span>' +
        '<h2 class="modal-title">' + esc(t("approval.title")) + '</h2>' +
        (count > 1 ? '<span class="approval-queue">' + esc(t("approval.queue", { n: count - 1 })) + '</span>' : '') +
      '</div>' +
      '<div class="modal-body">' +
        '<div class="approval-tool">' +
          '<span class="approval-ico">' + icon(info.icon, 17) + '</span>' +
          '<span class="verb">' + esc(info.verb) + '</span>' +
          (name ? '<span class="badge">' + esc(name) + '</span>' : '') +
          (summary ? '<span class="target">' + esc(summary) + '</span>' : '') +
        '</div>' +
        '<div class="approval-args-label">' + esc(t("approval.argsLabel")) + '</div>' +
        '<pre class="approval-args">' + esc(args) + '</pre>' +
      '</div>' +
      '<div class="modal-foot">' +
        '<span class="approval-keyhint"><kbd>Enter</kbd> ' + esc(t("approval.hintAllow")) + ' · <kbd>Esc</kbd> ' + esc(t("approval.hintDeny")) + '</span>' +
        '<div class="foot-btns">' +
          '<button class="btn ghost" type="button" data-action="approval-deny"' + (busy ? ' disabled' : '') + '>' + esc(t("approval.deny")) + '</button>' +
          '<button class="btn" type="button" data-action="approval-always"' + (busy ? ' disabled' : '') + ' title="' + esc(t("approval.alwaysTitle")) + '">' + esc(t("approval.always")) + '</button>' +
          '<button class="btn primary" type="button" data-action="approval-once"' + (busy ? ' disabled' : '') + '>' +
            icon(busy ? "loader" : "check", 15, busy ? "spin" : "") + esc(busy ? t("approval.allowing") : t("approval.once")) + '</button>' +
        '</div>' +
      '</div>' +
    '</div>' +
  '</div>';
}

function refreshApprovalModal() {
  const host = document.getElementById("approval-root");
  if (!host) return;
  const list = S.cur && Array.isArray(S.cur.approvals) ? S.cur.approvals : [];
  if (ui.approvalBusy && !list.some(function (a) { return a.id === ui.approvalBusy; })) {
    ui.approvalBusy = "";
  }
  const ap = list[0];
  if (!ap) {
    const had = !!host.dataset.sig;
    host.innerHTML = "";
    delete host.dataset.sig;
    if (had) {
      const ae = document.activeElement;
      if (!ae || ae === document.body || (ae.closest && ae.closest("#approval-root"))) focusEl("#input");
    }
    return;
  }
  const sig = ap.id + "|" + (ui.approvalBusy || "") + "|" + list.length + "|" + lang();
  if (host.dataset.sig === sig) return;
  host.dataset.sig = sig;
  host.innerHTML = approvalOverlayHtml(ap, list.length);
  focusApprovalPrimary();
}

function focusApprovalPrimary() {
  const btn = document.querySelector(".approval .btn.primary");
  if (btn && btn.focus) { try { btn.focus(); } catch (_) { /* ignore */ } }
}

async function respondApproval(decision) {
  const cur = S.cur;
  if (!cur) return;
  const ap = cur.approvals.find(function (a) { return a.id === ui.approvalBusy; }) || cur.approvals[0];
  if (!ap || ui.approvalBusy) return;
  if (decision !== "once" && decision !== "always" && decision !== "deny") return;
  ui.approvalBusy = ap.id;
  refreshApprovalModal();
  try {
    await Bivir.call("chat.approve", { approval_id: ap.id, decision: decision });
    const live = S.cur;
    if (live && live.id === cur.id) {
      live.approvals = live.approvals.filter(function (a) { return a.id !== ap.id; });
      const tool = live.tools[ap.call_id];
      if (tool) {
        if (decision === "deny") tool.status = "denied";
        else if (tool.status === "approval") tool.status = "running";
      }
    }
    ui.approvalBusy = "";
    refreshApprovalModal();
    renderChat({ keepScroll: true });
    renderSidebar();
    renderTopbar();
  } catch (err) {
    ui.approvalBusy = "";
    refreshApprovalModal();
    toast(err.message, "err");
  }
}

/* ==========================================================================
   Rename & delete dialogs
   ========================================================================== */

function openRenameDialog(id) {
  const s = sessionById(id);
  if (!s) { toast(t("toast.sessionNotFound"), "err"); return; }
  closePopover();
  const initial = s.title || t("sidebar.untitled");
  ui.rename = { id: id, title: initial, value: initial, error: "", busy: false };
  renderBaseModals();
  const input = focusEl("#rename-input");
  if (input && input.select) input.select();
}

function renameOverlayHtml() {
  const r = ui.rename;
  return '<div class="overlay" data-modal="rename">' +
    '<div class="modal modal-sm" role="dialog" aria-modal="true" aria-label="' + esc(t("rename.title")) + '">' +
      '<div class="modal-head">' +
        '<span class="modal-ico">' + icon("pencil", 17) + '</span>' +
        '<h2 class="modal-title">' + esc(t("rename.title")) + '</h2>' +
        '<button class="icon-btn" type="button" data-action="close-modal" title="' + esc(t("common.closeEsc")) + '" aria-label="' + esc(t("common.close")) + '"' + (r.busy ? ' disabled' : '') + '>' + icon("x", 18) + '</button>' +
      '</div>' +
      '<div class="modal-body">' +
        (r.error ? '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(r.error) + '</span></div>' : '') +
        '<div class="field"><label for="rename-input">' + esc(t("rename.label")) + '</label>' +
          '<input class="input" id="rename-input" type="text" maxlength="120" value="' + esc(r.value) + '" autocomplete="off" spellcheck="false" placeholder="' + esc(t("rename.placeholder")) + '" aria-label="' + esc(t("rename.aria")) + '"></div>' +
      '</div>' +
      '<div class="modal-foot">' +
        '<button class="btn ghost" type="button" data-action="close-modal"' + (r.busy ? ' disabled' : '') + '>' + esc(t("common.cancel")) + '</button>' +
        '<button class="btn primary" type="button" data-action="rename-save"' + (r.busy ? ' disabled' : '') + '>' + icon(r.busy ? "loader" : "check", 15, r.busy ? "spin" : "") + esc(r.busy ? t("common.saving") : t("common.save")) + '</button>' +
      '</div>' +
    '</div></div>';
}

async function submitRename() {
  const r = ui.rename;
  if (!r || r.busy) return;
  const title = String(r.value || "").trim();
  if (!title) {
    r.error = t("rename.emptyError");
    renderBaseModals();
    focusEl("#rename-input");
    return;
  }
  r.busy = true;
  r.error = "";
  renderBaseModals();
  try {
    const res = await Bivir.call("sessions.rename", { id: r.id, title: title });
    if (res && Array.isArray(res.sessions)) S.sessions = res.sessions;
    ui.rename = null;
    if (res && res.current) mergeSnapshot(res.current); else renderAll();
    renderBaseModals();
    focusEl("#input");
    toast(t("toast.renamed"), "ok", 2000);
  } catch (err) {
    if (ui.rename) {
      ui.rename.busy = false;
      ui.rename.error = err.message;
      renderBaseModals();
      focusEl("#rename-input");
    }
  }
}

function openDeleteDialog(id) {
  const s = sessionById(id);
  if (!s) { toast(t("toast.sessionNotFound"), "err"); return; }
  closePopover();
  ui.remove = { kind: "session", id: id, title: s.title || t("sidebar.untitled"), busy: false, error: "" };
  renderBaseModals();
  focusEl(".remove-modal .btn.danger");
}

function openSkillDelete(id) {
  const sk = skillById(id);
  if (!sk) { toast(t("toast.skillNotFound"), "err"); return; }
  ui.remove = { kind: "skill", id: id, title: sk.name || id, busy: false, error: "" };
  renderBaseModals();
  focusEl(".remove-modal .btn.danger");
}

function openJailbreakDelete(id) {
  const jb = (S.jailbreaks || []).find(function (x) { return x.id === id; });
  if (!jb) { toast(t("jailbreaks.toast.notFound"), "err"); return; }
  ui.remove = { kind: "jailbreak", id: id, title: jb.name || id, busy: false, error: "" };
  renderBaseModals();
  focusEl(".remove-modal .btn.danger");
}

function removeOverlayHtml() {
  const r = ui.remove;
  const kind = r.kind || "session";
  const title = t(kind === "project" ? "remove.projectTitle" : (kind === "skill" ? "remove.skillTitle" : (kind === "jailbreak" ? "remove.jailbreakTitle" : "remove.sessionTitle")));
  const btn = t(kind === "project" ? "remove.projectButton" : (kind === "skill" ? "remove.skillButton" : (kind === "jailbreak" ? "remove.jailbreakButton" : "remove.sessionButton")));
  const note = kind === "project"
    ? '<div class="remove-note">' + icon("info", 15) + '<span>' + esc(t("remove.projectNote", { name: r.title })) + '</span></div>'
    : "";
  const body = (r.error || note)
    ? '<div class="modal-body">' +
        (r.error ? '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(r.error) + '</span></div>' : '') +
        note +
      '</div>'
    : "";
  return '<div class="overlay" data-modal="remove">' +
    '<div class="modal modal-sm remove-modal" role="alertdialog" aria-modal="true" aria-label="' + esc(title) + '">' +
      '<div class="modal-head">' +
        '<span class="modal-ico" style="color:var(--danger)">' + icon("trash", 17) + '</span>' +
        '<h2 class="modal-title">' + esc(title) + '</h2>' +
        '<button class="icon-btn" type="button" data-action="close-modal" title="' + esc(t("common.closeEsc")) + '" aria-label="' + esc(t("common.close")) + '"' + (r.busy ? ' disabled' : '') + '>' + icon("x", 18) + '</button>' +
      '</div>' +
      body +
      '<div class="modal-foot">' +
        '<button class="btn ghost" type="button" data-action="close-modal"' + (r.busy ? ' disabled' : '') + '>' + esc(t("common.cancel")) + '</button>' +
        '<button class="btn danger solid" type="button" data-action="remove-confirm"' + (r.busy ? ' disabled' : '') + '>' + icon(r.busy ? "loader" : "trash", 15, r.busy ? "spin" : "") + esc(r.busy ? t("common.deleting") : btn) + '</button>' +
      '</div>' +
    '</div></div>';
}

async function confirmRemove() {
  const r = ui.remove;
  if (!r || r.busy) return;
  r.busy = true;
  r.error = "";
  renderBaseModals();
  try {
    if (r.kind === "skill") {
      const res = await Bivir.call("skills.delete", { id: r.id });
      if (res && Array.isArray(res.skills)) S.skills = res.skills;
      ui.remove = null;
      if (ui.settings && ui.settings.skills.detail && ui.settings.skills.detail.id === r.id) ui.settings.skills.detail = null;
      if (res && res.current) mergeSnapshot(res.current); else renderAll();
      renderBaseModals();
      focusEl("#input");
      toast(t("toast.skillDeleted"), "ok", 2200);
    } else if (r.kind === "jailbreak") {
      const res = await Bivir.call("jailbreaks.delete", { id: r.id });
      if (res && Array.isArray(res.jailbreaks)) S.jailbreaks = res.jailbreaks;
      if (res && res.config) S.config = res.config;
      ui.remove = null;
      if (ui.settings && ui.settings.jailbreaks && ui.settings.jailbreaks.detail && ui.settings.jailbreaks.detail.id === r.id) {
        ui.settings.jailbreaks.detail = null;
      }
      renderAll();
      renderBaseModals();
      focusEl("#input");
      toast(t("jailbreaks.toast.deleted"), "ok", 2200);
    } else if (r.kind === "project") {
      const res = await Bivir.call("projects.delete", { id: r.id });
      if (res && Array.isArray(res.projects)) S.projects = res.projects;
      if (res && Array.isArray(res.sessions)) S.sessions = res.sessions;
      ui.remove = null;
      if (res && res.current) mergeSnapshot(res.current); else renderAll();
      renderBaseModals();
      focusEl("#input");
      toast(t("projects.toast.deleted"), "ok", 2400);
    } else {
      const res = await Bivir.call("sessions.delete", { id: r.id });
      if (res && Array.isArray(res.sessions)) S.sessions = res.sessions;
      ui.remove = null;
      if (res && res.current) mergeSnapshot(res.current); else renderAll();
      renderBaseModals();
      focusEl("#input");
      toast(t("toast.sessionDeleted"), "ok", 2200);
    }
  } catch (err) {
    if (ui.remove) {
      ui.remove.busy = false;
      ui.remove.error = err.message;
      renderBaseModals();
      focusEl(".remove-modal .btn.danger");
    }
  }
}

/* ==========================================================================
   Command palette
   ========================================================================== */

function nextPermissionMode() {
  const order = ["ask", "auto", "readonly"];
  const i = order.indexOf(S.config.permission_mode);
  return order[(i + 1) % order.length];
}

function nextThemeId() {
  const cur = S.config.theme;
  const list = allThemes();
  let i = list.findIndex(function (th) { return th.id === cur; });
  if (i < 0) i = 0;
  return list[(i + 1) % list.length].id;
}

function paletteItems() {
  const items = [];
  items.push({ group: t("palette.group.actions"), icon: "plus", label: t("palette.newChat"), hint: "Ctrl N", run: function () { newSession(); } });
  items.push({ group: t("palette.group.actions"), icon: "plug", label: t("palette.pickProvider"), hint: "", run: function () { openProviderPicker(); } });
  items.push({ group: t("palette.group.actions"), icon: "atom", label: t("palette.pickModel"), hint: "Ctrl P", run: function () { openModelPicker(); } });
  items.push({ group: t("palette.group.actions"), icon: "folder", label: t("palette.pickFolder"), hint: "", run: function () { openFolderPicker(); } });
  items.push({ group: t("palette.group.actions"), icon: "shield", label: t("palette.cyclePermission", { mode: permMode(nextPermissionMode()).label }), hint: "", run: function () { cyclePermission(); } });
  items.push({ group: t("palette.group.actions"), icon: "key", label: t("palette.settingsProviders"), hint: "Ctrl ,", run: function () { openSettings("providers"); } });
  items.push({ group: t("palette.group.actions"), icon: "sparkles", label: t("palette.settingsSkills"), hint: "", run: function () { openSettings("skills"); } });
  items.push({ group: t("palette.group.actions"), icon: "palette", label: t("palette.settingsAppearance"), hint: "", run: function () { openSettings("appearance"); } });
  items.push({ group: t("palette.group.actions"), icon: "unlock", label: t("palette.settingsJailbreaks"), hint: "", run: function () { openSettings("jailbreaks"); } });
  items.push({ group: t("palette.group.actions"), icon: "info", label: t("palette.settingsAbout"), hint: "", run: function () { openSettings("about"); } });
  items.push({ group: t("palette.group.actions"), icon: "palette", label: t("palette.nextTheme"), hint: "", run: function () {
    const id = nextThemeId();
    setTheme(id);
    toast(t("toast.themeSet", { name: themeById(id).name || id }), "ok", 1800);
  } });
  items.push({ group: t("palette.group.actions"), icon: "panel", label: S.sideCollapsed ? t("palette.showSidebar") : t("palette.hideSidebar"), hint: "Ctrl B", run: function () { S.sideCollapsed = !S.sideCollapsed; renderSidebar(); } });
  items.push({ group: t("palette.group.actions"), icon: "globe", label: t("palette.switchLang"), hint: "", run: function () { openSettings("appearance"); } });

  for (const p of S.providers) {
    const on = S.cur && S.cur.provider === p.id;
    items.push({
      group: t("palette.group.providers"), icon: "plug",
      label: p.name + (on ? " " + t("palette.activeProvider") : ""),
      hint: p.configured ? (preferredModelForProvider(p) || t("pp.noModelsShort")) : t("common.notConfigured"),
      run: function () {
        if (p.configured && preferredModelForProvider(p)) selectModel(p.id, preferredModelForProvider(p));
        else openProviderPicker(p.id);
      },
    });
  }
  for (const th of allThemes()) {
    items.push({ group: t("palette.group.themes"), icon: "palette", label: th.name + (S.config.theme === th.id ? " " + t("palette.activeTheme") : ""), hint: t(th.light ? "theme.light" : "theme.dark"), run: function () { setTheme(th.id); toast(t("toast.themeSet", { name: th.name }), "ok", 1800); } });
  }
  for (const l of LANG_META) {
    items.push({
      group: t("palette.group.languages"), icon: "globe",
      label: l.native + (lang() === l.id ? " " + t("palette.activeTheme") : ""),
      hint: l.id.toUpperCase(),
      run: function () { setLanguage(l.id); toast(l.native, "ok", 1600); },
    });
  }
  const cur = S.cur || {};
  const attached = cur.skills || [];
  for (const sk of S.skills) {
    const on = attached.indexOf(sk.id) >= 0;
    items.push({
      group: t("palette.group.skills"), icon: "sparkles",
      label: t(on ? "palette.skillOff" : "palette.skillOn", { name: sk.name }),
      hint: on ? t("skills.attachedTag") : "",
      run: function () { toggleSkill(sk.id).then(function () { toast(t(on ? "toast.skillDetached" : "toast.skillAttached", { name: sk.name }), "ok", 2000); }); },
    });
  }
  for (const jb of (S.jailbreaks || [])) {
    const on = !!jb.active;
    items.push({
      group: t("palette.group.jailbreaks"), icon: "unlock",
      label: t(on ? "palette.jailbreakOff" : "palette.jailbreakOn", { name: jb.name }),
      hint: on ? t("jailbreaks.activeTag") : "",
      run: function () { return toggleJailbreak(jb.id); },
    });
  }
  for (const s of S.sessions) {
    const active = cur.id && cur.id === s.id;
    items.push({ group: t("palette.group.chats"), icon: "message", label: s.title || t("sidebar.untitled"), hint: active ? t("palette.openedMark") : shortTime(s.updated_at || s.created_at), run: function () { openSession(s.id); } });
  }
  return items;
}

function paletteFiltered() {
  if (!ui.palette) return [];
  const raw = String(ui.palette.query || "").trim().toLowerCase();
  const tokens = raw ? raw.split(/\s+/).filter(Boolean) : [];
  return paletteItems().filter(function (it) {
    if (!tokens.length) return true;
    const hay = (it.label + " " + it.group + " " + (it.hint || "")).toLowerCase();
    for (const tok of tokens) if (hay.indexOf(tok) < 0) return false;
    return true;
  });
}

function paletteOverlayHtml() {
  return '<div class="overlay z-palette" data-modal="palette">' +
    '<div class="palette" role="dialog" aria-modal="true" aria-label="' + esc(t("palette.title")) + '">' +
      '<div class="pa-input">' + icon("command", 17) +
        '<input id="pa-input" type="text" value="' + esc(ui.palette.query) + '" placeholder="' + esc(t("palette.placeholder")) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(t("palette.searchAria")) + '">' +
        '<kbd>Esc</kbd>' +
      '</div>' +
      '<div class="pa-list" id="pa-list" role="listbox" aria-label="' + esc(t("palette.listAria")) + '"></div>' +
      '<div class="pa-foot"><span><kbd>↑</kbd> <kbd>↓</kbd> ' + esc(t("palette.footNav")) + '</span><span><kbd>Enter</kbd> ' + esc(t("palette.footRun")) + '</span><span><kbd>Esc</kbd> ' + esc(t("palette.footClose")) + '</span></div>' +
    '</div></div>';
}

function renderPaletteList() {
  if (!ui.palette) return;
  const list = document.getElementById("pa-list");
  if (!list) { renderBaseModals(); return; }
  const items = paletteFiltered();
  if (items.length) {
    if (ui.palette.active < 0) ui.palette.active = 0;
    if (ui.palette.active >= items.length) ui.palette.active = items.length - 1;
  } else {
    ui.palette.active = -1;
  }
  let html = "";
  let group = "";
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    if (it.group !== group) {
      group = it.group;
      html += '<div class="pa-group">' + esc(group) + '</div>';
    }
    const active = i === ui.palette.active;
    html += '<button class="pa-item' + (active ? " active" : "") + '" type="button" role="option" aria-selected="' + (active ? "true" : "false") + '" data-action="pa-run" data-index="' + i + '">' +
      '<span class="pa-ico">' + icon(it.icon, 16) + '</span>' +
      '<span class="pa-label">' + esc(it.label) + '</span>' +
      (it.hint ? '<span class="pa-hint">' + esc(it.hint) + '</span>' : '') +
    '</button>';
  }
  list.innerHTML = html || '<div class="pa-empty">' + esc(t("palette.empty")) + '</div>';
  const activeEl = list.querySelector(".pa-item.active");
  if (activeEl && activeEl.scrollIntoView) activeEl.scrollIntoView({ block: "nearest" });
}

function openPalette() {
  closePopover();
  ui.settings = null;
  ui.modelPicker = null;
  ui.providerPicker = null;
  ui.folderPicker = null;
  ui.rename = null;
  ui.remove = null;
  ui.project = null;
  ui.palette = { query: "", active: 0 };
  renderBaseModals();
  renderPaletteList();
  focusEl("#pa-input");
}

function closePalette() {
  if (!ui.palette) return;
  ui.palette = null;
  renderBaseModals();
  focusEl("#input");
}

function paletteMove(delta) {
  if (!ui.palette) return;
  const items = paletteFiltered();
  if (!items.length) { ui.palette.active = -1; renderPaletteList(); return; }
  const n = items.length;
  const i = ui.palette.active < 0 ? 0 : ui.palette.active;
  ui.palette.active = ((i + delta) % n + n) % n;
  renderPaletteList();
}

function runPaletteIndex(index) {
  if (!ui.palette) return;
  const items = paletteFiltered();
  const it = items[Number(index)];
  if (!it) return;
  ui.palette = null;
  renderBaseModals();
  try {
    const res = it.run();
    if (res && typeof res.catch === "function") res.catch(function (err) { toast(localizeError(cleanErr(err)), "err"); });
  } catch (err) {
    toast(localizeError(cleanErr(err)), "err");
  }
}

function paletteKeyDown(e) {
  const k = e.key;
  if (k === "Escape") { e.preventDefault(); closePalette(); return true; }
  if (k === "ArrowDown") { e.preventDefault(); paletteMove(1); return true; }
  if (k === "ArrowUp") { e.preventDefault(); paletteMove(-1); return true; }
  if (k === "Enter" && !e.isComposing) {
    e.preventDefault();
    if (ui.palette && ui.palette.active >= 0) runPaletteIndex(ui.palette.active);
    return true;
  }
  return false;
}

/* ==========================================================================
   Behavior helpers
   ========================================================================== */

async function removeAlwaysAllow(tool) {
  try {
    const res = await Bivir.call("config.remove_always_allow", { tool: tool });
    if (res && res.config) S.config = res.config;
    renderTopbar();
    refreshOverlaysFromState();
    toast(t("toast.allowRemoved"), "ok", 2200);
  } catch (err) {
    toast(err.message, "err");
  }
}

/* ==========================================================================
   Action router & keyboard handling
   ========================================================================== */

function overlayAction(action, el, e) {
  switch (action) {
    case "close-modal": closeTopModal(); return true;
    case "approval-deny": respondApproval("deny"); return true;
    case "approval-once": respondApproval("once"); return true;
    case "approval-always": respondApproval("always"); return true;

    case "theme-pick":
      closePopover();
      setTheme(el.getAttribute("data-theme") || "");
      return true;
    case "open-themes-all":
      closePopover();
      openSettings("appearance");
      return true;
    case "theme-pick-card": {
      const themeId = el.getAttribute("data-theme") || "";
      setTheme(themeId);
      if (themeId === "custom") {
        requestAnimationFrame(function () {
          const ed = document.querySelector(".custom-editor");
          if (ed && ed.scrollIntoView) ed.scrollIntoView({ block: "nearest", behavior: "smooth" });
        });
      }
      return true;
    }
    case "custom-adapt": adaptColorsToBackground(); return true;
    case "custom-reset": resetCustomThemeColors(); return true;
    case "bg-choose": {
      const fileInput = document.getElementById("bg-file");
      if (fileInput) fileInput.click();
      return true;
    }
    case "bg-clear": clearCustomBackground(); return true;
    case "snow-toggle": toggleSnow(); return true;
    case "pets-toggle": togglePets(); return true;
    case "pet-pick": pickPet(el.getAttribute("data-pet") || "claude"); return true;
    case "lang-pick": {
      const next = el.getAttribute("data-lang") || "en";
      setLanguage(next);
      focusEl('.lang-opt[data-lang="' + normalizeLang(next) + '"]');
      return true;
    }

    case "skill-toggle":
      toggleSkillFromSettings(el.getAttribute("data-id") || el.getAttribute("data-skill") || "");
      return true;
    case "skills-create":
      closePopover();
      openSettings("skills", { create: true });
      return true;
    case "skill-create-open": openSkillCreate(); return true;
    case "skill-create-cancel": cancelSkillCreate(); return true;
    case "skill-create-submit": createSkillFromForm(); return true;
    case "skill-view": viewSkill(el.getAttribute("data-id") || ""); return true;
    case "skill-detail-close":
      if (ui.settings) { ui.settings.skills.detail = null; renderSettingsBody(false); }
      return true;
    case "skill-delete": openSkillDelete(el.getAttribute("data-id") || ""); return true;

    case "jailbreak-create-open": openJailbreakCreate(); return true;
    case "jailbreak-create-cancel": cancelJailbreakCreate(); return true;
    case "jailbreak-create-submit": createJailbreakFromForm(); return true;
    case "jailbreak-view": viewJailbreak(el.getAttribute("data-id") || ""); return true;
    case "jailbreak-detail-close":
      if (ui.settings && ui.settings.jailbreaks) { ui.settings.jailbreaks.detail = null; renderSettingsBody(false); }
      return true;
    case "jailbreak-delete": openJailbreakDelete(el.getAttribute("data-id") || ""); return true;
    case "jailbreak-toggle": toggleJailbreak(el.getAttribute("data-id") || ""); return true;

    case "jb-gh-toggle": {
      const gh = jbGhState();
      if (!gh) return true;
      gh.open = !gh.open;
      gh.error = "";
      renderSettingsBody(false);
      if (gh.open) {
        if (!gh.searched && !gh.loading) jbSearch();
        else focusEl("#gh-jb-query");
      }
      return true;
    }
    case "jb-search": jbSearch(); return true;
    case "jb-repo-open": jbOpenRepo(el.getAttribute("data-repo") || "", el.getAttribute("data-ref") || ""); return true;
    case "jb-repo-close": {
      const gh = jbGhState();
      if (gh) { gh.activeRepo = null; gh.preview = null; gh.error = ""; renderSettingsBody(false); }
      return true;
    }
    case "jb-preview": jbPreview(el.getAttribute("data-path") || ""); return true;
    case "jb-install": jbInstall(el.getAttribute("data-path") || ""); return true;

    case "toggle-perm-pop": togglePermPopover(el); return true;

    case "gh-toggle": {
      const gh = ghState();
      if (!gh) return true;
      gh.open = !gh.open;
      gh.error = "";
      renderSettingsBody(false);
      if (gh.open) {
        if (!gh.searched && !gh.loading) githubSearchSkills();
        else focusEl("#gh-skill-query");
      }
      return true;
    }
    case "gh-search": githubSearchSkills(); return true;
    case "gh-repo-open": githubOpenRepo(el.getAttribute("data-repo") || "", el.getAttribute("data-ref") || ""); return true;
    case "gh-repo-close": {
      const gh = ghState();
      if (gh) { gh.activeRepo = null; gh.preview = null; gh.error = ""; renderSettingsBody(false); }
      return true;
    }
    case "gh-skill-preview": githubPreviewSkill(el.getAttribute("data-path") || ""); return true;
    case "gh-skill-install": githubInstallSkill(el.getAttribute("data-path") || ""); return true;

    case "mp-connect":
      closeModelPicker();
      openProviderPicker();
      return true;
    case "mp-configure": {
      const pid = el.getAttribute("data-provider") || "";
      closeModelPicker();
      openProviderPicker(pid);
      return true;
    }
    case "folder-open": folderNavigate(el.getAttribute("data-path") || ""); return true;
    case "folder-up":
      if (ui.folderPicker) folderNavigate(ui.folderPicker.parent || "");
      return true;
    case "folder-go": {
      const inp = document.getElementById("folder-path-input");
      folderGo(inp ? inp.value : (ui.folderPicker && ui.folderPicker.input) || "");
      return true;
    }
    case "folder-choose": chooseCurrentFolder(); return true;
    case "folder-new-open": openNewFolderForm(); return true;
    case "folder-new-cancel": cancelNewFolderForm(); return true;
    case "folder-new-create": createFolderInPicker(); return true;
    case "mp-toggle-group":
      mpToggleGroup(el.getAttribute("data-provider") || "");
      return true;
    case "mp-select":
      selectModel(el.getAttribute("data-provider") || "", el.getAttribute("data-model") || "");
      return true;
    case "mp-set-default": setDefaultToCurrent(); return true;

    case "pp-select": ppSelectProvider(el.getAttribute("data-id") || ""); return true;
    case "pp-custom": ppSelectProvider("custom"); return true;
    case "pp-model":
      selectModel(el.getAttribute("data-provider") || "", el.getAttribute("data-model") || "");
      return true;
    case "pp-save": providerPickerSave(el.getAttribute("data-id") || ""); return true;
    case "pp-test": providerPickerTest(el.getAttribute("data-id") || ""); return true;
    case "pp-search": providerPickerSearch(el.getAttribute("data-id") || ""); return true;
    case "pp-add-key": providerPickerAddKey(el.getAttribute("data-id") || ""); return true;
    case "pp-remove-key": providerPickerRemoveKey(el.getAttribute("data-id") || "", el.getAttribute("data-index") || "0"); return true;
    case "pp-draft-model": applyDraftModel("pp", el.getAttribute("data-id") || "", el.getAttribute("data-model") || ""); return true;
    case "pp-toggle-key": {
      const pp = ui.providerPicker;
      if (!pp) return true;
      const p = providerById(el.getAttribute("data-id") || pp.providerId);
      if (!p) return true;
      const d = ppEnsureDraft(p);
      d.showKey = !d.showKey;
      renderProviderPickerDetail();
      focusEl("#pp-key-" + p.id);
      return true;
    }
    case "pp-clear-key": providerPickerClearKey(el.getAttribute("data-id") || ""); return true;

    case "settings-tab": switchSettingsTab(el.getAttribute("data-tab") || ""); return true;
    case "provider-toggle":
      providerToggleCollapsed(el.getAttribute("data-ns") || "", el.getAttribute("data-id") || "");
      return true;
    case "provider-select":
      if (ui.settings) {
        const id = el.getAttribute("data-id") || "";
        revealProviderSection("prov-section-", id);
        if (typeof settingsMaybeAutoSearch === "function") settingsMaybeAutoSearch(id, 180);
      }
      return true;
    case "provider-save": saveProviderDraft(el.getAttribute("data-id") || ""); return true;
    case "provider-test": testProvider(el.getAttribute("data-id") || ""); return true;
    case "prov-search": providerSearch(el.getAttribute("data-id") || ""); return true;
    case "prov-add-key": providerAddKey(el.getAttribute("data-id") || ""); return true;
    case "prov-remove-key": providerRemoveKey(el.getAttribute("data-id") || "", el.getAttribute("data-index") || "0"); return true;
    case "prov-draft-model": applyDraftModel("settings", el.getAttribute("data-id") || "", el.getAttribute("data-model") || ""); return true;
    case "provider-toggle-key": {
      if (!ui.settings) return true;
      const p = providerById(el.getAttribute("data-id") || "");
      if (!p) return true;
      const d = ensureDraft(p);
      d.showKey = !d.showKey;
      renderSettingsBody(false);
      focusEl("#prov-key-" + p.id);
      return true;
    }
    case "provider-clear-key": clearProviderKey(el.getAttribute("data-id") || ""); return true;
    case "provider-docs": openExternalUrl(el.getAttribute("data-url") || ""); return true;
    case "provider-add-model": addProviderModel(el.getAttribute("data-id") || ""); return true;
    case "provider-remove-model": removeProviderModel(el.getAttribute("data-id") || "", el.getAttribute("data-model") || ""); return true;
    case "behavior-mode": setPermissionMode(el.getAttribute("data-mode") || ""); return true;
    case "allow-remove": removeAlwaysAllow(el.getAttribute("data-tool") || ""); return true;

    case "copy-text": {
      const text = el.getAttribute("data-text") || "";
      copyText(text).then(function () { toast(t("common.copiedToast"), "ok", 1600); }).catch(function (err) { toast(localizeError(cleanErr(err)), "err"); });
      return true;
    }

    case "pa-run": runPaletteIndex(el.getAttribute("data-index")); return true;
    case "rename-save": submitRename(); return true;
    case "remove-confirm": confirmRemove(); return true;

    case "project-create-open": openProjectDialog("create"); return true;
    case "project-edit": openProjectDialog("edit", projectById(el.getAttribute("data-id") || "")); return true;
    case "project-delete": openProjectDelete(el.getAttribute("data-id") || ""); return true;
    case "project-save": submitProjectDialog(); return true;
    case "project-choose-folder": openProjectFolderPicker(); return true;
    case "project-toggle": toggleProjectCollapsed(el.getAttribute("data-id") || ""); return true;
    case "project-new-chat": newProjectChat(el.getAttribute("data-id") || ""); return true;

    default: return false;
  }
}

function overlayKeyDown(e) {
  const k = e.key;
  const cur = S.cur;
  const approvals = cur && Array.isArray(cur.approvals) ? cur.approvals : [];
  if (approvals.length) {
    if (k === "Escape") { e.preventDefault(); respondApproval("deny"); return true; }
    if (k === "Enter" && !e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey && !e.isComposing) {
      const target = e.target;
      if (target && target.closest && target.closest(".approval button")) return false;
      e.preventDefault();
      respondApproval("once");
      return true;
    }
    return false;
  }
  if (ui.viewer) {
    if (k === "Escape") { e.preventDefault(); closeViewer(); return true; }
    return false;
  }
  if (ui.palette) return paletteKeyDown(e);
  if (ui.remove) {
    if (k === "Escape") { e.preventDefault(); closeRemove(); return true; }
    return false;
  }
  if (ui.rename) {
    if (k === "Escape") { e.preventDefault(); closeRename(); return true; }
    const target = e.target;
    if (k === "Enter" && !e.isComposing && !(target && target.closest && target.closest("button"))) {
      e.preventDefault();
      submitRename();
      return true;
    }
    return false;
  }
  if (ui.modelPicker) {
    if (k === "Escape") { e.preventDefault(); closeModelPicker(); return true; }
    if (k === "ArrowDown") { e.preventDefault(); mpMove(1); return true; }
    if (k === "ArrowUp") { e.preventDefault(); mpMove(-1); return true; }
    if (k === "Enter" && !e.isComposing) {
      const target = e.target;
      if (target && target.closest && target.closest("button")) return false;
      e.preventDefault();
      mpSelectActive();
      return true;
    }
    return false;
  }
  if (ui.folderPicker) {
    if (k === "Escape") {
      e.preventDefault();
      if (ui.folderPicker.newOpen && !ui.folderPicker.creating) cancelNewFolderForm();
      else closeFolderPicker();
      return true;
    }
    if (k === "Enter" && !e.isComposing) {
      const target = e.target;
      if (target && target.id === "folder-new-input") {
        e.preventDefault();
        createFolderInPicker();
        return true;
      }
      if (target && target.id === "folder-path-input") {
        e.preventDefault();
        folderGo(target.value || "");
        return true;
      }
      if (target && target.closest && target.closest("button")) return false;
      if (!target || !target.closest || !target.closest("#folder-list")) {
        e.preventDefault();
        chooseCurrentFolder();
        return true;
      }
    }
    return false;
  }
  if (ui.project) {
    if (k === "Escape") { e.preventDefault(); closeProjectDialog(); return true; }
    const target = e.target;
    if (k === "Enter" && !e.isComposing && !(target && target.closest && target.closest("button"))) {
      e.preventDefault();
      submitProjectDialog();
      return true;
    }
    return false;
  }
  if (ui.providerPicker) {
    if (k === "Escape") { e.preventDefault(); closeProviderPicker(); return true; }
    if (k === "Enter" && !e.isComposing) {
      const target = e.target;
      if (target && target.closest && target.closest("button")) return false;
      if (target && target.closest && target.closest(".pp-section")) {
        e.preventDefault();
        providerPickerSave(target.getAttribute("data-id") || "");
        return true;
      }
    }
    return false;
  }
  if (ui.settings) {
    if (k === "Escape") { e.preventDefault(); closeSettings(); return true; }
    if (k === "Enter" && !e.isComposing) {
      const target = e.target;
      if (target && target.id === "gh-skill-query") {
        e.preventDefault();
        githubSearchSkills();
        return true;
      }
      if (target && target.id === "gh-jb-query") {
        e.preventDefault();
        jbSearch();
        return true;
      }
    }
    return false;
  }
  if (ui.popover && k === "Escape") { e.preventDefault(); closePopover(); return true; }
  return false;
}

/* ==========================================================================
   Form input state (delegated)
   ========================================================================== */

function onDocumentInput(e) {
  const target = e.target;
  if (!target || !target.getAttribute) return;
  if (target.id === "opacity-range") {
    previewOpacity(target.value);
    return;
  }
  if (target.id === "blur-range") {
    previewBlur(target.value);
    return;
  }
  if (target.id === "folder-path-input" && ui.folderPicker) {
    ui.folderPicker.input = target.value || "";
    return;
  }
  if (target.id === "folder-new-input" && ui.folderPicker) {
    ui.folderPicker.newName = target.value || "";
    if (ui.folderPicker.newError) {
      ui.folderPicker.newError = "";
      const errEl = document.querySelector(".folder-new-error");
      if (errEl) errEl.remove();
    }
    return;
  }
  if (ui.project) {
    if (target.id === "project-name-input") {
      ui.project.name = target.value || "";
      clearProjectError();
      return;
    }
    if (target.id === "project-path-input") {
      ui.project.path = target.value || "";
      clearProjectError();
      return;
    }
  }
  if (target.id === "mp-search" && ui.modelPicker) {
    ui.modelPicker.query = target.value || "";
    ui.modelPicker.active = -1;
    ui.modelPicker.collapsed = {};
    renderModelPickerList();
    return;
  }
  const customColorKey = target.getAttribute("data-custom-color");
  if (customColorKey) {
    previewCustomColor(customColorKey, target.value || "");
    return;
  }
  if (target.id === "pa-input" && ui.palette) {
    ui.palette.query = target.value || "";
    ui.palette.active = 0;
    renderPaletteList();
    return;
  }
  if (target.id === "rename-input" && ui.rename) {
    ui.rename.value = target.value || "";
    if (ui.rename.error) {
      ui.rename.error = "";
      const box = document.querySelector(".overlay[data-modal='rename'] .form-error");
      if (box && box.parentNode) box.parentNode.removeChild(box);
    }
    return;
  }
  const ppf = target.getAttribute("data-pp-field");
  if (ppf && ui.providerPicker) {
    const id = target.getAttribute("data-id") || ui.providerPicker.providerId;
    const p = providerById(id);
    if (p) {
      const d = ppEnsureDraft(p);
      if (ppf === "api_key" || ppf === "base_url" || ppf === "model") {
        d[ppf] = target.value || "";
        if (ppf === "api_key" || ppf === "base_url") {
          if (ui.providerPicker.searchResults) delete ui.providerPicker.searchResults[p.id];
          ppUpdateSearchUI(p.id);
        }
        if (ppHasError(ui.providerPicker, p.id)) {
          ppSetError(ui.providerPicker, p.id, "");
          const box = document.querySelector("#pp-section-" + p.id + " .form-error");
          if (box && box.parentNode) box.parentNode.removeChild(box);
        }
      }
    }
    return;
  }
  if (!ui.settings) return;
  const pf = target.getAttribute("data-provider-field");
  if (pf) {
    const id = target.getAttribute("data-id") || "";
    const p = providerById(id);
    if (!p) return;
    if (pf === "model") {
      ui.settings.modelsDraft[id] = target.value || "";
      return;
    }
    const d = ensureDraft(p);
    if (pf === "api_key" || pf === "base_url") {
      d[pf] = target.value || "";
      if (ui.settings.searchResults) delete ui.settings.searchResults[id];
      providerUpdateSearchUI(id);
      if (ui.settings.errors && ui.settings.errors[id]) {
        setProviderError(id, "");
        const box = document.querySelector("#prov-section-" + id + " .prov-error");
        if (box && box.parentNode) box.parentNode.removeChild(box);
      }
    }
    return;
  }
  const sf = target.getAttribute("data-sk-field");
  if (sf && ui.settings.skills) {
    ui.settings.skills.form[sf] = target.value || "";
    if (ui.settings.skills.error) {
      ui.settings.skills.error = "";
      const box = document.querySelector(".create-form .form-error");
      if (box && box.parentNode) box.parentNode.removeChild(box);
    }
    return;
  }
  const jbf = target.getAttribute("data-jb-field");
  if (jbf && ui.settings.jailbreaks) {
    ui.settings.jailbreaks.form[jbf] = target.value || "";
    if (ui.settings.jailbreaks.error) {
      ui.settings.jailbreaks.error = "";
      const box = document.querySelector(".create-form .form-error");
      if (box && box.parentNode) box.parentNode.removeChild(box);
    }
    return;
  }
  if (target.getAttribute("data-gh-field") === "query") {
    const gh = ghState();
    if (gh) gh.query = target.value || "";
    return;
  }
  if (target.getAttribute("data-jbgh-field") === "query") {
    const gh = jbGhState();
    if (gh) gh.query = target.value || "";
  }
}

function onDocumentChange(e) {
  const target = e.target;
  if (!target || !target.getAttribute) return;
  const customColorKey = target.getAttribute("data-custom-color");
  if (customColorKey) {
    previewCustomColor(customColorKey, target.value || "");
    flushCustomColors();
    return;
  }
  if (target.id === "bg-file") {
    const file = target.files && target.files[0];
    if (file) uploadBackgroundFile(file);
    return;
  }
  const ppf = target.getAttribute("data-pp-field");
  if (ppf && ui.providerPicker) {
    const id = target.getAttribute("data-id") || ui.providerPicker.providerId;
    ppOnFieldChange(id, ppf);
    return;
  }
  const pf = target.getAttribute("data-provider-field");
  if (pf && ui.settings && ui.settings.tab === "providers") {
    providerOnFieldChange(target.getAttribute("data-id") || "", pf);
    return;
  }
  if (target.getAttribute("data-gh-field") === "scope") {
    const gh = ghState();
    if (gh) gh.scope = target.value === "workspace" ? "workspace" : "personal";
    return;
  }
  if (target.getAttribute("data-jbgh-field") === "scope") {
    const gh = jbGhState();
    if (gh) gh.scope = target.value === "workspace" ? "workspace" : "personal";
    return;
  }
  if (target.getAttribute("data-sk-field") === "scope" || target.getAttribute("data-jb-field") === "scope") onDocumentInput(e);
}

/* ==========================================================================
   Lifecycle: init + refresh
   ========================================================================== */

function refreshOverlaysFromState() {
  if (ui.popover) renderPopover();
  if (ui.modelPicker) renderModelPickerList();
  if (ui.providerPicker) {
    const ae = document.activeElement;
    const editing = ae && ae.closest && ae.closest(".provider-modal") && /^(INPUT|TEXTAREA|SELECT)$/.test(ae.tagName);
    if (!editing) renderProviderPickerDetail();
  }
  if (ui.palette) renderPaletteList();
  if (ui.settings) {
    const ae = document.activeElement;
    const editing = ae && ae.closest && ae.closest("#modal-root") && /^(INPUT|TEXTAREA|SELECT)$/.test(ae.tagName);
    if (!editing) renderSettingsBody(false);
  }
  refreshApprovalModal();
}

function initOverlays() {
  const root = document.getElementById("modal-root");
  if (!root) return;
  root.innerHTML = '<div id="modal-base"></div><div id="approval-root"></div>';
  document.addEventListener("click", onDocumentClick);
  document.addEventListener("keydown", onGlobalKeydown);
  document.addEventListener("input", onDocumentInput);
  document.addEventListener("change", onDocumentChange);
  window.addEventListener("resize", function () { closePopover(); });
  renderBaseModals();
  refreshApprovalModal();
}

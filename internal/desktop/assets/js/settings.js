"use strict";

/* ==========================================================================
   Settings window — state & shell
   ========================================================================== */

const SETTINGS_TABS = [
  { id: "providers", icon: "key" },
  { id: "skills", icon: "sparkles" },
  { id: "jailbreaks", icon: "unlock" },
  { id: "appearance", icon: "palette" },
  { id: "about", icon: "info" },
];

function settingsTabLabel(id) { return t("settings.tab." + id); }

function newSettingsState(tab) {
  return {
    tab: tab || "providers",
    errors: {},
    drafts: {},
    modelsDraft: {},
    saving: "",
    testing: "",
    searching: {},
    searchResults: {},
    keyBusy: "",
    testResult: null,
    skills: {
      createOpen: false,
      saving: false,
      error: "",
      detail: null,
      loading: "",
      form: { name: "", description: "", content: "", scope: "workspace" },
      github: {
        open: false,
        query: "",
        scope: "personal",
        loading: false,
        searched: false,
        repos: [],
        error: "",
        activeRepo: null,
        preview: null,
        installing: "",
      },
    },
    jailbreaks: {
      createOpen: false,
      saving: false,
      error: "",
      detail: null,
      loading: "",
      form: { name: "", description: "", content: "", scope: "workspace" },
      github: {
        open: false,
        query: "",
        scope: "personal",
        loading: false,
        searched: false,
        repos: [],
        error: "",
        activeRepo: null,
        preview: null,
        installing: "",
      },
    },
  };
}

function openSettings(tab, opts) {
  closePopover();
  ui.modelPicker = null;
  ui.providerPicker = null;
  ui.folderPicker = null;
  ui.palette = null;
  ui.rename = null;
  ui.remove = null;
  ui.project = null;
  const valid = SETTINGS_TABS.some(function (x) { return x.id === tab; });
  const nextTab = valid ? tab : "providers";
  const targetId = nextTab === "providers" && opts && opts.providerId && providerById(opts.providerId) ? opts.providerId : "";
  if (!ui.settings) ui.settings = newSettingsState(nextTab);
  else ui.settings.tab = nextTab;
  if (nextTab === "skills" && opts && opts.create) ui.settings.skills.createOpen = true;
  if (!ui.settings.errors) ui.settings.errors = {};
  ui.settings.errors = {};
  if (!ui.providerCollapsed) ui.providerCollapsed = { settings: {}, pp: {} };
  ui.providerCollapsed.settings = {};
  if (targetId) providerSetCollapsed("settings", targetId, false);
  renderBaseModals();
  focusEl(".settings .modal-head .icon-btn");
  if (nextTab === "providers") {
    for (const p of S.providers) settingsMaybeAutoSearch(p.id, 180, p.id === targetId);
    if (targetId) revealProviderSection("prov-section-", targetId);
  }
  if (nextTab === "about") checkForUpdate(false);
}

function switchSettingsTab(tab) {
  if (!ui.settings || !SETTINGS_TABS.some(function (x) { return x.id === tab; })) return;
  ui.settings.tab = tab;
  if (!ui.settings.errors) ui.settings.errors = {};
  ui.settings.errors = {};
  if (tab === "about") checkForUpdate(false);
  renderBaseModals();
  focusEl(".settings .settings-tab.active");
  if (tab === "providers") {
    for (const p of S.providers) settingsMaybeAutoSearch(p.id, 180, false);
  }
}

function settingsOverlayHtml() {
  const st = ui.settings;
  let tabs = "";
  for (const tab of SETTINGS_TABS) {
    const active = st.tab === tab.id;
    const label = settingsTabLabel(tab.id);
    tabs += '<button class="settings-tab' + (active ? " active" : "") + '" type="button" role="tab" aria-selected="' + (active ? "true" : "false") + '" data-action="settings-tab" data-tab="' + tab.id + '">' +
      icon(tab.icon, 15) + '<span>' + esc(label) + '</span></button>';
  }
  return '<div class="overlay" data-modal="settings">' +
    '<div class="modal settings" role="dialog" aria-modal="true" aria-label="' + esc(t("settings.title")) + '">' +
      '<div class="modal-head">' +
        '<span class="modal-ico">' + icon("sliders", 18) + '</span>' +
        '<h2 class="modal-title">' + esc(t("settings.title")) + '</h2>' +
        '<button class="icon-btn" type="button" data-action="close-modal" title="' + esc(t("common.closeEsc")) + '" aria-label="' + esc(t("common.close")) + '">' + icon("x", 18) + '</button>' +
      '</div>' +
      '<div class="settings-tabs" role="tablist" aria-label="' + esc(t("settings.title")) + '">' + tabs + '</div>' +
      '<div class="settings-body" id="settings-body">' + settingsPaneHtml() + '</div>' +
    '</div></div>';
}

function settingsPaneHtml() {
  const tab = ui.settings.tab;
  if (tab === "providers") return providersPaneHtml();
  if (tab === "skills") return skillsPaneHtml();
  if (tab === "jailbreaks") return jailbreaksPaneHtml();
  if (tab === "appearance") return appearancePaneHtml();
  return aboutPaneHtml();
}

function renderSettingsBody(full) {
  if (!ui.settings) return;
  if (full) { renderBaseModals(); return; }
  const body = document.getElementById("settings-body");
  if (!body) { renderBaseModals(); return; }
  const prevPane = body.querySelector(".settings-pane");
  const scrollTop = prevPane ? prevPane.scrollTop : 0;
  body.innerHTML = settingsPaneHtml();
  const nextPane = body.querySelector(".settings-pane");
  if (nextPane && scrollTop) nextPane.scrollTop = scrollTop;
  const tabs = document.querySelectorAll(".settings-tab");
  for (const el of tabs) {
    const active = el.getAttribute("data-tab") === ui.settings.tab;
    el.classList.toggle("active", active);
    el.setAttribute("aria-selected", active ? "true" : "false");
  }
  if (typeof afterBaseModalsRendered === "function") afterBaseModalsRendered();
}

function refreshSettingsFromState() {
  if (!ui.settings) return;
  const ae = document.activeElement;
  const inField = ae && ae.closest && ae.closest("#modal-root") && /^(INPUT|TEXTAREA|SELECT)$/.test(ae.tagName);
  if (inField) return;
  renderSettingsBody(false);
}

/* ==========================================================================
   Shared provider presentation
   ========================================================================== */

function providerKindLabel(p) {
  const key = "provider.kind." + p.id;
  const s = t(key);
  if (s !== key) return s;
  return providerKind(p.kind);
}

function providerStatusBlock(p, testResult, isTesting) {
  if (testResult && testResult.id === p.id) {
    return '<div class="status-line ' + (testResult.ok ? "ok" : "bad") + '">' +
      icon(testResult.ok ? "check" : "alert", 15) + '<span>' + esc(testResult.message) + '</span></div>';
  }
  if (p.testing || isTesting) {
    return '<div class="status-line info">' + icon("loader", 15, "spin") + '<span>' + esc(t("provider.testing")) + '</span></div>';
  }
  if (p.err) {
    return '<div class="status-line bad">' + icon("alert", 15) + '<span>' + esc(t("provider.errModels", { error: p.err })) + '</span></div>';
  }
  if (p.configured) {
    let text;
    if (p.local) text = t("provider.status.local", { url: "<code>" + esc(p.base_url) + "</code>" });
    else if (p.key_source === "env") text = t("provider.status.env", { env: "<code>" + esc(p.env_key) + "</code>" });
    else if (p.key_source === "config") text = t("provider.status.config");
    else text = t("provider.status.generic", { url: "<code>" + esc(p.base_url || p.default_base_url || "") + "</code>" });
    return '<div class="status-line ok">' + icon("shield-check", 15) + '<span>' + text + '</span></div>';
  }
  return '<div class="status-line muted">' + icon("info", 15) + '<span>' + esc(t("provider.status.notConfigured")) + '</span></div>';
}

/* ==========================================================================
   Providers pane
   ========================================================================== */

function ensureDraft(p) {
  let d = ui.settings.drafts[p.id];
  if (!d) {
    d = {
      api_key: "",
      base_url: p.base_url || p.default_base_url || "",
      showKey: false,
    };
    ui.settings.drafts[p.id] = d;
  }
  return d;
}

function setProviderError(id, message) {
  const st = ui.settings;
  if (!st) return;
  if (!st.errors) st.errors = {};
  if (message) st.errors[id] = message;
  else delete st.errors[id];
}

function revealProviderSection(prefix, id, focusSelector) {
  if (!id) return;
  setTimeout(function () {
    const el = document.getElementById(prefix + id);
    if (!el) return;
    if (el.scrollIntoView) {
      try { el.scrollIntoView({ block: "start" }); }
      catch (_) { try { el.scrollIntoView(); } catch (_) { /* ignore */ } }
    }
    el.classList.add("flash");
    setTimeout(function () { el.classList.remove("flash"); }, 1500);
    if (focusSelector) {
      const f = document.querySelector(focusSelector);
      if (f && f.focus) {
        try { f.focus({ preventScroll: true }); } catch (_) { try { f.focus(); } catch (_) { /* ignore */ } }
      }
    }
  }, 70);
}

function providerIsCollapsed(ns, id) {
  const map = ui.providerCollapsed && ui.providerCollapsed[ns];
  return !!(map && map[id]);
}

function providerSetCollapsed(ns, id, collapsed) {
  if (!ui.providerCollapsed) ui.providerCollapsed = { settings: {}, pp: {} };
  if (!ui.providerCollapsed[ns]) ui.providerCollapsed[ns] = {};
  if (collapsed) ui.providerCollapsed[ns][id] = true;
  else delete ui.providerCollapsed[ns][id];
}

function focusProviderToggle(selector) {
  const el = document.querySelector(selector);
  if (!el || !el.focus) return;
  try { el.focus({ preventScroll: true }); } catch (_) { try { el.focus(); } catch (_) { /* ignore */ } }
}

function providerToggleCollapsed(ns, id) {
  if (!id) return;
  if (ns === "settings") {
    if (!ui.settings) return;
    providerSetCollapsed("settings", id, !providerIsCollapsed("settings", id));
    renderSettingsBody(false);
    focusProviderToggle("#prov-section-" + id + " .prov-section-head");
  } else if (ns === "pp") {
    if (!ui.providerPicker) return;
    providerSetCollapsed("pp", id, !providerIsCollapsed("pp", id));
    renderProviderPickerDetail();
    focusProviderToggle("#pp-section-" + id + " .pp-head");
  }
}

function providerModelsHtml(p) {
  const presetSet = {}, customSet = {}, liveSet = {};
  for (const m of (p.preset_models || [])) presetSet[m] = true;
  for (const m of (p.custom_models || [])) customSet[m] = true;
  for (const m of (p.live_models || [])) liveSet[m] = true;
  let rows = "";
  for (const m of (p.models || [])) {
    const isDefault = S.config.default_provider === p.id && S.config.default_model === m;
    let badges = "";
    if (isDefault) badges += '<span class="badge active-model">' + esc(t("provider.models.badge.default")) + '</span>';
    if (presetSet[m]) badges += '<span class="badge preset">' + esc(t("provider.models.badge.preset")) + '</span>';
    if (customSet[m]) badges += '<span class="badge custom">' + esc(t("provider.models.badge.custom")) + '</span>';
    if (liveSet[m]) badges += '<span class="badge live">' + esc(t("provider.models.badge.live")) + '</span>';
    rows += '<div class="model-row">' +
      '<span class="m-name" title="' + esc(m) + '">' + esc(m) + '</span>' + badges +
      (customSet[m]
        ? '<button class="icon-btn" type="button" data-action="provider-remove-model" data-id="' + esc(p.id) + '" data-model="' + esc(m) + '" title="' + esc(t("provider.models.removeTitle")) + '" aria-label="' + esc(t("provider.models.removeAria", { model: m })) + '">' + icon("x", 14) + '</button>'
        : '') +
    '</div>';
  }
  const modelDraft = ui.settings.modelsDraft[p.id] || "";
  const addForm = '<div class="model-add">' +
      '<input class="input" id="model-add-input-' + esc(p.id) + '" type="text" data-provider-field="model" data-id="' + esc(p.id) + '" value="' + esc(modelDraft) + '" placeholder="' + esc(t("provider.models.addPh")) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(t("provider.models.addAria")) + '">' +
      '<button class="btn small" type="button" data-action="provider-add-model" data-id="' + esc(p.id) + '">' + icon("plus", 13) + esc(t("common.add")) + '</button>' +
    '</div>';
  const count = (p.models || []).length;
  return '<div class="pd-card">' +
    '<div class="models-head"><h4>' + esc(t("provider.models.title")) + '</h4><span>' + esc(tp("count.models", count, { n: fmtInt(count) })) + '</span></div>' +
    (rows ? '<div class="model-list">' + rows + '</div>' : '<div class="model-empty">' + esc(t("provider.models.empty")) + '</div>') +
    addForm +
  '</div>';
}

function providerDetailHtml(p) {
  const draft = ensureDraft(p);
  const isTesting = ui.settings.testing === p.id;
  const err = (ui.settings.errors && ui.settings.errors[p.id]) || "";
  let html = '';
  if (err) {
    html += '<div class="form-error prov-error">' + icon("alert", 15) + '<span>' + esc(err) + '</span></div>';
  }
  html += providerStatusBlock(p, ui.settings.testResult && ui.settings.testResult.id === p.id ? ui.settings.testResult : null, isTesting);

  const busy = ui.settings.saving === p.id;
  const keyBusy = ui.settings.keyBusy === p.id;
  const testing = isTesting || !!p.testing;
  const searching = !!(ui.settings.searching && ui.settings.searching[p.id]);
  const sres = (ui.settings.searchResults && ui.settings.searchResults[p.id]) || null;
  const keyCount = Number(p.key_count) || 0;
  const keyPlaceholder = keyCount > 0
    ? t("keys.addPh")
    : (p.has_key ? t("provider.keyPhStored") : (p.env_key ? t("provider.keyPhEnv", { env: p.env_key }) : t("provider.keyPh")));
  const basePh = p.id === "custom" ? "https://api.example.com/v1" : (p.default_base_url || "https://…");

  html += '<div class="pd-card"><div class="pd-card-title">' + icon("key", 14) + esc(t("provider.connect.title")) + '</div>';
  html += '<div class="field"><label for="prov-key-' + esc(p.id) + '">' + esc(p.needs_key ? t("provider.apiKey") : t("provider.apiKeyOptional")) + '</label>' +
    '<div class="input-wrap">' +
      '<input class="input mono" id="prov-key-' + esc(p.id) + '" type="' + (draft.showKey ? "text" : "password") + '" data-provider-field="api_key" data-id="' + esc(p.id) + '" value="' + esc(draft.api_key) + '" placeholder="' + esc(keyPlaceholder) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(t("provider.apiKey")) + '">' +
      '<button class="eye-btn" type="button" data-action="provider-toggle-key" data-id="' + esc(p.id) + '" title="' + esc(draft.showKey ? t("provider.hideKey") : t("provider.showKey")) + '" aria-label="' + esc(draft.showKey ? t("provider.hideKey") : t("provider.showKey")) + '">' + icon(draft.showKey ? "eye-off" : "eye", 16) + '</button>' +
    '</div>' +
    '<div class="key-add-line">' +
      '<button class="btn small primary-soft" type="button" data-action="prov-add-key" data-id="' + esc(p.id) + '"' + ((busy || keyBusy) ? ' disabled' : '') + '>' +
        icon(keyBusy ? "loader" : "plus", 13, keyBusy ? "spin" : "") + esc(t("keys.addBtn")) + '</button>' +
    '</div>' +
    savedKeysHtml(p, "settings") +
    '</div>';

  html += '<div class="field"><label for="prov-base-' + esc(p.id) + '">Base URL</label>' +
    '<input class="input mono" id="prov-base-' + esc(p.id) + '" type="text" data-provider-field="base_url" data-id="' + esc(p.id) + '" value="' + esc(draft.base_url) + '" placeholder="' + esc(basePh) + '" autocomplete="off" spellcheck="false" aria-label="Base URL"></div>';

  html += '<div class="pd-actions">' +
    '<button class="btn primary" type="button" data-action="provider-save" data-id="' + esc(p.id) + '"' + ((busy || testing) ? ' disabled' : '') + '>' +
      icon(busy ? "loader" : "check", 15, busy ? "spin" : "") + esc(busy ? t("common.saving") : t("common.save")) + '</button>' +
    '<button class="btn" type="button" data-action="prov-search" data-id="' + esc(p.id) + '"' + ((busy || searching) ? ' disabled' : '') + '>' +
      icon(searching ? "loader" : "search", 15, searching ? "spin" : "") + esc(searching ? t("pp.searching") : t("pp.findModels")) + '</button>' +
    '<button class="btn" type="button" data-action="provider-test" data-id="' + esc(p.id) + '"' + ((busy || testing) ? ' disabled' : '') + '>' +
      icon(testing ? "loader" : "zap", 15, testing ? "spin" : "") + esc(testing ? t("provider.testing") : t("provider.test")) + '</button>' +
    (p.docs ? '<button class="btn ghost" type="button" data-action="provider-docs" data-url="' + esc(p.docs) + '" title="' + esc(p.docs) + '">' + icon("external", 14) + esc(t("provider.docs")) + '</button>' : '') +
    (p.key_source === "config" ? '<button class="btn ghost" type="button" data-action="provider-clear-key" data-id="' + esc(p.id) + '" title="' + esc(t("provider.clearKeyTitle")) + '">' + icon("trash", 14) + esc(keyCount > 1 ? t("keys.clearAll") : t("provider.clearKey")) + '</button>' : '') +
  '</div>';
  html += '<div id="' + esc(draftSearchZoneId("settings", p.id)) + '">' + draftSearchResultHtml(p, "settings", searching, sres) + '</div>';
  html += '</div>';
  html += providerModelsHtml(p);
  return html;
}

function providersPaneHtml() {
  if (!S.providers.length) {
    return '<div class="settings-pane pane-providers"><div class="skills-empty">' + esc(t("provider.none")) + '</div></div>';
  }
  let html = '<div class="settings-pane pane-providers"><div class="prov-stack">';
  for (const p of S.providers) {
    const dotCls = p.err ? "err" : ((p.configured || p.testing) ? "on" : "");
    const isCurrent = !!(S.cur && S.cur.provider === p.id);
    const collapsed = providerIsCollapsed("settings", p.id);
    html += '<section class="prov-section' + (collapsed ? " collapsed" : "") + '" id="prov-section-' + esc(p.id) + '" data-provider="' + esc(p.id) + '">' +
      '<button class="prov-section-head" type="button" data-action="provider-toggle" data-ns="settings" data-id="' + esc(p.id) + '" aria-expanded="' + (collapsed ? "false" : "true") + '" aria-controls="prov-body-' + esc(p.id) + '">' +
        '<span class="prov-chev">' + icon(collapsed ? "chevron-right" : "chevron-down", 15) + '</span>' +
        '<span class="prov-dot ' + dotCls + (p.testing ? " pulse" : "") + '"></span>' +
        '<span class="prov-section-name">' + esc(p.name) + '</span>' +
        '<span class="pd-kind">' + esc(providerKindLabel(p)) + '</span>' +
        (isCurrent ? '<span class="pp-now">' + icon("check", 12) + esc(t("pp.currentTag")) + '</span>' : '') +
        '<span class="prov-section-meta">' + esc(ppItemMeta(p)) + '</span>' +
      '</button>' +
      '<div class="prov-section-body" id="prov-body-' + esc(p.id) + '"' + (collapsed ? ' hidden' : '') + '>' + providerDetailHtml(p) + '</div>' +
    '</section>';
  }
  html += '</div></div>';
  return html;
}

async function saveProviderDraft(id) {
  const p = providerById(id);
  if (!p) return;
  if (ui.settings.saving) return;
  const draft = ensureDraft(p);
  ui.settings.saving = id;
  setProviderError(id, "");
  ui.settings.testResult = null;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("providers.save", { id: id, api_key: draft.api_key, base_url: draft.base_url });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    delete ui.settings.drafts[id];
    if (ui.settings.searchResults) delete ui.settings.searchResults[id];
    if (ui.settings.searching) delete ui.settings.searching[id];
    ui.settings.saving = "";
    setProviderError(id, "");
    renderSettingsBody(false);
    renderTopbar();
    toast(t("toast.savedSearching"), "info", 2200);
    if (ui.settings) testProvider(id);
  } catch (err) {
    ui.settings.saving = "";
    setProviderError(id, err.message);
    renderSettingsBody(false);
  }
}

async function testProvider(id) {
  if (!ui.settings) return;
  const p = providerById(id);
  if (!p) return;
  if (ui.settings.testing) return;
  setProviderError(id, "");
  ui.settings.testResult = null;
  const draft = ensureDraft(p);
  const payload = { id: id, api_key: draft.api_key, base_url: draft.base_url };
  ui.settings.testing = id;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("providers.test", payload);
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    if (res && res.started === false) toast(t("provider.testAlreadyRunning"), "info", 1800);
    if (!ui.settings) return;
    if (ui.settings.drafts && ui.settings.drafts[id]) delete ui.settings.drafts[id];
    ui.settings.testing = "";
    renderSettingsBody(false);
    renderTopbar();
  } catch (err) {
    const cur = providerById(id);
    if (cur) cur.testing = false;
    if (!ui.settings) { toast(err.message, "err"); return; }
    ui.settings.testing = "";
    setProviderError(id, err.message);
    renderSettingsBody(false);
  }
}

async function clearProviderKey(id) {
  if (ui.settings.saving || ui.settings.testing) return;
  ui.settings.saving = id;
  setProviderError(id, "");
  ui.settings.testResult = null;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("providers.clear_key", { id: id });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    delete ui.settings.drafts[id];
    if (ui.settings.searchResults) delete ui.settings.searchResults[id];
    if (ui.settings.searching) delete ui.settings.searching[id];
    ui.settings.saving = "";
    renderSettingsBody(false);
    renderTopbar();
    toast(t("toast.keyCleared", { provider: providerDisplayName(id) }), "ok", 2400);
  } catch (err) {
    ui.settings.saving = "";
    setProviderError(id, err.message);
    renderSettingsBody(false);
  }
}

async function addProviderModel(id) {
  if (!ui.settings) return;
  const model = String(ui.settings.modelsDraft[id] || "").trim();
  if (!model) {
    setProviderError(id, t("provider.models.enterName"));
    renderSettingsBody(false);
    focusEl("#model-add-input-" + id);
    return;
  }
  try {
    const res = await Bivir.call("providers.add_model", { id: id, model: model });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    ui.settings.modelsDraft[id] = "";
    setProviderError(id, "");
    renderSettingsBody(false);
    toast(t("toast.modelAdded", { model: model }), "ok", 2200);
    focusEl("#model-add-input-" + id);
  } catch (err) {
    setProviderError(id, err.message);
    renderSettingsBody(false);
  }
}

async function removeProviderModel(id, model) {
  if (!ui.settings || !model) return;
  try {
    const res = await Bivir.call("providers.remove_model", { id: id, model: model });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    setProviderError(id, "");
    renderSettingsBody(false);
    toast(t("toast.modelRemoved", { model: model }), "ok", 2200);
  } catch (err) {
    setProviderError(id, err.message);
    renderSettingsBody(false);
  }
}

async function providerSearch(id, opts) {
  opts = opts || {};
  const st = ui.settings;
  if (!st) return;
  if (!id) return;
  const p = providerById(id);
  if (!p) return;
  if (!st.searching) st.searching = {};
  if (!st.searchResults) st.searchResults = {};
  if (st.searching[p.id]) return;
  const draft = ensureDraft(p);
  setProviderError(p.id, "");
  if (p.id === "custom" && !String(draft.base_url || "").trim()) {
    if (!opts.auto) {
      setProviderError(p.id, t("provider.errCustomBase"));
      renderSettingsBody(false);
      focusEl("#prov-base-" + p.id);
    }
    return;
  }
  if (p.needs_key && !String(draft.api_key || "").trim() && !p.has_key) {
    if (!opts.auto) {
      setProviderError(p.id, t("provider.keyNeeded"));
      renderSettingsBody(false);
      focusEl("#prov-key-" + p.id);
    }
    return;
  }
  st.searching[p.id] = opts.silent ? "silent" : (opts.auto ? "auto" : true);
  delete st.searchResults[p.id];
  if (st.tab === "providers") {
    providerUpdateSearchUI(p.id);
    if (!opts.silent) draftSearchScrollIntoView("settings", p.id);
  }
  try {
    await Bivir.call("providers.search", { id: p.id, api_key: draft.api_key, base_url: draft.base_url });
  } catch (err) {
    if (ui.settings === st) {
      delete st.searching[p.id];
      st.searchResults[p.id] = { ok: false, models: [], error: err.message };
      if (st.tab === "providers") providerUpdateSearchUI(p.id);
    }
  }
}

function settingsMaybeAutoSearch(id, delay, allowLocal) {
  const st = ui.settings;
  if (!st || st.tab !== "providers") return;
  const pid = id;
  const p = providerById(pid);
  if (!p) return;
  if (p.local && !allowLocal) return;
  if ((p.models || []).length) return;
  const draft = ensureDraft(p);
  if (!ppDraftCanSearch(p, draft)) return;
  if ((st.searching && st.searching[p.id]) || (st.searchResults && st.searchResults[p.id])) return;
  setTimeout(function () {
    if (ui.settings !== st || st.tab !== "providers") return;
    const cur = providerById(p.id);
    if (!cur || (cur.models || []).length) return;
    if (cur.local && !allowLocal) return;
    const d = ensureDraft(cur);
    if (!ppDraftCanSearch(cur, d)) return;
    if ((st.searching && st.searching[cur.id]) || (st.searchResults && st.searchResults[cur.id])) return;
    providerSearch(cur.id, { auto: true, silent: true });
  }, delay || 160);
}

async function providerAddKey(id) {
  const st = ui.settings;
  if (!st || st.keyBusy) return;
  const p = providerById(id);
  if (!p) return;
  const draft = ensureDraft(p);
  const key = String(draft.api_key || "").trim();
  setProviderError(p.id, "");
  if (!key) {
    setProviderError(p.id, t("keys.enter"));
    renderSettingsBody(false);
    focusEl("#prov-key-" + p.id);
    return;
  }
  st.keyBusy = p.id;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("providers.add_key", { id: p.id, api_key: key });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    if (ui.settings !== st) return;
    st.keyBusy = "";
    draft.api_key = "";
    draft.showKey = false;
    if (st.searchResults) delete st.searchResults[p.id];
    setProviderError(p.id, "");
    renderSettingsBody(false);
    renderTopbar();
    if (ui.modelPicker) renderModelPickerList();
    toast(t("keys.added"), "ok", 2200);
  } catch (err) {
    if (ui.settings === st) {
      st.keyBusy = "";
      setProviderError(p.id, err.message);
      renderSettingsBody(false);
    }
    toast(err.message, "err");
  }
}

async function providerRemoveKey(id, index) {
  const st = ui.settings;
  if (!st || st.keyBusy) return;
  const p = providerById(id);
  if (!p) return;
  const idx = Number(index);
  if (!isFinite(idx) || idx < 0) return;
  st.keyBusy = p.id;
  setProviderError(p.id, "");
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("providers.remove_key", { id: p.id, index: idx });
    if (res && Array.isArray(res.providers)) S.providers = res.providers;
    if (ui.settings !== st) return;
    st.keyBusy = "";
    if (st.searchResults) delete st.searchResults[p.id];
    setProviderError(p.id, "");
    renderSettingsBody(false);
    renderTopbar();
    if (ui.modelPicker) renderModelPickerList();
    toast(t("keys.removed"), "ok", 2200);
  } catch (err) {
    if (ui.settings === st) {
      st.keyBusy = "";
      setProviderError(p.id, err.message);
      renderSettingsBody(false);
    }
    toast(err.message, "err");
  }
}

/* ==========================================================================
   Skills pane
   ========================================================================== */

function skillSourceLabel(sk) {
  const key = "skill.src." + sk.source;
  const s = t(key);
  if (s !== key) return s;
  return sk.source_label || sk.source || "";
}

function skillsPaneHtml() {
  const st = ui.settings.skills;
  const attached = (S.cur && S.cur.skills) || [];
  const editing = st.createOpen;
  const ghOpen = !!(st.github && st.github.open);
  let html = '<div class="settings-pane">';
  html += '<div class="pane-head"><h3>' + esc(t("skills.title")) + '</h3>' +
    '<div class="skills-head-actions">' +
      '<button class="btn' + (ghOpen ? ' primary-soft' : '') + '" type="button" data-action="gh-toggle" aria-pressed="' + (ghOpen ? "true" : "false") + '">' + icon("github", 15) + esc(t("skills.github.button")) + '</button>' +
      '<button class="btn' + (editing ? '' : ' primary') + '" type="button" data-action="skill-create-open">' + icon(editing ? "chevron-up" : "plus", 15) + esc(t("skills.createBtn")) + '</button>' +
    '</div></div>';

  if (ghOpen) html += githubPaneHtml(st);

  if (editing) {
    const f = st.form;
    html += '<div class="create-form">' +
      '<h4>' + icon("sparkles", 15) + esc(t("skills.newTitle")) + '</h4>' +
      (st.error ? '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(st.error) + '</span></div>' : '') +
      '<div class="field"><label for="sk-name">' + esc(t("skills.nameLabel")) + '</label>' +
        '<input class="input" id="sk-name" type="text" data-sk-field="name" value="' + esc(f.name) + '" placeholder="' + esc(t("skills.namePh")) + '" autocomplete="off" aria-label="' + esc(t("skills.nameLabel")) + '"></div>' +
      '<div class="field"><label for="sk-scope">' + esc(t("skills.scopeLabel")) + '</label>' +
        '<select class="select" id="sk-scope" data-sk-field="scope">' +
          '<option value="workspace"' + (f.scope === "workspace" ? " selected" : "") + '>' + esc(t("skills.scopeWorkspace")) + '</option>' +
          '<option value="personal"' + (f.scope === "personal" ? " selected" : "") + '>' + esc(t("skills.scopePersonal")) + '</option>' +
        '</select></div>' +
      '<div class="field"><label for="sk-content">' + esc(t("skills.contentLabel")) + '</label>' +
        '<textarea class="textarea" id="sk-content" data-sk-field="content" rows="7" placeholder="' + esc(t("skills.contentPh")) + '" spellcheck="false" aria-label="' + esc(t("skills.contentLabel")) + '">' + esc(f.content) + '</textarea></div>' +
      '<div class="row"><button class="btn primary" type="button" data-action="skill-create-submit"' + (st.saving ? ' disabled' : '') + '>' +
        icon(st.saving ? "loader" : "check", 15, st.saving ? "spin" : "") + esc(st.saving ? t("skills.creating") : t("skills.createSubmit")) + '</button>' +
        '<button class="btn ghost" type="button" data-action="skill-create-cancel"' + (st.saving ? ' disabled' : '') + '>' + esc(t("common.cancel")) + '</button></div>' +
    '</div>';
  }

  if (st.detail) {
    const d = st.detail;
    const on = attached.indexOf(d.id) >= 0;
    html += '<div class="skill-detail-box">' +
      '<div class="skill-detail-head">' +
        '<span class="skill-ico">' + icon("sparkles", 15) + '</span>' +
        '<span class="grow">' + esc(d.name) + '</span>' +
        '<span class="skill-src' + (d.editable ? " editable" : "") + '">' + esc(skillSourceLabel(d)) + '</span>' +
        '<button class="btn tiny' + (on ? '' : ' primary-soft') + '" type="button" data-action="skill-toggle" data-id="' + esc(d.id) + '">' + icon(on ? "check" : "plus", 13) + esc(on ? t("skills.connectedBtn") : t("skills.connectBtn")) + '</button>' +
        '<button class="icon-btn" type="button" data-action="skill-detail-close" title="' + esc(t("skills.detailClose")) + '" aria-label="' + esc(t("skills.detailClose")) + '">' + icon("x", 15) + '</button>' +
      '</div>' +
      '<div class="skill-path" style="margin:0 0 9px">' + esc(d.file || d.dir || "") + '</div>' +
      '<div class="md">' + (d.body ? BivirMD.render(d.body) : '<span class="field-hint">' + esc(t("skills.detailEmpty")) + '</span>') + '</div>' +
    '</div>';
  }

  if (!S.skills.length) {
    html += '<div class="skills-empty"><b>' + esc(t("skills.emptyTitle")) + '</b></div>';
  } else {
    html += '<div class="skill-list">';
    for (const sk of S.skills) {
      const on = attached.indexOf(sk.id) >= 0;
      const loading = st.loading === sk.id;
      html += '<div class="skill-row">' +
        '<span class="skill-ico">' + icon("sparkles", 15) + '</span>' +
        '<div class="skill-info">' +
          '<div class="skill-name-row"><span class="skill-name">' + esc(sk.name) + '</span>' +
            '<span class="skill-src' + (sk.editable ? " editable" : "") + '">' + esc(skillSourceLabel(sk)) + '</span>' +
            (on ? '<span class="skill-attached">' + icon("check", 12) + esc(t("skills.attachedTag")) + '</span>' : '') +
          '</div>' +
          (sk.file ? '<div class="skill-path">' + esc(sk.file) + '</div>' : '') +
        '</div>' +
        '<div class="skill-actions">' +
          '<button class="btn tiny" type="button" data-action="skill-view" data-id="' + esc(sk.id) + '"' + (loading ? ' disabled' : '') + '>' + icon(loading ? "loader" : "eye", 13, loading ? "spin" : "") + esc(t("skills.openBtn")) + '</button>' +
          '<button class="btn tiny' + (on ? '' : ' primary-soft') + '" type="button" data-action="skill-toggle" data-id="' + esc(sk.id) + '">' + icon(on ? "minus" : "plus", 13) + esc(on ? t("skills.disconnectBtn") : t("skills.connectBtn")) + '</button>' +
          (sk.editable ? '<button class="btn tiny ghost" type="button" data-action="skill-delete" data-id="' + esc(sk.id) + '" title="' + esc(t("skills.deleteBtn")) + '" aria-label="' + esc(t("skills.deleteBtn")) + '">' + icon("trash", 13) + '</button>' : '') +
        '</div>' +
      '</div>';
    }
    html += '</div>';
  }
  html += '</div>';
  return html;
}

/* ==========================================================================
   Skills on GitHub: search repositories, inspect SKILL.md bundles and install
   ========================================================================== */

function ghState() {
  return ui.settings && ui.settings.skills ? ui.settings.skills.github : null;
}

function fmtStarCount(n) {
  n = Number(n) || 0;
  if (n >= 1000000) return (n / 1000000).toFixed(1).replace(/\.0$/, "") + "M";
  if (n >= 1000) return (n / 1000).toFixed(n >= 10000 ? 0 : 1).replace(/\.0$/, "") + "K";
  return fmtInt(n);
}

function githubPaneHtml(st) {
  const gh = st.github;
  const scope = gh.scope === "workspace" ? "workspace" : "personal";
  let html = '<div class="skills-gh">' +
    '<div class="skills-gh-head">' +
      '<span class="gh-ico">' + icon("github", 16) + '</span>' +
      '<div class="gh-head-text"><b>' + esc(t("skills.github.title")) + '</b></div>' +
      '<label class="gh-scope"><span>' + esc(t("skills.github.scope")) + '</span>' +
        '<select class="select gh-scope-select" data-gh-field="scope" aria-label="' + esc(t("skills.github.scope")) + '">' +
          '<option value="personal"' + (scope === "personal" ? " selected" : "") + '>' + esc(t("skills.github.scopePersonal")) + '</option>' +
          '<option value="workspace"' + (scope === "workspace" ? " selected" : "") + '>' + esc(t("skills.github.scopeWorkspace")) + '</option>' +
        '</select></label>' +
    '</div>' +
    '<div class="gh-search-row">' +
      '<div class="gh-search-box">' + icon("search", 15) +
        '<input class="input" id="gh-skill-query" type="text" data-gh-field="query" value="' + esc(gh.query || "") + '" placeholder="' + esc(t("skills.github.searchPh")) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(t("skills.github.searchAria")) + '">' +
      '</div>' +
      '<button class="btn primary-soft" type="button" data-action="gh-search"' + (gh.loading ? ' disabled' : '') + '>' +
        icon(gh.loading ? "loader" : "search", 15, gh.loading ? "spin" : "") + esc(gh.loading ? t("skills.github.searching") : t("skills.github.find")) + '</button>' +
    '</div>';

  if (gh.error) {
    html += '<div class="form-error gh-error">' + icon("alert", 15) + '<span>' + esc(gh.error) + '</span></div>';
  }
  if (gh.activeRepo) {
    html += githubRepoHtml(gh);
  } else if (gh.loading && !gh.repos.length) {
    html += '<div class="gh-loading">' + icon("loader", 16, "spin") + '<span>' + esc(t("skills.github.searching")) + '</span></div>';
  } else if (gh.searched && !gh.repos.length) {
    if (!gh.error) html += '<div class="gh-empty">' + icon("github", 20) + '<span>' + esc(t("skills.github.nothing")) + '</span></div>';
  } else if (gh.repos.length) {
    html += '<div class="gh-repos">';
    for (const r of gh.repos) {
      const topics = Array.isArray(r.topics) ? r.topics.slice(0, 4) : [];
      html += '<div class="gh-repo">' +
        '<div class="gh-repo-main">' +
          '<div class="gh-repo-top">' +
            '<span class="gh-repo-name">' + icon("github", 14) + '<span>' + esc(r.full_name) + '</span></span>' +
            (r.stars ? '<span class="gh-stars" title="GitHub stars">' + icon("star", 12) + esc(fmtStarCount(r.stars)) + '</span>' : '') +
          '</div>' +
          (topics.length ? '<div class="gh-topics">' + topics.map(function (tp) { return '<span class="gh-topic">' + esc(tp) + '</span>'; }).join("") + '</div>' : '') +
        '</div>' +
        '<div class="gh-repo-actions">' +
          '<button class="btn tiny primary-soft" type="button" data-action="gh-repo-open" data-repo="' + esc(r.full_name) + '" data-ref="' + esc(r.default_branch || "") + '">' + icon("list-tree", 13) + esc(t("skills.github.open")) + '</button>' +
          '<button class="icon-btn" type="button" data-action="open-url" data-url="' + esc(r.html_url || ("https://github.com/" + r.full_name)) + '" title="' + esc(t("skills.github.openOnGithub")) + '" aria-label="' + esc(t("skills.github.openOnGithub")) + '">' + icon("external", 14) + '</button>' +
        '</div>' +
      '</div>';
    }
    html += '</div>';
  }
  html += '</div>';
  return html;
}

function githubPreviewHtml(pv) {
  if (!pv) return "";
  let inner;
  if (pv.loading) {
    inner = '<div class="gh-loading">' + icon("loader", 15, "spin") + '<span>' + esc(t("skills.github.previewLoading")) + '</span></div>';
  } else if (pv.error) {
    inner = '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(pv.error) + '</span></div>';
  } else if (!pv.body) {
    inner = '<div class="field-hint">' + esc(t("skills.github.previewEmpty")) + '</div>';
  } else {
    inner = '<div class="md">' + BivirMD.render(pv.body) + '</div>';
  }
  return '<div class="gh-preview">' + inner + '</div>';
}

function githubRepoHtml(gh) {
  const ar = gh.activeRepo;
  let html = '<div class="gh-repo-view">' +
    '<div class="gh-repo-view-head">' +
      '<button class="btn tiny ghost" type="button" data-action="gh-repo-close">' + icon("arrow-left", 13) + esc(t("skills.github.back")) + '</button>' +
      '<span class="gh-repo-view-name">' + icon("github", 14) + '<span>' + esc(ar.repo) + '</span></span>' +
      '<span class="gh-repo-view-count">' + (ar.loading ? "" : esc(t("skills.github.skillsCount", { n: fmtInt((ar.skills || []).length) }))) + '</span>' +
      '<button class="btn tiny ghost" type="button" data-action="open-url" data-url="' + esc(ar.html_url || ("https://github.com/" + ar.repo)) + '" title="' + esc(t("skills.github.openOnGithub")) + '">' + icon("external", 13) + esc(t("skills.github.openOnGithub")) + '</button>' +
    '</div>';
  if (ar.loading) {
    return html + '<div class="gh-loading">' + icon("loader", 16, "spin") + '<span>' + esc(t("skills.github.loadingRepo")) + '</span></div></div>';
  }
  if (ar.error) {
    return html + '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(ar.error) + '</span></div></div>';
  }
  if (!ar.skills || !ar.skills.length) {
    return html + '<div class="gh-empty">' + icon("github", 20) + '<span>' + esc(t("skills.github.noSkills")) + '</span></div></div>';
  }
  html += '<div class="gh-skills">';
  for (const sk of ar.skills) {
    const installed = S.skills.some(function (x) { return x.id === sk.id; });
    const installing = gh.installing === sk.path;
    const previewOpen = gh.preview && gh.preview.path === sk.path;
    html += '<div class="gh-skill' + (installed ? " installed" : "") + '">' +
      '<div class="gh-skill-main">' +
        '<div class="gh-skill-top">' +
          '<span class="gh-skill-name">' + esc(sk.name) + '</span>' +
          (sk.dir ? '<span class="gh-skill-path">' + esc(sk.dir) + '</span>' : '') +
          (sk.file_count ? '<span class="gh-skill-files">' + esc(t("skills.github.filesCount", { n: fmtInt(sk.file_count) })) + '</span>' : '') +
        '</div>' +
      '</div>' +
      '<div class="gh-skill-actions">' +
        '<button class="btn tiny ghost" type="button" data-action="gh-skill-preview" data-path="' + esc(sk.path) + '">' + icon(previewOpen ? "chevron-up" : "eye", 13) + esc(previewOpen ? t("skills.github.hidePreview") : t("skills.github.preview")) + '</button>' +
        (installed
          ? '<span class="gh-installed-badge">' + icon("check", 13) + esc(t("skills.github.installed")) + '</span>'
          : '<button class="btn tiny primary-soft" type="button" data-action="gh-skill-install" data-path="' + esc(sk.path) + '"' + (gh.installing ? ' disabled' : '') + '>' + icon(installing ? "loader" : "download", 13, installing ? "spin" : "") + esc(installing ? t("skills.github.installing") : t("skills.github.install")) + '</button>') +
        (sk.html_url ? '<button class="icon-btn" type="button" data-action="open-url" data-url="' + esc(sk.html_url) + '" title="' + esc(t("skills.github.openOnGithub")) + '" aria-label="' + esc(t("skills.github.openOnGithub")) + '">' + icon("external", 14) + '</button>' : '') +
      '</div>' +
    '</div>';
    if (previewOpen) html += githubPreviewHtml(gh.preview);
  }
  html += '</div></div>';
  return html;
}

async function githubSearchSkills() {
  const gh = ghState();
  if (!gh || gh.loading) return;
  gh.loading = true;
  gh.error = "";
  gh.activeRepo = null;
  gh.preview = null;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("skills.github_search", { query: String(gh.query || "").trim() });
    if (ghState() !== gh) return;
    gh.loading = false;
    gh.searched = true;
    gh.repos = res && Array.isArray(res.repos) ? res.repos : [];
    renderSettingsBody(false);
  } catch (err) {
    if (ghState() !== gh) return;
    gh.loading = false;
    gh.searched = true;
    gh.repos = [];
    gh.error = err.message;
    renderSettingsBody(false);
  }
}

async function githubOpenRepo(repo, ref) {
  const gh = ghState();
  if (!gh || !repo) return;
  gh.error = "";
  gh.preview = null;
  const active = { repo: repo, ref: ref || "", html_url: "https://github.com/" + repo, loading: true, error: "", skills: [] };
  gh.activeRepo = active;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("skills.github_repo", { repo: repo, ref: ref || "" });
    if (ghState() !== gh || gh.activeRepo !== active) return;
    active.loading = false;
    active.ref = (res && res.ref) || ref || "";
    active.html_url = (res && res.repo && res.repo.html_url) || active.html_url;
    active.skills = res && Array.isArray(res.skills) ? res.skills : [];
    renderSettingsBody(false);
  } catch (err) {
    if (ghState() !== gh || gh.activeRepo !== active) return;
    active.loading = false;
    active.error = err.message;
    renderSettingsBody(false);
  }
}

async function githubPreviewSkill(path) {
  const gh = ghState();
  if (!gh || !gh.activeRepo || !path) return;
  if (gh.preview && gh.preview.path === path) {
    gh.preview = null;
    renderSettingsBody(false);
    return;
  }
  const pv = { path: path, loading: true, error: "", name: "", body: "", html_url: "" };
  gh.preview = pv;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("skills.github_preview", { repo: gh.activeRepo.repo, ref: gh.activeRepo.ref || "", path: path });
    if (ghState() !== gh || gh.preview !== pv) return;
    const sk = (res && res.skill) || {};
    pv.loading = false;
    pv.name = sk.name || "";
    pv.body = sk.body || "";
    pv.html_url = sk.html_url || "";
    renderSettingsBody(false);
  } catch (err) {
    if (ghState() !== gh || gh.preview !== pv) return;
    pv.loading = false;
    pv.error = err.message;
    renderSettingsBody(false);
  }
}

async function githubInstallSkill(path) {
  const gh = ghState();
  if (!gh || !gh.activeRepo || !path || gh.installing) return;
  const repo = gh.activeRepo.repo;
  const ref = gh.activeRepo.ref || "";
  gh.installing = path;
  gh.error = "";
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("skills.github_install", { repo: repo, ref: ref, path: path, scope: gh.scope || "personal" });
    if (res && Array.isArray(res.skills)) S.skills = res.skills;
    if (ghState() === gh) {
      gh.installing = "";
      if (res && res.skill && ui.settings && ui.settings.skills) ui.settings.skills.detail = res.skill;
      renderSettingsBody(false);
    }
    renderComposerState();
    refreshOverlaysFromState();
    toast(t("skills.github.installedToast", { name: res && res.skill ? res.skill.name : "" }), "ok", 2600);
  } catch (err) {
    if (ghState() === gh) {
      gh.installing = "";
      gh.error = err.message;
      renderSettingsBody(false);
    }
    toast(err.message, "err");
  }
}

function openSkillCreate() {
  const st = ui.settings.skills;
  st.createOpen = true;
  st.error = "";
  renderSettingsBody(false);
  focusEl("#sk-name");
}

function cancelSkillCreate() {
  const st = ui.settings.skills;
  st.createOpen = false;
  st.error = "";
  renderSettingsBody(false);
}

async function createSkillFromForm() {
  const st = ui.settings.skills;
  if (st.saving) return;
  const f = st.form;
  if (!String(f.name || "").trim()) {
    st.error = t("skills.errName");
    renderSettingsBody(false);
    focusEl("#sk-name");
    return;
  }
  if (!String(f.content || "").trim()) {
    st.error = t("skills.errContent");
    renderSettingsBody(false);
    focusEl("#sk-content");
    return;
  }
  st.saving = true;
  st.error = "";
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("skills.create", {
      name: f.name, description: f.description, content: f.content, scope: f.scope || "workspace",
    });
    if (res && Array.isArray(res.skills)) S.skills = res.skills;
    st.saving = false;
    st.createOpen = false;
    st.form = { name: "", description: "", content: "", scope: "workspace" };
    st.detail = res && res.skill ? res.skill : null;
    renderSettingsBody(false);
    renderComposerState();
    toast(t("toast.skillCreated", { name: res && res.skill ? res.skill.name : f.name }), "ok", 2600);
    refreshOverlaysFromState();
  } catch (err) {
    st.saving = false;
    st.error = err.message;
    renderSettingsBody(false);
  }
}

async function viewSkill(id) {
  const st = ui.settings.skills;
  if (!id || st.loading) return;
  st.loading = id;
  st.error = "";
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("skills.get", { id: id });
    st.loading = "";
    st.detail = res && res.skill ? res.skill : null;
    renderSettingsBody(false);
  } catch (err) {
    st.loading = "";
    st.error = err.message;
    renderSettingsBody(false);
    toast(err.message, "err");
  }
}

async function toggleSkillFromSettings(id) {
  if (!id) return;
  try {
    await toggleSkill(id);
    if (ui.settings) renderSettingsBody(false);
  } catch (err) {
    toast(cleanErr(err), "err");
  }
}

/* ==========================================================================
   Appearance pane: language + themes
   ========================================================================== */

function appearancePaneHtml() {
  const curLang = normalizeLang(S.config.language);
  let langs = "";
  for (const l of LANG_META) {
    const active = curLang === l.id;
    langs += '<button class="lang-opt' + (active ? " active" : "") + '" type="button" data-action="lang-pick" data-lang="' + l.id + '" aria-pressed="' + (active ? "true" : "false") + '" title="' + esc(l.native) + '">' +
      '<span class="lang-flag" aria-hidden="true">' + flagSvg(l.id) + '</span>' +
      '<span class="lang-name">' + esc(l.native) + '</span>' +
      (active ? '<span class="lang-check">' + icon("check", 13) + '</span>' : '') +
    '</button>';
  }
  let cards = "";
  const themeList = [buildCustomTheme(customThemeBase())].concat(THEMES);
  for (const th of themeList) {
    const c = th.colors;
    const active = S.config.theme === th.id;
    const style = "--preview-bg:" + c.bg + ";--preview-panel:" + c.panel2 + ";--preview-text:" + c.text +
      ";--preview-accent:" + c.accent + ";--preview-user:" + c.userBubble + ";";
    cards += '<button class="theme-card' + (th.custom ? " custom-card" : "") + (active ? " active" : "") + '" type="button" data-action="theme-pick-card" data-theme="' + esc(th.id) + '" style="' + style + '" aria-pressed="' + (active ? "true" : "false") + '" title="' + esc(t("appearance.themeCardTitle", { name: th.name })) + '">' +
      '<div class="tp-chat">' +
        '<div class="tp-bubble"></div>' +
        '<div class="tp-line"></div>' +
        '<div class="tp-line short"></div>' +
        '<div class="tp-line accent"></div>' +
      '</div>' +
      '<div class="tp-swatches"><i style="background:' + c.bg + '"></i><i style="background:' + c.panel3 + '"></i><i style="background:' + c.accent + '"></i><i style="background:' + c.ok + '"></i><i style="background:' + c.danger + '"></i></div>' +
      '<div class="theme-card-meta"><span class="theme-card-name">' + esc(th.name) +
        (active ? '<span class="active-check">' + icon("check", 14) + '</span>' : '') + '</span>' +
        '<span class="theme-card-kind">' + esc(th.custom ? t("theme.customKind") : t(th.light ? "theme.light" : "theme.dark")) + '</span></div>' +
    '</button>';
  }
  const opacity = Math.max(55, Math.min(100, Math.round(Number(S.config.opacity) || 94)));
  const pct = Math.round((opacity - 55) / 45 * 100);
  const blur = Math.max(1, Math.min(30, Math.round(Number(S.config.blur) || 10)));
  const blurPct = Math.round((blur - 1) / 29 * 100);
  const editor = S.config.theme === "custom" ? customEditorHtml() : "";
  return '<div class="settings-pane">' +
    '<div class="pane-head"><h3>' + esc(t("appearance.title")) + '</h3></div>' +
    '<h4 class="settings-section-title">' + esc(t("appearance.langTitle")) + '</h4>' +
    '<div class="lang-grid">' + langs + '</div>' +
    '<h4 class="settings-section-title" style="margin-top:20px">' + esc(t("appearance.effectsTitle")) + '</h4>' +
    '<div class="sliders-grid">' +
      '<div class="opacity-card">' +
        '<div class="opacity-head"><span class="op-ico">' + icon("layers", 16) + '</span>' +
          '<div class="opacity-text"><b>' + esc(t("appearance.opacityLabel")) + '</b></div>' +
          '<span class="opacity-val" id="opacity-val">' + opacity + '%</span></div>' +
        '<input class="opacity-range" id="opacity-range" type="range" min="55" max="100" step="1" value="' + opacity + '" data-opacity-range style="--pct:' + pct + '%" aria-label="' + esc(t("appearance.opacityTitle")) + '">' +
        '<div class="opacity-scale"><span>55%</span><span>100%</span></div>' +
      '</div>' +
      '<div class="opacity-card">' +
        '<div class="opacity-head"><span class="op-ico">' + icon("image", 16) + '</span>' +
          '<div class="opacity-text"><b>' + esc(t("appearance.blurLabel")) + '</b></div>' +
          '<span class="opacity-val" id="blur-val">' + blur + ' px</span></div>' +
        '<input class="opacity-range" id="blur-range" type="range" min="1" max="30" step="1" value="' + blur + '" data-blur-range style="--pct:' + blurPct + '%" aria-label="' + esc(t("appearance.blurTitle")) + '">' +
        '<div class="opacity-scale"><span>1 px</span><span>30 px</span></div>' +
      '</div>' +
    '</div>' +
    '<div class="fx-toggles">' +
      appearanceToggleHtml("snow", !!S.config.snow, "snowflake", t("appearance.snowLabel"), t("appearance.snowDesc")) +
      appearanceToggleHtml("pets", S.config.pets !== false, "paw", t("appearance.petsLabel"), t("appearance.petsDesc")) +
    '</div>' +
    petPickerHtml() +
    '<h4 class="settings-section-title" style="margin-top:20px">' + esc(t("appearance.themeTitle")) + '</h4>' +
    '<div class="theme-grid">' + cards + '</div>' +
    editor +
  '</div>';
}

function appearanceToggleHtml(key, on, ico, label, desc) {
  return '<button class="fx-toggle' + (on ? " on" : "") + '" type="button" role="switch" aria-checked="' + (on ? "true" : "false") + '" data-action="' + key + '-toggle">' +
    '<span class="fx-toggle-ico">' + icon(ico, 17) + '</span>' +
    '<span class="fx-toggle-text"><b>' + esc(label) + '</b><small>' + esc(desc) + '</small></span>' +
    '<span class="fx-switch" aria-hidden="true"><span class="fx-knob"></span></span>' +
  '</button>';
}

const PET_CHOICES = [
  { id: "claude", nameKey: "pet.claude", descKey: "pet.claudeDesc" },
  { id: "bivir", nameKey: "pet.bivir", descKey: "pet.bivirDesc" },
];

function currentPetKind() {
  return normalizePetKind(S.config && S.config.pet);
}

function petPickerHtml() {
  if (!S.config || S.config.pets === false) return "";
  const cur = currentPetKind();
  let cards = "";
  for (const p of PET_CHOICES) {
    const active = cur === p.id;
    cards += '<button class="pet-choice' + (active ? " active" : "") + '" type="button" data-action="pet-pick" data-pet="' + p.id + '" aria-pressed="' + (active ? "true" : "false") + '">' +
      '<span class="pet-choice-art">' + petSvg(p.id) + '</span>' +
      '<span class="pet-choice-text"><b>' + esc(t(p.nameKey)) + '</b><small>' + esc(t(p.descKey)) + '</small></span>' +
      (active ? '<span class="pet-choice-check">' + icon("check", 12) + '</span>' : '') +
    '</button>';
  }
  return '<div class="pet-picker">' +
    '<div class="pet-picker-head"><b>' + esc(t("pet.pickTitle")) + '</b><span>' + esc(t("pet.pickHint")) + '</span></div>' +
    '<div class="pet-picker-grid">' + cards + '</div>' +
  '</div>';
}

async function pickPet(kind) {
  if (!S.config) return;
  const pet = normalizePetKind(kind);
  const prev = currentPetKind();
  if (prev === pet) return;
  S.config.pet = pet;
  applyPetsLayer();
  renderSettingsBody(false);
  focusEl('.pet-choice[data-pet="' + pet + '"]');
  try {
    const res = await Bivir.call("config.set_pet", { pet: pet });
    if (res && res.config) S.config = res.config;
    applyPetsLayer();
  } catch (err) {
    S.config.pet = prev;
    applyPetsLayer();
    renderSettingsBody(false);
    toast(localizeError(cleanErr(err)), "err");
  }
}

async function toggleSnow() {
  if (!S.config) return;
  const next = !S.config.snow;
  S.config.snow = next;
  applySnowLayer();
  renderSettingsBody(false);
  focusEl('.fx-toggle[data-action="snow-toggle"]');
  try {
    const res = await Bivir.call("config.set_snow", { enabled: next });
    if (res && res.config) S.config = res.config;
    applySnowLayer();
  } catch (err) {
    S.config.snow = !next;
    applySnowLayer();
    renderSettingsBody(false);
    toast(localizeError(cleanErr(err)), "err");
  }
}

async function togglePets() {
  if (!S.config) return;
  const next = !(S.config.pets !== false);
  S.config.pets = next;
  applyPetsLayer();
  renderSettingsBody(false);
  focusEl('.fx-toggle[data-action="pets-toggle"]');
  try {
    const res = await Bivir.call("config.set_pets", { enabled: next });
    if (res && res.config) S.config = res.config;
    applyPetsLayer();
  } catch (err) {
    S.config.pets = !next;
    applyPetsLayer();
    renderSettingsBody(false);
    toast(localizeError(cleanErr(err)), "err");
  }
}

/* ==========================================================================
   Custom theme editor: colors, background image / GIF, auto palette
   ========================================================================== */

const CUSTOM_COLOR_FIELDS = [
  { key: "bg", label: "theme.color.bg" },
  { key: "panel", label: "theme.color.panel" },
  { key: "text", label: "theme.color.text" },
  { key: "accent", label: "theme.color.accent" },
  { key: "accent2", label: "theme.color.accent2" },
  { key: "user_bubble", label: "theme.color.userBubble" },
  { key: "code_bg", label: "theme.color.codeBg" },
];

function customColorValue(key) {
  const ct = (S.config && S.config.custom_theme) || {};
  const def = CUSTOM_THEME_DEFAULTS;
  if (key === "user_bubble") return ct.user_bubble || def.userBubble;
  if (key === "code_bg") return ct.code_bg || def.codeBg;
  return ct[key] || def[key] || "#000000";
}

function customEditorHtml() {
  let fields = "";
  for (const f of CUSTOM_COLOR_FIELDS) {
    const val = customColorValue(f.key);
    fields += '<label class="color-field" title="' + esc(t(f.label)) + '">' +
      '<input class="color-input" type="color" value="' + esc(val) + '" data-custom-color="' + f.key + '" aria-label="' + esc(t(f.label)) + '">' +
      '<span class="color-text"><b>' + esc(t(f.label)) + '</b><small data-color-hex="' + f.key + '">' + esc(String(val).toUpperCase()) + '</small></span>' +
    '</label>';
  }
  const ct = (S.config && S.config.custom_theme) || {};
  const hasBg = !!ct.background_image;
  const bgName = ct.background_name || (hasBg ? t("theme.bgAdded") : "");
  const bgPanel = '<div class="bg-panel' + (hasBg ? " has-bg" : "") + '">' +
    '<div class="bg-preview" id="bg-preview">' +
      (hasBg ? "" : '<span class="bg-preview-empty">' + icon("image", 22) + '<span>' + esc(t("theme.bgEmpty")) + '</span></span>') +
    '</div>' +
    '<div class="bg-info">' +
      '<b class="bg-name">' + esc(hasBg ? bgName : t("theme.bgTitle")) + '</b>' +
      '<div class="bg-actions">' +
        (hasBg ? '<button class="btn small" type="button" data-action="custom-adapt">' + icon("sparkles", 13) + esc(t("theme.adapt")) + '</button>' : '') +
        '<button class="btn small' + (hasBg ? ' ghost' : ' primary-soft') + '" type="button" data-action="bg-choose">' + icon("upload", 13) + esc(hasBg ? t("theme.bgReplace") : t("theme.bgChoose")) + '</button>' +
        (hasBg ? '<button class="btn small ghost" type="button" data-action="bg-clear">' + icon("trash", 13) + esc(t("theme.bgRemove")) + '</button>' : '') +
      '</div>' +
    '</div>' +
    '<input type="file" id="bg-file" class="hidden" accept="image/png,image/jpeg,image/webp,image/gif,video/mp4,video/webm,.mp4,.webm">' +
  '</div>';
  return '<div class="custom-editor">' +
    '<div class="custom-editor-head">' +
      '<div><h4>' + icon("palette", 15) + esc(t("theme.customTitle")) + '</h4></div>' +
      '<button class="btn tiny ghost" type="button" data-action="custom-reset" title="' + esc(t("theme.resetTitle")) + '">' + icon("rotate-ccw", 13) + esc(t("theme.reset")) + '</button>' +
    '</div>' +
    '<div class="color-grid">' + fields + '</div>' +
    '<div class="custom-sub-title">' + esc(t("theme.bgTitle")) + '</div>' +
    bgPanel +
  '</div>';
}

function updateCustomCardPreview() {
  const card = document.querySelector('.theme-card[data-theme="custom"]');
  if (!card) return;
  const c = deriveCustomPalette(customThemeBase());
  card.style.setProperty("--preview-bg", c.bg);
  card.style.setProperty("--preview-panel", c.panel2);
  card.style.setProperty("--preview-text", c.text);
  card.style.setProperty("--preview-accent", c.accent);
  card.style.setProperty("--preview-user", c.userBubble);
  const sw = card.querySelectorAll(".tp-swatches i");
  if (sw.length >= 5) {
    sw[0].style.background = c.bg;
    sw[1].style.background = c.panel3;
    sw[2].style.background = c.accent;
    sw[3].style.background = c.ok;
    sw[4].style.background = c.danger;
  }
}

let blurSaveTimer = 0;

function previewBlur(value) {
  const n = Math.max(1, Math.min(30, Math.round(Number(value) || 10)));
  S.config.blur = n;
  applyBlur(n);
  const label = document.getElementById("blur-val");
  if (label) label.textContent = n + " px";
  const range = document.getElementById("blur-range");
  if (range) range.style.setProperty("--pct", Math.round((n - 1) / 29 * 100) + "%");
  if (blurSaveTimer) clearTimeout(blurSaveTimer);
  blurSaveTimer = setTimeout(function () {
    blurSaveTimer = 0;
    persistBlur(n);
  }, 90);
}

async function persistBlur(px) {
  try {
    const res = await Bivir.call("config.set_blur", { blur: px });
    if (res && res.config) S.config = res.config;
  } catch (err) {
    toast(err.message, "err");
  }
}

let customSaveTimer = 0;

function previewCustomColor(key, value) {
  const color = String(value || "").toLowerCase();
  if (!S.config.custom_theme) S.config.custom_theme = {};
  S.config.custom_theme[key] = color;
  const hexEl = document.querySelector('[data-color-hex="' + key + '"]');
  if (hexEl) hexEl.textContent = color.toUpperCase();
  const wasCustom = S.config.theme === "custom";
  if (!wasCustom) {
    S.config.theme = "custom";
    flashThemeTransition();
    applyTheme("custom");
    applyBackgroundLayer();
    if (bgFileName() && (!S.background.url || S.background.file !== bgFileName())) ensureBackgroundLoaded(false);
    renderTopbar();
    refreshOverlaysFromState();
    Bivir.call("config.set_theme", { theme: "custom" }).then(function (res) {
      if (res && res.config) {
        const localCt = S.config.custom_theme;
        S.config = res.config;
        S.config.custom_theme = localCt;
        applyTheme("custom");
        applyBackgroundLayer();
      }
    }).catch(function (err) { toast(err.message, "err"); });
  } else {
    applyTheme("custom");
  }
  updateCustomCardPreview();
  if (customSaveTimer) clearTimeout(customSaveTimer);
  customSaveTimer = setTimeout(function () {
    customSaveTimer = 0;
    persistCustomColors();
  }, 140);
}

function flushCustomColors() {
  if (customSaveTimer) {
    clearTimeout(customSaveTimer);
    customSaveTimer = 0;
  }
  persistCustomColors();
}

async function persistCustomColors() {
  const payload = {
    bg: customColorValue("bg"),
    panel: customColorValue("panel"),
    text: customColorValue("text"),
    accent: customColorValue("accent"),
    accent2: customColorValue("accent2"),
    user_bubble: customColorValue("user_bubble"),
    code_bg: customColorValue("code_bg"),
  };
  const localBg = S.config.custom_theme ? {
    background_image: S.config.custom_theme.background_image || "",
    background_name: S.config.custom_theme.background_name || "",
  } : null;
  const wantCustom = S.config.theme === "custom";
  try {
    const res = await Bivir.call("config.set_custom_theme", payload);
    if (res && res.config) {
      S.config = res.config;
      if (localBg) {
        S.config.custom_theme.background_image = localBg.background_image;
        S.config.custom_theme.background_name = localBg.background_name;
      }
      if (wantCustom) S.config.theme = "custom";
    }
  } catch (err) {
    toast(err.message, "err");
  }
}

function resetCustomThemeColors() {
  const def = CUSTOM_THEME_DEFAULTS;
  const ct = S.config.custom_theme || (S.config.custom_theme = {});
  ct.bg = def.bg;
  ct.panel = def.panel;
  ct.text = def.text;
  ct.accent = def.accent;
  ct.accent2 = def.accent2;
  ct.user_bubble = def.userBubble;
  ct.code_bg = def.codeBg;
  if (S.config.theme !== "custom") {
    S.config.theme = "custom";
    flashThemeTransition();
    Bivir.call("config.set_theme", { theme: "custom" }).catch(function () { /* ignore */ });
    renderTopbar();
  }
  applyTheme("custom");
  applyBackgroundLayer();
  renderSettingsBody(false);
  persistCustomColors();
  toast(t("toast.customReset"), "ok", 2000);
}

function readFileAsDataURL(file) {
  return new Promise(function (resolve, reject) {
    const reader = new FileReader();
    reader.onload = function () { resolve(String(reader.result || "")); };
    reader.onerror = function () { reject(new Error(t("theme.bgReadError"))); };
    reader.readAsDataURL(file);
  });
}

function colorDistance(a, b) {
  const ca = hexToRgb(a), cb = hexToRgb(b);
  const dr = ca.r - cb.r, dg = ca.g - cb.g, db = ca.b - cb.b;
  return Math.sqrt(dr * dr + dg * dg + db * db);
}

function boostAccent(hex) {
  const lum = luminance(hex);
  if (lum < 0.42) return mixHex(hex, "#ffffff", 0.28 + (0.42 - lum) * 0.45);
  if (lum > 0.82) return mixHex(hex, "#000000", 0.2);
  return hex;
}

function computePaletteFromPixels(data) {
  const buckets = new Map();
  let sumR = 0, sumG = 0, sumB = 0, lumSum = 0, count = 0;
  for (let i = 0; i < data.length; i += 4) {
    const a = data[i + 3];
    if (a < 48) continue;
    const r = data[i], g = data[i + 1], b = data[i + 2];
    sumR += r; sumG += g; sumB += b;
    lumSum += (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
    count++;
    const key = ((r >> 4) << 8) | ((g >> 4) << 4) | (b >> 4);
    let bk = buckets.get(key);
    if (!bk) { bk = { n: 0, r: 0, g: 0, b: 0 }; buckets.set(key, bk); }
    bk.n++; bk.r += r; bk.g += g; bk.b += b;
  }
  if (!count) return null;
  const avgColor = rgbToHex(sumR / count, sumG / count, sumB / count);
  const avgLum = lumSum / count;
  const list = [];
  for (const bk of buckets.values()) {
    const r = bk.r / bk.n, g = bk.g / bk.n, b = bk.b / bk.n;
    const max = Math.max(r, g, b), min = Math.min(r, g, b);
    const sat = max === 0 ? 0 : (max - min) / max;
    list.push({ hex: rgbToHex(r, g, b), n: bk.n, sat: sat, lum: (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255 });
  }
  list.sort(function (a, b) { return b.n - a.n; });
  const dominant = list.slice().sort(function (a, b) {
    return (b.n * 0.55 + b.sat * 42) - (a.n * 0.55 + a.sat * 42);
  })[0];
  const vibrant = list.filter(function (c) { return c.sat > 0.2 && c.lum > 0.14 && c.lum < 0.9; })
    .sort(function (a, b) {
      return (b.sat * 100 + Math.log2(1 + b.n) * 6) - (a.sat * 100 + Math.log2(1 + a.n) * 6);
    });
  const accent = vibrant.length ? boostAccent(vibrant[0].hex) : boostAccent(dominant.hex);
  let accent2 = "";
  if (vibrant.length > 1) {
    const cand = vibrant.find(function (c) { return c.hex !== vibrant[0].hex && colorDistance(c.hex, vibrant[0].hex) > 42; });
    if (cand) accent2 = boostAccent(cand.hex);
  }
  if (!accent2) accent2 = mixHex(accent, avgColor, 0.35);
  if (colorDistance(accent, accent2) < 28) accent2 = mixHex(accent, "#ffffff", 0.35);
  let bg, panel, text, userBubble, codeBg;
  if (avgLum > 0.58) {
    bg = mixHex(avgColor, "#ffffff", 0.66);
    panel = mixHex(avgColor, "#ffffff", 0.5);
    text = "#12161d";
    userBubble = mixHex(panel, accent, 0.2);
    codeBg = mixHex(panel, "#ffffff", 0.45);
  } else {
    bg = mixHex(avgColor, "#07090d", 0.62);
    panel = mixHex(avgColor, "#0b0e14", 0.46);
    text = "#f4f3ef";
    userBubble = mixHex(panel, accent, 0.22);
    codeBg = mixHex(bg, "#000000", 0.32);
  }
  return { bg: bg, panel: panel, text: text, accent: accent, accent2: accent2, user_bubble: userBubble, code_bg: codeBg };
}

function paletteFromImage(url) {
  return new Promise(function (resolve) {
    const img = new Image();
    // The UI lives in a null-origin document while backgrounds are served from
    // the loopback server; anonymous CORS keeps the canvas readable.
    img.crossOrigin = "anonymous";
    img.onload = function () {
      try {
        const size = 64;
        const canvas = document.createElement("canvas");
        canvas.width = size;
        canvas.height = size;
        const ctx = canvas.getContext("2d", { willReadFrequently: true });
        ctx.drawImage(img, 0, 0, size, size);
        const pixels = ctx.getImageData(0, 0, size, size).data;
        resolve(computePaletteFromPixels(pixels));
      } catch (_) {
        resolve(null);
      }
    };
    img.onerror = function () { resolve(null); };
    img.src = url;
  });
}

function paletteFromVideo(url) {
  return new Promise(function (resolve) {
    let done = false;
    let timer = 0;
    const v = document.createElement("video");
    const finish = function (val) {
      if (done) return;
      done = true;
      clearTimeout(timer);
      try { v.pause(); } catch (_) { /* ignore */ }
      try { v.removeAttribute("src"); v.load(); } catch (_) { /* ignore */ }
      resolve(val);
    };
    timer = setTimeout(function () { finish(combine()); }, 15000);
    // Anonymous CORS is required so drawImage()/getImageData() from the
    // null-origin UI document can read pixels served by the loopback server.
    v.crossOrigin = "anonymous";
    v.muted = true;
    v.playsInline = true;
    v.preload = "auto";

    const size = 64;
    const canvas = document.createElement("canvas");
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    const chunks = [];
    let total = 0;

    const grab = function () {
      try {
        ctx.drawImage(v, 0, 0, size, size);
        const data = ctx.getImageData(0, 0, size, size).data;
        if (data && data.length) {
          chunks.push(new Uint8ClampedArray(data));
          total += data.length;
        }
        return true;
      } catch (_) {
        return false;
      }
    };
    const combine = function () {
      if (!chunks.length) return null;
      const merged = new Uint8ClampedArray(total);
      let off = 0;
      for (const c of chunks) { merged.set(c, off); off += c.length; }
      return computePaletteFromPixels(merged);
    };

    v.onloadeddata = function () {
      if (done) return;
      // Always keep the first frame as a fallback even if seeking fails.
      if (!grab()) { finish(null); return; }
      const dur = v.duration;
      if (!isFinite(dur) || dur < 0.25) { finish(combine()); return; }
      const fractions = [0.18, 0.36, 0.55, 0.74, 0.9];
      let idx = 0;
      const next = function () {
        if (done) return;
        if (idx >= fractions.length) { finish(combine()); return; }
        const target = Math.max(0, Math.min(dur - 0.05, dur * fractions[idx]));
        idx++;
        let advanced = false;
        let seekTimer = 0;
        const onSeeked = function () {
          if (advanced || done) return;
          advanced = true;
          clearTimeout(seekTimer);
          v.removeEventListener("seeked", onSeeked);
          grab();
          next();
        };
        v.addEventListener("seeked", onSeeked);
        seekTimer = setTimeout(function () {
          if (advanced || done) return;
          advanced = true;
          v.removeEventListener("seeked", onSeeked);
          next();
        }, 1600);
        try {
          v.currentTime = target;
        } catch (_) {
          if (!advanced) {
            advanced = true;
            clearTimeout(seekTimer);
            v.removeEventListener("seeked", onSeeked);
            next();
          }
        }
      };
      next();
    };
    v.onerror = function () { finish(combine()); };
    v.src = url;
  });
}

function paletteFromBackground(url, kind) {
  return bgIsVideo(url, kind) ? paletteFromVideo(url) : paletteFromImage(url);
}

async function adaptColorsToBackground() {
  const bg = S.background || {};
  const url = bg.url;
  if (!url) {
    toast(t("theme.adaptNoBg"), "info");
    return;
  }
  const adapted = await paletteFromBackground(url, bg.kind);
  if (!adapted) {
    toast(t("theme.adaptFailed"), "err");
    return;
  }
  const ct = S.config.custom_theme || (S.config.custom_theme = {});
  Object.assign(ct, adapted);
  if (S.config.theme !== "custom") {
    S.config.theme = "custom";
    flashThemeTransition();
    Bivir.call("config.set_theme", { theme: "custom" }).catch(function () { /* ignore */ });
    renderTopbar();
  }
  applyTheme("custom");
  applyBackgroundLayer();
  if (ui.settings) renderSettingsBody(false);
  await persistCustomColors();
  toast(t("theme.adaptedToast"), "ok", 2400);
}

function backgroundFileIsVideo(file) {
  const type = String((file && file.type) || "").toLowerCase();
  if (/^video\//.test(type)) return true;
  if (/^image\//.test(type)) return false;
  return /\.(mp4|webm)$/i.test(String((file && file.name) || ""));
}

function backgroundFileAllowed(file, video) {
  const type = String((file && file.type) || "").toLowerCase();
  const name = String((file && file.name) || "").toLowerCase();
  const generic = !type || type === "application/octet-stream";
  if (video) return type === "video/mp4" || type === "video/webm" || (generic && /\.(mp4|webm)$/.test(name));
  return /^image\/(png|jpeg|webp|gif)$/.test(type) || (generic && /\.(png|jpe?g|webp|gif)$/.test(name));
}

async function uploadBackgroundFile(file) {
  if (!file) return;
  const video = backgroundFileIsVideo(file);
  if (!backgroundFileAllowed(file, video)) {
    toast(t("theme.bgBadType"), "err");
    return;
  }
  const maxBytes = video ? 50 * 1024 * 1024 : 12 * 1024 * 1024;
  if (file.size > maxBytes) {
    toast(t("theme.bgTooBig"), "err");
    return;
  }
  try {
    const dataUrl = await readFileAsDataURL(file);
    toast(t("theme.bgUploading"), "info", 1500);
    const res = await Bivir.call("background.set", { data_url: dataUrl, name: file.name || "background" });
    if (res && res.config) S.config = res.config;
    const ct = (res && res.config && res.config.custom_theme) || {};
    let url = (res && res.url) || "";
    if (!url) {
      await ensureBackgroundLoaded(true);
      url = S.background.url || "";
    }
    S.background = {
      url: url,
      name: ct.background_name || file.name || "",
      file: ct.background_image || bgFileName(),
      kind: (res && res.kind) || (video ? "video" : "image"),
      pending: false,
    };
    applyBackgroundLayer();
    let switched = false;
    if (S.config.theme !== "custom") {
      S.config.theme = "custom";
      switched = true;
      flashThemeTransition();
      applyTheme("custom");
      Bivir.call("config.set_theme", { theme: "custom" }).then(function (r) {
        if (r && r.config) {
          const keep = S.config.custom_theme;
          S.config = r.config;
          S.config.custom_theme = Object.assign({}, r.config.custom_theme, keep ? { background_image: keep.background_image, background_name: keep.background_name } : {});
        }
      }).catch(function () { /* ignore */ });
    } else {
      applyTheme("custom");
    }
    applyBackgroundLayer();
    if (switched) renderTopbar();
    renderSettingsBody(false);
    const adapted = await paletteFromBackground(S.background.url, S.background.kind);
    if (adapted) {
      const ct = S.config.custom_theme || (S.config.custom_theme = {});
      Object.assign(ct, adapted);
      applyTheme("custom");
      await persistCustomColors();
      if (ui.settings) renderSettingsBody(false);
    }
    toast(t(adapted ? "toast.bgAdded" : "theme.bgAdded"), "ok", adapted ? 2800 : 2400);
  } catch (err) {
    toast(localizeError(cleanErr(err)), "err");
  }
}

async function clearCustomBackground() {
  try {
    const res = await Bivir.call("background.clear");
    if (res && res.config) {
      const keep = S.config.custom_theme ? S.config.custom_theme.background_image : "";
      S.config = res.config;
      void keep;
    }
    S.background = { url: "", name: "", file: "", kind: "", pending: false };
    applyBackgroundLayer();
    if (ui.settings) renderSettingsBody(false);
    toast(t("toast.bgRemoved"), "ok", 2200);
  } catch (err) {
    toast(err.message, "err");
  }
}

function afterBaseModalsRendered() {
  const prev = document.getElementById("bg-preview");
  if (!prev) return;
  const apply = function (bg) {
    const el = document.getElementById("bg-preview");
    if (!el || !bg || !bg.url) return;
    if (bgIsVideo(bg.url, bg.kind)) {
      el.style.backgroundImage = "";
      el.innerHTML = "";
      const v = document.createElement("video");
      v.className = "bg-preview-video";
      v.muted = true;
      v.loop = true;
      v.playsInline = true;
      v.autoplay = true;
      v.preload = "auto";
      v.setAttribute("muted", "");
      v.setAttribute("playsinline", "");
      v.setAttribute("aria-hidden", "true");
      v.src = bg.url;
      el.appendChild(v);
      if (prefersReducedMotion()) {
        try { v.pause(); } catch (_) { /* ignore */ }
      } else {
        try {
          const p = v.play();
          if (p && p.catch) p.catch(function () { /* ignore */ });
        } catch (_) { /* ignore */ }
      }
      el.classList.add("show");
    } else {
      el.style.backgroundImage = 'url("' + bg.url.replace(/"/g, "%22") + '")';
      el.classList.add("show");
      el.innerHTML = "";
    }
  };
  if (S.background && S.background.url && S.background.file === bgFileName()) {
    apply(S.background);
  } else if (bgFileName()) {
    ensureBackgroundLoaded(false).then(function (url) { if (url) apply(S.background); });
  }
}

let opacitySaveTimer = 0;

function previewOpacity(value) {
  const percent = Math.max(55, Math.min(100, Math.round(Number(value) || 94)));
  S.config.opacity = percent;
  const label = document.getElementById("opacity-val");
  if (label) label.textContent = percent + "%";
  const range = document.getElementById("opacity-range");
  if (range) range.style.setProperty("--pct", Math.round((percent - 55) / 45 * 100) + "%");
  if (opacitySaveTimer) clearTimeout(opacitySaveTimer);
  opacitySaveTimer = setTimeout(function () {
    opacitySaveTimer = 0;
    persistOpacity(percent);
  }, 90);
}

async function persistOpacity(percent) {
  try {
    const res = await Bivir.call("config.set_opacity", { opacity: percent });
    if (res && res.config) S.config = res.config;
  } catch (err) {
    toast(err.message, "err");
  }
}

/* ==========================================================================
   Jailbreaks pane: global system-prompt presets, with GitHub search
   ========================================================================== */

function jbState() {
  return ui.settings && ui.settings.jailbreaks ? ui.settings.jailbreaks : null;
}

function jbGhState() {
  return ui.settings && ui.settings.jailbreaks ? ui.settings.jailbreaks.github : null;
}

function jailbreakSourceLabel(jb) {
  const key = "jailbreaks.src." + jb.source;
  const s = t(key);
  if (s !== key) return s;
  return jb.source_label || jb.source || "";
}

function jailbreaksPaneHtml() {
  const st = ui.settings.jailbreaks;
  const editing = st.createOpen;
  const ghOpen = !!(st.github && st.github.open);
  let html = '<div class="settings-pane">';
  html += '<div class="pane-head"><h3>' + esc(t("jailbreaks.title")) + '</h3>' +
    '<div class="skills-head-actions">' +
      '<button class="btn' + (ghOpen ? ' primary-soft' : '') + '" type="button" data-action="jb-gh-toggle" aria-pressed="' + (ghOpen ? "true" : "false") + '">' + icon("github", 15) + esc(t("jailbreaks.github.button")) + '</button>' +
      '<button class="btn' + (editing ? '' : ' primary') + '" type="button" data-action="jailbreak-create-open">' + icon(editing ? "chevron-up" : "plus", 15) + esc(t("jailbreaks.createBtn")) + '</button>' +
    '</div></div>';

  if (ghOpen) html += jailbreaksGhPaneHtml(st.github);

  if (editing) {
    const f = st.form;
    html += '<div class="create-form">' +
      '<h4>' + icon("unlock", 15) + esc(t("jailbreaks.newTitle")) + '</h4>' +
      (st.error ? '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(st.error) + '</span></div>' : '') +
      '<div class="field"><label for="jb-name">' + esc(t("jailbreaks.nameLabel")) + '</label>' +
        '<input class="input" id="jb-name" type="text" data-jb-field="name" value="' + esc(f.name) + '" placeholder="' + esc(t("jailbreaks.namePh")) + '" autocomplete="off" aria-label="' + esc(t("jailbreaks.nameLabel")) + '"></div>' +
      '<div class="field"><label for="jb-scope">' + esc(t("jailbreaks.scopeLabel")) + '</label>' +
        '<select class="select" id="jb-scope" data-jb-field="scope">' +
          '<option value="workspace"' + (f.scope === "workspace" ? " selected" : "") + '>' + esc(t("jailbreaks.scopeWorkspace")) + '</option>' +
          '<option value="personal"' + (f.scope === "personal" ? " selected" : "") + '>' + esc(t("jailbreaks.scopePersonal")) + '</option>' +
        '</select></div>' +
      '<div class="field"><label for="jb-content">' + esc(t("jailbreaks.contentLabel")) + '</label>' +
        '<textarea class="textarea" id="jb-content" data-jb-field="content" rows="7" placeholder="' + esc(t("jailbreaks.contentPh")) + '" spellcheck="false" aria-label="' + esc(t("jailbreaks.contentLabel")) + '">' + esc(f.content) + '</textarea></div>' +
      '<div class="row"><button class="btn primary" type="button" data-action="jailbreak-create-submit"' + (st.saving ? ' disabled' : '') + '>' +
        icon(st.saving ? "loader" : "check", 15, st.saving ? "spin" : "") + esc(st.saving ? t("jailbreaks.creating") : t("jailbreaks.createSubmit")) + '</button>' +
        '<button class="btn ghost" type="button" data-action="jailbreak-create-cancel"' + (st.saving ? ' disabled' : '') + '>' + esc(t("common.cancel")) + '</button></div>' +
    '</div>';
  }

  if (st.detail) {
    const d = st.detail;
    const on = !!d.active;
    html += '<div class="skill-detail-box jb-detail-box">' +
      '<div class="skill-detail-head">' +
        '<span class="skill-ico">' + icon("unlock", 15) + '</span>' +
        '<span class="grow">' + esc(d.name) + '</span>' +
        '<span class="skill-src' + (d.editable ? " editable" : "") + '">' + esc(jailbreakSourceLabel(d)) + '</span>' +
        '<button class="btn tiny' + (on ? '' : ' primary-soft') + '" type="button" data-action="jailbreak-toggle" data-id="' + esc(d.id) + '">' + icon(on ? "minus" : "check", 13) + esc(on ? t("jailbreaks.disableBtn") : t("jailbreaks.enableBtn")) + '</button>' +
        '<button class="icon-btn" type="button" data-action="jailbreak-detail-close" title="' + esc(t("jailbreaks.detailClose")) + '" aria-label="' + esc(t("jailbreaks.detailClose")) + '">' + icon("x", 15) + '</button>' +
      '</div>' +
      '<div class="skill-path" style="margin:0 0 9px">' + esc(d.file || "") + '</div>' +
      '<div class="md">' + (d.body ? BivirMD.render(d.body) : '<span class="field-hint">' + esc(t("jailbreaks.detailEmpty")) + '</span>') + '</div>' +
    '</div>';
  }

  const list = Array.isArray(S.jailbreaks) ? S.jailbreaks : [];
  if (!list.length) {
    html += '<div class="skills-empty"><b>' + esc(t("jailbreaks.emptyTitle")) + '</b></div>';
  } else {
    html += '<div class="skill-list">';
    for (const jb of list) {
      const on = !!jb.active;
      const loading = st.loading === jb.id;
      html += '<div class="skill-row jb-row' + (on ? " active" : "") + '">' +
        '<span class="skill-ico jb-ico">' + icon("unlock", 15) + '</span>' +
        '<div class="skill-info">' +
          '<div class="skill-name-row"><span class="skill-name">' + esc(jb.name) + '</span>' +
            '<span class="skill-src' + (jb.editable ? " editable" : "") + '">' + esc(jailbreakSourceLabel(jb)) + '</span>' +
            (on ? '<span class="skill-attached jb-active-tag">' + icon("check", 12) + esc(t("jailbreaks.activeTag")) + '</span>' : '') +
          '</div>' +
          (jb.file ? '<div class="skill-path">' + esc(jb.file) + '</div>' : '') +
        '</div>' +
        '<div class="skill-actions">' +
          '<button class="btn tiny" type="button" data-action="jailbreak-view" data-id="' + esc(jb.id) + '"' + (loading ? ' disabled' : '') + '>' + icon(loading ? "loader" : "eye", 13, loading ? "spin" : "") + esc(t("jailbreaks.openBtn")) + '</button>' +
          '<button class="btn tiny' + (on ? '' : ' primary-soft') + '" type="button" data-action="jailbreak-toggle" data-id="' + esc(jb.id) + '">' + icon(on ? "minus" : "check", 13) + esc(on ? t("jailbreaks.disableBtn") : t("jailbreaks.enableBtn")) + '</button>' +
          (jb.editable ? '<button class="btn tiny ghost" type="button" data-action="jailbreak-delete" data-id="' + esc(jb.id) + '" title="' + esc(t("jailbreaks.deleteBtn")) + '" aria-label="' + esc(t("jailbreaks.deleteBtn")) + '">' + icon("trash", 13) + '</button>' : '') +
        '</div>' +
      '</div>';
    }
    html += '</div>';
  }
  html += '</div>';
  return html;
}

function jailbreaksGhPaneHtml(gh) {
  const scope = gh.scope === "workspace" ? "workspace" : "personal";
  let html = '<div class="skills-gh jb-gh">' +
    '<div class="skills-gh-head">' +
      '<span class="gh-ico">' + icon("github", 16) + '</span>' +
      '<div class="gh-head-text"><b>' + esc(t("jailbreaks.github.title")) + '</b></div>' +
      '<label class="gh-scope"><span>' + esc(t("jailbreaks.github.scope")) + '</span>' +
        '<select class="select gh-scope-select" data-jbgh-field="scope" aria-label="' + esc(t("jailbreaks.github.scope")) + '">' +
          '<option value="personal"' + (scope === "personal" ? " selected" : "") + '>' + esc(t("jailbreaks.github.scopePersonal")) + '</option>' +
          '<option value="workspace"' + (scope === "workspace" ? " selected" : "") + '>' + esc(t("jailbreaks.github.scopeWorkspace")) + '</option>' +
        '</select></label>' +
    '</div>' +
    '<div class="gh-search-row">' +
      '<div class="gh-search-box">' + icon("search", 15) +
        '<input class="input" id="gh-jb-query" type="text" data-jbgh-field="query" value="' + esc(gh.query || "") + '" placeholder="' + esc(t("jailbreaks.github.searchPh")) + '" autocomplete="off" spellcheck="false" aria-label="' + esc(t("jailbreaks.github.searchAria")) + '">' +
      '</div>' +
      '<button class="btn primary-soft" type="button" data-action="jb-search"' + (gh.loading ? ' disabled' : '') + '>' +
        icon(gh.loading ? "loader" : "search", 15, gh.loading ? "spin" : "") + esc(gh.loading ? t("jailbreaks.github.searching") : t("jailbreaks.github.find")) + '</button>' +
    '</div>';

  if (gh.error) {
    html += '<div class="form-error gh-error" role="alert">' + icon("alert", 15) + '<span>' + esc(gh.error) + '</span></div>';
  }
  if (gh.activeRepo) {
    html += jailbreaksGhRepoHtml(gh);
  } else if (gh.loading && !gh.repos.length) {
    html += '<div class="gh-loading">' + icon("loader", 16, "spin") + '<span>' + esc(t("jailbreaks.github.searching")) + '</span></div>';
  } else if (gh.searched && !gh.repos.length) {
    if (!gh.error) html += '<div class="gh-empty">' + icon("github", 20) + '<span>' + esc(t("jailbreaks.github.nothing")) + '</span></div>';
  } else if (gh.repos.length) {
    html += '<div class="gh-repos">';
    for (const r of gh.repos) {
      const topics = Array.isArray(r.topics) ? r.topics.slice(0, 4) : [];
      html += '<div class="gh-repo">' +
        '<div class="gh-repo-main">' +
          '<div class="gh-repo-top">' +
            '<span class="gh-repo-name">' + icon("github", 14) + '<span>' + esc(r.full_name) + '</span></span>' +
            (r.stars ? '<span class="gh-stars" title="GitHub stars">' + icon("star", 12) + esc(fmtStarCount(r.stars)) + '</span>' : '') +
          '</div>' +
          (topics.length ? '<div class="gh-topics">' + topics.map(function (tp) { return '<span class="gh-topic">' + esc(tp) + '</span>'; }).join("") + '</div>' : '') +
        '</div>' +
        '<div class="gh-repo-actions">' +
          '<button class="btn tiny primary-soft" type="button" data-action="jb-repo-open" data-repo="' + esc(r.full_name) + '" data-ref="' + esc(r.default_branch || "") + '">' + icon("list-tree", 13) + esc(t("jailbreaks.github.open")) + '</button>' +
          '<button class="icon-btn" type="button" data-action="open-url" data-url="' + esc(r.html_url || ("https://github.com/" + r.full_name)) + '" title="' + esc(t("jailbreaks.github.openOnGithub")) + '" aria-label="' + esc(t("jailbreaks.github.openOnGithub")) + '">' + icon("external", 14) + '</button>' +
        '</div>' +
      '</div>';
    }
    html += '</div>';
  }
  html += '</div>';
  return html;
}

function jailbreaksGhPreviewHtml(pv) {
  if (!pv) return "";
  let inner;
  if (pv.loading) {
    inner = '<div class="gh-loading">' + icon("loader", 15, "spin") + '<span>' + esc(t("jailbreaks.github.previewLoading")) + '</span></div>';
  } else if (pv.error) {
    inner = '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(pv.error) + '</span></div>';
  } else if (!pv.body) {
    inner = '<div class="field-hint">' + esc(t("jailbreaks.github.previewEmpty")) + '</div>';
  } else {
    inner = '<div class="md">' + BivirMD.render(pv.body) + '</div>';
  }
  return '<div class="gh-preview">' + inner + '</div>';
}

function jailbreaksGhRepoHtml(gh) {
  const ar = gh.activeRepo;
  const files = Array.isArray(ar.jailbreaks) ? ar.jailbreaks : [];
  let html = '<div class="gh-repo-view">' +
    '<div class="gh-repo-view-head">' +
      '<button class="btn tiny ghost" type="button" data-action="jb-repo-close">' + icon("arrow-left", 13) + esc(t("jailbreaks.github.back")) + '</button>' +
      '<span class="gh-repo-view-name">' + icon("github", 14) + '<span>' + esc(ar.repo) + '</span></span>' +
      '<span class="gh-repo-view-count">' + (ar.loading ? "" : esc(tp("jailbreaks.github.count", files.length, { n: fmtInt(files.length) }))) + '</span>' +
      '<button class="btn tiny ghost" type="button" data-action="open-url" data-url="' + esc(ar.html_url || ("https://github.com/" + ar.repo)) + '" title="' + esc(t("jailbreaks.github.openOnGithub")) + '">' + icon("external", 13) + esc(t("jailbreaks.github.openOnGithub")) + '</button>' +
    '</div>';
  if (ar.loading) {
    return html + '<div class="gh-loading">' + icon("loader", 16, "spin") + '<span>' + esc(t("jailbreaks.github.loadingRepo")) + '</span></div></div>';
  }
  if (ar.error) {
    return html + '<div class="form-error">' + icon("alert", 15) + '<span>' + esc(ar.error) + '</span></div></div>';
  }
  const installedList = Array.isArray(S.jailbreaks) ? S.jailbreaks : [];
  if (!files.length) {
    return html + '<div class="gh-empty">' + icon("github", 20) + '<span>' + esc(t("jailbreaks.github.noJailbreaks")) + '</span></div></div>';
  }
  html += '<div class="gh-skills">';
  for (const jb of files) {
    const installed = installedList.some(function (x) { return x.id === jb.id; });
    const installing = gh.installing === jb.path;
    const previewOpen = gh.preview && gh.preview.path === jb.path;
    html += '<div class="gh-skill' + (installed ? " installed" : "") + '">' +
      '<div class="gh-skill-main">' +
        '<div class="gh-skill-top">' +
          '<span class="gh-skill-name">' + esc(jb.name) + '</span>' +
          (jb.path ? '<span class="gh-skill-path">' + esc(jb.path) + '</span>' : '') +
        '</div>' +
      '</div>' +
      '<div class="gh-skill-actions">' +
        '<button class="btn tiny ghost" type="button" data-action="jb-preview" data-path="' + esc(jb.path) + '">' + icon(previewOpen ? "chevron-up" : "eye", 13) + esc(previewOpen ? t("jailbreaks.github.hidePreview") : t("jailbreaks.github.preview")) + '</button>' +
        (installed
          ? '<span class="gh-installed-badge">' + icon("check", 13) + esc(t("jailbreaks.github.installed")) + '</span>'
          : '<button class="btn tiny primary-soft" type="button" data-action="jb-install" data-path="' + esc(jb.path) + '"' + (gh.installing ? ' disabled' : '') + '>' + icon(installing ? "loader" : "download", 13, installing ? "spin" : "") + esc(installing ? t("jailbreaks.github.installing") : t("jailbreaks.github.install")) + '</button>') +
        (jb.html_url ? '<button class="icon-btn" type="button" data-action="open-url" data-url="' + esc(jb.html_url) + '" title="' + esc(t("jailbreaks.github.openOnGithub")) + '" aria-label="' + esc(t("jailbreaks.github.openOnGithub")) + '">' + icon("external", 14) + '</button>' : '') +
      '</div>' +
    '</div>';
    if (previewOpen) html += jailbreaksGhPreviewHtml(gh.preview);
  }
  html += '</div></div>';
  return html;
}

async function jbSearch() {
  const gh = jbGhState();
  if (!gh || gh.loading) return;
  gh.loading = true;
  gh.error = "";
  gh.activeRepo = null;
  gh.preview = null;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("jailbreaks.github_search", { query: String(gh.query || "").trim() });
    if (jbGhState() !== gh) return;
    gh.loading = false;
    gh.searched = true;
    gh.repos = res && Array.isArray(res.repos) ? res.repos : [];
    renderSettingsBody(false);
  } catch (err) {
    if (jbGhState() !== gh) return;
    gh.loading = false;
    gh.searched = true;
    gh.repos = [];
    gh.error = err.message;
    renderSettingsBody(false);
  }
}

async function jbOpenRepo(repo, ref) {
  const gh = jbGhState();
  if (!gh || !repo) return;
  gh.error = "";
  gh.preview = null;
  const active = { repo: repo, ref: ref || "", html_url: "https://github.com/" + repo, loading: true, error: "", jailbreaks: [] };
  gh.activeRepo = active;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("jailbreaks.github_repo", { repo: repo, ref: ref || "" });
    if (jbGhState() !== gh || gh.activeRepo !== active) return;
    active.loading = false;
    active.ref = (res && res.ref) || ref || "";
    active.html_url = (res && res.repo && res.repo.html_url) || active.html_url;
    active.jailbreaks = res && Array.isArray(res.jailbreaks) ? res.jailbreaks : [];
    renderSettingsBody(false);
  } catch (err) {
    if (jbGhState() !== gh || gh.activeRepo !== active) return;
    active.loading = false;
    active.error = err.message;
    renderSettingsBody(false);
  }
}

async function jbPreview(path) {
  const gh = jbGhState();
  if (!gh || !gh.activeRepo || !path) return;
  if (gh.preview && gh.preview.path === path) {
    gh.preview = null;
    renderSettingsBody(false);
    return;
  }
  const pv = { path: path, loading: true, error: "", name: "", body: "", html_url: "" };
  gh.preview = pv;
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("jailbreaks.github_preview", { repo: gh.activeRepo.repo, ref: gh.activeRepo.ref || "", path: path });
    if (jbGhState() !== gh || gh.preview !== pv) return;
    const jb = (res && res.jailbreak) || {};
    pv.loading = false;
    pv.name = jb.name || "";
    pv.body = jb.body || "";
    pv.html_url = jb.html_url || "";
    renderSettingsBody(false);
  } catch (err) {
    if (jbGhState() !== gh || gh.preview !== pv) return;
    pv.loading = false;
    pv.error = err.message;
    renderSettingsBody(false);
  }
}

async function jbInstall(path) {
  const gh = jbGhState();
  const st = jbState();
  if (!gh || !st || !gh.activeRepo || !path || gh.installing) return;
  const repo = gh.activeRepo.repo;
  const ref = gh.activeRepo.ref || "";
  gh.installing = path;
  gh.error = "";
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("jailbreaks.github_install", { repo: repo, ref: ref, path: path, scope: gh.scope || "personal" });
    if (res && Array.isArray(res.jailbreaks)) S.jailbreaks = res.jailbreaks;
    if (jbGhState() === gh) {
      gh.installing = "";
      if (res && res.jailbreak && jbState()) jbState().detail = res.jailbreak;
      renderSettingsBody(false);
    }
    refreshOverlaysFromState();
    toast(t("jailbreaks.github.installedToast", { name: res && res.jailbreak ? res.jailbreak.name : "" }), "ok", 2600);
  } catch (err) {
    if (jbGhState() === gh) {
      gh.installing = "";
      gh.error = err.message;
      renderSettingsBody(false);
    }
    toast(err.message, "err");
  }
}

function openJailbreakCreate() {
  const st = jbState();
  if (!st) return;
  st.createOpen = true;
  st.error = "";
  renderSettingsBody(false);
  focusEl("#jb-name");
}

function cancelJailbreakCreate() {
  const st = jbState();
  if (!st) return;
  st.createOpen = false;
  st.error = "";
  renderSettingsBody(false);
}

async function createJailbreakFromForm() {
  const st = jbState();
  if (!st || st.saving) return;
  const f = st.form;
  if (!String(f.name || "").trim()) {
    st.error = t("jailbreaks.errName");
    renderSettingsBody(false);
    focusEl("#jb-name");
    return;
  }
  if (!String(f.content || "").trim()) {
    st.error = t("jailbreaks.errContent");
    renderSettingsBody(false);
    focusEl("#jb-content");
    return;
  }
  st.saving = true;
  st.error = "";
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("jailbreaks.create", {
      name: f.name, description: f.description, content: f.content, scope: f.scope || "workspace",
    });
    if (res && Array.isArray(res.jailbreaks)) S.jailbreaks = res.jailbreaks;
    st.saving = false;
    st.createOpen = false;
    st.form = { name: "", description: "", content: "", scope: "workspace" };
    st.detail = res && res.jailbreak ? res.jailbreak : null;
    renderSettingsBody(false);
    refreshOverlaysFromState();
    toast(t("jailbreaks.toast.created", { name: res && res.jailbreak ? res.jailbreak.name : f.name }), "ok", 2600);
  } catch (err) {
    st.saving = false;
    st.error = err.message;
    renderSettingsBody(false);
  }
}

async function viewJailbreak(id) {
  const st = jbState();
  if (!st || !id || st.loading) return;
  st.loading = id;
  st.error = "";
  renderSettingsBody(false);
  try {
    const res = await Bivir.call("jailbreaks.get", { id: id });
    st.loading = "";
    st.detail = res && res.jailbreak ? res.jailbreak : null;
    renderSettingsBody(false);
  } catch (err) {
    st.loading = "";
    st.error = err.message;
    renderSettingsBody(false);
    toast(err.message, "err");
  }
}

async function toggleJailbreak(id) {
  if (!id) return;
  const cur = (S.jailbreaks || []).find(function (x) { return x.id === id; });
  const want = cur ? !cur.active : undefined;
  try {
    const res = await Bivir.call("jailbreaks.toggle", { id: id, active: want });
    if (res && Array.isArray(res.jailbreaks)) S.jailbreaks = res.jailbreaks;
    if (res && res.config) S.config = res.config;
    const st = jbState();
    if (st) {
      if (st.detail && st.detail.id === id && res && res.jailbreak) st.detail = res.jailbreak;
      if (ui.settings && ui.settings.tab === "jailbreaks") renderSettingsBody(false);
    }
    const now = (S.jailbreaks || []).find(function (x) { return x.id === id; });
    const name = (now && now.name) || (cur && cur.name) || id;
    toast(t(now && now.active ? "jailbreaks.toast.enabled" : "jailbreaks.toast.disabled", { name: name }), "ok", 2200);
  } catch (err) {
    toast(err.message, "err");
  }
}

/* ==========================================================================
   About pane
   ========================================================================== */

function aboutPaneHtml() {
  const app = S.app || {};
  const rows = [
    { key: t("about.version"), val: app.version || "—", mono: true, copy: app.version || "" },
    { key: t("about.workspace"), val: app.workspace || "—", mono: true, copy: app.workspace || "" },
    { key: t("about.dataDir"), val: app.data_dir || "—", mono: true, copy: app.data_dir || "" },
    { key: t("about.configPath"), val: app.config_path || "—", mono: true, copy: app.config_path || "" },
    { key: t("about.platform"), val: app.platform === "windows" ? "Windows · WebView2" : (app.platform || "—"), mono: false, copy: "" },
  ];
  let rowsHtml = "";
  for (const r of rows) {
    rowsHtml += '<div class="about-row"><span class="about-key">' + esc(r.key) + '</span>' +
      '<span class="about-val' + (r.mono ? " mono" : "") + '">' + esc(r.val) + '</span>' +
      (r.copy ? '<button class="icon-btn" type="button" data-action="copy-text" data-text="' + esc(r.copy) + '" title="' + esc(t("common.copy")) + '" aria-label="' + esc(t("about.copyAria", { key: r.key })) + '">' + icon("copy", 14) + '</button>' : '') +
    '</div>';
  }
  const keys = [
    ["Ctrl N", t("about.keys.newChat")], ["Ctrl P", t("about.keys.models")], ["Ctrl K", t("about.keys.palette")],
    ["Ctrl ,", t("about.keys.settings")], ["Ctrl B", t("about.keys.sidebar")], ["Enter", t("about.keys.send")],
    ["Shift Enter", t("about.keys.newline")], ["Esc", t("about.keys.esc")],
  ];
  let keysHtml = "";
  for (const k of keys) keysHtml += '<div class="keys-item"><kbd>' + esc(k[0]) + '</kbd><span class="keys-label">' + esc(k[1]) + '</span></div>';
  return '<div class="settings-pane">' +
    '<div class="about-top"><span class="about-logo">' + logoGlyph(48) + '</span>' +
      '<div><h3>bivir code</h3></div></div>' +
    '<div class="about-card">' + rowsHtml + '</div>' +
    '<div class="about-card"><div id="about-update">' + aboutUpdateHtml() + '</div></div>' +
    '<h4 class="settings-section-title">' + esc(t("about.shortcuts")) + '</h4>' +
    '<div class="about-card"><div class="keys-grid">' + keysHtml + '</div></div>' +
  '</div>';
}

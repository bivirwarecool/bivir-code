// Built-in color themes. Each theme is a complete palette; the UI derives
// hover/line/soft colors from these through color-mix() in app.css.
const THEMES = [
  {
    id: "foundry", name: "Foundry", light: false,
    colors: {
      bg: "#0b0f11", panel: "#0e1315", panel2: "#141b1e", panel3: "#1b2428", panel4: "#233035",
      text: "#eae8e2", textSub: "#b8bfbb", muted: "#808b89", faint: "#55605f",
      accent: "#f2b45c", accent2: "#ffd28c", accentInk: "#1c1305",
      ok: "#8fd0a0", warn: "#f2b45c", danger: "#f0796b", info: "#83b8d6",
      userBubble: "#182226", codeBg: "#080b0d", codeHead: "#0c1113",
      key: "#e9b26c", str: "#a9c99a", num: "#e0906f", com: "#5c6b6c",
      fn: "#8fc0dd", type: "#d9c68a", op: "#9aa6a4", vr: "#dfe4e0", tag: "#d9987a", attr: "#a9c99a",
    },
  },
  {
    id: "midnight", name: "Midnight", light: false,
    colors: {
      bg: "#070b16", panel: "#0a1020", panel2: "#101a30", panel3: "#17233d", panel4: "#1f2f50",
      text: "#e7ecf7", textSub: "#b3bfd8", muted: "#7b88a6", faint: "#4f5b78",
      accent: "#6d9bff", accent2: "#9cbcff", accentInk: "#06122e",
      ok: "#6fd3a4", warn: "#f0bd6a", danger: "#f07f8f", info: "#6d9bff",
      userBubble: "#131f3a", codeBg: "#050914", codeHead: "#091020",
      key: "#8fb0ff", str: "#8fd6b6", num: "#f0a878", com: "#4e5c7c",
      fn: "#c3a0ff", type: "#7fd0e8", op: "#9fb0d0", vr: "#dfe7f7", tag: "#f0859a", attr: "#8fd6b6",
    },
  },
  {
    id: "ember", name: "Ember", light: false,
    colors: {
      bg: "#120d0a", panel: "#17110d", panel2: "#1f1712", panel3: "#2a1f18", panel4: "#362920",
      text: "#f2e8df", textSub: "#c4b3a4", muted: "#8d7b6d", faint: "#5e5046",
      accent: "#ff8a4c", accent2: "#ffac7d", accentInk: "#231005",
      ok: "#a3c98f", warn: "#ffb35c", danger: "#ff6b6b", info: "#8fb4d9",
      userBubble: "#241913", codeBg: "#0c0806", codeHead: "#120c09",
      key: "#ff9a66", str: "#b7cf9a", num: "#f2b26a", com: "#6a594e",
      fn: "#e8c07a", type: "#e0a35c", op: "#b09a8a", vr: "#ede1d6", tag: "#ff8a6b", attr: "#b7cf9a",
    },
  },
  {
    id: "plum", name: "Plum", light: false,
    colors: {
      bg: "#0f0b16", panel: "#140f1d", panel2: "#1b1427", panel3: "#251c35", panel4: "#312545",
      text: "#ece6f5", textSub: "#bcb0d0", muted: "#877b9c", faint: "#595070",
      accent: "#c79bf5", accent2: "#ddbcfb", accentInk: "#1b0f2b",
      ok: "#8fd6b0", warn: "#f2bf72", danger: "#f27b9b", info: "#8fb8f0",
      userBubble: "#21182f", codeBg: "#0a0710", codeHead: "#100b19",
      key: "#cba6f7", str: "#a6d9b0", num: "#f2b27a", com: "#5d5375",
      fn: "#8fc4f0", type: "#f0c674", op: "#a99cbd", vr: "#e6dff2", tag: "#f28ba8", attr: "#a6d9b0",
    },
  },
  {
    id: "nord", name: "Nord", light: false,
    colors: {
      bg: "#242933", panel: "#292f3b", panel2: "#313846", panel3: "#3b4354", panel4: "#475166",
      text: "#e5e9f0", textSub: "#c0c8d6", muted: "#8b96ab", faint: "#5f6b80",
      accent: "#88c0d0", accent2: "#a8d4e0", accentInk: "#12232b",
      ok: "#a3be8c", warn: "#ebcb8b", danger: "#d07880", info: "#81a1c1",
      userBubble: "#363e4d", codeBg: "#20252e", codeHead: "#262c37",
      key: "#81a1c1", str: "#a3be8c", num: "#b48ead", com: "#69758d",
      fn: "#88c0d0", type: "#8fbcbb", op: "#d8dee9", vr: "#e5e9f0", tag: "#bf616a", attr: "#a3be8c",
    },
  },
  {
    id: "gruvbox", name: "Gruvbox", light: false,
    colors: {
      bg: "#1d2021", panel: "#232627", panel2: "#2b2b2a", panel3: "#353332", panel4: "#42403c",
      text: "#ebdbb2", textSub: "#c9b99a", muted: "#968878", faint: "#665c54",
      accent: "#fabd2f", accent2: "#ffd166", accentInk: "#282828",
      ok: "#b8bb26", warn: "#fabd2f", danger: "#fb4934", info: "#83a598",
      userBubble: "#32302f", codeBg: "#1a1c1c", codeHead: "#202222",
      key: "#fb6a55", str: "#b8bb26", num: "#d3869b", com: "#75695f",
      fn: "#8ec07c", type: "#fabd2f", op: "#ebdbb2", vr: "#ebdbb2", tag: "#fe8019", attr: "#b8bb26",
    },
  },
  {
    id: "terminal", name: "Terminal", light: false,
    colors: {
      bg: "#050706", panel: "#080b09", panel2: "#0d120f", panel3: "#131a16", panel4: "#1b2620",
      text: "#d7f5e1", textSub: "#9fd0b0", muted: "#6b947c", faint: "#3f5c4b",
      accent: "#4ef08a", accent2: "#86ffb2", accentInk: "#032110",
      ok: "#4ef08a", warn: "#e8e46a", danger: "#ff6b6b", info: "#6ad9e8",
      userBubble: "#0f1b14", codeBg: "#030504", codeHead: "#070b08",
      key: "#4ef08a", str: "#b8e986", num: "#e8e46a", com: "#3f5c4b",
      fn: "#6ad9e8", type: "#86ffb2", op: "#9fd0b0", vr: "#d7f5e1", tag: "#e8e46a", attr: "#b8e986",
    },
  },
  {
    id: "pine", name: "Pine", light: true,
    colors: {
      bg: "#f4f4f0", panel: "#eaeae4", panel2: "#ffffff", panel3: "#e7e7e0", panel4: "#dcdcd4",
      text: "#161b1a", textSub: "#3c4745", muted: "#69746f", faint: "#98a19e",
      accent: "#0f766e", accent2: "#12897f", accentInk: "#ffffff",
      ok: "#1b8a5a", warn: "#a86500", danger: "#c93b3b", info: "#1f6fb2",
      userBubble: "#e1ebe7", codeBg: "#fbfbf9", codeHead: "#f1f1ec",
      key: "#0f766e", str: "#3f7a2e", num: "#a3520f", com: "#8a9491",
      fn: "#1f5fa8", type: "#7a4bb0", op: "#3d4745", vr: "#161b1a", tag: "#b03a48", attr: "#3f7a2e",
    },
  },
  {
    id: "daylight", name: "Daylight", light: true,
    colors: {
      bg: "#fbfbfc", panel: "#f1f3f6", panel2: "#ffffff", panel3: "#eceef1", panel4: "#e2e5ea",
      text: "#0f172a", textSub: "#334155", muted: "#64748b", faint: "#94a3b8",
      accent: "#2f5fe0", accent2: "#4a76f0", accentInk: "#ffffff",
      ok: "#15803d", warn: "#b45309", danger: "#dc2626", info: "#1d4ed8",
      userBubble: "#e6edfc", codeBg: "#f8fafc", codeHead: "#f1f5f9",
      key: "#1d4ed8", str: "#15803d", num: "#b45309", com: "#94a3b8",
      fn: "#7c3aed", type: "#0e7490", op: "#475569", vr: "#0f172a", tag: "#be123c", attr: "#15803d",
    },
  },
  {
    id: "mist", name: "Mist", light: true,
    colors: {
      bg: "#eef0f4", panel: "#e5e8ee", panel2: "#ffffff", panel3: "#e2e6ee", panel4: "#d6dbe6",
      text: "#181c2b", textSub: "#444b61", muted: "#6d7489", faint: "#9aa1b4",
      accent: "#6d4bd8", accent2: "#8565e6", accentInk: "#ffffff",
      ok: "#1b875a", warn: "#a8620a", danger: "#c43a4a", info: "#2b66c9",
      userBubble: "#e6e2f8", codeBg: "#fbfbfe", codeHead: "#f0f0f7",
      key: "#6d4bd8", str: "#2b7a4e", num: "#a8620a", com: "#8b92a8",
      fn: "#2b66c9", type: "#9b3d8a", op: "#444b61", vr: "#181c2b", tag: "#c43a4a", attr: "#2b7a4e",
    },
  },
  {
    id: "dracula", name: "Dracula", light: false,
    colors: {
      bg: "#1e1f29", panel: "#20212c", panel2: "#282a36", panel3: "#313341", panel4: "#3f4254",
      text: "#f8f8f2", textSub: "#c9cbd9", muted: "#8c90a8", faint: "#5f637c",
      accent: "#bd93f9", accent2: "#d7b9ff", accentInk: "#1a102c",
      ok: "#50fa7b", warn: "#f1fa8c", danger: "#ff5555", info: "#8be9fd",
      userBubble: "#333545", codeBg: "#191a22", codeHead: "#20212b",
      key: "#ff79c6", str: "#f1fa8c", num: "#bd93f9", com: "#6272a4",
      fn: "#50fa7b", type: "#8be9fd", op: "#f8f8f2", vr: "#f8f8f2", tag: "#ff79c6", attr: "#50fa7b",
    },
  },
  {
    id: "tokyo", name: "Tokyo Night", light: false,
    colors: {
      bg: "#16161e", panel: "#1a1b26", panel2: "#1f2335", panel3: "#292e42", panel4: "#363d5c",
      text: "#c0caf5", textSub: "#a9b1d6", muted: "#737aa2", faint: "#4b5274",
      accent: "#7aa2f7", accent2: "#9ab8ff", accentInk: "#0b1026",
      ok: "#9ece6a", warn: "#e0af68", danger: "#f7768e", info: "#7dcfff",
      userBubble: "#283457", codeBg: "#13131a", codeHead: "#181923",
      key: "#bb9af7", str: "#9ece6a", num: "#ff9e64", com: "#565f89",
      fn: "#7aa2f7", type: "#2ac3de", op: "#89ddff", vr: "#c0caf5", tag: "#f7768e", attr: "#9ece6a",
    },
  },
  {
    id: "catppuccin", name: "Catppuccin", light: false,
    colors: {
      bg: "#11111b", panel: "#181825", panel2: "#1e1e2e", panel3: "#313244", panel4: "#45475a",
      text: "#cdd6f4", textSub: "#bac2de", muted: "#a6adc8", faint: "#6c7086",
      accent: "#cba6f7", accent2: "#ddb6ff", accentInk: "#1e1233",
      ok: "#a6e3a1", warn: "#f9e2af", danger: "#f38ba8", info: "#89b4fa",
      userBubble: "#2b2b40", codeBg: "#11111b", codeHead: "#181825",
      key: "#89b4fa", str: "#a6e3a1", num: "#fab387", com: "#6c7086",
      fn: "#89b4fa", type: "#94e2d5", op: "#89dceb", vr: "#cdd6f4", tag: "#f38ba8", attr: "#a6e3a1",
    },
  },
  {
    id: "rosepine", name: "Rosé Pine", light: false,
    colors: {
      bg: "#191724", panel: "#1f1d2e", panel2: "#26233a", panel3: "#322e46", panel4: "#423d5c",
      text: "#e0def4", textSub: "#c5c2e0", muted: "#908caa", faint: "#6e6a86",
      accent: "#ebbcba", accent2: "#f6d1cf", accentInk: "#2a1618",
      ok: "#9ccfd8", warn: "#f6c177", danger: "#eb6f92", info: "#31748f",
      userBubble: "#2e2a44", codeBg: "#16141f", codeHead: "#1c1a29",
      key: "#c4a7e7", str: "#9ccfd8", num: "#f6c177", com: "#6e6a86",
      fn: "#ebbcba", type: "#31748f", op: "#e0def4", vr: "#e0def4", tag: "#eb6f92", attr: "#9ccfd8",
    },
  },
  {
    id: "monokai", name: "Monokai", light: false,
    colors: {
      bg: "#1b1c16", panel: "#20211a", panel2: "#272820", panel3: "#32342a", panel4: "#424434",
      text: "#f8f8f2", textSub: "#cfcfc2", muted: "#93937f", faint: "#636452",
      accent: "#a6e22e", accent2: "#c4f55a", accentInk: "#16200a",
      ok: "#a6e22e", warn: "#e6db74", danger: "#f92672", info: "#66d9ef",
      userBubble: "#32342a", codeBg: "#171812", codeHead: "#1d1e17",
      key: "#f92672", str: "#e6db74", num: "#ae81ff", com: "#75715e",
      fn: "#a6e22e", type: "#66d9ef", op: "#f8f8f2", vr: "#f8f8f2", tag: "#f92672", attr: "#a6e22e",
    },
  },
  {
    id: "ocean", name: "Ocean", light: false,
    colors: {
      bg: "#07131c", panel: "#0a1a26", panel2: "#0f2433", panel3: "#163247", panel4: "#204763",
      text: "#e1f2fb", textSub: "#a9cbdf", muted: "#6e97b2", faint: "#44677f",
      accent: "#38bdf8", accent2: "#7dd3fc", accentInk: "#04202e",
      ok: "#34d399", warn: "#fbbf24", danger: "#fb7185", info: "#60a5fa",
      userBubble: "#143149", codeBg: "#051019", codeHead: "#0a1a26",
      key: "#7dd3fc", str: "#86efac", num: "#fcd34d", com: "#4b7088",
      fn: "#38bdf8", type: "#5eead4", op: "#bae6fd", vr: "#e1f2fb", tag: "#f472b6", attr: "#86efac",
    },
  },
  {
    id: "github", name: "GitHub Light", light: true,
    colors: {
      bg: "#f6f8fa", panel: "#ffffff", panel2: "#ffffff", panel3: "#f0f3f6", panel4: "#e3e8ee",
      text: "#1f2328", textSub: "#424a53", muted: "#656d76", faint: "#8c959f",
      accent: "#0969da", accent2: "#218bff", accentInk: "#ffffff",
      ok: "#1a7f37", warn: "#9a6700", danger: "#cf222e", info: "#0969da",
      userBubble: "#ddf4ff", codeBg: "#f6f8fa", codeHead: "#eef1f4",
      key: "#cf222e", str: "#0a3069", num: "#0550ae", com: "#6e7781",
      fn: "#8250df", type: "#953800", op: "#0550ae", vr: "#1f2328", tag: "#116329", attr: "#0550ae",
    },
  },
  {
    id: "solarized", name: "Solarized Light", light: true,
    colors: {
      bg: "#fdf6e3", panel: "#f7f0dc", panel2: "#fffbf0", panel3: "#eee8d5", panel4: "#e1dbc8",
      text: "#073642", textSub: "#3c5a63", muted: "#657b83", faint: "#93a1a1",
      accent: "#268bd2", accent2: "#2aa198", accentInk: "#ffffff",
      ok: "#859900", warn: "#b58900", danger: "#dc322f", info: "#268bd2",
      userBubble: "#e8e3cf", codeBg: "#fbf5e4", codeHead: "#f2ecd9",
      key: "#859900", str: "#2aa198", num: "#d33682", com: "#93a1a1",
      fn: "#268bd2", type: "#b58900", op: "#657b83", vr: "#073642", tag: "#dc322f", attr: "#2aa198",
    },
  },
];

const CUSTOM_THEME_DEFAULTS = {
  bg: "#0b0f11", panel: "#141b1e", text: "#eae8e2", accent: "#f2b45c",
  accent2: "#ffd28c", userBubble: "#182226", codeBg: "#080b0d",
};

function hexToRgb(hex) {
  let h = String(hex || "").trim().replace("#", "");
  if (h.length === 3) h = h[0] + h[0] + h[1] + h[1] + h[2] + h[2];
  if (!/^[0-9a-fA-F]{6}$/.test(h)) return { r: 0, g: 0, b: 0 };
  return { r: parseInt(h.slice(0, 2), 16), g: parseInt(h.slice(2, 4), 16), b: parseInt(h.slice(4, 6), 16) };
}

function rgbToHex(r, g, b) {
  const to = function (v) { return Math.max(0, Math.min(255, Math.round(v))).toString(16).padStart(2, "0"); };
  return "#" + to(r) + to(g) + to(b);
}

function mixHex(a, b, weight) {
  const ca = hexToRgb(a), cb = hexToRgb(b);
  const w = Math.max(0, Math.min(1, weight));
  return rgbToHex(ca.r + (cb.r - ca.r) * w, ca.g + (cb.g - ca.g) * w, ca.b + (cb.b - ca.b) * w);
}

function mixHexColor(a, b, weight) { return mixHex(a, b, weight); }

function luminance(hex) {
  const c = hexToRgb(hex);
  return (0.2126 * c.r + 0.7152 * c.g + 0.0722 * c.b) / 255;
}

function contrastInk(hex) {
  return luminance(hex) > 0.56 ? "#0e1116" : "#ffffff";
}

function customThemeBase() {
  const d = (typeof S !== "undefined" && S.config && S.config.custom_theme) ? S.config.custom_theme : {};
  return {
    bg: d.bg || CUSTOM_THEME_DEFAULTS.bg,
    panel: d.panel || CUSTOM_THEME_DEFAULTS.panel,
    text: d.text || CUSTOM_THEME_DEFAULTS.text,
    accent: d.accent || CUSTOM_THEME_DEFAULTS.accent,
    accent2: d.accent2 || CUSTOM_THEME_DEFAULTS.accent2,
    userBubble: d.user_bubble || d.userBubble || CUSTOM_THEME_DEFAULTS.userBubble,
    codeBg: d.code_bg || d.codeBg || CUSTOM_THEME_DEFAULTS.codeBg,
  };
}

function deriveCustomPalette(base) {
  const bg = base.bg, panel = base.panel, text = base.text;
  const accent = base.accent, accent2 = base.accent2;
  const panel2 = mixHex(panel, text, 0.055);
  const panel3 = mixHex(panel, text, 0.12);
  const panel4 = mixHex(panel, text, 0.21);
  const textSub = mixHex(text, bg, 0.18);
  const muted = mixHex(text, bg, 0.42);
  const faint = mixHex(text, bg, 0.64);
  const accentInk = contrastInk(accent);
  const codeHead = mixHex(base.codeBg, text, 0.08);
  const ok = mixHex("#4ade80", bg, 0.22);
  const warn = accent2;
  const danger = mixHex("#f87171", bg, 0.16);
  const info = mixHex(accent2, text, 0.1);
  const com = mixHex(text, bg, 0.56);
  return {
    bg: bg, panel: panel, panel2: panel2, panel3: panel3, panel4: panel4,
    text: text, textSub: textSub, muted: muted, faint: faint,
    accent: accent, accent2: accent2, accentInk: accentInk,
    ok: ok, warn: warn, danger: danger, info: info,
    userBubble: base.userBubble, codeBg: base.codeBg, codeHead: codeHead,
    key: accent, str: ok, num: warn, com: com, fn: info, type: accent2, op: textSub, vr: text, tag: danger, attr: ok,
  };
}

function buildCustomTheme(base) {
  const b = base || customThemeBase();
  const colors = deriveCustomPalette(b);
  return {
    id: "custom",
    name: (typeof t === "function" ? t("theme.customName") : "Custom"),
    light: luminance(b.bg) > 0.52,
    custom: true,
    colors: colors,
  };
}

function allThemes() {
  return THEMES.concat([buildCustomTheme(customThemeBase())]);
}

function themeById(id) {
  if (id === "custom") return buildCustomTheme(customThemeBase());
  return THEMES.find(function (t) { return t.id === id; }) || THEMES[0];
}

function applyTheme(id) {
  const theme = themeById(id);
  const root = document.documentElement;
  root.dataset.theme = theme.id;
  root.dataset.appearance = theme.light ? "light" : "dark";
  root.dataset.custom = theme.custom ? "1" : "0";
  for (const key of Object.keys(theme.colors)) {
    const cssVar = "--" + key.replace(/[A-Z]/g, function (m) { return "-" + m.toLowerCase(); });
    root.style.setProperty(cssVar, theme.colors[key]);
  }
  root.style.setProperty("--scrim", theme.light ? "rgba(15, 23, 42, 0.34)" : "rgba(2, 5, 8, 0.64)");
  root.style.setProperty("--shadow-rgb", theme.light ? "15, 23, 42" : "0, 0, 0");
  if (typeof applyThemeHooks === "function") applyThemeHooks(theme);
}

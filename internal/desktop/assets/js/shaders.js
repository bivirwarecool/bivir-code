// GLSL background shaders: user-supplied shader files and the WebGL renderer
// that paints the active one on a canvas behind the interface.
"use strict";

const SHADER_VERTEX_SRC = "attribute vec2 aPos; void main() { gl_Position = vec4(aPos, 0.0, 1.0); }";

function shaderList(config) {
  return Array.isArray(config && config.shaders) ? config.shaders : [];
}

function shaderById(config, id) {
  if (!id) return null;
  for (const sf of shaderList(config)) {
    if (sf && sf.id === id) return sf;
  }
  return null;
}

function shaderCodeFor(config, id) {
  const sf = shaderById(config, id);
  return sf ? String(sf.code || "") : "";
}

function shaderActiveId(config) {
  const cfg = config || {};
  const id = String(cfg.shader || "");
  if (!id) return "";
  const sf = shaderById(cfg, id);
  return sf && String(sf.code || "").trim() ? id : "";
}

const SHADER_SHARED_UNIFORMS = ["iResolution", "iTime", "iMouse", "uResolution", "uTime", "uBg", "uAccent", "uAccent2", "uText", "uLight"];

// Full shaders pasted from elsewhere often declare their own iResolution /
// iTime / uAccent uniforms. Strip those declarations so our canonical header
// can supply them (with the exact types the renderer feeds).
function stripSharedUniforms(src) {
  const names = SHADER_SHARED_UNIFORMS.join("|");
  const re = new RegExp("\\buniform\\s+(?:(?:lowp|mediump|highp)\\s+)?\\w+\\s+(?:" + names + ")\\s*(?:\\[[^\\]]*\\])?\\s*;", "g");
  return src.replace(re, "");
}

// buildShaderSource wraps Shadertoy-style mainImage shaders in a full fragment
// shader and prepends the shared uniform block. Full shaders with their own
// void main() are compiled as written after the same canonical header.
function buildShaderSource(code) {
  let src = String(code == null ? "" : code);
  src = src.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n");
  src = src.replace(/^[ \t]*#version[^\n]*\n?/gm, "");
  src = stripSharedUniforms(src);
  // Always declare a float precision before the shared uniform block: GLSL ES
  // rejects float uniforms that appear before any default precision statement.
  // A shader file that brings its own `precision mediump float;` (or similar)
  // still overrides it for the rest of the source, since repeated precision
  // statements are legal.
  const headerLines = [];
  headerLines.push("precision highp float;");
  headerLines.push(
    "uniform vec3 iResolution;",
    "uniform float iTime;",
    "uniform vec4 iMouse;",
    "uniform vec2 uResolution;",
    "uniform float uTime;",
    "uniform vec3 uBg;",
    "uniform vec3 uAccent;",
    "uniform vec3 uAccent2;",
    "uniform vec3 uText;",
    "uniform float uLight;"
  );
  const header = headerLines.join("\n");
  if (/\bmainImage\s*\(/.test(src)) {
    return header + "\n" + src + "\nvoid main() {\n" +
      "  vec4 bivirColor = vec4(0.0, 0.0, 0.0, 1.0);\n" +
      "  mainImage(bivirColor, gl_FragCoord.xy);\n" +
      "  gl_FragColor = vec4(clamp(bivirColor.rgb, 0.0, 1.0), 1.0);\n" +
      "}\n";
  }
  return header + "\n" + src + "\n";
}

function formatShaderError(log) {
  const lines = String(log || "").replace(/\r/g, "").split("\n").map(function (s) { return s.trim(); }).filter(Boolean);
  let msg = lines[0] || "compile failed";
  msg = msg.replace(/^ERROR:\s*\d+:(\d+):\s*/, "line $1: ").replace(/^ERROR:\s*\d+:\s*/, "");
  return msg.length > 280 ? msg.slice(0, 277) + "…" : msg;
}

const ShaderFX = (function () {
  let canvas = null;
  let gl = null;
  let program = null;
  let vbo = null;
  let raf = 0;
  let startTime = 0;
  let activeId = "";
  let activeSignature = "";
  let visible = false;
  let loc = {};
  let contextLost = false;
  let listenersBound = false;
  let lastConfig = null;
  let lastTheme = null;
  const mouse = { x: 0.5, y: 0.45 };
  let colors = {
    bg: [0.04, 0.05, 0.06], accent: [0.95, 0.70, 0.36], accent2: [1.0, 0.82, 0.55],
    text: [0.92, 0.91, 0.88], light: 0,
  };

  function ensureCanvas() {
    if (canvas) return canvas;
    canvas = document.getElementById("app-shader");
    if (!canvas) {
      canvas = document.createElement("canvas");
      canvas.id = "app-shader";
      canvas.className = "app-bg-shader";
      canvas.setAttribute("aria-hidden", "true");
      const app = document.getElementById("app");
      if (app) app.insertBefore(canvas, app.firstChild);
    }
    return canvas;
  }

  function parseColor(hex, fallback) {
    const m = /^#?([0-9a-f]{6})$/i.exec(String(hex || "").trim());
    if (!m) return fallback.slice();
    const n = parseInt(m[1], 16);
    return [((n >> 16) & 255) / 255, ((n >> 8) & 255) / 255, (n & 255) / 255];
  }

  function colorsFromTheme(theme) {
    const c = (theme && theme.colors) || {};
    return {
      bg: parseColor(c.bg, [11, 15, 17].map(function (v) { return v / 255; })),
      accent: parseColor(c.accent, [0.95, 0.70, 0.36]),
      accent2: parseColor(c.accent2, [1.0, 0.82, 0.55]),
      text: parseColor(c.text, [0.92, 0.91, 0.88]),
      light: theme && theme.light ? 1 : 0,
    };
  }

  function bindListeners() {
    if (listenersBound) return;
    listenersBound = true;
    window.addEventListener("pointermove", function (e) {
      mouse.x = Math.max(0, Math.min(1, e.clientX / Math.max(1, window.innerWidth)));
      mouse.y = Math.max(0, Math.min(1, e.clientY / Math.max(1, window.innerHeight)));
    }, { passive: true });
  }

  function createBuffer() {
    if (!gl) return;
    if (vbo) gl.deleteBuffer(vbo);
    vbo = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
  }

  function ensureGL() {
    ensureCanvas();
    if (gl) return gl;
    try {
      gl = canvas.getContext("webgl", { alpha: false, antialias: false, depth: false, stencil: false, powerPreference: "low-power" }) ||
        canvas.getContext("experimental-webgl", { alpha: false, antialias: false, depth: false, stencil: false });
    } catch (_) { gl = null; }
    if (!gl) return null;
    createBuffer();
    canvas.addEventListener("webglcontextlost", function (e) { e.preventDefault(); contextLost = true; }, false);
    canvas.addEventListener("webglcontextrestored", function () {
      contextLost = false;
      program = null;
      activeSignature = "";
      createBuffer();
      if (lastConfig) apply(lastConfig, lastTheme, true);
    }, false);
    return gl;
  }

  function compileProgram(code) {
    const g = ensureGL();
    if (!g) return { error: t("shader.webglUnavailable") };
    const vs = g.createShader(g.VERTEX_SHADER);
    g.shaderSource(vs, SHADER_VERTEX_SRC);
    g.compileShader(vs);
    if (!g.getShaderParameter(vs, g.COMPILE_STATUS)) {
      const err = formatShaderError(g.getShaderInfoLog(vs)) || "vertex compile failed";
      g.deleteShader(vs);
      return { error: err };
    }
    const fs = g.createShader(g.FRAGMENT_SHADER);
    g.shaderSource(fs, buildShaderSource(code));
    g.compileShader(fs);
    if (!g.getShaderParameter(fs, g.COMPILE_STATUS)) {
      const err = formatShaderError(g.getShaderInfoLog(fs)) || "compile failed";
      g.deleteShader(vs);
      g.deleteShader(fs);
      return { error: err };
    }
    const prog = g.createProgram();
    g.attachShader(prog, vs);
    g.attachShader(prog, fs);
    g.linkProgram(prog);
    g.deleteShader(vs);
    g.deleteShader(fs);
    if (!g.getProgramParameter(prog, g.LINK_STATUS)) {
      const err = formatShaderError(g.getProgramInfoLog(prog)) || "link failed";
      g.deleteProgram(prog);
      return { error: err };
    }
    return { program: prog };
  }

  function cacheLocations(prog) {
    const names = ["iResolution", "iTime", "iMouse", "uResolution", "uTime", "uBg", "uAccent", "uAccent2", "uText", "uLight"];
    const out = { aPos: gl.getAttribLocation(prog, "aPos") };
    for (const n of names) out[n] = gl.getUniformLocation(prog, n);
    return out;
  }

  function showCanvas(on) {
    const c = ensureCanvas();
    if (c) c.classList.toggle("show", !!on);
  }

  function resizeCanvas() {
    if (!gl || !canvas) return;
    const scale = Math.min(window.devicePixelRatio || 1, 1.25) * 0.85;
    const w = Math.max(2, Math.round(window.innerWidth * scale));
    const h = Math.max(2, Math.round(window.innerHeight * scale));
    if (canvas.width !== w || canvas.height !== h) {
      canvas.width = w;
      canvas.height = h;
    }
    gl.viewport(0, 0, w, h);
  }

  function draw(now) {
    if (!gl || !program || !vbo || contextLost) return;
    resizeCanvas();
    gl.useProgram(program);
    gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
    if (loc.aPos >= 0) {
      gl.enableVertexAttribArray(loc.aPos);
      gl.vertexAttribPointer(loc.aPos, 2, gl.FLOAT, false, 0, 0);
    }
    const t = (now - startTime) / 1000;
    const w = canvas.width, h = canvas.height;
    gl.uniform3f(loc.iResolution, w, h, 1);
    gl.uniform1f(loc.iTime, t);
    gl.uniform4f(loc.iMouse, mouse.x * w, (1 - mouse.y) * h, 0, 0);
    gl.uniform2f(loc.uResolution, w, h);
    gl.uniform1f(loc.uTime, t);
    gl.uniform3fv(loc.uBg, colors.bg);
    gl.uniform3fv(loc.uAccent, colors.accent);
    gl.uniform3fv(loc.uAccent2, colors.accent2);
    gl.uniform3fv(loc.uText, colors.text);
    gl.uniform1f(loc.uLight, colors.light);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  }

  function loop(now) {
    raf = requestAnimationFrame(loop);
    if (document.hidden) return;
    draw(now);
  }

  function start() {
    if (raf) cancelAnimationFrame(raf);
    startTime = performance.now();
    raf = requestAnimationFrame(loop);
  }

  function stop() {
    if (raf) { cancelAnimationFrame(raf); raf = 0; }
    showCanvas(false);
    activeId = "";
    activeSignature = "";
    visible = false;
  }

  function apply(config, theme, force) {
    lastConfig = config || {};
    lastTheme = theme || null;
    bindListeners();
    colors = colorsFromTheme(theme);
    const id = shaderActiveId(config);
    if (!id) {
      stop();
      return { active: false, error: "" };
    }
    const code = shaderCodeFor(config, id);
    if (!ensureGL()) {
      stop();
      return { active: false, error: t("shader.webglUnavailable") };
    }
    const sig = id + "\u0000" + code;
    if (!force && id === activeId && sig === activeSignature && program) {
      if (!visible) { visible = true; showCanvas(true); start(); }
      return { active: true, error: "" };
    }
    const built = compileProgram(code);
    if (built.error) {
      if (program) { try { gl.deleteProgram(program); } catch (_) { /* ignore */ } }
      program = null;
      loc = {};
      stop();
      return { active: false, error: built.error };
    }
    if (program) { try { gl.deleteProgram(program); } catch (_) { /* ignore */ } }
    program = built.program;
    loc = cacheLocations(program);
    activeId = id;
    activeSignature = sig;
    if (!visible) {
      visible = true;
      showCanvas(true);
      start();
    }
    return { active: true, error: "" };
  }

  function setTheme(theme) {
    lastTheme = theme || null;
    colors = colorsFromTheme(theme);
  }

  function compileOnly(code) {
    if (!ensureGL()) return { ok: false, error: t("shader.webglUnavailable") };
    const built = compileProgram(code);
    if (built.error) return { ok: false, error: built.error };
    try { gl.deleteProgram(built.program); } catch (_) { /* ignore */ }
    return { ok: true, error: "" };
  }

  function debug() {
    return {
      activeId: activeId, visible: visible, hasContext: !!gl, hasProgram: !!program,
      width: canvas ? canvas.width : 0, height: canvas ? canvas.height : 0,
    };
  }

  return { apply: apply, stop: stop, setTheme: setTheme, compileOnly: compileOnly, debug: debug };
})();

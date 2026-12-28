// Snow ambience: flakes drift across the window and settle into a soft cap
// that hugs the rounded top edge of the composer. Drag across the snow to roll
// a snowball (it grows by the distance it rolls through the pile), carry and
// throw it, bounce it around, and stack three snowballs into a snowman.
"use strict";

const SnowFX = (function () {
  const TAU = Math.PI * 2;
  const COL_W = 4;
  const MAX_PILE = 10;
  const SHOULDER = 36;
  const MAX_BALL_R = 15;
  const MIN_BALL_R = 4.2;
  const GATHER_EFF = 0.62; // px² of snow packed per px² swept while rolling
  const GRAVITY = 1750;
  const FOLLOW_K = 360;    // spring stiffness for the held ball
  const FOLLOW_D = 30;     // damping
  const MIN_STACK_R = 5.6;
  const MAX_STACK = 3;
  const STACK_LIFE = 46;        // complete snowman stays this long (seconds)
  const STACK_LIFE_PARTIAL = 30;
  const STACK_FADE = 2.2;
  const CAP_A = 1.7, CAP_B = 4.2, CAP_C = 0.6;
  const PAL_DARK = {
    flake: "236,246,255", flakeA: 0.9,
    top: "255,255,255", mid: "226,240,255", shade: "142,180,228",
    shadow: "10,22,40", ridge: "255,255,255",
  };
  const PAL_LIGHT = {
    flake: "118,152,199", flakeA: 0.62,
    top: "255,255,255", mid: "240,247,255", shade: "124,158,206",
    shadow: "60,95,145", ridge: "255,255,255",
  };
  let canvas = null, ctx = null;
  let enabled = false, bound = false, reduced = false, light = false;
  let pal = PAL_DARK;
  let raf = 0, lastTs = 0, time = 0;
  let dpr = 1, vw = 0, vh = 0;
  let flakes = [];
  let pile = [];
  let pileW = 0;
  let box = null; // composer box: { left, right, top, radius }
  let composerRadius = null;
  let pileLeft = 0, pileRight = 0, pileTop = 0;
  let suspended = false; // true while the WebView viewport is minimized/tiny
  let observer = null;
  let settleTimer = 0;
  let pileMax = 0, pileAvg = 0, pileSum = 0;
  let balls = [];
  let stacks = [];
  let puffs = [];
  let rolling = null;
  let pointerId = null;
  let grabHover = false;
  let ballSeq = 0;
  let stackSeq = 0;
  let suppressClickUntil = 0;

  function ensureCanvas() {
    if (canvas && document.body.contains(canvas)) return canvas;
    canvas = document.getElementById("snow-canvas");
    if (!canvas) {
      canvas = document.createElement("canvas");
      canvas.id = "snow-canvas";
      canvas.className = "snow-layer";
      canvas.setAttribute("aria-hidden", "true");
      const app = document.getElementById("app");
      (app || document.body).appendChild(canvas);
    }
    ctx = canvas.getContext("2d");
    return canvas;
  }

  function reducedMotion() {
    return !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  }

  function updatePalette() {
    pal = light ? PAL_LIGHT : PAL_DARK;
  }

  function setCursorClasses(grab, grabbing) {
    const root = document.documentElement;
    if (root.classList.contains("snow-grab") !== !!grab) root.classList.toggle("snow-grab", !!grab);
    if (root.classList.contains("snow-grabbing") !== !!grabbing) root.classList.toggle("snow-grabbing", !!grabbing);
  }

  function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }

  function viewportTiny() {
    return window.innerWidth < 240 || window.innerHeight < 160;
  }

  // Reduced-motion mode has no animation loop, so layout changes (e.g. the
  // sidebar slide) must redraw explicitly. Re-measure a few times while the
  // CSS transition settles (reduced-motion transitions are near-instant but
  // the first forced layout right after a class flip may still see the old
  // geometry).
  function settleReducedMotion() {
    if (settleTimer) { clearTimeout(settleTimer); settleTimer = 0; }
    const t0 = performance.now();
    const tick = function () {
      settleTimer = 0;
      if (!enabled || !reduced || suspended || rolling) return;
      measureComposer(performance.now(), true);
      drawScene();
      if (performance.now() - t0 < 520) settleTimer = setTimeout(tick, 70);
    };
    settleTimer = setTimeout(tick, 50);
  }

  function bindObserver() {
    if (observer || typeof MutationObserver === "undefined") return;
    const app = document.getElementById("app") || document.body;
    if (!app) return;
    observer = new MutationObserver(function () {
      if (!enabled || !reduced || rolling || suspended) return;
      measureComposer(performance.now(), true);
      drawScene();
      settleReducedMotion();
    });
    observer.observe(app, { attributes: true, attributeFilter: ["class", "style"] });
  }

  function bind() {
    if (bound) return;
    bound = true;
    window.addEventListener("resize", function () {
      if (!enabled) return;
      if (viewportTiny()) {
        // Minimizing fires a resize to a tiny viewport (e.g. 160x28). Keep
        // the previous size, canvas, pile, balls and snowmen untouched.
        suspended = true;
        lastTs = performance.now();
        return;
      }
      const wasSuspended = suspended;
      suspended = false;
      resize();
      measureComposer(performance.now(), true);
      for (const b of balls) {
        b.x = clamp(b.x, b.r + 4, Math.max(b.r + 4, vw - b.r - 4));
        b.y = clamp(b.y, b.r + 4, Math.max(b.r + 4, vh - b.r - 6));
        if (b.held) { b.tx = b.x; b.ty = b.y; }
      }
      for (const st of stacks) {
        st.groundY = vh - 6;
        st.baseX = clamp(st.baseX, st.balls[0].r + 4, Math.max(st.balls[0].r + 4, vw - st.balls[0].r - 4));
        layoutStack(st);
      }
      if (wasSuspended) lastTs = performance.now();
      drawScene();
    }, { passive: true });
    document.addEventListener("visibilitychange", function () {
      lastTs = performance.now();
    });
    window.addEventListener("pointerdown", onPointerDown, true);
    window.addEventListener("pointermove", onPointerMove, { capture: true, passive: false });
    window.addEventListener("pointerup", onPointerUp, true);
    window.addEventListener("pointercancel", onPointerUp, true);
    window.addEventListener("click", onClickCapture, true);
    window.addEventListener("blur", onWindowBlur);
    document.documentElement.addEventListener("pointerleave", function () { setHover(false); });
  }

  function flakeTarget() {
    return Math.max(48, Math.min(150, Math.round((vw * vh) / 12500)));
  }

  function makeFlake(initial) {
    const r = 0.9 + Math.random() * 2.2;
    return {
      x: Math.random() * (vw + 40) - 20,
      y: initial ? Math.random() * vh : -8 - Math.random() * 40,
      r: r,
      vy: 26 + r * 15 + Math.random() * 24,
      amp: 8 + Math.random() * 20,
      speed: 0.5 + Math.random() * 1.2,
      phase: Math.random() * Math.PI * 2,
      alpha: 0.45 + Math.random() * 0.55,
    };
  }

  function initFlakes() {
    const target = flakeTarget();
    flakes = [];
    for (let i = 0; i < target; i++) flakes.push(makeFlake(true));
    pile = pileW ? new Array(pileW).fill(0) : [];
    pileMax = 0; pileAvg = 0; pileSum = 0;
  }

  function syncFlakeCount() {
    const target = flakeTarget();
    if (flakes.length > target) flakes.length = target;
    while (flakes.length < target) flakes.push(makeFlake(false));
    for (const f of flakes) {
      if (f.x > vw + 30) f.x = Math.random() * vw;
      else if (f.x < -30) f.x = Math.random() * vw;
      if (f.y > vh + 10) f.y = Math.random() * vh;
    }
  }

  function resize() {
    if (!canvas) return;
    if (viewportTiny()) { suspended = true; return; }
    suspended = false;
    dpr = Math.min(window.devicePixelRatio || 1, 2);
    vw = Math.max(1, window.innerWidth);
    vh = Math.max(1, window.innerHeight);
    const w = Math.max(1, Math.round(vw * dpr));
    const h = Math.max(1, Math.round(vh * dpr));
    if (canvas.width !== w) canvas.width = w;
    if (canvas.height !== h) canvas.height = h;
    canvas.style.width = vw + "px";
    canvas.style.height = vh + "px";
    if (ctx) ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    syncFlakeCount();
  }

  // Shift everything that lives in composer/window snow coordinates when the
  // composer moves without changing width (e.g. sidebar collapse/expand).
  function shiftSnowWorld(dx, dy) {
    if (!dx && !dy) return;
    pileLeft += dx; pileRight += dx; pileTop += dy;
    for (const b of balls) {
      if (b.held) continue;
      b.x += dx; b.y += dy;
      b.tx += dx; b.ty += dy;
    }
    for (const st of stacks) {
      st.baseX += dx;
      layoutStack(st);
    }
    for (const p of puffs) { p.x += dx; p.y += dy; }
  }

  function measureComposer(now, force) {
    const el = document.getElementById("composer");
    if (!el) { box = null; return; }
    const r = el.getBoundingClientRect();
    if (r.width < 80 || r.height < 10 || r.bottom < 0 || r.top > vh) { box = null; return; }
    if (composerRadius === null) {
      const cs = getComputedStyle(el);
      composerRadius = Math.max(0, parseFloat(cs.borderTopLeftRadius) || 0);
    }
    const radius = composerRadius;
    const prev = box;
    const left = r.left + radius + 2;
    const right = r.right - radius - 2;
    if (right - left < 40) {
      if (prev) {
        const dx = r.left - prev.left;
        const dy = r.top - prev.top;
        if (dx || dy) shiftSnowWorld(dx, dy);
      }
      box = { left: r.left, right: r.right, top: r.top, radius: radius };
      pileLeft = 0; pileRight = 0; pileTop = r.top; pileW = 0; pile = [];
      return;
    }
    const newSpan = right - left;
    if (prev && pileW > 0) {
      const oldSpan = pileRight - pileLeft;
      if (Math.abs(newSpan - oldSpan) < 0.75) {
        // Pure translation: glide the settled snow and snow creatures along
        // with the composer instead of waiting for the next throttle tick.
        const dx = left - pileLeft;
        const dy = r.top - pileTop;
        shiftSnowWorld(dx, dy);
        box = { left: r.left, right: r.right, top: r.top, radius: radius };
        pileLeft = left;
        pileRight = right;
        pileTop = r.top;
        return;
      }
    }
    // Width (or position) changed: keep snow creatures anchored to the moving
    // left/top edge and re-sample the pile columns across the new span.
    if (prev) {
      const dx = left - pileLeft;
      const dy = r.top - pileTop;
      if (Math.abs(dx) > 0.01 || Math.abs(dy) > 0.01) shiftSnowWorld(dx, dy);
    }
    box = { left: r.left, right: r.right, top: r.top, radius: radius };
    pileLeft = left;
    pileRight = right;
    pileTop = r.top;
    const w = Math.max(1, Math.ceil((right - left) / COL_W));
    if (w !== pileW) {
      const next = new Array(w).fill(0);
      for (let i = 0; i < w && pileW; i++) {
        next[i] = pile[Math.min(pileW - 1, Math.floor(i * pileW / w))] || 0;
      }
      pile = next;
      pileW = w;
    }
  }

  function edgeFactor(i) {
    if (pileW < 2) return 0;
    const x = i * COL_W + COL_W * 0.5;
    const span = pileW * COL_W;
    const d = Math.min(x, span - x);
    const f = clamp(d / SHOULDER, 0, 1);
    return f * f * (3 - 2 * f);
  }

  // Drift profile: snow settles into gentle uneven mounds instead of a flat slab.
  function pileCapAt(x) {
    if (!pileW) return MAX_PILE;
    const span = Math.max(1, pileRight - pileLeft);
    const t = clamp((x - pileLeft) / span, 0, 1);
    const v = 0.74 + 0.14 * Math.sin(t * 11.3 + CAP_A) +
      0.1 * Math.sin(t * 23.7 + CAP_B) + 0.08 * Math.sin(t * 5.1 + CAP_C);
    return MAX_PILE * clamp(v, 0.68, 1);
  }

  function pileHeightAt(x) {
    if (!pileW) return 0;
    const i = Math.floor((x - pileLeft) / COL_W);
    if (i < 0 || i >= pileW) return 0;
    return pile[i];
  }

  function localPileHeight(x) {
    if (!pileW) return 0;
    const i = Math.floor((x - pileLeft) / COL_W);
    let best = 0;
    for (let j = i - 1; j <= i + 1; j++) {
      if (j >= 0 && j < pileW && pile[j] > best) best = pile[j];
    }
    return best;
  }

  function addSnow(x, amt) {
    if (!pileW) return;
    const i = Math.floor((x - pileLeft) / COL_W);
    if (i < 0 || i >= pileW) return;
    const weights = [0.34, 0.22, 0.22, 0.11, 0.11];
    const offs = [0, -1, 1, -2, 2];
    for (let k = 0; k < offs.length; k++) {
      const j = i + offs[k];
      if (j < 0 || j >= pileW) continue;
      const e = edgeFactor(j);
      if (e <= 0) continue;
      const cap = pileCapAt(pileLeft + (j + 0.5) * COL_W);
      const v = pile[j] + amt * weights[k] * e;
      pile[j] = v > cap ? cap : v;
    }
  }

  function diffusePile(dt) {
    if (pileW < 3) return;
    const k = Math.min(0.4, dt * 3.2);
    const out = pile.slice();
    for (let i = 1; i < pileW - 1; i++) {
      out[i] = Math.max(0, pile[i] + ((pile[i - 1] - pile[i]) + (pile[i + 1] - pile[i])) * k * 0.5);
    }
    pile = out;
  }

  function step(dt) {
    const wind = Math.sin(time * 0.21) * 16 + Math.sin(time * 0.07 + 1.3) * 8;
    for (let k = 0; k < flakes.length; k++) {
      const f = flakes[k];
      f.phase += f.speed * dt;
      f.x += (wind + Math.cos(f.phase) * f.amp * f.speed) * dt;
      f.y += f.vy * dt;
      if (f.x < -30) f.x = vw + 24;
      else if (f.x > vw + 30) f.x = -24;
      if (pileW && f.x >= pileLeft + 1 && f.x <= pileRight - 1) {
        const h = pileHeightAt(f.x);
        if (f.y + f.r >= pileTop - h) {
          if (h < pileCapAt(f.x) - 0.05) addSnow(f.x, 6.6 + f.r * 2.2);
          flakes[k] = makeFlake(false);
          continue;
        }
      }
      if (f.y - f.r > vh + 6) flakes[k] = makeFlake(false);
    }
    diffusePile(dt);
  }

  function updateStats(maxH, sum) {
    if (maxH === undefined) {
      maxH = 0; sum = 0;
      for (let i = 0; i < pileW; i++) { if (pile[i] > maxH) maxH = pile[i]; sum += pile[i]; }
    }
    pileMax = maxH;
    pileSum = sum;
    pileAvg = pileW ? sum / pileW : 0;
  }

  /* ---------- snowballs ---------- */

  function makeBall(x, y) {
    return {
      id: ++ballSeq, x: x, y: y, tx: x, ty: y, r: MIN_BALL_R, r0: MIN_BALL_R, gathered: 0,
      vx: 0, vy: 0, spin: 0, rot: Math.random() * TAU, held: true, settled: false,
      groundT: 0, alpha: 1, seed: Math.random() * 100, px: x, py: y, pt: performance.now(),
      svx: 0, svy: 0, grabDX: 0, grabDY: 0, puffAcc: 0, dead: false,
    };
  }

  function ballHit(x, y) {
    for (let i = balls.length - 1; i >= 0; i--) {
      const b = balls[i];
      if (b.dead || b.alpha <= 0.05) continue;
      const dx = x - b.x, dy = y - b.y;
      if (dx * dx + dy * dy <= (b.r + 4) * (b.r + 4)) return b;
    }
    return null;
  }

  function stackHit(x, y) {
    for (let s = stacks.length - 1; s >= 0; s--) {
      const st = stacks[s];
      if (st.alpha <= 0.35) continue;
      for (let i = 0; i < st.balls.length; i++) {
        const b = st.balls[i];
        const dx = x - b.x, dy = y - b.y;
        if (dx * dx + dy * dy <= (b.r + 3) * (b.r + 3)) return st;
      }
    }
    return null;
  }

  function hitPile(x, y) {
    if (!box || !pileW) return false;
    if (x < pileLeft + 1 || x > pileRight - 1) return false;
    if (y < pileTop - MAX_PILE - 11 || y > pileTop + 5) return false;
    const h = localPileHeight(x);
    return h > 0.45 && y >= pileTop - h - 8;
  }

  // Roll the ball through the snow cap: snow is packed in proportion to the
  // distance actually rolled through the pile (swept width × distance), not
  // time, so holding the ball still does not magically grow it.
  function gatherSnow(b, dist) {
    if (!pileW || dist <= 0) return 0;
    // Snow only sticks while the hand sweeps along the snow cap. Carrying the
    // ball in the air — or lowering it past the cap on its way somewhere else —
    // must not pack extra snow, even if the spring lags through the pile band.
    if (b.ty > pileTop + 6 || b.ty < pileTop - MAX_PILE - 11) return 0;
    if (b.y - b.r > pileTop + 12 || b.y + b.r < pileTop - MAX_PILE - 12) return 0;
    const hLocal = localPileHeight(b.x);
    if (hLocal <= 0.25) return 0;
    const snowY = pileTop - hLocal;
    if (b.y + b.r < snowY - 1) return 0;
    const reach = b.r * 0.9 + 5;
    const i0 = Math.max(0, Math.floor((b.x - reach - pileLeft) / COL_W));
    const i1 = Math.min(pileW - 1, Math.ceil((b.x + reach - pileLeft) / COL_W));
    if (i1 < i0) return 0;
    const weights = [];
    let total = 0;
    for (let i = i0; i <= i1; i++) {
      if (pile[i] <= 0.01) { weights.push(0); continue; }
      const cx = pileLeft + i * COL_W + COL_W * 0.5;
      const d = Math.abs(cx - b.x) / reach;
      const w = d >= 1 ? 0 : Math.pow(1 - d * d, 1.25);
      weights.push(w);
      total += w;
    }
    if (total <= 0.0001) return 0;
    const swept = Math.min(1400, 2 * b.r * dist * GATHER_EFF); // px²
    let budget = swept;
    let removed = 0;
    for (let i = i0; i <= i1 && budget > 0.001; i++) {
      const w = weights[i - i0];
      if (w <= 0) continue;
      const wantArea = Math.min(budget, swept * (w / total));
      const take = Math.min(pile[i], wantArea / COL_W);
      if (take <= 0) continue;
      pile[i] -= take;
      if (pile[i] < 0.01) pile[i] = 0;
      removed += take * COL_W;
      budget -= take * COL_W;
    }
    if (removed > 0) {
      b.gathered += removed;
      const nr = Math.min(MAX_BALL_R, Math.sqrt(b.r0 * b.r0 + b.gathered / Math.PI));
      if (nr > b.r) b.r = nr;
    }
    return removed;
  }

  function spawnPuff(x, y, n, power) {
    for (let i = 0; i < n; i++) {
      const a = Math.random() * Math.PI - Math.PI;
      const sp = (12 + Math.random() * 34) * (power || 1);
      puffs.push({
        x: x + (Math.random() - 0.5) * 8, y: y + (Math.random() - 0.5) * 3,
        vx: Math.sin(a) * sp, vy: -Math.abs(Math.cos(a)) * sp * 0.85,
        r: 0.8 + Math.random() * 1.7, life: 0.32 + Math.random() * 0.22, max: 0.54,
      });
    }
    if (puffs.length > 110) puffs.splice(0, puffs.length - 110);
  }

  /* ---------- snowmen ---------- */

  function layoutStack(st) {
    for (let i = 0; i < st.balls.length; i++) {
      const b = st.balls[i];
      if (i === 0) {
        b.x = st.baseX;
        b.y = st.groundY - b.r;
      } else {
        const below = st.balls[i - 1];
        b.x = st.baseX + (b.offX || 0);
        b.y = below.y - (below.r + b.r) * 0.94;
      }
      b.vx = 0; b.vy = 0;
    }
  }

  function wobbleStack(st, amp, dur) {
    st.wobbleAmp = Math.max(st.wobbleAmp || 0, amp);
    st.wobbleDur = dur || 0.8;
    st.wobbleT = st.wobbleDur;
  }

  function stackWobbleAngle(st) {
    if (!st.wobbleT || !st.wobbleDur) return 0;
    const k = clamp(st.wobbleT / st.wobbleDur, 0, 1);
    return Math.sin((1 - k) * Math.PI * 5) * (st.wobbleAmp || 0.08) * k;
  }

  function canStackOn(b, lower) {
    if (!b || !lower) return false;
    if (b.r < MIN_STACK_R || lower.r < MIN_STACK_R) return false;
    if (b.r > lower.r * 1.16 + 0.4) return false;
    if (b.vy < -80) return false;
    if (b.y >= lower.y) return false;
    const dx = Math.abs(b.x - lower.x);
    return dx <= Math.max(4, Math.min(b.r, lower.r) * 0.92);
  }

  function createStack(lower, upper, existing) {
    let st = existing;
    if (!st) {
      st = {
        id: ++stackSeq, groundY: vh - 6, baseX: lower.x, balls: [lower, upper],
        dir: 1, complete: false, age: 0, alpha: 1, wobbleT: 0, wobbleDur: 1, wobbleAmp: 0,
      };
      stacks.push(st);
    } else {
      st.balls.push(upper);
    }
    const idx = st.balls.length - 1;
    if (idx === 1) {
      upper.offX = clamp(upper.x - st.baseX, -lower.r * 0.35, lower.r * 0.35);
    } else {
      upper.offX = clamp((upper.x - st.baseX) * 0.35, -3, 3);
    }
    lower.held = false; lower.settled = true; lower.vx = 0; lower.vy = 0; lower.spin = 0;
    upper.held = false; upper.settled = true; upper.vx = 0; upper.vy = 0; upper.spin = 0;
    upper.alpha = 1;
    layoutStack(st);
    const complete = st.balls.length >= MAX_STACK;
    wobbleStack(st, complete ? 1.15 : 0.65, complete ? 1.15 : 0.75);
    spawnPuff(upper.x, upper.y + upper.r * 0.55, 7, 0.8);
    if (complete && !st.complete) {
      st.complete = true;
      st.age = 0;
      st.dir = Math.random() < 0.5 ? -1 : 1;
      const base = st.balls[0];
      spawnPuff(upper.x, upper.y - upper.r * 0.6, 6, 0.65);
      spawnPuff(base.x - base.r * 0.5, base.y + base.r * 0.55, 4, 0.8);
      spawnPuff(base.x + base.r * 0.5, base.y + base.r * 0.55, 4, 0.8);
    }
    return st;
  }

  function resolveStaticCollision(b, o) {
    const dx = b.x - o.x, dy = b.y - o.y;
    const rr = b.r + o.r;
    const d2 = dx * dx + dy * dy;
    if (d2 >= rr * rr) return false;
    const d = Math.sqrt(d2) || 0.001;
    const nx = dx / d, ny = dy / d;
    b.x = o.x + nx * (rr + 0.05);
    b.y = o.y + ny * (rr + 0.05);
    const vn = b.vx * nx + b.vy * ny;
    if (vn < 0) {
      const rest = 0.28;
      b.vx -= (1 + rest) * vn * nx;
      b.vy -= (1 + rest) * vn * ny;
      b.vx *= 0.86;
      b.vy *= 0.9;
      if (vn < -160) spawnPuff(b.x - nx * b.r, b.y - ny * b.r, 2, 0.5);
    }
    // A ball that lands cleanly on top of a ball it cannot stack on rolls off.
    if (ny < -0.6 && Math.abs(b.vx) < 10) b.vx += (Math.random() < 0.5 ? -1 : 1) * 24;
    b.spin = b.vx / Math.max(4, b.r);
    return true;
  }

  function updateHeld(b, dt) {
    const lo = b.r + 2;
    const hiX = Math.max(lo, vw - b.r - 2);
    const hiY = Math.max(lo, vh - b.r - 2);
    let dx = 0;
    if (reduced) {
      const nx = clamp(b.tx, lo, hiX);
      const ny = clamp(b.ty, lo, hiY);
      dx = nx - b.x;
      b.x = nx;
      b.y = ny;
      b.vx = 0;
      b.vy = 0;
    } else {
      const tx = clamp(b.tx, lo, hiX);
      const ty = clamp(b.ty, lo, hiY);
      // Sub-step the spring so it stays critically damped and never oscillates
      // on slow frames (dt is clamped at 50 ms, which is too coarse for K=360).
      const steps = Math.max(1, Math.ceil(dt / 0.01));
      const h = dt / steps;
      for (let s = 0; s < steps; s++) {
        const ax = (tx - b.x) * FOLLOW_K - b.vx * FOLLOW_D;
        const ay = (ty - b.y) * FOLLOW_K - b.vy * FOLLOW_D;
        b.vx += ax * h;
        b.vy += ay * h;
        const sp = Math.hypot(b.vx, b.vy);
        if (sp > 2400) { b.vx = b.vx / sp * 2400; b.vy = b.vy / sp * 2400; }
        const px = b.x;
        b.x += b.vx * h;
        b.y += b.vy * h;
        if (b.x < lo) { b.x = lo; b.vx = Math.max(0, b.vx * 0.2); }
        else if (b.x > hiX) { b.x = hiX; b.vx = Math.min(0, b.vx * 0.2); }
        if (b.y < lo) { b.y = lo; b.vy = Math.max(0, b.vy * 0.2); }
        else if (b.y > hiY) { b.y = hiY; b.vy = Math.min(0, b.vy * 0.2); }
        dx += b.x - px;
      }
    }
    b.rot += dx / Math.max(5, b.r);
    const moved = Math.abs(dx) + (reduced ? 0 : Math.abs(b.vy * dt));
    const removed = gatherSnow(b, moved);
    if (removed > 0) {
      b.puffAcc += moved;
      if (!reduced && b.puffAcc > 13) {
        b.puffAcc = 0;
        spawnPuff(b.x - Math.sign(dx || 1) * b.r * 0.55, b.y + b.r * 0.55, 1, 0.55);
      }
    }
  }

  function updateBalls(dt) {
    for (let k = 0; k < balls.length; k++) {
      const b = balls[k];
      if (b.dead) continue;
      if (b.held) {
        updateHeld(b, dt);
        continue;
      }
      if (b.settled) {
        b.groundT += dt;
        if (b.groundT > 12) b.alpha -= dt / 1.4;
        if (b.alpha <= 0) b.dead = true;
        continue;
      }
      b.vy += GRAVITY * dt;
      b.x += b.vx * dt;
      b.y += b.vy * dt;
      b.rot += b.spin * dt;
      const lo = b.r + 4, hi = Math.max(lo, vw - b.r - 4);
      if (b.x < lo) { b.x = lo; b.vx = Math.abs(b.vx) * 0.42; b.spin = b.vx / b.r; }
      else if (b.x > hi) { b.x = hi; b.vx = -Math.abs(b.vx) * 0.42; b.spin = b.vx / b.r; }
      if (b.y < b.r + 4 && b.vy < 0) { b.y = b.r + 4; b.vy = Math.abs(b.vy) * 0.32; }

      // Try to set the ball onto another resting ball (snowman building).
      let handled = false;
      for (let j = 0; j < balls.length && !handled; j++) {
        const o = balls[j];
        if (o === b || o.dead || !o.settled || o.alpha < 0.9) continue;
        const rr = b.r + o.r;
        const dx = b.x - o.x, dy = b.y - o.y;
        if (dx * dx + dy * dy > (rr + 1) * (rr + 1)) continue;
        if (canStackOn(b, o)) {
          b.dead = true;
          o.dead = true;
          createStack(o, b, null);
          handled = true;
          break;
        }
        resolveStaticCollision(b, o);
      }
      if (handled) continue;

      for (let s = 0; s < stacks.length && !handled; s++) {
        const st = stacks[s];
        if (st.alpha < 0.9) continue;
        const top = st.balls[st.balls.length - 1];
        if (st.balls.length < MAX_STACK) {
          const rr = b.r + top.r;
          const dx = b.x - top.x, dy = b.y - top.y;
          if (dx * dx + dy * dy <= (rr + 1) * (rr + 1) && canStackOn(b, top)) {
            b.dead = true;
            createStack(top, b, st);
            handled = true;
            break;
          }
        }
        for (let i = 0; i < st.balls.length; i++) resolveStaticCollision(b, st.balls[i]);
      }
      if (handled) continue;

      const floor = vh - b.r - 6;
      if (b.y >= floor) {
        b.y = floor;
        if (b.vy > 110) {
          spawnPuff(b.x, vh - 8, Math.min(8, 3 + Math.floor(b.vy / 280)), 0.85);
          b.vy = -b.vy * 0.36;
          b.vx *= 0.84;
          b.spin = b.vx / Math.max(4, b.r);
        } else {
          b.vy = 0;
          b.vx *= Math.max(0, 1 - dt * 2.4);
          b.spin = b.vx / Math.max(4, b.r);
          if (Math.abs(b.vx) < 5) { b.vx = 0; b.spin = 0; b.settled = true; b.groundT = 0; }
        }
      }
    }

    for (let s = stacks.length - 1; s >= 0; s--) {
      const st = stacks[s];
      st.age += dt;
      if (st.wobbleT > 0) st.wobbleT = Math.max(0, st.wobbleT - dt);
      const lifeMax = st.complete ? STACK_LIFE : STACK_LIFE_PARTIAL;
      if (st.age > lifeMax) st.alpha -= dt / STACK_FADE;
      if (st.alpha <= 0) {
        spawnPuff(st.baseX, vh - 14, 8, 0.85);
        stacks.splice(s, 1);
        continue;
      }
      layoutStack(st);
    }

    for (let k = puffs.length - 1; k >= 0; k--) {
      const p = puffs[k];
      p.life -= dt;
      if (p.life <= 0) { puffs.splice(k, 1); continue; }
      p.vy += 260 * dt;
      p.x += p.vx * dt;
      p.y += p.vy * dt;
      p.vx *= Math.max(0, 1 - dt * 2.2);
    }

    let anyDead = false;
    for (const b of balls) { if (b.dead) { anyDead = true; break; } }
    if (anyDead) balls = balls.filter(function (b) { return !b.dead; });
  }

  function setHover(on) {
    if (grabHover === on) return;
    grabHover = on;
    if (!rolling) setCursorClasses(on, false);
  }

  function uiBlocks(target) {
    return !!(target && target.closest && target.closest(".overlay, .modal, .popover, .pop, .drop-overlay, .toast-root, .pets-layer"));
  }

  function onPointerDown(e) {
    if (!enabled) return;
    if (e.button !== undefined && e.button !== 0) return;
    if (uiBlocks(e.target)) return;
    const x = e.clientX, y = e.clientY;
    const shot = stackHit(x, y);
    if (shot) {
      wobbleStack(shot, 1, 0.9);
      spawnPuff(x, y, 5, 0.7);
      suppressClickUntil = performance.now() + 180;
      e.preventDefault();
      e.stopPropagation();
      drawScene();
      return;
    }
    measureComposer(performance.now(), true);
    if (!box) return;
    let b = ballHit(x, y);
    if (b) {
      const idx = balls.indexOf(b);
      if (idx >= 0) balls.splice(idx, 1);
      balls.push(b);
      b.held = true; b.settled = false; b.groundT = 0; b.alpha = 1;
      b.vx = 0; b.vy = 0; b.spin = 0;
      b.grabDX = b.x - x;
      b.grabDY = b.y - y;
    } else if (hitPile(x, y)) {
      b = makeBall(x, y);
      balls.push(b);
      b.grabDX = 0;
      b.grabDY = 0;
      if (reduced) gatherSnow(b, 20);
    } else {
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    b.tx = x + b.grabDX;
    b.ty = y + b.grabDY;
    rolling = b;
    pointerId = e.pointerId;
    b.px = x; b.py = y; b.pt = performance.now();
    b.svx = 0; b.svy = 0;
    setCursorClasses(false, true);
    grabHover = false;
    ensureLoop();
  }

  function onPointerMove(e) {
    if (!enabled) return;
    const x = e.clientX, y = e.clientY;
    if (rolling) {
      if (pointerId !== null && e.pointerId !== undefined && e.pointerId !== pointerId) return;
      if (e.buttons === 0 && e.pointerType !== "touch") {
        // Button was released outside the window: drop the ball normally.
        releaseRolling(false);
        return;
      }
      e.preventDefault();
      const now = performance.now();
      const dt = Math.max(0.008, (now - rolling.pt) / 1000);
      const dx = x - rolling.px, dy = y - rolling.py;
      const ivx = clamp(dx / dt, -1600, 1600), ivy = clamp(dy / dt, -1600, 1600);
      rolling.svx = rolling.svx * 0.5 + ivx * 0.5;
      rolling.svy = rolling.svy * 0.5 + ivy * 0.5;
      rolling.px = x; rolling.py = y; rolling.pt = now;
      rolling.tx = x + rolling.grabDX;
      rolling.ty = y + rolling.grabDY;
      if (reduced) { updateHeld(rolling, dt); drawScene(); }
      return;
    }
    if (e.pointerType === "touch" || uiBlocks(e.target)) { setHover(false); return; }
    setHover(!!ballHit(x, y) || !!stackHit(x, y) || hitPile(x, y));
  }

  function releaseRolling(fadeVel) {
    if (!rolling) return;
    const b = rolling;
    rolling = null;
    pointerId = null;
    b.held = false;
    suppressClickUntil = performance.now() + 180;
    if (reduced) {
      b.x = clamp(b.x, b.r + 4, Math.max(b.r + 4, vw - b.r - 4));
      b.y = clamp(b.y, b.r + 4, Math.max(b.r + 4, vh - b.r - 6));
      b.vx = 0; b.vy = 0;
      b.settled = true; b.groundT = 0; b.alpha = 1;
      setCursorClasses(false, false);
      drawScene();
      if (!raf) stopLoop();
      return;
    }
    const idle = performance.now() - b.pt > 110;
    if (fadeVel || idle) {
      b.vx = 0; b.vy = 0;
    } else {
      b.vx = clamp(b.svx, -1300, 1300);
      b.vy = clamp(b.svy, -1300, 900);
    }
    b.spin = b.vx / Math.max(5, b.r);
    setCursorClasses(false, false);
  }

  function onPointerUp(e) {
    if (!rolling) return;
    if (pointerId !== null && e.pointerId !== undefined && e.pointerId !== pointerId) return;
    releaseRolling(false);
  }

  function onClickCapture(e) {
    if (performance.now() < suppressClickUntil) {
      suppressClickUntil = 0;
      e.preventDefault();
      e.stopPropagation();
    }
  }

  function onWindowBlur() {
    if (rolling) releaseRolling(true);
    setCursorClasses(false, false);
    grabHover = false;
  }

  /* ---------- drawing ---------- */

  function smoothedHeights() {
    const out = new Array(pileW);
    for (let i = 0; i < pileW; i++) {
      let s = 0, n = 0;
      for (let j = i - 2; j <= i + 2; j++) {
        if (j < 0 || j >= pileW) continue;
        s += pile[j]; n++;
      }
      let h = s / Math.max(1, n);
      const e = edgeFactor(i);
      h *= 0.35 + 0.65 * e;
      if (i === 0 || i === pileW - 1) h = 0;
      out[i] = Math.max(0, h);
    }
    return out;
  }

  function ridgePoints(hs) {
    // Column-centre points plus both feet at the composer top edge.
    const pts = [{ x: pileLeft, y: pileTop }];
    for (let i = 0; i < pileW; i++) {
      pts.push({
        x: Math.min(pileRight, pileLeft + i * COL_W + COL_W * 0.5),
        y: pileTop - hs[i],
      });
    }
    pts.push({ x: pileRight, y: pileTop });
    return pts;
  }

  // Traces a smooth C1 ridge curve from the left foot to the right foot.
  function traceRidge(pts) {
    ctx.moveTo(pts[0].x, pts[0].y);
    for (let i = 1; i < pts.length - 1; i++) {
      const mx = (pts[i].x + pts[i + 1].x) * 0.5;
      const my = (pts[i].y + pts[i + 1].y) * 0.5;
      ctx.quadraticCurveTo(pts[i].x, pts[i].y, mx, my);
    }
    const last = pts[pts.length - 1], prev = pts[pts.length - 2];
    ctx.quadraticCurveTo(prev.x, prev.y, last.x, last.y);
  }

  function drawPile() {
    if (!ctx) return;
    if (!box || !pileW) { updateStats(); return; }
    let maxH = 0, sum = 0;
    for (let i = 0; i < pileW; i++) {
      const h = pile[i];
      if (h > maxH) maxH = h;
      sum += h;
    }
    updateStats(maxH, sum);
    if (maxH < 0.25) return;
    const hs = smoothedHeights();
    let smoothMax = 0;
    for (let i = 0; i < pileW; i++) if (hs[i] > smoothMax) smoothMax = hs[i];
    if (smoothMax < 0.2) return;
    const baseY = pileTop + 0.8;
    const pts = ridgePoints(hs);

    const buildPath = function () {
      ctx.beginPath();
      ctx.moveTo(pileLeft, baseY);
      ctx.lineTo(pileLeft, pileTop);
      traceRidge(pts);
      ctx.lineTo(pileRight, baseY);
      ctx.closePath();
    };

    const grad = ctx.createLinearGradient(0, pileTop - smoothMax, 0, baseY);
    grad.addColorStop(0, "rgba(" + pal.top + ",0.98)");
    grad.addColorStop(0.55, "rgba(" + pal.mid + ",0.96)");
    grad.addColorStop(1, "rgba(" + pal.shade + ",0.9)");

    // soft body with a gentle drop shadow that anchors it to the composer edge
    ctx.save();
    buildPath();
    ctx.shadowColor = "rgba(" + pal.shadow + ",0.34)";
    ctx.shadowBlur = 6;
    ctx.shadowOffsetY = 2;
    ctx.fillStyle = grad;
    ctx.fill();
    ctx.restore();

    // inner shading + frost freckles clipped to the cap
    ctx.save();
    buildPath();
    ctx.clip();
    const shade = ctx.createLinearGradient(0, pileTop - smoothMax, 0, baseY);
    shade.addColorStop(0, "rgba(" + pal.shade + ",0)");
    shade.addColorStop(0.72, "rgba(" + pal.shade + ",0.12)");
    shade.addColorStop(1, "rgba(" + pal.shade + ",0.42)");
    ctx.fillStyle = shade;
    ctx.fillRect(pileLeft, pileTop - smoothMax - 1, pileRight - pileLeft, smoothMax + 3);
    ctx.fillStyle = "rgba(" + pal.top + ",0.75)";
    for (let i = 3; i < pileW - 3; i += 7) {
      const seed = Math.sin(i * 12.9898 + 4.1) * 43758.5453;
      const fr = seed - Math.floor(seed);
      const seed2 = Math.sin(i * 78.233 + 1.7) * 12543.853;
      const fr2 = seed2 - Math.floor(seed2);
      const h = hs[i];
      if (h < 2.2) continue;
      const x = pileLeft + i * COL_W + fr * COL_W;
      const y = pileTop - h * (0.3 + fr2 * 0.5);
      ctx.beginPath();
      ctx.arc(x, y, 0.55 + fr2 * 0.55, 0, TAU);
      ctx.fill();
    }
    ctx.restore();

    // bright ridge line
    ctx.save();
    ctx.beginPath();
    traceRidge(pts);
    ctx.strokeStyle = "rgba(" + pal.ridge + ",0.62)";
    ctx.lineWidth = 1.1;
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    ctx.stroke();
    ctx.restore();

    // tiny sparkles that twinkle on the cap
    for (let i = 5; i < pileW - 5; i += 11) {
      const seed = Math.sin(i * 91.7 + 3.3) * 2741.31;
      const fr = seed - Math.floor(seed);
      const h = hs[i];
      if (h < 2.4) continue;
      const tw = 0.5 + 0.5 * Math.sin(time * 2.1 + i * 0.7 + fr * 6);
      if (tw < 0.55) continue;
      const x = pileLeft + i * COL_W + fr * COL_W;
      const y = pileTop - h * (0.45 + 0.35 * fr);
      ctx.save();
      ctx.globalAlpha = (tw - 0.55) * 1.9;
      ctx.strokeStyle = "rgba(" + pal.top + ",0.95)";
      ctx.lineWidth = 1;
      ctx.lineCap = "round";
      const s = 1.4 + fr * 1.4;
      ctx.beginPath();
      ctx.moveTo(x - s, y); ctx.lineTo(x + s, y);
      ctx.moveTo(x, y - s); ctx.lineTo(x, y + s);
      ctx.stroke();
      ctx.restore();
    }
  }

  function drawBall(b, alphaMul) {
    const r = b.r;
    const alpha = b.alpha * (alphaMul === undefined ? 1 : alphaMul);
    ctx.save();
    ctx.globalAlpha = alpha;
    const g = ctx.createRadialGradient(b.x - r * 0.36, b.y - r * 0.42, r * 0.12, b.x, b.y, r * 1.06);
    g.addColorStop(0, "rgba(255,255,255,0.99)");
    g.addColorStop(0.5, "rgba(" + pal.mid + ",0.98)");
    g.addColorStop(0.86, "rgba(" + pal.shade + ",0.95)");
    g.addColorStop(1, "rgba(" + pal.shade + ",0.86)");
    ctx.beginPath();
    ctx.arc(b.x, b.y, r, 0, TAU);
    ctx.shadowColor = "rgba(" + pal.shadow + ",0.38)";
    ctx.shadowBlur = b.held ? 9 : 6;
    ctx.shadowOffsetY = b.held ? 4 : 2.5;
    ctx.fillStyle = g;
    ctx.fill();
    ctx.restore();

    // dimples that rotate as the ball rolls
    ctx.save();
    ctx.globalAlpha = alpha * 0.55;
    ctx.translate(b.x, b.y);
    ctx.rotate(b.rot);
    ctx.fillStyle = "rgba(" + pal.shade + ",0.7)";
    for (let k = 0; k < 4; k++) {
      const a = b.seed + k * 1.71;
      const d = r * (0.28 + 0.4 * ((Math.sin(b.seed * 3.1 + k * 2.3) + 1) / 2));
      const rr = Math.max(0.7, r * (0.11 + 0.05 * k));
      ctx.beginPath();
      ctx.arc(Math.cos(a) * d, Math.sin(a) * d, rr, 0, TAU);
      ctx.fill();
    }
    ctx.restore();

    // glossy highlight
    ctx.save();
    ctx.globalAlpha = alpha * 0.8;
    ctx.beginPath();
    ctx.arc(b.x, b.y, r * 0.68, Math.PI * 1.08, Math.PI * 1.52);
    ctx.strokeStyle = "rgba(255,255,255,0.9)";
    ctx.lineWidth = Math.max(1, r * 0.15);
    ctx.lineCap = "round";
    ctx.stroke();
    ctx.restore();
  }

  function drawSnowmanBack(st, alpha) {
    if (!st.complete || st.balls.length < MAX_STACK) return;
    const mid = st.balls[1];
    const arm = Math.max(5, mid.r * 0.95);
    ctx.save();
    ctx.globalAlpha = alpha;
    ctx.strokeStyle = "#6b452b";
    ctx.lineWidth = Math.max(1.3, mid.r * 0.11);
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    for (const side of [-1, 1]) {
      const sx = mid.x + side * mid.r * 0.72;
      const sy = mid.y - mid.r * 0.1;
      const ex = mid.x + side * (mid.r + arm);
      const ey = sy - mid.r * 0.58;
      ctx.beginPath();
      ctx.moveTo(sx, sy);
      ctx.lineTo(ex, ey);
      ctx.moveTo(sx + side * (mid.r + arm) * 0.36, sy - mid.r * 0.26);
      ctx.lineTo(sx + side * (mid.r + arm) * 0.42, sy - mid.r * 0.78);
      ctx.moveTo(sx + side * (mid.r + arm) * 0.6, sy - mid.r * 0.38);
      ctx.lineTo(sx + side * (mid.r + arm) * 0.84, sy - mid.r * 0.52);
      ctx.stroke();
    }
    ctx.restore();
  }

  function drawSnowmanFront(st, alpha) {
    if (!st.complete || st.balls.length < MAX_STACK) return;
    const mid = st.balls[1], head = st.balls[2];
    const dir = st.dir || 1;
    const hr = head.r;
    ctx.save();
    ctx.globalAlpha = alpha;

    // Coal buttons down the middle ball.
    ctx.fillStyle = "#25282e";
    for (const t of [-0.4, 0, 0.4]) {
      ctx.beginPath();
      ctx.arc(mid.x, mid.y + mid.r * t, Math.max(0.85, mid.r * 0.105), 0, TAU);
      ctx.fill();
    }

    // Scarf wrapped around the neck.
    const neckY = head.y + hr * 0.8;
    const sc = "#d95f49", scDark = "#b54733";
    ctx.lineCap = "round";
    ctx.strokeStyle = scDark;
    ctx.lineWidth = Math.max(2.4, hr * 0.34);
    ctx.beginPath();
    ctx.moveTo(head.x - hr * 0.76, neckY + hr * 0.08);
    ctx.quadraticCurveTo(head.x + dir * hr * 0.1, neckY + hr * 0.34, head.x + hr * 0.76, neckY - hr * 0.05);
    ctx.stroke();
    ctx.strokeStyle = sc;
    ctx.lineWidth = Math.max(1.8, hr * 0.25);
    ctx.beginPath();
    ctx.moveTo(head.x - hr * 0.74, neckY + hr * 0.06);
    ctx.quadraticCurveTo(head.x + dir * hr * 0.1, neckY + hr * 0.3, head.x + hr * 0.74, neckY - hr * 0.06);
    ctx.stroke();
    const tailX = head.x - dir * hr * 0.58, tailY = neckY + hr * 0.12;
    ctx.fillStyle = sc;
    ctx.beginPath();
    ctx.moveTo(tailX - hr * 0.15, tailY);
    ctx.lineTo(tailX + hr * 0.13, tailY + hr * 0.04);
    ctx.lineTo(tailX + hr * 0.09 - dir * hr * 0.1, tailY + hr * 1.05);
    ctx.lineTo(tailX - hr * 0.13 - dir * hr * 0.1, tailY + hr * 1.0);
    ctx.closePath();
    ctx.fill();
    ctx.fillStyle = scDark;
    ctx.fillRect(tailX + Math.min(-hr * 0.1, hr * 0.02), tailY + hr * 0.82, hr * 0.2, hr * 0.08);

    // Smile: little coal dots curving up.
    ctx.fillStyle = "#25282e";
    for (let k = 0; k < 5; k++) {
      const a = -0.25 + k * 0.27;
      const sx = head.x + dir * (hr * 0.16 + Math.cos(a) * hr * 0.52);
      const sy = head.y + hr * 0.16 + Math.sin(a) * hr * 0.38;
      ctx.beginPath();
      ctx.arc(sx, sy, Math.max(0.6, hr * 0.062), 0, TAU);
      ctx.fill();
    }

    // Eyes.
    const e1x = head.x + dir * hr * 0.14, e1y = head.y - hr * 0.26;
    const e2x = head.x + dir * hr * 0.55, e2y = head.y - hr * 0.31;
    const er = Math.max(0.9, hr * 0.115);
    ctx.fillStyle = "#22262c";
    ctx.beginPath(); ctx.arc(e1x, e1y, er, 0, TAU); ctx.fill();
    ctx.beginPath(); ctx.arc(e2x, e2y, er, 0, TAU); ctx.fill();
    ctx.fillStyle = "rgba(255,255,255,.85)";
    ctx.beginPath(); ctx.arc(e1x - er * 0.3, e1y - er * 0.32, er * 0.34, 0, TAU); ctx.fill();
    ctx.beginPath(); ctx.arc(e2x - er * 0.3, e2y - er * 0.32, er * 0.34, 0, TAU); ctx.fill();

    // Carrot nose pointing in the facing direction.
    const nx = head.x + dir * hr * 0.1, ny = head.y + hr * 0.06;
    const tipX = head.x + dir * hr * 1.08, tipY = head.y + hr * 0.2;
    const grad = ctx.createLinearGradient(nx, ny, tipX, tipY);
    grad.addColorStop(0, "#f6a04a");
    grad.addColorStop(1, "#dd6f24");
    ctx.fillStyle = grad;
    ctx.beginPath();
    ctx.moveTo(nx, ny - hr * 0.17);
    ctx.quadraticCurveTo(head.x + dir * hr * 0.62, ny - hr * 0.06, tipX, tipY);
    ctx.quadraticCurveTo(head.x + dir * hr * 0.58, ny + hr * 0.18, nx, ny + hr * 0.18);
    ctx.closePath();
    ctx.fill();
    ctx.strokeStyle = "rgba(160,70,20,.35)";
    ctx.lineWidth = Math.max(0.5, hr * 0.03);
    ctx.stroke();
    ctx.restore();
  }

  function drawStack(st) {
    const alpha = st.alpha;
    const ang = stackWobbleAngle(st);
    ctx.save();
    if (ang) {
      ctx.translate(st.baseX, st.groundY);
      ctx.rotate(ang);
      ctx.translate(-st.baseX, -st.groundY);
    }
    drawSnowmanBack(st, alpha);
    for (let i = 0; i < st.balls.length; i++) drawBall(st.balls[i], alpha);
    drawSnowmanFront(st, alpha);
    ctx.restore();
  }

  function drawScene() {
    if (!ctx) return;
    ctx.clearRect(0, 0, vw, vh);
    ctx.fillStyle = "rgb(" + pal.flake + ")";
    for (let k = 0; k < flakes.length; k++) {
      const f = flakes[k];
      ctx.globalAlpha = f.alpha * pal.flakeA;
      ctx.beginPath();
      ctx.arc(f.x, f.y, f.r, 0, TAU);
      ctx.fill();
    }
    ctx.globalAlpha = 1;
    drawPile();
    for (let k = 0; k < puffs.length; k++) {
      const p = puffs[k];
      ctx.globalAlpha = Math.max(0, p.life / p.max) * 0.75;
      ctx.fillStyle = "rgb(" + pal.top + ")";
      ctx.beginPath();
      ctx.arc(p.x, p.y, Math.max(0.3, p.r * (p.life / p.max)), 0, TAU);
      ctx.fill();
    }
    ctx.globalAlpha = 1;
    for (let s = 0; s < stacks.length; s++) drawStack(stacks[s]);
    for (let k = 0; k < balls.length; k++) drawBall(balls[k]);
  }

  function seedStatic() {
    measureComposer(performance.now(), true);
    if (flakes.length) {
      for (let i = 0; i < flakes.length; i++) {
        const f = makeFlake(true);
        f.x = ((i * 197.3) % (vw + 20)) - 10;
        f.y = ((i * 131.7) % (vh + 20)) - 10;
        flakes[i] = f;
      }
    }
    if (pileW) {
      for (let i = 0; i < pileW; i++) {
        const e = edgeFactor(i);
        const h = e * (3.3 + 1.25 * Math.sin(i * 0.17) + 0.85 * Math.sin(i * 0.061 + 1.1));
        pile[i] = clamp(h, 0, MAX_PILE);
      }
    }
  }

  function loop(now) {
    raf = requestAnimationFrame(loop);
    if (!enabled || document.hidden) { lastTs = now; return; }
    if (viewportTiny()) {
      suspended = true;
      lastTs = now;
      return;
    }
    if (suspended) {
      suspended = false;
      resize();
      measureComposer(now, true);
      lastTs = now;
    }
    const dt = Math.min(0.05, Math.max(0.001, (now - lastTs) / 1000));
    lastTs = now;
    time += dt;
    measureComposer(now, true);
    if (!reduced) step(dt);
    updateBalls(dt);
    drawScene();
    if (reduced && !rolling) {
      // Static mode only animates while a snowball is held.
      if (!raf) return;
      stopLoop();
    }
  }

  function stopLoop() {
    if (raf) { cancelAnimationFrame(raf); raf = 0; }
  }

  function ensureLoop() {
    if (!enabled || raf) return;
    lastTs = performance.now();
    raf = requestAnimationFrame(loop);
  }

  function resetBalls() {
    balls = [];
    stacks = [];
    puffs = [];
    rolling = null;
    pointerId = null;
    grabHover = false;
    suppressClickUntil = 0;
    if (bound) {
      setCursorClasses(false, false);
    }
  }

  function setEnabled(on, theme) {
    if (theme) light = !!theme.light;
    updatePalette();
    if (on) {
      const c = ensureCanvas();
      if (!c) return;
      bind();
      bindObserver();
      const nowReduced = reducedMotion();
      if (enabled && c.classList.contains("show")) {
        if (nowReduced !== reduced) {
          reduced = nowReduced;
          if (reduced) {
            stopLoop();
            seedStatic();
            drawScene();
            settleReducedMotion();
          } else {
            if (settleTimer) { clearTimeout(settleTimer); settleTimer = 0; }
            time = 0; lastTs = performance.now();
            if (!raf) raf = requestAnimationFrame(loop);
          }
        }
        return;
      }
      enabled = true;
      reduced = nowReduced;
      resetBalls();
      resize();
      measureComposer(performance.now(), true);
      initFlakes();
      c.classList.add("show");
      if (reduced) {
        stopLoop();
        seedStatic();
        drawScene();
      } else {
        time = 0;
        lastTs = performance.now();
        stopLoop();
        raf = requestAnimationFrame(loop);
      }
    } else {
      enabled = false;
      stopLoop();
      if (settleTimer) { clearTimeout(settleTimer); settleTimer = 0; }
      resetBalls();
      if (canvas) canvas.classList.remove("show");
      if (ctx) ctx.clearRect(0, 0, vw, vh);
      flakes = [];
      pile = [];
      pileW = 0;
      pileMax = 0; pileAvg = 0; pileSum = 0;
    }
  }

  function setTheme(theme) {
    light = !!(theme && theme.light);
    updatePalette();
    if (enabled && reduced && !rolling) drawScene();
  }

  function debug() {
    if (enabled) updateStats();
    return {
      enabled: enabled,
      reduced: reduced,
      suspended: suspended,
      flakes: flakes.length,
      columns: pileW,
      pileMax: Number(pileMax.toFixed(2)),
      pileAvg: Number(pileAvg.toFixed(2)),
      pileSum: Number(pileSum.toFixed(1)),
      composer: box ? { left: Math.round(box.left), right: Math.round(box.right), top: Math.round(box.top), radius: Math.round(box.radius) } : null,
      pileSpan: pileW ? { left: Math.round(pileLeft), right: Math.round(pileRight) } : null,
      profile: pileW ? Array.from({ length: 9 }, function (_, k) {
        return Number(pileHeightAt(pileLeft + (k + 0.5) / 9 * (pileRight - pileLeft)).toFixed(2));
      }) : [],
      canvas: canvas ? { w: vw, h: vh } : null,
      rolling: !!rolling,
      balls: balls.length,
      ballList: balls.map(function (b) {
        return {
          x: Math.round(b.x), y: Math.round(b.y), r: Number(b.r.toFixed(2)),
          held: !!b.held, settled: !!b.settled, gathered: Number(b.gathered.toFixed(1)),
          alpha: Number((b.alpha === undefined ? 1 : b.alpha).toFixed(2)),
          vx: Math.round(b.vx), vy: Math.round(b.vy),
        };
      }),
      stacks: stacks.length,
      snowmen: stacks.map(function (st) {
        return {
          balls: st.balls.length,
          complete: !!st.complete,
          x: Math.round(st.baseX),
          alpha: Number(st.alpha.toFixed(2)),
          radii: st.balls.map(function (b) { return Number(b.r.toFixed(1)); }),
          face: st.complete ? (st.dir < 0 ? "left" : "right") : "",
          wobbling: st.wobbleT > 0,
        };
      }),
      puffs: puffs.length,
      grabHover: grabHover,
    };
  }

  return { setEnabled: setEnabled, setTheme: setTheme, debug: debug };
})();

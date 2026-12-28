// Desktop pets: one selectable mascot roaming the window — Claude, the blocky
// orange buddy, or bivir the beaver. It walks around, looks about, follows the
// cursor with its eyes and loves being petted.
"use strict";

function petEyes(cx1, cx2, cy, r, ink) {
  ink = ink || "#3a2a22";
  const q = (r + 1.2).toFixed(1);
  const w = ((r + 1.2) * 2).toFixed(1);
  const h = (r + 4).toFixed(1);
  const hi = (r * 0.36).toFixed(1);
  return '<g class="pet-eyes-open">' +
    '<ellipse cx="' + cx1 + '" cy="' + cy + '" rx="' + r + '" ry="' + (r + 0.7) + '" fill="' + ink + '"/>' +
    '<circle cx="' + (cx1 + 0.8) + '" cy="' + (cy - 1) + '" r="' + hi + '" fill="#fff" opacity=".92"/>' +
    '<ellipse cx="' + cx2 + '" cy="' + cy + '" rx="' + r + '" ry="' + (r + 0.7) + '" fill="' + ink + '"/>' +
    '<circle cx="' + (cx2 + 0.8) + '" cy="' + (cy - 1) + '" r="' + hi + '" fill="#fff" opacity=".92"/>' +
  '</g>' +
  '<g class="pet-eyes-closed" fill="none" stroke="' + ink + '" stroke-width="1.7" stroke-linecap="round">' +
    '<path d="M' + (cx1 - r - 1) + ' ' + cy + 'q' + q + ' ' + (r + 1) + ' ' + w + ' 0"/>' +
    '<path d="M' + (cx2 - r - 1) + ' ' + cy + 'q' + q + ' ' + (r + 1) + ' ' + w + ' 0"/>' +
  '</g>' +
  '<g class="pet-eyes-happy" fill="none" stroke="' + ink + '" stroke-width="1.9" stroke-linecap="round">' +
    '<path d="M' + (cx1 - r - 1) + ' ' + (cy + 1) + 'q' + q + ' -' + h + ' ' + w + ' 0"/>' +
    '<path d="M' + (cx2 - r - 1) + ' ' + (cy + 1) + 'q' + q + ' -' + h + ' ' + w + ' 0"/>' +
  '</g>';
}

// Claude — the blocky orange buddy: stubby side claws, four little
// legs, two big dark eyes and a tiny content smile.
function claudeSvg() {
  return '<svg class="pet-sprite" viewBox="0 0 64 64" aria-hidden="true">' +
    '<g class="pet-feet pet-feet-a">' +
      '<rect x="15.5" y="46" width="7" height="10" rx="3.2" fill="#c4613f"/>' +
      '<rect x="32.5" y="47" width="7" height="9.4" rx="3.2" fill="#c4613f"/>' +
    '</g>' +
    '<g class="pet-feet pet-feet-b">' +
      '<rect x="24.5" y="47" width="7" height="9.4" rx="3.2" fill="#c4613f"/>' +
      '<rect x="41.5" y="46" width="7" height="10" rx="3.2" fill="#c4613f"/>' +
    '</g>' +
    '<g class="pet-tail pet-tail-l"><rect x="3.6" y="29" width="9.6" height="15.4" rx="4.6" fill="#c96a4b"/>' +
      '<path d="M6.4 37.4h4.6" stroke="#a94f35" stroke-width="1.5" stroke-linecap="round" fill="none"/></g>' +
    '<g class="pet-tail pet-tail-r"><rect x="50.8" y="29" width="9.6" height="15.4" rx="4.6" fill="#c96a4b"/>' +
      '<path d="M53 37.4h4.6" stroke="#a94f35" stroke-width="1.5" stroke-linecap="round" fill="none"/></g>' +
    '<g class="pet-body-wrap">' +
      '<rect x="11" y="19" width="42" height="31" rx="9.5" fill="#d97757"/>' +
      '<path d="M14.5 24.5c3-4 8.2-5.5 17.5-5.5s14.5 1.5 17.5 5.5c-4.6-1.7-10.3-2.4-17.5-2.4s-12.9.7-17.5 2.4Z" fill="#e99072" opacity=".7"/>' +
      '<rect x="14.4" y="42.4" width="35.2" height="5.4" rx="2.7" fill="#bd5a3b" opacity=".42"/>' +
      '<ellipse class="pet-blush" cx="19.4" cy="39.8" rx="3.5" ry="2.15" fill="#ff9c8b" opacity=".48"/>' +
      '<ellipse class="pet-blush" cx="44.6" cy="39.8" rx="3.5" ry="2.15" fill="#ff9c8b" opacity=".48"/>' +
      petEyes(25.6, 38.4, 33.2, 3.1, "#241512") +
      '<g class="pet-mouth-normal"><path d="M29.2 40.6q2.8 2.5 5.6 0" stroke="#7a3524" stroke-width="1.5" fill="none" stroke-linecap="round"/></g>' +
      '<g class="pet-mouth-happy"><path d="M28.6 40.4q3.4 5.2 6.8 0Z" fill="#8a3a28"/>' +
        '<path d="M30.9 43.1h2.2l-.35 2.5a.78.78 0 0 1-1.5 0Z" fill="#ff8b98"/></g>' +
    '</g>' +
  '</svg>';
}

// bivir the beaver — the brand mascot as a chubby brown beaver: round ears,
// pale belly and muzzle, famous front teeth, little paws and a broad flat tail.
function bivirSvg() {
  return '<svg class="pet-sprite" viewBox="0 0 64 64" aria-hidden="true">' +
    '<g class="pet-tail">' +
      '<path d="M18 43.4C10.6 41.4 3.4 44.6 2.2 51.4 1.2 57 7.8 60.8 15 58.6 20.4 56.9 23.2 51.6 22.6 46.4Z" fill="#7c4a2b"/>' +
      '<path d="M7.4 48.4l9 5M6.2 53.2l11 5.6M12.6 45.4l8.4 4.8M4.8 56.8l6.2 2.6" stroke="#5f371f" stroke-width="1.05" stroke-linecap="round" fill="none" opacity=".72"/>' +
    '</g>' +
    '<g class="pet-arm pet-arm-l"><ellipse cx="14.8" cy="39.6" rx="4.2" ry="6.6" fill="#8f552e"/></g>' +
    '<g class="pet-arm pet-arm-r"><ellipse cx="53.2" cy="39.6" rx="4.2" ry="6.6" fill="#8f552e"/></g>' +
    '<g class="pet-feet pet-feet-a"><ellipse cx="23.6" cy="55.4" rx="6.6" ry="4.4" fill="#7c4a2b"/></g>' +
    '<g class="pet-feet pet-feet-b"><ellipse cx="44.4" cy="55.4" rx="6.6" ry="4.4" fill="#7c4a2b"/></g>' +
    '<g class="pet-body-wrap">' +
      '<g class="pet-ear pet-ear-l"><circle cx="18.6" cy="16.6" r="5.6" fill="#8b502c"/><circle cx="18.6" cy="16.6" r="3" fill="#cf9066"/></g>' +
      '<g class="pet-ear pet-ear-r"><circle cx="49.4" cy="16.6" r="5.6" fill="#8b502c"/><circle cx="49.4" cy="16.6" r="3" fill="#cf9066"/></g>' +
      '<rect x="14.2" y="12.6" width="39.6" height="43.4" rx="17.5" fill="#a9683a"/>' +
      '<path d="M18.8 19.6c3.2-4.4 8.8-6.2 17.2-6.2s14 1.8 17.2 6.2c-4.7-2-10.3-2.8-17.2-2.8s-12.5.8-17.2 2.8Z" fill="#c58250" opacity=".62"/>' +
      '<ellipse cx="34.4" cy="45.6" rx="13.2" ry="9.6" fill="#f1d4ab"/>' +
      '<path d="M24.4 45.2c2.2 5.4 16.2 5.4 20.4 0" stroke="#e2bd8a" stroke-width="1.2" fill="none" stroke-linecap="round" opacity=".7"/>' +
      '<ellipse class="pet-blush" cx="21.4" cy="37.2" rx="3.5" ry="2.2" fill="#ff9b8a" opacity=".46"/>' +
      '<ellipse class="pet-blush" cx="47.4" cy="37.2" rx="3.5" ry="2.2" fill="#ff9b8a" opacity=".46"/>' +
      '<ellipse cx="34.4" cy="37" rx="11" ry="8" fill="#f4d9b4"/>' +
      petEyes(27.6, 41.2, 27.2, 2.9, "#2a1810") +
      '<ellipse cx="34.4" cy="33.9" rx="4.3" ry="3" fill="#3b2418"/>' +
      '<ellipse cx="33.2" cy="32.9" rx="1.5" ry=".8" fill="#7a5744" opacity=".8"/>' +
      '<g class="pet-mouth-normal">' +
        '<rect x="30.9" y="37.2" width="3.3" height="5" rx="1.1" fill="#fffdf6" stroke="#d7bd96" stroke-width=".55"/>' +
        '<rect x="34.6" y="37.2" width="3.3" height="5" rx="1.1" fill="#fffdf6" stroke="#d7bd96" stroke-width=".55"/>' +
        '<path d="M27.6 43.6q6.8 2.6 13.6 0" stroke="#6b3d26" stroke-width="1.15" fill="none" stroke-linecap="round"/>' +
      '</g>' +
      '<g class="pet-mouth-happy">' +
        '<path d="M27.8 39.4q6.6 9.6 13.2 0Z" fill="#5a2c20"/>' +
        '<rect x="30.9" y="38" width="3.3" height="4.8" rx="1.1" fill="#fffdf6"/>' +
        '<rect x="34.6" y="38" width="3.3" height="4.8" rx="1.1" fill="#fffdf6"/>' +
        '<path d="M31.8 44.9q2.6 3 5.2 0Z" fill="#ff8b98"/>' +
      '</g>' +
    '</g>' +
  '</svg>';
}

function normalizePetKind(kind) {
  const k = String(kind == null ? "" : kind).trim().toLowerCase();
  if (k === "bivir") return "bivir";
  // Legacy "clawd" is accepted as an alias for the renamed Claude pet.
  return "claude";
}

function petSvg(kind) {
  return normalizePetKind(kind) === "bivir" ? bivirSvg() : claudeSvg();
}

const PET_KINDS = ["claude", "bivir"];

const PET_DEFS = {
  claude: { kind: "claude", size: 60, speed: 46 },
  bivir: { kind: "bivir", size: 64, speed: 42 },
};

const PetsFX = (function () {
  const pets = [];
  let layer = null;
  let enabled = false;
  let raf = 0;
  let lastTs = 0;
  let totalPets = 0;
  let cursor = { x: -9999, y: -9999, t: 0 };
  let bound = false;
  let reduced = false;
  let light = false;
  let activeKind = "claude";

  function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }

  function reducedMotion() {
    return !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  }

  function ensureLayer() {
    if (layer && document.body.contains(layer)) return layer;
    layer = document.getElementById("pets-layer");
    if (!layer) {
      layer = document.createElement("div");
      layer.id = "pets-layer";
      layer.className = "pets-layer";
      layer.setAttribute("aria-hidden", "true");
      const app = document.getElementById("app");
      (app || document.body).appendChild(layer);
    }
    return layer;
  }

  function bounds(p) {
    const w = Math.max(320, window.innerWidth);
    const h = Math.max(240, window.innerHeight);
    const padX = p.size * 0.5 + 4;
    return { minX: padX, maxX: w - padX, minY: 82, maxY: h - 18 };
  }

  function place(p) {
    const tx = p.x - p.size / 2;
    const ty = p.y - p.size;
    p.el.style.transform = "translate3d(" + tx.toFixed(1) + "px," + ty.toFixed(1) + "px,0)";
  }

  function buildPet(def) {
    const el = document.createElement("div");
    el.className = "pet";
    el.dataset.kind = def.kind;
    el.dataset.dir = "right";
    el.style.setProperty("--pet-size", def.size + "px");
    el.innerHTML =
      '<span class="pet-shadow" aria-hidden="true"></span>' +
      '<div class="pet-hop"><div class="pet-flip">' + petSvg(def.kind) + '</div></div>' +
      '<span class="pet-zzz" aria-hidden="true">z</span>';
    return el;
  }

  function spawnHearts(p, count) {
    if (!layer) return;
    const r = p.el.getBoundingClientRect();
    for (let i = 0; i < count; i++) {
      const h = document.createElement("span");
      h.className = "pet-heart";
      h.textContent = "\u2665";
      const sx = r.left + r.width * (0.28 + Math.random() * 0.44);
      const sy = r.top + r.height * (0.08 + Math.random() * 0.14);
      h.style.left = sx.toFixed(1) + "px";
      h.style.top = sy.toFixed(1) + "px";
      h.style.setProperty("--dx", (Math.random() * 34 - 17).toFixed(1) + "px");
      h.style.setProperty("--rot", (Math.random() * 30 - 15).toFixed(0) + "deg");
      h.style.fontSize = (11 + Math.random() * 8).toFixed(0) + "px";
      h.style.animationDelay = (i * 0.045).toFixed(2) + "s";
      layer.appendChild(h);
      setTimeout(function () { if (h.parentNode) h.parentNode.removeChild(h); }, 1250);
    }
  }

  function wake(p, now) {
    if (p.state !== "sleep") return;
    p.el.classList.remove("sleep");
    p.state = "idle";
    p.stateUntil = now + 280 + Math.random() * 420;
    p.nextLookAt = now;
  }

  function releaseAll() {
    for (const p of pets) p.holding = false;
  }

  function petNow(p, soft) {
    const now = performance.now();
    p.happyUntil = now + (soft ? 680 : 1050);
    p.state = "petted";
    p.el.classList.remove("sleep", "walking");
    p.el.classList.add("happy", "petted");
    if (!soft) {
      p.el.classList.remove("hop");
      void p.el.offsetWidth;
      p.el.classList.add("hop");
      setTimeout(function () { p.el.classList.remove("hop"); }, 640);
      spawnHearts(p, 4 + Math.floor(Math.random() * 3));
    } else {
      spawnHearts(p, 1 + Math.floor(Math.random() * 2));
    }
    p.stats.pets++;
    totalPets++;
    if (now - cursor.t < 2500 && cursor.x > -9000) {
      p.dir = cursor.x >= p.x ? 1 : -1;
      p.el.dataset.dir = p.dir < 0 ? "left" : "right";
    }
    p.nextBlink = Math.max(p.nextBlink, p.happyUntil + 300);
  }

  function bindPet(p) {
    const el = p.el;
    el.addEventListener("pointerenter", function () {
      if (!enabled) return;
      p.hovered = true;
      el.classList.add("hovered");
      if (p.state === "sleep") wake(p, performance.now());
    });
    el.addEventListener("pointerleave", function () {
      p.hovered = false;
      el.classList.remove("hovered");
    });
    el.addEventListener("pointerdown", function (e) {
      if (!enabled) return;
      if (e.button !== undefined && e.button !== 0) return;
      e.preventDefault();
      e.stopPropagation();
      p.hovered = true;
      p.holding = true;
      try { el.setPointerCapture(e.pointerId); } catch (_) { /* ignore */ }
      petNow(p, false);
      p.lastHoldAt = performance.now();
    });
    const release = function (e) {
      if (!p.holding) return;
      p.holding = false;
      try { el.releasePointerCapture(e.pointerId); } catch (_) { /* ignore */ }
    };
    el.addEventListener("pointerup", release);
    el.addEventListener("pointercancel", release);
    el.addEventListener("lostpointercapture", function () { p.holding = false; });
    el.addEventListener("click", function (e) { e.preventDefault(); e.stopPropagation(); });
    el.addEventListener("contextmenu", function (e) { e.preventDefault(); e.stopPropagation(); });
  }

  function destroyPet() {
    for (const p of pets) {
      if (p.el && p.el.parentNode) p.el.parentNode.removeChild(p.el);
    }
    pets.length = 0;
  }

  function createPet(kind) {
    const host = ensureLayer();
    destroyPet();
    const def = PET_DEFS[normalizePetKind(kind)];
    const el = buildPet(def);
    host.appendChild(el);
    const p = {
      kind: def.kind, size: def.size, speed: def.speed, el: el,
      x: 0, y: 0, dir: 1, state: "idle", stateUntil: 0,
      targetX: 0, targetY: 0, lookX: 0, lookY: 0, lookTX: 0, lookTY: 0,
      nextLookAt: 0, nextBlink: 0, blinkUntil: 0, happyUntil: 0,
      holding: false, hovered: false, lastHoldAt: 0, stats: { pets: 0 },
    };
    const b = bounds(p);
    const w = Math.max(320, window.innerWidth);
    const h = Math.max(240, window.innerHeight);
    p.x = clamp(w * (0.28 + Math.random() * 0.36), b.minX, b.maxX);
    p.y = clamp(h * (0.62 + Math.random() * 0.14), b.minY, b.maxY);
    const now = performance.now();
    p.stateUntil = now + 900;
    p.nextBlink = now + 900 + Math.random() * 2200;
    p.nextLookAt = now + Math.random() * 500;
    bindPet(p);
    pets.push(p);
    place(p);
  }

  function pickTarget(p, now, b) {
    p.state = "walk";
    p.el.classList.remove("sleep");
    if (Math.random() < 0.45) {
      const ang = Math.random() * Math.PI * 2;
      const dist = 110 + Math.random() * 230;
      p.targetX = clamp(p.x + Math.cos(ang) * dist, b.minX, b.maxX);
      p.targetY = clamp(p.y + Math.sin(ang) * dist * 0.7, b.minY, b.maxY);
    } else {
      p.targetX = b.minX + Math.random() * Math.max(1, b.maxX - b.minX);
      p.targetY = b.minY + Math.random() * Math.max(1, b.maxY - b.minY);
    }
    p.stateUntil = now + 9500;
  }

  function updatePet(p, now, dt, b) {
    const el = p.el;
    if (now >= p.nextBlink) {
      p.blinkUntil = now + 120;
      p.nextBlink = now + 1900 + Math.random() * 3800;
    }
    const happy = p.happyUntil > now || p.holding;
    el.classList.toggle("blink", now < p.blinkUntil && !happy);

    if (p.holding) {
      p.happyUntil = Math.max(p.happyUntil, now + 360);
      if (now - p.lastHoldAt > 430) {
        p.lastHoldAt = now;
        petNow(p, true);
      }
    }
    if (p.happyUntil && now >= p.happyUntil) {
      p.happyUntil = 0;
      el.classList.remove("happy", "petted");
      if (p.state === "petted") {
        p.state = "idle";
        p.stateUntil = now + 300 + Math.random() * 450;
        p.lookTX = 0; p.lookTY = 0;
      }
    }

    const dx = cursor.x - p.x;
    const dy = cursor.y - (p.y - p.size * 0.5);
    const dist = Math.sqrt(dx * dx + dy * dy);
    if (happy) {
      if (now - cursor.t < 2500) {
        p.lookTX = clamp(dx / 60, -2.6, 2.6);
        p.lookTY = clamp(dy / 70, -2, 2);
      }
    } else if (dist < 300 && cursor.t > 0) {
      p.lookTX = clamp(dx / 90, -2.7, 2.7);
      p.lookTY = clamp(dy / 100, -2, 2);
      if (p.state === "sleep" && dist < 150) wake(p, now);
    } else if (now >= p.nextLookAt) {
      p.nextLookAt = now + 700 + Math.random() * 1500;
      p.lookTX = (Math.random() * 2 - 1) * 2.3;
      p.lookTY = (Math.random() * 2 - 1) * 1.5;
    }
    const ease = Math.min(1, dt * 7);
    p.lookX += (p.lookTX - p.lookX) * ease;
    p.lookY += (p.lookTY - p.lookY) * ease;
    el.style.setProperty("--look-x", p.lookX.toFixed(2) + "px");
    el.style.setProperty("--look-y", p.lookY.toFixed(2) + "px");
    const tilt = p.state === "idle" && !happy ? p.lookX * 1.1 : 0;
    el.style.setProperty("--tilt", tilt.toFixed(2) + "deg");

    const nowHappy = p.happyUntil > now || p.holding;
    if (nowHappy) {
      if (p.state !== "petted") p.state = "petted";
    } else if (p.state === "petted") {
      p.state = "idle";
      p.stateUntil = now + 300;
    }
    if (p.state !== "petted") {
      if (reduced) {
        if (p.state !== "idle") { p.state = "idle"; el.classList.remove("sleep"); }
      } else if (p.state === "walk") {
        if (p.hovered) {
          // Stay put under the cursor so it is easy to pet.
          p.state = "idle";
          p.stateUntil = now + 650 + Math.random() * 500;
          p.lookTX = 0; p.lookTY = 0;
        }
        const tx = p.targetX - p.x, ty = p.targetY - p.y;
        const td = Math.sqrt(tx * tx + ty * ty);
        if (p.state === "idle") {
          // stopped by hover above
        } else if (td < 6 || now > p.stateUntil) {
          p.state = "idle";
          p.stateUntil = now + 1300 + Math.random() * 2600;
          p.nextLookAt = now;
          p.lookTX = 0; p.lookTY = 0;
        } else {
          const move = Math.min(td, p.speed * dt);
          p.x += tx / td * move;
          p.y += ty / td * move;
          if (Math.abs(tx) > 6) {
            const nd = tx >= 0 ? 1 : -1;
            if (nd !== p.dir) { p.dir = nd; el.dataset.dir = nd < 0 ? "left" : "right"; }
          }
        }
      } else if (p.state === "sleep") {
        if (now >= p.stateUntil) {
          el.classList.remove("sleep");
          p.state = "idle";
          p.stateUntil = now + 500 + Math.random() * 800;
          p.nextLookAt = now;
        }
      } else {
        if (now >= p.stateUntil) {
          if (Math.random() < 0.15) {
            p.state = "sleep";
            p.stateUntil = now + 2600 + Math.random() * 2800;
            el.classList.add("sleep");
          } else {
            pickTarget(p, now, b);
          }
        }
      }
    }
    el.classList.toggle("walking", p.state === "walk" && !nowHappy);
    const happyNow = p.happyUntil > now || p.holding;
    if (!happyNow) {
      p.x = clamp(p.x, b.minX, b.maxX);
      p.y = clamp(p.y, b.minY, b.maxY);
    }
    place(p);
  }

  function tick(now) {
    raf = requestAnimationFrame(tick);
    if (!enabled || document.hidden) { lastTs = now; return; }
    const dt = Math.min(0.05, Math.max(0.001, (now - lastTs) / 1000));
    lastTs = now;
    for (const p of pets) updatePet(p, now, dt, bounds(p));
  }

  function bind() {
    if (bound) return;
    bound = true;
    window.addEventListener("pointermove", function (e) {
      cursor.x = e.clientX; cursor.y = e.clientY; cursor.t = performance.now();
      if (e.pointerType !== "touch" && e.buttons === 0) releaseAll();
    }, { passive: true });
    window.addEventListener("pointerup", releaseAll, true);
    window.addEventListener("pointercancel", releaseAll, true);
    window.addEventListener("pointerleave", function () {
      cursor.x = -9999; cursor.y = -9999; cursor.t = 0;
    }, { passive: true });
    window.addEventListener("blur", function () {
      cursor.x = -9999; cursor.y = -9999; cursor.t = 0;
    }, { passive: true });
    window.addEventListener("resize", function () {
      if (!enabled) return;
      for (const p of pets) {
        const b = bounds(p);
        p.x = clamp(p.x, b.minX, b.maxX);
        p.y = clamp(p.y, b.minY, b.maxY);
        place(p);
      }
    }, { passive: true });
  }

  function setEnabled(on, theme, kind) {
    if (theme) light = !!theme.light;
    reduced = reducedMotion();
    const wanted = kind === undefined || kind === null ? activeKind : normalizePetKind(kind);
    const kindChanged = wanted !== activeKind;
    activeKind = wanted;
    if (on) {
      const host = ensureLayer();
      host.dataset.light = light ? "1" : "0";
      bind();
      if (!pets.length || kindChanged || pets[0].kind !== activeKind) createPet(activeKind);
      enabled = true;
      host.classList.add("show");
      const now = performance.now();
      for (const p of pets) {
        p.nextBlink = now + 700 + Math.random() * 2000;
        if (p.happyUntil && p.happyUntil < now) {
          p.happyUntil = 0;
          p.state = "idle";
          p.stateUntil = now + 400;
          p.el.classList.remove("happy", "petted", "hop", "sleep", "walking");
        }
      }
      if (!raf) { lastTs = now; raf = requestAnimationFrame(tick); }
    } else {
      enabled = false;
      if (raf) { cancelAnimationFrame(raf); raf = 0; }
      if (layer) layer.classList.remove("show");
      for (const p of pets) {
        p.holding = false;
        p.hovered = false;
        p.happyUntil = 0;
        p.el.classList.remove("happy", "petted", "walking", "sleep", "hop", "hovered");
      }
    }
  }

  function setTheme(theme) {
    light = !!(theme && theme.light);
    if (layer) layer.dataset.light = light ? "1" : "0";
  }

  function debug() {
    const now = performance.now();
    return {
      enabled: enabled,
      reduced: reduced,
      kind: activeKind,
      totalPets: totalPets,
      pets: pets.map(function (p) {
        const r = p.el.getBoundingClientRect();
        return {
          kind: p.kind, x: Math.round(p.x), y: Math.round(p.y), state: p.state,
          happy: p.happyUntil > now || p.holding,
          pets: p.stats.pets,
          rect: { left: Math.round(r.left), top: Math.round(r.top), width: Math.round(r.width), height: Math.round(r.height) },
        };
      }),
    };
  }

  function petKind(kind) {
    const p = pets[0];
    if (!p || !enabled) return false;
    if (kind && normalizePetKind(kind) !== p.kind) return false;
    petNow(p, false);
    p.lastHoldAt = performance.now();
    return true;
  }

  return { setEnabled: setEnabled, setTheme: setTheme, debug: debug, petKind: petKind };
})();

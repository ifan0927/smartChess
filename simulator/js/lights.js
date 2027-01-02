// Puts the frame of the backend and the effects of the board together: what every LED shows now.
import { ANIMS, BOOT, IDLE, OFFLINE, ADULT, SMILE, at, draw } from './effects.js';

const TRAIL_MS = 1500; // the light runs for 1 s, then rests
const GLOW_MS = 1200;
const GLOW_EVERY_MS = 20000;
export const IDLE_AFTER_MS = 5 * 60 * 1000;
export const DARK_AFTER_MS = 30 * 60 * 1000;

const rgbOf = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
const scale = (c, f) => c.map((v) => v * f);
const loop = (effect, ms) => draw(effect, (ms / 1000) % effect.len);

/** @returns {Object<string, number[]>} {square: [r, g, b]}, dark squares are left out */
export function currentLights(fw, now = performance.now()) {
  if (!fw.powered) return {};
  if (fw.status === 'halted') return loop(ADULT, now);
  if (fw.free) return freeLights(fw, now);
  if (fw.status === 'offline') return loop(OFFLINE, now);
  if (fw.frame.state === null) return loop(BOOT, now - fw.t0);
  const quiet = now - fw.touchedAt;
  if (quiet > DARK_AFTER_MS) return {};
  if (quiet > IDLE_AFTER_MS) return loop(IDLE, now);

  const { anim, anim_at: animAt, trail, leds } = fw.frame;
  if (ANIMS[anim]) return draw(ANIMS[anim], (now - fw.animAt) / 1000, { ...(animAt ? at(animAt) : {}), pieces: fw.sensed });

  const out = {};
  const age = now - fw.ledsAt;
  for (const l of leds) {
    let level = 1;
    if (l.fx === 'blink') level = Math.floor(age / 400) % 2 ? 0 : 1;
    if (l.fx === 'breathe') level = 0.75 + 0.25 * Math.cos(age / 260);
    if (l.fx === 'glow') level = age % GLOW_EVERY_MS < GLOW_MS ? 0.75 * Math.sin((Math.PI * (age % GLOW_EVERY_MS)) / GLOW_MS) : 0;
    if (level > 0.02) out[l.sq] = scale(rgbOf(l.c), level);
  }
  // Just lifted, no answer yet: the firmware lights the square itself (protocol §8).
  for (const sq of fw.lifted.keys()) {
    const l = leds.find((x) => x.sq === sq);
    if (!l || l.fx === 'glow') out[sq] = rgbOf('#664C00');
  }
  const run = now - fw.trailAt;
  if (trail && (!trail.times || run < trail.times * TRAIL_MS) && run % TRAIL_MS < 1000) {
    const head = ((run % TRAIL_MS) / 1000) * trail.path.length;
    trail.path.forEach((sq, i) => { if (head > i) out[sq] = scale(rgbOf(trail.c), head - i < 1.5 ? 1 : 0.35); });
  }
  // Decoration never covers a light that means something, not even while that one blinks.
  const meant = new Set([...leds.filter((l) => l.fx !== 'glow').map((l) => l.sq), ...(trail?.path || []), ...Object.keys(out)]);
  for (const [sq, rgb] of Object.entries(decoration(fw, now))) if (!meant.has(sq)) out[sq] = rgb;
  return out;
}

/** The effects of pieces that were just moved, added up. */
function decoration(fw, now) {
  const out = {};
  for (const d of fw.effects) {
    for (const [sq, rgb] of Object.entries(draw(d.effect, (now - d.since) / 1000, d.c))) {
      out[sq] = rgb.map((v, i) => Math.min(255, v + (out[sq]?.[i] || 0)));
    }
  }
  return out;
}

/** Free play: the backend has no part in it, so this also works without a network. */
function freeLights(fw, now) {
  const a = fw.freeAnim;
  if (a) {
    const t = (now - a.since) / 1000;
    const { len } = ANIMS[a.name];
    if (t < len) return draw(ANIMS[a.name], t);
    if (a.name === 'celebrate' && t < len + SMILE.len) return draw(SMILE, t - len);
  }
  const quiet = now - fw.touchedAt;
  if (quiet > DARK_AFTER_MS) return {};
  return quiet > IDLE_AFTER_MS ? loop(IDLE, now) : decoration(fw, now);
}

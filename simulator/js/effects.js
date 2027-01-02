// What the board draws by itself: the light effects of docs/protocol/README.md §5 and §8.
// This file is the reference for the firmware, which has the same formulas in C:
// firmware/components/lights/. Change both, its host_test compares them.
//
// One RGB LED per square: x 0-7 = files a-h, y 0-7 = ranks 8-1 (y 7 is next to the buttons).
// An effect is {len, f}: f(x, y, t, c) gives [r, g, b], 0-255, at t seconds; c has the square
// it is about (x, y) and where the piece came from (from).

import { SQUARES, FILES } from './occ.js';

const PURPLE = [150, 40, 255]; const PINK = [255, 30, 120]; // decoration only
const RED = [255, 0, 0]; const GREEN = [0, 255, 0]; const BLUE = [0, 128, 255]; const YELLOW = [255, 190, 0];
const WHITE = [255, 255, 255]; const OFF = [0, 0, 0];

const clamp = (v) => Math.max(0, Math.min(1, v));
const mul = (c, f) => c.map((v) => v * clamp(f));
const add = (...cs) => [0, 1, 2].map((i) => Math.min(255, cs.reduce((a, c) => a + c[i], 0)));
const mix = (a, b, f) => a.map((v, i) => v + (b[i] - v) * clamp(f));
/** Pseudo random 0-1 for whole numbers. Integer arithmetic, so the firmware gets the same numbers. */
const rnd = (a, b) => {
  let h = Math.imul(a + 1, 0x9E3779B1) ^ Math.imul(b + 1, 0x85EBCA6B);
  h = Math.imul(h ^ (h >>> 15), 0x2C1B3C6D);
  return ((h ^ (h >>> 16)) & 0xFFFF) / 65536;
};
const hue = (h) => [0, 8, 4].map((n) => { const k = (n + (h % 360) / 30) % 12; return 255 * (0.5 - 0.5 * Math.max(-1, Math.min(k - 3, 9 - k, 1))); });
const dist = (x, y, c) => Math.hypot(x - c.x, y - c.y);
/** Brightness at distance d of a ring with radius r that is w squares wide on either side. */
const ring = (d, r, w = 1.1) => Math.max(0, 1 - Math.abs(d - r) / w);
const picture = (...rows) => (x, y) => rows[y][x] === '#';

const smile = picture('..####..', '.#....#.', '#.#..#.#', '#......#', '#.#..#.#', '#..##..#', '.#....#.', '..####..');
const crown = picture('........', '#..##..#', '#..##..#', '##.##.##', '########', '########', '.######.', '........');
const wifi = picture('..####..', '.#....#.', '#..##..#', '..#..#..', '........', '...##...', '...##...', '........');
const exclamation = picture('...##...', '...##...', '...##...', '...##...', '...##...', '........', '...##...', '...##...');

// ---- a piece moves: decoration

/** 聚光: the light around the square closes in on it. */
export const LIFT = { len: 0.5, f: (x, y, t, c) => mul(PURPLE, ring(dist(x, y, c), 2.4 * (1 - t / 0.5), 0.9)) };

/** 碎片: bright dots fly off in eight directions. */
export const CAPTURE = { len: 1, f: (x, y, t, c) => {
  const dx = Math.abs(x - c.x); const dy = Math.abs(y - c.y);
  return dx && dy && dx !== dy ? OFF : mul(PINK, ring(Math.max(dx, dy), t * 6, 1) * (1 - t));
} };

/** Putting a piece down. The first one is the standard, the black button of free play goes on. */
export const PLACE = [
  { name: '十字光', len: 0.8, f: (x, y, t, c) => {
    if (x !== c.x && y !== c.y) return OFF;
    const a = dist(x, y, c); const r = (t / 0.8) * 6;
    return a <= r ? mul(PURPLE, (1 - (r - a) / 2.2) * (1 - a / 6)) : OFF;
  } },
  { name: '波紋', len: 0.8, f: (x, y, t, c) => { const r = t * 5; return mul(PURPLE, ring(dist(x, y, c), r) * (1 - r / 4)); } },
  { name: '彗星', len: 1.1, f: (x, y, t, c) => add(
    mul(PURPLE, runner(x, y, t * 9, c)),
    mul(PINK, t > 0.45 ? ring(dist(x, y, c), (t - 0.45) * 4, 0.9) * (1 - (t - 0.45) / 0.65) * 0.8 : 0),
  ) },
  { name: '星星', len: 0.9, f: (x, y, t, c) => {
    const d = dist(x, y, c);
    if (d > 2.9 || (d && rnd(y * 8 + x, c.x * 8 + c.y) > 0.6)) return OFF;
    const e = (t - (d ? rnd(x * 8 + y, c.y) * 0.54 : 0)) / 0.36;
    return e > 0 && e < 1 ? mul(PURPLE, Math.sin(Math.PI * e)) : OFF;
  } },
];

/** A light with a tail, head squares after it left c.from. */
function runner(x, y, head, c) {
  const from = c.from || c;
  const dx = c.x - from.x; const dy = c.y - from.y;
  const n = Math.max(Math.abs(dx), Math.abs(dy)) || 1;
  for (let i = n; i >= 0; i--) {
    if (Math.round(from.x + (dx / n) * i) !== x || Math.round(from.y + (dy / n) * i) !== y) continue;
    return head >= i ? clamp(1 - (head - i) / 3) : 0;
  }
  return 0;
}

// ---- `anim` of the protocol

const burst = (x, y, t, cx, cy, h) => {
  if (t <= 0 || t >= 0.9) return OFF;
  const d = Math.hypot(x - cx, y - cy);
  return mul(hue(h + d * 15), ring(d, t * 4, 1) * (1 - t / 0.9));
};
const CIRCLE = ['22', '32', '42', '52', '53', '54', '55', '45', '35', '25', '24', '23'];

export const ANIMS = {
  /** 繞圈. Loops. */
  thinking: { len: Infinity, f: (x, y, t) => {
    const i = CIRCLE.indexOf(`${x}${y}`);
    const a = (((Math.floor(t / 0.09) - i) % 12) + 12) % 12;
    return i >= 0 && a < 4 ? mul(BLUE, 1 - a * 0.24) : OFF;
  } },
  /** The squares with a piece flash three times. */
  ready: { len: 1.7, f: (x, y, t, c) => (Math.floor(t / 0.28) % 2 === 0 && c.pieces.has(nameOf(x, y)) ? WHITE : OFF) },
  /** 兩軍會合: light runs in from both sides, meets in the middle and spreads. */
  start: { len: 1.7, f: (x, y, t) => {
    if (t < 0.7) return mul(GREEN, ring(Math.min(y, 7 - y), (t / 0.7) * 3.5));
    return mul(GREEN, ring(Math.hypot(x - 3.5, y - 3.5), (t - 0.7) * 6, 1.3) * (1.7 - t));
  } },
  /** 煙火: three rockets. The smile that follows is in `leds`. */
  celebrate: { len: 3.3, f: (x, y, t) => {
    let c = OFF;
    [[2, 2], [5, 1], [4, 4]].forEach(([cx, cy], i) => {
      const u = t - i * 1.05;
      if (x === cx && u > 0 && u < 0.35) c = add(c, mul(WHITE, ring(y, 8 - (u / 0.35) * (8 - cy), 1) * 0.8));
      c = add(c, burst(x, y, u - 0.35, cx, cy, i * 120 + 300));
    });
    return c;
  } },
  /** 包圍: a red ring closes in on the king, who stays red. */
  check: { len: 1.2, f: (x, y, t, c) => {
    const d = dist(x, y, c);
    return d < 0.1 ? RED : mul(RED, ring(d, 6 * (1 - t / 1.2), 1) * 0.6);
  } },
  /** A golden crown, then a ring that points at the pawn to exchange. */
  promote: { len: 1.8, f: (x, y, t, c) => {
    if (t < 1.3) return crown(x, y) && t * 8 > 7 - y ? mul(YELLOW, 0.8) : OFF;
    return mul(YELLOW, ring(dist(x, y, c), 6 * (1 - (t - 1.3) / 0.5), 1));
  } },
};

// ---- the board on its own

/** 日出: power-on, until the first answer. Loops. */
export const BOOT = { len: 4, f: (x, y, t) => {
  const h = t * 3.2 - (7 - y) - Math.abs(x - 3.5) * 0.35;
  return mul(mix(PINK, PURPLE, (7 - y) / 7), Math.min(h / 2, 0.55) * (t > 3.2 ? 1 - (t - 3.2) / 0.8 : 1));
} };
/** 螢火蟲: nobody has touched the board for a while. Loops. */
export const IDLE = { len: 8, f: (x, y, t) => {
  const s = x * 8 + y;
  const u = (t / 8 + rnd(s, 7)) % 1;
  return rnd(s, 4) < 0.3 && u < 0.3 ? mul(PURPLE, 0.3 * Math.sin((Math.PI * u) / 0.3)) : OFF;
} };
/** No network: a Wi-Fi sign that breathes. */
export const OFFLINE = { len: 3, f: (x, y, t) => (wifi(x, y) ? mul(PURPLE, 0.6 + 0.4 * Math.cos((t / 3) * 2 * Math.PI)) : OFF) };
/** Get an adult: a red exclamation mark. */
export const ADULT = { len: 1, f: (x, y) => (exclamation(x, y) ? RED : OFF) };
/** The end of a free game, after the fireworks. */
export const SMILE = { len: 1.7, f: (x, y) => (smile(x, y) ? YELLOW : OFF) };

// ---- helpers

const nameOf = (x, y) => FILES[x] + (8 - y);
export const at = (sq) => ({ x: FILES.indexOf(sq[0]), y: 8 - Number(sq[1]) });

/** All squares of an effect as {square: [r, g, b]}, without the dark ones. */
export function draw(effect, t, c = {}) {
  const out = {};
  if (t < 0 || t > effect.len) return out;
  for (const sq of SQUARES) {
    const p = at(sq);
    const rgb = effect.f(p.x, p.y, t, c);
    if (Math.max(...rgb) >= 5) out[sq] = rgb;
  }
  return out;
}

/** The LED current like strip_render() in the firmware: 12 mA per channel plus 1 mA per LED. */
export const LIMIT_A = 1.2;
const IDLE_A = 0.064;
export const amps = (frame) => IDLE_A + (Object.values(frame).reduce((a, c) => a + c[0] + c[1] + c[2], 0) / 255) * 0.012;
/** Factor that keeps a frame within the limit. */
export const dimming = (frame) => { const a = amps(frame); return a > LIMIT_A ? (LIMIT_A - IDLE_A) / (a - IDLE_A) : 1; };

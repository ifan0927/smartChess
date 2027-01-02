// Prints what the simulator shows, for test_lights.c to compare with the C version.
//   effect <name> <square> <from> <ms> <64 x rrggbb, a1 first>
//   response <JSON>                         a new response of the backend, pieces on the start squares
//   frame <ms after it> <lifted|-> <64 x rrggbb>   ... and a piece lifted at the same moment
import * as fx from '../../../../simulator/js/effects.js';
import { currentLights } from '../../../../simulator/js/lights.js';
import { START_OCC, occToSquares } from '../../../../simulator/js/occ.js';

const ALL = [...Array(64).keys()].map((i) => 'abcdefgh'[i % 8] + (1 + Math.floor(i / 8)));
const byte = (v) => Math.round(v).toString(16).padStart(2, '0');
const hex = (frame) => ALL.map((sq) => (frame[sq] || [0, 0, 0]).map(byte).join('')).join('');
const pieces = new Set(occToSquares(START_OCC));
const STEP = 37; const FIRST = 13;
const onEdge = (name, t) => name === 'thinking' && t % 90 === 0; // rounding decides which step it is

const effects = {
  LIFT: fx.LIFT, CAPTURE: fx.CAPTURE, ...Object.fromEntries(fx.PLACE.map((e, i) => [`PLACE${i}`, e])),
  ...fx.ANIMS, BOOT: fx.BOOT, IDLE: fx.IDLE, OFFLINE: fx.OFFLINE, ADULT: fx.ADULT, SMILE: fx.SMILE,
};
for (const [name, e] of Object.entries(effects)) {
  for (const [sq, from] of [['e4', 'e2'], ['a1', 'h8'], ['f3', 'g1']]) {
    for (let t = FIRST; t < Math.min(e.len * 1000, name === 'thinking' ? 1080 : 1e9); t += STEP) {
      if (!onEdge(name, t)) console.log('effect', name, sq, from, t, hex(fx.draw(e, t / 1000, { ...fx.at(sq), from: fx.at(from), pieces })));
    }
  }
}

const led = (sq, c, effect) => ({ sq, c, ...(effect && { fx: effect }) });
const responses = [
  { leds: [led('e2', '#FFBE00', 'glow'), led('d2', '#FFBE00', 'glow'), led('e3', '#00FF00'), led('f1', '#FF0000', 'blink'),
    led('d3', '#FFFFFF', 'breathe')] },
  { leds: [led('e7', '#0080FF'), led('e5', '#0080FF', 'blink')], trail: { path: ['e7', 'e6', 'e5'], c: '#0080FF' } },
  { leds: [], trail: { path: ['b1', 'c3'], c: '#0080FF', times: 2 } },
  { leds: [led('e1', '#FF0000')], anim: 'check', anim_at: 'e1' },
  { leds: [], anim: 'promote', anim_at: 'b8' },
  { leds: [led('a1', '#FFFFFF')], anim: 'ready' },
  { leds: [], anim: 'thinking' },
];
for (const r of responses) {
  console.log('response', JSON.stringify({ state: 'test', commit: true, ...r }));
  for (const lifted of [null, 'e2']) {
    for (let t = FIRST; t < (r.leds[0]?.fx === 'glow' ? 22000 : 2950); t += t > 3000 ? 371 : STEP) {
      const len = (fx.ANIMS[r.anim]?.len ?? 0) * 1000;
      const over = t >= len;
      if (onEdge(r.anim, t)) continue;
      if (r.trail?.times && t > r.trail.times * 1500) continue; // the C version lets decoration in again
      const sensed = new Set(pieces); sensed.delete(lifted);
      const begin = over ? len : 0; // what Firmware does with a timer
      console.log('frame', t, lifted || '-', hex(currentLights({
        powered: true, status: 'online', free: false, t0: 0, touchedAt: 0, animAt: 0, ledsAt: begin, trailAt: begin, sensed,
        lifted: new Map(lifted ? [[lifted, 1]] : []),
        effects: lifted ? [{ effect: fx.LIFT, since: 0, c: fx.at(lifted) }] : [],
        frame: { state: 'test', leds: r.leds, trail: r.trail || null, anim: over ? null : r.anim, anim_at: r.anim_at },
      }, t)));
    }
  }
}

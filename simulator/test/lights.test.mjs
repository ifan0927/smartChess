// The light effects the board makes by itself (protocol README §5 and §8).
import { test } from 'node:test';
import assert from 'node:assert/strict';

import * as fx from '../js/effects.js';
import { DARK_AFTER_MS, IDLE_AFTER_MS, currentLights } from '../js/lights.js';
import { Firmware } from '../js/firmware.js';
import { MockBackend } from '../js/mock/backend.js';
import { MockTransport } from '../js/transport.js';
import { SoundPlayer } from '../js/sound.js';
import { SQUARES, START_OCC, occToSquares } from '../js/occ.js';

/** Fixed waits are too short on a busy machine. */
async function until(what, done) {
  for (const end = performance.now() + 10000; !done();) {
    assert.ok(performance.now() < end, `still waiting for ${what}`);
    await new Promise((r) => setTimeout(r, 5));
  }
}

async function board(t, card) {
  const backend = new MockBackend({ config: { waitPollMs: 0 } });
  backend.useCard(card);
  const sound = new SoundPlayer({});
  const transport = new MockTransport(backend, { latencyMs: 5 });
  const fw = new Firmware({ transport, sound, log: () => {}, onChange: () => {} });
  fw.primeSensors(occToSquares(START_OCC));
  t.after(() => fw.powerOff()); // or it retries for ever
  fw.boot();
  await until('the first answer', () => fw.frame.state);
  const sensor = async (sq, on) => { fw.sensor(sq, on); await until(sq, () => fw.sensed.has(sq) === on); };
  return { fw, transport, sensor, running: () => fw.effects.map((e) => e.effect) };
}

test('every effect stays within the LED current limit', () => {
  const pieces = new Set(occToSquares(START_OCC));
  const all = { ...fx.ANIMS, LIFT: fx.LIFT, CAPTURE: fx.CAPTURE, BOOT: fx.BOOT, IDLE: fx.IDLE, OFFLINE: fx.OFFLINE, ADULT: fx.ADULT, ...fx.PLACE };
  for (const [name, e] of Object.entries(all)) {
    let peak = 0;
    for (const sq of ['a1', 'd5', 'h8']) {
      for (let t = 0; t < Math.min(e.len, 8); t += 0.05) {
        peak = Math.max(peak, fx.amps(fx.draw(e, t, { ...fx.at(sq), from: fx.at('e2'), pieces })));
      }
    }
    assert.ok(peak > 0.07, `${name} shows nothing`);
    // "ready" flashes up to 32 white squares and is the brightest one.
    assert.ok(peak < fx.LIMIT_A + 0.05, `${name}: ${peak.toFixed(2)} A`);
  }
  const white = Object.fromEntries(SQUARES.map((sq) => [sq, [255, 255, 255]]));
  const k = fx.dimming(white);
  assert.ok(fx.amps(Object.fromEntries(SQUARES.map((sq) => [sq, [255 * k, 255 * k, 255 * k]]))) <= fx.LIMIT_A + 1e-9);
});

test('free play: place, capture, straighten, all without an answer', async (t) => {
  const { fw, transport, sensor, running } = await board(t, 'two');
  assert.equal(fw.free, true);
  transport.networkDown = true;
  await sensor('e2', false);
  assert.deepEqual(running(), [fx.LIFT]);
  await sensor('e4', true);
  assert.deepEqual(running(), [fx.PLACE[0]]);
  assert.ok(currentLights(fw, fw.effects[0].since + 200).e5, 'the cross has started');
  fw.effects = [];
  await sensor('d7', false); await sensor('e4', false); await sensor('d7', true);
  assert.deepEqual(running(), [fx.CAPTURE]);
  fw.effects = [];
  await sensor('a2', false); await sensor('a2', true);
  assert.deepEqual(running(), [], 'only straightened');
  // No network for long: two people can still play.
  fw.status = 'offline';
  assert.deepEqual(currentLights(fw), {});
  fw.input({ src: 'choose', event: 'press' });
  assert.deepEqual(running(), [fx.PLACE[1]]);
  fw.input({ src: 'clock', event: 'press' });
  assert.equal(fw.freeAnim.name, 'celebrate');
  assert.equal(Object.keys(currentLights(fw, fw.freeAnim.since + 4000)).length, 26, 'the smile');
  fw.powerOff();
  fw.boot();
  assert.equal(fw.free, true, 'remembered without a network');
  fw.powerOff();
});

test('help lights win over decoration', async (t) => {
  const { fw, sensor } = await board(t, 'easy');
  fw.input({ src: 'clock', event: 'press' });
  await until('the end of the start animation', () => fw.frame.state === 'await_player' && !fw.frame.anim);
  await sensor('e2', false);
  await until('the legal squares', () => fw.frame.leds.some((l) => l.sq === 'e4'));
  const now = currentLights(fw, fw.effects[0].since + 100); // the ring is around e2 and crosses e4
  assert.deepEqual(now.e4, [0, 255, 0]);
  assert.ok(Object.values(now).some((c) => c[2] > c[1]), 'the ring is there too');
  await sensor('e4', true);
  await until('the white light', () => fw.frame.leds[0]?.fx === 'breathe');
  assert.equal(new Set(currentLights(fw, fw.ledsAt).e4).size, 1, 'white: press the button');
  // Nobody there: fireflies, then dark. A touch brings the lights back.
  assert.equal(currentLights(fw, fw.touchedAt + IDLE_AFTER_MS + 1).e4?.[0] > 200, false);
  assert.deepEqual(currentLights(fw, fw.touchedAt + DARK_AFTER_MS + 1), {});
  fw.powerOff();
});

test('signs for trouble', async (t) => {
  const { fw } = await board(t, 'easy');
  fw.status = 'offline';
  assert.ok(currentLights(fw, 0).d2 && !currentLights(fw, 0).d1);
  fw.status = 'halted';
  assert.deepEqual(currentLights(fw).d8, [255, 0, 0]);
  fw.powerOff();
  assert.deepEqual(currentLights(fw), {});
});

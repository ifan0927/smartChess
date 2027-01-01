// Firmware rules (protocol README §8) against the mock transport, with real timers.
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { Firmware } from '../js/firmware.js';
import { MockBackend } from '../js/mock/backend.js';
import { MockTransport } from '../js/transport.js';
import { SoundPlayer } from '../js/sound.js';
import { occToSquares, START_OCC } from '../js/occ.js';

const wait = (ms) => new Promise((r) => setTimeout(r, ms));

/** h1 is empty unless `ready`: the board then stays in setup, which commits everything. */
function setup({ latencyMs = 40, ready = false } = {}) {
  const backend = new MockBackend({ config: { waitPollMs: 0, startMs: 100 } });
  const transport = new MockTransport(backend, { latencyMs });
  const log = [];
  const sound = new SoundPlayer({});
  const fw = new Firmware({ transport, sound, log: (e) => log.push(e), onChange: () => {} });
  fw.primeSensors(occToSquares(START_OCC).filter((sq) => ready || sq !== 'h1'));
  return { backend, transport, fw, log, sound };
}

async function idle(fw) {
  for (let i = 0; i < 200 && (fw.inFlight || fw.inputs.length || fw.dirty); i++) await wait(10);
}

test('one request in flight; rotations queued meanwhile are summed', async () => {
  const { fw, log } = setup({ latencyMs: 200 });
  fw.boot();
  await idle(fw);
  fw.input({ src: 'knob', event: 'rotate', delta: 1 }); // goes out now
  fw.input({ src: 'knob', event: 'rotate', delta: 1 }); // queued
  fw.input({ src: 'knob', event: 'rotate', delta: 1 }); // summed into the queued one
  assert.equal(fw.inputs.length, 1);
  assert.equal(fw.inputs[0].delta, 2);
  await idle(fw);
  const reports = log.filter((e) => e.path === '/v1/report');
  assert.deepEqual(reports.map((e) => e.request.input.delta), [1, 2]);
  assert.deepEqual(reports.map((e) => e.request.seq), [1, 2]);
});

test('lost response: retried with the same seq and body; backend replays', async () => {
  const { fw, log, transport, backend } = setup({ ready: true });
  fw.boot();
  await idle(fw);
  transport.faults.push('lost');
  // Shorten the board timeout for the test by patching the transport call.
  const post = transport.post.bind(transport);
  transport.post = (p, b) => post(p, b, { timeoutMs: 300 });
  fw.input({ src: 'choose', event: 'press' });
  await wait(1800); // timeout 300 ms + backoff 1 s
  await idle(fw);
  const r = log.filter((e) => e.path === '/v1/report');
  assert.equal(r.length, 2);
  assert.equal(r[0].error, 'timeout');
  assert.deepEqual(r[1].request, r[0].request);
  assert.equal(r[1].status, 200);
  assert.equal(backend.db.flip, true, 'the press counts once');
});

test('events that happen while a request is in flight survive its commit', async () => {
  const { fw, log } = setup({ latencyMs: 300 });
  fw.boot();
  await idle(fw);
  fw.sensor('a2', false); // setup: commit:true for this one
  await wait(150); // debounce done, request in flight
  assert.ok(fw.inFlight);
  fw.sensor('b2', false);
  await wait(120);
  assert.equal(fw.events.length, 2);
  await idle(fw);
  // Both requests committed (setup), buffer is empty and b2 was reported in the second one.
  const r = log.filter((e) => e.path === '/v1/report');
  assert.deepEqual(r[0].request.events.map((e) => e.sq), ['a2']);
  assert.deepEqual(r[1].request.events.map((e) => e.sq), ['b2']);
  assert.equal(fw.events.length, 0);
});

test('debounce: a bounce shorter than 80 ms produces no event', async () => {
  const { fw, log } = setup();
  fw.boot();
  await idle(fw);
  fw.sensor('c2', false);
  await wait(30);
  fw.sensor('c2', true);
  await wait(150);
  await idle(fw);
  assert.equal(log.filter((e) => e.path === '/v1/report').length, 0);
});

test('409 stale_seq triggers a new /hello', async () => {
  const { fw, log, transport } = setup();
  fw.boot();
  await idle(fw);
  transport.faults.push('stale_seq');
  fw.input({ src: 'knob', event: 'press' });
  await wait(50);
  await idle(fw);
  assert.deepEqual(log.map((e) => e.path), ['/v1/hello', '/v1/report', '/v1/hello']);
});

test('a resync /hello says so and stays on the current screen', async () => {
  const { fw, log, transport } = setup({ ready: true });
  fw.boot();
  await idle(fw);
  fw.input({ src: 'clock', event: 'press' }); // starts the game
  await idle(fw);
  transport.faults.push('stale_seq');
  fw.input({ src: 'clock', event: 'press' });
  await wait(50);
  await idle(fw);
  const hellos = log.filter((e) => e.path === '/v1/hello');
  assert.deepEqual(hellos.map((e) => e.request.reason), ['boot', 'resync']);
  assert.equal(fw.frame.state, 'await_player');
  assert.equal(hellos[1].response.voice, undefined, 'no greeting');
});

test('events from an offline spell are reported after the resync; presses are ignored', async () => {
  const { fw, log } = setup();
  fw.boot();
  await idle(fw);
  fw.status = 'offline';
  fw.sensor('a2', false);
  await wait(120);
  fw.input({ src: 'clock', event: 'press' });
  assert.equal(fw.events.length, 1);
  assert.equal(fw.inputs.length, 0);
  fw.reconnect();
  await wait(60);
  await idle(fw);
  const last = log.at(-1);
  assert.equal(last.path, '/v1/report');
  assert.deepEqual(last.request.events.map((e) => e.sq), ['a2']);
  assert.equal(fw.events.length, 0, 'committed in setup');
});

test('a lifted square lights locally until a response that knows about the lift', async () => {
  const { fw } = setup({ latencyMs: 200, ready: true });
  fw.boot();
  await idle(fw);
  fw.sensor('e2', false);
  await wait(120); // debounce; the report is on its way
  assert.ok(fw.lifted.has('e2'));
  fw.sensor('d2', false);
  await wait(120);
  assert.ok(fw.lifted.has('d2'), 'lifted after that report was built');
  await idle(fw);
  assert.equal(fw.lifted.size, 0);
  fw.transport.networkDown = true;
  fw.sensor('a2', false);
  await wait(120);
  assert.ok(fw.lifted.has('a2'));
  fw.sensor('a2', true);
  await wait(120);
  assert.ok(!fw.lifted.has('a2'), 'put back');
  fw.powerOff();
});

test('sounds of the board itself, and back online', async () => {
  const { fw, sound, transport } = setup();
  fw.boot();
  await idle(fw);
  fw.sensor('e2', false);
  await wait(100);
  fw.input({ src: 'clock', event: 'press' });
  fw.sensor('e2', true);
  await wait(100);
  await idle(fw);
  const played = () => sound.history.map((h) => h.key).reverse();
  assert.deepEqual(played().filter((k) => !k.startsWith('setup_')), ['boot', 'lift', 'press', 'place']);
  fw.wasOffline = true;
  transport.faults.push('401');
  fw.reconnect();
  await idle(fw);
  assert.equal(played().at(-1), 'need_adult');
  fw.reconnect();
  await idle(fw);
  assert.ok(played().includes('online'));
});

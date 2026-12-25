// Walks the user stories against the mock backend and validates every request and
// response with the protocol JSON Schemas. Run: cd simulator && npm test
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { SchemaSet, SCHEMA_FILES } from '../js/schema.js';
import { MockBackend } from '../js/mock/backend.js';
import { occFromSquares, occToHex } from '../js/occ.js';

const HERE = dirname(fileURLToPath(import.meta.url));
const PROTO = join(HERE, '..', '..', 'docs', 'protocol');
const schemas = new SchemaSet(Object.fromEntries(
  SCHEMA_FILES.map((f) => [f, JSON.parse(readFileSync(join(PROTO, 'schema', f), 'utf8'))]),
));

function check(file, body) {
  const errors = schemas.validate(file, body);
  assert.deepEqual(errors, [], `${file}: ${JSON.stringify(body)}`);
}

/** Bare-bones board: occupancy + event buffer + seq, no timing. */
class Board {
  constructor(backend, occupied) {
    this.backend = backend;
    this.occ = new Set(occupied);
    this.events = [];
    this.seq = 0;
    this.bootId = 'abcd1234';
  }
  get occHex() { return occToHex(occFromSquares(this.occ)); }
  lift(sq) { assert.ok(this.occ.has(sq), `lift empty ${sq}`); this.occ.delete(sq); this.events.push({ sq, op: 'lift' }); return this; }
  place(sq) { assert.ok(!this.occ.has(sq), `place on full ${sq}`); this.occ.add(sq); this.events.push({ sq, op: 'place' }); return this; }
  move(from, to) { if (this.occ.has(to)) this.lift(to); return this.lift(from).place(to); }
  hello() {
    const body = { proto: 1, fw: 'test', voice_pack: 1, boot_id: this.bootId, occ: this.occHex };
    check('hello.request.json', body);
    return this.#finish(this.backend.hello(body), 0);
  }
  report(input = null, { seq } = {}) {
    const n = this.events.length;
    const body = { boot_id: this.bootId, seq: seq ?? ++this.seq, occ: this.occHex, events: [...this.events], input };
    check('report.request.json', body);
    return this.#finish(this.backend.report(body), n);
  }
  press() { return this.report({ src: 'clock', event: 'press' }); }
  knob(event, delta) { return this.report(delta === undefined ? { src: 'knob', event } : { src: 'knob', event, delta }); }
  #finish(res, n) {
    check(res.status === 200 ? 'response.json' : 'error.json', res.body);
    if (res.status === 200 && res.body.commit) this.events.splice(0, n);
    this.last = res.body;
    return res;
  }
}

const START = Object.keys(Object.fromEntries(
  ['1', '2', '7', '8'].flatMap((r) => [...'abcdefgh'].map((f) => [f + r, 1])),
));
const voiceKeys = (r) => (r.body.voice || []).map((v) => v.sys || 'ai');

/** hello -> vs_ai -> level -> side -> setup done -> start. */
function newGame(b, { level = 0, side = 'w' } = {}) {
  b.hello();
  b.press(); // menu_mode_vs_ai
  if (level) b.knob('rotate', level);
  b.press();
  if (side === 'b') b.knob('rotate', 1);
  return b.press();
}

test('protocol examples pass the bundled validator', () => {
  for (const f of readdirSync(join(PROTO, 'examples'))) {
    const body = JSON.parse(readFileSync(join(PROTO, 'examples', f), 'utf8'));
    const schema = f.includes('error') ? 'error.json' : f.includes('hello.request') ? 'hello.request.json'
      : f.includes('request') ? 'report.request.json' : 'response.json';
    check(schema, body);
  }
});

test('validator rejects bad bodies', () => {
  assert.notDeepEqual(schemas.validate('response.json', { state: 'nope', commit: true, leds: [] }), []);
  assert.notDeepEqual(schemas.validate('report.request.json', {
    boot_id: 'abcd1234', seq: 1, occ: '0x0', events: [], input: { src: 'knob', event: 'rotate', delta: 0 },
  }), []);
});

test('boot -> menu -> setup -> move -> AI sync -> next turn', () => {
  const b = new Board(new MockBackend({ config: { aiVoiceChance: 0 } }), START);
  let r = b.hello();
  assert.equal(r.body.state, 'menu');
  assert.deepEqual(voiceKeys(r), ['hello', 'menu_mode_vs_ai']);
  r = b.knob('rotate', 1);
  assert.deepEqual(voiceKeys(r), ['menu_mode_two_player']);
  r = b.knob('rotate', -1);
  r = b.press();
  assert.deepEqual(voiceKeys(r), ['menu_level_easy']);
  b.press(); // easy
  r = b.press(); // white
  assert.equal(r.body.state, 'setup');
  assert.deepEqual(voiceKeys(r), ['setup_ready']);
  r = b.press();
  assert.equal(r.body.state, 'await_player');
  assert.equal(r.body.game.side, 'w');

  r = b.lift('e2').report();
  assert.equal(r.body.commit, false);
  assert.deepEqual(r.body.leds, [{ sq: 'e2', c: '#FFFFFF' }]);
  r = b.place('e4').press();
  assert.equal(r.body.state, 'await_opponent_sync');
  assert.equal(r.body.commit, true);
  assert.equal(b.events.length, 0);
  const ai = b.backend.db.ui.pendingAi;
  b.move(ai.from, ai.to);
  if (ai.touched.length > 2) throw new Error('unexpected special move in this test');
  r = b.report();
  assert.equal(r.body.state, 'await_player');
  assert.deepEqual(voiceKeys(r), ['your_turn']);
});

test('setup guidance: green = missing, red = extra, ready voice once', () => {
  const b = new Board(new MockBackend(), START.filter((s) => s !== 'a1'));
  newGame(b);
  let r = b.last;
  assert.equal(r.state, 'setup');
  assert.deepEqual(r.voice, [{ sys: 'setup_start' }]);
  assert.ok(r.leds.some((l) => l.sq === 'a1' && l.c === '#00FF00'));
  r = b.press().body;
  assert.deepEqual(r.voice, [{ sys: 'setup_start' }], 'press before ready repeats the hint');
  r = b.place('a1').report().body;
  assert.deepEqual(r.voice, [{ sys: 'setup_ready' }]);
  r = b.lift('b1').place('b1').report().body;
  assert.equal(r.voice, undefined, 'still ready: no repeated voice');
});

test('illegal move: 200, stays await_player, commit false, then a legal retry works', () => {
  const b = new Board(new MockBackend({ config: { aiVoiceChance: 0 } }), START);
  newGame(b);
  b.press();
  let r = b.lift('e2').place('e5').press();
  assert.equal(r.status, 200);
  assert.equal(r.body.state, 'await_player');
  assert.equal(r.body.commit, false);
  assert.deepEqual(voiceKeys(r), ['illegal_move']);
  assert.deepEqual(r.body.leds, [{ sq: 'e2', c: '#00FF00' }, { sq: 'e5', c: '#FF0000', fx: 'blink' }]);
  b.lift('e5').place('e4');
  r = b.press();
  assert.equal(r.body.state, 'await_opponent_sync');
  assert.equal(b.backend.db.game.moves[0], 'e2e4');
});

test('confirm with nothing moved or a piece still in hand -> not_finished', () => {
  const b = new Board(new MockBackend(), START);
  newGame(b);
  b.press();
  assert.deepEqual(voiceKeys(b.press()), ['not_finished']);
  assert.deepEqual(voiceKeys(b.lift('g1').press()), ['not_finished']);
});

test('AI capture: lifting the AI piece alone must not complete the sync', () => {
  // Player is black; resume a game after 1.e4 d5 so greedy white plays exd5.
  const be = new MockBackend({ config: { aiVoiceChance: 0 } });
  be.db.game = { id: 'g_test', mode: 'vs_ai', level: 1, side: 'b', moves: ['e2e4', 'd7d5'], over: null };
  const occ = START.filter((s) => s !== 'e2' && s !== 'd7').concat(['e4', 'd5']);
  const b = new Board(be, occ);
  let r = b.hello();
  assert.deepEqual(voiceKeys(r), ['hello', 'resume_ask', 'menu_resume']);
  r = b.press();
  assert.equal(r.body.state, 'await_opponent_sync');
  assert.equal(be.db.ui.pendingAi.uci, 'e4d5');
  r = b.lift('e4').report();
  // occ now equals the expected position (e4 empty, d5 occupied) but the pawn is in hand.
  assert.equal(r.body.state, 'await_opponent_sync');
  r = b.lift('d5').report();
  assert.equal(r.body.state, 'await_opponent_sync');
  r = b.place('d5').report();
  assert.equal(r.body.state, 'await_player');
});

test('knocked piece during sync -> out_of_sync, then recovers', () => {
  const b = new Board(new MockBackend({ config: { aiVoiceChance: 0 } }), START);
  newGame(b);
  b.press();
  b.move('d2', 'd4').press();
  const ai = b.backend.db.ui.pendingAi;
  let r = b.lift('a1').report();
  assert.equal(r.body.state, 'out_of_sync');
  assert.deepEqual(voiceKeys(r), ['out_of_sync']);
  b.place('a1');
  if (b.occ.has(ai.to)) b.lift(ai.to);
  b.lift(ai.from).place(ai.to);
  r = b.report();
  assert.equal(r.body.state, 'await_player');
});

test('slow engine: opponent_thinking + poll_ms until the move is ready', () => {
  let now = 1_000_000;
  const b = new Board(new MockBackend({ now: () => now, config: { aiThinkMs: 3000, aiVoiceChance: 0 } }), START);
  newGame(b);
  b.press();
  let r = b.move('e2', 'e4').press();
  assert.equal(r.body.state, 'opponent_thinking');
  assert.equal(r.body.anim, 'thinking');
  assert.equal(r.body.poll_ms, 500);
  now += 1000;
  r = b.report();
  assert.equal(r.body.state, 'opponent_thinking');
  now += 2500;
  r = b.report();
  assert.equal(r.body.state, 'await_opponent_sync');
  assert.deepEqual(voiceKeys(r), ['opponent_moved']);
});

test('idempotency: same seq replays, lower seq is stale, unknown boot needs hello', () => {
  const b = new Board(new MockBackend(), START);
  b.hello();
  const first = b.knob('rotate', 1);
  const replay = b.report({ src: 'knob', event: 'rotate', delta: 1 }, { seq: b.seq });
  assert.deepEqual(replay.body, first.body);
  assert.equal(b.backend.db.ui.menu.idx, 1, 'replay must not rotate twice');
  b.knob('rotate', 1);
  assert.equal(b.report(null, { seq: 1 }).status, 409);
  assert.equal(b.last.error.code, 'stale_seq');
  b.bootId = 'ffff0000';
  assert.equal(b.report().body.error.code, 'need_hello');
});

test('undo goes back two plies and guides the pieces back', () => {
  const b = new Board(new MockBackend({ config: { aiVoiceChance: 0 } }), START);
  newGame(b);
  b.press();
  b.move('e2', 'e4').press();
  const ai = b.backend.db.ui.pendingAi;
  b.move(ai.from, ai.to).report();
  let r = b.knob('press');
  assert.equal(r.body.state, 'menu');
  assert.deepEqual(voiceKeys(r), ['menu_hint']);
  b.knob('rotate', 1);
  r = b.press();
  assert.equal(r.body.state, 'out_of_sync');
  assert.deepEqual(voiceKeys(r), ['undo_done']);
  assert.equal(b.backend.db.game.moves.length, 0);
  b.move(ai.to, ai.from); b.move('e4', 'e2');
  r = b.report();
  assert.equal(r.body.state, 'await_player');
});

test('resign -> game_over -> confirm returns to menu', () => {
  const b = new Board(new MockBackend(), START);
  newGame(b);
  b.press();
  b.knob('press');
  b.knob('rotate', 2);
  let r = b.press();
  assert.equal(r.body.state, 'game_over');
  assert.deepEqual(voiceKeys(r), ['resigned']);
  assert.equal(r.body.game, null);
  r = b.press();
  assert.equal(r.body.state, 'menu');
});

test('two-player mode shows legal targets on lift', () => {
  const b = new Board(new MockBackend(), START);
  b.hello();
  b.knob('rotate', 1);
  b.press(); // two player -> setup (already set up)
  b.press(); // start
  const r = b.lift('g1').report();
  assert.deepEqual(r.body.leds.map((l) => l.sq).sort(), ['f3', 'g1', 'h3']);
});

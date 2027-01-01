// Walks the user stories against the mock backend and validates every request and
// response with the protocol JSON Schemas. Run: cd simulator && npm test
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { SchemaSet, SCHEMA_FILES } from '../js/schema.js';
import { parseSoundCatalog } from '../js/sound.js';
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
  choose() { return this.report({ src: 'choose', event: 'press' }); }
  start() { this.hello(); return this.press(); } // white in front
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
const sounds = (r) => (r.body.voice || []).map((v) => v.sys);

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

test('boot -> choose the side -> move -> AI sync without a press -> next turn', () => {
  const b = new Board(new MockBackend(), START);
  let r = b.hello();
  assert.equal(r.body.state, 'choose_side');
  assert.equal(r.body.anim, 'ready');
  assert.deepEqual(sounds(r), ['choose_side']);
  assert.equal(r.body.poll_ms, 2000);
  assert.ok(r.body.leds.every((l) => l.c === '#FFFFFF' && l.sq[1] <= '2') && r.body.leds.length === 16);
  r = b.press();
  assert.equal(r.body.state, 'await_player');
  assert.equal(r.body.anim, 'start');
  assert.deepEqual(sounds(r), ['game_start_easy']);
  assert.equal(r.body.game.side, 'w');
  assert.ok(r.body.leds.every((l) => l.fx === 'glow') && r.body.leds.length === 16);

  r = b.lift('e2').report();
  assert.equal(r.body.commit, false);
  assert.deepEqual(r.body.leds.map((l) => l.sq + l.c).sort(), ['e3#00FF00', 'e4#00FF00']);
  assert.deepEqual(b.place('e4').report().body.leds, [{ sq: 'e4', c: '#FFFFFF', fx: 'breathe' }]);
  r = b.press();
  assert.equal(r.body.state, 'await_opponent_sync');
  assert.equal(r.body.commit, true);
  assert.equal(b.events.length, 0);
  const ai = b.backend.db.step;
  r = b.move(ai.from, ai.to).report();
  assert.equal(r.body.state, 'await_player');
  assert.deepEqual(sounds(r), ['your_turn_easy']);
  r = b.choose();
  assert.equal(r.body.trail.times, 2, 'the black button shows the last move again');
  assert.equal(b.backend.db.game.moves.length, 2);
});

test('setup guidance: green = missing, red = extra, then starts', () => {
  const b = new Board(new MockBackend(), START.filter((s) => s !== 'a1').concat('a4'));
  let r = b.hello();
  assert.equal(r.body.state, 'setup');
  assert.deepEqual(sounds(r), []);
  assert.deepEqual(r.body.leds, [{ sq: 'a1', c: '#00FF00' }, { sq: 'a4', c: '#FF0000', fx: 'blink' }]);
  assert.deepEqual(sounds(b.press()), [], 'a press changes nothing');
  r = b.move('a4', 'a1').report();
  assert.equal(r.body.state, 'choose_side');
});

test('illegal move: 200, stays await_player, commit false, then a legal retry works', () => {
  const b = new Board(new MockBackend(), START);
  b.start();
  let r = b.lift('e2').place('e5').press();
  assert.equal(r.status, 200);
  assert.equal(r.body.state, 'await_player');
  assert.equal(r.body.commit, false);
  assert.deepEqual(sounds(r), ['illegal_move']);
  assert.deepEqual(r.body.leds, [{ sq: 'e2', c: '#00FF00' }, { sq: 'e5', c: '#FF0000', fx: 'blink' }]);
  b.lift('e5').place('e4');
  r = b.press();
  assert.equal(r.body.state, 'await_opponent_sync');
  assert.equal(b.backend.db.game.moves[0], 'e2e4');
});

test('help, when switched on: first the piece, then where to', () => {
  const b = new Board(new MockBackend({ config: { help: true } }), START);
  b.start();
  const blue = (r) => r.body.leds.filter((l) => l.c === '#0080FF');
  const first = blue(b.press());
  assert.equal(first.length, 1);
  const second = blue(b.press()).sort((x, y) => (y.sq === first[0].sq) - (x.sq === first[0].sq));
  assert.equal(second.length, 2);
  assert.equal(second[0].sq, first[0].sq);
});

test('AI capture: take the piece away first; lifting the AI piece alone does not count', () => {
  const be = new MockBackend();
  const b = new Board(be, START);
  be.useCard('strong');
  b.start();
  // After 1.e4 d5 greedy white, played by the mock, takes on d5.
  Object.assign(be.db.game, { side: 'b', moves: ['e2e4'] });
  b.occ = new Set(START.filter((s) => s !== 'e2').concat('e4'));
  be.db.base = b.occHex;
  let r = b.move('d7', 'd5').press();
  assert.equal(r.body.state, 'await_opponent_sync');
  assert.deepEqual(r.body.leds, [{ sq: 'e4', c: '#0080FF' }, { sq: 'd5', c: '#FF0000', fx: 'blink' }]);
  r = b.lift('e4').report();
  assert.equal(r.body.state, 'await_opponent_sync');
  r = b.lift('d5').report();
  assert.equal(r.body.state, 'await_opponent_sync');
  r = b.place('d5').report();
  assert.equal(r.body.state, 'await_player');
});

test('knocked piece during sync -> out_of_sync, then recovers', () => {
  const b = new Board(new MockBackend(), START);
  b.start();
  b.move('d2', 'd4').press();
  const ai = b.backend.db.step;
  let r = b.lift('a1').report();
  assert.equal(r.body.state, 'out_of_sync');
  assert.deepEqual(sounds(r), ['out_of_sync']);
  r = b.place('a1').move(ai.from, ai.to).report();
  assert.equal(r.body.state, 'await_player');
});

test('slow engine: opponent_thinking + poll_ms until the move is ready', () => {
  let now = 1_000_000;
  const b = new Board(new MockBackend({ now: () => now, config: { aiThinkMs: 3000 } }), START);
  b.start();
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
  assert.deepEqual(sounds(r), ['opponent_moved_easy']);
});

test('idempotency: same seq replays, lower seq is stale, unknown boot needs hello', () => {
  const b = new Board(new MockBackend({ config: { help: true } }), START);
  b.start();
  const first = b.press();
  const replay = b.report({ src: 'clock', event: 'press' }, { seq: b.seq });
  assert.deepEqual(replay.body, first.body);
  assert.equal(b.backend.db.hint.showTo, undefined, 'replay must not count as a second press');
  b.press();
  assert.equal(b.report(null, { seq: 1 }).status, 409);
  assert.equal(b.last.error.code, 'stale_seq');
  b.bootId = 'ffff0000';
  assert.equal(b.report().body.error.code, 'need_hello');
});

test('putting the pieces back takes back the move', () => {
  const b = new Board(new MockBackend(), START);
  b.start();
  const turn = (from, to) => {
    b.move(from, to).press();
    const { from: f, to: t } = b.backend.db.step;
    b.move(f, t).report();
    return [f, t];
  };
  turn('e2', 'e4');
  const [f, t] = turn('g1', 'h3');
  b.lift(t).place(f).report();
  assert.equal(b.backend.db.game.moves.length, 4);
  const r = b.move('h3', 'g1').report();
  assert.equal(r.body.state, 'await_player');
  assert.equal(b.backend.db.game.moves.length, 2);
  b.occ = new Set(START);
  assert.deepEqual(sounds(b.report()), ['choose_side']);
  assert.equal(b.backend.db.game.moves.length, 0);
});

test('black in front: the light moves to the far side, the computer starts', () => {
  const b = new Board(new MockBackend(), START);
  b.hello();
  let r = b.choose();
  assert.ok(r.body.leds.every((l) => l.sq[1] >= '7'));
  r = b.press();
  assert.deepEqual(sounds(r), ['game_start_easy']);
  assert.equal(r.body.poll_ms, 2500);
  assert.equal(r.body.game.side, 'b');
  assert.equal(r.body.game.flip, true);
  r = b.report();
  assert.equal(r.body.state, 'await_opponent_sync');
  const [from, to] = [r.body.trail.path[0], r.body.trail.path.at(-1)];
  assert.ok(from[1] >= '7' && to[1] >= '5', 'white moves on the far side');
  assert.equal(b.choose().body.state, 'choose_side', 'nobody moved yet: choose again');
  b.press(); r = b.report();
  r = b.move(r.body.trail.path[0], r.body.trail.path.at(-1)).report();
  assert.deepEqual(sounds(r), ['your_turn_easy']);
  assert.ok(r.body.leds.every((l) => l.sq[1] <= '2'), 'the player has the near side');
  r = b.move('e2', 'e4').press();
  assert.match(b.backend.db.game.moves[1], /^d7d5$/);
});

test('cards: at once before the first move, otherwise for the next game', () => {
  const be = new MockBackend();
  const b = new Board(be, START);
  b.hello();
  assert.equal(be.useCard('family'), 'now');
  let r = b.report();
  assert.deepEqual(sounds(r), ['opponent_family']);
  assert.equal(r.body.game.mode, 'two_player');
  b.press();
  b.move('e2', 'e4').press();
  assert.equal(be.useCard('strong'), 'next_game');
  assert.equal(b.report().body.game.mode, 'two_player');
  b.bootId = 'ffff0000'; b.occ = new Set(START); b.events = []; b.seq = 0;
  r = b.hello();
  assert.deepEqual(sounds(r), ['opponent_strong', 'choose_side']);
  assert.equal(r.body.game.level, 1);
});

test('sounds: a rising note for every piece, captures and checks', () => {
  const b = new Board(new MockBackend(), []);
  b.hello();
  assert.deepEqual(['a1', 'b1', 'c1'].flatMap((sq) => sounds(b.place(sq).report())), ['setup_1', 'setup_2', 'setup_3']);
  assert.deepEqual(sounds(b.place('e5').report()), [], 'not where it belongs');

  const f = new Board(new MockBackend(), START);
  f.backend.useCard('family');
  f.start();
  assert.deepEqual(sounds(f.move('e2', 'e4').press()), ['your_turn_family']);
  f.move('f7', 'f5').press();
  f.lift('f5');
  assert.deepEqual(sounds(f.move('e4', 'f5').press()), ['player_captures_family', 'your_turn_family']);
  f.move('g7', 'g6').press();
  assert.deepEqual(sounds(f.move('d1', 'h5').press()), ['your_turn_family']);
  f.move('a7', 'a6').press();
  f.lift('g6');
  assert.deepEqual(sounds(f.move('h5', 'g6').press()), ['player_captures_family', 'check_family']);
});

test('the catalog and the sound files are the same list', () => {
  const keys = Object.keys(parseSoundCatalog(readFileSync(join(PROTO, 'sounds.md'), 'utf8'))).sort();
  const computerOnly = /^(opponent_moved|opponent_captures|player_checks|lose)_family$/;
  for (const set of ['low', 'mid']) {
    const files = readdirSync(join(PROTO, '../../firmware/board/sounds', set)).map((f) => f.replace('.wav', '')).sort();
    assert.deepEqual(files, keys.filter((k) => !computerOnly.test(k)));
  }
});

test('promotion: the pawn is exchanged before the game goes on', () => {
  const be = new MockBackend();
  be.useCard('family');
  const b = new Board(be, START);
  b.start();
  for (const m of 'a2a4 b7b5 a4b5 a7a6 b5a6 c8b7 a6b7 g8f6 b7a8'.split(' ')) b.move(m.slice(0, 2), m.slice(2)).press();
  assert.equal(b.last.state, 'promote');
  assert.equal(b.last.anim_at, 'a8');
  assert.deepEqual(b.last.leds, [{ sq: 'a8', c: '#FF0000', fx: 'blink' }]);
  assert.deepEqual(b.lift('a8').report().body.leds, [{ sq: 'a8', c: '#00FF00' }]);
  assert.equal(b.place('a8').report().body.state, 'await_player');
});

test('two players: the winner\'s pieces light up, a draw shows a face', () => {
  const be = new MockBackend();
  be.useCard('family');
  const b = new Board(be, START);
  b.start();
  for (const m of 'f2f3 e7e5 g2g4 d8h4'.split(' ')) b.move(m.slice(0, 2), m.slice(2)).press();
  assert.equal(b.last.anim, 'celebrate');
  assert.equal(b.last.leds.filter((l) => l.c === '#FFBE00').length, 16);
  assert.deepEqual(b.last.leds.at(-1), { sq: 'e1', c: '#FF0000' });
  b.occ = new Set(START); b.events = []; b.report(); b.press();
  for (const m of 'g1f3 g8f6 f3g1 f6g8 g1f3 g8f6 f3g1 f6g8'.split(' ')) b.move(m.slice(0, 2), m.slice(2)).press();
  assert.equal(b.last.state, 'game_over');
  assert.equal(b.last.leds.length, 26);
});

test('free play: no lights from the backend, another card ends it', () => {
  const be = new MockBackend();
  be.useCard('two');
  const b = new Board(be, START);
  let r = b.hello();
  assert.equal(r.body.state, 'free_play');
  assert.deepEqual(sounds(r), ['opponent_family']);
  r = b.move('e2', 'e5').press();
  assert.deepEqual([r.body.state, r.body.leds, r.body.game, r.body.commit], ['free_play', [], null, true]);
  assert.equal(be.useCard('easy'), 'now');
  assert.equal(b.report().body.state, 'setup');
});

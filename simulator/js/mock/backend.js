// In-browser mock of the Go backend (protocol v1, docs/protocol/README.md), for working on
// the simulator without running Go. The reference implementation is backend/; the mock is
// simpler and does not follow every rule (see simulator/README.md).

import { Chess } from '../../vendor/chess.js';
import {
  SQUARES, START_OCC, occFromChess, occFromHex, occHas, occToHex, occToSquares,
} from '../occ.js';
import { pickMove } from './engine.js';

const C = { GREEN: '#00FF00', FAINT: '#003800', RED: '#FF0000', BLUE: '#0080FF' };

export const OPPONENTS = {
  easy: { mode: 'vs_ai', level: 0 },
  strong: { mode: 'vs_ai', level: 1 },
  family: { mode: 'two_player', level: 0 },
};

const AI_LINES = {
  capture: ['嘿嘿，這顆棋子我收下了！', '吃掉囉！你要小心一點喔。'],
  check: ['將軍！看你怎麼逃～', '你的國王有危險囉！'],
  normal: ['好好想一想。', '這步棋我想了很久喔。', '嗯……這樣走應該不錯。'],
};

export const DEFAULT_CONFIG = {
  aiThinkMs: 300, // >= thinkThresholdMs -> opponent_thinking + poll_ms
  thinkThresholdMs: 1000,
  pollMs: 500,
  cueMs: 1500, // the whole board lights up when a game starts
  help: false, // a press without a move shows a suggestion
  waitPollMs: 2000, // before the first move: a card may choose another opponent
  aiVoiceMs: 2500, // time until an AI voice line is "generated"
  aiVoiceChance: 0.5, // chance of an AI line on a quiet move (captures/checks always talk)
  aiVoiceFail: false, // /voice returns 204
};

function freshDb() {
  return {
    v: 3,
    settings: { volume: 6, brightness: 40 },
    gameCounter: 0,
    opponent: 'easy',
    side: 'w',
    cue: false,
    announce: false,
    phase: 'setup', // setup | play | over
    game: null, // {id, mode, level, side, moves: [uci], result, reason, loser}
    base: occToHex(0n), // last occupancy that matched the game (before step)
    step: null, // the opponent's move while the player still has to make it
    thinking: null, // {readyAt, uci}
    stray: false,
    illegal: null, // LEDs after a rejected move
    hint: null, // {from, to, showTo}
    session: null, // {bootId, lastSeq, lastResp}
    voices: {}, // id -> {text, readyAt}
    voiceCounter: 0,
  };
}

export class MockBackend {
  /**
   * @param {object} opts
   * @param {object} [opts.db]        persisted state from a previous run
   * @param {object} [opts.config]
   * @param {() => number} [opts.now]
   * @param {() => number} [opts.rand]
   */
  constructor({ db, config, now, rand } = {}) {
    this.db = db?.v === 3 ? db : freshDb();
    this.config = { ...DEFAULT_CONFIG, ...(config || {}) };
    this.now = now || (() => Date.now());
    this.rand = rand || Math.random;
  }

  // ---------------------------------------------------------------- endpoints

  hello(body) {
    if (body.proto !== 1) return err(426, 'proto_unsupported', `proto ${body.proto} not supported`);
    const resync = body.reason === 'resync' && this.db.session;
    this.db.session = { bootId: body.boot_id, lastSeq: 0, lastResp: null };
    const resp = this.#handle(occFromHex(body.occ), [], null, !resync);
    resp.settings = { ...this.db.settings };
    return ok(resp);
  }

  report(body) {
    const s = this.db.session;
    if (!s || s.bootId !== body.boot_id) return err(409, 'need_hello', `no /hello for boot ${body.boot_id}`);
    if (body.seq === s.lastSeq && s.lastResp) return ok(clone(s.lastResp));
    if (body.seq < s.lastSeq) return err(409, 'stale_seq', `seq ${body.seq} < last seen ${s.lastSeq} for boot ${s.bootId}`);
    const resp = this.#handle(occFromHex(body.occ), body.events || [], body.input || null, false);
    s.lastSeq = body.seq;
    s.lastResp = clone(resp);
    return ok(resp);
  }

  /** What POST /c/{code} does. Returns 'now' or 'next_game'. */
  useCard(opponent, side) {
    this.db.opponent = opponent;
    this.db.side = side || 'w';
    if (!side) this.db.announce = true;
    return this.#waiting() ? 'now' : 'next_game';
  }

  /** Mock of GET /v1/voice/{id}: returns text instead of WAV, plus how long to hold the request. */
  voice(id) {
    const v = this.db.voices[id];
    if (!v) return { status: 404 };
    const waitMs = Math.max(0, v.readyAt - this.now());
    if (this.config.aiVoiceFail || waitMs > 10000) return { status: 204, waitMs: Math.min(waitMs, 10000) };
    return { status: 200, text: v.text, waitMs };
  }

  /** Same shape as GET /v1/debug/game of the Go backend. */
  debugGame() {
    if (!this.db.game) return { game: null };
    const chess = this.#position();
    return { game: this.db.game, fen: chess.fen(), san: chess.history() };
  }

  // ---------------------------------------------------------------- one request

  #handle(occ, events, input, boot) {
    const d = this.db;
    this.occ = occ; this.events = events; this.pressed = input?.src === 'clock';
    this.out = { commit: false, voice: [], anim: undefined, poll: undefined };
    d.cue = false;
    if (boot) {
      this.#say('hello');
      this.#newGame();
    } else {
      if (this.#waiting() && this.#meetOpponent()) { /* started again */ } else if (d.phase === 'play') this.#onPlay();
      else if (d.phase === 'over') {
        this.out.commit = true;
        if (this.pressed || occ !== this.#base()) this.#newGame();
      } else {
        this.out.commit = true;
        if (occ === START_OCC) this.#startPlay();
        else if (this.pressed) this.#say('setup_start');
      }
    }
    return this.#response();
  }

  #say(...keys) { this.out.voice.push(...keys.map((k) => ({ sys: k }))); }
  #base() { return occFromHex(this.db.base); }
  #waiting() {
    const { phase, game: g, step } = this.db;
    return phase !== 'play' || g.moves.length === 0
      || (g.moves.length === 1 && !!step && g.side === 'b' && this.occ === this.#base());
  }

  /** The current occupancy matches the game. */
  #settled() {
    Object.assign(this.db, { base: occToHex(this.occ), step: null, thinking: null, stray: false, illegal: null, hint: null });
    this.out.commit = true;
  }

  // ---------------------------------------------------------------- new game

  #newGame() {
    const d = this.db;
    d.gameCounter += 1;
    const day = new Date(this.now()).toISOString().slice(0, 10).replaceAll('-', '');
    d.game = { id: `g_${day}_${String(d.gameCounter).padStart(2, '0')}`, moves: [], result: '' };
    d.phase = 'setup';
    this.#settled();
    this.#meetOpponent();
    if (this.occ === START_OCC) this.#startPlay();
    else this.#say('setup_start');
  }

  #startPlay() {
    this.db.phase = 'play';
    this.#settled();
    this.db.cue = true;
    this.#say(this.#opponentToMove() ? 'game_start_black' : 'game_start');
  }

  /** Applies the chosen opponent and side. True if that started the game again. */
  #meetOpponent() {
    const d = this.db;
    if (d.announce) this.#say('opponent_' + d.opponent);
    d.announce = false;
    if (!d.game || d.game.result) return false;
    const o = OPPONENTS[d.opponent];
    const side = o.mode === 'vs_ai' ? d.side : 'w';
    const again = d.phase === 'play' && d.game.side !== side;
    Object.assign(d.game, o, { side });
    if (again) { d.game.moves = []; this.#startPlay(); }
    return again;
  }

  // ---------------------------------------------------------------- play

  #onPlay() {
    const d = this.db;
    const base = this.#base();
    const mine = !d.step && !this.#opponentToMove();
    const move = mine && this.occ !== base ? this.#findMove() : null;
    if (!move && this.occ !== base && (!d.step || this.occ !== occFromHex(d.step.expected))) {
      if (this.occ === START_OCC) { this.#newGame(); return; }
      const n = this.#putBack();
      if (n >= 0) {
        d.game.moves.length = n;
        this.#settled();
        return;
      }
    }
    if (mine && this.pressed) {
      if (this.occ === base) this.#help();
      else if (move) this.#play(move);
      else this.#reject();
      return;
    }
    this.#advance();
  }

  #opponentToMove() {
    const g = this.db.game;
    return g.mode === 'vs_ai' && this.#position().turn() !== g.side;
  }

  /** Number of moves left if the pieces stand as before an earlier move of the player, else -1. */
  #putBack() {
    const { game: g, step } = this.db;
    const now = g.moves.length - (step ? 1 : 0);
    for (let n = now - 1; n >= 0; n--) {
      const chess = this.#position(n);
      if ((g.mode !== 'vs_ai' || chess.turn() === g.side) && occFromChess(chess) === this.occ) return n;
    }
    return -1;
  }

  #advance() {
    const d = this.db;
    if (d.step) {
      if (!this.#stepDone()) { this.#checkStray(); return; }
      this.#settled();
    }
    const chess = this.#position();
    if (chess.isGameOver()) { this.#endGame(chess); return; }
    if (!this.#opponentToMove()) {
      if (this.occ === this.#base()) { this.out.commit = true; d.illegal = null; }
      return;
    }
    if (!d.thinking) {
      const mv = pickMove(chess, d.game.level, this.rand);
      d.thinking = { readyAt: this.now() + this.config.aiThinkMs, uci: uciOf(mv) };
    }
    if (this.config.aiThinkMs >= this.config.thinkThresholdMs && this.now() < d.thinking.readyAt) {
      this.out.anim = 'thinking';
      this.out.poll = this.config.pollMs;
      return;
    }
    this.#showAiMove(d.thinking.uci);
  }

  #showAiMove(uci) {
    const d = this.db;
    const chess = this.#position();
    const mv = chess.move(fromUci(uci));
    d.game.moves.push(uci);
    d.thinking = null;
    const extra = [];
    const rank = mv.from[1];
    if (mv.flags.includes('k')) extra.push('h' + rank, 'f' + rank);
    if (mv.flags.includes('q')) extra.push('a' + rank, 'd' + rank);
    if (mv.flags.includes('e')) extra.push(mv.to[0] + rank);
    d.step = { from: mv.from, to: mv.to, extra, capture: mv.flags.includes('c'), expected: occToHex(occFromChess(chess)) };
    if (d.game.moves.length > 1) this.#say('opponent_moved'); // the start already said so
    if (mv.promotion) this.#say('promote_queen');
    const check = chess.inCheck() && !chess.isCheckmate();
    if (check) this.#say('check');
    const kind = mv.captured ? 'capture' : check ? 'check' : 'normal';
    if (kind !== 'normal' || this.rand() < this.config.aiVoiceChance) {
      const lines = AI_LINES[kind];
      this.out.voice.push({ ai: this.#newVoice(lines[Math.floor(this.rand() * lines.length)]) });
    }
  }

  #newVoice(text) {
    this.db.voiceCounter += 1;
    const id = 'v_' + this.db.voiceCounter;
    this.db.voices[id] = { text, readyAt: this.now() + this.config.aiVoiceMs };
    return id;
  }

  #lastIndex(sq, op) { return this.events.findLastIndex((e) => e.sq === sq && e.op === op); }
  #landed(from, to) {
    const lift = this.#lastIndex(from, 'lift');
    return lift >= 0 && this.#lastIndex(to, 'place') > lift;
  }

  /** occ alone cannot tell "capturing piece in hand" from "captured". */
  #stepDone() {
    const s = this.db.step;
    return this.occ === occFromHex(s.expected) && (!s.capture || this.pressed || this.#landed(s.from, s.to));
  }

  #checkStray() {
    const d = this.db;
    const fine = [d.step.from, d.step.to, ...d.step.extra];
    if (!d.stray && !this.pressed) {
      const own = d.game.moves.at(-2); // may be on its way back
      if (own) fine.push(own.slice(0, 2), own.slice(2, 4));
    }
    const stray = occToSquares(this.occ ^ this.#base()).some((sq) => !fine.includes(sq));
    if (stray && !d.stray) this.#say('out_of_sync');
    else if (this.pressed) this.#say('opponent_moved');
    d.stray = stray;
  }

  // ---------------------------------------------------------------- the player's move

  #findMove() {
    const chess = this.#position();
    const found = chess.moves({ verbose: true }).filter((m) => {
      if (m.promotion && m.promotion !== 'q') return false;
      chess.move(m);
      const same = occFromChess(chess) === this.occ;
      chess.undo();
      return same && (!m.flags.includes('c') || this.#landed(m.from, m.to));
    });
    // A queen may have several victims: the square something was last put on tells.
    return found.sort((a, b) => this.#lastIndex(b.to, 'place') - this.#lastIndex(a.to, 'place'))[0] || null;
  }

  #play(mv) {
    const d = this.db;
    d.game.moves.push(uciOf(mv));
    this.#settled();
    const chess = this.#position();
    if (mv.promotion) this.#say('promote_queen');
    if (chess.inCheck() && !chess.isCheckmate()) this.#say('check');
    this.#advance();
  }

  #reject() {
    const base = this.#base();
    const wrong = occToSquares(this.occ & ~base);
    const last = this.events.findLast((e) => e.op === 'place');
    if (last && occHas(base, last.sq) && this.occ !== base && occToSquares(base & ~this.occ).some((sq) => this.#landed(sq, last.sq))) wrong.push(last.sq);
    if (!wrong.length) return; // the piece is still in hand
    this.db.illegal = [...diff(this.occ, base), ...wrong.map((sq) => ({ sq, c: C.RED, fx: 'blink' }))];
    this.#say('illegal_move');
  }

  /** First press: which piece. Second press: also where to. */
  #help() {
    const d = this.db;
    this.out.commit = true;
    if (!this.config.help) return;
    if (d.hint) { d.hint.showTo = true; return; }
    const mv = pickMove(this.#position(), 2, this.rand);
    if (mv) d.hint = { from: mv.from, to: mv.to };
  }

  #endGame(chess) {
    const g = this.db.game;
    g.result = 'draw';
    if (chess.isCheckmate()) {
      g.loser = chess.turn();
      g.reason = 'checkmate';
      g.result = g.mode === 'vs_ai' && g.loser === g.side ? 'lose' : 'win';
    }
    this.db.phase = 'over';
    this.#settled();
    this.#say(g.result);
    if (g.result === 'win') this.out.anim = 'celebrate';
  }

  // ---------------------------------------------------------------- response

  #position(n) {
    const chess = new Chess();
    for (const uci of (this.db.game?.moves || []).slice(0, n)) chess.move(fromUci(uci));
    return chess;
  }

  #state() {
    const d = this.db;
    if (d.phase === 'setup') return 'setup';
    if (d.phase === 'over') return 'game_over';
    if (d.step) return d.stray ? 'out_of_sync' : 'await_opponent_sync';
    return this.#opponentToMove() ? 'opponent_thinking' : 'await_player';
  }

  #leds(state) {
    const d = this.db;
    if (d.cue) return SQUARES.map((sq) => ({ sq, c: C.GREEN }));
    if (state === 'setup') return diff(this.occ, START_OCC);
    if (state === 'out_of_sync') return diff(this.occ, occFromHex(d.step.expected));
    const leds = [];
    if (state === 'await_opponent_sync') {
      const s = d.step;
      const victim = s.capture && this.#lastIndex(s.to, 'lift') < 0;
      put(leds, { sq: s.from, c: C.BLUE });
      put(leds, { sq: s.to, c: victim ? C.RED : C.BLUE, fx: 'blink' });
      if (s.extra.length === 1) put(leds, { sq: s.extra[0], c: C.RED, fx: 'blink' });
      if (s.extra.length === 2) { put(leds, { sq: s.extra[0], c: C.BLUE }); put(leds, { sq: s.extra[1], c: C.BLUE, fx: 'blink' }); }
      return leds;
    }
    if (state !== 'await_player') return leds;
    const chess = this.#position();
    if (chess.inCheck()) put(leds, { sq: chess.findPiece({ type: 'k', color: chess.turn() })[0], c: C.RED });
    if (d.illegal) { d.illegal.forEach((l) => put(leds, l)); return leds; }
    const base = this.#base();
    if (!d.game.moves.length && this.occ === base) {
      for (const p of chess.board().flat()) if (p?.color === chess.turn()) put(leds, { sq: p.square, c: C.FAINT });
    }
    const lift = this.events.findLast((e) => e.op === 'lift' && occHas(base, e.sq) && !occHas(this.occ, e.sq)
      && chess.get(e.sq)?.color === chess.turn());
    if (lift) for (const m of chess.moves({ square: lift.sq, verbose: true })) put(leds, { sq: m.to, c: C.GREEN });
    if (d.hint) {
      put(leds, d.hint.showTo ? { sq: d.hint.from, c: C.BLUE } : { sq: d.hint.from, c: C.BLUE, fx: 'blink' });
      if (d.hint.showTo) put(leds, { sq: d.hint.to, c: C.BLUE, fx: 'blink' });
    }
    return leds;
  }

  #response() {
    const g = this.db.game;
    const state = this.#state();
    const r = { state, commit: this.out.commit, leds: this.#leds(state) };
    if (this.out.voice.length) r.voice = this.out.voice;
    if (this.out.anim) r.anim = this.out.anim;
    const poll = this.db.cue ? this.config.cueMs : this.out.poll || (this.#waiting() ? this.config.waitPollMs : 0);
    if (poll) r.poll_ms = poll;
    r.game = null;
    if (g && !g.result) {
      const chess = this.#position();
      r.game = { id: g.id, fen: chess.fen(), side: g.mode === 'two_player' ? chess.turn() : g.side, mode: g.mode, level: g.level };
    }
    return r;
  }
}

/** green = piece missing, blinking red = should be empty. */
function diff(occ, target) {
  return [
    ...occToSquares(target & ~occ).map((sq) => ({ sq, c: C.GREEN })),
    ...occToSquares(occ & ~target).map((sq) => ({ sq, c: C.RED, fx: 'blink' })),
  ];
}

function put(leds, led) {
  const i = leds.findIndex((l) => l.sq === led.sq);
  if (i >= 0) leds[i] = led; else leds.push(led);
}

const uciOf = (m) => m.from + m.to + (m.promotion ? 'q' : '');
const fromUci = (u) => ({ from: u.slice(0, 2), to: u.slice(2, 4), promotion: u[4] });
function clone(o) { return JSON.parse(JSON.stringify(o)); }
function ok(body) { return { status: 200, body }; }
function err(status, code, message) { return { status, body: { error: { code, message } } }; }

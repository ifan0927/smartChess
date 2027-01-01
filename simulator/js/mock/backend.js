// In-browser mock of the Go backend (protocol v1, docs/protocol/README.md), for working on
// the simulator without running Go. The reference implementation is backend/; the mock is
// simpler and does not follow every rule (see simulator/README.md).

import { Chess } from '../../vendor/chess.js';
import {
  SQUARES, START_OCC, occFromChess, occFromHex, occFromSquares, occHas, occToHex, occToSquares,
  popcount, squarePath, turnSq,
} from '../occ.js';
import { pickMove } from './engine.js';

const C = {
  WHITE: '#FFFFFF', YELLOW: '#FFBE00', SOFT_YELLOW: '#664C00', GREEN: '#00FF00', RED: '#FF0000', BLUE: '#0080FF',
};
const SMILE = ['..####..', '.#....#.', '#.#..#.#', '#......#', '#.#..#.#', '#..##..#', '.#....#.', '..####..'];

export const OPPONENTS = {
  beginner: { mode: 'vs_ai', level: 2 },
  easy: { mode: 'vs_ai', level: 0 },
  strong: { mode: 'vs_ai', level: 1 },
  family: { mode: 'two_player', level: 0 },
  two: { mode: 'free', level: 0 },
};

const DRAW = ['..####..', '.#....#.', '#.#..#.#', '#......#', '#.####.#', '#......#', '.#....#.', '..####..'];

export const DEFAULT_CONFIG = {
  aiThinkMs: 300, // >= thinkThresholdMs -> opponent_thinking + poll_ms
  thinkThresholdMs: 1000,
  pollMs: 500,
  startMs: 2500, // the start sound and animation, before the computer's first move
  help: false, // a press without a move shows a suggestion
  waitPollMs: 2000, // before the first move: a card may choose another opponent
};

function freshDb() {
  return {
    v: 5,
    settings: { volume: 6, brightness: 40 },
    gameCounter: 0,
    opponent: 'easy',
    flip: false, // white stands on the far side: squares are turned on the way in and out
    announce: false,
    phase: 'setup', // setup | side | play | over | free
    game: null, // {id, mode, level, side, moves: [uci], result, reason, loser}
    base: occToHex(0n), // last occupancy that matched the game (before step)
    step: null, // the opponent's move while the player still has to make it
    swap: null, // square of a pawn that has to be exchanged for a queen
    thinking: null, // {readyAt, uci}
    stray: false,
    illegal: null, // LEDs after a rejected move
    hint: null, // {from, to, showTo}
    session: null, // {bootId, lastSeq, lastResp, lastOcc}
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
    this.db = db?.v === 5 ? db : freshDb();
    this.config = { ...DEFAULT_CONFIG, ...(config || {}) };
    this.now = now || (() => Date.now());
    this.rand = rand || Math.random;
  }

  // ---------------------------------------------------------------- endpoints

  hello(body) {
    if (body.proto !== 1) return err(426, 'proto_unsupported', `proto ${body.proto} not supported`);
    const resync = body.reason === 'resync' && this.db.session;
    this.db.session = { bootId: body.boot_id, lastSeq: 0, lastResp: null, lastOcc: resync ? this.db.session.lastOcc : body.occ };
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
  useCard(opponent) {
    this.db.opponent = opponent;
    this.db.announce = true;
    return this.#waiting() ? 'now' : 'next_game';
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
    this.occ = this.#turned(occ);
    this.events = d.flip ? events.map((e) => ({ ...e, sq: turnSq(e.sq) })) : events;
    this.pressed = input?.src === 'clock'; this.chose = input?.src === 'choose';
    this.out = { commit: false, sounds: [], anim: undefined, animAt: undefined, trail: undefined, poll: undefined };
    if (boot) {
      this.#newGame();
    } else {
      const switches = (OPPONENTS[d.opponent].mode === 'free') !== (d.phase === 'free');
      if (this.#waiting() && switches) this.#newGame();
      else if (d.phase === 'free') this.out.commit = true;
      else if (this.#waiting() && this.#meetOpponent()) { /* started again */ } else if (d.phase === 'play') {
        if (this.chose && this.#waiting() && this.occ === this.#base()) {
          d.game.moves = [];
          this.#askSide();
        } else {
          this.#onPlay();
          if (this.chose) this.#replay();
        }
      } else if (d.phase === 'over') {
        this.out.commit = true;
        if (this.occ !== this.#base()) this.#newGame();
        else if (this.chose) this.#replay();
      } else if (d.phase === 'side') {
        this.out.commit = true;
        if (this.occ !== START_OCC) d.phase = 'setup';
        else if (this.chose) this.#setFlip(!d.flip);
        else if (this.pressed) this.#startPlay();
      } else {
        this.out.commit = true;
        if (this.occ === START_OCC) { this.#askSide(); this.out.anim = 'ready'; } else this.#setupNote();
      }
    }
    d.session.lastOcc = occToHex(occ);
    return this.#response();
  }

  #sound(...keys) { this.out.sounds.push(...keys.map((k) => ({ sys: k }))); }
  /** The version of a sound that belongs to the opponent of this game. */
  #soundWho(key) {
    const g = this.db.game;
    const who = Object.keys(OPPONENTS).find((k) => OPPONENTS[k].mode === g.mode && OPPONENTS[k].level === g.level);
    this.#sound(`${key}_${who}`);
  }
  #turned(occ) { return this.db.flip ? occFromSquares(occToSquares(occ).map(turnSq)) : occ; }
  #setFlip(flip) {
    const board = this.#turned(this.occ);
    this.db.flip = flip;
    this.occ = this.#turned(board);
  }
  #base() { return occFromHex(this.db.base); }
  #waiting() {
    const { phase, game: g, step } = this.db;
    return phase !== 'play' || g.moves.length === 0
      || (g.moves.length === 1 && !!step && g.side === 'b' && this.occ === this.#base());
  }

  /** The current occupancy matches the game. */
  #settled() {
    Object.assign(this.db, { base: occToHex(this.occ), step: null, swap: null, thinking: null, stray: false, illegal: null, hint: null });
    this.out.commit = true;
  }

  // ---------------------------------------------------------------- new game

  #newGame() {
    const d = this.db;
    if (OPPONENTS[d.opponent].mode === 'free') {
      if (d.announce) this.#sound('opponent_family'); // has no sound of its own
      Object.assign(d, { announce: false, phase: 'free', game: null });
      this.#setFlip(false);
      this.#settled();
      return;
    }
    d.gameCounter += 1;
    const day = new Date(this.now()).toISOString().slice(0, 10).replaceAll('-', '');
    d.game = { id: `g_${day}_${String(d.gameCounter).padStart(2, '0')}`, moves: [], result: '' };
    d.phase = 'setup';
    this.#setFlip(false);
    this.#settled();
    this.#meetOpponent();
    if (this.occ === START_OCC) { this.#askSide(); this.out.anim = 'ready'; }
  }

  /** A missing piece was put on its square: a higher note for every piece of a row. */
  #setupNote() {
    const have = (occ) => popcount(occ & START_OCC);
    const n = have(this.occ);
    if (n > have(this.#turned(occFromHex(this.db.session.lastOcc)))) this.#sound(`setup_${((n - 1) % 8) + 1}`);
  }

  /** Where are the white pieces? The black button moves the light, the white one starts. */
  #askSide() {
    this.db.phase = 'side';
    this.#settled();
    this.#sound('choose_side');
  }

  #side() { return this.db.flip && this.db.game.mode === 'vs_ai' ? 'b' : 'w'; }

  #startPlay() {
    this.db.phase = 'play';
    this.db.game.side = this.#side();
    this.#settled();
    this.out.anim = 'start';
    if (this.#opponentToMove()) this.out.poll = this.config.startMs;
    this.#soundWho('game_start');
  }

  /** Applies the chosen opponent. True if that started the game again. */
  #meetOpponent() {
    const d = this.db;
    if (d.announce) this.#sound('opponent_' + d.opponent);
    d.announce = false;
    if (!d.game || d.game.result) return false;
    const o = OPPONENTS[d.opponent];
    const again = d.game.moves.length > 0 && (d.game.mode !== o.mode || d.game.level !== o.level);
    Object.assign(d.game, o);
    d.game.side = this.#side();
    if (again) { d.game.moves = []; this.#startPlay(); }
    return again;
  }

  // ---------------------------------------------------------------- play

  /** The sensors cannot tell a queen from a pawn: one piece up and one down is enough. */
  #startSwap(sq) {
    this.db.swap = sq;
    this.#sound('promote_queen');
    this.out.anim = 'promote'; this.out.animAt = sq;
  }

  /** True while the pawn still has to be exchanged. */
  #awaitSwap() {
    const d = this.db;
    const there = this.occ === this.#base();
    if (there ? !this.pressed && this.#lastIndex(d.swap, 'lift') < 0 : occToHex(this.#base() & ~this.occ) === occToHex(occFromSquares([d.swap])) && !(this.occ & ~this.#base())) {
      if (this.chose) this.#sound('promote_queen');
      return true;
    }
    d.swap = null;
    if (!there) return false;
    this.#settled();
    this.pressed = false;
    if (!this.#opponentToMove()) this.#playerTurn(this.#position());
    this.#advance();
    return true;
  }

  #onPlay() {
    const d = this.db;
    if (d.swap && this.#awaitSwap()) return;
    const base = this.#base();
    const mine = !d.step && !this.#opponentToMove();
    const move = mine && this.occ !== base ? this.#findMove() : null;
    if (!move && this.occ !== base && (!d.step || this.occ !== occFromHex(d.step.expected))) {
      const n = this.#putBack();
      if (this.occ === START_OCC && !(n >= 0 && d.game.moves.length - (d.step ? 1 : 0) === 1)) { this.#newGame(); return; }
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

  #advance(moved = false) {
    const d = this.db;
    const made = !!d.step;
    if (d.step) {
      if (!this.#stepDone()) { this.#checkStray(); return; }
      this.#settled();
      const last = d.game.moves.at(-1);
      if (last[4] && !this.#position().isGameOver()) { this.#startSwap(last.slice(2, 4)); return; }
    }
    const chess = this.#position();
    if (chess.isGameOver()) { this.#endGame(chess); return; }
    if (!this.#opponentToMove()) {
      if (this.occ === this.#base()) { this.out.commit = true; d.illegal = null; }
      if (made || moved) this.#playerTurn(chess);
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
    this.#playStep();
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
    if (stray && !d.stray) this.#sound('out_of_sync');
    else if (this.pressed || this.chose) this.#playStep();
    d.stray = stray;
  }

  #victim() { const s = this.db.step; return s.capture && this.#lastIndex(s.to, 'lift') < 0; }
  #playStep() { this.#soundWho(this.#victim() ? 'opponent_captures' : 'opponent_moved'); }

  /** The player at the board is next. In check a red ring closes on the king. */
  #playerTurn(chess) {
    if (!chess.inCheck()) { this.#soundWho('your_turn'); return; }
    this.#soundWho('check');
    this.out.anim = 'check';
    this.out.animAt = chess.findPiece({ type: 'k', color: chess.turn() })[0];
  }

  /** Why a move was refused: who attacks the king. */
  #showAttacker(chess) {
    const king = chess.findPiece({ type: 'k', color: chess.turn() })[0];
    const from = chess.attackers(king, chess.turn() === 'w' ? 'b' : 'w')[0];
    this.out.trail = { path: squarePath(from, king), c: C.RED, times: 2 };
  }

  /** Shows a move again: the one about to be confirmed, or the last one. */
  #replay() {
    const d = this.db;
    if (d.step || d.swap || d.illegal || d.game.result === 'win') return;
    let m = null; let c = C.BLUE;
    if (this.occ !== this.#base()) { m = this.#findMove(); c = C.WHITE; } else if (d.game.moves.length && (d.phase === 'over' || !this.#opponentToMove())) m = fromUci(d.game.moves.at(-1));
    if (m) this.out.trail = { path: squarePath(m.from, m.to), c, times: 2 };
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
    if (!chess.isGameOver()) {
      if (mv.captured) this.#soundWho('player_captures');
      if (mv.promotion) this.#startSwap(mv.to);
      if (chess.inCheck() && this.#opponentToMove()) this.#soundWho('player_checks');
      if (mv.promotion) return;
    }
    this.#advance(true);
  }

  #reject() {
    const base = this.#base();
    const wrong = occToSquares(this.occ & ~base);
    const last = this.events.findLast((e) => e.op === 'place');
    if (last && occHas(base, last.sq) && this.occ !== base && occToSquares(base & ~this.occ).some((sq) => this.#landed(sq, last.sq))) wrong.push(last.sq);
    if (!wrong.length) return; // the piece is still in hand
    this.db.illegal = [...diff(this.occ, base), ...wrong.map((sq) => ({ sq, c: C.RED, fx: 'blink' }))];
    this.#sound('illegal_move');
    if (this.#position().inCheck()) { this.#showAttacker(this.#position()); this.#soundWho('check'); }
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
    if (g.result === 'draw') this.#sound('draw'); else this.#soundWho(g.result);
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
    if (d.phase === 'free') return 'free_play';
    if (d.phase === 'setup') return 'setup';
    if (d.phase === 'side') return 'choose_side';
    if (d.phase === 'over') return 'game_over';
    if (d.swap) return 'promote';
    if (d.step) return d.stray ? 'out_of_sync' : 'await_opponent_sync';
    return this.#opponentToMove() ? 'opponent_thinking' : 'await_player';
  }

  #leds(state) {
    const d = this.db;
    if (state === 'setup') return diff(this.occ, START_OCC);
    if (state === 'out_of_sync') return diff(this.occ, occFromHex(d.step.expected));
    const leds = [];
    if (state === 'choose_side') return SQUARES.filter((sq) => sq[1] <= '2').map((sq) => ({ sq, c: C.WHITE }));
    if (state === 'promote') return [occHas(this.occ, d.swap) ? { sq: d.swap, c: C.RED, fx: 'blink' } : { sq: d.swap, c: C.GREEN }];
    if (state === 'game_over' && d.game.result === 'win' && d.game.mode === 'two_player') { // whose pieces have won?
      for (const p of this.#position().board().flat()) if (p && p.color !== d.game.loser) put(leds, { sq: p.square, c: C.YELLOW });
      return [...leds, { sq: this.#position().findPiece({ type: 'k', color: d.game.loser })[0], c: C.RED }];
    }
    if (state === 'game_over' && !d.game.loser || state === 'game_over' && d.game.result === 'win') {
      const face = d.game.loser ? SMILE : DRAW;
      const lit = SQUARES.filter((sq) => face[8 - Number(sq[1])]['abcdefgh'.indexOf(sq[0])] === '#');
      return lit.map((sq) => ({ sq: d.flip ? turnSq(sq) : sq, c: C.YELLOW })); // upright for the player
    }
    if (state === 'game_over' && d.game.loser) return [{ sq: this.#position().findPiece({ type: 'k', color: d.game.loser })[0], c: C.RED }];
    if (state === 'await_opponent_sync') {
      const s = d.step;
      const victim = this.#victim();
      put(leds, { sq: s.from, c: C.BLUE });
      put(leds, { sq: s.to, c: victim ? C.RED : C.BLUE, fx: 'blink' });
      if (s.extra.length === 1) put(leds, { sq: s.extra[0], c: C.RED, fx: 'blink' });
      if (s.extra.length === 2) { put(leds, { sq: s.extra[0], c: C.BLUE }); put(leds, { sq: s.extra[1], c: C.BLUE, fx: 'blink' }); }
      return leds;
    }
    if (state !== 'await_player') return leds;
    const chess = this.#position();
    const pending = this.occ !== this.#base() && !d.illegal ? this.#findMove() : null;
    if (pending) return [{ sq: pending.to, c: C.WHITE, fx: 'breathe' }]; // waits for the button
    if (chess.inCheck()) put(leds, { sq: chess.findPiece({ type: 'k', color: chess.turn() })[0], c: C.RED });
    if (d.illegal) { d.illegal.forEach((l) => put(leds, l)); return leds; }
    const base = this.#base();
    if (this.occ === base && !d.hint) {
      if (chess.inCheck()) {
        for (const m of chess.moves({ verbose: true })) if (m.piece !== 'k') put(leds, { sq: m.from, c: C.SOFT_YELLOW });
      } else {
        for (const p of chess.board().flat()) if (p?.color === chess.turn()) put(leds, { sq: p.square, c: C.YELLOW, fx: 'glow' });
      }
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
    const turn = (sq) => (this.db.flip ? turnSq(sq) : sq);
    const s = this.db.step;
    const trail = this.out.trail || (s && !this.db.stray && occHas(this.occ, s.from) && !this.#victim()
      ? { path: squarePath(s.from, s.to), c: C.BLUE } : null);
    const r = { state, commit: this.out.commit, leds: this.#leds(state).map((l) => ({ ...l, sq: turn(l.sq) })) };
    if (trail) r.trail = { ...trail, path: trail.path.map(turn) };
    if (this.out.sounds.length) r.voice = this.out.sounds;
    if (this.out.anim) r.anim = this.out.anim;
    if (this.out.animAt) r.anim_at = turn(this.out.animAt);
    const poll = this.out.poll || (this.#waiting() ? this.config.waitPollMs : 0);
    if (poll) r.poll_ms = poll;
    r.game = null;
    if (g && !g.result) {
      const chess = this.#position();
      r.game = { id: g.id, fen: chess.fen(), side: g.mode === 'two_player' ? chess.turn() : g.side, mode: g.mode, level: g.level };
      if (this.db.flip) r.game.flip = true;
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

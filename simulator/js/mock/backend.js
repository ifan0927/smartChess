// In-browser mock of the Go backend (protocol v1, docs/protocol/README.md), for working on
// the simulator without running Go. The reference implementation is backend/; the mock is
// simpler and does not follow every rule. Its own choices are marked "MOCK CHOICE".

import { Chess } from '../../vendor/chess.js';
import {
  START_OCC, occFromChess, occFromHex, occHas, occToHex, occToSquares,
} from '../occ.js';
import { pickMove } from './engine.js';

const C = {
  AMBER: '#FFB000', GREEN: '#00FF00', RED: '#FF0000', WHITE: '#FFFFFF', BLUE: '#0080FF', DIM: '#404040',
};

const MENUS = {
  resume: ['menu_resume', 'menu_new_game'],
  mode: ['menu_mode_vs_ai', 'menu_mode_two_player', 'menu_mode_grandparent'],
  level: ['menu_level_easy', 'menu_level_normal', 'menu_level_hard'],
  side: ['menu_side_white', 'menu_side_black'],
};
const MENU_ROW = 4; // options are shown on rank 4, starting at file a

const AI_LINES = {
  capture: ['嘿嘿，這顆棋子我收下了！', '吃掉囉！你要小心一點喔。'],
  check: ['將軍！看你怎麼逃～', '你的國王有危險囉！'],
  normal: ['換你了，好好想一想。', '這步棋我想了很久喔。', '嗯……這樣走應該不錯。'],
};

export const DEFAULT_CONFIG = {
  aiThinkMs: 300, // >= thinkThresholdMs -> opponent_thinking + poll_ms
  thinkThresholdMs: 1000,
  pollMs: 500,
  aiVoiceMs: 2500, // time until an AI voice line is "generated"
  aiVoiceChance: 0.5, // chance of an AI line on a quiet move (captures/checks always talk)
  aiVoiceFail: false, // /voice returns 204
  yourTurnAfterSync: true, // play sys:your_turn when the AI move is synced
};

function freshDb() {
  return {
    settings: { volume: 6, brightness: 40 },
    gameCounter: 0,
    game: null, // {id, mode, level, side, moves: [uci], over: null | result}
    session: null, // {bootId, lastSeq, lastResp}
    ui: { state: 'menu', menu: { kind: 'mode', idx: 0 } },
    voices: {}, // id -> {text, readyAt}
    voiceCounter: 0,
  };
}

export class MockBackend {
  /**
   * @param {object} opts
   * @param {object} [opts.db]        persisted state from a previous run (see snapshot())
   * @param {object} [opts.config]
   * @param {() => number} [opts.now]
   * @param {() => number} [opts.rand]
   */
  constructor({ db, config, now, rand } = {}) {
    this.db = db || freshDb();
    this.config = { ...DEFAULT_CONFIG, ...(config || {}) };
    this.now = now || (() => Date.now());
    this.rand = rand || Math.random;
  }

  snapshot() {
    return JSON.parse(JSON.stringify(this.db));
  }

  // ---------------------------------------------------------------- endpoints

  hello(body) {
    if (body.proto !== 1) return err(426, 'proto_unsupported', `proto ${body.proto} not supported`);
    const resync = body.reason === 'resync' && this.db.session;
    this.db.session = { bootId: body.boot_id, lastSeq: 0, lastResp: null };
    const occ = occFromHex(body.occ);
    this.#lastOcc = occ;
    const ui = this.db.ui;
    ui.thinking = null; // engine work is lost on restart; enterTurn() restarts it
    if (resync) {
      const resp = this.#handle(occ, [], null);
      resp.settings = { ...this.db.settings };
      return ok(resp);
    }
    const g = this.db.game;
    let resp;
    if (g && !g.over) {
      resp = this.#enterMenu('resume', ['hello', 'resume_ask']);
    } else {
      resp = this.#enterMenu('mode', ['hello']);
    }
    // MOCK CHOICE: occ is only used after the user picks resume / new game.
    resp.settings = { ...this.db.settings };
    return ok(resp);
  }

  report(body) {
    const s = this.db.session;
    if (!s || s.bootId !== body.boot_id) return err(409, 'need_hello', `no /hello for boot ${body.boot_id}`);
    if (body.seq === s.lastSeq && s.lastResp) return ok(clone(s.lastResp));
    if (body.seq < s.lastSeq) return err(409, 'stale_seq', `seq ${body.seq} < last seen ${s.lastSeq} for boot ${s.bootId}`);
    const resp = this.#handle(occFromHex(body.occ), body.events || [], body.input || null);
    s.lastSeq = body.seq;
    s.lastResp = clone(resp);
    return ok(resp);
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
    const g = this.db.game;
    if (!g) return { game: null };
    const chess = this.#position();
    return { game: { ...g, result: g.over || '' }, fen: chess.fen(), san: chess.history() };
  }

  // ---------------------------------------------------------------- dispatch

  #handle(occ, events, input) {
    const ui = this.db.ui;
    this.#lastOcc = occ;
    switch (ui.state) {
      case 'menu': return this.#onMenu(occ, events, input);
      case 'setup': return this.#onSetup(occ, events, input);
      case 'await_player': return this.#onAwaitPlayer(occ, events, input);
      case 'opponent_thinking': return this.#onThinking(occ, events, input);
      case 'await_opponent_sync':
      case 'out_of_sync': return this.#onSync(occ, events, input);
      case 'game_over': return this.#onGameOver(occ, events, input);
      default: throw new Error('unknown state ' + ui.state);
    }
  }

  // ---------------------------------------------------------------- menu

  #menuOptions(kind) {
    if (MENUS[kind]) return MENUS[kind];
    if (kind === 'ingame') {
      const mode = this.db.game?.mode;
      const o = [];
      if (mode !== 'two_player') o.push('menu_hint');
      o.push('menu_undo', 'menu_resign', 'menu_volume', 'menu_brightness', 'menu_back');
      return o;
    }
    return [];
  }

  #enterMenu(kind, prefixVoice = [], commit = true) {
    const ui = this.db.ui;
    ui.state = 'menu';
    ui.menu = { kind, idx: 0 };
    const opts = this.#menuOptions(kind);
    const voice = [...prefixVoice];
    if (opts.length) voice.push(opts[0]);
    // MOCK CHOICE: value menus have no system voice for numbers (see PR discussion).
    return this.#resp({ commit, voice: sysList(voice) });
  }

  #onMenu(occ, events, input) {
    const ui = this.db.ui;
    const m = ui.menu;
    // Inside a running game the move-in-progress events must survive the menu.
    const commit = !this.#inGame();
    if (!input) return this.#resp({ commit });

    if (m.kind === 'volume' || m.kind === 'brightness') return this.#onValueMenu(input, commit);

    const opts = this.#menuOptions(m.kind);
    if (input.src === 'knob' && input.event === 'rotate') {
      m.idx = (((m.idx + input.delta) % opts.length) + opts.length) % opts.length;
      return this.#resp({ commit, voice: sysList([opts[m.idx]]) });
    }
    if (input.src === 'knob' && input.event === 'long') {
      if (m.kind === 'ingame') return this.#backToGame(occ, events);
      return this.#resp({ commit });
    }
    if (input.event === 'press') return this.#selectMenu(opts[m.idx], occ, events);
    return this.#resp({ commit });
  }

  #onValueMenu(input, commit) {
    const m = this.db.ui.menu;
    const st = this.db.settings;
    if (input.src === 'knob' && input.event === 'rotate') {
      if (m.kind === 'volume') st.volume = clamp(st.volume + input.delta, 0, 10);
      else st.brightness = clamp(st.brightness + 10 * input.delta, 0, 100);
      return this.#resp({ commit, settings: { ...st } });
    }
    if (input.event === 'press' || input.event === 'long') {
      return this.#enterMenu('ingame', [], false);
    }
    return this.#resp({ commit });
  }

  #selectMenu(key, occ, events) {
    const ui = this.db.ui;
    ui.draft = ui.draft || {};
    switch (key) {
      case 'menu_resume': return this.#resumeGame(occ);
      case 'menu_new_game': this.db.game = null; return this.#enterMenu('mode');
      case 'menu_mode_vs_ai': ui.draft = { mode: 'vs_ai' }; return this.#enterMenu('level');
      case 'menu_mode_two_player': ui.draft = { mode: 'two_player', level: 0, side: 'w' }; return this.#startNewGame(occ);
      case 'menu_mode_grandparent': ui.draft = { mode: 'grandparent', level: 0 }; return this.#enterMenu('side');
      case 'menu_level_easy': ui.draft.level = 0; return this.#enterMenu('side');
      case 'menu_level_normal': ui.draft.level = 1; return this.#enterMenu('side');
      case 'menu_level_hard': ui.draft.level = 2; return this.#enterMenu('side');
      case 'menu_side_white': ui.draft.side = 'w'; return this.#startNewGame(occ);
      case 'menu_side_black': ui.draft.side = 'b'; return this.#startNewGame(occ);
      case 'menu_hint': {
        const chess = this.#position();
        const mv = pickMove(chess, 2, this.rand);
        ui.hint = mv ? { from: mv.from, to: mv.to } : null;
        return this.#backToGame(occ, events);
      }
      case 'menu_undo': return this.#undo(occ);
      case 'menu_resign': return this.#gameOver('resigned', true);
      case 'menu_volume': ui.menu = { kind: 'volume', idx: 0 }; return this.#resp({ commit: false });
      case 'menu_brightness': ui.menu = { kind: 'brightness', idx: 0 }; return this.#resp({ commit: false });
      case 'menu_back': return this.#backToGame(occ, events);
      default: return this.#resp({ commit: true });
    }
  }

  #backToGame(occ, events) {
    this.db.ui.state = 'await_player';
    return this.#playerFrame(occ, events, { commit: false });
  }

  // ---------------------------------------------------------------- setup

  #startNewGame(occ) {
    const ui = this.db.ui;
    const d = ui.draft;
    this.db.gameCounter += 1;
    const day = new Date(this.now()).toISOString().slice(0, 10).replaceAll('-', '');
    this.db.game = {
      id: `g_${day}_${String(this.db.gameCounter).padStart(2, '0')}`,
      mode: d.mode, level: d.level ?? 0, side: d.side ?? 'w', moves: [], over: null,
    };
    ui.state = 'setup';
    ui.target = occToHex(START_OCC);
    ui.hint = null;
    ui.pendingAi = null;
    ui.setupReady = occ === START_OCC;
    return this.#resp({ commit: true, voice: sysList([ui.setupReady ? 'setup_ready' : 'setup_start']) });
  }

  #onSetup(occ, events, input) {
    const ui = this.db.ui;
    const ready = occ === START_OCC;
    const wasReady = ui.setupReady;
    ui.setupReady = ready;
    if (input && input.src === 'clock' && input.event === 'press') {
      if (!ready) return this.#resp({ commit: true, voice: sysList(['setup_start']) });
      ui.physBase = occToHex(occ);
      return this.#enterTurn(occ, [], true);
    }
    const voice = ready && !wasReady ? sysList(['setup_ready']) : undefined;
    return this.#resp({ commit: true, voice });
  }

  // ---------------------------------------------------------------- player turn

  #onAwaitPlayer(occ, events, input) {
    if (input && input.src === 'knob' && input.event === 'press') {
      this.db.ui.ret = 'await_player';
      return this.#enterMenu('ingame', [], false);
    }
    if (input && input.src === 'clock' && input.event === 'press') return this.#confirmMove(occ, events);
    return this.#playerFrame(occ, events, { commit: false });
  }

  #confirmMove(occ, events) {
    const ui = this.db.ui;
    const base = occFromHex(ui.physBase);
    const chess = this.#position();
    if (occ === base) {
      // Nothing moved (or lifted and put back): drop the noise.
      return this.#playerFrame(occ, [], { commit: true, voice: sysList(['not_finished']) });
    }

    const lastLift = (sq) => {
      for (let i = events.length - 1; i >= 0; i--) if (events[i].sq === sq && events[i].op === 'lift') return i;
      return -1;
    };
    const legal = chess.moves({ verbose: true }).filter((m) => !m.promotion || m.promotion === 'q');
    const matches = [];
    for (const m of legal) {
      chess.move(m);
      if (occFromChess(chess) === occ) matches.push(m);
      chess.undo();
    }
    if (matches.length === 0) {
      // Distinguish "piece still in hand" from "illegal move".
      const added = occToSquares(occ & ~base);
      const lastPlace = [...events].reverse().find((e) => e.op === 'place');
      const placedOnOccupied = lastPlace && occHas(base, lastPlace.sq) && occHas(occ, lastPlace.sq) && lastLift(lastPlace.sq) >= 0;
      if (added.length === 0 && !placedOnOccupied) {
        return this.#playerFrame(occ, events, { commit: false, voice: sysList(['not_finished']) });
      }
      const leds = [];
      for (const sq of occToSquares(base & ~occ)) leds.push({ sq, c: C.GREEN });
      for (const sq of added) leds.push({ sq, c: C.RED, fx: 'blink' });
      if (placedOnOccupied && !added.includes(lastPlace.sq)) leds.push({ sq: lastPlace.sq, c: C.RED, fx: 'blink' });
      return this.#resp({ commit: false, leds, voice: sysList(['illegal_move']) });
    }
    // Several legal moves can give the same occupancy (e.g. Qxd7 vs Qxe7): the destination
    // is the captured square that was lifted most recently.
    matches.sort((a, b) => lastLift(b.to) - lastLift(a.to));
    const mv = matches[0];
    chess.move(mv);
    this.db.game.moves.push(mv.from + mv.to + (mv.promotion || ''));
    ui.physBase = occToHex(occ);
    ui.hint = null;

    const voice = [];
    if (mv.promotion) voice.push('promote_queen');
    if (chess.isGameOver()) return this.#gameOverFromPosition(chess, true, voice);
    if (chess.inCheck()) voice.push('check');
    return this.#enterTurn(occ, voice, true);
  }

  /** After a confirmed physical position: AI's turn or the player's. */
  #enterTurn(occ, voice, commit, yourTurnCue = false) {
    const ui = this.db.ui;
    const chess = this.#position();
    if (chess.isGameOver()) return this.#gameOverFromPosition(chess, commit, voice);
    if (this.#aiColor() === chess.turn()) return this.#startAi(chess, voice, commit);
    ui.state = 'await_player';
    if (yourTurnCue) voice = [...voice, 'your_turn'];
    return this.#playerFrame(occ, [], { commit, voice: voice.length ? sysList(voice) : undefined });
  }

  /** await_player frame: hint + lifted piece (+ legal targets when hints are on). */
  #playerFrame(occ, events, extra) {
    const ui = this.db.ui;
    const leds = [];
    if (ui.hint) {
      leds.push({ sq: ui.hint.from, c: C.BLUE, fx: 'blink' }, { sq: ui.hint.to, c: C.BLUE, fx: 'blink' });
    }
    const base = occFromHex(ui.physBase);
    const lift = [...events].reverse().find((e) => e.op === 'lift' && occHas(base, e.sq) && !occHas(occ, e.sq));
    if (lift) {
      const chess = this.#position();
      const p = chess.get(lift.sq);
      if (p && p.color === chess.turn()) {
        put(leds, { sq: lift.sq, c: C.WHITE });
        if (this.#hintsOn(chess)) {
          for (const m of chess.moves({ square: lift.sq, verbose: true })) put(leds, { sq: m.to, c: C.GREEN });
        }
      }
    }
    return this.#resp({ leds, ...extra });
  }

  #hintsOn(chess) {
    const g = this.db.game;
    if (g.mode === 'two_player') return true;
    if (g.mode === 'grandparent') return chess.turn() === g.side;
    return false;
  }

  // ---------------------------------------------------------------- AI turn

  #startAi(chess, voice, commit) {
    const ui = this.db.ui;
    const mv = pickMove(chess, this.db.game.level, this.rand);
    const uci = mv.from + mv.to + (mv.promotion || '');
    if (this.config.aiThinkMs < this.config.thinkThresholdMs) return this.#showAiMove(uci, voice, commit);
    ui.state = 'opponent_thinking';
    ui.thinking = { readyAt: this.now() + this.config.aiThinkMs, uci };
    return this.#resp({
      commit, leds: [], anim: 'thinking', poll_ms: this.config.pollMs,
      voice: voice.length ? sysList(voice) : undefined,
    });
  }

  #onThinking(occ, events, input) {
    const ui = this.db.ui;
    if (!ui.thinking) return this.#enterTurn(occ, [], false);
    if (this.now() >= ui.thinking.readyAt) {
      const uci = ui.thinking.uci;
      ui.thinking = null;
      return this.#showAiMove(uci, [], false);
    }
    void input; // MOCK CHOICE: inputs are ignored while the engine thinks
    return this.#resp({ commit: false, leds: [], anim: 'thinking', poll_ms: this.config.pollMs });
  }

  #showAiMove(uci, voicePrefix, commit) {
    const ui = this.db.ui;
    const chess = this.#position();
    const mv = chess.move({ from: uci.slice(0, 2), to: uci.slice(2, 4), promotion: uci[4] });
    this.db.game.moves.push(uci);
    const touched = [mv.from, mv.to];
    if (mv.flags.includes('k')) touched.push(mv.color === 'w' ? 'h1' : 'h8', mv.color === 'w' ? 'f1' : 'f8');
    if (mv.flags.includes('q')) touched.push(mv.color === 'w' ? 'a1' : 'a8', mv.color === 'w' ? 'd1' : 'd8');
    if (mv.flags.includes('e')) touched.push(mv.to[0] + mv.from[1]);
    ui.pendingAi = {
      uci, from: mv.from, to: mv.to, touched,
      capture: mv.flags.includes('c'), // normal capture: the "to" square must be lifted and re-placed
      expected: occToHex(occFromChess(chess)),
    };
    ui.state = 'await_opponent_sync';

    const voice = sysList([...voicePrefix, 'opponent_moved']);
    if (mv.promotion) voice.push({ sys: 'promote_queen' });
    if (chess.inCheck() && !chess.isCheckmate()) voice.push({ sys: 'check' });
    const kind = mv.captured ? 'capture' : chess.inCheck() ? 'check' : 'normal';
    if (kind !== 'normal' || this.rand() < this.config.aiVoiceChance) {
      const lines = AI_LINES[kind];
      voice.push({ ai: this.#newVoice(lines[Math.floor(this.rand() * lines.length)]) });
    }
    return this.#resp({ commit, leds: this.#syncLeds(occFromHex(ui.physBase)), voice });
  }

  #newVoice(text) {
    this.db.voiceCounter += 1;
    const id = 'v_' + this.db.voiceCounter;
    this.db.voices[id] = { text, readyAt: this.now() + this.config.aiVoiceMs };
    return id;
  }

  #syncLeds(occ) {
    const ui = this.db.ui;
    const p = ui.pendingAi;
    const leds = [];
    if (ui.state === 'out_of_sync' || !p) {
      const target = occFromHex(p ? p.expected : ui.target);
      for (const sq of occToSquares(occ & ~target)) leds.push({ sq, c: C.RED, fx: 'blink' });
      for (const sq of occToSquares(target & ~occ)) leds.push({ sq, c: C.GREEN });
      return leds;
    }
    // Opponent move: from = solid amber, to = blinking amber, extra squares (castling rook,
    // en passant victim) amber/red.
    leds.push({ sq: p.from, c: C.AMBER }, { sq: p.to, c: C.AMBER, fx: 'blink' });
    for (const sq of p.touched.slice(2)) {
      const target = occFromHex(p.expected);
      put(leds, { sq, c: occHas(target, sq) ? C.AMBER : C.RED, fx: 'blink' });
    }
    return leds;
  }

  #onSync(occ, events, input) {
    const ui = this.db.ui;
    void input; // MOCK CHOICE: buttons do nothing until the board is in sync
    const p = ui.pendingAi;
    const target = occFromHex(p ? p.expected : ui.target);
    let matched = occ === target;
    if (matched && p && p.capture) {
      // occ alone cannot tell "AI piece lifted" from "AI piece placed on the captured
      // square" (both look the same), so require a lift and a later place on "to".
      let lifted = false; let replaced = false;
      for (const e of events) {
        if (e.sq !== p.to) continue;
        if (e.op === 'lift') { lifted = true; replaced = false; } else if (lifted) replaced = true;
      }
      matched = replaced;
    }
    if (matched) {
      ui.physBase = occToHex(occ);
      ui.pendingAi = null;
      const chess = this.#position();
      if (chess.isGameOver()) return this.#gameOverFromPosition(chess, true, []);
      const cue = this.config.yourTurnAfterSync || ui.state === 'out_of_sync';
      return this.#enterTurn(occ, [], true, cue);
    }
    if (ui.state === 'await_opponent_sync') {
      const base = occFromHex(ui.physBase);
      const changed = occToSquares(occ ^ base);
      if (!changed.every((sq) => p.touched.includes(sq))) {
        ui.state = 'out_of_sync';
        return this.#resp({ commit: false, leds: this.#syncLeds(occ), voice: sysList(['out_of_sync']) });
      }
    }
    return this.#resp({ commit: false, leds: this.#syncLeds(occ) });
  }

  // ---------------------------------------------------------------- resume / undo

  #resumeGame(occ) {
    const ui = this.db.ui;
    const target = occFromChess(this.#position());
    ui.pendingAi = null;
    ui.hint = null;
    if (occ === target) {
      ui.physBase = occToHex(occ);
      return this.#enterTurn(occ, [], true);
    }
    ui.state = 'out_of_sync';
    ui.target = occToHex(target);
    return this.#resp({ commit: true, leds: this.#syncLeds(occ), voice: sysList(['out_of_sync']) });
  }

  #undo(occ) {
    const ui = this.db.ui;
    const g = this.db.game;
    let n = 1;
    if (g.mode === 'vs_ai') {
      // Take back the AI reply and the player's move, so it is the player's turn again.
      const chess = this.#position();
      n = chess.turn() === g.side ? 2 : 1;
    }
    n = Math.min(n, g.moves.length);
    if (n === 0) return this.#backToGame(occ, []);
    g.moves.splice(g.moves.length - n, n);
    ui.pendingAi = null; ui.thinking = null; ui.hint = null;
    const target = occFromChess(this.#position());
    if (occ === target) {
      ui.physBase = occToHex(occ);
      return this.#enterTurn(occ, ['undo_done'], true);
    }
    ui.state = 'out_of_sync';
    ui.target = occToHex(target);
    return this.#resp({ commit: true, leds: this.#syncLeds(occ), voice: sysList(['undo_done']) });
  }

  // ---------------------------------------------------------------- game over

  #gameOverFromPosition(chess, commit, voicePrefix) {
    if (chess.isCheckmate()) {
      const loser = chess.turn();
      const g = this.db.game;
      const result = g.mode === 'vs_ai' ? (loser === g.side ? 'lose' : 'win') : 'win';
      return this.#gameOver(result, commit, voicePrefix);
    }
    return this.#gameOver('draw', commit, voicePrefix);
  }

  #gameOver(result, commit, voicePrefix = []) {
    const ui = this.db.ui;
    ui.state = 'game_over';
    ui.pendingAi = null; ui.thinking = null; ui.hint = null;
    this.db.game.over = result;
    const resp = this.#resp({ commit, voice: sysList([...voicePrefix, result]) });
    if (result === 'win') resp.anim = 'celebrate';
    return resp;
  }

  #onGameOver(occ, events, input) {
    if (input && input.event === 'press') {
      this.db.game = null;
      return this.#enterMenu('mode');
    }
    return this.#resp({ commit: true });
  }

  // ---------------------------------------------------------------- helpers

  #inGame() {
    return !!(this.db.game && !this.db.game.over && this.db.ui.menu?.kind !== 'resume');
  }

  #aiColor() {
    const g = this.db.game;
    if (!g || g.mode !== 'vs_ai') return null;
    return g.side === 'w' ? 'b' : 'w';
  }

  #position() {
    const chess = new Chess();
    for (const uci of this.db.game?.moves || []) {
      chess.move({ from: uci.slice(0, 2), to: uci.slice(2, 4), promotion: uci[4] });
    }
    return chess;
  }

  #gameJson() {
    const g = this.db.game;
    if (!g || g.over) return null;
    const chess = this.#position();
    return {
      id: g.id, fen: chess.fen(),
      side: g.mode === 'two_player' ? chess.turn() : g.side,
      mode: g.mode, level: g.level,
    };
  }

  #menuLeds() {
    const m = this.db.ui.menu;
    const leds = [];
    const files = 'abcdefgh';
    if (m.kind === 'volume' || m.kind === 'brightness') {
      const v = m.kind === 'volume' ? this.db.settings.volume / 10 : this.db.settings.brightness / 100;
      const lit = Math.round(v * 8);
      for (let i = 0; i < lit; i++) leds.push({ sq: files[i] + MENU_ROW, c: C.GREEN, fx: i === lit - 1 ? 'blink' : 'solid' });
      return leds;
    }
    const opts = this.#menuOptions(m.kind);
    opts.forEach((_, i) => {
      leds.push(i === m.idx ? { sq: files[i] + MENU_ROW, c: C.AMBER, fx: 'blink' } : { sq: files[i] + MENU_ROW, c: C.DIM });
    });
    return leds;
  }

  #setupLeds(occ) {
    const leds = [];
    if (occ === START_OCC) {
      for (const sq of occToSquares(START_OCC)) leds.push({ sq, c: C.GREEN });
      return leds;
    }
    for (const sq of occToSquares(START_OCC & ~occ)) leds.push({ sq, c: C.GREEN });
    for (const sq of occToSquares(occ & ~START_OCC)) leds.push({ sq, c: C.RED, fx: 'blink' });
    return leds;
  }

  #gameOverLeds() {
    const g = this.db.game;
    if (!g) return [];
    const chess = this.#position();
    const leds = [];
    for (const row of chess.board()) {
      for (const p of row) {
        if (!p || p.type !== 'k') continue;
        let c = C.AMBER;
        if (g.over === 'win' || g.over === 'lose' || g.over === 'resigned') {
          const loser = g.over === 'resigned' ? g.side : chess.turn();
          c = p.color === loser ? C.RED : C.GREEN;
        }
        leds.push({ sq: p.square, c, fx: 'blink' });
      }
    }
    return leds;
  }

  /** Build a full response. `leds` defaults to the frame of the current state. */
  #resp({ commit, leds, voice, anim, poll_ms, settings }) {
    const ui = this.db.ui;
    if (leds === undefined) {
      if (ui.state === 'menu') leds = this.#menuLeds();
      else if (ui.state === 'setup') leds = this.#setupLeds(this.#lastOcc ?? 0n);
      else if (ui.state === 'game_over') leds = this.#gameOverLeds();
      else leds = [];
    }
    const r = { state: ui.state, commit, leds };
    if (voice !== undefined) r.voice = voice;
    if (anim) r.anim = anim;
    if (poll_ms) r.poll_ms = poll_ms;
    r.game = this.#gameJson();
    if (settings) r.settings = settings;
    return r;
  }

  /** occ of the request being handled, for frames that depend on it (setup). */
  #lastOcc = null;
}

function sysList(keys) {
  return keys.map((k) => ({ sys: k }));
}

function put(leds, led) {
  const i = leds.findIndex((l) => l.sq === led.sq);
  if (i >= 0) leds[i] = led; else leds.push(led);
}

function clamp(v, lo, hi) { return Math.max(lo, Math.min(hi, v)); }
function clone(o) { return JSON.parse(JSON.stringify(o)); }
function ok(body) { return { status: 200, body }; }
function err(status, code, message) { return { status, body: { error: { code, message } } }; }

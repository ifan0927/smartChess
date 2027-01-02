// Simulated ESP32 firmware. Follows "Firmware behaviour rules" in docs/protocol/README.md §8:
// one request in flight, debounced squares, full occ + events since the last commit,
// knob deltas summed, timeouts, retry with backoff (same seq), offline after ~30 s.

import { START_OCC, occFromSquares, occToHex } from './occ.js';
import { ANIMS, CAPTURE, LIFT, PLACE, at } from './effects.js';

export const FW_VERSION = 'sim-0.1.0';
export const VOICE_PACK = 1;

const DEBOUNCE_MS = 80;
const TIMEOUT_MS = 10000;
const WAITING_EFFECT_MS = 500;
const OFFLINE_AFTER_MS = 30000;
const RECONNECT_MS = 15000; // no local engine here, so keep trying to get back online
const EVENT_BUFFER = 128;
/** Duration of the animations that play once, in ms. */
const ONE_SHOT = Object.fromEntries(Object.entries(ANIMS).filter(([, a]) => a.len < Infinity).map(([k, a]) => [k, a.len * 1000]));
const MAX_EFFECTS = 3; // at the same time
const BACKOFF = [1000, 2000, 4000, 8000];

const randomHex = (n) => Array.from(crypto.getRandomValues(new Uint8Array(n / 2)), (b) => b.toString(16).padStart(2, '0')).join('');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

export class Firmware {
  /**
   * @param {object} opts
   * @param {object} opts.transport   MockTransport | HttpTransport
   * @param {import('./sound.js').SoundPlayer} opts.sound
   * @param {(entry: object) => void} opts.log  one entry per request attempt
   * @param {() => void} opts.onChange
   */
  constructor({ transport, sound, log, onChange }) {
    this.transport = transport;
    this.sound = sound;
    this.log = log;
    this.onChange = onChange;
    this.sensed = new Set(); // debounced occupancy
    this.debounce = new Map(); // sq -> timer
    this.raw = new Set(); // raw sensor state
    this.powered = false;
    this.free = false; // free play; kept in flash, so that it also works without a network
    this.placeFx = 0; // index in PLACE
  }

  /** Physical sensor change (from the UI). */
  sensor(sq, present) {
    if (present) this.raw.add(sq); else this.raw.delete(sq);
    clearTimeout(this.debounce.get(sq));
    this.debounce.set(sq, setTimeout(() => {
      this.debounce.delete(sq);
      const now = this.raw.has(sq);
      if (now === this.sensed.has(sq)) return; // bounced back: no event
      if (now) this.sensed.add(sq); else this.sensed.delete(sq);
      if (!this.powered) return;
      const id = ++this.eventId;
      if (now) this.lifted.delete(sq); else this.lifted.set(sq, id);
      this.touchedAt = performance.now();
      this.sound.play(now ? 'place' : 'lift');
      this.#decorate(sq, now);
      this.onChange();
      this.events.push({ id, sq, op: now ? 'place' : 'lift', t: Math.round(performance.now() - this.t0) });
      if (this.events.length > EVENT_BUFFER) { this.events.shift(); this.overflow = true; }
      this.dirty = true;
      this.pump();
    }, DEBOUNCE_MS));
  }

  /** The light effect of a sensor change. Needs no answer from the backend. */
  #decorate(sq, placed) {
    if (this.freeAnim) this.freeAnim = null;
    if (!placed) {
      this.inHand.push(sq);
      this.#effect(LIFT, sq);
      return;
    }
    const others = this.inHand.filter((s) => s !== sq);
    const replaced = others.length < this.inHand.length; // this square was emptied first
    this.inHand = [];
    this.effects = this.effects.filter((e) => e.effect !== LIFT);
    if (this.free && this.occ === START_OCC) {
      this.freeAnim = { name: 'start', since: performance.now() };
      this.sound.play('game_start_family');
    } else if (!replaced) this.#effect(PLACE[this.free ? this.placeFx : 0], sq, others.at(-1));
    else if (others.length) {
      this.#effect(CAPTURE, sq, others.at(-1));
      if (this.free) this.sound.play('player_captures_family'); // else the backend says so after the press
    } // else: only straightened a piece
  }

  #effect(effect, sq, from) {
    const now = performance.now();
    this.effects = this.effects.filter((e) => now - e.since < e.effect.len * 1000);
    this.effects.push({ effect, since: now, c: { ...at(sq), from: from ? at(from) : undefined } });
    this.effects = this.effects.slice(-MAX_EFFECTS);
  }

  /** The buttons in free play. */
  #freeInput(src) {
    this.effects = []; this.freeAnim = null;
    if (src === 'clock') {
      this.freeAnim = { name: 'celebrate', since: performance.now() };
      this.sound.play('win_family');
    }
    if (src === 'choose') {
      this.placeFx = (this.placeFx + 1) % PLACE.length;
      this.#effect(PLACE[this.placeFx], 'e5', 'b2');
    }
    this.onChange();
  }

  /** Initial sensor state without events (pieces already on the board at power-on). */
  primeSensors(squares) {
    this.raw = new Set(squares);
    this.sensed = new Set(squares);
  }

  boot() {
    this.gen = (this.gen || 0) + 1; // invalidates callbacks of a previous boot
    this.powered = true;
    this.bootId = randomHex(8);
    this.seq = 0;
    this.t0 = performance.now();
    this.events = [];
    this.eventId = 0;
    this.inHand = []; // squares emptied since a piece was last put down
    this.effects = []; // running decoration: {effect, since, c}
    this.freeAnim = null; // {name, since}
    this.touchedAt = this.t0;
    this.animAt = this.ledsAt = this.trailAt = this.t0;
    this.lifted = new Map(); // sq -> id of a lift the backend has not answered yet (local light)
    this.overflow = false;
    this.inputs = [];
    this.inFlight = null; // {path, since, attempt}
    this.dirty = false;
    this.needHello = true;
    this.helloReason = 'boot'; // 'resync' once a /hello of this boot succeeded
    this.status = 'online'; // online | offline | halted
    this.effect = 'boot'; // local overlay: boot | waiting | connecting | offline | error | null
    this.frame = { state: null, leds: [], anim: null, trail: null, game: null };
    this.lastResponse = null;
    this.settings = { volume: 6, brightness: 40 };
    this.failingSince = null;
    this.wasOffline = false;
    clearTimeout(this.pollTimer);
    clearTimeout(this.reconnectTimer);
    this.pollTimer = null;
    this.animTimer = null;
    this.sound.stop();
    this.sound.play('boot');
    this.onChange();
    this.pump();
  }

  powerOff() {
    this.gen = (this.gen || 0) + 1;
    this.powered = false;
    clearTimeout(this.pollTimer);
    clearTimeout(this.reconnectTimer);
    this.sound.stop();
    this.effect = 'off';
    this.frame = { state: null, leds: [], anim: null, trail: null, game: null };
    this.onChange();
  }

  /** User input: {src, event, delta?}. Rotations queued behind a rotation are summed. */
  input(inp) {
    if (!this.powered) return;
    if (inp.src !== 'knob') this.sound.play('press');
    this.touchedAt = performance.now();
    if (this.free) this.#freeInput(inp.src);
    if (this.status !== 'online') return; // a stale press must not fire later
    const last = this.inputs[this.inputs.length - 1];
    if (inp.event === 'rotate' && last && last.event === 'rotate') {
      last.delta += inp.delta;
      if (last.delta === 0) this.inputs.pop();
    } else {
      this.inputs.push({ ...inp });
    }
    this.pump();
  }

  get occ() { return occFromSquares(this.sensed); }

  /** Try to send the next request; no-op while one is in flight. */
  pump() {
    if (!this.powered || this.inFlight || this.status !== 'online') return;
    if (this.needHello) {
      this.#send('/v1/hello', {
        proto: 1, fw: FW_VERSION, voice_pack: VOICE_PACK, boot_id: this.bootId, occ: occToHex(this.occ),
        reason: this.helloReason,
      }, []);
      return;
    }
    if (!this.inputs.length && !this.dirty) return;
    clearTimeout(this.pollTimer);
    this.pollTimer = null;
    const body = {
      boot_id: this.bootId,
      seq: ++this.seq,
      occ: occToHex(this.occ),
      events: this.events.map(({ sq, op, t }) => ({ sq, op, t })),
      input: this.inputs.shift() || null,
    };
    if (this.overflow) body.overflow = true;
    this.dirty = false;
    this.#send('/v1/report', body, this.events.map((e) => e.id));
  }

  /** Back online with a resync /hello: automatic while offline, or the button. */
  reconnect() {
    if (!this.powered || this.inFlight) return;
    clearTimeout(this.reconnectTimer);
    this.status = 'online';
    this.needHello = true;
    this.failingSince = null;
    this.effect = 'connecting';
    this.pump();
  }

  async #send(path, body, eventIds) {
    const gen = this.gen;
    const flight = { path, body, since: performance.now(), attempt: 0 };
    const known = this.eventId; // the newest event this request knows about
    this.inFlight = flight;
    this.onChange();
    for (;;) {
      flight.attempt++;
      const started = performance.now();
      const waitTimer = setTimeout(() => {
        if (gen === this.gen && this.effect !== 'connecting') { this.effect = 'waiting'; this.onChange(); }
      }, WAITING_EFFECT_MS);
      let res = null; let error = null;
      try {
        res = await this.transport.post(path, body, { timeoutMs: TIMEOUT_MS });
      } catch (e) {
        error = e.kind || 'network';
      }
      clearTimeout(waitTimer);
      if (gen !== this.gen) return; // rebooted meanwhile
      this.log({
        path, request: body, attempt: flight.attempt, ms: Math.round(performance.now() - started),
        status: res?.status ?? null, response: res?.body ?? null, error,
      });

      if (res && res.status === 200) {
        this.failingSince = null;
        if (this.wasOffline && !this.free) this.sound.play('online');
        this.wasOffline = false;
        this.effect = null;
        if (path === '/v1/hello') {
          this.needHello = false;
          this.helloReason = 'resync';
          if (this.events.length) this.dirty = true; // the backend may have missed them
        }
        for (const [sq, id] of this.lifted) if (id <= known) this.lifted.delete(sq);
        this.#apply(res.body, eventIds);
        break;
      }
      if (res && res.status >= 400 && res.status < 500) {
        this.failingSince = null;
        this.effect = null;
        const code = res.body?.error?.code;
        if (res.status === 401 || res.status === 426) {
          this.status = 'halted';
          this.effect = 'error';
          this.sound.play('need_adult');
        } else if (res.status === 409) {
          this.needHello = true; // stale_seq / need_hello -> resync
        }
        void code; // 400: log only, continue with the next change
        break;
      }
      // 5xx / timeout / network: retry the identical body.
      this.failingSince ??= started;
      if (this.wasOffline || performance.now() - this.failingSince >= OFFLINE_AFTER_MS) {
        this.status = 'offline';
        this.effect = 'offline';
        this.inputs = [];
        if (!this.wasOffline && !this.free) this.sound.play('offline_mode');
        this.wasOffline = true;
        this.reconnectTimer = setTimeout(() => { if (gen === this.gen) this.reconnect(); }, RECONNECT_MS);
        break;
      }
      this.effect = 'connecting';
      this.onChange();
      await sleep(BACKOFF[Math.min(flight.attempt - 1, BACKOFF.length - 1)]);
      if (gen !== this.gen) return;
    }
    this.inFlight = null;
    this.onChange();
    this.pump();
  }

  #apply(resp, eventIds) {
    this.lastResponse = resp;
    if (resp.commit) {
      const done = new Set(eventIds);
      this.events = this.events.filter((e) => !done.has(e.id));
      if (eventIds.length) this.overflow = false;
    }
    if (resp.game !== undefined) this.lastGame = resp.game; // kept for offline takeover
    if (resp.settings) {
      this.settings = { ...this.settings, ...resp.settings };
      this.sound.volume = this.settings.volume;
    }
    this.free = resp.state === 'free_play';
    // A one-shot animation or trail goes on while the lights below it stay the same.
    const old = this.frame;
    const same = JSON.stringify(old.leds) === JSON.stringify(resp.leds);
    const keepAnim = same && !resp.anim && ONE_SHOT[old.anim];
    const keepTrail = same && !resp.trail && old.trail?.times;
    this.frame = {
      state: resp.state, leds: resp.leds, game: resp.game ?? null,
      anim: keepAnim ? old.anim : resp.anim || null,
      anim_at: keepAnim ? old.anim_at : resp.anim_at || null,
      trail: keepTrail ? old.trail : resp.trail || null,
    };
    if (!same) this.ledsAt = this.touchedAt = performance.now(); // "glow" counts from here
    if (!keepAnim && (ONE_SHOT[resp.anim] || resp.anim !== old.anim)) this.animAt = performance.now(); // loops go on
    if (!keepTrail && JSON.stringify(old.trail) !== JSON.stringify(this.frame.trail)) this.trailAt = performance.now();
    if (resp.trail?.times) this.trailAt = performance.now();
    if (ONE_SHOT[resp.anim]) {
      const gen = this.gen;
      clearTimeout(this.animTimer);
      this.animTimer = setTimeout(() => {
        if (gen === this.gen && this.frame.anim === resp.anim) {
          this.frame.anim = null; this.ledsAt = performance.now(); this.trailAt = this.ledsAt; this.onChange();
        }
      }, ONE_SHOT[resp.anim]);
    }
    this.sound.apply(resp.voice);
    if (resp.poll_ms) {
      const gen = this.gen;
      this.pollTimer = setTimeout(() => {
        if (gen !== this.gen) return;
        this.dirty = true;
        this.pump();
      }, resp.poll_ms);
    }
    this.onChange();
  }
}

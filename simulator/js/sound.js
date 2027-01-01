// Sound output of the simulated board (protocol README §8.6, docs/protocol/sounds.md).
// apply() plays the `voice` list of a response: a list starts at once and replaces what is
// still waiting, while the sound that is playing rings out; absent/null changes nothing;
// [] stops everything. play() is for the sounds of the board itself, on top of that.

/** Parse the tables in sounds.md into {key: meaning}. */
export function parseSoundCatalog(md) {
  const out = {};
  for (const line of md.split('\n')) {
    const m = line.match(/^\|\s*`([a-z0-9_]+)(<who>)?`(?: … `[a-z]+_(\d)`)?\s*\|\s*([^|]+?)\s*\|/);
    if (!m) continue;
    const [, key, who, last, text] = m;
    if (who) for (const w of ['beginner', 'easy', 'strong', 'family']) out[key + w] = text;
    else if (last) for (let i = 1; i <= Number(last); i++) out[key.replace(/\d$/, i)] = text;
    else out[key] = text;
  }
  return out;
}

export class SoundPlayer {
  /**
   * @param {object} opts
   * @param {Record<string,string>} [opts.catalog]  key -> meaning, for the subtitle
   * @param {(key: string) => Promise<ArrayBuffer>} [opts.load]  without it nothing is heard
   * @param {() => void} [opts.onChange]
   */
  constructor({ catalog = {}, load, onChange }) {
    this.catalog = catalog;
    this.load = load;
    this.onChange = onChange || (() => {});
    this.volume = 6;
    this.on = true;
    this.gen = 0;
    this.current = null; // {key, text}
    this.history = []; // newest first: {at, key}
    this.buffers = new Map(); // key -> Promise<AudioBuffer>
    this.sources = new Set();
  }

  /** Browsers only allow sound after a click or key press: call this from one. */
  unlock() {
    if (!this.load || typeof AudioContext === 'undefined') return;
    this.ctx ??= new AudioContext();
    if (this.ctx.state === 'suspended') this.ctx.resume();
  }

  stop() {
    this.gen++;
    for (const s of this.sources) s.stop();
    this.sources.clear();
    this.current = null;
    this.onChange();
  }

  /** Apply the `voice` field of a response. */
  apply(list) {
    if (list === undefined || list === null) return;
    if (!list.length) { this.stop(); return; }
    this.#run(list.map((c) => c.sys), ++this.gen);
  }

  /** A sound of the board itself. */
  play(key) { this.#start(key); }

  async #run(keys, gen) {
    for (const key of keys) {
      this.current = { key, text: this.catalog[key] ?? '（不認得的音效，略過）' };
      this.onChange();
      await this.#start(key);
      if (gen !== this.gen) return;
    }
    this.current = null;
    this.onChange();
  }

  /** Resolves when the sound is over. */
  async #start(key) {
    this.history.unshift({ at: new Date(), key });
    this.history.length = Math.min(this.history.length, 30);
    this.onChange();
    const gen = this.gen;
    if (!this.ctx || this.ctx.state !== 'running' || !this.on || !this.volume) {
      await new Promise((r) => setTimeout(r, 1000)); // not heard: only keep the subtitle for a while
      return;
    }
    if (!this.buffers.has(key)) this.buffers.set(key, this.load(key).then((b) => this.ctx.decodeAudioData(b)));
    let buffer;
    try { buffer = await this.buffers.get(key); } catch { this.buffers.delete(key); return; }
    if (gen !== this.gen && !this.sources.size) return; // stopped or replaced while loading
    const source = new AudioBufferSourceNode(this.ctx, { buffer });
    source.connect(new GainNode(this.ctx, { gain: (this.volume / 10) ** 2 })).connect(this.ctx.destination);
    this.sources.add(source);
    await new Promise((r) => { source.onended = r; source.start(); });
    this.sources.delete(source);
  }
}

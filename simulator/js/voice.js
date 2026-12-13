// Voice output of the simulated board.
// Protocol rule: a response with `voice` present stops whatever is playing and plays the new
// list; absent/null leaves playback alone; [] stops playback.
// System clips are read from docs/protocol/system-voices.md and spoken with browser TTS
// (stand-in for the WAVs in flash). AI clips come from GET /v1/voice/{id}.

/** Parse the markdown table in system-voices.md into {key: text}. */
export function parseVoiceCatalog(md) {
  const out = {};
  for (const line of md.split('\n')) {
    const m = line.match(/^\|\s*`([a-z0-9_]+)`\s*\|\s*([^|]+?)\s*\|/);
    if (m) out[m[1]] = m[2];
  }
  return out;
}

export class VoicePlayer {
  /**
   * @param {object} opts
   * @param {Record<string,string>} opts.catalog
   * @param {(id: string, signal: AbortSignal) => Promise<{status:number, text?:string, blob?:Blob}>} opts.fetchAi
   * @param {() => void} opts.onChange
   */
  constructor({ catalog, fetchAi, onChange }) {
    this.catalog = catalog;
    this.fetchAi = fetchAi;
    this.onChange = onChange || (() => {});
    this.volume = 6;
    this.tts = true;
    this.gen = 0;
    this.current = null; // {label, text, kind}
    this.history = []; // newest first: {at, label, result}
    this.abort = null;
    this.audio = null;
  }

  stop() {
    this.gen++;
    if (this.current) this.#note(this.current.label, 'interrupted');
    this.current = null;
    this.abort?.abort();
    this.abort = null;
    if (typeof speechSynthesis !== 'undefined') speechSynthesis.cancel();
    if (this.audio) { this.audio.pause(); this.audio = null; }
    this.onChange();
  }

  /** Apply the `voice` field of a response. */
  apply(voice) {
    if (voice === undefined || voice === null) return;
    this.stop();
    if (voice.length) this.#run(voice, this.gen);
  }

  /** Local clip (e.g. offline_mode played by the firmware itself). */
  playLocal(key) {
    this.apply([{ sys: key }]);
  }

  async #run(list, gen) {
    const abort = new AbortController();
    this.abort = abort;
    // Prefetch AI clips right away so TTS generation overlaps the system clips.
    const pre = list.map((item) => (item.ai ? this.fetchAi(item.ai, abort.signal).catch((e) => ({ status: 0, error: e })) : null));
    for (let i = 0; i < list.length; i++) {
      if (gen !== this.gen) return;
      const item = list[i];
      if (item.sys) {
        const text = this.catalog[item.sys];
        const label = `sys:${item.sys}`;
        if (!text) { this.#note(label, 'skipped (unknown key)'); continue; }
        await this.#say({ label, text, kind: 'sys' }, gen);
      } else {
        const label = `ai:${item.ai}`;
        this.current = { label, text: '（AI 語音生成中…）', kind: 'ai-wait' };
        this.onChange();
        const res = await pre[i];
        if (gen !== this.gen) return;
        if (res.status !== 200) { this.current = null; this.#note(label, `skipped (${res.status || 'network'})`); continue; }
        await this.#say({ label, text: res.text ?? '（音檔）', kind: 'ai', blob: res.blob }, gen);
      }
    }
    if (gen === this.gen) { this.current = null; this.onChange(); }
  }

  async #say(clip, gen) {
    this.current = clip;
    this.onChange();
    if (clip.blob) await this.#playBlob(clip.blob);
    else await this.#speak(clip.text, clip.kind === 'ai');
    if (gen === this.gen) this.#note(clip.label, 'played');
  }

  #playBlob(blob) {
    return new Promise((resolve) => {
      const a = new Audio(URL.createObjectURL(blob));
      a.volume = this.volume / 10;
      a.onended = resolve; a.onerror = resolve; a.onpause = resolve;
      this.audio = a;
      a.play().catch(resolve);
    });
  }

  #speak(text, isAi) {
    const fallback = () => new Promise((r) => setTimeout(r, 400 + text.length * 170));
    if (!this.tts || typeof speechSynthesis === 'undefined' || this.volume === 0) return fallback();
    return new Promise((resolve) => {
      const u = new SpeechSynthesisUtterance(text);
      u.lang = 'zh-TW';
      const v = speechSynthesis.getVoices().find((x) => x.lang === 'zh-TW') || speechSynthesis.getVoices().find((x) => x.lang.startsWith('zh'));
      if (v) u.voice = v;
      u.volume = this.volume / 10;
      u.rate = 1.05;
      u.pitch = isAi ? 1.5 : 1.0; // make the AI character sound different
      u.onend = resolve; u.onerror = resolve;
      speechSynthesis.speak(u);
      // Some browsers never fire onend; don't hang the queue.
      setTimeout(resolve, 2000 + text.length * 400);
    });
  }

  #note(label, result) {
    this.history.unshift({ at: new Date(), label, result });
    this.history.length = Math.min(this.history.length, 30);
    this.onChange();
  }
}

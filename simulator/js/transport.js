// Transports used by the simulated firmware.
// Both resolve to {status, body} or throw {kind: 'timeout' | 'network'}.

export class TransportError extends Error {
  constructor(kind, message) { super(message || kind); this.kind = kind; }
}

const sleep = (ms, signal) => new Promise((resolve, reject) => {
  const t = setTimeout(resolve, ms);
  signal?.addEventListener('abort', () => { clearTimeout(t); reject(new TransportError('aborted')); }, { once: true });
});

/**
 * Fault injection shared by both transports. Faults are one-shot and apply to the next
 * /hello or /report:
 *   '500'      backend not called, returns 500
 *   'timeout'  backend not called, no answer until the board times out
 *   'lost'     backend IS called (state changes) but the response is lost -> board retries same seq
 *   'cold'     adds a 4 s cold start delay
 *   '401' / '426' / 'stale_seq'  canned error responses
 * `networkDown` fails everything until it is cleared.
 */
class FaultyTransport {
  constructor(latencyMs) {
    this.latencyMs = latencyMs;
    this.faults = [];
    this.networkDown = false;
  }

  /** @returns {Promise<{status: number, body: any}>} implemented by subclasses */
  async deliver(_path, _body, _timeoutMs) { throw new Error('not implemented'); }

  async post(path, body, { timeoutMs }) {
    const fault = this.faults.shift();
    if (this.networkDown) { await sleep(300); throw new TransportError('network', 'network down'); }
    const lat = this.latencyMs + (fault === 'cold' ? 4000 : 0);
    if (fault === 'timeout') { await sleep(timeoutMs); throw new TransportError('timeout'); }
    if (lat >= timeoutMs) { await sleep(timeoutMs); throw new TransportError('timeout'); }
    await sleep(lat / 2);
    if (fault === '500') { await sleep(lat / 2); return canned(500, 'internal'); }
    if (fault === '401') return canned(401, 'unauthorized');
    if (fault === '426') return canned(426, 'proto_unsupported');
    if (fault === 'stale_seq') return canned(409, 'stale_seq');
    const res = await this.deliver(path, body, timeoutMs - lat / 2);
    if (fault === 'lost') { await sleep(timeoutMs - lat / 2); throw new TransportError('timeout', 'response lost (injected)'); }
    await sleep(lat / 2);
    return res;
  }
}

const canned = (status, code) => ({ status, body: { error: { code, message: `injected ${code}` } } });

/** In-browser mock backend. */
export class MockTransport extends FaultyTransport {
  constructor(backend, { latencyMs = 120, onPersist } = {}) {
    super(latencyMs);
    this.backend = backend;
    this.onPersist = onPersist || (() => {});
  }

  async deliver(path, body) {
    // JSON round trip so the mock never shares objects with the board.
    const req = JSON.parse(JSON.stringify(body));
    const res = path === '/v1/hello' ? this.backend.hello(req) : this.backend.report(req);
    this.onPersist();
    return JSON.parse(JSON.stringify(res));
  }

  async voice(id, { signal, timeoutMs }) {
    if (this.networkDown) throw new TransportError('network');
    const r = this.backend.voice(id);
    await sleep(Math.min(r.waitMs || 0, timeoutMs) + this.latencyMs, signal);
    if ((r.waitMs || 0) > timeoutMs) throw new TransportError('timeout');
    return r; // mock: {status, text} instead of WAV
  }

  async debugGame() { return this.backend.debugGame(); }
}

/** The Go backend over HTTP(S). `latencyMs` is added on top of the real latency. */
export class HttpTransport extends FaultyTransport {
  constructor({ baseUrl, token, boardId, latencyMs = 0 }) {
    super(latencyMs);
    this.baseUrl = baseUrl.replace(/\/$/, '');
    this.headers = { Authorization: `Bearer ${token}`, 'X-Board-Id': boardId };
  }

  async deliver(path, body, timeoutMs) {
    let r; let text;
    try {
      r = await fetch(this.baseUrl + path, {
        method: 'POST',
        headers: { ...this.headers, 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
        signal: AbortSignal.timeout(timeoutMs),
      });
      text = await r.text();
    } catch (e) {
      throw new TransportError(e.name === 'TimeoutError' ? 'timeout' : 'network', e.message);
    }
    let json = null;
    try { json = JSON.parse(text); } catch { /* non-JSON body */ }
    return { status: r.status, body: json };
  }

  async voice(id, { signal, timeoutMs }) {
    if (this.networkDown) throw new TransportError('network');
    const s = AbortSignal.any([signal, AbortSignal.timeout(timeoutMs)]);
    const r = await fetch(`${this.baseUrl}/v1/voice/${encodeURIComponent(id)}`, { headers: this.headers, signal: s });
    if (r.status !== 200) return { status: r.status };
    return { status: 200, blob: await r.blob() };
  }

  /** Move list for the side panel. Not part of the board protocol: `-dev` backends only. */
  async debugGame() {
    if (this.networkDown || this.noDebug) return null;
    try {
      const r = await fetch(`${this.baseUrl}/v1/debug/game`, { headers: this.headers });
      if (r.status === 404) this.noDebug = true;
      return r.ok ? await r.json() : null;
    } catch { return null; }
  }
}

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
 * In-browser mock backend behind a fake network with fault injection.
 * Faults are one-shot and apply to the next /hello or /report:
 *   '500'      backend not called, returns 500
 *   'timeout'  backend not called, no answer until the board times out
 *   'lost'     backend IS called (state changes) but the response is lost -> board retries same seq
 *   'cold'     adds a 4 s cold start delay
 *   '401' / '426' / 'stale_seq'  canned error responses
 */
export class MockTransport {
  constructor(backend, { latencyMs = 120, onPersist } = {}) {
    this.backend = backend;
    this.latencyMs = latencyMs;
    this.faults = [];
    this.networkDown = false;
    this.onPersist = onPersist || (() => {});
  }

  async post(path, body, { timeoutMs }) {
    const fault = this.faults.shift();
    if (this.networkDown) { await sleep(300); throw new TransportError('network', 'network down'); }
    const lat = this.latencyMs + (fault === 'cold' ? 4000 : 0);
    if (fault === 'timeout') { await sleep(timeoutMs); throw new TransportError('timeout'); }
    if (lat >= timeoutMs) { await sleep(timeoutMs); throw new TransportError('timeout'); }
    await sleep(lat / 2);
    if (fault === '500') { await sleep(lat / 2); return { status: 500, body: { error: { code: 'internal', message: 'injected 500' } } }; }
    if (fault === '401') return { status: 401, body: { error: { code: 'unauthorized', message: 'injected 401' } } };
    if (fault === '426') return { status: 426, body: { error: { code: 'proto_unsupported', message: 'injected 426' } } };
    if (fault === 'stale_seq') return { status: 409, body: { error: { code: 'stale_seq', message: 'injected stale_seq' } } };
    // JSON round trip so the mock never shares objects with the board.
    const req = JSON.parse(JSON.stringify(body));
    const res = path === '/v1/hello' ? this.backend.hello(req) : this.backend.report(req);
    this.onPersist();
    if (fault === 'lost') { await sleep(timeoutMs - lat / 2); throw new TransportError('timeout', 'response lost (injected)'); }
    await sleep(lat / 2);
    return JSON.parse(JSON.stringify(res));
  }

  async voice(id, { signal, timeoutMs }) {
    if (this.networkDown) throw new TransportError('network');
    const r = this.backend.voice(id);
    await sleep(Math.min(r.waitMs || 0, timeoutMs) + this.latencyMs, signal);
    if ((r.waitMs || 0) > timeoutMs) throw new TransportError('timeout');
    return r; // mock: {status, text} instead of WAV
  }
}

/** Real backend over HTTPS (once the Go backend exists). */
export class HttpTransport {
  constructor({ baseUrl, token, boardId }) {
    this.baseUrl = baseUrl.replace(/\/$/, '');
    this.headers = { Authorization: `Bearer ${token}`, 'X-Board-Id': boardId };
  }

  async post(path, body, { timeoutMs }) {
    let r;
    try {
      r = await fetch(this.baseUrl + path, {
        method: 'POST',
        headers: { ...this.headers, 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
        signal: AbortSignal.timeout(timeoutMs),
      });
    } catch (e) {
      throw new TransportError(e.name === 'TimeoutError' ? 'timeout' : 'network', e.message);
    }
    let json = null;
    try { json = await r.json(); } catch { /* non-JSON body */ }
    return { status: r.status, body: json };
  }

  async voice(id, { signal, timeoutMs }) {
    const s = AbortSignal.any([signal, AbortSignal.timeout(timeoutMs)]);
    const r = await fetch(`${this.baseUrl}/v1/voice/${encodeURIComponent(id)}`, { headers: this.headers, signal: s });
    if (r.status !== 200) return { status: r.status };
    return { status: 200, blob: await r.blob() };
  }
}

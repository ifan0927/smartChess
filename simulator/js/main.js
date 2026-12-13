// UI wiring: physical world (pieces, hand, box) -> simulated firmware -> transport.
import { Firmware } from './firmware.js';
import { MockBackend, DEFAULT_CONFIG } from './mock/backend.js';
import { MockTransport, HttpTransport } from './transport.js';
import { VoicePlayer, parseVoiceCatalog } from './voice.js';
import { loadSchemas, schemaFor } from './schema.js';
import { SQUARES, FILES, startPieces } from './occ.js';

const $ = (id) => document.getElementById(id);
const GLYPH = { K: '♚', Q: '♛', R: '♜', B: '♝', N: '♞', P: '♟' };
const LS = { world: 'sc.world', db: 'sc.mockdb', cfg: 'sc.cfg', token: 'sc.token' };
const load = (k, d) => { try { return JSON.parse(localStorage.getItem(k)) ?? d; } catch { return d; } };
const save = (k, v) => localStorage.setItem(k, JSON.stringify(v));

// ------------------------------------------------------------------ config & world

const cfg = {
  backend: 'mock', url: 'http://localhost:8080', boardId: 'sim-' + Math.random().toString(16).slice(2, 6), tts: true,
  latencyMs: 120, ...DEFAULT_CONFIG, ...load(LS.cfg, {}),
};
const saveCfg = () => save(LS.cfg, cfg);
saveCfg();

function freshWorld() {
  return { pieces: startPieces(), hand: [], sel: -1, box: ['wQ', 'bQ'] };
}
let world = load(LS.world, null) || freshWorld();
const saveWorld = () => save(LS.world, world);

// ------------------------------------------------------------------ backend + firmware

const voiceCatalog = await fetch('../docs/protocol/system-voices.md').then((r) => r.text()).then(parseVoiceCatalog)
  .catch(() => ({}));
let schemas = null;
try {
  schemas = await loadSchemas(new URL('../docs/protocol/schema/', location.href));
  $('schemaStatus').textContent = '已載入 JSON Schema，每筆自動驗證';
} catch (e) {
  $('schemaStatus').textContent = '無法載入 schema（請從 repo 根目錄啟動 server）：' + e.message;
}

let backend = null;
let transport = null;
function makeTransport() {
  if (cfg.backend === 'http') {
    backend = null;
    transport = new HttpTransport({ baseUrl: cfg.url, token: localStorage.getItem(LS.token) || '', boardId: cfg.boardId });
    $('backendBadge').textContent = `真實後端 ${cfg.url} · ${cfg.boardId}`;
  } else {
    backend = new MockBackend({ db: load(LS.db, null), config: mockConfig() });
    transport = new MockTransport(backend, { latencyMs: cfg.latencyMs, onPersist: () => save(LS.db, backend.db) });
    $('backendBadge').textContent = `瀏覽器內 mock 後端 · ${cfg.boardId}`;
  }
}
function mockConfig() {
  return {
    aiThinkMs: cfg.aiThinkMs, aiVoiceMs: cfg.aiVoiceMs, aiVoiceChance: cfg.aiVoiceChance,
    aiVoiceFail: cfg.aiVoiceFail, yourTurnAfterSync: cfg.yourTurnAfterSync,
  };
}
makeTransport();

const voice = new VoicePlayer({
  catalog: voiceCatalog,
  fetchAi: (id, signal) => fw.fetchVoice(id, signal),
  onChange: () => renderVoice(),
});
voice.tts = cfg.tts;

const logEntries = [];
let logSeq = 0;
const fw = new Firmware({
  transport,
  voice,
  log: (e) => addLog(e),
  onChange: () => render(),
});

// ------------------------------------------------------------------ physical interaction

function clickSquare(sq) {
  if (world.pieces[sq]) {
    world.hand.push(world.pieces[sq]);
    world.sel = world.hand.length - 1;
    delete world.pieces[sq];
    fw.sensor(sq, false);
  } else if (world.hand.length) {
    const i = world.sel >= 0 && world.sel < world.hand.length ? world.sel : world.hand.length - 1;
    world.pieces[sq] = world.hand.splice(i, 1)[0];
    world.sel = world.hand.length - 1;
    fw.sensor(sq, true);
  } else {
    flash('手上沒有棋子：先點棋盤上的棋子或盒子裡的棋子');
    return;
  }
  saveWorld();
  render();
}

/** Move every piece so the board shows the standard start position (sensor events included). */
function setupAll() {
  const all = [...Object.values(world.pieces), ...world.hand, ...world.box];
  const want = startPieces();
  const pool = {};
  for (const p of all) pool[p] = (pool[p] || 0) + 1;
  const before = new Set(Object.keys(world.pieces));
  world.pieces = {};
  for (const [sq, p] of Object.entries(want)) { world.pieces[sq] = p; pool[p]--; }
  world.hand = []; world.sel = -1;
  world.box = Object.entries(pool).flatMap(([p, n]) => Array(Math.max(0, n)).fill(p));
  for (const sq of SQUARES) {
    const has = !!world.pieces[sq];
    if (has !== before.has(sq)) fw.sensor(sq, has);
  }
  saveWorld(); render();
}

function clearBoard() {
  for (const [sq, p] of Object.entries(world.pieces)) { world.box.push(p); fw.sensor(sq, false); }
  world.pieces = {};
  saveWorld(); render();
}

// Buttons with short press / long hold (0.7 s).
function holdButton(el, onPress, onLong) {
  let t = null; let long = false;
  const down = (e) => { e.preventDefault(); long = false; t = setTimeout(() => { long = true; onLong(); }, 700); };
  const up = () => { if (t === null) return; clearTimeout(t); t = null; if (!long) onPress(); };
  el.addEventListener('pointerdown', down);
  el.addEventListener('pointerup', up);
  el.addEventListener('pointerleave', () => { if (t !== null) { clearTimeout(t); t = null; } });
}
const clock = (event) => fw.input({ src: 'clock', event });
const knob = (event, delta) => fw.input(delta === undefined ? { src: 'knob', event } : { src: 'knob', event, delta });
holdButton($('clockBtn'), () => clock('press'), () => clock('long'));
holdButton($('knobPress'), () => knob('press'), () => knob('long'));
$('knobL').onclick = () => knob('rotate', -1);
$('knobR').onclick = () => knob('rotate', 1);
document.querySelector('.knob').addEventListener('wheel', (e) => { e.preventDefault(); knob('rotate', e.deltaY > 0 ? 1 : -1); }, { passive: false });
document.addEventListener('keydown', (e) => {
  if (['INPUT', 'SELECT', 'TEXTAREA'].includes(document.activeElement?.tagName)) return;
  if (e.key === 'ArrowLeft') knob('rotate', -1);
  else if (e.key === 'ArrowRight') knob('rotate', 1);
  else if (e.key === 'ArrowDown') knob('press');
  else if (e.key === 'Enter' || e.key === ' ') clock('press');
  else return;
  e.preventDefault();
});

$('btnHandToBox').onclick = () => { world.box.push(...world.hand); world.hand = []; world.sel = -1; saveWorld(); render(); };
$('btnSetupAll').onclick = setupAll;
$('btnClear').onclick = clearBoard;
$('btnReboot').onclick = () => { fw.primeSensors(Object.keys(world.pieces)); fw.boot(); };
$('btnPower').onclick = () => {
  if (fw.powered) { fw.powerOff(); $('btnPower').textContent = '開機'; } else { fw.primeSensors(Object.keys(world.pieces)); fw.boot(); $('btnPower').textContent = '關機'; }
};
$('btnReset').onclick = () => {
  if (!confirmReset()) return;
  for (const k of [LS.world, LS.db]) localStorage.removeItem(k);
  location.reload();
};
function confirmReset() {
  const b = $('btnReset');
  if (b.dataset.armed) return true;
  b.dataset.armed = '1'; b.textContent = '再按一次確認';
  setTimeout(() => { delete b.dataset.armed; b.textContent = '全部重設'; }, 3000);
  return false;
}

// Faults
document.querySelectorAll('[data-fault]').forEach((b) => {
  b.onclick = () => {
    if (!transport.faults) return flash('故障注入只在 mock 後端可用');
    transport.faults.push(b.dataset.fault);
    renderFaults();
  };
});
$('netDown').onchange = (e) => { if (transport.faults) transport.networkDown = e.target.checked; };
$('btnReconnect').onclick = () => fw.reconnect();

// Settings
const bind = (id, key, type = 'number') => {
  const el = $(id);
  if (type === 'checkbox') el.checked = !!cfg[key]; else el.value = cfg[key];
  el.onchange = () => {
    cfg[key] = type === 'checkbox' ? el.checked : type === 'number' ? Number(el.value) : el.value;
    saveCfg();
    if (backend) Object.assign(backend.config, mockConfig());
    if (transport.latencyMs !== undefined) transport.latencyMs = cfg.latencyMs;
    voice.tts = cfg.tts;
  };
};
bind('cfgLatency', 'latencyMs');
bind('cfgThink', 'aiThinkMs');
bind('cfgVoiceMs', 'aiVoiceMs');
bind('cfgVoiceChance', 'aiVoiceChance');
bind('cfgVoiceFail', 'aiVoiceFail', 'checkbox');
bind('cfgYourTurn', 'yourTurnAfterSync', 'checkbox');
bind('cfgTts', 'tts', 'checkbox');
bind('cfgBackend', 'backend', 'text');
bind('cfgUrl', 'url', 'text');
bind('cfgBoardId', 'boardId', 'text');
$('cfgToken').value = localStorage.getItem(LS.token) || '';
$('btnApplyTarget').onclick = () => {
  localStorage.setItem(LS.token, $('cfgToken').value);
  makeTransport();
  fw.transport = transport;
  fw.primeSensors(Object.keys(world.pieces));
  fw.boot();
};

// Log
$('btnLogClear').onclick = () => { logEntries.length = 0; renderLog(); };
$('btnLogDownload').onclick = () => {
  const blob = new Blob([JSON.stringify(logEntries, null, 2)], { type: 'application/json' });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = `smartchess-sim-log-${new Date().toISOString().replace(/[:.]/g, '-')}.json`;
  a.click();
};
$('hidePoll').onchange = () => renderLog();

function addLog(e) {
  const entry = { n: ++logSeq, at: new Date().toISOString(), ...e };
  if (schemas) {
    entry.requestErrors = schemas.validate(schemaFor(e.path, 'request'), e.request);
    if (e.status !== null && e.response) entry.responseErrors = schemas.validate(schemaFor(e.path, 'response', e.status), e.response);
  }
  logEntries.unshift(entry);
  if (logEntries.length > 500) logEntries.pop();
  renderLog();
}

// ------------------------------------------------------------------ rendering

const squareEls = {};
function buildBoard() {
  const board = $('board');
  for (let r = 8; r >= 1; r--) {
    for (let f = 0; f < 8; f++) {
      const sq = FILES[f] + r;
      const el = document.createElement('div');
      el.className = 'sq ' + ((f + r) % 2 === 0 ? 'light' : 'dark');
      el.innerHTML = `<div class="led"></div><span class="piece"></span>${r === 1 ? `<span class="coord f">${FILES[f]}</span>` : ''}${f === 0 ? `<span class="coord r">${r}</span>` : ''}`;
      el.title = sq;
      el.onclick = () => clickSquare(sq);
      board.appendChild(el);
      squareEls[sq] = el;
    }
  }
}
buildBoard();

let animTick = 0;
setInterval(() => { if (fw.frame.anim) { animTick++; renderLeds(); } }, 120);

/** LED colours for the current frame, or the firmware's built-in animation. */
function currentLeds() {
  const anim = fw.frame.anim;
  if (anim === 'thinking') {
    const ring = ['c3', 'd3', 'e3', 'f3', 'f4', 'f5', 'f6', 'e6', 'd6', 'c6', 'c5', 'c4'];
    const out = {};
    for (let k = 0; k < 3; k++) out[ring[(animTick + k) % ring.length]] = { c: '#3d7bff' };
    return out;
  }
  if (anim === 'celebrate') {
    const out = {};
    for (const sq of SQUARES) {
      const h = ((FILES.indexOf(sq[0]) + Number(sq[1])) * 30 + animTick * 25) % 360;
      out[sq] = { c: `hsl(${h} 100% 55%)` };
    }
    return out;
  }
  const out = {};
  for (const l of fw.frame.leds || []) out[l.sq] = l;
  return out;
}

function renderLeds() {
  const leds = currentLeds();
  const b = 0.3 + 0.7 * ((fw.settings?.brightness ?? 40) / 100);
  for (const sq of SQUARES) {
    const led = squareEls[sq].firstChild;
    const l = leds[sq];
    led.className = 'led' + (l ? ' on' : '') + (l?.fx === 'blink' ? ' blink' : '');
    if (l) { led.style.setProperty('--c', l.c); led.style.setProperty('--b', b); }
  }
}

function pieceSpan(code, i, sel) {
  return `<span class="${code[0]}${sel ? ' sel' : ''}" data-i="${i}">${GLYPH[code[1]]}</span>`;
}

function render() {
  for (const sq of SQUARES) {
    const p = world.pieces[sq];
    const el = squareEls[sq].querySelector('.piece');
    el.className = 'piece ' + (p ? p[0] : '');
    el.textContent = p ? GLYPH[p[1]] : '';
  }
  renderLeds();
  $('hand').innerHTML = world.hand.map((p, i) => pieceSpan(p, i, i === world.sel)).join('') || '<span class="muted" style="font-size:13px">（空）</span>';
  $('hand').querySelectorAll('span[data-i]').forEach((s) => { s.onclick = () => { world.sel = Number(s.dataset.i); render(); }; });
  $('box').innerHTML = world.box.map((p, i) => pieceSpan(p, i, false)).join('');
  $('box').querySelectorAll('span[data-i]').forEach((s) => {
    s.onclick = () => { world.hand.push(world.box.splice(Number(s.dataset.i), 1)[0]); world.sel = world.hand.length - 1; saveWorld(); render(); };
  });

  $('stState').textContent = fw.frame.state || '-';
  const conn = !fw.powered ? '關機' : fw.status === 'offline' ? '離線（模擬器沒有本機引擎）' : fw.status === 'halted' ? '停止（需要大人）'
    : fw.inFlight ? `請求中 ${fw.inFlight.path}${fw.inFlight.attempt > 1 ? ` 重試 #${fw.inFlight.attempt - 1}` : ''}` : '待命';
  $('stConn').textContent = conn;
  $('stSeq').textContent = fw.seq ?? '-';
  $('stEvents').textContent = fw.events ? `${fw.events.length}${fw.overflow ? ' (overflow)' : ''}` : '-';
  $('stInputs').textContent = fw.inputs?.length ? fw.inputs.map(fmtInput).join(', ') : '0';
  $('boardWrap').className = fw.effect ? 'fx-' + fw.effect : '';
  $('gameJson').textContent = JSON.stringify(fw.frame.game ?? fw.lastGame ?? null, null, 2);
  renderFaults();
}

function renderFaults() {
  $('faultQueue').textContent = transport.faults?.length ? transport.faults.join(', ') : '無';
}

function renderVoice() {
  const cur = voice.current;
  $('subtitle').className = cur?.kind?.startsWith('ai') ? 'ai' : '';
  $('subtitleLabel').textContent = cur ? cur.label : '';
  $('subtitleText').textContent = cur ? cur.text : '（安靜）';
  $('voiceHistory').innerHTML = voice.history.map((h) => `<li>${h.at.toLocaleTimeString()} ${h.label} — ${h.result}</li>`).join('');
}

function fmtInput(i) {
  if (!i) return '';
  return i.event === 'rotate' ? `knob ${i.delta > 0 ? '+' : ''}${i.delta}` : `${i.src}.${i.event}`;
}

function renderLog() {
  const hide = $('hidePoll').checked;
  const list = hide ? logEntries.filter((e) => !(e.path === '/v1/report' && !e.request.input && e.response?.poll_ms)) : logEntries;
  $('logCount').textContent = `(${logEntries.length})`;
  $('log').innerHTML = list.slice(0, 200).map((e) => {
    const req = e.request;
    const what = e.path === '/v1/hello' ? 'hello' : `report seq=${req.seq}${req.input ? ' ' + fmtInput(req.input) : ''} ev=${req.events.length}`;
    const res = e.status === null ? `<span class="sterr">✗ ${e.error}</span>`
      : `<span class="${e.status === 200 ? 'st200' : 'sterr'}">${e.status}</span>`
        + (e.status === 200 ? ` <span class="state">${e.response.state}</span>${e.response.commit ? ' commit' : ''}${e.response.voice ? ' 🔊' + e.response.voice.map((v) => v.sys || 'ai').join(',') : ''}`
          : ` ${e.response?.error?.code ?? ''}`);
    const errs = [...(e.requestErrors || []), ...(e.responseErrors || [])];
    const sch = !schemas ? '' : errs.length ? `<span class="bad">schema ✗ ${errs.length}</span>` : '<span class="okschema">✓</span>';
    return `<li data-n="${e.n}"><div class="sum"><span class="muted">#${e.n} ${e.at.slice(11, 19)}</span><span>→ ${what}${e.attempt > 1 ? ` (重試 ${e.attempt - 1})` : ''}</span><span>← ${res}</span><span class="muted">${e.ms}ms</span>${sch}</div>`
      + `<pre>${esc(JSON.stringify(req))}</pre><pre>${esc(JSON.stringify(e.response, null, 1))}</pre>${errs.length ? `<pre class="bad">${esc(errs.join('\n'))}</pre>` : ''}</li>`;
  }).join('');
  $('log').querySelectorAll('.sum').forEach((s) => { s.onclick = () => s.parentElement.classList.toggle('open'); });
}
const esc = (s) => s.replace(/[&<>]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' }[c]));

let flashTimer = null;
function flash(msg) {
  $('subtitleLabel').textContent = '提示';
  $('subtitleText').textContent = msg;
  clearTimeout(flashTimer);
  flashTimer = setTimeout(renderVoice, 2500);
}

// Power on: pieces already on the board at boot are not events.
fw.primeSensors(Object.keys(world.pieces));
fw.boot();
renderVoice();

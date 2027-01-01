// UI wiring: physical world (pieces, hand, box) -> simulated firmware -> transport.
import { Firmware } from './firmware.js';
import { MockBackend, DEFAULT_CONFIG } from './mock/backend.js';
import { MockTransport, HttpTransport } from './transport.js';
import { VoicePlayer, parseVoiceCatalog } from './voice.js';
import { loadSchemas, schemaFor } from './schema.js';
import { SQUARES, FILES, startPieces, turnSq } from './occ.js';

const $ = (id) => document.getElementById(id);
const GLYPH = { K: '♚', Q: '♛', R: '♜', B: '♝', N: '♞', P: '♟' };
const PIECE_NAMES = { w: '白方', b: '黑方' };
const LS = { world: 'sc.world', db: 'sc.mockdb', cfg: 'sc.cfg', token: 'sc.token' };
const load = (k, d) => { try { return JSON.parse(localStorage.getItem(k)) ?? d; } catch { return d; } };
const save = (k, v) => localStorage.setItem(k, JSON.stringify(v));

// ------------------------------------------------------------------ config & world

const newBoardId = () => 'sim-' + Math.random().toString(16).slice(2, 8);

// Served by `go run ./cmd/server -dev`: talk to that backend unless told otherwise.
const devBackend = await fetch('dev-backend.json').then((r) => (r.ok ? r.json() : null)).catch(() => null);
const cfg = {
  backend: devBackend ? 'http' : 'mock', url: devBackend ? location.origin : 'http://localhost:8080',
  boardId: newBoardId(), tts: true, latencyMs: devBackend ? 0 : 120, ...DEFAULT_CONFIG, ...load(LS.cfg, {}),
};
if (devBackend && localStorage.getItem(LS.token) === null) localStorage.setItem(LS.token, devBackend.token);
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
    transport = new HttpTransport({ baseUrl: cfg.url, token: localStorage.getItem(LS.token) || '', boardId: cfg.boardId, latencyMs: cfg.latencyMs });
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
    aiVoiceFail: cfg.aiVoiceFail,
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

const turnPieces = (pieces) => Object.fromEntries(Object.entries(pieces).map(([sq, p]) => [turnSq(sq), p]));

/** Put every piece on its start square (sensor events included), white or black in front. */
function setupAll(blackInFront = false) {
  const all = [...Object.values(world.pieces), ...world.hand, ...world.box];
  const want = blackInFront ? turnPieces(startPieces()) : startPieces();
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

/**
 * Put the real pieces where the backend's game has them: makes the opponent's move or
 * takes back a wrong move. The pieces are lifted
 * first and placed after the debounce time, like a careful player would.
 */
let arranging = false;
async function arrangeLikeGame() {
  if (arranging) return;
  if (fw.frame.state === 'setup') { setupAll(world.pieces.a1 === 'bR' || world.pieces.e1 === 'bK'); return; }
  const fen = fw.frame.game?.fen;
  if (!fen) { flash('目前沒有進行中的棋局'); return; }
  arranging = true;
  try {
    const want = fw.frame.game.flip ? turnPieces(piecesFromFen(fen)) : piecesFromFen(fen);
    const lit = new Set((fw.frame.leds || []).map((l) => l.sq));
    const change = SQUARES.filter((sq) => world.pieces[sq] !== want[sq] || (world.pieces[sq] && lit.has(sq)));
    const lifted = change.filter((sq) => world.pieces[sq]);
    const pool = [...world.hand, ...lifted.map((sq) => world.pieces[sq]), ...world.box];
    world.hand = []; world.sel = -1; world.box = pool;
    for (const sq of lifted) { delete world.pieces[sq]; fw.sensor(sq, false); }
    render();
    await new Promise((r) => setTimeout(r, 200));
    for (const sq of change) {
      if (!want[sq] || world.pieces[sq]) continue;
      const i = world.box.indexOf(want[sq]);
      if (i < 0) { flash(`盒子裡沒有 ${GLYPH[want[sq][1]]}`); continue; }
      world.pieces[sq] = world.box.splice(i, 1)[0];
      fw.sensor(sq, true);
    }
  } finally {
    arranging = false;
    saveWorld(); render();
  }
}

function piecesFromFen(fen) {
  const out = {};
  fen.split(' ')[0].split('/').forEach((row, i) => {
    let f = 0;
    for (const ch of row) {
      if (/\d/.test(ch)) { f += Number(ch); continue; }
      out[FILES[f] + (8 - i)] = (ch === ch.toUpperCase() ? 'w' : 'b') + ch.toUpperCase();
      f++;
    }
  });
  return out;
}

// Drag and drop: dropping on an occupied square captures (the victim goes to the hand).
let drag = null; // {sq, x, y, piece?, ghost?}
let suppressClick = false;
function dragStart(e, sq) {
  suppressClick = false;
  if (e.button === 0 && world.pieces[sq]) drag = { sq, x: e.clientX, y: e.clientY, id: e.pointerId };
}
document.addEventListener('pointermove', (e) => {
  if (!drag || e.pointerId !== drag.id) return;
  if (!drag.ghost) {
    if (Math.hypot(e.clientX - drag.x, e.clientY - drag.y) < 8 || !world.pieces[drag.sq]) return;
    drag.piece = world.pieces[drag.sq];
    clickSquare(drag.sq); // lift
    drag.ghost = document.createElement('span');
    drag.ghost.className = 'ghost piece ' + drag.piece[0];
    drag.ghost.textContent = GLYPH[drag.piece[1]];
    document.body.appendChild(drag.ghost);
  }
  drag.ghost.style.left = e.clientX + 'px';
  drag.ghost.style.top = e.clientY + 'px';
});
function dragEnd(e) {
  if (!drag || e.pointerId !== drag.id) return;
  const d = drag;
  drag = null;
  if (!d.ghost) return; // a plain click
  d.ghost.remove();
  suppressClick = true;
  setTimeout(() => { suppressClick = false; }, 50);
  const to = document.elementFromPoint(e.clientX, e.clientY)?.closest?.('.sq')?.title;
  if (e.type === 'pointercancel' || !to) return; // stays in the hand
  const drop = () => {
    const i = world.hand.lastIndexOf(d.piece);
    if (i < 0 || world.pieces[to]) return;
    world.sel = i;
    clickSquare(to);
  };
  if (world.pieces[to]) {
    clickSquare(to); // take the victim off first
    setTimeout(drop, 150); // longer than the debounce time, or the sensor misses it
  } else {
    drop();
  }
}
document.addEventListener('pointerup', dragEnd);
document.addEventListener('pointercancel', dragEnd);

function clearBoard() {
  for (const [sq, p] of Object.entries(world.pieces)) { world.box.push(p); fw.sensor(sq, false); }
  world.pieces = {};
  saveWorld(); render();
}

const LONG_MS = 1000; // protocol §4.2: held for 1 s = "long"

// Buttons with short press / long hold.
function holdButton(el, onPress, onLong) {
  let t = null; let long = false;
  const down = (e) => { e.preventDefault(); long = false; t = setTimeout(() => { long = true; onLong(); }, LONG_MS); };
  const up = () => { if (t === null) return; clearTimeout(t); t = null; if (!long) onPress(); };
  el.addEventListener('pointerdown', down);
  el.addEventListener('pointerup', up);
  el.addEventListener('pointerleave', () => { if (t !== null) { clearTimeout(t); t = null; } });
}
const clock = (event) => fw.input({ src: 'clock', event });
const choose = (event) => fw.input({ src: 'choose', event });
holdButton($('clockBtn'), () => clock('press'), () => clock('long'));
holdButton($('chooseBtn'), () => choose('press'), () => choose('long'));
let keyHold = null; // {timer} while Enter / space is down
document.addEventListener('keydown', (e) => {
  if (document.activeElement?.matches('input:not([type=checkbox]), select, textarea')) return;
  if (e.key.toLowerCase() === 'c' && !e.repeat && !e.ctrlKey && !e.metaKey) { choose('press'); return; }
  if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault();
    if (!e.repeat && !keyHold) {
      keyHold = { timer: setTimeout(() => { keyHold.timer = null; clock('long'); }, LONG_MS) };
    }
    return;
  }
});

document.addEventListener('keyup', (e) => {
  if ((e.key !== 'Enter' && e.key !== ' ') || !keyHold) return;
  e.preventDefault();
  if (keyHold.timer) { clearTimeout(keyHold.timer); clock('press'); }
  keyHold = null;
});
// Character cards: the phone page of the real backend, or the mock directly.
document.querySelectorAll('[data-card]').forEach((b) => {
  b.onclick = () => {
    const who = b.dataset.card;
    if (backend) {
      const applies = backend.useCard(who);
      save(LS.db, backend.db);
      flash(applies === 'now' ? '換對手了' : '下一盤換對手');
    } else if (cfg.boardId.startsWith('sim-')) {
      window.open(`${cfg.url.replace(/\/$/, '')}/c/dev.${who}.${cfg.boardId}`, '_blank', 'noopener,width=390,height=640');
    } else {
      flash('正式的棋盤要用自己的卡片網址');
    }
  };
});

$('btnHandToBox').onclick = () => { world.box.push(...world.hand); world.hand = []; world.sel = -1; saveWorld(); render(); };
$('btnSetupAll').onclick = () => setupAll();
$('btnSetupBlack').onclick = () => setupAll(true);
$('btnArrange').onclick = arrangeLikeGame;
$('btnClear').onclick = clearBoard;
$('btnReboot').onclick = () => { fw.primeSensors(Object.keys(world.pieces)); fw.boot(); };
$('btnPower').onclick = () => {
  if (fw.powered) { fw.powerOff(); $('btnPower').textContent = '開機'; } else { fw.primeSensors(Object.keys(world.pieces)); fw.boot(); $('btnPower').textContent = '關機'; }
};
$('btnReset').onclick = () => {
  if (!confirmReset()) return;
  for (const k of [LS.world, LS.db]) localStorage.removeItem(k);
  if (devBackend && cfg.boardId.startsWith('sim-')) { cfg.boardId = newBoardId(); saveCfg(); } // forget the game there too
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
    transport.faults.push(b.dataset.fault);
    renderFaults();
  };
});
$('netDown').onchange = (e) => { transport.networkDown = e.target.checked; };
$('btnReconnect').onclick = () => fw.reconnect();

// Settings
const bind = (id, key, type = 'number') => {
  const el = $(id);
  if (type === 'checkbox') el.checked = !!cfg[key]; else el.value = cfg[key];
  el.onchange = () => {
    cfg[key] = type === 'checkbox' ? el.checked : type === 'number' ? Number(el.value) : el.value;
    saveCfg();
    if (backend) Object.assign(backend.config, mockConfig());
    transport.latencyMs = cfg.latencyMs;
    voice.tts = cfg.tts;
  };
};
bind('cfgLatency', 'latencyMs');
bind('cfgThink', 'aiThinkMs');
bind('cfgVoiceMs', 'aiVoiceMs');
bind('cfgVoiceChance', 'aiVoiceChance');
bind('cfgVoiceFail', 'aiVoiceFail', 'checkbox');
bind('cfgTts', 'tts', 'checkbox');
bind('cfgBackend', 'backend', 'text');
bind('cfgUrl', 'url', 'text');
bind('cfgBoardId', 'boardId', 'text');
$('cfgToken').value = localStorage.getItem(LS.token) || '';
$('btnApplyTarget').onclick = () => {
  localStorage.setItem(LS.token, $('cfgToken').value);
  makeTransport();
  transport.networkDown = $('netDown').checked;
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
  noteVoice(e);
  if (e.status === 200) refreshGame();
}

// ------------------------------------------------------------------ side panel: what is going on

let complaint = false; // the last move was not accepted
let gameInfo = null; // {game, fen, san}
function noteVoice(e) {
  if (e.status !== 200) return;
  const said = (e.response.voice || []).map((v) => v.sys);
  if (e.response.commit || said.length) complaint = said.includes('illegal_move');
}

let refreshing = false; let refreshAgain = false;
async function refreshGame() {
  if (refreshing) { refreshAgain = true; return; }
  refreshing = true;
  do {
    refreshAgain = false;
    gameInfo = await transport.debugGame();
  } while (refreshAgain);
  refreshing = false;
  renderGame();
}

const MODES = { vs_ai: '跟電腦下', two_player: '跟家人下' };
const LEVELS = ['簡單', '厲害', '新手'];
const REASONS = {
  checkmate: '將死', stalemate: '逼和', insufficient_material: '子力不足', threefold_repetition: '同一局面出現三次',
  fifty_moves: '五十步沒有吃子或動兵',
};

function guidance() {
  if (!fw.powered) return '棋盤關機中。';
  if (fw.status === 'offline') return '連不上後端，每 15 秒會自動再試一次。';
  if (fw.status === 'halted') return '後端拒絕連線（token 或協定版本不對）。';
  const g = fw.frame.game;
  const turn = g ? PIECE_NAMES[g.fen.split(' ')[1]] : '';
  switch (fw.frame.state) {
    case 'setup': return '擺棋：綠燈要放棋子，紅燈要拿走。'
      + (gameInfo?.game?.moves?.length && !gameInfo.game.result ? '想接著下剛才那盤：按一下白鍵，燈會改成那盤的位置。' : '');
    case 'choose_side': return '白光要亮在白棋上：不對就按黑鍵換邊，對了按白鍵開始。想下黑棋就把黑棋擺在前面。';
    case 'await_player': {
      const first = g && g.fen.startsWith('rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w');
      return `${complaint ? voiceCatalog.illegal_move + ' ' : ''}輪到${turn}：走完白光亮了，按白鍵。`
        + (first ? '想換邊：按黑鍵。' : '按黑鍵再看一次電腦剛剛那步。想收回上一步：把棋子放回原位。');
    }
    case 'opponent_thinking': return '電腦思考中…';
    case 'await_opponent_sync': return '幫電腦走棋：閃紅燈的棋子先拿走，再把藍燈的棋子移到閃爍的格子，不用按鍵。想收回自己剛才那步，把它放回原位就好。';
    case 'out_of_sync': return '有棋子跑掉了：綠燈要放棋子，紅燈要拿走。擺好還沒過就按白鍵。';
    case 'game_over': return '這盤結束了。把棋子擺回開局的位置就是新的一盤。';
    default: return '連線中…';
  }
}

function renderGame() {
  const el = $('gameInfo');
  const g = gameInfo?.game;
  if (!g) { el.innerHTML = '<span class="muted">還沒有棋局</span>'; $('moves').innerHTML = ''; return; }
  const mode = MODES[g.mode] + (g.mode === 'vs_ai' ? `（${LEVELS[g.level]}，你下${g.side === 'w' ? '白' : '黑'}棋）` : '');
  let status = `輪到${PIECE_NAMES[gameInfo.fen.split(' ')[1]]}`;
  if (g.result) {
    const why = REASONS[g.reason] || '';
    status = g.loser ? `${PIECE_NAMES[g.loser === 'w' ? 'b' : 'w']}獲勝（${why}）` : g.result === 'draw' ? `和棋（${why}）` : '結束';
  }
  el.textContent = `${mode} · ${status}`;
  const san = gameInfo.san || [];
  $('moves').innerHTML = san.map((m, i) => (i % 2 ? '' : `<span class="no">${i / 2 + 1}.</span>`) + `<span>${esc(m)}</span>`).join(' ');
  $('moves').scrollTop = $('moves').scrollHeight;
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
      el.onclick = () => { if (!suppressClick) clickSquare(sq); };
      el.addEventListener('pointerdown', (e) => dragStart(e, sq));
      board.appendChild(el);
      squareEls[sq] = el;
    }
  }
}
buildBoard();

setInterval(() => renderLeds(), 50);

const RING = ['c3', 'd3', 'e3', 'f3', 'f4', 'f5', 'f6', 'e6', 'd6', 'c6', 'c5', 'c4'];
const TRAIL_MS = 1500; // the light runs for 1 s, then rests
const GLOW_MS = 1200;
const GLOW_EVERY_MS = 20000;

/** LEDs right now as {square: [color, level 0-1]}: what the firmware does with a frame. */
function currentLeds() {
  const { anim, trail, leds } = fw.frame;
  const now = performance.now();
  const out = {};
  const t = now - (fw.animAt || 0);
  if (anim === 'thinking') {
    for (let k = 0; k < 4; k++) out[RING[(Math.floor(now / 90) + 12 - k) % 12]] = ['#0080FF', 1 - k * 0.24];
  } else if (anim === 'ready') { // the squares with pieces flash three times
    if (Math.floor(t / 280) % 2 === 0) for (const sq of fw.sensed) out[sq] = ['#FFFFFF', 1];
  } else if (anim === 'start') { // a green wave away from the player
    for (const sq of SQUARES) { const d = t / 130 - Number(sq[1]) + 1; if (d > 0 && d < 4) out[sq] = ['#00FF00', 1 - d / 4]; }
  } else if (anim === 'celebrate') {
    for (const sq of SQUARES) out[sq] = [`hsl(${((FILES.indexOf(sq[0]) + Number(sq[1])) * 24 + t / 5) % 360} 100% 55%)`, 1];
  }
  if (anim) return out;

  const age = now - (fw.ledsAt || 0);
  for (const l of leds || []) {
    let level = 1;
    if (l.fx === 'blink') level = Math.floor(age / 400) % 2 ? 0 : 1;
    if (l.fx === 'breathe') level = 0.75 + 0.25 * Math.cos(age / 260);
    if (l.fx === 'glow') level = age % GLOW_EVERY_MS < GLOW_MS ? 0.75 * Math.sin((Math.PI * (age % GLOW_EVERY_MS)) / GLOW_MS) : 0;
    if (level > 0.02) out[l.sq] = [l.c, level];
  }
  // Just lifted, no answer yet: the firmware lights the square itself (protocol §8).
  for (const sq of fw.lifted?.keys() || []) {
    const l = (leds || []).find((x) => x.sq === sq);
    if (!l || l.fx === 'glow') out[sq] = ['#664C00', 1];
  }
  const run = now - (fw.trailAt || 0);
  if (trail && (!trail.times || run < trail.times * TRAIL_MS)) {
    const head = ((run % TRAIL_MS) / 1000) * trail.path.length;
    if (run % TRAIL_MS < 1000) trail.path.forEach((sq, i) => { const d = head - i; if (d > 0) out[sq] = [trail.c, d < 1.5 ? 1 : 0.35]; });
  }
  return out;
}

const shownLeds = {};
function renderLeds() {
  const leds = currentLeds();
  const b = 0.3 + 0.7 * ((fw.settings?.brightness ?? 40) / 100);
  for (const sq of SQUARES) {
    const [c, level] = leds[sq] || ['', 0];
    const key = `${c} ${(level * b).toFixed(2)}`;
    if (shownLeds[sq] === key) continue;
    shownLeds[sq] = key;
    const led = squareEls[sq].firstChild;
    led.className = 'led' + (c ? ' on' : '');
    led.style.setProperty('--c', c || 'transparent');
    led.style.opacity = level * b;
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

  $('guidance').textContent = guidance();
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

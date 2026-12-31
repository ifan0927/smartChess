// Square and occupancy helpers shared by the simulated firmware and the mock backend.
// Protocol: a1 = bit 0, b1 = bit 1, ... h1 = bit 7, a2 = bit 8, ... h8 = bit 63.

export const FILES = 'abcdefgh';

export const SQUARES = [];
for (let r = 1; r <= 8; r++) for (const f of FILES) SQUARES.push(f + r);

export function sqIndex(sq) {
  return (Number(sq[1]) - 1) * 8 + FILES.indexOf(sq[0]);
}

export function sqName(i) {
  return FILES[i % 8] + (Math.floor(i / 8) + 1);
}

/** Set of occupied square names -> uint64 bitmap (BigInt). */
export function occFromSquares(squares) {
  let v = 0n;
  for (const sq of squares) v |= 1n << BigInt(sqIndex(sq));
  return v;
}

export function occToSquares(occ) {
  const out = [];
  for (let i = 0; i < 64; i++) if ((occ >> BigInt(i)) & 1n) out.push(sqName(i));
  return out;
}

export function occHas(occ, sq) {
  return ((occ >> BigInt(sqIndex(sq))) & 1n) === 1n;
}

/** BigInt -> protocol string "0x" + 16 lowercase hex digits. */
export function occToHex(occ) {
  return '0x' + occ.toString(16).padStart(16, '0');
}

export function occFromHex(s) {
  return BigInt(s);
}

export function popcount(occ) {
  let n = 0;
  while (occ) { n += Number(occ & 1n); occ >>= 1n; }
  return n;
}

/** Occupancy of a chess.js position. */
export function occFromChess(chess) {
  const sq = [];
  for (const row of chess.board()) for (const p of row) if (p) sq.push(p.square);
  return occFromSquares(sq);
}

/** The square after turning the board by 180 degrees: a1 <-> h8. */
export const turnSq = (sq) => FILES[7 - FILES.indexOf(sq[0])] + (9 - Number(sq[1]));

/** Squares from one to the other, both included; only the two ends for a knight. */
export function squarePath(from, to) {
  const [x, y, X, Y] = [FILES.indexOf(from[0]), Number(from[1]), FILES.indexOf(to[0]), Number(to[1])];
  const n = Math.max(Math.abs(X - x), Math.abs(Y - y));
  if (X !== x && Y !== y && Math.abs(X - x) !== Math.abs(Y - y)) return [from, to];
  return Array.from({ length: n + 1 }, (_, i) => FILES[x + ((X - x) / n) * i] + (y + ((Y - y) / n) * i));
}

export const START_OCC = 0xffff00000000ffffn;

/** Standard start position as {square: pieceCode}, pieceCode like "wK", "bp". */
export function startPieces() {
  const back = 'RNBQKBNR';
  const out = {};
  for (let i = 0; i < 8; i++) {
    out[FILES[i] + '1'] = 'w' + back[i];
    out[FILES[i] + '2'] = 'wP';
    out[FILES[i] + '7'] = 'bP';
    out[FILES[i] + '8'] = 'b' + back[i];
  }
  return out;
}

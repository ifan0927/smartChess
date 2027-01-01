// Tiny stand-in for the real opponent (Stockfish / Maia in the backend).
// Level 0 = random, 1 = greedy one ply, 2 = two-ply minimax on material.
// Only meant to make the simulator playable, not to be good.

const VALUE = { p: 1, n: 3, b: 3, r: 5, q: 9, k: 0 };

function material(chess, color) {
  let score = 0;
  for (const row of chess.board()) {
    for (const p of row) if (p) score += (p.color === color ? 1 : -1) * VALUE[p.type];
  }
  return score;
}

function evaluate(chess, color) {
  if (chess.isCheckmate()) return chess.turn() === color ? -1000 : 1000;
  if (chess.isDraw()) return 0;
  return material(chess, color) + (chess.inCheck() ? (chess.turn() === color ? -0.3 : 0.3) : 0);
}

/** Returns a chess.js verbose move for the side to move. */
export function pickMove(chess, level, rand = Math.random) {
  const moves = chess.moves({ verbose: true });
  if (moves.length === 0) return null;
  const me = chess.turn();
  if (level <= 0 || level === 2) return moves[Math.floor(rand() * moves.length)];

  let best = [];
  let bestScore = -Infinity;
  for (const m of moves) {
    chess.move(m);
    let score;
    if (level === 1) {
      score = evaluate(chess, me);
    } else {
      // Opponent replies with their best material move.
      const replies = chess.moves({ verbose: true });
      score = replies.length === 0 ? evaluate(chess, me) : Infinity;
      for (const r of replies) {
        chess.move(r);
        score = Math.min(score, evaluate(chess, me));
        chess.undo();
      }
    }
    chess.undo();
    if (score > bestScore) { bestScore = score; best = [m]; }
    else if (score === bestScore) best.push(m);
  }
  return best[Math.floor(rand() * best.length)];
}

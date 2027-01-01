package engine

import (
	"context"
	"errors"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/notnil/chess"
)

// Builtin is a small alpha-beta engine without dependencies. It keeps the backend
// playable without Stockfish and takes over when Stockfish fails.
type Builtin struct{}

type builtinStep struct {
	depth int     // full-width plies
	noise float64 // standard deviation of the score noise in centipawns: more = weaker
}

// builtinLadder is not calibrated: this engine is only for development and emergencies.
var builtinLadder = []builtinStep{
	{1, 400}, {1, 300}, {1, 220}, {1, 170}, {1, 120}, // beginner
	{1, 80}, {2, 80}, {2, 60}, {2, 40}, // easy
	{3, 30}, {3, 15}, {4, 10}, {4, 5}, // strong
	{4, 0},
}

// builtinLimit is a soft time limit; the best move of the last finished depth is used.
const builtinLimit = 2 * time.Second

const (
	mateScore = 100000
	infinity  = 1000000
)

var errNoMoves = errors.New("engine: no legal moves")

// NextMove implements Opponent.
func (Builtin) NextMove(ctx context.Context, pos Position, strength Strength) (string, error) {
	p := &chess.Position{}
	if err := p.UnmarshalText([]byte(pos.FEN)); err != nil {
		return "", err
	}
	moves := p.ValidMoves()
	if len(moves) == 0 {
		return "", errNoMoves
	}
	ctx, cancel := context.WithTimeout(ctx, builtinLimit)
	defer cancel()

	rand.Shuffle(len(moves), func(i, j int) { moves[i], moves[j] = moves[j], moves[i] })
	lvl := step(builtinLadder, strength)
	noise := make(map[*chess.Move]int, len(moves))
	for _, m := range moves {
		noise[m] = int(rand.NormFloat64() * lvl.noise)
	}
	best := moves[0]
	s := &search{ctx: ctx}
	for depth := 1; depth <= lvl.depth; depth++ {
		scores := make(map[*chess.Move]int, len(moves))
		bestScore := -infinity
		var bestHere *chess.Move
		for _, m := range moves {
			// The window is widened by the noise so that noisy scores stay comparable.
			alpha := bestScore - noise[m]
			score := -s.negamax(p.Update(m), depth-1, 1, -infinity, -alpha) + noise[m]
			if s.stopped {
				break
			}
			scores[m] = score
			if score > bestScore {
				bestScore, bestHere = score, m
			}
		}
		if s.stopped {
			break
		}
		best = bestHere
		sort.SliceStable(moves, func(i, j int) bool { return scores[moves[i]] > scores[moves[j]] })
	}
	return best.String(), nil
}

type search struct {
	ctx     context.Context
	nodes   int
	stopped bool
}

func (s *search) stop() bool {
	s.nodes++
	if s.nodes%256 == 0 && s.ctx.Err() != nil {
		s.stopped = true
	}
	return s.stopped
}

func (s *search) negamax(p *chess.Position, depth, ply, alpha, beta int) int {
	if s.stop() {
		return 0
	}
	moves := p.ValidMoves()
	if len(moves) == 0 {
		if p.Status() == chess.Checkmate {
			return ply - mateScore // prefer the shortest mate
		}
		return 0
	}
	if depth <= 0 {
		return s.quiesce(p, moves, alpha, beta)
	}
	orderMoves(p, moves)
	best := -infinity
	for _, m := range moves {
		score := -s.negamax(p.Update(m), depth-1, ply+1, -beta, -alpha)
		if s.stopped {
			return 0
		}
		best = max(best, score)
		alpha = max(alpha, score)
		if alpha >= beta {
			break
		}
	}
	return best
}

// quiesce only follows captures and promotions, so exchanges are not cut in the middle.
func (s *search) quiesce(p *chess.Position, moves []*chess.Move, alpha, beta int) int {
	best := evaluate(p)
	if best >= beta {
		return best
	}
	alpha = max(alpha, best)
	loud := moves[:0]
	for _, m := range moves {
		if m.HasTag(chess.Capture) || m.Promo() == chess.Queen {
			loud = append(loud, m)
		}
	}
	orderMoves(p, loud)
	for _, m := range loud {
		if s.stop() {
			return 0
		}
		next := p.Update(m)
		score := -s.quiesce(next, next.ValidMoves(), -beta, -alpha)
		if s.stopped {
			return 0
		}
		best = max(best, score)
		alpha = max(alpha, score)
		if alpha >= beta {
			break
		}
	}
	return best
}

var value = map[chess.PieceType]int{
	chess.Pawn: 100, chess.Knight: 320, chess.Bishop: 330, chess.Rook: 500, chess.Queen: 900,
}

func orderMoves(p *chess.Position, moves []*chess.Move) {
	gain := func(m *chess.Move) int {
		g := value[m.Promo()]
		if m.HasTag(chess.Capture) {
			g += 10*value[p.Board().Piece(m.S2()).Type()] - value[p.Board().Piece(m.S1()).Type()] + 1000
		}
		return g
	}
	sort.SliceStable(moves, func(i, j int) bool { return gain(moves[i]) > gain(moves[j]) })
}

// evaluate scores the position in centipawns for the side to move: material plus
// simple placement bonuses.
func evaluate(p *chess.Position) int {
	b := p.Board()
	score := 0
	for sq := chess.A1; sq <= chess.H8; sq++ {
		pc := b.Piece(sq)
		if pc == chess.NoPiece {
			continue
		}
		file, rank := int(sq)%8, int(sq)/8
		if pc.Color() == chess.Black {
			rank = 7 - rank
		}
		centre := 6 - abs(2*file-7)/2 - abs(2*rank-7)/2 // 0 (corner) ... 6 (centre)
		v := value[pc.Type()]
		switch pc.Type() {
		case chess.Pawn:
			v += 4*rank + 2*centre
			if rank >= 5 {
				v += 20 * (rank - 4)
			}
		case chess.Knight:
			v += 8 * centre
		case chess.Bishop:
			v += 5 * centre
		case chess.Rook:
			if rank == 6 {
				v += 20
			}
		case chess.Queen:
			v += 2 * centre
		case chess.King:
			v -= 6 * centre
		}
		if pc.Color() == p.Turn() {
			score += v
		} else {
			score -= v
		}
	}
	return score
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// BuiltinSet returns the opponents that need no other program.
func BuiltinSet() Set { return Set{Play: Builtin{}, Hint: Builtin{}} }

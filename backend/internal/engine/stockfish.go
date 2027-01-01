package engine

import (
	"context"
	"fmt"
)

// Stockfish plays with limited skill. Even its lowest level is too strong for a beginner
// (docs/opponents.md), so the steps below it all play the same.
type Stockfish struct{ UCI *UCI }

// stockfishLadder is {Skill Level, depth, milliseconds}; depth 0 means no limit.
var stockfishLadder = [][3]int{
	{0, 1, 100}, {0, 1, 100}, {0, 1, 100}, {0, 1, 100}, {0, 1, 100}, // beginner
	{0, 1, 100}, {0, 1, 100}, {0, 1, 100}, {0, 1, 100}, // easy
	{3, 3, 100}, {6, 5, 100}, {9, 8, 300}, {12, 0, 300}, // strong
	{20, 0, 300},
}

// NewStockfish returns the engine at path. It is started with the first move.
func NewStockfish(path string) Stockfish {
	return Stockfish{&UCI{Path: path, Init: []string{"setoption name Threads value 1", "setoption name Hash value 16"}}}
}

// NextMove implements Opponent.
func (e Stockfish) NextMove(ctx context.Context, p Position, s Strength) (string, error) {
	l := step(stockfishLadder, s)
	goCmd := fmt.Sprintf("go movetime %d", l[2])
	if l[1] > 0 {
		goCmd += fmt.Sprintf(" depth %d", l[1])
	}
	return e.UCI.run(ctx, p, []string{fmt.Sprintf("setoption name Skill Level value %d", l[0])}, goCmd)
}

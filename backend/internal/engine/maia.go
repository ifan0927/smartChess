package engine

import (
	"context"
	"fmt"
	"path/filepath"
)

// Maia predicts what a human of a given rating would play and picks one of these moves by
// chance. So it varies and makes human mistakes, which a weakened Stockfish does not.
// See docs/opponents.md for the program, its license and the measurements.
type Maia struct{ UCI *UCI }

// maiaLadder is {rating, temperature}. Maia knows no players below 600. A temperature above
// 1 makes the less likely moves more likely, which continues the ladder downwards.
var maiaLadder = []struct {
	elo  int
	temp float64
}{
	{600, 3}, {600, 2}, {600, 1.6}, {600, 1.3}, {600, 1}, // beginner
	{700, 1}, {800, 1}, {900, 1}, {1000, 1}, // easy
	{1200, 1}, {1400, 1}, {1600, 1}, {1900, 1}, // strong
	{2600, 0},
}

// NewMaia returns the engine in dir, an unpacked release of maia3-uci.
func NewMaia(dir string) (Maia, error) {
	lib, _ := filepath.Glob(filepath.Join(dir, "libonnxruntime.*"))
	if len(lib) != 1 {
		return Maia{}, fmt.Errorf("maia: %d files match libonnxruntime.* in %s, want 1", len(lib), dir)
	}
	return Maia{&UCI{
		Path: filepath.Join(dir, "maia3-uci"),
		Args: []string{"--model", filepath.Join(dir, "maia3-23m.onnx")},
		Init: []string{"setoption name HumanTiming value false"}, // see Delayed
		Env:  []string{"ORT_DYLIB_PATH=" + lib[0]},
	}}, nil
}

// NextMove implements Opponent.
func (e Maia) NextMove(ctx context.Context, p Position, s Strength) (string, error) {
	l := step(maiaLadder, s)
	return e.UCI.run(ctx, p, []string{
		fmt.Sprintf("setoption name Elo value %d", l.elo),
		fmt.Sprintf("setoption name Temperature value %g", l.temp),
	}, "go movetime 100") // one pass through the network, whatever the time
}

package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/notnil/chess"
)

const mateInOne = "6k1/5ppp/8/8/8/8/5PPP/R5K1 w - - 0 1"

func requireLegal(t *testing.T, fen, uci string) {
	t.Helper()
	p := &chess.Position{}
	if err := p.UnmarshalText([]byte(fen)); err != nil {
		t.Fatal(err)
	}
	for _, m := range p.ValidMoves() {
		if m.String() == uci {
			return
		}
	}
	t.Fatalf("%q is not legal in %s", uci, fen)
}

func checkEngine(t *testing.T, o Opponent) {
	t.Helper()
	fens := []string{
		chess.StartingPosition().String(),
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R b KQkq - 0 1",
		"8/P6k/8/8/8/8/7K/8 w - - 0 1",
	}
	for _, s := range []Strength{0, MinStrength, Easy.At(3), Strong.At(1), MaxStrength, Best} {
		for _, fen := range fens {
			mv, err := o.NextMove(context.Background(), Position{FEN: fen}, s)
			if err != nil {
				t.Fatal(err)
			}
			requireLegal(t, fen, mv)
		}
	}
}

func checkMate(t *testing.T, o Opponent) {
	t.Helper()
	if mv, _ := o.NextMove(context.Background(), Position{FEN: mateInOne}, Best); mv != "a1a8" {
		t.Errorf("missed the mate in one: %s", mv)
	}
}

// checkRestart expects that a crashed process is replaced on the next move.
func checkRestart(t *testing.T, o Opponent, u *UCI) {
	t.Helper()
	_ = u.cmd.Process.Kill()
	for range 2 { // the first one may still fail
		if mv, err := o.NextMove(context.Background(), Position{FEN: mateInOne}, MinStrength); err == nil {
			requireLegal(t, mateInOne, mv)
		}
	}
	if u.cmd == nil {
		t.Error("engine was not restarted")
	}
}

func TestBuiltin(t *testing.T) {
	checkEngine(t, Builtin{})
	checkMate(t, Builtin{})
}

func TestBuiltinTakesHangingQueen(t *testing.T) {
	fen := "rnb1kbnr/pppp1ppp/8/4p3/4P2q/5N2/PPPP1PPP/RNBQKB1R w KQkq - 0 3"
	if mv, _ := (Builtin{}).NextMove(context.Background(), Position{FEN: fen}, Best); mv != "f3h4" {
		t.Errorf("got %s, want f3h4", mv)
	}
}

func TestStockfish(t *testing.T) {
	path, err := exec.LookPath("stockfish")
	if err != nil {
		t.Skip("stockfish is not installed")
	}
	o := NewStockfish(path)
	defer o.UCI.Close()
	checkEngine(t, o)
	checkMate(t, o)
	checkRestart(t, o, o.UCI)
}

func TestMaia(t *testing.T) {
	dir := os.Getenv("MAIA_DIR")
	if dir == "" {
		t.Skip("MAIA_DIR is not set")
	}
	o, err := NewMaia(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer o.UCI.Close()
	checkEngine(t, o)
	checkRestart(t, o, o.UCI)
	p := Position{FEN: "-", Moves: []string{"e2e4", "e7e5"}}
	seen := map[string]bool{}
	for range 8 {
		mv, err := o.NextMove(context.Background(), p, MinStrength)
		if err != nil {
			t.Fatal(err)
		}
		seen[mv] = true
	}
	if len(seen) < 2 {
		t.Error("always the same move:", seen)
	}
}

func TestLadders(t *testing.T) {
	if n := int(Best); len(maiaLadder) != n || len(stockfishLadder) != n || len(builtinLadder) != n {
		t.Error("a ladder does not have one entry per strength")
	}
}

func TestSteps(t *testing.T) {
	if Beginner.At(1) != MinStrength || Strong.At(Steps) != MaxStrength ||
		Beginner.At(Steps) != Easy.At(1) || Easy.At(Steps) != Strong.At(1) {
		t.Error("the characters do not share the ladder")
	}
	for v, want := range map[string]int{"": 2, "1": 1, "5": 5} {
		if n, err := ParseStep(v, 2); err != nil || n != want {
			t.Errorf("%q: %v %v", v, n, err)
		}
	}
	for _, v := range []string{"0", "6", "-1", "x", "2.5"} {
		if _, err := ParseStep(v, 2); err == nil {
			t.Errorf("%q was accepted", v)
		}
	}
}

func TestPositionCmd(t *testing.T) {
	for want, p := range map[string]Position{
		"position fen x":                    {FEN: "x"},
		"position startpos":                 {FEN: "x", Moves: []string{}},
		"position startpos moves e2e4 e7e5": {FEN: "x", Moves: []string{"e2e4", "e7e5"}},
	} {
		if got := positionCmd(p); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestEnginesDoNotSeeSecrets(t *testing.T) {
	t.Setenv("BOARD_TOKENS", "secret")
	t.Setenv("CARDS", "secret")
	for _, kv := range engineEnv() {
		if strings.Contains(kv, "secret") {
			t.Error(kv)
		}
	}
}

type fake struct {
	move  string
	err   error
	delay time.Duration
}

func (f fake) NextMove(context.Context, Position, Strength) (string, error) {
	time.Sleep(f.delay)
	return f.move, f.err
}

func TestFallback(t *testing.T) {
	mv, err := WithFallback{fake{err: errors.New("boom")}, fake{move: "e2e4"}}.NextMove(context.Background(), Position{}, MinStrength)
	if mv != "e2e4" || err != nil {
		t.Fatal(mv, err)
	}
}

func TestDelayed(t *testing.T) {
	start := time.Now()
	o := Delayed{Opponent: fake{move: "e2e4"}, Min: 20 * time.Millisecond, Max: 30 * time.Millisecond}
	if mv, err := o.NextMove(context.Background(), Position{}, MinStrength); mv != "e2e4" || err != nil {
		t.Fatal(mv, err)
	}
	if d := time.Since(start); d < o.Min {
		t.Error("too fast:", d)
	}
}

func TestThinkerPollsUntilReady(t *testing.T) {
	th := &Thinker{Wait: 10 * time.Millisecond}
	th.Set.Play = fake{move: "e2e4", delay: 60 * time.Millisecond}
	if _, ready, _ := th.Move(context.Background(), "k", Position{}, MinStrength); ready {
		t.Fatal("ready too early")
	}
	for range 50 {
		if mv, ready, err := th.Move(context.Background(), "k", Position{}, MinStrength); ready {
			if mv != "e2e4" || err != nil {
				t.Fatal(mv, err)
			}
			if len(th.jobs) != 0 {
				t.Error("finished job was kept")
			}
			return
		}
	}
	t.Fatal("never ready")
}

// gate blocks every search until it is opened.
type gate struct{ started, open chan struct{} }

func (g gate) NextMove(context.Context, Position, Strength) (string, error) {
	g.started <- struct{}{}
	<-g.open
	return "e2e4", nil
}

func TestThinkerLimitsSearches(t *testing.T) {
	g := gate{started: make(chan struct{}, 10), open: make(chan struct{})}
	th := &Thinker{Wait: 10 * time.Millisecond, Max: 2}
	th.Set.Play = g
	ask := func(key string) bool {
		t.Helper()
		_, ready, err := th.Move(context.Background(), key, Position{}, MinStrength)
		if err != nil {
			t.Fatal(err)
		}
		return ready
	}
	for range 3 { // polling joins the running searches
		for _, k := range []string{"a", "b", "c", "d"} {
			if ask(k) {
				t.Fatal(k, "ready too early")
			}
		}
	}
	if n := len(g.started); n != 2 {
		t.Fatalf("%d searches at the same time, want 2", n)
	}
	close(g.open)
	deadline := time.Now().Add(5 * time.Second)
	for _, k := range []string{"c", "a", "d", "b"} {
		for !ask(k) {
			if time.Now().After(deadline) {
				t.Fatal(k, "never ready")
			}
		}
	}
}

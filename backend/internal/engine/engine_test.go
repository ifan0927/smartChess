package engine

import (
	"context"
	"errors"
	"os/exec"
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

func checkSet(t *testing.T, s Set) {
	t.Helper()
	fens := []string{
		chess.StartingPosition().String(),
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R b KQkq - 0 1",
		"8/P6k/8/8/8/8/7K/8 w - - 0 1",
	}
	for _, o := range append(s.Levels[:], s.Hint) {
		for _, fen := range fens {
			mv, err := o.NextMove(context.Background(), fen)
			if err != nil {
				t.Fatal(err)
			}
			requireLegal(t, fen, mv)
		}
	}
	for _, o := range []Opponent{s.Levels[Strong], s.Hint} {
		if mv, _ := o.NextMove(context.Background(), mateInOne); mv != "a1a8" {
			t.Errorf("missed the mate in one: %s", mv)
		}
	}
}

func TestBuiltin(t *testing.T) { checkSet(t, BuiltinSet()) }

func TestBuiltinTakesHangingQueen(t *testing.T) {
	fen := "rnb1kbnr/pppp1ppp/8/4p3/4P2q/5N2/PPPP1PPP/RNBQKB1R w KQkq - 0 3"
	if mv, _ := BuiltinSet().Levels[Strong].NextMove(context.Background(), fen); mv != "f3h4" {
		t.Errorf("got %s, want f3h4", mv)
	}
}

func TestStockfish(t *testing.T) {
	path, err := exec.LookPath("stockfish")
	if err != nil {
		t.Skip("stockfish is not installed")
	}
	u := &UCI{Path: path}
	defer u.Close()
	checkSet(t, StockfishSet(u))

	// A crashed process is replaced on the next move.
	_ = u.cmd.Process.Kill()
	o := StockfishSet(u).Levels[Easy]
	for range 2 {
		mv, err := o.NextMove(context.Background(), mateInOne)
		if err != nil {
			t.Fatal(err)
		}
		requireLegal(t, mateInOne, mv)
	}
	if u.cmd == nil {
		t.Error("engine was not restarted")
	}
}

type fake struct {
	move  string
	err   error
	delay time.Duration
}

func (f fake) NextMove(context.Context, string) (string, error) {
	time.Sleep(f.delay)
	return f.move, f.err
}

func TestFallback(t *testing.T) {
	mv, err := WithFallback{fake{err: errors.New("boom")}, fake{move: "e2e4"}}.NextMove(context.Background(), "")
	if mv != "e2e4" || err != nil {
		t.Fatal(mv, err)
	}
}

func TestThinkerPollsUntilReady(t *testing.T) {
	th := &Thinker{Wait: 10 * time.Millisecond}
	th.Set.Levels[Easy] = fake{move: "e2e4", delay: 60 * time.Millisecond}
	if _, ready, _ := th.Move(context.Background(), "k", "", Easy); ready {
		t.Fatal("ready too early")
	}
	for range 50 {
		if mv, ready, err := th.Move(context.Background(), "k", "", Easy); ready {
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

func (g gate) NextMove(context.Context, string) (string, error) {
	g.started <- struct{}{}
	<-g.open
	return "e2e4", nil
}

func TestThinkerLimitsSearches(t *testing.T) {
	g := gate{started: make(chan struct{}, 10), open: make(chan struct{})}
	th := &Thinker{Wait: 10 * time.Millisecond, Max: 2}
	th.Set.Levels[Easy] = g
	ask := func(key string) bool {
		t.Helper()
		_, ready, err := th.Move(context.Background(), key, "", Easy)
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

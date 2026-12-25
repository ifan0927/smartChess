package rules

import (
	"strings"
	"testing"

	"github.com/notnil/chess"
)

func perft(p *chess.Position, depth int) int {
	ms := Legal(p)
	if depth == 1 {
		return len(ms)
	}
	n := 0
	for _, m := range ms {
		n += perft(p.Update(m.m), depth-1)
	}
	return n
}

// Known node counts: they cover castling, en passant, promotion, pins and checks.
func TestPerft(t *testing.T) {
	for _, c := range []struct {
		fen   string
		depth int
		want  int
	}{
		{"rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1", 3, 8902},
		{"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1", 3, 97862},
		{"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1", 4, 43238},
		{"r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1", 3, 9467},
		{"rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8", 3, 62379},
	} {
		p := &chess.Position{}
		if err := p.UnmarshalText([]byte(c.fen)); err != nil {
			t.Fatal(err)
		}
		if got := perft(p, c.depth); got != c.want {
			t.Errorf("perft(%s, %d) = %d, want %d", c.fen, c.depth, got, c.want)
		}
	}
}

func TestEnd(t *testing.T) {
	for _, c := range []struct{ name, moves, want string }{
		{"running", "e2e4 e7e5", ""},
		{"fool's mate", "f2f3 e7e5 g2g4 d8h4", Checkmate},
		{"stalemate", "e2e3 a7a5 d1h5 a8a6 h5a5 h7h5 h2h4 a6h6 a5c7 f7f6 c7d7 e8f7 d7b7 d8d3 b7b8 d3h7 b8c8 f7g6 c8e6", Stalemate},
		{"repetition", "g1f3 g8f6 f3g1 f6g8 g1f3 g8f6 f3g1 f6g8", Repetition},
		{"repetition after a double pawn push", "e2e4 e7e5 g1f3 g8f6 f3g1 f6g8 g1f3 g8f6 f3g1 f6g8", Repetition},
		{"twofold only", "g1f3 g8f6 f3g1 f6g8", ""},
	} {
		l, err := Replay(strings.Fields(c.moves))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := l.End(); got != c.want {
			t.Errorf("%s: End() = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestInsufficient(t *testing.T) {
	for fen, want := range map[string]bool{
		"8/8/4k3/8/8/4K3/8/8 w - - 0 1":     true,
		"8/8/4k3/8/8/4KN2/8/8 w - - 0 1":    true,
		"8/8/4k3/8/8/3BKN2/8/8 w - - 0 1":   false,
		"8/8/4k1b1/8/8/4KB2/8/8 w - - 0 1":  true,
		"8/8/4k1b1/8/8/4K1B1/8/8 w - - 0 1": false,
		"8/8/4k3/8/8/4KP2/8/8 w - - 0 1":    false,
		"8/8/4k3/8/8/3NKN2/8/8 w - - 0 1":   false,
	} {
		p := &chess.Position{}
		if err := p.UnmarshalText([]byte(fen)); err != nil {
			t.Fatal(err)
		}
		if got := insufficient(p); got != want {
			t.Errorf("%s: %v, want %v", fen, got, want)
		}
	}
}

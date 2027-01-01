package httpapi

import (
	"errors"
	"maps"
	"math/rand/v2"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/notnil/chess"

	"github.com/ifan0927/smartchess/backend/internal/engine"
	"github.com/ifan0927/smartchess/backend/internal/game"
	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

const (
	ledWhite = "#FFFFFF"
	ledGlow  = "#FFBE00 glow"
	ledBlue  = "#0080FF"
	ledGreen = "#00FF00"
	ledRed   = "#FF0000 blink"
)

func TestWholeGameAgainstAI(t *testing.T) {
	b := newBoard(t)
	rook := b.pieces[sq("a1")]
	delete(b.pieces, sq("a1"))
	b.pieces[sq("a4")] = rook
	b.hello(protocol.ReasonBoot)
	b.want("setup")
	if b.led("a1") != ledGreen || b.led("a4") != ledRed || len(b.last.LEDs) != 2 {
		t.Errorf("setup LEDs %v", b.last.LEDs)
	}
	b.press()
	b.want("setup")
	b.place("a1", b.lift("a4"))
	b.report(nil)
	b.want("choose_side", "choose_side")
	if b.last.Anim != "ready" {
		t.Errorf("%s", b.raw)
	}
	b.begin("white")
	if g := b.last.Game; g.Level != 0 || g.Side != "w" || g.Mode != "vs_ai" || g.Flip {
		t.Errorf("%s", b.raw)
	}
	b.want("await_player")
	if len(b.last.LEDs) != 16 || b.led("a1") != ledGlow || b.led("h2") != ledGlow || b.last.Anim != "" {
		t.Errorf("%v", b.last.LEDs)
	}
	b.lift("e2")
	b.report(nil)
	if len(b.last.LEDs) != 2 || b.led("e4") != ledGreen {
		t.Errorf("%v", b.last.LEDs)
	}
	b.place("e2", chess.WhitePawn)
	b.report(nil)

	// Scholar's mate.
	b.ai.moves = strings.Fields("e7e5 b8c6 g8f6")
	for _, m := range [][2]string{{"e2e4", "e7e5"}, {"f1c4", "b8c6"}, {"d1h5", "g8f6"}} {
		b.move(m[0])
		b.report(nil)
		if b.led(m[0][2:]) != "#FFFFFF breathe" || len(b.last.LEDs) != 1 {
			t.Errorf("confirm: %v", b.last.LEDs)
		}
		b.press()
		b.want("await_opponent_sync", "opponent_moved")
		if b.led(m[1][:2]) != ledBlue || b.led(m[1][2:]) != ledBlue+" blink" {
			t.Errorf("opponent LEDs %v", b.last.LEDs)
		}
		b.move(m[1])
		b.report(nil)
		b.want("await_player", "your_turn")
		b.wantSame()
	}
	b.move("h5f7")
	b.press()
	b.want("game_over", "win")
	if b.last.Anim != "celebrate" || b.last.Game != nil || len(b.last.LEDs) != 26 || b.led("c8") != "#FFBE00" {
		t.Errorf("%s", b.raw)
	}
	b.press()
	b.want("game_over") // the buttons do nothing here
	b.choose()
	if b.trail() != "" {
		t.Error(b.trail())
	}
	b.want("game_over") // no repeated sound or animation

	// Tidying up leads to the next game.
	b.lift("f7")
	b.report(nil)
	b.want("setup")
	b.pieces = startPieces()
	b.report(nil)
	b.want("choose_side", "choose_side")
}

func TestPlayerBlackLoses(t *testing.T) {
	b := newBoard(t)
	b.ai.moves = strings.Fields("e2e4 d1h5 f1c4 h5f7")
	b.start("easy", "black")
	b.want("await_opponent_sync", "opponent_moved")
	if b.trail() != "e2 e3 e4 #0080FF" || b.last.LEDs[0].Sq.String() != "d7" {
		t.Errorf("%s", b.raw)
	}
	b.move("e2e4")
	b.report(nil)
	b.want("await_player", "your_turn")
	for _, m := range [][2]string{{"e7e5", "d1h5"}, {"b8c6", "f1c4"}, {"g8f6", "h5f7"}} {
		b.want("await_player", "your_turn")
		b.move(m[0])
		b.press()
		if m[1] == "h5f7" {
			b.want("await_opponent_sync", "opponent_captures")
		} else {
			b.want("await_opponent_sync", "opponent_moved")
		}
		b.move(m[1])
		b.report(nil)
	}
	b.want("game_over", "lose")
	if b.last.Anim != "" || b.led("e8") != "#FF0000" {
		t.Errorf("%s", b.raw)
	}
	b.choose()
	if b.trail() != "h5 g6 f7 #0080FF x2" {
		t.Error(b.trail())
	}
}

func TestSpecialMoves(t *testing.T) {
	for _, c := range []struct{ name, moves string }{
		{"castling both sides", "e2e4 d7d5 g1f3 c8g4 f1e2 b8c6 e1g1 d8d7 h2h3 e8c8"},
		{"en passant", "e2e4 a7a6 e4e5 d7d5 e5d6"},
		{"promotion by capture", "a2a4 b7b5 a4b5 a7a6 b5a6 c8b7 a6b7 g8f6 b7a8q"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBoard(t)
			b.start("family", "")
			for _, m := range strings.Fields(c.moves) {
				if m == "e5d6" { // take the captured pawn away as well
					b.move("e5d6")
					b.report(nil)
					if b.led("d5") != ledRed {
						t.Errorf("no light on the pawn to remove: %v", b.last.LEDs)
					}
					b.press()
					b.want("await_player")
					b.lift("d5")
					b.press()
				} else {
					b.move(m)
					b.press()
				}
				if got := b.moves(); !strings.HasSuffix(got, m) {
					t.Fatalf("%s not accepted, game is %q, %v", m, got, b.sounds())
				}
				b.swap()
				b.wantSame()
			}
		})
	}
}

func TestCastlingWithoutTheRook(t *testing.T) {
	b := newBoard(t)
	b.start("family", "")
	b.play("e2e4 e7e5 g1f3 g8f6 f1c4 f8c5")
	b.place("g1", b.lift("e1"))
	b.press()
	b.want("await_player")
	if b.led("h1") != ledBlue || b.led("f1") != ledBlue+" blink" {
		t.Errorf("rook squares not lit: %v", b.last.LEDs)
	}
	b.place("f1", b.lift("h1"))
	b.press()
	if !strings.HasSuffix(b.moves(), "e1g1") {
		t.Error(b.moves())
	}
}

func TestIllegalMove(t *testing.T) {
	b := newBoard(t)
	b.start("family", "")
	b.place("e5", b.lift("e2"))
	b.press()
	b.want("await_player", "illegal_move")
	b.report(nil) // the guidance stays
	if b.last.Commit || b.led("e2") != ledGreen || b.led("e5") != ledRed {
		t.Errorf("%s", b.raw)
	}
	b.place("e4", b.lift("e5"))
	b.press()
	if b.moves() != "e2e4" {
		t.Error(b.moves())
	}

	// Own piece put on another own piece: only the origin shows in the occupancy.
	own := b.lift("d7")
	b.place("d7", b.lift("d8"))
	b.press()
	b.want("await_player", "illegal_move")
	if b.led("d8") != ledGreen || b.led("d7") != ledRed {
		t.Errorf("%v", b.last.LEDs)
	}
	b.place("d8", b.lift("d7"))
	b.place("d7", own)
	b.report(nil)
	b.want("await_player")
	if !b.last.Commit || len(b.last.LEDs) != 16 || b.led("a7") != ledGlow {
		t.Errorf("not cleared: %s", b.raw)
	}
	b.wantSame()
}

func TestSounds(t *testing.T) {
	b := newBoard(t)
	b.pieces = map[protocol.Square]chess.Piece{}
	b.hello(protocol.ReasonBoot)
	b.want("setup")
	for i, s := range strings.Fields("a1 b1 c1 d1 e1 f1 g1 h1 a2") {
		b.place(s, startPieces()[sq(s)])
		b.report(nil)
		b.want("setup", "setup_"+strconv.Itoa(i%8+1))
	}
	b.place("e5", chess.WhitePawn) // not where it belongs
	b.report(nil)
	b.want("setup")

	b = newBoard(t)
	b.start("easy", "white")
	b.playVsAI("e2e4 f7f6")
	b.ai.moves = []string{"g7g6", "h7g6", "e8f7"}
	b.move("d1h5")
	b.press()
	b.want("await_opponent_sync", "player_checks", "opponent_moved")
	if got := b.last.Voice[0].Sys; got != "player_checks_easy" {
		t.Error(got)
	}
	b.move("g7g6")
	b.report(nil)
	b.tap("strong") // for the next game: this one keeps its sounds
	b.move("h5g6")
	b.press()
	b.want("await_opponent_sync", "player_captures", "player_checks", "opponent_captures")

	// The computer gives check: the sound comes with the red ring, once its move is made.
	b = newBoard(t)
	b.start("beginner", "white")
	b.playVsAI("f2f4 e7e5")
	b.ai.moves = []string{"d8h4"}
	b.move("a2a3")
	b.press()
	b.want("await_opponent_sync", "opponent_moved")
	b.move("d8h4")
	b.report(nil)
	b.want("await_player", "check")
	if b.anim() != "check e1" {
		t.Error(b.anim())
	}
}

func TestCheck(t *testing.T) {
	b := newBoard(t)
	b.start("family", "")
	b.play("e2e4 f7f6")
	b.move("d1h5")
	b.press()
	b.want("await_player", "check")
	if b.led("e8") != "#FF0000" {
		t.Errorf("king not lit: %v", b.last.LEDs)
	}
	if b.anim() != "check e8" || b.trail() != "" || len(b.last.LEDs) != 2 || b.led("g7") != "#664C00" {
		t.Errorf("attack and rescue not shown: %s", b.raw)
	}
	b.move("a7a6")
	b.press()
	b.want("await_player", "illegal_move", "check")
	if b.trail() != "h5 g6 f7 e8 #FF0000 x2" { // why it was refused
		t.Errorf("attack not shown: %s", b.raw)
	}
	b.move("a6a7")
	b.move("g7g6")
	b.press()
	b.want("await_player", "your_turn") // the other player's
	b.move("h5g6")
	b.press()
	b.want("await_player", "player_captures", "check")
	b.play("h7g6")
	b.wantSame()
}

func TestCaptureNeedsMoreThanOccupancy(t *testing.T) {
	b := newBoard(t)
	b.start("family", "")
	b.play("e2e4 d7d5")

	// Holding the capturing pawn looks like exd5 to the sensors.
	p := b.lift("e4")
	b.press()
	b.want("await_player", "out_of_sync")
	b.place("e4", p)
	b.play("d1g4 e7e6")

	// The queen can take c8? no: g7, e6 (blocked further). Two victims, same occupancy.
	b.report(nil)
	q := b.lift("g4")
	victim := b.lift("g7") // changes their mind
	b.place("g7", victim)
	b.lift("e6")
	b.place("e6", q)
	b.press()
	if !strings.HasSuffix(b.moves(), "g4e6") {
		t.Errorf("picked the wrong victim: %s", b.moves())
	}
	b.wantSame()
}

func TestOpponentCaptureIsNotDoneWhileThePieceIsInHand(t *testing.T) {
	b := newBoard(t)
	b.ai.moves = strings.Fields("d7d5 d8d5")
	b.start("easy", "white")
	b.move("e2e4")
	b.press()
	b.move("d7d5")
	b.report(nil)
	b.move("e4d5")
	b.press()
	b.want("await_opponent_sync", "player_captures", "opponent_captures")
	if b.trail() != "" {
		t.Errorf("first the red light: %s", b.raw)
	}
	q := b.lift("d8")
	b.report(nil)
	b.want("await_opponent_sync")
	b.lift("d5")
	b.report(nil)
	b.want("await_opponent_sync")
	b.place("d5", q)
	b.report(nil)
	b.want("await_player", "your_turn")
	b.wantSame()
}

// A resync may come with an empty event buffer; the backend must remember the rest.
func TestOpponentCaptureAcrossReconnects(t *testing.T) {
	for _, newBoot := range []bool{false, true} {
		b := newBoard(t)
		b.ai.moves = strings.Fields("d7d5 d8d5")
		b.start("easy", "white")
		b.move("e2e4")
		b.press()
		b.move("d7d5")
		b.report(nil)
		b.move("e4d5")
		b.press()
		b.lift("d5")
		b.report(nil)
		q := b.lift("d8")
		if newBoot { // the board restarted but still says "resync"
			b.boot, b.seq, b.events, b.clock = "beef0000", 0, nil, 0
		}
		b.hello(protocol.ReasonResync)
		b.want("await_opponent_sync")
		b.place("d5", q)
		b.report(nil)
		b.want("await_player", "your_turn")
		b.wantSame()
	}
}

// The capture happens while the board is offline: the backend sees it only afterwards.
func TestCaptureWhileOffline(t *testing.T) {
	b := newBoard(t)
	b.start("family", "")
	b.play("e2e4 d7d5")
	b.lift("d5")
	b.place("d5", b.lift("e4"))
	b.hello(protocol.ReasonResync)
	b.want("await_player")
	b.press()
	if b.moves() != "e2e4 d7d5 e4d5" {
		t.Errorf("%s %v", b.moves(), b.sounds())
	}
	b.wantSame()
}

// The response that commits the player's capture on d5 is lost and the board resyncs. Its
// old lift and place on d5 must not count as making the opponent's recapture there.
func TestLostCommitThenResync(t *testing.T) {
	b := newBoard(t)
	b.ai.moves = strings.Fields("d7d5 d8d5")
	b.start("easy", "white")
	b.move("e2e4")
	b.press()
	b.move("d7d5")
	b.report(nil)
	b.move("e4d5")
	b.post("/v1/report", b.request(&protocol.Input{Src: "clock", Event: "press"}))
	b.hello(protocol.ReasonResync)
	b.want("await_opponent_sync")
	q := b.lift("d8")
	b.report(nil)
	b.want("await_opponent_sync")
	b.lift("d5")
	b.place("d5", q)
	b.report(nil)
	b.want("await_player", "your_turn")
	b.wantSame()
}

func TestKnockedPieceDuringOpponentMove(t *testing.T) {
	b := newBoard(t)
	b.ai.moves = []string{"e7e5"}
	b.start("easy", "white")
	b.move("e2e4")
	b.press()
	r := b.lift("a1")
	b.report(nil)
	b.want("out_of_sync", "out_of_sync")
	if b.led("a1") != ledGreen {
		t.Errorf("%v", b.last.LEDs)
	}
	b.report(nil)
	b.want("out_of_sync")
	b.place("a1", r)
	b.report(nil)
	b.want("await_opponent_sync")
	b.press()
	b.want("await_opponent_sync", "opponent_moved")
	b.move("e7e5")
	b.report(nil)
	b.want("await_player", "your_turn")
}

const toPromotion = "a2a4 b7b5 a4b5 a7a6 b5a6 g8f6 a6a7 f6g8"

func (b *board) playVsAI(moves string) {
	b.t.Helper()
	f := strings.Fields(moves)
	for i := 0; i < len(f); i += 2 {
		b.ai.moves = f[i+1 : i+2]
		b.move(f[i])
		b.press()
		b.move(f[i+1])
		b.report(nil)
		b.want("await_player", "your_turn")
	}
}

func TestPromotionSwapIsNotOutOfSync(t *testing.T) {
	b := newBoard(t)
	b.start("easy", "white")
	b.playVsAI(toPromotion)
	b.ai.moves = []string{"g8f6"}
	b.lift("b8") // axb8=Q, placing the pawn first
	b.place("b8", b.lift("a7"))
	b.press()
	b.want("promote", "player_captures", "promote_queen")
	b.quickPress() // pressed twice: not a reason to go on
	b.want("promote")
	b.choose()
	b.want("promote", "promote_queen")
	b.lift("b8")
	b.report(nil)
	b.want("promote")
	if b.led("b8") != ledGreen {
		t.Errorf("no light where the queen goes: %v", b.last.LEDs)
	}
	b.place("b8", chess.WhiteQueen)
	b.report(nil)
	b.want("await_opponent_sync", "opponent_moved")
	b.move("g8f6")
	b.report(nil)
	b.want("await_player", "your_turn")
	b.wantSame()
}

func TestPromotedPieceIsCapturedAfterTheSwap(t *testing.T) {
	b := newBoard(t)
	b.start("easy", "white")
	b.playVsAI(toPromotion)
	b.ai.moves = []string{"a8b8"}
	b.lift("b8")
	b.place("b8", b.lift("a7"))
	b.press()
	b.lift("b8")
	b.place("b8", chess.WhiteQueen) // both in one report, and not the capture that follows
	b.report(nil)
	r := b.lift("a8")
	b.report(nil)
	b.want("await_opponent_sync")
	b.lift("b8")
	b.place("b8", r)
	b.report(nil)
	b.want("await_player", "your_turn")
	b.wantSame()
}

func TestThinking(t *testing.T) {
	b := newBoard(t)
	b.start("easy", "white")
	b.ai.busy = 2
	b.ai.moves = []string{"e7e5"}
	b.move("e2e4")
	b.press()
	b.want("opponent_thinking")
	if b.last.PollMS != 500 || b.last.Anim != "thinking" || !b.last.Commit {
		t.Errorf("%s", b.raw)
	}
	b.report(nil)
	b.want("opponent_thinking")
	b.press() // means nothing meanwhile
	b.want("await_opponent_sync", "opponent_moved")
}

func TestTakeback(t *testing.T) {
	t.Run("two captures on the same square", func(t *testing.T) {
		b := newBoard(t)
		b.start("easy", "white")
		b.playVsAI("e2e4 d7d5")
		b.playVsAI("e4d5 d8d5")
		b.back("d8d5", "e4d5")
		b.want("await_player")
		b.wantSame()
		if b.moves() != "e2e4 d7d5" {
			t.Error(b.moves())
		}
		b.quickPress() // "I put it back", not "help me"
		if b.state().Hint != nil {
			t.Error("unwanted help")
		}
	})
	t.Run("before the opponent's move was made", func(t *testing.T) {
		b := newBoard(t)
		b.start("easy", "white")
		b.playVsAI("e2e4 d7d5")
		b.ai.moves = []string{"d8d5"}
		b.move("e4d5")
		b.press()
		b.want("await_opponent_sync", "player_captures", "opponent_captures")
		if b.led("d5") != ledRed || b.led("d8") != ledBlue {
			t.Errorf("take the piece away first: %v", b.last.LEDs)
		}
		b.back("e4d5")
		b.want("await_player")
		b.wantSame()
		if b.moves() != "e2e4 d7d5" {
			t.Error(b.moves())
		}
	})
	t.Run("the lights help while the opponent's move waits", func(t *testing.T) {
		b := newBoard(t)
		b.start("easy", "white")
		b.playVsAI("e2e4 d7d5")
		b.ai.moves = []string{"g8f6"}
		b.move("e4d5")
		b.press()
		p := b.lift("d5")
		b.report(nil)
		b.want("await_opponent_sync") // no alarm
		if b.led("d5") != ledGreen {
			t.Errorf("%v", b.last.LEDs)
		}
		b.place("e4", p)
		b.report(nil)
		if b.led("d5") != ledGreen {
			t.Errorf("the captured pawn goes back too: %v", b.last.LEDs)
		}
		b.place("d5", chess.BlackPawn)
		b.report(nil)
		b.want("await_player")
		b.wantSame()
	})
	t.Run("the first move", func(t *testing.T) {
		b := newBoard(t)
		b.start("easy", "white")
		b.move("e2e4")
		b.press()
		b.want("await_opponent_sync", "opponent_moved")
		b.move("e4e2")
		b.report(nil)
		b.want("await_player") // the same game and side
		b.wantSame()
	})
	t.Run("while the computer thinks", func(t *testing.T) {
		b := newBoard(t)
		b.start("easy", "white")
		b.playVsAI("e2e4 d7d5")
		b.ai.busy = 5
		b.move("g1f3")
		b.press()
		b.want("opponent_thinking")
		b.back("g1f3")
		b.want("await_player")
		if b.moves() != "e2e4 d7d5" {
			t.Error(b.moves())
		}
	})
	t.Run("a legal move back is a move", func(t *testing.T) {
		b := newBoard(t)
		b.start("family", "")
		b.play("g1f3 g8f6 f3g1 f6g8 e2e4")
		if b.moves() != "g1f3 g8f6 f3g1 f6g8 e2e4" {
			t.Error(b.moves())
		}
		b.wantSame()
	})
	t.Run("every kind of move, back to the start", func(t *testing.T) {
		for _, moves := range []string{
			"e2e4 d7d5 g1f3 c8g4 f1e2 b8c6 e1g1 d8d7 h2h3 e8c8",
			"e2e4 a7a6 e4e5 d7d5 e5d6 c7d6",
			"a2a4 b7b5 a4b5 a7a6 b5a6 c8b7 a6b7 g8f6 b7a8q",
		} {
			b := newBoard(t)
			b.start("family", "")
			played := strings.Fields(moves)
			for _, m := range played {
				b.move(m)
				if m == "e5d6" {
					b.lift("d5")
				}
				b.press()
				b.swap()
			}
			for i := len(played) - 1; i >= 0; i-- {
				b.back(played[i])
				if got := b.moves(); got != strings.Join(played[:i], " ") {
					t.Fatalf("after taking back %s: %q", played[i], got)
				}
				b.wantSame()
			}
		}
	})
}

// back takes back the given last moves, newest first, on the real board.
func (b *board) back(moves ...string) {
	b.t.Helper()
	all := b.state().Game.Moves
	n := len(all)
	for all[n-1] != moves[0] { // an opponent's move that is only shown
		n--
	}
	all = slices.Clone(all[:n])
	for i, m := range moves {
		before, err := rules.Replay(all[:n-1-i])
		if err != nil {
			b.t.Fatal(err)
		}
		b.undoPhysically(before, m)
	}
}

func TestHelp(t *testing.T) {
	b := newBoard(t)
	b.start("easy", "white")
	b.ai.hint = "g1f3"
	b.quickPress()
	b.press()
	if b.state().Hint != nil {
		t.Error("help is off unless configured")
	}
	b.srv.Machine.Help = true
	b.reboot()
	b.begin("white")
	b.press()
	b.want("await_player")
	if b.led("g1") != ledBlue+" blink" || b.led("f3") != "" {
		t.Errorf("first press: which piece: %v", b.last.LEDs)
	}
	b.press()
	if b.led("g1") != ledBlue || b.led("f3") != ledBlue+" blink" {
		t.Errorf("second press: where to: %v", b.last.LEDs)
	}
	b.lift("e2") // help is not an order
	b.report(nil)
	if b.led("e4") != ledGreen || b.led("e3") != ledGreen {
		t.Errorf("%v", b.last.LEDs)
	}
	b.place("e4", chess.WhitePawn)
	b.ai.moves = []string{"e7e5"}
	b.press()
	b.want("await_opponent_sync", "opponent_moved")
	if b.led("g1") != "" {
		t.Errorf("%v", b.last.LEDs)
	}
}

func TestHoldingTheButtonIsAPress(t *testing.T) {
	b := newBoard(t)
	b.start("family", "")
	b.move("e2e4")
	b.report(&protocol.Input{Src: "clock", Event: "long"})
	if b.moves() != "e2e4" {
		t.Error(b.moves())
	}
}

func TestChoosingTheSide(t *testing.T) {
	b := newBoard(t)
	b.ai.moves = strings.Fields("e2e4 d2d4 g1f3")
	b.start("easy", "black")
	b.want("await_opponent_sync", "opponent_moved")
	if g := b.last.Game; g.Side != "b" || !g.Flip || b.led("e2") != ledBlue {
		t.Errorf("%s", b.raw)
	}
	b.choose() // the wrong side after all: nobody has moved yet
	b.want("choose_side", "choose_side")
	b.wantSide(true)
	b.choose()
	b.choose()
	b.wantSide(true)
	b.press()
	b.want("opponent_thinking", "game_start")
	b.report(nil)
	b.move("d2d4")
	b.report(nil)
	b.want("await_player", "your_turn")

	// Now the button only shows the move again.
	for range 3 {
		b.choose()
		b.want("await_player")
		if b.trail() != "d2 d3 d4 #0080FF x2" {
			t.Error(b.trail())
		}
	}
	b.report(nil)
	if b.trail() != "" {
		t.Error("the replay is sent once")
	}
	b.lift("e7")
	b.report(nil)
	if b.led("e5") != ledGreen || len(b.last.LEDs) != 2 {
		t.Errorf("%v", b.last.LEDs)
	}
	b.place("e5", chess.BlackPawn)
	b.choose()
	if b.trail() != "e7 e6 e5 #FFFFFF x2" || b.moves() != "d2d4" {
		t.Errorf("%s %s", b.trail(), b.moves())
	}
	b.press()
	b.wantTurn("g1f3")

	// The next game starts with white in front again.
	b.pieces, b.flip = startPieces(), false
	b.report(nil)
	b.want("choose_side", "choose_side")
	b.wantSide(false)

	// A piece in hand interrupts the choice.
	b.lift("e2")
	b.press()
	b.want("setup")
	b.place("e2", chess.WhitePawn)
	b.report(nil)
	b.begin("white")
	b.choose()
	b.wantSide(false)
}

func (b *board) wantTurn(uci string) {
	b.t.Helper()
	b.want("await_opponent_sync", "opponent_moved")
	if !strings.HasSuffix(b.moves(), uci) {
		b.t.Error(b.moves())
	}
	b.wantStepTrail(uci)
	b.move(uci)
	b.report(nil)
	b.want("await_player", "your_turn")
	b.wantSame()
}

func (b *board) wantStepTrail(uci string) {
	b.t.Helper()
	if want := uci[:2] + " " + uci[2:] + " #0080FF"; b.trail() != want {
		b.t.Errorf("trail %q, want %q", b.trail(), want)
	}
}

func TestStartPositionIsANewGame(t *testing.T) {
	b := newBoard(t)
	b.start("easy", "white")
	b.playVsAI("e2e4 d7d5")
	b.playVsAI("e4d5 d8d5")
	id := b.last.Game.ID
	b.pieces = startPieces()
	b.report(nil)
	b.want("choose_side", "choose_side")
	if b.last.Game.ID == id || b.moves() != "" {
		t.Errorf("%s", b.raw)
	}
}

// Packing up in the middle of a game must not be guided back into it.
func TestTidyingUp(t *testing.T) {
	want := startPieces()
	for _, waiting := range []bool{false, true} { // on the player's turn, during the opponent's move
		b := newBoard(t)
		b.start("easy", "white")
		b.playVsAI("e2e4 d7d5")
		b.playVsAI("g1f3 g8f6")
		moves := strings.Fields("e4e2 f3g1 d5d7 f6g8")
		if waiting {
			b.ai.moves = []string{"b8c6"}
			b.move("d2d4")
			b.press()
			moves = append(moves, "d4d2")
		}
		for i, m := range moves {
			b.lift(m[:2])
			b.report(nil)
			if i >= 2 {
				if b.last.State != "setup" || b.led(m[2:]) != ledGreen {
					t.Errorf("%s: lights do not show the start position\n%s", m, b.raw)
				}
			}
			b.place(m[2:], want[sq(m[2:])])
			b.report(nil)
			if s := b.sounds(); i >= 2 && i < len(moves)-1 && (len(s) != 1 || !strings.HasPrefix(s[0], "setup_")) {
				t.Errorf("%s: no note but %v", m, s)
			}
		}
		b.want("choose_side", "choose_side")
		b.wantSame()
	}
}

func TestBoardFellOver(t *testing.T) {
	b := newBoard(t)
	b.start("easy", "white")
	b.playVsAI("e2e4 d7d5")
	game := map[protocol.Square]chess.Piece{}
	for s, p := range b.pieces {
		game[s] = p
	}
	for _, s := range strings.Fields("e4 d5 a1 b1 h8") {
		b.lift(s)
	}
	b.place("h5", game[sq("a1")])
	b.report(nil)
	b.want("setup")
	if b.led("e2") != ledGreen || b.led("h5") != ledRed || b.led("e4") != "" {
		t.Errorf("%v", b.last.LEDs)
	}
	b.press() // no, we want to go on
	b.want("out_of_sync", "out_of_sync")
	if b.led("e4") != ledGreen || b.led("h5") != ledRed || b.led("e2") != "" {
		t.Errorf("%v", b.last.LEDs)
	}
	b.lift("h5")
	for i, s := range strings.Fields("a1 b1 h8 e4 d5") {
		if i > 0 {
			b.want("out_of_sync") // guided to the last piece
		}
		b.place(s, game[sq(s)])
		b.report(nil)
	}
	b.want("await_player")
	b.wantSame()
	b.playVsAI("g1f3 g8f6")
	b.wantSame()
}

func TestMissingPieces(t *testing.T) {
	b := newBoard(t)
	b.start("easy", "white")
	b.playVsAI("e2e4 d7d5")

	// Only the captured piece was taken away.
	b.lift("d5")
	b.press()
	b.want("await_player", "out_of_sync")
	if b.led("d5") != ledGreen || len(b.last.LEDs) != 1 {
		t.Errorf("%v", b.last.LEDs)
	}
	b.place("d5", chess.BlackPawn)
	b.report(nil)
	b.want("await_player")

	// A piece fell off and the player moves without noticing.
	p := b.lift("a7")
	b.move("g1f3")
	b.press()
	b.want("await_player", "out_of_sync")
	if b.led("a7") != ledGreen || len(b.last.LEDs) != 1 {
		t.Errorf("%v", b.last.LEDs)
	}
	b.place("a7", p)
	b.ai.moves = []string{"g8f6"}
	b.press()
	b.want("await_opponent_sync", "opponent_moved")

	// The lights for a piece in hand go out when it stands again.
	b.move("g8f6")
	b.report(nil)
	b.lift("d2")
	b.report(nil)
	if b.led("d4") != ledGreen {
		t.Errorf("%v", b.last.LEDs)
	}
	b.place("d4", chess.WhitePawn)
	b.report(nil)
	if len(b.last.LEDs) != 1 || b.led("d4") != "#FFFFFF breathe" {
		t.Errorf("%v", b.last.LEDs)
	}
}

func TestCards(t *testing.T) {
	b := newBoard(t)
	b.hello(protocol.ReasonBoot)
	b.report(nil)
	if b.last.PollMS != 2000 || b.last.Game.Level != 0 {
		t.Errorf("%s", b.raw)
	}
	if a := b.tap("strong"); a != "now" {
		t.Error(a)
	}
	b.report(nil)
	b.want("choose_side", "opponent_strong")
	if b.last.Game.Level != 1 {
		t.Errorf("%s", b.raw)
	}
	b.report(nil)
	b.want("choose_side") // said once
	b.begin("white")
	b.playVsAI("e2e4 e7e5")
	if b.last.PollMS != 0 {
		t.Errorf("polls during the game: %s", b.raw)
	}

	if b.ai.strength != engine.Strong.At(3) {
		t.Errorf("strength %d", b.ai.strength)
	}

	// New settings are for the next game.
	b.srv.Machine.Steps.Strong = 5
	b.playVsAI("g1f3 g8f6")
	if b.ai.strength != engine.Strong.At(3) {
		t.Errorf("strength %d", b.ai.strength)
	}

	// A card during a game is for the next one.
	if a := b.tap("family"); a != "next_game" {
		t.Error(a)
	}
	b.playVsAI("d2d4 d7d5")
	if b.last.Game.Mode != "vs_ai" {
		t.Errorf("%s", b.raw)
	}
	b.pieces = startPieces()
	b.report(nil)
	b.want("choose_side", "opponent_family", "choose_side")
	if b.last.Game.Mode != "two_player" {
		t.Errorf("%s", b.raw)
	}

	// Before anybody moved, a card also replaces a computer that has shown its first move.
	b.tap("easy")
	b.report(nil)
	b.begin("black")
	b.want("await_opponent_sync", "opponent_moved")
	if b.ai.strength != engine.Easy.At(2) {
		t.Errorf("strength %d", b.ai.strength)
	}
	b.tap("beginner")
	b.report(nil)
	b.want("opponent_thinking", "opponent_beginner", "game_start")
	b.report(nil)
	b.want("await_opponent_sync", "opponent_moved")
	if b.last.Game.Level != 2 || b.ai.strength != engine.Beginner.At(1) {
		t.Errorf("strength %d: %s", b.ai.strength, b.raw)
	}
	b.tap("family")
	b.report(nil)
	b.want("await_player", "opponent_family", "game_start")
	b.wantSame()
	b.flip = false

	// The opponent stays after a power cycle. An idle board stops asking.
	b.reboot()
	b.want("choose_side", "choose_side")
	if b.last.Game.Mode != "two_player" {
		t.Errorf("%s", b.raw)
	}
	b.report(nil)
	b.now = b.now.Add(11 * time.Minute)
	b.report(nil)
	if b.last.PollMS != 0 {
		t.Errorf("%s", b.raw)
	}
}

func TestCardPage(t *testing.T) {
	b := newBoard(t)
	code := strings.Repeat("Ab3", 8)
	cards, err := ParseCards(code + ":sim-1:strong")
	if err != nil {
		t.Fatal(err)
	}
	b.srv.Cards = cards
	do := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		b.h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	if w := do("GET", "/c/"+code); w.Code != 200 || !strings.Contains(w.Body.String(), `data-opponent="strong"`) || strings.Contains(w.Body.String(), "sim-1") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if b.state() != nil {
		t.Error("GET changed the board")
	}
	if w := do("POST", "/c/"+code); w.Code != 200 || b.state().Opponent != "strong" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	for _, m := range []string{"GET", "POST"} {
		if w := do(m, "/c/"+code+"x"); w.Code != 404 {
			t.Errorf("unknown code: %d", w.Code)
		}
	}
	if w := do("GET", "/c/"); w.Code != 200 {
		t.Error(w.Code)
	}
}

func TestParseCards(t *testing.T) {
	cards, err := ParseCards(NewCards("nephew-01"))
	if err != nil || len(cards) != 5 {
		t.Fatal(cards, err)
	}
	code := strings.Repeat("x", 24)
	for _, bad := range []string{"short:nephew-01:easy", code + ":nephew-01", code + ":Bad Id:easy", code + ":nephew-01:normal", code + ":a:easy," + code + ":a:strong"} {
		if _, err := ParseCards(bad); err == nil || strings.Contains(err.Error(), code) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if _, ok := (DevCards{}).Card(t.Context(), "dev.easy.nephew-01"); ok {
		t.Error("dev card for a real board")
	}
}

func TestDraws(t *testing.T) {
	b := newBoard(t)
	b.start("family", "")
	b.play("g1f3 g8f6 f3g1 f6g8 g1f3 g8f6 f3g1")
	b.move("f6g8")
	b.press()
	b.want("game_over", "draw")
	if r := b.state().Game.Reason; r != rules.Repetition {
		t.Error(r)
	}
	if len(b.last.LEDs) == 0 || b.led("c4") != "#FFBE00" || b.led("b8") != "" {
		t.Errorf("no face: %s", b.raw)
	}
}

// Without words the board has to show who won.
func TestFamilyWinner(t *testing.T) {
	b := newBoard(t)
	b.start("family", "black")
	b.play("f2f3 e7e5 g2g4 d8h4")
	b.want("game_over", "win")
	if b.last.Anim != "celebrate" || b.led("e1") != "#FF0000" || b.led("h4") != "#FFBE00" || b.led("a2") != "" || len(b.last.LEDs) != 17 {
		t.Errorf("%s", b.raw)
	}
}

func TestPromotionWithoutASpareQueen(t *testing.T) {
	b := newBoard(t)
	b.ai.moves = strings.Fields("a2a4 a4b5 b5a6 a6b7 b7a8q")
	b.start("easy", "black")
	for i, m := range strings.Fields("b7b5 a7a6 c8b7 g8f6") {
		b.move(strings.Fields("a2a4 a4b5 b5a6 a6b7")[i])
		b.report(nil)
		b.want("await_player", "your_turn")
		b.move(m)
		b.press()
	}
	b.move("b7a8") // the pawn stays a pawn
	b.report(nil)
	b.want("promote", "promote_queen")
	b.report(nil)
	b.want("promote")
	b.now = b.now.Add(4 * time.Second)
	b.press()
	b.want("await_player", "your_turn")
}

// Two people who know the rules: the board plays on its own, we only wait for a card.
func TestFreePlay(t *testing.T) {
	b := newBoard(t)
	b.tap("two")
	b.hello(protocol.ReasonBoot)
	b.want("free_play", "opponent_family")
	b.move("e2e5") // nobody judges
	b.report(nil)
	b.want("free_play")
	if !b.last.Commit || len(b.last.LEDs) != 0 || b.last.Game != nil || b.last.PollMS != 2000 {
		t.Errorf("%s", b.raw)
	}
	b.press()
	b.choose()
	b.want("free_play")
	b.hello(protocol.ReasonResync)
	b.want("free_play")

	// Another card starts a judged game at once.
	if a := b.tap("easy"); a != "now" {
		t.Error(a)
	}
	b.report(nil)
	b.want("setup", "opponent_easy")
	b.pieces = startPieces()
	b.report(nil)
	b.begin("white")
	b.playVsAI("e2e4 e7e5")

	// In a running game the card waits for the next one, also after the game was won.
	if a := b.tap("two"); a != "next_game" {
		t.Error(a)
	}
	b.report(nil)
	b.want("await_player")
	b.pieces = startPieces()
	b.report(nil)
	b.want("free_play", "opponent_family")
}

func TestResyncStaysOnTheSameScreen(t *testing.T) {
	b := newBoard(t)
	b.start("family", "")
	b.play("e2e4")
	b.hello(protocol.ReasonResync)
	b.want("await_player")
	b.wantSame()
}

func TestIdempotency(t *testing.T) {
	b := newBoard(t)
	b.srv.Machine.Help = true
	b.start("easy", "white")
	b.ai.hint = "g1f3"
	req := b.request(&protocol.Input{Src: "clock", Event: "press"})
	_, first := b.post("/v1/report", req)
	code, again := b.post("/v1/report", req)
	if code != 200 || string(first) != string(again) || b.state().Hint == nil || b.state().Hint.ShowTo {
		t.Errorf("replay: %d %s", code, again)
	}
	b.press()
	if code, out := b.post("/v1/report", req); code != 409 || !strings.Contains(string(out), "stale_seq") {
		t.Errorf("%d %s", code, out)
	}
	b.boot = "ffff0000"
	if code, out := b.post("/v1/report", b.request(nil)); code != 409 || !strings.Contains(string(out), "need_hello") {
		t.Errorf("%d %s", code, out)
	}
}

func TestFailedRequestCanBeRetried(t *testing.T) {
	b := newBoard(t)
	b.start("easy", "white")
	b.move("e2e4")
	b.ai.err = errors.New("engine down")
	req := b.request(&protocol.Input{Src: "clock", Event: "press"})
	if code, _ := b.post("/v1/report", req); code != 500 {
		t.Fatal(code)
	}
	b.ai.err, b.ai.moves = nil, []string{"e7e5"}
	b.apply(b.post("/v1/report", req))
	b.want("await_opponent_sync", "opponent_moved")
	if b.moves() != "e2e4 e7e5" {
		t.Error(b.moves())
	}
}

func TestErrors(t *testing.T) {
	b := newBoard(t)
	hello := `{"proto":1,"fw":"x","voice_pack":1,"boot_id":"abcd1234","occ":"0xffff00000000ffff"}`
	report := `{"boot_id":"abcd1234","seq":1,"occ":"0xffff00000000ffff","events":[],"input":%s}`
	for _, c := range []struct {
		name, path, board, token, body string
		code                           int
	}{
		{"ok", "/v1/hello", "sim-1", "dev", hello, 200},
		{"wrong token", "/v1/hello", "sim-1", "nope", hello, 401},
		{"dev token on a real board", "/v1/hello", "nephew-01", "dev", hello, 401},
		{"odd board id", "/v1/hello", "sim-../x", "dev", hello, 401},
		{"old protocol", "/v1/hello", "sim-1", "dev", strings.Replace(hello, `"proto":1`, `"proto":2`, 1), 426},
		{"bad occ", "/v1/hello", "sim-1", "dev", strings.Replace(hello, "0xffff", "0xFFFF", 1), 400},
		{"not JSON", "/v1/report", "sim-1", "dev", "{", 400},
		{"zero delta", "/v1/report", "sim-1", "dev", strings.Replace(report, "%s", `{"src":"knob","event":"rotate","delta":0}`, 1), 400},
	} {
		method := "POST"
		if c.body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, c.path, strings.NewReader(c.body))
		r.Header.Set("Authorization", "Bearer "+c.token)
		r.Header.Set("X-Board-Id", c.board)
		w := httptest.NewRecorder()
		b.h.ServeHTTP(w, r)
		if w.Code != c.code {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
}

func TestCORS(t *testing.T) {
	s := newBoard(t).srv
	s.Dev, s.Origins = false, []string{"https://sim.example"}
	for origin, want := range map[string]string{"https://sim.example": "https://sim.example", "https://evil.example": "", "http://localhost:8000": ""} {
		r := httptest.NewRequest("OPTIONS", "/v1/report", nil)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if got := w.Header().Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("%s: %q", origin, got)
		}
	}
}

// Plays random games with everything a child does in between: hesitating, wrong moves,
// takebacks, lost connections. The real pieces must match the game at every turn.
func TestRandomGames(t *testing.T) {
	for g := range 40 {
		t.Run(strconv.Itoa(g), func(t *testing.T) {
			t.Parallel()
			b := newBoard(t)
			mode := []string{"easy", "strong", "family"}[g%3]
			side := []string{"white", "black"}[g%2]
			b.start(mode, side)
			for n := 0; n < 120 && b.last.State != "game_over"; n++ {
				b.randomTurn()
			}
		})
	}
}

func (b *board) randomTurn() {
	b.t.Helper()
	if b.last.State == "await_opponent_sync" {
		b.copyOpponentMove()
		return
	}
	if b.last.State != "await_player" {
		b.t.Fatalf("unexpected state\n%s", b.raw)
	}
	b.wantSame()
	l, err := rules.Replay(b.state().Game.Moves)
	if err != nil {
		b.t.Fatal(err)
	}
	if path := l.CheckPath(); l.InCheck() != (path != nil) || path != nil && path[len(path)-1] != l.King(l.Turn()) {
		b.t.Fatalf("check %v, path %v in %s", l.InCheck(), path, l.FEN())
	}
	var legal []string
	for _, m := range l.Legal() {
		if !m.Promotion || strings.HasSuffix(m.UCI, "q") {
			legal = append(legal, m.UCI)
		}
	}
	uci := legal[rand.IntN(len(legal))]
	occupied := slices.Collect(maps.Keys(b.pieces))

	switch rand.IntN(20) {
	case 0: // pick up and put back
		s := occupied[rand.IntN(len(occupied))].String()
		b.place(s, b.lift(s))
	case 1: // a random, mostly illegal move, then put it back
		from := occupied[rand.IntN(len(occupied))].String()
		to := protocol.Square(rand.IntN(64)).String()
		if from == to || slices.Contains(legal, from+to) || slices.Contains(legal, from+to+"q") {
			return
		}
		if n := l.Len(); n > 0 && l.MoveAt(n - 1).UCI[:4] == to+from {
			return // that is a takeback
		}
		before := b.moves()
		victim, taken := b.pieces[sq(to)]
		b.move1(from, to)
		b.press()
		if b.moves() != before {
			b.t.Fatalf("illegal %s%s became a move after %q: %s", from, to, before, b.moves())
		}
		b.place(from, b.lift(to))
		if taken {
			b.place(to, victim)
		}
		b.report(nil)
	case 2:
		b.boot, b.seq, b.events, b.clock = strconv.FormatInt(rand.Int64N(1<<30)+1<<32, 16), 0, nil, 0
		b.hello(protocol.ReasonResync)
		return
	case 3:
		b.hello(protocol.ReasonResync)
		return
	case 4:
		b.undoRandom(l)
		return
	case 5: // the black button never changes a running game
		if l.Len() < 2 {
			return
		}
		b.choose()
		b.want("await_player")
		if b.trail() == "" || b.state().Game.Moves[l.Len()-1] != l.MoveAt(l.Len()-1).UCI {
			b.t.Fatalf("no replay\n%s", b.raw)
		}
		return
	}
	b.move(uci)
	if m := l.Legal()[slices.IndexFunc(l.Legal(), func(m rules.Move) bool { return m.UCI == uci })]; m.EnPassant {
		b.lift(m.Extra[0].String())
	}
	b.press()
	if b.last.State == "menu" || !slices.Contains(b.state().Game.Moves[l.Len():], uci) {
		b.t.Fatalf("%s not accepted after %q\n%s", uci, l.SAN(), b.raw)
	}
	b.swap()
}

// move1 moves one piece without knowing about castling.
func (b *board) move1(from, to string) {
	if _, ok := b.pieces[sq(to)]; ok {
		b.lift(to)
	}
	b.place(to, b.lift(from))
}

func (b *board) copyOpponentMove() {
	b.t.Helper()
	moves := b.state().Game.Moves
	uci := moves[len(moves)-1]
	if m := b.state().Step; !m.Capture && len(m.Extra) == 1 {
		b.lift(m.Extra[0].String())
	}
	b.move(uci)
	b.report(nil)
	b.swap()
}

// undoRandom takes back one or two turns.
func (b *board) undoRandom(l *rules.Line) {
	b.t.Helper()
	n := 1 + rand.IntN(2)
	if b.last.Game.Mode == game.ModeVsAI {
		n *= 2
	}
	if l.Len() < n+2 {
		return
	}
	// The sensors only see where pieces stand: if a legal move leads to the same squares, the
	// board rightly waits for the button instead.
	goal := l.At(l.Len() - n)
	for k := l.Len() - n + 1; k <= l.Len(); k++ {
		for _, m := range l.At(k).Legal() {
			if l.At(k).After(m) == goal.Occ() {
				return
			}
		}
	}
	moves := slices.Clone(b.state().Game.Moves)
	want := strings.Join(moves[:l.Len()-n], " ")
	var last []string
	for i := range n {
		last = append(last, moves[l.Len()-1-i])
	}
	b.back(last...)
	if b.moves() != want {
		b.t.Fatalf("took back %v: %q, want %q", last, b.moves(), want)
	}
	b.wantSame()
}

package httpapi

import (
	"errors"
	"math/rand/v2"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/notnil/chess"

	"github.com/ifan0927/smartchess/backend/internal/game"
	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

const (
	ledAmber = "#FFB000"
	ledGreen = "#00FF00"
	ledRed   = "#FF0000 blink"
)

func TestWholeGameAgainstAI(t *testing.T) {
	b := newBoard(t)
	b.hello(protocol.ReasonBoot)
	b.want("menu", "hello", "pick_by_piece", "menu_mode_vs_ai")
	b.press()
	b.want("menu", "menu_level_easy")
	b.rotate(4) // wraps around
	b.want("menu", "menu_level_normal")
	b.press()
	b.want("menu", "menu_side_white")
	b.press()
	b.want("setup", "setup_ready")
	b.press()
	b.want("await_player")
	if b.last.Game.Level != 1 || b.last.Game.Side != "w" {
		t.Errorf("game %+v", b.last.Game)
	}

	// Scholar's mate.
	b.ai.moves = strings.Fields("e7e5 b8c6 g8f6")
	for _, m := range [][2]string{{"e2e4", "e7e5"}, {"f1c4", "b8c6"}, {"d1h5", "g8f6"}} {
		b.move(m[0])
		b.press()
		b.want("await_opponent_sync", "opponent_moved")
		if b.led(m[1][:2]) != ledAmber || b.led(m[1][2:]) != ledAmber+" blink" {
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
	if b.last.Anim != "celebrate" || b.last.Game != nil || b.led("e8") != ledRed || b.led("e1") != ledGreen+" blink" {
		t.Errorf("%s", b.raw)
	}
	b.report(nil)
	b.want("game_over") // no repeated voice or animation
	b.press()
	b.want("menu", "pick_by_piece", "menu_mode_vs_ai")

	// The next game asks to set up the pieces again.
	b.choose("menu_mode_two_player")
	b.token, b.home = "", ""
	b.want("setup", "setup_start")
	if b.led("e2") != ledGreen || b.led("e4") != ledRed {
		t.Errorf("setup LEDs %v", b.last.LEDs)
	}
	b.press()
	b.want("setup", "setup_start")
	b.pieces = startPieces()
	b.report(nil)
	b.want("setup", "setup_ready")
	b.press()
	b.want("await_player")
}

func TestPlayerBlackLoses(t *testing.T) {
	b := newBoard(t)
	b.ai.moves = strings.Fields("e2e4 d1h5 f1c4 h5f7")
	b.start("vs_ai", "black")
	b.want("await_opponent_sync", "opponent_moved")
	b.move("e2e4")
	b.report(nil)
	for _, m := range [][2]string{{"e7e5", "d1h5"}, {"b8c6", "f1c4"}, {"g8f6", "h5f7"}} {
		b.want("await_player", "your_turn")
		b.move(m[0])
		b.press()
		b.want("await_opponent_sync", "opponent_moved")
		b.move(m[1])
		b.report(nil)
	}
	b.want("game_over", "lose")
	if b.last.Anim != "" || b.led("e8") != ledRed {
		t.Errorf("%s", b.raw)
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
			b.start("two_player", "")
			for _, m := range strings.Fields(c.moves) {
				if m == "e5d6" { // take the captured pawn away as well
					b.move("e5d6")
					b.report(nil)
					if b.led("d5") != ledRed {
						t.Errorf("no light on the pawn to remove: %v", b.last.LEDs)
					}
					b.press()
					b.want("await_player", "not_finished")
					b.lift("d5")
					b.press()
				} else {
					b.move(m)
					b.press()
				}
				if got := b.moves(); !strings.HasSuffix(got, m) {
					t.Fatalf("%s not accepted, game is %q, %v", m, got, b.voice())
				}
				b.wantSame()
			}
		})
	}
}

func TestCastlingWithoutTheRook(t *testing.T) {
	b := newBoard(t)
	b.start("two_player", "")
	b.play("e2e4 e7e5 g1f3 g8f6 f1c4 f8c5")
	b.place("g1", b.lift("e1"))
	b.press()
	b.want("await_player", "not_finished")
	if b.led("h1") != ledAmber || b.led("f1") != ledAmber+" blink" {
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
	b.start("two_player", "")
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
	if !b.last.Commit || len(b.last.LEDs) != 0 {
		t.Errorf("not cleared: %s", b.raw)
	}
	b.wantSame()
}

func TestCheck(t *testing.T) {
	b := newBoard(t)
	b.start("two_player", "")
	b.play("e2e4 f7f6")
	b.move("d1h5")
	b.press()
	b.want("await_player", "check")
	if b.led("e8") != "#FF0000" {
		t.Errorf("king not lit: %v", b.last.LEDs)
	}
	b.move("a7a6")
	b.press()
	b.want("await_player", "illegal_move", "check")
	b.move("a6a7")
	b.play("g7g6 h5g6 h7g6")
	b.wantSame()
}

func TestCaptureNeedsMoreThanOccupancy(t *testing.T) {
	b := newBoard(t)
	b.start("two_player", "")
	b.play("e2e4 d7d5")

	// Holding the capturing pawn looks like exd5 to the sensors.
	p := b.lift("e4")
	b.press()
	b.want("await_player", "not_finished")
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
	b.start("vs_ai", "white")
	b.move("e2e4")
	b.press()
	b.move("d7d5")
	b.report(nil)
	b.move("e4d5")
	b.press()
	b.want("await_opponent_sync", "opponent_moved")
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

// A reboot empties the board's event buffer; the backend must remember the rest.
func TestOpponentCaptureAcrossReconnects(t *testing.T) {
	for _, reboot := range []bool{false, true} {
		b := newBoard(t)
		b.ai.moves = strings.Fields("d7d5 d8d5")
		b.start("vs_ai", "white")
		b.move("e2e4")
		b.press()
		b.move("d7d5")
		b.report(nil)
		b.move("e4d5")
		b.press()
		b.lift("d5")
		b.report(nil)
		q := b.lift("d8")
		if reboot {
			b.reboot()
			b.want("menu", "hello", "resume_ask", "pick_by_piece", "menu_resume")
			b.press()
			b.want("await_opponent_sync", "opponent_moved")
		} else {
			b.hello(protocol.ReasonResync)
			b.want("await_opponent_sync")
		}
		b.place("d5", q)
		b.report(nil)
		b.want("await_player", "your_turn")
		b.wantSame()
	}
}

// The capture happens while the board is offline: the backend sees it only afterwards.
func TestCaptureWhileOffline(t *testing.T) {
	b := newBoard(t)
	b.start("two_player", "")
	b.play("e2e4 d7d5")
	b.lift("d5")
	b.place("d5", b.lift("e4"))
	b.hello(protocol.ReasonResync)
	b.want("await_player")
	b.press()
	if b.moves() != "e2e4 d7d5 e4d5" {
		t.Errorf("%s %v", b.moves(), b.voice())
	}
	b.wantSame()
}

// The response that commits the player's capture on d5 is lost and the board resyncs. Its
// old lift and place on d5 must not count as making the opponent's recapture there.
func TestLostCommitThenResync(t *testing.T) {
	b := newBoard(t)
	b.ai.moves = strings.Fields("d7d5 d8d5")
	b.start("vs_ai", "white")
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
	b.start("vs_ai", "white")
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
	b.start("vs_ai", "white")
	b.playVsAI(toPromotion)
	b.ai.moves = []string{"g8f6"}
	b.lift("b8") // axb8=Q, placing the pawn first
	b.place("b8", b.lift("a7"))
	b.press()
	b.want("await_opponent_sync", "promote_queen", "opponent_moved")
	b.lift("b8")
	b.report(nil)
	b.want("await_opponent_sync")
	if b.led("b8") != ledGreen {
		t.Errorf("no light where the queen goes: %v", b.last.LEDs)
	}
	b.place("b8", chess.WhiteQueen)
	b.report(nil)
	b.want("await_opponent_sync")
	b.move("g8f6")
	b.report(nil)
	b.want("await_player", "your_turn")
	b.wantSame()
}

func TestPromotedPieceIsCapturedAfterTheSwap(t *testing.T) {
	b := newBoard(t)
	b.start("vs_ai", "white")
	b.playVsAI(toPromotion)
	b.ai.moves = []string{"a8b8"}
	b.lift("b8")
	b.place("b8", b.lift("a7"))
	b.press()
	b.lift("b8")
	b.place("b8", chess.WhiteQueen) // the swap must not count as the capture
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
	b.start("vs_ai", "white")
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
	b.hold() // the menu works meanwhile
	b.want("menu", "pick_by_button", "menu_back")
	b.hold()
	b.want("await_opponent_sync", "opponent_moved")
}

func TestUndo(t *testing.T) {
	line := func(moves string) *rules.Line {
		l, err := rules.Replay(strings.Fields(moves))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	t.Run("two captures on the same square", func(t *testing.T) {
		b := newBoard(t)
		b.start("vs_ai", "white")
		b.playVsAI("e2e4 d7d5")
		b.playVsAI("e4d5 d8d5")
		b.hold()
		b.choose("menu_undo")
		b.want("out_of_sync", "undo_done")
		if b.led("d5") != ledAmber || b.led("d8") != ledAmber+" blink" {
			t.Errorf("%v", b.last.LEDs)
		}
		// Putting the captured pawn on the queen's square must not pass as "done".
		q := b.lift("d5")
		b.place("d8", q)
		b.report(nil)
		if b.led("d5") != ledGreen+" blink" {
			t.Errorf("%v", b.last.LEDs)
		}
		b.place("d5", chess.WhitePawn)
		b.report(nil)
		b.want("out_of_sync")
		b.undoPhysically(line("e2e4 d7d5"), "e4d5")
		b.want("await_player", "your_turn")
		b.wantSame()
		if b.moves() != "e2e4 d7d5" {
			t.Error(b.moves())
		}
	})
	t.Run("before the opponent's move was made", func(t *testing.T) {
		b := newBoard(t)
		b.start("vs_ai", "white")
		b.move("e2e4")
		b.press()
		b.want("await_opponent_sync", "opponent_moved")
		b.hold()
		b.choose("menu_undo")
		b.move("e4e2")
		b.report(nil)
		b.want("await_player", "your_turn")
		b.wantSame()
	})
	t.Run("nothing to take back", func(t *testing.T) {
		b := newBoard(t)
		b.ai.moves = []string{"e2e4"}
		b.start("vs_ai", "black")
		b.move("e2e4")
		b.report(nil)
		b.hold()
		b.choose("menu_undo")
		b.want("await_player")
		if b.moves() != "e2e4" {
			t.Error(b.moves())
		}
	})
	t.Run("every kind of move, back to the start", func(t *testing.T) {
		for _, moves := range []string{
			"e2e4 d7d5 g1f3 c8g4 f1e2 b8c6 e1g1 d8d7 h2h3 e8c8",
			"e2e4 a7a6 e4e5 d7d5 e5d6 c7d6",
			"a2a4 b7b5 a4b5 a7a6 b5a6 c8b7 a6b7 g8f6 b7a8q",
		} {
			b := newBoard(t)
			b.start("two_player", "")
			played := strings.Fields(moves)
			for _, m := range played {
				b.move(m)
				if m == "e5d6" {
					b.lift("d5")
				}
				b.press()
			}
			for i := len(played) - 1; i >= 0; i-- {
				b.hold()
				b.choose("menu_undo")
				b.undoPhysically(line(strings.Join(played[:i], " ")), played[i])
				b.want("await_player", "your_turn")
				b.wantSame()
			}
		}
	})
}

func TestMenuKeepsTheMoveInProgress(t *testing.T) {
	b := newBoard(t)
	b.start("two_player", "")
	b.play("e2e4 d7d5")
	b.lift("d5")
	b.report(nil)
	b.hold()
	b.want("menu", "pick_by_button", "menu_back")
	b.press()
	b.want("menu", "menu_undo")
	b.choose("menu_back")
	b.want("await_player")
	b.place("d5", b.lift("e4"))
	b.press()
	if !strings.HasSuffix(b.moves(), "e4d5") {
		t.Error(b.moves())
	}
}

func TestHint(t *testing.T) {
	b := newBoard(t)
	b.start("vs_ai", "white")
	b.ai.hint = "g1f3"
	b.hold()
	b.choose("menu_hint")
	b.want("await_player")
	if b.led("g1") != "#0080FF blink" || b.led("f3") != "#0080FF blink" {
		t.Errorf("%v", b.last.LEDs)
	}
}

func TestResignAndNewGame(t *testing.T) {
	b := newBoard(t)
	b.start("vs_ai", "white")
	b.hold()
	b.choose("menu_resign")
	b.want("menu", "confirm_ask", "menu_back")
	b.hold() // held once too often: nothing happens
	b.want("await_player")
	b.hold()
	b.choose("menu_resign")
	b.choose("menu_resign")
	b.want("game_over", "resigned")
	b.press()
	b.want("menu", "pick_by_piece", "menu_mode_vs_ai")
	b.choose("menu_mode_two_player")
	b.tokenHome()
	b.report(nil)
	b.press()
	b.want("await_player")
	b.hold()
	b.choose("menu_new_game")
	b.choose("menu_new_game")
	b.want("menu", "pick_by_piece", "menu_mode_vs_ai")
}

func TestGrandparentHelpsOneSide(t *testing.T) {
	b := newBoard(t)
	b.start("grandparent", "white")
	p := b.lift("g1")
	b.report(nil)
	if b.led("f3") != ledGreen {
		t.Errorf("white gets help: %v", b.last.LEDs)
	}
	b.place("g1", p)
	b.play("e2e4")
	b.lift("g8")
	b.report(nil)
	if b.led("f6") != "" || b.led("g8") != "#FFFFFF" {
		t.Errorf("black gets none: %v", b.last.LEDs)
	}
}

func TestDraws(t *testing.T) {
	b := newBoard(t)
	b.start("two_player", "")
	b.play("g1f3 g8f6 f3g1 f6g8 g1f3 g8f6 f3g1")
	b.move("f6g8")
	b.press()
	b.want("game_over", "draw")
	if r := b.state().Game.Reason; r != rules.Repetition {
		t.Error(r)
	}
}

func TestResume(t *testing.T) {
	b := newBoard(t)
	b.ai.moves = []string{"e7e5"}
	b.start("vs_ai", "white")
	b.move("e2e4")
	b.press()
	b.move("e7e5")
	b.report(nil)

	// Power cut, and somebody knocked a piece off meanwhile.
	delete(b.pieces, sq("a2"))
	b.reboot()
	b.want("menu", "hello", "resume_ask", "pick_by_piece", "menu_resume")
	b.press()
	b.want("out_of_sync", "out_of_sync")
	if b.led("a2") != ledGreen {
		t.Errorf("%v", b.last.LEDs)
	}
	b.place("a2", chess.WhitePawn)
	b.report(nil)
	b.want("await_player", "your_turn")
	b.wantSame()

	b.reboot()
	b.press()
	b.want("await_player")
	b.reboot()
	b.choose("menu_new_game")
	b.want("menu", "pick_by_piece", "menu_mode_vs_ai")
}

func TestResyncStaysOnTheSameScreen(t *testing.T) {
	b := newBoard(t)
	b.start("two_player", "")
	b.play("e2e4")
	b.hello(protocol.ReasonResync)
	b.want("await_player")
	b.wantSame()
	b.hold()
	b.hello(protocol.ReasonResync)
	b.want("menu")
	b.press()
	b.hold()
	b.want("out_of_sync", "undo_done")
}

func TestIdempotency(t *testing.T) {
	b := newBoard(t)
	b.hello(protocol.ReasonBoot)
	req := b.request(&protocol.Input{Src: "knob", Event: "rotate", Delta: 1})
	_, first := b.post("/v1/report", req)
	code, again := b.post("/v1/report", req)
	if code != 200 || string(first) != string(again) || b.state().Menu.Idx != 1 {
		t.Errorf("replay: %d %s", code, again)
	}
	b.rotate(1)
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
	b.start("vs_ai", "white")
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
		{"voice", "/v1/voice/v_1", "sim-1", "dev", "", 404},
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

func TestPieceMenu(t *testing.T) {
	b := newBoard(t)
	b.hello(protocol.ReasonBoot)
	if b.led("b4") != ledGreen+" blink" || b.led("d4") != "#0080FF" || b.led("f4") != ledAmber {
		t.Errorf("%v", b.last.LEDs)
	}
	p := b.lift("e2")
	b.report(nil)
	b.want("menu")
	b.place("e4", p) // not a lit square
	b.report(nil)
	b.want("menu")
	b.place("f4", b.lift("e4"))
	b.report(nil)
	b.want("menu", "menu_mode_grandparent")
	b.place("b4", b.lift("f4")) // changes their mind
	b.report(nil)
	b.want("menu", "menu_mode_vs_ai")
	b.press()
	b.want("menu", "menu_level_easy")
	if b.led("b4") != "" || b.led("b5") == "" {
		t.Errorf("the next menu must use empty squares: %v", b.last.LEDs)
	}
	b.place("f5", b.lift("b4")) // placed and pressed before the next request
	b.press()
	b.want("menu", "menu_side_white")
	if b.state().Draft.Level != 2 {
		t.Errorf("%+v", b.state().Draft)
	}
	b.hold()
	b.want("menu", "menu_level_easy")
	b.hold()
	b.want("menu", "menu_mode_vs_ai")
}

// After a game the pieces stand anywhere, also where the options usually are.
func TestPieceMenuOnAFullBoard(t *testing.T) {
	b := newBoard(t)
	b.pieces = map[protocol.Square]chess.Piece{}
	for s := protocol.Square(8); s < 40; s++ {
		b.pieces[s] = chess.WhitePawn
	}
	b.hello(protocol.ReasonBoot)
	if len(b.last.LEDs) != 3 {
		t.Fatalf("%v", b.last.LEDs)
	}
	for _, l := range b.last.LEDs {
		if b.occ().Has(l.Sq) {
			t.Errorf("option on the occupied square %v", l.Sq)
		}
	}
	b.choose("menu_mode_grandparent")
	b.want("menu", "menu_side_white")
}

func TestChangingOnesMindAtTheResumePrompt(t *testing.T) {
	b := newBoard(t)
	b.start("two_player", "")
	b.play("e2e4")
	b.reboot()
	b.pick("menu_new_game")
	b.pick("menu_resume")
	b.press()
	b.want("out_of_sync", "out_of_sync") // the piece used to choose has to go back
	b.tokenHome()
	b.report(nil)
	b.want("await_player", "your_turn")
	b.wantSame()
}

func TestMovingAPieceClosesTheGameMenu(t *testing.T) {
	b := newBoard(t)
	b.start("two_player", "")
	b.hold() // leaned on the button
	b.press()
	b.want("menu", "menu_undo")
	b.move("e2e4")
	b.want("await_player")
	b.press()
	if b.moves() != "e2e4" {
		t.Error(b.moves())
	}
}

func TestKnobStillWorks(t *testing.T) {
	b := newBoard(t)
	b.hello(protocol.ReasonBoot)
	b.rotate(1)
	b.want("menu", "menu_mode_two_player")
	b.knob()
	b.press()
	b.want("await_player")
	b.knob()
	b.rotate(-1)
	b.want("menu", "menu_new_game")
	b.report(&protocol.Input{Src: "knob", Event: "long"})
	b.want("await_player")
}

// Plays random games with everything a child does in between: hesitating, wrong moves,
// undo, reboots, lost connections. The real pieces must match the game at every turn.
func TestRandomGames(t *testing.T) {
	for g := range 40 {
		t.Run(strconv.Itoa(g), func(t *testing.T) {
			t.Parallel()
			b := newBoard(t)
			mode := []string{game.ModeVsAI, game.ModeVsAI, game.ModeTwoPlayer}[g%3]
			b.start(mode, []string{"white", "black"}[g%2])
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
	var legal []string
	for _, m := range l.Legal() {
		if !m.Promotion || strings.HasSuffix(m.UCI, "q") {
			legal = append(legal, m.UCI)
		}
	}
	uci := legal[rand.IntN(len(legal))]
	occupied := b.occ().Squares()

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
		b.reboot()
		b.press()
		return
	case 3:
		b.hello(protocol.ReasonResync)
		return
	case 4:
		b.undoRandom(l)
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
	if m := b.state().Steps[0]; !m.Capture && len(m.Extra) == 1 {
		b.lift(m.Extra[0].String())
	}
	b.move(uci)
	b.report(nil)
}

func (b *board) undoRandom(l *rules.Line) {
	b.t.Helper()
	b.hold()
	b.choose("menu_undo")
	all := strings.Fields(strings.Join(b.allMoves(l), " "))
	for i := len(all) - 1; i >= len(b.state().Game.Moves); i-- {
		before, _ := rules.Replay(all[:i])
		b.undoPhysically(before, all[i])
	}
	b.wantSame()
}

func (b *board) allMoves(l *rules.Line) []string {
	var out []string
	for c := l; c.Len() > 0; {
		out = append(out, c.Pop().UCI)
	}
	slices.Reverse(out)
	return out
}

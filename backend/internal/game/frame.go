package game

import (
	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

// LED colors, one meaning each. docs/led-colors.md explains them: keep both in sync.
const (
	white  = "#FFFFFF" // press the white button
	yellow = "#FFBE00" // your turn; also the smile after a win
	green  = "#00FF00" // a piece can go here
	blue   = "#0080FF" // move this piece: the opponent's move
	red    = "#FF0000" // careful: wrong, take it away, king in check

	// softYellow marks the pieces that can save the king.
	softYellow = "#664C00"
)

// smile is what the board shows after a win, seen from the buttons.
var smile = [8]string{
	"..####..",
	".#....#.",
	"#.#..#.#",
	"#......#",
	"#.#..#.#",
	"#..##..#",
	".#....#.",
	"..####..",
}

// draw is the face for a game without a winner.
var draw = [8]string{
	"..####..",
	".#....#.",
	"#.#..#.#",
	"#......#",
	"#.####.#",
	"#......#",
	".#....#.",
	"..####..",
}

// frame is a full LED frame: one LED per square, the last write wins.
type frame struct{ leds []protocol.LED }

func (f *frame) set(sq protocol.Square, color string, blink bool) {
	fx := ""
	if blink {
		fx = protocol.FXBlink
	}
	f.setFX(sq, color, fx)
}

func (f *frame) setFX(sq protocol.Square, color, fx string) {
	l := protocol.LED{Sq: sq, C: color, FX: fx}
	for i := range f.leds {
		if f.leds[i].Sq == sq {
			f.leds[i] = l
			return
		}
	}
	f.leds = append(f.leds, l)
}

// diff guides the board to target: green = piece missing, red = should be empty.
func (f *frame) diff(occ, target protocol.Occ) {
	for _, sq := range (target &^ occ).Squares() {
		f.set(sq, green, false)
	}
	for _, sq := range (occ &^ target).Squares() {
		f.set(sq, red, true)
	}
}

func (t *turn) protocolState() string {
	switch {
	case t.Phase == PhaseFree:
		return protocol.StateFreePlay
	case t.Phase == PhaseSetup:
		return protocol.StateSetup
	case t.Phase == PhaseSide:
		return protocol.StateChooseSide
	case t.Phase == PhaseOver:
		return protocol.StateGameOver
	case t.Tidying && t.Restore:
		return protocol.StateOutOfSync
	case t.Tidying:
		return protocol.StateSetup
	case t.Swap != nil:
		return protocol.StatePromote
	case t.Step != nil:
		if t.Stray {
			return protocol.StateOutOfSync
		}
		return protocol.StateAwaitOpponentSync
	case t.opponentToMove():
		return protocol.StateOpponentThinking
	}
	return protocol.StateAwaitPlayer
}

// frame computes the LEDs from the state alone, so every response carries the full
// picture no matter which request asked for it.
func (t *turn) frame() []protocol.LED {
	f := &frame{leds: []protocol.LED{}}
	switch t.protocolState() {
	case protocol.StateSetup:
		f.diff(t.occ, protocol.StartOcc)
	case protocol.StateChooseSide:
		for sq := range protocol.Square(16) { // where white stands
			f.set(sq, white, false)
		}
	case protocol.StateGameOver:
		t.resultFrame(f)
	case protocol.StatePromote: // the pawn goes, the queen comes
		if t.occ.Has(*t.Swap) {
			f.set(*t.Swap, red, true)
		} else {
			f.set(*t.Swap, green, false)
		}
	case protocol.StateAwaitOpponentSync, protocol.StateOutOfSync:
		if t.Tidying {
			f.diff(t.occ, t.target())
		} else {
			t.stepFrame(f)
		}
	case protocol.StateAwaitPlayer:
		t.playerFrame(f)
	}
	return f.leds
}

func (t *turn) resultFrame(f *frame) {
	face := func(rows [8]string) {
		for sq := range protocol.Square(64) {
			if rows[7-sq/8][sq%8] == '#' {
				f.set(t.turnedSq(sq), yellow, false)
			}
		}
	}
	switch {
	case t.Game.Result == ResultDraw:
		face(draw)
	case t.Game.Result == ResultWin && t.Game.Mode == ModeVsAI:
		face(smile)
	case t.Game.Result == ResultWin: // two people: whose pieces have won?
		for _, sq := range t.occ.Squares() {
			if t.line.ColorAt(sq) != t.Game.Loser {
				f.set(sq, yellow, false)
			}
		}
		fallthrough
	default:
		f.set(t.line.King(t.Game.Loser), red, false)
	}
}

// stepTrail shows the way of the opponent's move until the player picks the piece up.
func (t *turn) stepTrail() *protocol.Trail {
	st := t.Step
	if t.Stray || t.Tidying || !t.occ.Has(st.From) || st.Capture && lastIndex(t.events, st.To, protocol.Lift) < 0 {
		return nil
	}
	return &protocol.Trail{Path: rules.Path(st.From, st.To), C: blue}
}

// stepFrame shows the opponent's move, one action at a time.
func (t *turn) stepFrame(f *frame) {
	st := t.Step
	if t.Stray {
		f.diff(t.occ, st.Expected)
		return
	}
	switch {
	case st.Capture && lastIndex(t.events, st.To, protocol.Lift) < 0:
		f.set(st.From, blue, false)
		f.set(st.To, red, true) // take this one away first
	case len(st.Extra) == 1 && t.occ.Has(st.Extra[0]): // en passant
		f.set(st.From, blue, false)
		f.set(st.To, blue, true)
		f.set(st.Extra[0], red, true)
	case len(st.Extra) == 2 && !t.occ.Has(st.From) && t.occ.Has(st.To): // castling, king done
		f.set(st.Extra[0], blue, false)
		f.set(st.Extra[1], blue, true)
	default:
		f.set(st.From, blue, false)
		f.set(st.To, blue, true)
	}

	// The player's own last move: a pawn being swapped for a queen, or a takeback.
	theirs := touches(st.From, st.To, st.Extra)
	if m := t.ownMove(); m != nil && moveTouches(*m)&theirs == 0 {
		if t.occ.Has(m.From) {
			before := t.line.At(t.line.Len() - 2).Occ()
			mask := moveTouches(*m)
			f.diff(t.occ&mask, before&mask)
		} else if !t.occ.Has(m.To) {
			f.set(m.To, green, false)
		}
	}
}

func (t *turn) playerFrame(f *frame) {
	if t.occ != t.Base && !t.Illegal {
		if m := t.findMove(); m != nil { // waits for the button
			f.setFX(m.To, white, protocol.FXBreathe)
			return
		}
	}
	if t.line.InCheck() {
		f.set(t.line.King(t.line.Turn()), red, false)
	}
	if t.Illegal {
		f.diff(t.occ, t.Base)
		if t.IllegalSq != nil {
			f.set(*t.IllegalSq, red, true)
		}
		return
	}
	legal := t.line.Legal()
	switch {
	case t.occ != t.Base || t.Hint != nil:
	case t.line.InCheck():
		king := t.line.King(t.line.Turn())
		for _, m := range legal {
			if m.From != king {
				f.set(m.From, softYellow, false)
			}
		}
	default:
		for _, sq := range t.occ.Squares() {
			if t.line.ColorAt(sq) == t.line.Turn() {
				f.setFX(sq, yellow, protocol.FXGlow)
			}
		}
	}
	if m := t.halfDone(legal); m != nil {
		// Castling: the rook's squares. En passant: the pawn to take away.
		if m.Castle {
			f.set(m.Extra[0], blue, false)
			f.set(m.Extra[1], blue, true)
		} else {
			f.set(m.Extra[0], red, true)
		}
		return
	}
	if sq, ok := t.inHand(); ok && !t.putDown(sq, legal) {
		for _, m := range legal {
			if m.From == sq {
				f.set(m.To, green, false)
			}
		}
	}
	for _, sq := range (t.Missing &^ t.occ).Squares() {
		f.set(sq, green, false)
	}
	if t.Hint != nil {
		f.set(t.Hint.From, blue, !t.Hint.ShowTo)
		if t.Hint.ShowTo {
			f.set(t.Hint.To, blue, true)
		}
	}
}

// putDown reports whether the piece from sq stands somewhere else again. After a capture
// only the events show that.
func (t *turn) putDown(sq protocol.Square, legal []rules.Move) bool {
	if t.occ&^t.Base != 0 {
		return true
	}
	for _, m := range legal {
		if m.From == sq && landed(t.events, sq, m.To) {
			return true
		}
	}
	return false
}

// inHand is the player's own piece that was picked up last and is still missing.
func (t *turn) inHand() (protocol.Square, bool) {
	for i := len(t.events) - 1; i >= 0; i-- {
		e := t.events[i]
		if e.Op == protocol.Lift && t.Base.Has(e.Sq) && !t.occ.Has(e.Sq) && t.line.ColorAt(e.Sq) == t.line.Turn() {
			return e.Sq, true
		}
	}
	return 0, false
}

func (t *turn) gameInfo() *protocol.Game {
	if t.Game == nil || t.Game.Result != "" {
		return nil
	}
	side := t.Game.Side
	if t.Game.Mode == ModeTwoPlayer {
		side = t.line.Turn()
	}
	return &protocol.Game{ID: t.Game.ID, FEN: t.line.FEN(), Side: side, Mode: t.Game.Mode, Level: t.Game.Level, Flip: t.Flip}
}

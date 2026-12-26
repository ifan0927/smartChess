package game

import (
	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

// LED colors.
const (
	amber  = "#FFB000" // the opponent's move
	green  = "#00FF00" // put a piece here, legal target
	red    = "#FF0000" // take this piece away
	white  = "#FFFFFF" // the piece in the player's hand
	blue   = "#0080FF" // hint
	purple = "#A000FF" // menus only
	pink   = "#FF2080" // menus only
)

// frame is a full LED frame: one LED per square, the last write wins.
type frame struct{ leds []protocol.LED }

func (f *frame) set(sq protocol.Square, color string, blink bool) {
	l := protocol.LED{Sq: sq, C: color}
	if blink {
		l.FX = "blink"
	}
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
	case t.Menu != nil:
		return protocol.StateMenu
	case t.Phase == PhaseSetup:
		return protocol.StateSetup
	case t.Phase == PhaseOver:
		return protocol.StateGameOver
	case len(t.Steps) > 0:
		if t.Stray || t.Steps[0].Kind != StepOpponent {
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
	case protocol.StateMenu:
		t.menuFrame(f)
	case protocol.StateSetup:
		if t.occ == protocol.StartOcc {
			for _, sq := range protocol.StartOcc.Squares() {
				f.set(sq, green, false)
			}
		}
		f.diff(t.occ, protocol.StartOcc)
	case protocol.StateGameOver:
		t.overFrame(f)
	case protocol.StateAwaitOpponentSync, protocol.StateOutOfSync:
		t.stepFrame(f)
	case protocol.StateAwaitPlayer:
		t.playerFrame(f)
	}
	return f.leds
}

func (t *turn) stepFrame(f *frame) {
	st := t.Steps[0]
	if t.Stray {
		f.diff(t.occ, st.Expected)
		return
	}
	f.set(st.From, amber, false)
	f.set(st.To, amber, true)
	for _, sq := range st.Extra {
		if st.Expected.Has(sq) {
			f.set(sq, amber, true)
		} else {
			f.set(sq, red, true)
		}
	}
	if st.Kind == StepUndo && st.Capture && (!t.occ.Has(st.From) || t.occ.Has(st.To)) {
		f.set(st.From, green, true) // now bring the captured piece back
	}
	if t.Swap != nil && !t.occ.Has(*t.Swap) && st.touches()&t.Swap.Bit() == 0 {
		f.set(*t.Swap, green, false) // the new queen goes here
	}
}

func (t *turn) playerFrame(f *frame) {
	if t.line.InCheck() {
		f.set(t.line.King(t.line.Turn()), red, false)
	}
	if t.Hint != nil {
		f.set(t.Hint.From, blue, true)
		f.set(t.Hint.To, blue, true)
	}
	if t.Illegal {
		f.diff(t.occ, t.Base)
		if t.IllegalSq != nil {
			f.set(*t.IllegalSq, red, true)
		}
		return
	}
	legal := t.line.Legal()
	if m := t.halfDone(legal); m != nil {
		// Castling: the rook's squares. En passant: the pawn to take away.
		if m.Castle {
			f.set(m.Extra[0], amber, false)
			f.set(m.Extra[1], amber, true)
		} else {
			f.set(m.Extra[0], red, true)
		}
		return
	}
	if sq, ok := t.inHand(); ok {
		f.set(sq, white, false)
		if t.showsTargets() {
			for _, m := range legal {
				if m.From == sq {
					f.set(m.To, green, false)
				}
			}
		}
	}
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

// showsTargets: legal squares light up for both players, or for the assisted side only.
func (t *turn) showsTargets() bool {
	return t.Game.Mode == ModeTwoPlayer || t.Game.Mode == ModeGrandparent && t.line.Turn() == t.Game.Side
}

func (t *turn) overFrame(f *frame) {
	for _, c := range []string{rules.White, rules.Black} {
		color := amber
		switch t.Game.Loser {
		case c:
			color = red
		case rules.Other(c):
			color = green
		}
		f.set(t.line.King(c), color, true)
	}
}

func (t *turn) gameInfo() *protocol.Game {
	if t.Game == nil || t.Game.Result != "" {
		return nil
	}
	side := t.Game.Side
	if t.Game.Mode == ModeTwoPlayer {
		side = t.line.Turn()
	}
	return &protocol.Game{ID: t.Game.ID, FEN: t.line.FEN(), Side: side, Mode: t.Game.Mode, Level: t.Game.Level}
}

package game

import (
	"fmt"
	"slices"

	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

// Menus. Options are system voice keys, each shown as one lit square.
//
// The board needs nothing but the pieces and the button:
//   - Piece menus (before a game): put any piece on a lit square, then press.
//   - Button menus (during a game, where the pieces must stay): press for the next
//     option, hold to select it. Moving a piece closes them.
//
// A knob still works in both, for boards that have one.
const (
	menuResume  = "resume"
	menuMode    = "mode"
	menuLevel   = "level"
	menuSide    = "side"
	menuInGame  = "ingame"  // button menu
	menuConfirm = "confirm" // button menu: "are you sure?"
)

var pieceMenus = map[string][]string{
	menuResume: {"menu_resume", "menu_new_game"},
	menuMode:   {"menu_mode_vs_ai", "menu_mode_two_player", "menu_mode_grandparent"},
	menuLevel:  {"menu_level_easy", "menu_level_normal", "menu_level_hard"},
	menuSide:   {"menu_side_white", "menu_side_black"},
}

// optionColors make the options recognisable without the voice. Colors differ within a
// menu and keep their meaning across menus where possible. docs/led-colors.md explains
// them for the printed guide: keep both in sync.
var optionColors = map[string]string{
	// green: go on; also the easiest
	"menu_resume":     green,
	"menu_back":       green,
	"menu_level_easy": green,
	// purple: a new game
	"menu_new_game": purple,
	// blue: the computer
	"menu_mode_vs_ai": blue,
	"menu_hint":       blue,

	"menu_mode_two_player":  amber,
	"menu_mode_grandparent": pink,
	"menu_level_normal":     amber,
	"menu_level_hard":       red,
	"menu_side_white":       white,
	"menu_side_black":       blue,
	"menu_undo":             amber,
	"menu_resign":           red,
}

func (t *turn) menuOptions() []string {
	switch t.Menu.Kind {
	case menuConfirm:
		return []string{"menu_back", t.Menu.Action}
	case menuInGame:
		o := []string{"menu_back"} // first, so holding the button twice changes nothing
		if t.Game.Mode != ModeTwoPlayer && t.line.Turn() == t.Game.Side && len(t.Steps) == 0 {
			o = append(o, "menu_hint")
		}
		return append(o, "menu_undo", "menu_resign", "menu_new_game")
	}
	return pieceMenus[t.Menu.Kind]
}

func (t *turn) usesPieces() bool { return pieceMenus[t.Menu.Kind] != nil }

func (t *turn) openMenu(kind string) { t.showMenu(&Menu{Kind: kind}) }

func (t *turn) showMenu(m *Menu) {
	t.Menu = m
	opts := t.menuOptions()
	if t.usesPieces() {
		m.Squares = freeSquares(t.occ, len(opts))
	} else {
		for i := range opts {
			m.Squares = append(m.Squares, protocol.Square(3*8+i)) // a4, b4, ...
		}
	}
	t.say(opts[0])
}

// freeSquares picks n empty squares for a piece menu: b, d and f of the first rank in
// the middle of the board where all are free, which is always so before a game. With the
// pieces of a finished game still around, any empty squares will do.
func freeSquares(occ protocol.Occ, n int) []protocol.Square {
	ranks := []protocol.Square{3, 4, 2, 5, 1, 6, 0, 7}
	for _, r := range ranks[:4] {
		row := []protocol.Square{r*8 + 1, r*8 + 3, r*8 + 5}[:n]
		if !slices.ContainsFunc(row, occ.Has) {
			return row
		}
	}
	var out []protocol.Square
	for _, r := range ranks {
		for f := protocol.Square(0); f < 8 && len(out) < n; f++ {
			if !occ.Has(r*8 + f) {
				out = append(out, r*8+f)
			}
		}
	}
	return out
}

// toMainMenu drops the current game and starts over with the mode menu.
func (t *turn) toMainMenu() {
	t.Phase, t.Game, t.line = PhaseMenu, nil, nil
	t.clearBoardState()
	t.done()
	t.say("pick_by_piece")
	t.openMenu(menuMode)
}

func (t *turn) closeMenu() error {
	t.Menu = nil
	return t.advance()
}

// onMenu handles an open menu. During a game the events are not committed, so a move in
// progress survives the menu.
func (t *turn) onMenu() error {
	opts := t.menuOptions()
	if len(opts) == 0 || len(t.Menu.Squares) != len(opts) {
		return fmt.Errorf("invalid menu %+v", *t.Menu)
	}
	t.Menu.Idx = min(t.Menu.Idx, len(opts)-1)
	in := t.input
	if t.usesPieces() {
		for i, sq := range t.Menu.Squares {
			if t.occ.Has(sq) && !t.Session.LastOcc.Has(sq) {
				t.Menu.Idx = i
				if in == nil {
					t.voice = []string{opts[i]}
				}
			}
		}
	} else if t.occ != t.Session.LastOcc {
		// The player plays on: the menu was opened by accident or is not wanted any more.
		t.input = nil
		return t.closeMenu()
	}

	switch {
	case in == nil:
		return nil
	case in.Event == "rotate":
		t.moveCursor(opts, in.Delta)
		return nil
	case in.Src == "clock" && !t.usesPieces():
		if in.Event == "long" {
			return t.selectOption(opts[t.Menu.Idx])
		}
		t.moveCursor(opts, 1)
		return nil
	case in.Event == "press":
		return t.selectOption(opts[t.Menu.Idx])
	}
	// Holding goes one level back.
	switch t.Menu.Kind {
	case menuInGame, menuConfirm:
		return t.closeMenu()
	case menuLevel:
		t.openMenu(menuMode)
	case menuSide:
		if t.Draft.Mode == ModeVsAI {
			t.openMenu(menuLevel)
		} else {
			t.openMenu(menuMode)
		}
	}
	return nil
}

func (t *turn) moveCursor(opts []string, by int) {
	n := len(opts)
	t.Menu.Idx = ((t.Menu.Idx+by%n)%n + n) % n
	t.say(opts[t.Menu.Idx])
}

func (t *turn) selectOption(key string) error {
	if t.Menu.Kind == menuInGame && (key == "menu_resign" || key == "menu_new_game") {
		t.say("confirm_ask")
		t.showMenu(&Menu{Kind: menuConfirm, Action: key})
		return nil
	}
	switch key {
	case "menu_resume":
		return t.resume()
	case "menu_new_game":
		t.toMainMenu()
	case "menu_mode_vs_ai":
		t.Draft = Draft{Mode: ModeVsAI}
		t.openMenu(menuLevel)
	case "menu_mode_two_player":
		t.Draft = Draft{Mode: ModeTwoPlayer, Side: rules.White}
		t.startSetup()
	case "menu_mode_grandparent":
		t.Draft = Draft{Mode: ModeGrandparent}
		t.openMenu(menuSide)
	case "menu_level_easy", "menu_level_normal", "menu_level_hard":
		t.Draft.Level = t.Menu.Idx
		t.openMenu(menuSide)
	case "menu_side_white":
		t.Draft.Side = rules.White
		t.startSetup()
	case "menu_side_black":
		t.Draft.Side = rules.Black
		t.startSetup()
	case "menu_hint":
		if err := t.hint(); err != nil {
			return err
		}
		return t.closeMenu()
	case "menu_undo":
		return t.undo()
	case "menu_resign":
		t.resign()
	case "menu_back":
		return t.closeMenu()
	}
	return nil
}

// menuFrame lights every option in its color; the one under the cursor blinks.
func (t *turn) menuFrame(f *frame) {
	for i, o := range t.menuOptions() {
		if i < len(t.Menu.Squares) {
			f.set(t.Menu.Squares[i], optionColors[o], i == t.Menu.Idx)
		}
	}
}

package game

import (
	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

// Menus. Options are system voice keys, shown as a row of LEDs.
const (
	menuResume     = "resume"
	menuMode       = "mode"
	menuLevel      = "level"
	menuSide       = "side"
	menuInGame     = "ingame"
	menuVolume     = "volume"
	menuBrightness = "brightness"
)

var fixedMenus = map[string][]string{
	menuResume: {"menu_resume", "menu_new_game"},
	menuMode:   {"menu_mode_vs_ai", "menu_mode_two_player", "menu_mode_grandparent"},
	menuLevel:  {"menu_level_easy", "menu_level_normal", "menu_level_hard"},
	menuSide:   {"menu_side_white", "menu_side_black"},
}

func (t *turn) menuOptions() []string {
	if o, ok := fixedMenus[t.Menu.Kind]; ok {
		return o
	}
	if t.Menu.Kind != menuInGame {
		return nil // value menus
	}
	var o []string
	if t.Game.Mode != ModeTwoPlayer && t.line.Turn() == t.Game.Side && len(t.Steps) == 0 {
		o = append(o, "menu_hint")
	}
	return append(o, "menu_undo", "menu_resign", "menu_new_game", "menu_volume", "menu_brightness", "menu_back")
}

func (t *turn) openMenu(kind string) {
	t.Menu = &Menu{Kind: kind}
	if o := t.menuOptions(); len(o) > 0 {
		t.say(o[0])
	}
}

// toMainMenu drops the current game and starts over with the mode menu.
func (t *turn) toMainMenu() {
	t.Phase, t.Game, t.line = PhaseMenu, nil, nil
	t.clearBoardState()
	t.done()
	t.openMenu(menuMode)
}

func (t *turn) closeMenu() error {
	t.Menu = nil
	return t.advance()
}

// onMenu handles input while a menu is open. During a game the events are not committed,
// so a move in progress survives the menu.
func (t *turn) onMenu() error {
	in := t.input
	if in == nil {
		return nil
	}
	if t.Menu.Kind == menuVolume || t.Menu.Kind == menuBrightness {
		t.onValueMenu()
		return nil
	}
	opts := t.menuOptions()
	t.Menu.Idx = min(t.Menu.Idx, len(opts)-1)
	switch in.Event {
	case "rotate":
		n := len(opts)
		t.Menu.Idx = ((t.Menu.Idx+in.Delta%n)%n + n) % n
		t.say(opts[t.Menu.Idx])
	case "press":
		return t.selectOption(opts[t.Menu.Idx])
	case "long":
		if in.Src != "knob" {
			return nil
		}
		switch t.Menu.Kind { // one level back
		case menuInGame:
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
	}
	return nil
}

func (t *turn) onValueMenu() {
	if t.input.Event != "rotate" {
		t.openMenu(menuInGame)
		return
	}
	// Bound the delta first: it comes from the wire.
	d := min(max(t.input.Delta, -100), 100)
	if t.Menu.Kind == menuVolume {
		t.Settings.Volume = min(max(t.Settings.Volume+d, 0), 10)
	} else {
		t.Settings.Brightness = min(max(t.Settings.Brightness+10*d, 0), 100)
	}
	t.settings = true
}

func (t *turn) selectOption(key string) error {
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
	case "menu_volume":
		t.openMenu(menuVolume)
	case "menu_brightness":
		t.openMenu(menuBrightness)
	case "menu_back":
		return t.closeMenu()
	}
	return nil
}

// menuFrame shows the options (or a value bar) on rank 4, starting at file a.
func (t *turn) menuFrame(f *frame) {
	const row = protocol.Square(3 * 8)
	bar := func(v, top int) {
		lit := (v*8 + top/2) / top
		for i := range lit {
			f.set(row+protocol.Square(i), green, i == lit-1)
		}
	}
	switch t.Menu.Kind {
	case menuVolume:
		bar(t.Settings.Volume, 10)
	case menuBrightness:
		bar(t.Settings.Brightness, 100)
	default:
		for i := range t.menuOptions() {
			if i == t.Menu.Idx {
				f.set(row+protocol.Square(i), amber, true)
			} else {
				f.set(row+protocol.Square(i), dim, false)
			}
		}
	}
}

package game

import (
	"os"
	"strings"
	"testing"
)

// The printed guide explains the options by color, so no menu may use a color twice and
// the documented table must match.
func TestOptionColors(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/led-colors.md")
	if err != nil {
		t.Fatal(err)
	}
	menus := map[string][]string{
		menuInGame:         {"menu_back", "menu_hint", "menu_undo", "menu_resign", "menu_new_game"},
		"confirm resign":   {"menu_back", "menu_resign"},
		"confirm new game": {"menu_back", "menu_new_game"},
	}
	for kind, opts := range pieceMenus {
		menus[kind] = opts
	}
	for kind, opts := range menus {
		seen := map[string]string{}
		for _, o := range opts {
			c := optionColors[o]
			if c == "" {
				t.Errorf("%s has no color", o)
			}
			if other := seen[c]; other != "" {
				t.Errorf("menu %s: %s and %s are both %s", kind, o, other, c)
			}
			seen[c] = o
			documented := false
			for _, line := range strings.Split(string(doc), "\n") {
				documented = documented || strings.Contains(line, "`"+o+"`") && strings.Contains(line, "`"+c+"`")
			}
			if !documented {
				t.Errorf("docs/led-colors.md does not list %s as %s", o, c)
			}
		}
	}
}

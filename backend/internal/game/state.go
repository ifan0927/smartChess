// Package game is the state machine of one board: menus, setup guidance, move
// detection, the opponent's turn and keeping the physical board in sync.
//
// It has no I/O of its own. State is plain data that the caller loads before and saves
// after every request, so any backend instance can handle the next request.
package game

import (
	"encoding/json"

	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

// Phases of the board. The finer protocol states are derived from the rest of State.
const (
	PhaseMenu  = "menu"  // choosing what to play
	PhaseSetup = "setup" // placing the pieces for a new game
	PhasePlay  = "play"  // a game is running (Menu may be open on top)
	PhaseOver  = "over"  // showing the result
)

// Modes of play.
const (
	ModeVsAI        = "vs_ai"
	ModeTwoPlayer   = "two_player"
	ModeGrandparent = "grandparent"
)

// Results of a finished game, from the point of view of the player at the board.
const (
	ResultWin      = "win"
	ResultLose     = "lose"
	ResultDraw     = "draw"
	ResultResigned = "resigned"
)

// State is everything the backend remembers about one board.
type State struct {
	Settings    protocol.Settings `json:"settings"`
	GameCounter int               `json:"game_counter"`

	Phase string `json:"phase"`
	Menu  *Menu  `json:"menu,omitempty"`
	Draft Draft  `json:"draft"`
	Game  *Game  `json:"game,omitempty"`

	// Base is the last occupancy known to match the game: before Steps, if there are any.
	Base protocol.Occ `json:"base"`
	// Steps are the physical moves the player still has to make for us, in order.
	Steps []Step `json:"steps,omitempty"`
	// Stray is set while pieces that are not part of the current step are out of place.
	Stray bool `json:"stray,omitempty"`
	// Swap is the square of a fresh promotion: the player swaps the pawn for a queen
	// there, which must not count as a stray piece.
	Swap *protocol.Square `json:"swap,omitempty"`
	// Illegal is set after a rejected move, until the wrong piece is picked up again.
	Illegal    bool             `json:"illegal,omitempty"`
	IllegalSq  *protocol.Square `json:"illegal_sq,omitempty"`
	Hint       *Hint            `json:"hint,omitempty"`
	SetupReady bool             `json:"setup_ready,omitempty"`

	Session Session `json:"session"`
}

// Session tracks the board connection.
type Session struct {
	BootID   string          `json:"boot_id"`
	LastSeq  int64           `json:"last_seq"`
	LastResp json.RawMessage `json:"last_resp,omitempty"`
	LastOcc  protocol.Occ    `json:"last_occ"`
	// Pending are the uncommitted events of the last report. The board forgets them when
	// it reboots, so they move to Carry and are put in front of the next reports.
	Pending []protocol.Event `json:"pending,omitempty"`
	Carry   []protocol.Event `json:"carry,omitempty"`
	// Absorbed is the time of the newest committed event. After a resync the board may
	// send committed events again, because it never got that response: SkipTo drops them.
	Absorbed int64 `json:"absorbed,omitempty"`
	SkipTo   int64 `json:"skip_to,omitempty"`
}

// Menu is an open menu.
type Menu struct {
	Kind string `json:"kind"`
	Idx  int    `json:"idx"`
	// Squares shows option i on Squares[i]. They are empty when a piece menu opens.
	Squares []protocol.Square `json:"squares"`
	// Action is the option that a confirm menu asks about.
	Action string `json:"action,omitempty"`
}

// Draft collects the menu choices for the next game.
type Draft struct {
	Mode  string `json:"mode,omitempty"`
	Level int    `json:"level"`
	Side  string `json:"side,omitempty"`
}

// Game is one game. The position is always replayed from Moves.
type Game struct {
	ID     string   `json:"id"`
	Mode   string   `json:"mode"`
	Level  int      `json:"level"`
	Side   string   `json:"side"`
	Moves  []string `json:"moves"` // UCI
	Result string   `json:"result,omitempty"`
	Reason string   `json:"reason,omitempty"` // a rules.End value or "resigned"
	Loser  string   `json:"loser,omitempty"`
}

// Hint is a suggested move.
type Hint struct {
	From protocol.Square `json:"from"`
	To   protocol.Square `json:"to"`
}

// Kinds of steps.
const (
	StepOpponent = "opponent" // the opponent's move
	StepUndo     = "undo"     // a move being taken back
	StepFix      = "fix"      // put everything where it belongs
)

// Step is one change the player makes on the physical board on our behalf.
type Step struct {
	Kind string `json:"kind"`
	// From and To are the squares of the piece to move (undo: already reversed).
	From protocol.Square `json:"from"`
	To   protocol.Square `json:"to"`
	// Extra are the other squares that change: castling rook, en passant victim.
	Extra []protocol.Square `json:"extra,omitempty"`
	// Capture marks moves that swap the piece on a square whose occupancy is the same
	// before and after (To for the opponent's move, From for undo).
	Capture bool `json:"capture,omitempty"`
	// Expected is the occupancy when the step is done.
	Expected protocol.Occ `json:"expected"`
}

// New returns the state of a board that was never used.
func New() *State {
	return &State{
		Settings: protocol.Settings{Volume: 6, Brightness: 40},
		Phase:    PhaseMenu,
	}
}

func opponentStep(m rules.Move, expected protocol.Occ) Step {
	return Step{Kind: StepOpponent, From: m.From, To: m.To, Extra: m.Extra, Capture: m.Capture, Expected: expected}
}

func undoStep(m rules.Move, expected protocol.Occ) Step {
	return Step{Kind: StepUndo, From: m.To, To: m.From, Extra: m.Extra, Capture: m.Capture, Expected: expected}
}

func (s Step) touches() protocol.Occ {
	o := s.From.Bit() | s.To.Bit()
	for _, sq := range s.Extra {
		o |= sq.Bit()
	}
	return o
}

// swapped reports whether the events show the piece exchange of a capture, which the
// occupancy alone cannot: "piece in hand" looks the same as "piece moved".
func (s Step) swapped(events []protocol.Event) bool {
	if !s.Capture {
		return true
	}
	if s.Kind == StepUndo {
		// The capturing piece left the square and the captured one came back.
		return lastIndex(events, s.From, protocol.Place) > firstIndex(events, s.From, protocol.Lift) &&
			firstIndex(events, s.From, protocol.Lift) >= 0
	}
	return landed(events, s.From, s.To)
}

// landed reports whether something was put on to after from was picked up.
func landed(events []protocol.Event, from, to protocol.Square) bool {
	lift := lastIndex(events, from, protocol.Lift)
	return lift >= 0 && lastIndex(events, to, protocol.Place) > lift
}

func firstIndex(events []protocol.Event, sq protocol.Square, op string) int {
	for i, e := range events {
		if e.Sq == sq && e.Op == op {
			return i
		}
	}
	return -1
}

func lastIndex(events []protocol.Event, sq protocol.Square, op string) int {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Sq == sq && events[i].Op == op {
			return i
		}
	}
	return -1
}

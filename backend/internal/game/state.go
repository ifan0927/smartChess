// Package game is the state machine of one board: setup guidance, move detection, the
// opponent's turn, help, takebacks and keeping the physical board in sync.
//
// The player has the pieces and two buttons: confirm (white) and choose (black). There are no
// menus: who to play against is chosen outside the board (SelectOpponent), which side white
// stands on with the choose button, everything else follows from the pieces.
//
// The player always sits at the buttons, next to rank 1 of the board. If white stands on the
// far side (Flip), the board's a1 is h8 of the game: squares are turned when a request comes
// in and when the response goes out, everything in between is in squares of the game.
//
// It has no I/O of its own. State is plain data that the caller loads before and saves
// after every request, so any backend instance can handle the next request.
package game

import (
	"cmp"
	"encoding/json"
	"time"

	"github.com/ifan0927/smartchess/backend/internal/engine"
	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

// Phases of the board. The finer protocol states are derived from the rest of State.
const (
	PhaseSetup = "setup" // placing the pieces for a new game
	PhaseSide  = "side"  // all pieces are there: where is white?
	PhasePlay  = "play"  // a game is running
	PhaseOver  = "over"  // showing the result
	PhaseFree  = "free"  // two people play on their own, the board only makes light effects
)

// Modes of play.
const (
	ModeVsAI      = "vs_ai"
	ModeTwoPlayer = "two_player"
	ModeFree      = "free"
)

// Opponents, one per character card.
const (
	OpponentBeginner = "beginner" // knows the rules, not much more
	OpponentEasy     = "easy"
	OpponentStrong   = "strong"
	OpponentFamily   = "family" // two people at the board, who still learn the rules
	OpponentTwo      = "two"    // two people who know them: no help, no judging
)

// Levels are the computer characters in the protocol and in saved games, so the numbers
// stay as they are. How strong they play is Game.Strength.
const (
	LevelEasy     = 0
	LevelStrong   = 1
	LevelBeginner = 2
)

var tiers = [...]engine.Tier{LevelEasy: engine.Easy, LevelStrong: engine.Strong, LevelBeginner: engine.Beginner}

// Steps are the settings of the computer characters, 1 to engine.Steps.
type Steps struct {
	Beginner int `json:"beginner,omitempty"`
	Easy     int `json:"easy,omitempty"`
	Strong   int `json:"strong,omitempty"`
}

// DefaultSteps are a guess, to be tuned with the real player.
var DefaultSteps = Steps{Beginner: 3, Easy: 2, Strong: 1}

// or returns s with its unset (zero) steps taken from def.
func (s Steps) or(def Steps) Steps {
	return Steps{cmp.Or(s.Beginner, def.Beginner), cmp.Or(s.Easy, def.Easy), cmp.Or(s.Strong, def.Strong)}
}

func (s Steps) strength(level int) engine.Strength {
	step := [...]int{LevelEasy: s.Easy, LevelStrong: s.Strong, LevelBeginner: s.Beginner}[level]
	return tiers[level].At(step)
}

var opponents = map[string]struct {
	mode  string
	level int
}{
	OpponentBeginner: {ModeVsAI, LevelBeginner},
	OpponentEasy:     {ModeVsAI, LevelEasy},
	OpponentStrong:   {ModeVsAI, LevelStrong},
	OpponentFamily:   {ModeTwoPlayer, 0},
	OpponentTwo:      {ModeFree, 0},
}

// ValidOpponent reports whether name is one of the opponents.
func ValidOpponent(name string) bool { _, ok := opponents[name]; return ok }

// Results of a finished game, from the point of view of the player at the board.
const (
	ResultWin  = "win"
	ResultLose = "lose"
	ResultDraw = "draw"
)

// State is everything the backend remembers about one board.
type State struct {
	Settings protocol.Settings `json:"settings"`
	// Unsent means that Settings changed since the board last got them.
	Unsent bool `json:"unsent,omitempty"`
	// Steps are the parents' choice for this board. Zero = Machine.Steps.
	Steps       Steps `json:"steps,omitzero"`
	GameCounter int   `json:"game_counter"`

	// Opponent is who the next game is against. It stays until another card is used.
	Opponent string `json:"opponent"`
	// Flip means that the white pieces stand on the far side, away from the buttons.
	Flip bool `json:"flip,omitempty"`
	// Announce is set by a card until the board has played the opponent's greeting.
	Announce bool `json:"announce,omitempty"`

	Phase string `json:"phase"`
	Game  *Game  `json:"game,omitempty"`

	// Base is the last occupancy known to match the game: before Step, if there is one.
	Base protocol.Occ `json:"base"`
	// Step is the opponent's move while the player still has to make it on the board.
	Step *Step `json:"step,omitempty"`
	// Swap is the square of a pawn that has reached the last rank and has to be exchanged
	// for a queen before the game goes on.
	Swap *protocol.Square `json:"swap,omitempty"`
	// Stray is set while pieces that are not part of Step are out of place.
	Stray bool `json:"stray,omitempty"`
	// Illegal is set after a rejected move, until the wrong piece is picked up again.
	Illegal   bool             `json:"illegal,omitempty"`
	IllegalSq *protocol.Square `json:"illegal_sq,omitempty"`
	// Missing are the squares to light after a press while pieces were gone.
	Missing protocol.Occ `json:"missing,omitzero"`
	Hint    *Hint        `json:"hint,omitempty"`
	// Tidying is set while many pieces are off their squares in the middle of a game:
	// somebody packs up or the board fell over. The lights then show the start position,
	// or with Restore the game that was running.
	Tidying bool `json:"tidying,omitempty"`
	Restore bool `json:"restore,omitempty"`

	// ActiveAt is when somebody last touched the board or used a card.
	ActiveAt time.Time `json:"active_at,omitzero"`
	// SettledAt is when the board last went on by itself: a game started, the opponent's
	// move was made, a move was taken back. A press right after it means "done", not "help".
	SettledAt time.Time `json:"settled_at,omitzero"`

	Session Session `json:"session"`
}

// Session tracks the board connection. Its squares are those of the board, never turned.
type Session struct {
	BootID string `json:"boot_id"`
	// SeenAt is when the board sent its last request. During a game it only sends one when
	// something happens, so an old SeenAt does not mean that it is switched off.
	SeenAt   time.Time       `json:"seen_at,omitzero"`
	LastSeq  int64           `json:"last_seq"`
	LastResp json.RawMessage `json:"last_resp,omitempty"`
	LastOcc  protocol.Occ    `json:"last_occ"`
	// Pending are the uncommitted events of the last report. After a resync they move to
	// Carry and are put in front of the next reports.
	Pending []protocol.Event `json:"pending,omitempty"`
	Carry   []protocol.Event `json:"carry,omitempty"`
	// Absorbed is the time of the newest committed event. After a resync the board may
	// send committed events again, because it never got that response: SkipTo drops them.
	Absorbed int64 `json:"absorbed,omitempty"`
	SkipTo   int64 `json:"skip_to,omitempty"`
}

// Game is one game. The position is always replayed from Moves.
type Game struct {
	ID    string `json:"id"`
	Mode  string `json:"mode"`
	Level int    `json:"level"`
	// Strength stays the same for the whole game, whatever happens to the settings.
	Strength engine.Strength `json:"strength,omitempty"`
	Side     string          `json:"side"`
	Moves    []string        `json:"moves"` // UCI
	Result   string          `json:"result,omitempty"`
	Reason   string          `json:"reason,omitempty"` // a rules.End value
	Loser    string          `json:"loser,omitempty"`
}

// who names the opponent of this game, which may differ from State.Opponent: that one is for
// the next game.
func (g *Game) who() string {
	for name, o := range opponents {
		if o.mode == g.Mode && (o.level == g.Level || g.Mode == ModeTwoPlayer) {
			return name
		}
	}
	return OpponentEasy
}

// Hint is a suggested move. The first press shows which piece, the second one also where.
type Hint struct {
	From   protocol.Square `json:"from"`
	To     protocol.Square `json:"to"`
	ShowTo bool            `json:"show_to,omitempty"`
}

// Step is the opponent's move, which the player makes on the physical board.
type Step struct {
	From protocol.Square `json:"from"`
	To   protocol.Square `json:"to"`
	// Extra are the other squares that change: castling rook, en passant victim.
	Extra []protocol.Square `json:"extra,omitempty"`
	// Capture marks moves that swap the piece on To, whose occupancy is the same before
	// and after.
	Capture bool `json:"capture,omitempty"`
	// Expected is the occupancy when the step is done.
	Expected protocol.Occ `json:"expected"`
}

// New returns the state of a board that was never used.
func New() *State {
	return &State{
		Settings: protocol.Settings{Volume: 6, Brightness: 40},
		Opponent: OpponentEasy,
	}
}

// Waiting reports whether nobody has moved a piece in this game yet, not even for the
// computer, so that a new opponent applies at once and the
// player may still choose the other side.
func (s *State) Waiting() bool {
	if s.Phase != PhasePlay || s.Game == nil || len(s.Game.Moves) == 0 {
		return true
	}
	return len(s.Game.Moves) == 1 && s.Step != nil && s.Game.Side == rules.Black && s.turned(s.Session.LastOcc) == s.Base
}

// SelectOpponent is what a character card does. It returns false if the running game goes
// on as it is and the choice only applies to the next one.
func (s *State) SelectOpponent(name string, now time.Time) bool {
	s.Opponent, s.Announce, s.ActiveAt = name, true, now
	return s.Waiting()
}

// ChangeSettings is what the parents' page does. nil and zero steps stay as they are. The
// board gets the volume and brightness with its next response.
func (s *State) ChangeSettings(volume, brightness *int, steps Steps) {
	old := s.Settings
	if volume != nil {
		s.Settings.Volume = *volume
	}
	if brightness != nil {
		s.Settings.Brightness = *brightness
	}
	s.Unsent = s.Unsent || s.Settings != old
	s.Steps = steps.or(s.Steps)
}

// StepsApplyNow reports whether new steps count for the current game: it has no moves yet.
func (s *State) StepsApplyNow() bool {
	return s.Game == nil || s.Game.Result == "" && len(s.Game.Moves) == 0
}

// StepsOf returns the steps that the next game of a board gets.
func (m *Machine) StepsOf(s *State) Steps { return s.Steps.or(m.Steps) }

// turned converts an occupancy between the squares of the board and those of the game.
func (s *State) turned(o protocol.Occ) protocol.Occ {
	if s.Flip {
		return o.Rotate()
	}
	return o
}

// turnedSq converts one square, like turned.
func (s *State) turnedSq(sq protocol.Square) protocol.Square {
	if s.Flip {
		return sq.Rotate()
	}
	return sq
}

func touches(from, to protocol.Square, extra []protocol.Square) protocol.Occ {
	o := from.Bit() | to.Bit()
	for _, sq := range extra {
		o |= sq.Bit()
	}
	return o
}

func moveTouches(m rules.Move) protocol.Occ { return touches(m.From, m.To, m.Extra) }

// landed reports whether something was put on to after from was picked up.
func landed(events []protocol.Event, from, to protocol.Square) bool {
	lift := lastIndex(events, from, protocol.Lift)
	return lift >= 0 && lastIndex(events, to, protocol.Place) > lift
}

func lastIndex(events []protocol.Event, sq protocol.Square, op string) int {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Sq == sq && events[i].Op == op {
			return i
		}
	}
	return -1
}

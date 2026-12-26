package game

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

// Thinker supplies the opponent's moves and hints.
type Thinker interface {
	// Move returns ready=false while the search for the turn identified by key runs.
	Move(ctx context.Context, key, fen string, level int) (move string, ready bool, err error)
	Hint(ctx context.Context, fen string) (string, error)
}

// Machine handles requests against a State.
type Machine struct {
	Thinker Thinker
	PollMS  int
	Now     func() time.Time
}

// maxCarry bounds the events kept across reconnects.
const maxCarry = 256

// turn is the context of one request.
type turn struct {
	*State
	m   *Machine
	ctx context.Context

	occ      protocol.Occ
	events   []protocol.Event // since the last commit, oldest first
	overflow bool
	input    *protocol.Input
	confirm  bool // the button was pressed for the board itself, not for a menu

	line     *rules.Line // the running game, nil without one
	commit   bool
	voice    []string
	anim     string
	poll     int
	settings bool
}

// Hello handles POST /v1/hello. The caller has validated the request.
func (m *Machine) Hello(ctx context.Context, s *State, r *protocol.HelloRequest) (*protocol.Response, error) {
	ses := &s.Session
	resync := r.Reason == protocol.ReasonResync && ses.BootID != ""
	if r.BootID == ses.BootID {
		ses.SkipTo = ses.Absorbed // the board still has its events and sends them again
	} else {
		ses.carryOver(*r.Occ)
		ses.Absorbed, ses.SkipTo = 0, 0
	}
	ses.BootID, ses.LastSeq, ses.LastResp = r.BootID, 0, nil

	t, err := m.newTurn(ctx, s, *r.Occ)
	if err != nil {
		return nil, err
	}
	t.settings = true
	if !resync {
		t.say("hello")
		if s.Phase == PhasePlay {
			t.say("resume_ask", "pick_by_piece")
			t.openMenu(menuResume)
		} else {
			t.toMainMenu()
		}
	}
	if err := t.run(); err != nil {
		return nil, err
	}
	return t.finish(nil), nil
}

// Report handles POST /v1/report. The caller has validated the request.
func (m *Machine) Report(ctx context.Context, s *State, r *protocol.ReportRequest) (json.RawMessage, error) {
	ses := &s.Session
	switch {
	case ses.BootID != r.BootID:
		return nil, &protocol.Error{Status: 409, Code: protocol.CodeNeedHello, Message: "no /hello for boot " + r.BootID}
	case r.Seq == ses.LastSeq && ses.LastResp != nil:
		return ses.LastResp, nil
	case r.Seq <= ses.LastSeq:
		return nil, &protocol.Error{Status: 409, Code: protocol.CodeStaleSeq, Message: fmt.Sprintf("seq %d, last seen %d", r.Seq, ses.LastSeq)}
	}
	t, err := m.newTurn(ctx, s, *r.Occ)
	if err != nil {
		return nil, err
	}
	t.events = append([]protocol.Event{}, ses.Carry...)
	for _, e := range r.Events {
		if e.T == 0 || e.T > ses.SkipTo {
			t.events = append(t.events, e)
		}
	}
	t.overflow, t.input = r.Overflow, r.Input
	if err := t.run(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(t.finish(r.Events))
	if err != nil {
		return nil, err
	}
	ses.LastSeq, ses.LastResp = r.Seq, raw
	return raw, nil
}

// carryOver keeps the uncommitted events and adds what changed while the board was away.
func (s *Session) carryOver(occ protocol.Occ) {
	c := append(s.Carry, s.Pending...)
	for _, sq := range (s.LastOcc &^ occ).Squares() {
		c = append(c, protocol.Event{Sq: sq, Op: protocol.Lift})
	}
	for _, sq := range (occ &^ s.LastOcc).Squares() {
		c = append(c, protocol.Event{Sq: sq, Op: protocol.Place})
	}
	if len(c) > maxCarry {
		c = c[len(c)-maxCarry:]
	}
	s.Carry, s.Pending, s.LastOcc = c, nil, occ
}

func (m *Machine) newTurn(ctx context.Context, s *State, occ protocol.Occ) (*turn, error) {
	t := &turn{State: s, m: m, ctx: ctx, occ: occ, events: s.Session.Carry}
	if s.Game != nil {
		l, err := rules.Replay(s.Game.Moves)
		if err != nil {
			return nil, fmt.Errorf("stored game %s: %w", s.Game.ID, err)
		}
		t.line = l
	}
	return t, nil
}

// finish builds the response and updates the event bookkeeping. sent are the events of
// this request, which the board drops if we commit.
func (t *turn) finish(sent []protocol.Event) *protocol.Response {
	t.Session.LastOcc = t.occ
	if t.commit {
		t.Session.Carry, t.Session.Pending = nil, nil
		if n := len(sent); n > 0 {
			t.Session.Absorbed, t.Session.SkipTo = sent[n-1].T, 0
		}
	} else {
		t.Session.Pending = sent
	}
	r := &protocol.Response{
		State: t.protocolState(), Commit: t.commit, LEDs: t.frame(),
		Anim: t.anim, PollMS: t.poll, Game: t.gameInfo(),
	}
	for _, k := range t.voice {
		r.Voice = append(r.Voice, protocol.Clip{Sys: k})
	}
	if t.settings {
		s := t.Settings
		r.Settings = &s
	}
	return r
}

func (t *turn) say(keys ...string) { t.voice = append(t.voice, keys...) }

// done marks the events as absorbed.
func (t *turn) done() { t.commit, t.events = true, nil }

func (t *turn) pressed(src, event string) bool {
	return t.input != nil && t.input.Src == src && t.input.Event == event
}

func (t *turn) run() error {
	if t.Menu != nil {
		if t.Phase != PhasePlay {
			t.done() // moving pieces around means nothing here
		}
		return t.onMenu()
	}
	switch t.Phase {
	case PhaseSetup:
		return t.onSetup()
	case PhasePlay:
		return t.onPlay()
	case PhaseOver:
		t.done()
		if t.input != nil && t.input.Event == "press" {
			t.toMainMenu()
		}
		return nil
	}
	return fmt.Errorf("invalid phase %q", t.Phase)
}

// ---------------------------------------------------------------- setup

func (t *turn) startSetup() {
	t.GameCounter++
	t.Game = &Game{
		ID:   fmt.Sprintf("g_%s_%02d", t.m.Now().UTC().Format("20060102"), t.GameCounter),
		Mode: t.Draft.Mode, Level: t.Draft.Level, Side: t.Draft.Side, Moves: []string{},
	}
	t.line, _ = rules.Replay(nil)
	t.Menu, t.Phase = nil, PhaseSetup
	t.clearBoardState()
	t.done()
	t.SetupReady = t.occ == protocol.StartOcc
	if t.SetupReady {
		t.say("setup_ready")
	} else {
		t.say("setup_start")
	}
}

func (t *turn) onSetup() error {
	t.done()
	ready, was := t.occ == protocol.StartOcc, t.SetupReady
	t.SetupReady = ready
	switch {
	case t.pressed("clock", "long") || t.pressed("knob", "press") || t.pressed("knob", "long"):
		t.toMainMenu()
	case t.pressed("clock", "press") && ready:
		t.Phase, t.Base = PhasePlay, t.occ
		return t.advance()
	case t.pressed("clock", "press"):
		t.say("setup_start")
	case ready && !was:
		t.say("setup_ready")
	}
	return nil
}

func (t *turn) clearBoardState() {
	t.Steps, t.Stray, t.Swap, t.Hint, t.SetupReady = nil, false, nil, nil, false
	t.clearIllegal()
}

func (t *turn) clearIllegal() { t.Illegal, t.IllegalSq = false, nil }

// ---------------------------------------------------------------- play

func (t *turn) onPlay() error {
	if t.pressed("clock", "long") || t.pressed("knob", "press") {
		t.say("pick_by_button")
		t.openMenu(menuInGame)
		return nil
	}
	t.confirm = t.pressed("clock", "press")
	if len(t.Steps) == 0 && !t.opponentToMove() && t.confirm {
		return t.confirmMove()
	}
	return t.advance()
}

func (t *turn) opponentToMove() bool {
	return t.Game.Mode == ModeVsAI && t.line.Turn() != t.Game.Side
}

// advance moves the game on as far as possible without the player: it checks whether
// the pending steps are done, ends the game, and plays the opponent's move.
func (t *turn) advance() error {
	if len(t.Steps) > 0 {
		if !t.followSteps() {
			return nil
		}
		if t.line.End() == "" && !t.opponentToMove() {
			t.say("your_turn")
		}
	}
	if end := t.line.End(); end != "" {
		t.endByPosition(end)
		return nil
	}
	if !t.opponentToMove() {
		t.playerIdle()
		return nil
	}

	key := fmt.Sprintf("%s/%d", t.Game.ID, len(t.Game.Moves))
	uci, ready, err := t.m.Thinker.Move(t.ctx, key+"/"+t.line.FEN(), t.line.FEN(), t.Game.Level)
	if err != nil {
		return fmt.Errorf("opponent move: %w", err)
	}
	if !ready {
		t.anim, t.poll = protocol.AnimThinking, t.m.PollMS
		return nil
	}
	if len(uci) == 5 {
		uci = uci[:4] + "q" // v1 only knows queens; the voice says so too
	}
	mv, err := t.play(uci)
	if err != nil {
		return fmt.Errorf("opponent move: %w", err)
	}
	t.Steps = []Step{opponentStep(mv, t.line.Occ())}
	t.say("opponent_moved")
	if mv.Promotion {
		t.say("promote_queen")
	}
	if t.line.InCheck() && t.line.End() == "" {
		t.say("check")
	}
	t.checkStray()
	return nil
}

func (t *turn) play(uci string) (rules.Move, error) {
	var mv rules.Move
	for _, m := range t.line.Legal() {
		if m.UCI == uci {
			mv = m
		}
	}
	if err := t.line.Play(uci); err != nil {
		return mv, err
	}
	t.Game.Moves = append(t.Game.Moves, uci)
	t.Hint = nil
	t.clearIllegal()
	return mv, nil
}

// playerIdle handles sensor changes while the player is thinking or moving.
func (t *turn) playerIdle() {
	if t.occ == t.Base {
		// Everything is back in place (or a promoted pawn was swapped): forget the noise.
		t.done()
		t.clearIllegal()
	}
	if t.Illegal && t.occ&^t.Base == 0 && (t.IllegalSq == nil || !t.occ.Has(*t.IllegalSq)) {
		t.clearIllegal()
	}
}

// followSteps checks the physical board against the pending steps and reports whether
// all of them are done.
func (t *turn) followSteps() bool {
	// The player may put several steps right in one go, so look for the furthest match.
	// Pressing the button when the squares are right settles it if we missed an event.
	sure := t.overflow || t.confirm
	reached, swapped := 0, true
	for i, st := range t.Steps {
		swapped = swapped && st.swapped(t.events)
		if t.occ == st.Expected && (swapped || sure) {
			reached = i + 1
		}
	}
	if reached > 0 {
		t.Base = t.Steps[reached-1].Expected
		t.Steps = t.Steps[reached:]
		t.Stray, t.Swap = false, nil
		t.done()
		if len(t.Steps) == 0 {
			t.Steps = nil
			return true
		}
	}
	t.checkStray()
	if t.confirm {
		t.repeatStep()
	}
	return false
}

// repeatStep says again what we are waiting for, unless something was just said.
func (t *turn) repeatStep() {
	switch {
	case len(t.voice) > 0 || len(t.Steps) == 0:
	case t.Steps[0].Kind == StepOpponent && !t.Stray:
		t.say("opponent_moved")
	default:
		t.say("out_of_sync")
	}
}

// checkStray notices pieces that are out of place and not part of the current step.
func (t *turn) checkStray() {
	st := t.Steps[0]
	ok := st.touches()
	if t.Swap != nil {
		ok |= t.Swap.Bit()
	}
	stray := st.Kind == StepFix || (t.occ^t.Base)&^ok != 0
	if stray && !t.Stray {
		t.say("out_of_sync")
	}
	t.Stray = stray
}

func (t *turn) endByPosition(reason string) {
	t.Game.Reason = reason
	result := ResultDraw
	if reason == rules.Checkmate {
		result = ResultWin
		t.Game.Loser = t.line.Turn()
		if t.Game.Mode == ModeVsAI && t.Game.Loser == t.Game.Side {
			result = ResultLose
		}
	}
	t.endGame(result)
}

func (t *turn) endGame(result string) {
	t.Game.Result = result
	t.Phase, t.Menu = PhaseOver, nil
	t.clearBoardState()
	t.done()
	t.say(result)
	if result == ResultWin {
		t.anim = protocol.AnimCelebrate
	}
}

// ---------------------------------------------------------------- the player's move

// confirmMove finds the legal move that explains the physical board.
func (t *turn) confirmMove() error {
	if t.occ == t.Base {
		t.done()
		t.clearIllegal()
		t.say("not_finished")
		return nil
	}
	legal := t.line.Legal()
	var best *rules.Move
	captures := 0
	for i := range legal {
		m := &legal[i]
		if m.Promotion && m.UCI[4] != 'q' || t.line.After(*m) != t.occ {
			continue
		}
		if !m.Capture {
			best = m // occupancy identifies every other move
			break
		}
		captures++
		// Taking a piece looks like holding the capturing one, and a queen may have
		// several victims: the square something was last put on tells.
		if landed(t.events, m.From, m.To) &&
			(best == nil || lastIndex(t.events, m.To, protocol.Place) > lastIndex(t.events, best.To, protocol.Place)) {
			best = m
		}
	}
	if best == nil && captures == 1 && t.overflow {
		for i := range legal {
			if m := &legal[i]; t.line.After(*m) == t.occ && (!m.Promotion || m.UCI[4] == 'q') {
				best = m
			}
		}
	}
	if best == nil {
		t.rejectMove(legal)
		return nil
	}

	mv, err := t.play(best.UCI)
	if err != nil {
		return err
	}
	t.Base = t.occ
	t.done()
	t.Swap = nil
	if mv.Promotion {
		t.Swap = &mv.To
		t.say("promote_queen")
	}
	if t.line.InCheck() && t.line.End() == "" {
		t.say("check")
	}
	return t.advance()
}

func (t *turn) rejectMove(legal []rules.Move) {
	added := t.occ &^ t.Base
	var wrong *protocol.Square
	if i := lastPlace(t.events); i >= 0 {
		// A piece put on an occupied square: the occupancy only shows where it came from.
		sq := t.events[i].Sq
		if t.Base.Has(sq) && t.occ.Has(sq) && lastIndex(t.events[:i], sq, protocol.Lift) >= 0 && t.otherLifted(sq) {
			wrong = &sq
		}
	}
	if added == 0 && wrong == nil || t.halfDone(legal) != nil {
		t.clearIllegal()
		t.say("not_finished")
		return
	}
	t.Illegal, t.IllegalSq = true, wrong
	t.say("illegal_move")
	if t.line.InCheck() {
		t.say("check") // the usual reason why a normal-looking move is not allowed
	}
}

// otherLifted reports whether a piece is missing somewhere other than sq that was picked
// up before the last placement on sq, i.e. it may be the one that now stands on sq.
func (t *turn) otherLifted(sq protocol.Square) bool {
	for _, from := range (t.Base &^ t.occ).Squares() {
		if landed(t.events, from, sq) {
			return true
		}
	}
	return false
}

func lastPlace(events []protocol.Event) int {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Op == protocol.Place {
			return i
		}
	}
	return -1
}

// halfDone recognises castling without the rook and en passant without removing the pawn.
func (t *turn) halfDone(legal []rules.Move) *rules.Move {
	for i, m := range legal {
		if (m.Castle || m.EnPassant) && t.occ == t.Base&^m.From.Bit()|m.To.Bit() {
			return &legal[i]
		}
	}
	return nil
}

// ---------------------------------------------------------------- hint, undo, resign

func (t *turn) hint() error {
	uci, err := t.m.Thinker.Hint(t.ctx, t.line.FEN())
	if err != nil {
		return fmt.Errorf("hint: %w", err)
	}
	for _, m := range t.line.Legal() {
		if m.UCI == uci {
			t.Hint = &Hint{From: m.From, To: m.To}
		}
	}
	return nil
}

// undo takes back moves until it is the player's turn again: one move with two players,
// usually two against the computer.
func (t *turn) undo() error {
	t.Menu = nil
	n := 1
	if t.Game.Mode == ModeVsAI {
		n = 0
		for i := t.line.Len() - 1; i >= 0 && n == 0; i-- {
			if mover := []string{rules.White, rules.Black}[i%2]; mover == t.Game.Side {
				n = t.line.Len() - i
			}
		}
	}
	if n == 0 || t.line.Len() == 0 {
		return t.advance() // nothing of the player's to take back
	}
	steps := t.Steps
	if k := len(steps); k > 0 && steps[k-1].Kind == StepOpponent {
		// This move was only shown, not made on the board yet.
		steps = steps[:k-1]
		t.line.Pop()
		n--
	}
	for ; n > 0; n-- {
		m := t.line.Pop()
		steps = append(steps, undoStep(m, t.line.Occ()))
	}
	t.Game.Moves = t.Game.Moves[:t.line.Len()]
	if t.occ == t.Base {
		t.done()
	}
	t.clearBoardState()
	t.Steps = steps
	t.say("undo_done")
	return t.advance()
}

func (t *turn) resign() {
	t.Game.Loser = t.line.Turn()
	if t.Game.Mode == ModeVsAI {
		t.Game.Loser = t.Game.Side
	}
	t.Game.Reason = ResultResigned
	t.endGame(ResultResigned)
}

// resume continues a stored game after a reboot.
func (t *turn) resume() error {
	t.Menu = nil
	t.Stray = false
	if len(t.Steps) == 0 && t.occ != t.Base {
		t.Steps = []Step{{Kind: StepFix, Expected: t.Base}}
	}
	if err := t.advance(); err != nil {
		return err
	}
	t.repeatStep()
	return nil
}

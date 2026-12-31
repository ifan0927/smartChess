package game

import (
	"context"
	"encoding/json"
	"fmt"
	"math/bits"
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

const (
	// waitPollMS is how often the board asks for a new opponent before the first move, and
	// waitPollFor how long it keeps asking after somebody last touched it.
	waitPollMS  = 2000
	waitPollFor = 10 * time.Minute
	// settle is how long after the board went on by itself a press still means "done".
	settle = 3 * time.Second
	// tidyAt is how many pieces have to be off their squares to look like tidying up. No
	// move and no single takeback of an ordinary move lifts more than two.
	tidyAt = 3
)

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
	confirm  bool // the button was pressed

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
	s.ActiveAt = m.Now()
	if resync {
		err = t.run()
	} else {
		// Every power-on is a new game: nobody has to answer a question first.
		t.say("hello")
		t.newGame()
	}
	if err != nil {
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
	t.overflow = r.Overflow
	// A child may hold the button for a while: long means the same as short.
	t.confirm = r.Input != nil && r.Input.Src == "clock"
	if r.Input != nil || *r.Occ != ses.LastOcc {
		s.ActiveAt = m.Now()
	}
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
	if !ValidOpponent(s.Opponent) {
		s.Opponent = OpponentEasy
	}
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
	if t.poll == 0 && t.Waiting() && t.m.Now().Sub(t.ActiveAt) < waitPollFor {
		t.poll = waitPollMS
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

func (t *turn) run() error {
	if t.Waiting() {
		t.meetOpponent()
	}
	switch t.Phase {
	case PhaseSetup:
		t.done()
		if t.occ == protocol.StartOcc {
			t.startPlay()
		} else if t.confirm {
			t.say("setup_start")
		}
	case PhasePlay:
		return t.onPlay()
	case PhaseOver:
		t.done()
		if t.confirm && !t.justSettled() || t.occ != t.Base {
			t.newGame()
		}
	default:
		t.newGame()
	}
	return nil
}

// ---------------------------------------------------------------- new game

// newGame forgets the current game. It starts at once if the pieces are in place.
func (t *turn) newGame() {
	t.GameCounter++
	t.Game = &Game{
		ID:   fmt.Sprintf("g_%s_%02d", t.m.Now().UTC().Format("20060102"), t.GameCounter),
		Side: rules.White, Moves: []string{},
	}
	t.line, _ = rules.Replay(nil)
	t.Phase = PhaseSetup
	t.settled()
	t.meetOpponent()
	if t.occ == protocol.StartOcc {
		t.startPlay()
	} else {
		t.say("setup_start")
	}
}

func (t *turn) startPlay() {
	t.Phase = PhasePlay
	t.settled()
	t.say("game_start")
}

// meetOpponent applies the chosen opponent to a game without moves and says who it is
// after a card was used.
func (t *turn) meetOpponent() {
	if t.Game != nil && t.Game.Result == "" {
		o := opponents[t.Opponent]
		t.Game.Mode, t.Game.Level = o.mode, o.level
	}
	if t.Announce {
		t.say("opponent_" + t.Opponent)
		t.Announce = false
	}
}

// settled makes the current occupancy the new base.
func (t *turn) settled() {
	t.Base, t.Step, t.Stray, t.Hint = t.occ, nil, false, nil
	t.Tidying, t.Restore = false, false
	t.SettledAt = t.m.Now()
	t.clearIllegal()
	t.done()
}

// justSettled reports whether a press only means "done", and lets the next one count.
func (t *turn) justSettled() bool {
	just := t.m.Now().Sub(t.SettledAt) < settle
	if just {
		t.SettledAt = time.Time{}
	}
	return just
}

func (t *turn) clearIllegal() { t.Illegal, t.IllegalSq, t.Missing = false, nil, 0 }

// ---------------------------------------------------------------- play

func (t *turn) onPlay() error {
	if t.kingTapped() {
		t.switchSides()
		return t.advance()
	}
	myTurn := t.Step == nil && !t.opponentToMove()
	var move *rules.Move
	if myTurn && t.occ != t.Base {
		move = t.findMove()
	}
	if move == nil && t.occ != t.Base && (t.Step == nil || t.occ != t.Step.Expected) {
		if t.occ == protocol.StartOcc {
			t.newGame()
			return nil
		}
		if n, ok := t.putBack(); ok {
			t.line = t.line.At(n)
			t.Game.Moves = t.Game.Moves[:n]
			t.settled()
			return t.advance()
		}
	}
	if t.tidying(move != nil) {
		return nil
	}
	if myTurn && t.confirm {
		switch {
		case t.occ == t.Base:
			return t.help()
		case move != nil:
			return t.confirmMove(*move)
		}
		t.rejectMove()
		return nil
	}
	return t.advance()
}

// tidying reports whether so many pieces are off their squares that the player is packing
// up or the board fell over. A press switches between the lights for a new game and the
// lights for the interrupted one.
func (t *turn) tidying(isMove bool) bool {
	missing := bits.OnesCount64(uint64(t.Base &^ t.occ))
	was := t.Tidying
	switch {
	case isMove, t.occ == t.Base, t.occ == t.target():
		t.Tidying = false
	case !t.Restore:
		t.Tidying = missing >= tidyAt
	}
	if !t.Tidying {
		t.Restore = false
		return false
	}
	switch {
	case !was:
		t.Stray = false
		t.clearIllegal()
		t.say("setup_start")
	case t.confirm:
		t.Restore = !t.Restore
		if t.Restore {
			t.say("out_of_sync")
		} else {
			t.say("setup_start")
		}
	}
	return true
}

// target is how the board should look for the running game to go on.
func (t *turn) target() protocol.Occ {
	if t.Step != nil {
		return t.Step.Expected
	}
	return t.Base
}

func (t *turn) opponentToMove() bool {
	return t.Game.Mode == ModeVsAI && t.line.Turn() != t.Game.Side
}

// canSwitchSides: nobody has moved a piece yet, not even for the opponent.
func (t *turn) canSwitchSides() bool {
	return t.Game.Mode == ModeVsAI && t.Base == protocol.StartOcc &&
		(t.line.Len() == 0 || t.line.Len() == 1 && t.Step != nil && t.Game.Side == rules.Black)
}

// kingTapped reports whether the black king, and nothing else, was picked up and put back
// before the first move: that is how a player chooses black.
func (t *turn) kingTapped() bool {
	if !t.canSwitchSides() || t.occ != t.Base || !landed(t.events, blackKing, blackKing) {
		return false
	}
	for _, e := range t.events {
		if e.Sq != blackKing {
			return false
		}
	}
	return true
}

func (t *turn) switchSides() {
	t.Game.Side = rules.Other(t.Game.Side)
	t.line, t.Game.Moves = t.line.At(0), []string{}
	t.settled()
	if t.Game.Side == rules.White {
		t.say("game_start")
	}
}

// putBack recognises a takeback: the pieces stand as they did before an earlier move of
// the player. It returns the number of moves that remain.
func (t *turn) putBack() (int, bool) {
	now := t.line.Len()
	if t.Step != nil {
		now-- // shown, but not made on the board yet
	}
	for n := now - 1; n >= 0; n-- {
		l := t.line.At(n)
		if t.Game.Mode == ModeVsAI && l.Turn() != t.Game.Side || l.Occ() != t.occ {
			continue
		}
		if t.overflow || t.placed(t.line.Replaced(n, now)) {
			return n, true
		}
	}
	return 0, false
}

func (t *turn) placed(squares protocol.Occ) bool {
	for _, sq := range squares.Squares() {
		if lastIndex(t.events, sq, protocol.Place) < 0 {
			return false
		}
	}
	return true
}

// advance moves the game on as far as possible without the player: it checks whether the
// opponent's move was made on the board, ends the game, and plays the opponent's move.
func (t *turn) advance() error {
	if t.Step != nil {
		if !t.stepDone() {
			t.checkStray()
			if t.confirm {
				t.repeatStep()
			}
			return nil
		}
		t.settled()
	}
	if end := t.line.End(); end != "" {
		t.endGame(end)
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
	t.Step = &Step{From: mv.From, To: mv.To, Extra: mv.Extra, Capture: mv.Capture, Expected: t.line.Occ()}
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
	if err := t.line.Play(uci); err != nil {
		return rules.Move{}, err
	}
	t.Game.Moves = append(t.Game.Moves, uci)
	t.Hint = nil
	t.clearIllegal()
	return t.line.MoveAt(t.line.Len() - 1), nil
}

// playerIdle handles sensor changes while the player is thinking or moving.
func (t *turn) playerIdle() {
	if t.occ == t.Base {
		// Everything is back in place (or a promoted pawn was swapped): forget the noise.
		t.done()
		t.clearIllegal()
	}
	if t.occ&^t.Base != 0 {
		// The piece in hand has landed: its old square no longer needs a light.
		for _, sq := range t.Missing.Squares() {
			if t.line.ColorAt(sq) == t.line.Turn() {
				t.Missing &^= sq.Bit()
			}
		}
	}
	t.Missing &^= t.occ
	if t.Illegal && t.occ&^t.Base == 0 && (t.IllegalSq == nil || !t.occ.Has(*t.IllegalSq)) {
		t.clearIllegal()
	}
}

// stepDone reports whether the opponent's move was made on the board. The occupancy
// cannot tell "capturing piece in hand" from "captured", so that also needs the events,
// or a press in case we missed one.
func (t *turn) stepDone() bool {
	return t.occ == t.Step.Expected &&
		(!t.Step.Capture || landed(t.events, t.Step.From, t.Step.To) || t.overflow || t.confirm)
}

// repeatStep says again what we are waiting for, unless something was just said.
func (t *turn) repeatStep() {
	switch {
	case len(t.voice) > 0:
	case t.Stray:
		t.say("out_of_sync")
	default:
		t.say("opponent_moved")
	}
}

// checkStray notices pieces that are out of place and not part of the opponent's move.
func (t *turn) checkStray() {
	ok := touches(t.Step.From, t.Step.To, t.Step.Extra)
	if !t.confirm && !t.Stray {
		// The player may be taking back the last move, or swapping a promoted pawn.
		if m := t.ownMove(); m != nil {
			ok |= moveTouches(*m)
		}
		if t.canSwitchSides() {
			ok |= blackKing.Bit()
		}
	}
	stray := (t.occ^t.Base)&^ok != 0
	if stray && !t.Stray {
		t.say("out_of_sync")
	}
	t.Stray = stray
}

// ownMove is the player's move that the opponent's current move answers.
func (t *turn) ownMove() *rules.Move {
	if t.Step == nil || t.line.Len() < 2 {
		return nil
	}
	m := t.line.MoveAt(t.line.Len() - 2)
	return &m
}

func (t *turn) endGame(reason string) {
	t.Game.Reason, t.Game.Result = reason, ResultDraw
	if reason == rules.Checkmate {
		t.Game.Result, t.Game.Loser = ResultWin, t.line.Turn()
		if t.Game.Mode == ModeVsAI && t.Game.Loser == t.Game.Side {
			t.Game.Result = ResultLose
		}
	}
	t.Phase = PhaseOver
	t.settled()
	t.say(t.Game.Result)
	if t.Game.Result == ResultWin {
		t.anim = protocol.AnimCelebrate
	}
}

// ---------------------------------------------------------------- the player's move

// findMove finds the legal move that explains the physical board.
func (t *turn) findMove() *rules.Move {
	var best, capture *rules.Move
	captures := 0
	for _, m := range t.line.Legal() {
		if m.Promotion && m.UCI[4] != 'q' || t.line.After(m) != t.occ {
			continue
		}
		if !m.Capture {
			return &m // occupancy identifies every other move
		}
		captures++
		capture = &m
		// Taking a piece looks like holding the capturing one, and a queen may have
		// several victims: the square something was last put on tells.
		if landed(t.events, m.From, m.To) &&
			(best == nil || lastIndex(t.events, m.To, protocol.Place) > lastIndex(t.events, best.To, protocol.Place)) {
			best = &m
		}
	}
	if best == nil && captures == 1 && t.overflow {
		return capture
	}
	return best
}

func (t *turn) confirmMove(m rules.Move) error {
	mv, err := t.play(m.UCI)
	if err != nil {
		return err
	}
	t.Base = t.occ
	t.done()
	if mv.Promotion {
		t.say("promote_queen")
	}
	if t.line.InCheck() && t.line.End() == "" {
		t.say("check")
	}
	return t.advance()
}

func (t *turn) rejectMove() {
	var wrong *protocol.Square
	if i := lastPlace(t.events); i >= 0 {
		// A piece put on an occupied square: the occupancy only shows where it came from.
		sq := t.events[i].Sq
		if t.Base.Has(sq) && t.occ.Has(sq) && lastIndex(t.events[:i], sq, protocol.Lift) >= 0 && t.otherLifted(sq) {
			wrong = &sq
		}
	}
	legal := t.line.Legal()
	if t.halfDone(legal) != nil {
		t.clearIllegal() // the lights already show how to go on
		return
	}
	if wrong == nil {
		if missing := t.missing(legal); missing != 0 {
			t.clearIllegal()
			t.Missing = missing
			t.say("out_of_sync")
			return
		}
	}
	t.Illegal, t.IllegalSq = true, wrong
	t.say("illegal_move")
	if t.line.InCheck() {
		t.say("check") // the usual reason why a normal-looking move is not allowed
	}
}

// missing returns the squares that lack a piece when nothing else is wrong: pieces were
// only taken away, or the player made a legal move and another piece has fallen off.
func (t *turn) missing(legal []rules.Move) protocol.Occ {
	if t.occ&^t.Base == 0 {
		return t.Base &^ t.occ
	}
	for _, m := range legal {
		if after := t.line.After(m); !m.Capture && t.occ.Has(m.To) && t.occ&^after == 0 {
			return after &^ t.occ
		}
	}
	return 0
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

// ---------------------------------------------------------------- help

// help answers a press when nothing has moved: first which piece, then also where to.
func (t *turn) help() error {
	t.playerIdle()
	if t.justSettled() {
		return nil
	}
	if t.Hint != nil {
		t.Hint.ShowTo = true
		return nil
	}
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

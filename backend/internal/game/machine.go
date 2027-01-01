package game

import (
	"context"
	"encoding/json"
	"fmt"
	"math/bits"
	"time"

	"github.com/ifan0927/smartchess/backend/internal/engine"
	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
)

// Thinker supplies the opponent's moves and hints.
type Thinker interface {
	// Move returns ready=false while the search for the turn identified by key runs.
	Move(ctx context.Context, key string, p engine.Position, s engine.Strength) (move string, ready bool, err error)
	Hint(ctx context.Context, p engine.Position) (string, error)
}

// Machine handles requests against a State.
type Machine struct {
	Thinker Thinker
	PollMS  int
	// Help makes a press without a move show a suggestion. Off for now: the board should
	// do less, not more.
	Help bool
	Now  func() time.Time
	// Steps are how well the characters play in new games, unless State.Steps says otherwise.
	Steps Steps
}

const (
	// waitPollMS is how often the board asks for a new opponent before the first move, and
	// waitPollFor how long it keeps asking after somebody last touched it.
	waitPollMS  = 2000
	waitPollFor = 10 * time.Minute
	// startMS is how long the computer's first move waits for the start: as long as the
	// longer of the animation (1.7 s) and the sound game_start_<who> (2.5 s).
	startMS = 2500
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
	confirm  bool // the white button was pressed
	choose   bool // the black button was pressed

	line     *rules.Line // the running game, nil without one
	commit   bool
	sounds   []string
	anim     string
	animAt   *protocol.Square
	trail    *protocol.Trail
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
	ses.SeenAt = m.Now()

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
	ses.SeenAt = m.Now()
	t, err := m.newTurn(ctx, s, *r.Occ)
	if err != nil {
		return nil, err
	}
	for _, e := range r.Events {
		if e.T == 0 || e.T > ses.SkipTo {
			t.events = append(t.events, t.turnedEvent(e))
		}
	}
	t.overflow = r.Overflow
	// A child may hold the button for a while: long means the same as short.
	if r.Input != nil {
		t.confirm = r.Input.Src == protocol.ButtonConfirm
		t.choose = r.Input.Src == protocol.ButtonChoose
	}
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
	t := &turn{State: s, m: m, ctx: ctx, occ: s.turned(occ)}
	for _, e := range s.Session.Carry {
		t.events = append(t.events, t.turnedEvent(e))
	}
	if s.Game != nil {
		l, err := rules.Replay(s.Game.Moves)
		if err != nil {
			return nil, fmt.Errorf("stored game %s: %w", s.Game.ID, err)
		}
		t.line = l
	}
	return t, nil
}

func (t *turn) turnedEvent(e protocol.Event) protocol.Event {
	e.Sq = t.turnedSq(e.Sq)
	return e
}

// setFlip changes which side white stands on. The caller settles the board afterwards.
func (t *turn) setFlip(flip bool) {
	board := t.turned(t.occ)
	t.Flip = flip
	t.occ = t.turned(board)
}

// finish builds the response and updates the event bookkeeping. sent are the events of
// this request, which the board drops if we commit.
func (t *turn) finish(sent []protocol.Event) *protocol.Response {
	t.Session.LastOcc = t.turned(t.occ)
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
		Anim: t.anim, AnimAt: t.animAt, Trail: t.trail, PollMS: t.poll, Game: t.gameInfo(),
	}
	if r.Trail == nil && t.Step != nil {
		r.Trail = t.stepTrail()
	}
	for i := range r.LEDs {
		r.LEDs[i].Sq = t.turnedSq(r.LEDs[i].Sq)
	}
	if r.AnimAt != nil {
		sq := t.turnedSq(*r.AnimAt)
		r.AnimAt = &sq
	}
	if r.Trail != nil {
		for i := range r.Trail.Path {
			r.Trail.Path[i] = t.turnedSq(r.Trail.Path[i])
		}
	}
	for _, k := range t.sounds {
		r.Voice = append(r.Voice, protocol.Clip{Sys: k})
	}
	if t.settings || t.Unsent {
		s := t.Settings
		r.Settings, t.Unsent = &s, false
	}
	return r
}

func (t *turn) play(keys ...string) { t.sounds = append(t.sounds, keys...) }

// playWho plays the version of a sound that belongs to the opponent of this game.
func (t *turn) playWho(key string) { t.play(key + "_" + t.Game.who()) }

// done marks the events as absorbed.
func (t *turn) done() { t.commit, t.events = true, nil }

func (t *turn) run() error {
	if t.Waiting() && (t.Phase != PhasePlay || t.occ == t.Base) {
		if t.wantsFree() != (t.Phase == PhaseFree) {
			t.newGame()
			return nil
		}
		if t.meetOpponent() {
			return nil
		}
	}
	switch t.Phase {
	case PhaseFree:
		t.done()
	case PhaseSetup:
		t.done()
		if t.occ == protocol.StartOcc {
			t.askSide()
			t.anim = protocol.AnimReady
		} else {
			t.setupNote()
		}
	case PhaseSide:
		t.done()
		switch {
		case t.occ != protocol.StartOcc:
			t.Phase = PhaseSetup
		case t.choose:
			t.setFlip(!t.Flip)
		case t.confirm:
			t.startPlay()
		}
	case PhasePlay:
		if t.choose && t.Waiting() && t.occ == t.Base {
			t.line, t.Game.Moves = t.line.At(0), []string{}
			t.askSide()
			return nil
		}
		if err := t.onPlay(); err != nil {
			return err
		}
		if t.choose {
			t.replay()
		}
	case PhaseOver:
		t.done()
		switch {
		case t.occ != t.Base:
			t.newGame()
		case t.choose:
			t.replay()
		}
	default:
		t.newGame()
	}
	return nil
}

// ---------------------------------------------------------------- new game

// newGame forgets the current game and guides the pieces to the start position.
func (t *turn) newGame() {
	if t.wantsFree() {
		t.startFree()
		return
	}
	t.GameCounter++
	t.Game = &Game{
		ID:    fmt.Sprintf("g_%s_%02d", t.m.Now().UTC().Format("20060102"), t.GameCounter),
		Moves: []string{},
	}
	t.line, _ = rules.Replay(nil)
	t.Phase = PhaseSetup
	t.setFlip(false)
	t.settled()
	t.meetOpponent()
	if t.occ == protocol.StartOcc {
		t.askSide()
		t.anim = protocol.AnimReady
	}
}

// setupNote plays a note when a missing piece was put on its square, higher for every piece
// of a row.
func (t *turn) setupNote() {
	have := func(o protocol.Occ) int { return bits.OnesCount64(uint64(o & protocol.StartOcc)) }
	if n := have(t.occ); n > have(t.turned(t.Session.LastOcc)) {
		t.play(fmt.Sprintf("setup_%d", (n-1)%8+1))
	}
}

func (t *turn) wantsFree() bool { return opponents[t.Opponent].mode == ModeFree }

// startFree leaves the board to two players. It plays its light effects without us; we only
// wait for another card.
func (t *turn) startFree() {
	t.announce()
	t.Phase, t.Game, t.line = PhaseFree, nil, nil
	t.setFlip(false)
	t.settled()
}

// announce says who the opponent is after a card was used.
func (t *turn) announce() {
	if t.Announce {
		who := t.Opponent
		if who == OpponentTwo {
			who = OpponentFamily // has no sound of its own
		}
		t.play("opponent_" + who)
		t.Announce = false
	}
}

// askSide waits for the player to say where the white pieces are, which the sensors cannot
// tell. The choose button moves the light, the confirm button starts.
func (t *turn) askSide() {
	t.Phase = PhaseSide
	t.settled()
	t.play("choose_side")
}

// side is what the player has. In a family game it means nothing.
func (t *turn) side() string {
	if t.Flip && t.Game.Mode == ModeVsAI {
		return rules.Black
	}
	return rules.White
}

// startPlay starts the game. The computer's first move follows with the next request, after
// the animation.
func (t *turn) startPlay() {
	t.Phase = PhasePlay
	t.Game.Side = t.side()
	t.settled()
	t.anim = protocol.AnimStart
	if t.opponentToMove() {
		t.poll = startMS
	}
	t.playWho("game_start")
}

// meetOpponent applies the chosen opponent to a game without moves, which greets after a
// card was used. It returns true if that started the game again.
func (t *turn) meetOpponent() bool {
	t.announce()
	if t.Game == nil || t.Game.Result != "" {
		return false
	}
	o := opponents[t.Opponent]
	// The first move of the computer before is on show, but nobody made it.
	again := len(t.Game.Moves) > 0 && (t.Game.Mode != o.mode || t.Game.Level != o.level)
	if len(t.Game.Moves) == 0 || again {
		t.Game.Strength = t.m.StepsOf(t.State).strength(o.level)
	}
	t.Game.Mode, t.Game.Level = o.mode, o.level
	t.Game.Side = t.side()
	if again {
		t.line, t.Game.Moves = t.line.At(0), []string{}
		t.startPlay()
	}
	return again
}

// settled makes the current occupancy the new base.
func (t *turn) settled() {
	t.Base, t.Step, t.Swap, t.Stray, t.Hint = t.occ, nil, nil, false, nil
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
	if t.Swap != nil {
		if t.awaitSwap() {
			return nil
		}
		if t.occ == t.Base {
			t.settled()
			t.confirm = false
			if !t.opponentToMove() {
				t.playerTurn()
			}
			return t.advance()
		}
		t.Swap = nil // something else happened, for example a takeback
	}
	myTurn := t.Step == nil && !t.opponentToMove()
	var move *rules.Move
	if myTurn && t.occ != t.Base {
		move = t.findMove()
	}
	if move == nil && t.occ != t.Base && (t.Step == nil || t.occ != t.Step.Expected) {
		n, ok := t.putBack()
		// All pieces at the start is a new game, unless only the player's first move was made.
		first := t.line.Len() == 1 || t.line.Len() == 2 && t.Step != nil
		if t.occ == protocol.StartOcc && !(ok && first) {
			t.newGame()
			return nil
		}
		if ok {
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

// startSwap asks for the pawn on sq to be exchanged for a queen.
func (t *turn) startSwap(sq protocol.Square) {
	t.Swap, t.SettledAt = &sq, t.m.Now()
	t.play("promote_queen")
	t.anim, t.animAt = protocol.AnimPromote, &sq
}

// awaitSwap reports whether the pawn still has to be exchanged. The sensors cannot tell a
// queen from a pawn: lifting one piece and putting one down is enough. Without a spare queen
// the white button goes on.
func (t *turn) awaitSwap() bool {
	switch t.occ {
	case t.Base &^ t.Swap.Bit():
	case t.Base:
		if lastIndex(t.events, *t.Swap, protocol.Lift) >= 0 || t.overflow || t.confirm && !t.justSettled() {
			return false
		}
	default:
		return false
	}
	if t.choose {
		t.play("promote_queen")
	}
	return true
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
	case t.confirm:
		t.Restore = !t.Restore
		if t.Restore {
			t.play("out_of_sync")
		}
	case !t.Restore:
		t.setupNote()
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

func (t *turn) position() engine.Position {
	return engine.Position{FEN: t.line.FEN(), Moves: t.line.UCIMoves()}
}

func (t *turn) opponentToMove() bool {
	return t.Game.Mode == ModeVsAI && t.line.Turn() != t.Game.Side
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
	made := false // the opponent's move was just made on the board
	if t.Step != nil {
		if !t.stepDone() {
			t.checkStray()
			if t.confirm {
				t.repeatStep()
			}
			return nil
		}
		t.settled()
		made = true
		if m := t.line.MoveAt(t.line.Len() - 1); m.Promotion && t.line.End() == "" {
			t.startSwap(m.To)
			return nil
		}
	}
	if end := t.line.End(); end != "" {
		t.endGame(end)
		return nil
	}
	if !t.opponentToMove() {
		t.playerIdle()
		if made {
			t.playerTurn()
		}
		return nil
	}

	strength := t.Game.Strength
	if strength == 0 { // a game saved by an older version
		strength = t.m.Steps.strength(t.Game.Level)
	}
	key := fmt.Sprintf("%s/%d/%d/%s", t.Game.ID, len(t.Game.Moves), strength, t.line.FEN())
	uci, ready, err := t.m.Thinker.Move(t.ctx, key, t.position(), strength)
	if err != nil {
		return fmt.Errorf("opponent move: %w", err)
	}
	if !ready {
		t.anim, t.poll = protocol.AnimThinking, t.m.PollMS
		return nil
	}
	if len(uci) == 5 {
		uci = uci[:4] + "q" // v1 only knows queens
	}
	mv, err := t.makeMove(uci)
	if err != nil {
		return fmt.Errorf("opponent move: %w", err)
	}
	t.Step = &Step{From: mv.From, To: mv.To, Extra: mv.Extra, Capture: mv.Capture, Expected: t.line.Occ()}
	t.playStep()
	t.checkStray()
	return nil
}

func (t *turn) makeMove(uci string) (rules.Move, error) {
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

// repeatStep plays again what we are waiting for, unless there is a sound already.
func (t *turn) repeatStep() {
	switch {
	case len(t.sounds) > 0:
	case t.Stray:
		t.play("out_of_sync")
	default:
		t.playStep()
	}
}

func (t *turn) playStep() {
	if t.Step.Capture && lastIndex(t.events, t.Step.To, protocol.Lift) < 0 {
		t.playWho("opponent_captures")
	} else {
		t.playWho("opponent_moved")
	}
}

// playerTurn tells the player at the board to move. In check a red ring closes on the king.
func (t *turn) playerTurn() {
	if !t.line.InCheck() {
		t.playWho("your_turn")
		return
	}
	k := t.line.King(t.line.Turn())
	t.anim, t.animAt = protocol.AnimCheck, &k
	t.playWho("check")
}

// showAttacker runs a red light from the attacker to the king: this is why a move that
// leaves the king in danger was refused.
func (t *turn) showAttacker() {
	if p := t.line.CheckPath(); p != nil {
		t.trail = &protocol.Trail{Path: p, C: red, Times: 2}
	}
}

// replay shows a move again: the one the player is about to confirm, or the last one.
func (t *turn) replay() {
	switch {
	case t.Swap != nil || t.Tidying || t.Illegal || t.Game.Result == ResultWin:
	case t.Step != nil:
		t.repeatStep() // its light is running anyway
	case t.occ != t.Base:
		if m := t.findMove(); m != nil {
			t.trail = &protocol.Trail{Path: rules.Path(m.From, m.To), C: white, Times: 2}
		}
	case t.line.Len() > 0 && (t.Phase == PhaseOver || !t.opponentToMove()):
		m := t.line.MoveAt(t.line.Len() - 1)
		t.trail = &protocol.Trail{Path: rules.Path(m.From, m.To), C: blue, Times: 2}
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
	}
	stray := (t.occ^t.Base)&^ok != 0
	if stray && !t.Stray {
		t.play("out_of_sync")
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
	if t.Game.Result == ResultDraw {
		t.play("draw")
	} else {
		t.playWho(t.Game.Result)
	}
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
	mv, err := t.makeMove(m.UCI)
	if err != nil {
		return err
	}
	t.Base = t.occ
	t.done()
	if t.line.End() == "" {
		if mv.Capture {
			t.playWho("player_captures")
		}
		if mv.Promotion {
			t.startSwap(mv.To)
		}
		if t.opponentToMove() && t.line.InCheck() {
			t.playWho("player_checks")
		}
		if mv.Promotion {
			return nil
		}
		if !t.opponentToMove() { // two players: the other one is next
			t.playerTurn()
		}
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
			t.play("out_of_sync")
			return
		}
	}
	t.Illegal, t.IllegalSq = true, wrong
	t.play("illegal_move")
	if t.line.InCheck() {
		t.showAttacker()
		t.playWho("check") // the usual reason why a normal-looking move is not allowed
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
	if !t.m.Help || t.justSettled() {
		return nil
	}
	if t.Hint != nil {
		t.Hint.ShowTo = true
		return nil
	}
	uci, err := t.m.Thinker.Hint(t.ctx, t.position())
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

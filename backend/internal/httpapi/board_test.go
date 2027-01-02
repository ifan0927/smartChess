package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/notnil/chess"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/ifan0927/smartchess/backend/internal/engine"
	"github.com/ifan0927/smartchess/backend/internal/game"
	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
	"github.com/ifan0927/smartchess/backend/internal/store"
)

// ---------------------------------------------------------------- fake opponent

// script plays the given moves, then random legal ones.
type script struct {
	moves []string
	busy  int // number of calls that answer "still thinking"
	hint  string
	err   error

	strength engine.Strength // of the last call
}

func (s *script) Move(_ context.Context, _ string, pos engine.Position, strength engine.Strength) (string, bool, error) {
	s.strength = strength
	if s.err != nil {
		return "", false, s.err
	}
	if s.busy > 0 {
		s.busy--
		return "", false, nil
	}
	if len(s.moves) > 0 {
		m := s.moves[0]
		s.moves = s.moves[1:]
		return m, true, nil
	}
	p := position(pos.FEN)
	ms := p.ValidMoves()
	return ms[rand.IntN(len(ms))].String(), true, nil
}

func (s *script) Hint(context.Context, engine.Position) (string, error) { return s.hint, nil }

func position(fen string) *chess.Position {
	p := &chess.Position{}
	if err := p.UnmarshalText([]byte(fen)); err != nil {
		panic(err)
	}
	return p
}

// ---------------------------------------------------------------- simulated board

// board is a physical board with real pieces plus the firmware's event buffer, talking
// HTTP to the backend. Every message is checked against the JSON schemas.
type board struct {
	t      *testing.T
	ai     *script
	srv    *Server
	h      http.Handler
	pieces map[protocol.Square]chess.Piece // by square of the game
	flip   bool                            // white stands on the far side
	events []protocol.Event
	boot   string
	clock  int64     // ms since boot
	now    time.Time // the backend's clock, 5 s later at every request
	seq    int64
	last   protocol.Response
	raw    []byte
}

var schemas = func() map[string]*jsonschema.Schema {
	c := jsonschema.NewCompiler()
	out := map[string]*jsonschema.Schema{}
	for _, n := range []string{"common", "hello.request", "report.request", "response", "error"} {
		doc, err := loadJSON(filepath.Join("../../../docs/protocol/schema", n+".json"))
		if err != nil {
			panic(err)
		}
		if err := c.AddResource("https://smartchess.local/protocol/v1/"+n+".json", doc); err != nil {
			panic(err)
		}
	}
	for _, n := range []string{"hello.request", "report.request", "response", "error"} {
		out[n] = c.MustCompile("https://smartchess.local/protocol/v1/" + n + ".json")
	}
	return out
}()

func newBoard(t *testing.T) *board {
	b := &board{t: t, ai: &script{}, pieces: startPieces(), boot: "abcd1234", now: time.Unix(1.8e9, 0)}
	b.srv = &Server{
		Machine: &game.Machine{Thinker: b.ai, PollMS: 500, Steps: game.Steps{Beginner: 1, Easy: 2, Strong: 3}, Now: func() time.Time { return b.now }},
		Store:   store.NewMemory(), Auth: DevToken("dev"), Dev: true, Cards: DevCards{},
	}
	b.h = b.srv.Handler()
	return b
}

func startPieces() map[protocol.Square]chess.Piece {
	return physical(chess.StartingPosition())
}

func physical(p *chess.Position) map[protocol.Square]chess.Piece {
	out := map[protocol.Square]chess.Piece{}
	for sq, pc := range p.Board().SquareMap() {
		out[protocol.Square(sq)] = pc
	}
	return out
}

func sq(s string) protocol.Square {
	var q protocol.Square
	if err := q.UnmarshalText([]byte(s)); err != nil {
		panic(err)
	}
	return q
}

func (b *board) occ() *protocol.Occ {
	var o protocol.Occ
	for s := range b.pieces {
		o |= b.wire(s).Bit()
	}
	return &o
}

// wire converts between squares of the game and squares of the board.
func (b *board) wire(s protocol.Square) protocol.Square {
	if b.flip {
		return s.Rotate()
	}
	return s
}

func (b *board) tick() int64 { b.clock += 100; return b.clock }

// lift takes the piece off the square.
func (b *board) lift(s string) chess.Piece {
	b.t.Helper()
	p, ok := b.pieces[sq(s)]
	if !ok {
		b.t.Fatalf("lift: %s is empty", s)
	}
	delete(b.pieces, sq(s))
	b.events = append(b.events, protocol.Event{Sq: b.wire(sq(s)), Op: protocol.Lift, T: b.tick()})
	return p
}

func (b *board) place(s string, p chess.Piece) {
	b.t.Helper()
	if _, ok := b.pieces[sq(s)]; ok {
		b.t.Fatalf("place: %s is occupied", s)
	}
	b.pieces[sq(s)] = p
	b.events = append(b.events, protocol.Event{Sq: b.wire(sq(s)), Op: protocol.Place, T: b.tick()})
}

// move makes a complete physical move, reporting every change like the firmware does.
func (b *board) move(uci string) {
	b.t.Helper()
	from, to := uci[:2], uci[2:4]
	pc := b.pieces[sq(from)]
	if _, ok := b.pieces[sq(to)]; ok {
		b.lift(to)
		b.report(nil)
	}
	p := b.lift(from)
	b.report(nil)
	if len(uci) == 5 {
		p = chess.NewPiece(chess.Queen, p.Color())
	}
	b.place(to, p)
	switch {
	case pc.Type() == chess.King && from[0] == 'e' && to[0] == 'g':
		b.report(nil)
		b.move("h" + from[1:] + "f" + from[1:])
	case pc.Type() == chess.King && from[0] == 'e' && to[0] == 'c':
		b.report(nil)
		b.move("a" + from[1:] + "d" + from[1:])
	}
}

func (b *board) post(path string, body any) (int, []byte) {
	b.t.Helper()
	b.now = b.now.Add(5 * time.Second)
	j, _ := json.Marshal(body)
	name := strings.TrimPrefix(path, "/v1/") + ".request"
	b.validate(name, j)
	r := httptest.NewRequest("POST", path, bytes.NewReader(j))
	r.Header.Set("Authorization", "Bearer dev")
	r.Header.Set("X-Board-Id", "sim-1")
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	out, _ := io.ReadAll(w.Body)
	if w.Code == 200 {
		b.validate("response", out)
	} else {
		b.validate("error", out)
	}
	return w.Code, out
}

func (b *board) validate(schema string, j []byte) {
	b.t.Helper()
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(j))
	if err == nil {
		err = schemas[schema].Validate(v)
	}
	if err != nil {
		b.t.Fatalf("%s: %v\n%s", schema, err, j)
	}
}

func (b *board) apply(code int, out []byte) {
	b.t.Helper()
	if code != 200 {
		b.t.Fatalf("status %d: %s", code, out)
	}
	b.last, b.raw = protocol.Response{}, out
	if err := json.Unmarshal(out, &b.last); err != nil {
		b.t.Fatal(err)
	}
	if b.last.Commit {
		b.events = nil
	}
}

// hello leaves the event buffer alone, whatever "commit" says.
func (b *board) hello(reason string) {
	b.t.Helper()
	ev := b.events
	b.apply(b.post("/v1/hello", protocol.HelloRequest{Proto: 1, FW: "test", VoicePack: 1, BootID: b.boot, Occ: b.occ(), Reason: reason}))
	b.events = ev
}

func (b *board) reboot() {
	b.t.Helper()
	b.boot, b.seq = fmt.Sprintf("%08x", rand.Uint32()), 0
	b.events, b.clock = nil, 0
	b.hello(protocol.ReasonBoot)
}

func (b *board) request(in *protocol.Input) protocol.ReportRequest {
	b.seq++
	ev := b.events
	if ev == nil {
		ev = []protocol.Event{}
	}
	return protocol.ReportRequest{BootID: b.boot, Seq: b.seq, Occ: b.occ(), Events: ev, Input: in}
}

func (b *board) report(in *protocol.Input) {
	b.t.Helper()
	b.apply(b.post("/v1/report", b.request(in)))
}

func (b *board) press() { b.t.Helper(); b.report(&protocol.Input{Src: "clock", Event: "press"}) }

// choose presses the black button.
func (b *board) choose() { b.t.Helper(); b.report(&protocol.Input{Src: "choose", Event: "press"}) }

// quickPress is a press right after the last response.
func (b *board) quickPress() { b.t.Helper(); b.now = b.now.Add(-4 * time.Second); b.press() }

// tap uses a character card.
func (b *board) tap(opponent string) string {
	b.t.Helper()
	r := httptest.NewRequest("POST", "/c/dev."+opponent+".sim-1", nil)
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	var out struct{ Applies string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); w.Code != 200 || err != nil {
		b.t.Fatalf("card: %d %s", w.Code, w.Body)
	}
	return out.Applies
}

// sounds are the keys of the last response, without the name of the opponent, which has to
// be the one of the game. Every key must have a file.
func (b *board) sounds() []string {
	b.t.Helper()
	var out []string
	for _, c := range b.last.Voice {
		if _, err := os.Stat("../../../firmware/board/sounds/low/" + c.Sys + ".wav"); err != nil {
			b.t.Fatal(err)
		}
		i := strings.LastIndex(c.Sys, "_")
		if who := c.Sys[i+1:]; game.ValidOpponent(who) && !strings.HasPrefix(c.Sys, "opponent_"+who) {
			if who != b.opponent() {
				b.t.Fatalf("%s in a game against %s", c.Sys, b.opponent())
			}
			c.Sys = c.Sys[:i]
		}
		out = append(out, c.Sys)
	}
	return out
}

func (b *board) opponent() string {
	g := b.state().Game
	if g.Mode == game.ModeTwoPlayer {
		return game.OpponentFamily
	}
	return map[int]string{game.LevelBeginner: game.OpponentBeginner, game.LevelEasy: game.OpponentEasy, game.LevelStrong: game.OpponentStrong}[g.Level]
}

func (b *board) led(s string) string {
	for _, l := range b.last.LEDs {
		if l.Sq == b.wire(sq(s)) {
			return strings.TrimSpace(l.C + " " + l.FX)
		}
	}
	return ""
}

// trail is the running light, for example "e7 e6 e5 #0080FF x2".
func (b *board) trail() string {
	if b.last.Trail == nil {
		return ""
	}
	var out []string
	for _, s := range b.last.Trail.Path {
		out = append(out, b.wire(s).String())
	}
	out = append(out, b.last.Trail.C)
	if n := b.last.Trail.Times; n > 0 {
		out = append(out, fmt.Sprintf("x%d", n))
	}
	return strings.Join(out, " ")
}

// anim is the animation with its square, for example "check e8".
func (b *board) anim() string {
	if b.last.AnimAt == nil {
		return b.last.Anim
	}
	return b.last.Anim + " " + b.wire(*b.last.AnimAt).String()
}

// swap exchanges a promoted pawn for a queen if the board asks for it.
func (b *board) swap() {
	b.t.Helper()
	if b.last.State != "promote" {
		return
	}
	s := b.state().Swap.String()
	if b.led(s) != ledRed || b.anim() != "promote "+s {
		b.t.Fatalf("swap not shown\n%s", b.raw)
	}
	p := b.lift(s)
	b.report(nil)
	if b.last.State != "promote" || b.led(s) != ledGreen {
		b.t.Fatalf("queen not asked for\n%s", b.raw)
	}
	b.place(s, chess.NewPiece(chess.Queen, p.Color()))
	b.report(nil)
}

func (b *board) state() *game.State {
	s, _, err := b.srv.Store.Load(context.Background(), "sim-1")
	if err != nil {
		b.t.Fatal(err)
	}
	return s
}

func (b *board) moves() string { return strings.Join(b.state().Game.Moves, " ") }

func (b *board) want(state string, sounds ...string) {
	b.t.Helper()
	if b.last.State != state || !slices.Equal(b.sounds(), sounds) {
		b.t.Fatalf("got %s %v, want %s %v\n%s", b.last.State, b.sounds(), state, sounds, b.raw)
	}
}

// wantSame checks that the real pieces stand exactly as in the backend's game. This is
// what the player cares about, and what occupancy alone cannot tell.
func (b *board) wantSame() {
	b.t.Helper()
	if b.last.Game == nil {
		b.t.Fatalf("no game\n%s", b.raw)
	}
	if b.last.Game.Flip != b.flip {
		b.t.Fatalf("flip is %v", b.last.Game.Flip)
	}
	want := physical(position(b.last.Game.FEN))
	if len(want) != len(b.pieces) {
		b.t.Fatalf("board has %d pieces, game %d (%s)", len(b.pieces), len(want), b.last.Game.FEN)
	}
	for s, p := range want {
		if b.pieces[s] != p {
			b.t.Fatalf("%s holds %v, game says %v (%s)", s, b.pieces[s], p, b.last.Game.FEN)
		}
	}
}

// start powers the board on with all pieces in place, after choosing the opponent, and
// starts a game with white or black in front of the player.
func (b *board) start(opponent, side string) {
	b.t.Helper()
	b.tap(opponent)
	b.hello(protocol.ReasonBoot)
	b.want("choose_side", "opponent_"+opponent, "choose_side")
	b.begin(side)
}

// begin chooses the side and starts.
func (b *board) begin(side string) {
	b.t.Helper()
	b.wantSide(false)
	if side == "black" {
		b.flip = true
		b.choose()
		b.wantSide(true)
	}
	b.press()
	if side == "black" && b.last.Game.Mode == game.ModeVsAI {
		b.want("opponent_thinking", "game_start")
		if b.last.PollMS != 2500 {
			b.t.Fatalf("poll %d", b.last.PollMS)
		}
	} else {
		b.want("await_player", "game_start")
	}
	if b.last.Anim != "start" {
		b.t.Fatalf("no start signal\n%s", b.raw)
	}
	b.report(nil)
}

// wantSide checks that the white light is on the near or far two ranks of the board.
func (b *board) wantSide(far bool) {
	b.t.Helper()
	if b.last.State != "choose_side" || len(b.last.LEDs) != 16 {
		b.t.Fatalf("no choice of side\n%s", b.raw)
	}
	for _, l := range b.last.LEDs {
		if l.C != ledWhite || (l.Sq >= 48) != far {
			b.t.Fatalf("wrong side, far=%v\n%s", far, b.raw)
		}
	}
}

// play makes and confirms alternating moves in a two-player game.
func (b *board) play(moves string) {
	b.t.Helper()
	for _, m := range strings.Fields(moves) {
		b.move(m)
		b.press()
		if n := b.state().Game.Moves; len(n) == 0 || n[len(n)-1] != m {
			b.t.Fatalf("move %s was not accepted: %s %v", m, b.last.State, b.sounds())
		}
		b.swap()
	}
}

func loadJSON(path string) (any, error) {
	f, err := http.Dir(filepath.Dir(path)).Open(filepath.Base(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return jsonschema.UnmarshalJSON(f)
}

// undoPhysically takes back one move on the real board.
func (b *board) undoPhysically(before *rules.Line, uci string) {
	b.t.Helper()
	want := physical(position(before.FEN()))
	from, to := uci[:2], uci[2:4]
	b.lift(to)
	b.report(nil)
	b.place(from, want[sq(from)])
	b.report(nil)
	for s, p := range want { // captured piece, castling rook
		if _, ok := b.pieces[s]; !ok {
			b.place(s.String(), p)
			b.report(nil)
		}
	}
	for s := range b.pieces {
		if _, ok := want[s]; !ok {
			b.lift(s.String())
			b.report(nil)
		}
	}
}

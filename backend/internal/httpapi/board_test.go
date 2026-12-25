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
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/notnil/chess"
	"github.com/santhosh-tekuri/jsonschema/v6"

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
}

func (s *script) Move(_ context.Context, _, fen string, _ int) (string, bool, error) {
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
	p := position(fen)
	ms := p.ValidMoves()
	return ms[rand.IntN(len(ms))].String(), true, nil
}

func (s *script) Hint(context.Context, string) (string, error) { return s.hint, nil }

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
	pieces map[protocol.Square]chess.Piece
	events []protocol.Event
	boot   string
	clock  int64 // ms since boot
	// The piece used to pick menu options: where it is and where it belongs.
	token, home string
	seq         int64
	last        protocol.Response
	raw         []byte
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
	b := &board{t: t, ai: &script{}, pieces: startPieces(), boot: "abcd1234"}
	b.srv = &Server{
		Machine: &game.Machine{Thinker: b.ai, PollMS: 500, Now: func() time.Time { return time.Unix(1.8e9, 0) }},
		Store:   store.NewMemory(), Auth: DevToken("dev"), Dev: true,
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
		o |= s.Bit()
	}
	return &o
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
	b.events = append(b.events, protocol.Event{Sq: sq(s), Op: protocol.Lift, T: b.tick()})
	return p
}

func (b *board) place(s string, p chess.Piece) {
	b.t.Helper()
	if _, ok := b.pieces[sq(s)]; ok {
		b.t.Fatalf("place: %s is occupied", s)
	}
	b.pieces[sq(s)] = p
	b.events = append(b.events, protocol.Event{Sq: sq(s), Op: protocol.Place, T: b.tick()})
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
func (b *board) knob()  { b.t.Helper(); b.report(&protocol.Input{Src: "knob", Event: "press"}) }
func (b *board) hold()  { b.t.Helper(); b.report(&protocol.Input{Src: "clock", Event: "long"}) }
func (b *board) rotate(d int) {
	b.t.Helper()
	b.report(&protocol.Input{Src: "knob", Event: "rotate", Delta: d})
}

// choose picks a menu option the way the player does: with a piece on the lit squares
// before a game, with the button alone during one.
func (b *board) choose(key string) {
	b.t.Helper()
	if k := b.state().Menu.Kind; k == "ingame" || k == "confirm" {
		for range 6 {
			if slices.Contains(b.voice(), key) {
				b.hold()
				return
			}
			b.press()
		}
		b.t.Fatalf("menu option %s not found", key)
	}
	if !slices.Contains(b.voice(), key) {
		b.pick(key)
	}
	b.press()
}

// pick walks one piece over the lit squares until the option is announced.
func (b *board) pick(key string) {
	b.t.Helper()
	leds := b.last.LEDs
	if b.token == "" {
		s := b.occ().Squares()[8].String()
		b.token, b.home = s, s
	}
	for _, l := range leds {
		if l.Sq.String() == b.token {
			continue
		}
		b.place(l.Sq.String(), b.lift(b.token))
		b.token = l.Sq.String()
		b.report(nil)
		if slices.Contains(b.voice(), key) {
			return
		}
	}
	b.t.Fatalf("menu option %s not found", key)
}

// tokenHome puts the piece used for the menus back.
func (b *board) tokenHome() {
	if b.token != b.home {
		b.place(b.home, b.lift(b.token))
	}
	b.token, b.home = "", ""
}

func (b *board) voice() []string {
	var out []string
	for _, c := range b.last.Voice {
		out = append(out, c.Sys)
	}
	return out
}

func (b *board) led(s string) string {
	for _, l := range b.last.LEDs {
		if l.Sq == sq(s) {
			return strings.TrimSpace(l.C + " " + l.FX)
		}
	}
	return ""
}

func (b *board) state() *game.State {
	s, _, err := b.srv.Store.Load(context.Background(), "sim-1")
	if err != nil {
		b.t.Fatal(err)
	}
	return s
}

func (b *board) moves() string { return strings.Join(b.state().Game.Moves, " ") }

func (b *board) want(state string, voice ...string) {
	b.t.Helper()
	if b.last.State != state || !slices.Equal(b.voice(), voice) {
		b.t.Fatalf("got %s %v, want %s %v\n%s", b.last.State, b.voice(), state, voice, b.raw)
	}
}

// wantSame checks that the real pieces stand exactly as in the backend's game. This is
// what the player cares about, and what occupancy alone cannot tell.
func (b *board) wantSame() {
	b.t.Helper()
	if b.last.Game == nil {
		b.t.Fatalf("no game\n%s", b.raw)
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

func (b *board) start(mode, side string) {
	b.t.Helper()
	b.hello(protocol.ReasonBoot)
	b.choose("menu_mode_" + mode)
	if mode == game.ModeVsAI {
		b.choose("menu_level_normal")
	}
	if mode != game.ModeTwoPlayer {
		b.choose("menu_side_" + side)
	}
	if b.token != b.home {
		b.want(protocol.StateSetup, "setup_start")
		b.tokenHome()
		b.report(nil)
	}
	b.token, b.home = "", ""
	b.want(protocol.StateSetup, "setup_ready")
	b.press()
}

// play makes and confirms alternating moves in a two-player game.
func (b *board) play(moves string) {
	b.t.Helper()
	for _, m := range strings.Fields(moves) {
		b.move(m)
		b.press()
		if n := b.state().Game.Moves; len(n) == 0 || n[len(n)-1] != m {
			b.t.Fatalf("move %s was not accepted: %s %v", m, b.last.State, b.voice())
		}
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

package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ifan0927/smartchess/backend/internal/engine"
	"github.com/ifan0927/smartchess/backend/internal/game"
	"github.com/ifan0927/smartchess/backend/internal/protocol"
)

func (b *board) http(method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

// parents uses the settings page: an empty body only looks.
func (b *board) parents(body string) settingsView {
	b.t.Helper()
	method := "POST"
	if body == "" {
		method = "GET"
	}
	w := b.http(method, "/p/dev.parent.sim-1/state", body)
	var v settingsView
	if err := json.Unmarshal(w.Body.Bytes(), &v); w.Code != 200 || err != nil {
		b.t.Fatalf("%d %s", w.Code, w.Body)
	}
	return v
}

func TestSettings(t *testing.T) {
	b := newBoard(t)
	v := b.parents("")
	if want := (settingsView{Volume: 6, Brightness: 40, Steps: game.Steps{Beginner: 1, Easy: 2, Strong: 3}, StepsApply: "now", Board: "new"}); v != want {
		t.Errorf("%+v", v)
	}
	if b.state() != nil {
		t.Error("GET changed the board")
	}

	b.hello(protocol.ReasonBoot)
	b.report(nil)
	if b.last.Settings != nil {
		t.Errorf("settings without a change: %s", b.raw)
	}
	if v := b.parents(`{"volume":0}`); !v.Unsent || v.Volume != 0 || v.Brightness != 40 || v.Board != "open" {
		t.Errorf("%+v", v)
	}
	b.report(nil)
	if s := b.last.Settings; s == nil || *s != (protocol.Settings{Volume: 0, Brightness: 40}) {
		t.Errorf("%s", b.raw)
	}
	if b.parents("").Unsent {
		t.Error("still unsent")
	}
	b.report(nil)
	if b.last.Settings != nil {
		t.Errorf("sent twice: %s", b.raw)
	}

	// Steps count for a game without moves. A change of the steps alone is nothing for the board.
	if v := b.parents(`{"steps":{"easy":5}}`); v.StepsApply != "now" || v.Unsent || v.Steps != (game.Steps{Beginner: 1, Easy: 5, Strong: 3}) {
		t.Errorf("%+v", v)
	}
	b.report(nil)
	b.begin("white")
	b.playVsAI("e2e4 e7e5")
	if b.ai.strength != engine.Easy.At(5) {
		t.Errorf("strength %d", b.ai.strength)
	}

	// During a game they wait for the next one, and the brightness for the next lift.
	if v := b.parents(`{"steps":{"easy":1},"brightness":100}`); v.StepsApply != "next_game" || v.Board != "playing" || !v.Unsent {
		t.Errorf("%+v", v)
	}
	b.playVsAI("g1f3 g8f6")
	if b.ai.strength != engine.Easy.At(5) || b.parents("").Unsent {
		t.Errorf("strength %d", b.ai.strength)
	}
	b.now = b.now.Add(3 * time.Hour)
	if v := b.parents(""); v.Board != "quiet" || v.SeenSeconds != 3*3600 {
		t.Errorf("%+v", v)
	}
	b.pieces = startPieces()
	b.report(nil)
	b.begin("white")
	b.playVsAI("e2e4 e7e5")
	if b.ai.strength != engine.Easy.At(1) {
		t.Errorf("strength %d", b.ai.strength)
	}

	// The defaults still count for what the parents never touched.
	b.srv.Machine.Steps = game.Steps{Beginner: 4, Easy: 4, Strong: 4}
	if v := b.parents(""); v.Steps != (game.Steps{Beginner: 4, Easy: 1, Strong: 4}) {
		t.Errorf("%+v", v)
	}
}

// A response that got lost is sent again with the settings in it.
func TestSettingsSurviveALostResponse(t *testing.T) {
	b := newBoard(t)
	b.hello(protocol.ReasonBoot)
	b.parents(`{"volume":10}`)
	req := b.request(nil)
	b.post("/v1/report", req)
	if _, out := b.post("/v1/report", req); !strings.Contains(string(out), `"volume":10`) {
		t.Errorf("%s", out)
	}
	b.hello(protocol.ReasonResync)
	if s := b.last.Settings; s == nil || s.Volume != 10 {
		t.Errorf("%s", b.raw)
	}
}

// Two players on their own have no game here, but the board is in use and takes settings.
func TestSettingsInFreePlay(t *testing.T) {
	b := newBoard(t)
	b.tap("two")
	b.hello(protocol.ReasonBoot)
	b.move("e2e4")
	b.report(nil)
	b.now = b.now.Add(5 * time.Minute)
	if v := b.parents(`{"volume":3}`); v.Board != "playing" || !v.Unsent {
		t.Errorf("%+v", v)
	}
	b.report(nil)
	if s := b.last.Settings; s == nil || s.Volume != 3 || b.last.State != protocol.StateFreePlay {
		t.Errorf("%s", b.raw)
	}
}

func TestSettingsPage(t *testing.T) {
	b := newBoard(t)
	parent, strong := strings.Repeat("Pa7", 8), strings.Repeat("Ab3", 8)
	cards, err := ParseCards(parent + ":sim-1:parent," + strong + ":sim-1:strong")
	if err != nil {
		t.Fatal(err)
	}
	b.srv.Cards = cards
	w := b.http("GET", "/p/"+parent, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "sim-1") || strings.Contains(w.Body.String(), parent) ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("%d %v", w.Code, w.Header())
	}
	if w := b.http("GET", "/p/icon.png", ""); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
		t.Error(w.Code)
	}
	// Each kind of card only opens its own page.
	for _, r := range [][2]string{
		{"GET", "/p/" + strong}, {"GET", "/p/" + strong + "/state"}, {"POST", "/p/" + strong + "/state"},
		{"GET", "/c/" + parent}, {"POST", "/c/" + parent}, {"GET", "/p/" + parent + "x/state"},
	} {
		if w := b.http(r[0], r[1], "{}"); w.Code != 404 {
			t.Errorf("%s: %d", r, w.Code)
		}
	}
	for _, bad := range []string{`{"volume":11}`, `{"volume":-1}`, `{"brightness":0}`, `{"brightness":101}`, `{"steps":{"easy":6}}`, `{"steps":{"strong":-1}}`, `{"volume":"loud"}`, `x`} {
		if w := b.http("POST", "/p/"+parent+"/state", bad); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if b.state() != nil {
		t.Error("something changed the board")
	}
}

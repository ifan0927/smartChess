package httpapi

import (
	_ "embed"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"github.com/ifan0927/smartchess/backend/internal/engine"
	"github.com/ifan0927/smartchess/backend/internal/game"
)

// The parents' settings page, /p/<code>. The code comes from the parents' card and is a
// secret of its own: a character card can't open this page. It stays in the address,
// because a page on the iPhone home screen shares no cookies or storage with Safari.

// minBrightness keeps the board usable: without lights nobody can play.
const minBrightness = 10

const (
	// openFor: a board that waits for the first move asks every 2 s.
	openFor = 15 * time.Second
	// playingFor is how long a game without a request still counts as being played.
	playingFor = 30 * time.Minute
)

// settingsView is what the page shows.
type settingsView struct {
	Volume     int        `json:"volume"`
	Brightness int        `json:"brightness"`
	Steps      game.Steps `json:"steps"`
	// Unsent: the board has not picked up the volume and brightness yet.
	Unsent bool `json:"unsent"`
	// StepsApply is "now" if new steps count for the game that is being set up.
	StepsApply string `json:"steps_apply"`
	// Board is "new" (never connected), "open" (on, no game), "playing" or "quiet" (no
	// request for a while: switched off, or nobody plays).
	Board string `json:"board"`
	// SeenSeconds is the time since the last request of the board.
	SeenSeconds int64 `json:"seen_seconds"`
}

func (s *Server) view(st *game.State) settingsView {
	v := settingsView{
		Volume: st.Settings.Volume, Brightness: st.Settings.Brightness,
		Steps: s.Machine.StepsOf(st), Unsent: st.Unsent, StepsApply: "next_game", Board: "new",
	}
	if st.StepsApplyNow() {
		v.StepsApply = "now"
	}
	if st.Session.SeenAt.IsZero() {
		return v
	}
	seen := max(0, s.Machine.Now().Sub(st.Session.SeenAt))
	v.SeenSeconds = int64(seen.Seconds())
	// In free play the board only asks often for a while, and the players may think for longer.
	waiting := st.Waiting() && st.Phase != game.PhaseFree
	switch {
	case waiting && seen < openFor:
		v.Board = "open"
	case !waiting && seen < playingFor:
		v.Board = "playing"
	default:
		v.Board = "quiet"
	}
	return v
}

// settingsPatch changes the fields that are present.
type settingsPatch struct {
	Volume     *int       `json:"volume"`
	Brightness *int       `json:"brightness"`
	Steps      game.Steps `json:"steps"`
}

func (p settingsPatch) validate() error {
	if p.Volume != nil && (*p.Volume < 0 || *p.Volume > 10) {
		return errors.New("volume must be 0 to 10")
	}
	if p.Brightness != nil && (*p.Brightness < minBrightness || *p.Brightness > 100) {
		return errors.New("brightness must be 10 to 100")
	}
	for _, n := range []int{p.Steps.Beginner, p.Steps.Easy, p.Steps.Strong} {
		if n < 0 || n > engine.Steps {
			return errors.New("steps must be 1 to 5")
		}
	}
	return nil
}

//go:embed settings.html
var settingsHTML string

var settingsTmpl = template.Must(template.New("settings").Parse(settingsHTML))

//go:embed icon.png
var iconPNG []byte

// settingsPage only shows the page and reads nothing but the code. The page asks for the
// rest, so that link previews neither change nor show anything.
func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	c, ok := s.card(r, true)
	status, problem := http.StatusOK, ""
	switch {
	case ok && !s.allowSettings(c.Board), !ok && !s.allowAnonymous():
		status, problem = http.StatusTooManyRequests, "太多人在用了，等一下再試"
	case !ok:
		status, problem = http.StatusNotFound, "這個連結不能用了"
	}
	nonce := pageHeaders(w)
	w.WriteHeader(status)
	_ = settingsTmpl.Execute(w, struct{ Nonce, Problem string }{nonce, problem})
}

func settingsIcon(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(iconPNG)
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	s.settings(w, r, func(board string) (any, error) {
		st, _, err := s.Store.Load(r.Context(), board)
		if err != nil {
			return nil, err
		}
		if st == nil {
			st = game.New()
		}
		return s.view(st), nil
	})
}

func (s *Server) setSettings(w http.ResponseWriter, r *http.Request) {
	s.settings(w, r, func(board string) (any, error) {
		var p settingsPatch
		if err := decode(w, r, &p); err != nil {
			return nil, err
		}
		if err := p.validate(); err != nil {
			return nil, badRequest(err)
		}
		return s.update(r.Context(), board, func(st *game.State) (any, error) {
			st.ChangeSettings(p.Volume, p.Brightness, p.Steps)
			slog.Info("settings changed", "board", board, "settings", st.Settings, "steps", s.Machine.StepsOf(st))
			return s.view(st), nil
		})
	})
}

// settings answers a request of the page with JSON.
func (s *Server) settings(w http.ResponseWriter, r *http.Request, f func(board string) (any, error)) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code}})
	}
	c, ok := s.card(r, true)
	if ok && !s.allowSettings(c.Board) || !ok && !s.allowAnonymous() {
		fail(http.StatusTooManyRequests, "too_many_requests")
		return
	}
	if !ok {
		fail(http.StatusNotFound, "unknown_card")
		return
	}
	v, err := f(c.Board)
	if err != nil {
		pe := toProtocolError(err)
		if pe.Status >= 500 {
			slog.Error("settings failed", "board", c.Board, "err", err)
		}
		fail(pe.Status, pe.Code)
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

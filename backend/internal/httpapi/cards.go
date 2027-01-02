package httpapi

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/ifan0927/smartchess/backend/internal/game"
)

// Character cards. Each NFC card (or QR code) holds the address /c/<code>. A phone opens
// the page, the page sends the POST, and the board picks up its new opponent.
//
// The code is the only secret: whoever has it can choose the opponent of one board,
// and nothing else. Removing it from the configuration disables the card.

// Card is what a code stands for.
// Parent in place of an opponent marks the code of the settings page, see settings.go.
type Card struct{ Board, Opponent string }

// Parent marks the parents' card. It is no opponent: each kind of card only opens its own page.
const Parent = "parent"

// Cards finds the card of a code.
type Cards interface {
	Card(ctx context.Context, code string) (Card, bool)
}

// StaticCards maps codes to cards.
type StaticCards map[string]Card

// Card implements Cards.
func (s StaticCards) Card(_ context.Context, code string) (Card, bool) {
	c, ok := s[code]
	return c, ok
}

// DevCards accepts "dev.<opponent>.<board>" for every simulator board. Local use only.
type DevCards struct{}

// Card implements Cards.
func (DevCards) Card(_ context.Context, code string) (Card, bool) {
	p := strings.SplitN(code, ".", 3)
	if len(p) != 3 || p[0] != "dev" || p[1] != Parent && !game.ValidOpponent(p[1]) ||
		!strings.HasPrefix(p[2], "sim-") || !boardRe.MatchString(p[2]) {
		return Card{}, false
	}
	return Card{Board: p[2], Opponent: p[1]}, true
}

// Codes must be too long to guess.
var codeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{20,64}$`)

// ParseCards reads "code:board:opponent,code:board:opponent". Several codes may stand for
// the same opponent. Errors never contain a code.
func ParseCards(spec string) (StaticCards, error) {
	cards := StaticCards{}
	if strings.TrimSpace(spec) == "" {
		return cards, nil
	}
	for i, e := range strings.Split(spec, ",") {
		p := strings.Split(strings.TrimSpace(e), ":")
		switch {
		case len(p) != 3:
			return nil, fmt.Errorf("CARDS: entry %d is not code:board:opponent", i+1)
		case !codeRe.MatchString(p[0]):
			return nil, fmt.Errorf("CARDS: the code of entry %d needs 20 to 64 letters or digits (use -new-cards)", i+1)
		case !boardRe.MatchString(p[1]):
			return nil, fmt.Errorf("CARDS: invalid board in entry %d", i+1)
		case p[2] != Parent && !game.ValidOpponent(p[2]):
			return nil, fmt.Errorf("CARDS: unknown opponent in entry %d", i+1)
		}
		if _, dup := cards[p[0]]; dup {
			return nil, fmt.Errorf("CARDS: the code of entry %d is used twice", i+1)
		}
		cards[p[0]] = Card{Board: p[1], Opponent: p[2]}
	}
	return cards, nil
}

// NewCards returns a CARDS value with fresh random codes: one card per opponent and the
// parents' card.
func NewCards(board string) string {
	var out []string
	for _, o := range []string{game.OpponentBeginner, game.OpponentEasy, game.OpponentStrong, game.OpponentFamily, game.OpponentTwo, Parent} {
		out = append(out, rand.Text()+":"+board+":"+o)
	}
	return strings.Join(out, ",")
}

// card finds the card of a request: the parents' card or one with an opponent.
func (s *Server) card(r *http.Request, parent bool) (Card, bool) {
	if s.Cards == nil {
		return Card{}, false
	}
	c, ok := s.Cards.Card(r.Context(), r.PathValue("code"))
	return c, ok && (c.Opponent == Parent) == parent
}

//go:embed card.html
var cardHTML string

var cardTmpl = template.Must(template.New("card").Parse(cardHTML))

type cardView struct{ Opponent, Text string }

// pageHeaders sets the headers of a page whose address is a secret, and returns the nonce for
// its style and script.
func pageHeaders(w http.ResponseWriter) string {
	nonce := rand.Text()
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; "+
		"style-src 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'")
	return nonce
}

func (s *Server) renderCard(w http.ResponseWriter, status int, v cardView) {
	nonce := pageHeaders(w)
	w.WriteHeader(status)
	_ = cardTmpl.Execute(w, struct {
		cardView
		Nonce string
	}{v, nonce})
}

// cardPage only shows the page. It must not change anything: messengers and browsers
// fetch links for previews.
func (s *Server) cardPage(w http.ResponseWriter, r *http.Request) {
	c, ok := s.card(r, false)
	if ok && !s.allowCard(c.Board) || !ok && !s.allowAnonymous() {
		s.renderCard(w, http.StatusTooManyRequests, cardView{Text: "太多人在碰卡片了，等一下再試"})
		return
	}
	if !ok {
		s.renderCard(w, http.StatusNotFound, cardView{Text: "這張卡片不能用了"})
		return
	}
	s.renderCard(w, http.StatusOK, cardView{Opponent: c.Opponent, Text: "正在通知棋盤…"})
}

// noCardPage is where the page moves to when it is done, so that reloading an old tab
// days later does not change the opponent again.
func (s *Server) noCardPage(w http.ResponseWriter, _ *http.Request) {
	s.renderCard(w, http.StatusOK, cardView{Text: "用手機碰一下角色卡，就能換對手"})
}

func (s *Server) useCard(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code}})
	}
	c, ok := s.card(r, false)
	if ok && !s.allowCard(c.Board) || !ok && !s.allowAnonymous() {
		fail(http.StatusTooManyRequests, "too_many")
		return
	}
	if !ok {
		fail(http.StatusNotFound, "unknown_card")
		return
	}
	now, err := s.update(r.Context(), c.Board, func(st *game.State) (any, error) {
		return st.SelectOpponent(c.Opponent, s.Machine.Now()), nil
	})
	if err != nil {
		slog.Error("card failed", "board", c.Board, "err", err)
		fail(http.StatusServiceUnavailable, "internal")
		return
	}
	applies := "next_game"
	if now.(bool) {
		applies = "now"
	}
	slog.Info("card used", "board", c.Board, "opponent", c.Opponent, "applies", applies)
	_ = json.NewEncoder(w).Encode(map[string]string{"opponent": c.Opponent, "applies": applies})
}

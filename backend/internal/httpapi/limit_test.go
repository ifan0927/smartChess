package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLimits(t *testing.T) {
	b := newBoard(t)
	now := time.Unix(1.8e9, 0)
	l := DefaultLimits()
	for _, x := range []*limiter{l.board, l.card, l.anonymous} {
		x.now = func() time.Time { return now }
	}
	b.srv.Limits = l
	do := func(method, path, board, token string) int {
		r := httptest.NewRequest(method, path, strings.NewReader("{"))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Board-Id", board)
		w := httptest.NewRecorder()
		b.h.ServeHTTP(w, r)
		return w.Code
	}
	// drain sends n requests that pass with code ok, and one more that must not.
	drain := func(name string, n, ok, limited int, req func() int) {
		t.Helper()
		for i := range n {
			if c := req(); c != ok {
				t.Fatalf("%s: request %d got %d", name, i, c)
			}
		}
		if c := req(); c != limited {
			t.Fatalf("%s: %d after the burst", name, c)
		}
	}
	wrongToken := func() int { return do("POST", "/v1/report", "sim-1", "nope") }
	report := func() int { return do("POST", "/v1/report", "sim-1", "dev") }

	drain("anonymous", 40, 401, 503, wrongToken)
	if c := do("GET", "/c/unknown", "", ""); c != 429 {
		t.Errorf("unknown card: %d", c)
	}
	// Neither strangers nor cards use up what the board needs, and boards are separate.
	drain("card", 10, 200, 429, func() int { return do("GET", "/c/dev.easy.sim-1", "", "") })
	if c := do("POST", "/c/dev.easy.sim-1", "", ""); c != 429 {
		t.Errorf("card POST: %d", c)
	}
	drain("board", 50, 400, 503, report)
	if c := do("POST", "/v1/report", "sim-2", "dev"); c != 400 {
		t.Errorf("another board: %d", c)
	}
	if c := do("GET", "/healthz", "", ""); c != 200 {
		t.Errorf("healthz: %d", c)
	}
	now = now.Add(time.Second)
	drain("board after 1 s", 10, 400, 503, report)
}

package httpapi

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/ifan0927/smartchess/backend/internal/protocol"
)

// Limits are the request rate limits. They count per board and per card owner, never per
// client address: behind a Cloudflare Tunnel every connection comes from the same
// address, and a header with the real one could be forged from inside the cluster.
//
// Requests without valid credentials share one bucket of their own, so a flood of them
// can't slow down a real board. Limiting by address is left to Cloudflare.
type Limits struct{ board, card, settings, anonymous *limiter }

// DefaultLimits is far above what a board needs: it has one request in flight, polls every
// 500 ms and merges the changes that happen meanwhile.
func DefaultLimits() *Limits {
	return &Limits{
		board:     newLimiter("board", 10, 50),
		card:      newLimiter("card", 1, 10),
		settings:  newLimiter("settings", 5, 30), // several phones, each asks every 3 s
		anonymous: newLimiter("anonymous", 20, 40),
	}
}

func (s *Server) allowBoard(board string) bool { return s.Limits == nil || s.Limits.board.allow(board) }
func (s *Server) allowCard(board string) bool  { return s.Limits == nil || s.Limits.card.allow(board) }
func (s *Server) allowSettings(board string) bool {
	return s.Limits == nil || s.Limits.settings.allow(board)
}
func (s *Server) allowAnonymous() bool { return s.Limits == nil || s.Limits.anonymous.allow("") }

const tooMany = "too many requests, retry later"

// errTooMany is a 503 and not a 429: by the protocol a board retries any 5xx with the same
// seq and a growing delay, while a 4xx would make it drop the request.
func errTooMany() error {
	return &protocol.Error{Status: http.StatusServiceUnavailable, Code: protocol.CodeInternal, Message: tooMany}
}

// limiter keeps one token bucket per key. Keys must come from the configuration, not from
// the client, because buckets are never removed.
type limiter struct {
	name        string
	rate, burst float64 // tokens per second, bucket size
	now         func() time.Time

	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	tokens       float64
	last, warned time.Time
}

func newLimiter(name string, rate, burst float64) *limiter {
	return &limiter{name: name, rate: rate, burst: burst, now: time.Now, buckets: map[string]*bucket{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.buckets[key]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true
	}
	if now.Sub(b.warned) >= time.Minute { // a flood must not fill the log
		b.warned = now
		slog.Warn("rate limit reached", "limit", l.name, "board", key)
	}
	return false
}

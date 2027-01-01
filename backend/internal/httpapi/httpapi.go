// Package httpapi serves the board protocol over HTTP.
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ifan0927/smartchess/backend/internal/game"
	"github.com/ifan0927/smartchess/backend/internal/protocol"
	"github.com/ifan0927/smartchess/backend/internal/rules"
	"github.com/ifan0927/smartchess/backend/internal/store"
)

// Authenticator decides whether a token is valid for a board.
type Authenticator interface {
	Check(ctx context.Context, board, token string) bool
}

// StaticTokens maps board ids to their tokens.
type StaticTokens map[string]string

// Check implements Authenticator.
func (s StaticTokens) Check(_ context.Context, board, token string) bool {
	want, ok := s[board]
	return ok && want != "" && equal(want, token)
}

// DevToken accepts one token for every simulator board ("sim-..."). Local use only.
type DevToken string

// Check implements Authenticator.
func (d DevToken) Check(_ context.Context, board, token string) bool {
	return strings.HasPrefix(board, "sim-") && equal(string(d), token)
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// Server implements the /v1 endpoints.
type Server struct {
	Machine *game.Machine
	Store   store.Store
	Auth    Authenticator
	Cards   Cards    // character cards, nil without any
	Limits  *Limits  // request rate limits, nil = none
	Origins []string // allowed CORS origins
	// Dev adds GET /v1/debug/game and allows CORS from any localhost port.
	Dev bool

	locks sync.Map // board id -> *sync.Mutex
}

const maxBody = 256 << 10

var boardRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Handler returns the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/hello", s.board(s.hello))
	mux.HandleFunc("POST /v1/report", s.board(s.report))
	// AI voice lines are not generated yet: every id is unknown.
	mux.HandleFunc("GET /v1/voice/{id}", s.board(func(http.ResponseWriter, *http.Request, string) (any, error) {
		return nil, &protocol.Error{Status: http.StatusNotFound, Code: "not_found", Message: "unknown voice id"}
	}))
	if s.Dev {
		mux.HandleFunc("GET /v1/debug/game", s.board(s.debugGame))
	}
	mux.HandleFunc("GET /c/{code}", s.cardPage)
	mux.HandleFunc("POST /c/{code}", s.useCard)
	mux.HandleFunc("GET /c/{$}", s.noCardPage)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	return s.cors(mux)
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && s.allowed(o) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", o)
			h.Add("Vary", "Origin")
			h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Board-Id")
			h.Set("Access-Control-Max-Age", "600")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) allowed(origin string) bool {
	if slices.Contains(s.Origins, origin) {
		return true
	}
	u, err := url.Parse(origin)
	return s.Dev && err == nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
}

type handler func(w http.ResponseWriter, r *http.Request, board string) (any, error)

// board authenticates the request and writes the result or the protocol error.
func (s *Server) board(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		board := r.Header.Get("X-Board-Id")
		token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		var body any
		var err error
		known := bearer && boardRe.MatchString(board) && s.Auth.Check(r.Context(), board, token)
		if known && !s.allowBoard(board) || !known && !s.allowAnonymous() {
			err = errTooMany()
		} else if !known {
			err = &protocol.Error{Status: http.StatusUnauthorized, Code: protocol.CodeUnauthorized, Message: "unknown board or token"}
		} else {
			body, err = h(w, r, board)
		}
		status := http.StatusOK
		if err != nil {
			pe := toProtocolError(err)
			if pe.Status >= 500 && pe.Message != tooMany { // the limiter logs those
				slog.Error("request failed", "path", r.URL.Path, "board", board, "err", err)
			}
			status, body = pe.Status, pe
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
		slog.Debug("request", "path", r.URL.Path, "board", board, "status", status, "ms", time.Since(start).Milliseconds())
	}
}

func toProtocolError(err error) *protocol.Error {
	var pe *protocol.Error
	switch {
	case errors.As(err, &pe):
		return pe
	case errors.Is(err, store.ErrConflict):
		// The board retries the same seq and gets the state the other request left.
		return &protocol.Error{Status: http.StatusServiceUnavailable, Code: protocol.CodeInternal, Message: "concurrent update, retry"}
	}
	return &protocol.Error{Status: http.StatusInternalServerError, Code: protocol.CodeInternal, Message: "internal error"}
}

func badRequest(err error) error {
	return &protocol.Error{Status: http.StatusBadRequest, Code: protocol.CodeBadRequest, Message: err.Error()}
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		return badRequest(err)
	}
	return nil
}

func (s *Server) hello(w http.ResponseWriter, r *http.Request, board string) (any, error) {
	var req protocol.HelloRequest
	if err := decode(w, r, &req); err != nil {
		return nil, err
	}
	if req.Proto != protocol.Version {
		return nil, &protocol.Error{Status: http.StatusUpgradeRequired, Code: protocol.CodeProtoUnsupported, Message: "this backend speaks protocol 1"}
	}
	if err := req.Validate(); err != nil {
		return nil, badRequest(err)
	}
	return s.update(r.Context(), board, func(st *game.State) (any, error) {
		return s.Machine.Hello(r.Context(), st, &req)
	})
}

func (s *Server) report(w http.ResponseWriter, r *http.Request, board string) (any, error) {
	var req protocol.ReportRequest
	if err := decode(w, r, &req); err != nil {
		return nil, err
	}
	if err := req.Validate(); err != nil {
		return nil, badRequest(err)
	}
	return s.update(r.Context(), board, func(st *game.State) (any, error) {
		return s.Machine.Report(r.Context(), st, &req)
	})
}

// update runs one read-modify-write cycle. The state is only saved when f succeeds, so
// the board can retry a failed request with the same seq.
func (s *Server) update(ctx context.Context, board string, f func(*game.State) (any, error)) (any, error) {
	l, _ := s.locks.LoadOrStore(board, &sync.Mutex{})
	mu := l.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	st, rev, err := s.Store.Load(ctx, board)
	if err != nil {
		return nil, err
	}
	if st == nil {
		st = game.New()
	}
	resp, err := f(st)
	if err != nil {
		return nil, err
	}
	return resp, s.Store.Save(ctx, board, st, rev)
}

// debugGame returns the current (or just finished) game for the simulator's side panel.
func (s *Server) debugGame(_ http.ResponseWriter, r *http.Request, board string) (any, error) {
	st, _, err := s.Store.Load(r.Context(), board)
	if err != nil {
		return nil, err
	}
	if st == nil || st.Game == nil {
		return map[string]any{"game": nil}, nil
	}
	l, err := rules.Replay(st.Game.Moves)
	if err != nil {
		return nil, err
	}
	return map[string]any{"game": st.Game, "fen": l.FEN(), "san": l.SAN()}, nil
}

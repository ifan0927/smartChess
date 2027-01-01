// Command server is the smart chessboard backend.
//
//	go run ./cmd/server -dev
//
// serves the API and the board simulator on http://localhost:8080/simulator/.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ifan0927/smartchess/backend/internal/engine"
	"github.com/ifan0927/smartchess/backend/internal/game"
	"github.com/ifan0927/smartchess/backend/internal/httpapi"
	"github.com/ifan0927/smartchess/backend/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// The opponent's thinking time. The board asks every 500 ms, which adds to it.
const (
	thinkMin = 500 * time.Millisecond
	thinkMax = 2200 * time.Millisecond
)

func run() error {
	dev := flag.Bool("dev", false, "local development: serve the simulator, accept token \"dev\" for sim-* boards")
	addr := flag.String("addr", "", "listen address (default localhost:8080 with -dev, otherwise :$PORT)")
	data := flag.String("data", env("DATA_DIR", ".data"), "directory for board states, or \"memory\"")
	enginePath := flag.String("engine", env("ENGINE", "auto"), "auto, builtin, or the path of a Stockfish binary")
	maiaDir := flag.String("maia", os.Getenv("MAIA_DIR"), "directory of an unpacked maia3-uci release; Maia then plays instead of -engine")
	aiDelay := flag.Duration("ai-delay", 0, "fixed thinking time of the opponent, e.g. 3s, to try the waiting screens")
	repo := flag.String("repo", "..", "repository root, for the simulator files (-dev only)")
	hints := flag.Bool("hints", os.Getenv("HINTS") == "1", "a press without a move shows a suggestion")
	maxSearches := flag.Int("max-searches", 1, "engine searches running at the same time over all boards")
	newCards := flag.String("new-cards", "", "print a CARDS value with new random codes for this board, and exit")
	flag.Parse()

	if *newCards != "" {
		fmt.Println(httpapi.NewCards(*newCards))
		return nil
	}

	if *dev {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}
	if *addr == "" {
		*addr = ":" + env("PORT", "8080")
		if *dev {
			*addr = "localhost:" + env("PORT", "8080")
		}
	}

	auth, err := authenticator(*dev, os.Getenv("BOARD_TOKENS"))
	if err != nil {
		return err
	}
	static, err := httpapi.ParseCards(os.Getenv("CARDS"))
	if err != nil {
		return err
	}
	var cards httpapi.Cards = static
	if *dev && len(static) == 0 {
		cards = httpapi.DevCards{}
	}
	var st store.Store = store.NewMemory()
	if *data != "memory" {
		if st, err = store.NewFile(*data); err != nil {
			return err
		}
	}
	steps := game.DefaultSteps
	for name, step := range map[string]*int{"BEGINNER": &steps.Beginner, "EASY": &steps.Easy, "STRONG": &steps.Strong} {
		if *step, err = engine.ParseStep(os.Getenv("OPPONENT_"+name), *step); err != nil {
			return fmt.Errorf("OPPONENT_%s: %w", name, err)
		}
	}
	set, closeEngine, err := engines(*enginePath, *maiaDir)
	if err != nil {
		return err
	}
	defer closeEngine()
	pace := engine.Delayed{Opponent: set.Play, Min: thinkMin, Max: thinkMax}
	if *aiDelay > 0 {
		pace.Min, pace.Max = *aiDelay, *aiDelay
	}
	set.Play = pace

	api := &httpapi.Server{
		Machine: &game.Machine{
			Thinker: &engine.Thinker{Set: set, Wait: 450 * time.Millisecond, Max: *maxSearches},
			PollMS:  500,
			Help:    *hints,
			Now:     time.Now,
			Steps:   steps,
		},
		Store: st, Auth: auth, Cards: cards, Limits: httpapi.DefaultLimits(), Dev: *dev,
		Origins: strings.FieldsFunc(os.Getenv("CORS_ORIGINS"), func(r rune) bool { return r == ',' || r == ' ' }),
	}
	mux := http.NewServeMux()
	mux.Handle("/", api.Handler())
	if *dev {
		serveSimulator(mux, *repo)
		slog.Info("simulator", "url", "http://"+*addr+"/simulator/")
	}

	srv := &http.Server{
		Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		// Longer than the 90 s after which cloudflared drops an idle connection. Otherwise it
		// could send a request on a connection that is just being closed here.
		IdleTimeout: 2 * time.Minute,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	slog.Info("opponents", "steps", steps)
	slog.Info("listening", "addr", *addr, "data", *data)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-drained // ListenAndServe returns before the last requests are done
	return nil
}

// minToken is the shortest token accepted without -dev. The token is the only thing that
// protects a board on the internet.
const minToken = 24

// authenticator parses BOARD_TOKENS ("board:token,board:token"). Without it only -dev
// starts, so a deployment can't be left open by accident.
func authenticator(dev bool, spec string) (httpapi.Authenticator, error) {
	if spec == "" {
		if dev {
			return httpapi.DevToken("dev"), nil
		}
		return nil, errors.New("BOARD_TOKENS is not set (use -dev for local development)")
	}
	tokens := httpapi.StaticTokens{}
	for i, p := range strings.Split(spec, ",") {
		board, token, ok := strings.Cut(strings.TrimSpace(p), ":")
		if !ok || board == "" || token == "" {
			return nil, fmt.Errorf("BOARD_TOKENS: entry %d is not board:token", i+1)
		}
		if !dev && len(token) < minToken {
			return nil, fmt.Errorf("BOARD_TOKENS: the token of entry %d is shorter than %d characters (try: openssl rand -hex 24)", i+1, minToken)
		}
		tokens[board] = token
	}
	return tokens, nil
}

// engines returns the opponents: Maia if it is there, otherwise Stockfish, otherwise the
// built-in engine, which also takes over when one of the others fails.
func engines(path, maiaDir string) (engine.Set, func(), error) {
	set, stop, err := searchEngine(path)
	if err != nil || maiaDir == "" {
		return set, stop, err
	}
	m, err := engine.NewMaia(maiaDir)
	if err != nil {
		return engine.Set{}, nil, err
	}
	if _, err := exec.LookPath(m.UCI.Path); err != nil {
		return engine.Set{}, nil, err
	}
	slog.Info("using Maia", "dir", maiaDir)
	// The fallback is not Stockfish: both together do not fit into the memory limit.
	set.Play = engine.WithFallback{Primary: m, Fallback: engine.Builtin{}}
	return set, func() { stop(); m.UCI.Close() }, nil
}

func searchEngine(path string) (engine.Set, func(), error) {
	switch path {
	case "builtin":
		return engine.BuiltinSet(), func() {}, nil
	case "auto":
		path = ""
		for _, c := range []string{"stockfish", "/usr/games/stockfish", "/opt/homebrew/bin/stockfish"} {
			if p, err := exec.LookPath(c); err == nil {
				path = p
				break
			}
		}
		if path == "" {
			slog.Info("Stockfish not found, using the built-in engine")
			return engine.BuiltinSet(), func() {}, nil
		}
	default:
		if _, err := exec.LookPath(path); err != nil {
			return engine.Set{}, nil, err
		}
	}
	slog.Info("Stockfish found", "path", path)
	f := engine.NewStockfish(path)
	o := engine.WithFallback{Primary: f, Fallback: engine.Builtin{}}
	return engine.Set{Play: o, Hint: o}, f.UCI.Close, nil
}

func serveSimulator(mux *http.ServeMux, repo string) {
	for _, dir := range []string{"simulator", "docs/protocol", "firmware/board/sounds"} {
		files := http.StripPrefix("/"+dir+"/", http.FileServer(http.Dir(filepath.Join(repo, dir))))
		mux.HandleFunc("GET /"+dir+"/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache") // always pick up edits
			files.ServeHTTP(w, r)
		})
	}
	// Tells the simulator that it is served by a real backend.
	mux.HandleFunc("GET /simulator/dev-backend.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"dev"}` + "\n"))
	})
	mux.Handle("GET /{$}", http.RedirectHandler("/simulator/", http.StatusFound))
}

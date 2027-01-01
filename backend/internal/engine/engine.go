// Package engine provides the computer opponents.
package engine

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Opponent produces the next move for the side not controlled by the board.
type Opponent interface {
	// NextMove returns a UCI move string (e.g. "e2e4") for the given FEN.
	NextMove(ctx context.Context, fen string) (string, error)
}

// Levels are the strengths of the computer opponents.
const (
	Easy = iota
	Strong
	NumLevels
)

// Set is one opponent per strength plus the engine behind "help me think".
type Set struct {
	Levels [NumLevels]Opponent
	Hint   Opponent
}

// WithFallback asks Fallback when Primary fails, so an engine crash never stops a game.
type WithFallback struct{ Primary, Fallback Opponent }

// NextMove implements Opponent.
func (o WithFallback) NextMove(ctx context.Context, fen string) (string, error) {
	mv, err := o.Primary.NextMove(ctx, fen)
	if err == nil {
		return mv, nil
	}
	slog.Error("engine failed, using the fallback", "err", err, "fen", fen)
	return o.Fallback.NextMove(ctx, fen)
}

// Delayed adds a minimum thinking time, to try the "opponent_thinking" screens.
type Delayed struct {
	Opponent
	Min time.Duration
}

// NextMove implements Opponent.
func (o Delayed) NextMove(ctx context.Context, fen string) (string, error) {
	t := time.NewTimer(o.Min)
	defer t.Stop()
	mv, err := o.Opponent.NextMove(ctx, fen)
	select {
	case <-t.C:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return mv, err
}

// searchTimeout bounds one search. Engines normally answer much faster.
const searchTimeout = 15 * time.Second

// jobTTL is how long an unclaimed result is kept (e.g. the player used undo meanwhile).
const jobTTL = 5 * time.Minute

type job struct {
	started time.Time
	done    chan struct{}
	move    string
	err     error
}

// Thinker runs searches that may outlive the request that started them. Jobs live in
// memory only: if the instance is recycled, the board's next poll starts a new search.
type Thinker struct {
	Set  Set
	Wait time.Duration // how long one request waits before the board has to poll
	Max  int           // searches running at the same time over all boards, at least 1

	mu    sync.Mutex
	jobs  map[string]*job
	once  sync.Once
	slots chan struct{}
}

// acquire waits for one of the Max search slots. Give it back with release.
func (t *Thinker) acquire(ctx context.Context) error {
	t.once.Do(func() { t.slots = make(chan struct{}, max(t.Max, 1)) })
	select {
	case t.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *Thinker) release() { <-t.slots }

// Move returns the opponent's move, or ready=false while the search is still running.
// key identifies the turn; asking again with the same key joins the running search.
// When all search slots are taken it also returns ready=false: the board polls again, so
// nothing queues up here.
func (t *Thinker) Move(ctx context.Context, key, fen string, level int) (move string, ready bool, err error) {
	wait, cancel := context.WithTimeout(ctx, t.Wait)
	defer cancel()
	j := t.running(key)
	if j == nil && t.acquire(wait) == nil {
		j = t.start(key, fen, t.Set.Levels[min(max(level, 0), NumLevels-1)])
	}
	if j == nil {
		return "", false, ctx.Err()
	}
	select {
	case <-j.done:
	case <-wait.Done():
		return "", false, ctx.Err() // nil when only the wait is over
	}
	t.mu.Lock()
	delete(t.jobs, key)
	t.mu.Unlock()
	return j.move, true, j.err
}

// Hint returns a suggestion for the side to move.
func (t *Thinker) Hint(ctx context.Context, fen string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := t.acquire(ctx); err != nil {
		return "", err
	}
	defer t.release()
	return t.Set.Hint.NextMove(ctx, fen)
}

func (t *Thinker) running(key string) *job {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.jobs[key]
}

// start runs a search in the slot that the caller has acquired.
func (t *Thinker) start(key, fen string, o Opponent) *job {
	t.mu.Lock()
	defer t.mu.Unlock()
	if j, ok := t.jobs[key]; ok { // somebody else was faster
		t.release()
		return j
	}
	if t.jobs == nil {
		t.jobs = map[string]*job{}
	}
	for k, j := range t.jobs {
		if time.Since(j.started) > jobTTL {
			delete(t.jobs, k)
		}
	}
	j := &job{started: time.Now(), done: make(chan struct{})}
	t.jobs[key] = j
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), searchTimeout)
		defer cancel()
		defer t.release()
		defer close(j.done)
		j.move, j.err = o.NextMove(ctx, fen)
	}()
	return j
}

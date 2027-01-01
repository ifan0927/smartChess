// Package engine provides the computer opponents.
package engine

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"sync"
	"time"
)

// Position is what an engine gets to see.
type Position struct {
	FEN string
	// Moves lead from the start position to FEN, in UCI notation. Engines use them to see
	// repetitions and what the other side is up to. Nil if they are not known.
	Moves []string
}

// Strength is how well the opponent plays, on one ladder for all engines: MinStrength hardly
// knows what to do, MaxStrength beats most adults. A game keeps the strength it started with.
type Strength int

// Limits of the ladder. Best is above it, for hints.
const (
	MinStrength Strength = 1
	MaxStrength Strength = 13
	Best        Strength = MaxStrength + 1
)

// Steps is how many settings each computer character has, from 1.
const Steps = 5

// Tier is a computer character, as a section of the ladder: the top step of one is the
// bottom step of the next.
type Tier int

// The characters.
const (
	Beginner Tier = iota // knows the rules
	Easy
	Strong
	NumTiers
)

// At returns the strength of a character at one of its steps.
func (t Tier) At(step int) Strength {
	return Strength(int(t)*(Steps-1) + min(max(step, 1), Steps))
}

// ParseStep reads a step from a setting. An empty one means def.
func ParseStep(v string, def int) (int, error) {
	if v == "" {
		return def, nil
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= Steps {
		return n, nil
	}
	return 0, fmt.Errorf("%q is not a step from 1 to %d", v, Steps)
}

// step returns the entry for s of a ladder that starts with MinStrength.
func step[T any](ladder []T, s Strength) T {
	return ladder[min(max(int(s-MinStrength), 0), len(ladder)-1)]
}

// Opponent produces the next move for the side not controlled by the board.
type Opponent interface {
	// NextMove returns a UCI move string (e.g. "e2e4").
	NextMove(ctx context.Context, p Position, s Strength) (string, error)
}

// Set is the engine that plays and the one behind "help me think".
type Set struct{ Play, Hint Opponent }

// WithFallback asks Fallback when Primary fails, so an engine crash never stops a game.
type WithFallback struct{ Primary, Fallback Opponent }

// NextMove implements Opponent.
func (o WithFallback) NextMove(ctx context.Context, p Position, s Strength) (string, error) {
	mv, err := o.Primary.NextMove(ctx, p, s)
	if err == nil {
		return mv, nil
	}
	slog.Error("engine failed, using the fallback", "err", err, "fen", p.FEN)
	return o.Fallback.NextMove(ctx, p, s)
}

// Delayed makes the opponent take its time, between Min and Max: an answer within
// milliseconds does not feel like a person, and neither does the same pause every time.
type Delayed struct {
	Opponent
	Min, Max time.Duration
}

// NextMove implements Opponent.
func (o Delayed) NextMove(ctx context.Context, p Position, s Strength) (string, error) {
	t := time.NewTimer(o.Min + rand.N(max(o.Max-o.Min, 0)+1))
	defer t.Stop()
	mv, err := o.Opponent.NextMove(ctx, p, s)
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
func (t *Thinker) Move(ctx context.Context, key string, p Position, s Strength) (move string, ready bool, err error) {
	wait, cancel := context.WithTimeout(ctx, t.Wait)
	defer cancel()
	j := t.running(key)
	if j == nil && t.acquire(wait) == nil {
		j = t.start(key, p, s)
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
func (t *Thinker) Hint(ctx context.Context, p Position) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := t.acquire(ctx); err != nil {
		return "", err
	}
	defer t.release()
	return t.Set.Hint.NextMove(ctx, p, Best)
}

func (t *Thinker) running(key string) *job {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.jobs[key]
}

// start runs a search in the slot that the caller has acquired.
func (t *Thinker) start(key string, p Position, s Strength) *job {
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
		j.move, j.err = t.Set.Play.NextMove(ctx, p, s)
	}()
	return j
}

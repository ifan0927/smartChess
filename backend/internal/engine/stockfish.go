package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// UCI is a long-running UCI engine process, started once and restarted after a failure.
// Searches are serialized.
type UCI struct {
	Path string

	mu    sync.Mutex
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines chan string
}

// Strength limits how well the engine plays.
type Strength struct {
	Skill    int           // Stockfish "Skill Level", 0-20
	Depth    int           // 0 = no depth limit
	MoveTime time.Duration // upper bound per move
}

// Level returns an opponent of the given strength backed by the shared process.
func (u *UCI) Level(s Strength) Opponent { return uciLevel{u, s} }

type uciLevel struct {
	u *UCI
	s Strength
}

func (l uciLevel) NextMove(ctx context.Context, fen string) (string, error) {
	l.u.mu.Lock()
	defer l.u.mu.Unlock()
	mv, err := l.u.search(ctx, fen, l.s)
	if err != nil {
		l.u.kill() // the process state is unknown: start fresh next time
	}
	return mv, err
}

func (u *UCI) search(ctx context.Context, fen string, s Strength) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if u.cmd == nil {
		if err := u.start(ctx); err != nil {
			return "", err
		}
	}
	goCmd := fmt.Sprintf("go movetime %d", s.MoveTime.Milliseconds())
	if s.Depth > 0 {
		goCmd += fmt.Sprintf(" depth %d", s.Depth)
	}
	if err := u.send(fmt.Sprintf("setoption name Skill Level value %d", s.Skill), "position fen "+fen, goCmd); err != nil {
		return "", err
	}
	line, err := u.wait(ctx, "bestmove")
	if err != nil {
		return "", err
	}
	f := strings.Fields(line)
	if len(f) < 2 || f[1] == "(none)" {
		return "", errNoMoves
	}
	return f[1], nil
}

func (u *UCI) start(ctx context.Context) error {
	cmd := exec.Command(u.Path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := make(chan string, 256)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
		_ = cmd.Wait()
	}()
	u.cmd, u.stdin, u.lines = cmd, stdin, lines
	if err := u.send("uci"); err != nil {
		return err
	}
	if _, err := u.wait(ctx, "uciok"); err != nil {
		return err
	}
	if err := u.send("setoption name Threads value 1", "setoption name Hash value 16", "isready"); err != nil {
		return err
	}
	_, err = u.wait(ctx, "readyok")
	return err
}

func (u *UCI) send(cmds ...string) error {
	_, err := io.WriteString(u.stdin, strings.Join(cmds, "\n")+"\n")
	return err
}

func (u *UCI) wait(ctx context.Context, prefix string) (string, error) {
	for {
		select {
		case l, ok := <-u.lines:
			if !ok {
				return "", errors.New("engine: process exited")
			}
			if strings.HasPrefix(l, prefix) {
				return l, nil
			}
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func (u *UCI) kill() {
	if u.cmd == nil {
		return
	}
	_ = u.stdin.Close()
	_ = u.cmd.Process.Kill()
	lines := u.lines
	go func() {
		for range lines { // let the reader goroutine finish
		}
	}()
	u.cmd = nil
}

// Close stops the engine process.
func (u *UCI) Close() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.kill()
}

// StockfishSet returns Stockfish opponents for every level, with the built-in engine as
// fallback. The strengths are a first guess, to be tuned with the real player.
func StockfishSet(u *UCI) Set {
	b := BuiltinSet()
	wrap := func(s Strength, fb Opponent) Opponent { return WithFallback{u.Level(s), fb} }
	return Set{
		Levels: [NumLevels]Opponent{
			Easy:   wrap(Strength{Skill: 0, Depth: 1, MoveTime: 100 * time.Millisecond}, b.Levels[Easy]),
			Normal: wrap(Strength{Skill: 4, Depth: 5, MoveTime: 200 * time.Millisecond}, b.Levels[Normal]),
			Hard:   wrap(Strength{Skill: 12, MoveTime: 300 * time.Millisecond}, b.Levels[Hard]),
		},
		Hint: wrap(Strength{Skill: 20, MoveTime: 300 * time.Millisecond}, b.Hint),
	}
}

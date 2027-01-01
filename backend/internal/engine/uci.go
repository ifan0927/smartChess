package engine

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
)

// UCI is a long-running UCI engine process, started once and restarted after a failure.
// Searches are serialized.
type UCI struct {
	Path string
	Args []string
	Env  []string // added to the environment of the backend
	Init []string // commands sent once after the start

	mu    sync.Mutex
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines chan string
}

// run asks for one move. setup are the commands that set the strength.
func (u *UCI) run(ctx context.Context, p Position, setup []string, goCmd string) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	mv, err := u.search(ctx, p, setup, goCmd)
	if err != nil {
		u.kill() // the process state is unknown: start fresh next time
	}
	return mv, err
}

func (u *UCI) search(ctx context.Context, p Position, setup []string, goCmd string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if u.cmd == nil {
		if err := u.start(ctx); err != nil {
			return "", err
		}
	}
	if err := u.send(append(setup, positionCmd(p), goCmd)...); err != nil {
		return "", err
	}
	line, err := u.wait(ctx, "bestmove")
	if err != nil {
		return "", err
	}
	f := strings.Fields(line)
	if len(f) < 2 || f[1] == "(none)" || f[1] == "0000" {
		return "", errNoMoves
	}
	return f[1], nil
}

// engineEnv is the environment for engines: they have no business with our tokens.
func engineEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "BOARD_TOKENS=") || strings.HasPrefix(kv, "CARDS=")
	})
}

func positionCmd(p Position) string {
	if p.Moves == nil {
		return "position fen " + p.FEN
	}
	if len(p.Moves) == 0 {
		return "position startpos"
	}
	return "position startpos moves " + strings.Join(p.Moves, " ")
}

func (u *UCI) start(ctx context.Context) error {
	cmd := exec.Command(u.Path, u.Args...)
	cmd.Env = append(engineEnv(), u.Env...)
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
	if err := u.send(append(slices.Clone(u.Init), "isready")...); err != nil {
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

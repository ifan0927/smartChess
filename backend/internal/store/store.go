// Package store persists board states. Firestore will be another implementation of
// Store; nothing else in the backend knows where the state lives.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/ifan0927/smartchess/backend/internal/game"
)

// ErrConflict means somebody else saved the board since it was loaded.
var ErrConflict = errors.New("store: board changed since it was loaded")

// Store keeps one document per board. Save only succeeds if the stored revision is still
// the one returned by Load, which is what a Firestore transaction or update-time
// precondition gives across several backend instances.
type Store interface {
	// Load returns revision 0 and a nil state for an unknown board.
	Load(ctx context.Context, board string) (s *game.State, rev int64, err error)
	Save(ctx context.Context, board string, s *game.State, rev int64) error
}

type document struct {
	Rev   int64       `json:"rev"`
	State *game.State `json:"state"`
}

// Memory keeps boards until the process ends.
type Memory struct {
	mu   sync.Mutex
	docs map[string][]byte
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory { return &Memory{docs: map[string][]byte{}} }

// Load implements Store.
func (m *Memory) Load(_ context.Context, board string) (*game.State, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return decode(m.docs[board])
}

// Save implements Store.
func (m *Memory) Save(_ context.Context, board string, s *game.State, rev int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, err := encode(m.docs[board], s, rev)
	if err == nil {
		m.docs[board] = b
	}
	return err
}

// File keeps one JSON file per board. It is meant for local use by a single process.
type File struct {
	mu  sync.Mutex
	dir string
}

// NewFile returns a store in dir, creating it if needed.
func NewFile(dir string) (*File, error) {
	return &File{dir: dir}, os.MkdirAll(dir, 0o755)
}

func (f *File) path(board string) (string, error) {
	if board == "" || !filepath.IsLocal(board) || filepath.Base(board) != board {
		return "", fmt.Errorf("store: invalid board id %q", board)
	}
	return filepath.Join(f.dir, board+".json"), nil
}

func (f *File) read(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// Load implements Store.
func (f *File) Load(_ context.Context, board string) (*game.State, int64, error) {
	path, err := f.path(board)
	if err != nil {
		return nil, 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.read(path)
	if err != nil {
		return nil, 0, err
	}
	return decode(b)
}

// Save implements Store.
func (f *File) Save(_ context.Context, board string, s *game.State, rev int64) error {
	path, err := f.path(board)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	old, err := f.read(path)
	if err != nil {
		return err
	}
	b, err := encode(old, s, rev)
	if err != nil {
		return err
	}
	// Replace atomically, so a crash never leaves half a file.
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func decode(b []byte) (*game.State, int64, error) {
	if b == nil {
		return nil, 0, nil
	}
	var d document
	err := json.Unmarshal(b, &d)
	return d.State, d.Rev, err
}

func encode(old []byte, s *game.State, rev int64) ([]byte, error) {
	_, cur, err := decode(old)
	if err != nil {
		return nil, err
	}
	if cur != rev {
		return nil, ErrConflict
	}
	return json.Marshal(document{Rev: rev + 1, State: s})
}

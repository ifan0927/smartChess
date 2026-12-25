package store

import (
	"context"
	"errors"
	"testing"

	"github.com/ifan0927/smartchess/backend/internal/game"
)

func TestStores(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	file, err := NewFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]Store{"memory": NewMemory(), "file": file} {
		t.Run(name, func(t *testing.T) {
			if s, rev, err := st.Load(ctx, "sim-1"); s != nil || rev != 0 || err != nil {
				t.Fatal(s, rev, err)
			}
			s := game.New()
			s.GameCounter = 7
			if err := st.Save(ctx, "sim-1", s, 0); err != nil {
				t.Fatal(err)
			}
			got, rev, err := st.Load(ctx, "sim-1")
			if err != nil || got.GameCounter != 7 || rev != 1 {
				t.Fatal(got, rev, err)
			}
			if err := st.Save(ctx, "sim-1", s, 0); !errors.Is(err, ErrConflict) {
				t.Errorf("stale save: %v", err)
			}
			if err := st.Save(ctx, "sim-1", s, rev); err != nil {
				t.Error(err)
			}
		})
	}
	if _, _, err := file.Load(ctx, "../x"); err == nil {
		t.Error("path traversal accepted")
	}
	again, _ := NewFile(dir)
	if s, _, _ := again.Load(ctx, "sim-1"); s == nil {
		t.Error("state lost after reopening")
	}
}

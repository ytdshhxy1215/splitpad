package ledger_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/ledger"
)

// Simulate one-sided rollback at the boundary of the two durable commits.
// The safe outcome is unavailability, never another allocation at zero.
func TestLedgerOneSidedRestore(t *testing.T) {
	for _, file := range []string{"ledger.db", "witness"} {
		for _, change := range []string{"older", "truncated", "missing"} {
			t.Run(file+"/"+change, func(t *testing.T) {
				s := newStore(t, 1024)
				path := filepath.Join(s.Path, file)
				before, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				reserve(t, s, 256, 0)
				switch change {
				case "older":
					err = os.WriteFile(path, before, 0600)
				case "truncated":
					err = os.Truncate(path, 0)
				case "missing":
					err = os.Remove(path)
				}
				if err != nil {
					t.Fatal(err)
				}
				rejectStore(t, s)
				if change == "missing" {
					if _, err := os.Stat(path); !os.IsNotExist(err) {
						t.Fatal("file re-created")
					}
				}
			})
		}
	}
}

func TestOverlapFreezesAcrossReopen(t *testing.T) {
	s := newStore(t, 1024)
	reserve(t, s, 256, 0)
	first := [32]byte{1}
	if dup, err := s.Observe(256, 256, first); err != nil || dup {
		t.Fatalf("first: %v", err)
	}
	if _, err := s.Observe(128, 256, [32]byte{2}); !errors.Is(err, ledger.ErrOverlap) {
		t.Fatalf("no overlap: %v", err)
	}
	again := ledger.Store{Path: s.Path, Binding: s.Binding, Capacity: s.Capacity}
	used, frozen, err := again.Status()
	if err != nil || !frozen || used != 256 {
		t.Fatalf("reopen: used=%d frozen=%v error=%v", used, frozen, err)
	}
	if _, err := again.Reserve(256); !errors.Is(err, ledger.ErrFrozen) {
		t.Fatal("resumed sending after conflict")
	}
	if dup, err := again.Observe(256, 256, first); err != nil || !dup {
		t.Fatalf("cannot reread original: %v", err)
	}
	checkUsed(t, again, 256)
}

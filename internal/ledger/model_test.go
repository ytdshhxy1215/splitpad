package ledger

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

// Model only a send budget and one inbound slot. Trigger a conflict at every
// reachable high-water mark, including zero and exhaustion. Status reopens the
// files after each step; no model transition depends on a Store result.
func TestLedgerSendModel(t *testing.T) {
	const capacity = 3
	for at := range capacity + 1 {
		t.Run(fmt.Sprintf("freeze-at-%d", at), func(t *testing.T) {
			s := Store{Path: filepath.Join(t.TempDir(), "ledger"), Capacity: capacity}
			if err := s.Create(); err != nil {
				t.Fatal(err)
			}
			remaining := uint64(capacity)
			var accepted byte
			var frozen bool
			check := func() {
				t.Helper()
				used, stopped, err := s.Status()
				if err != nil || used != capacity-remaining || stopped != frozen {
					t.Fatalf("Status = (%d, %t, %v), want (%d, %t, nil)", used, stopped, err, capacity-remaining, frozen)
				}
			}
			reserve := func(n uint64) {
				t.Helper()
				var wantErr error
				start := capacity - remaining
				switch {
				case frozen:
					wantErr = ErrFrozen
				case n > remaining:
					wantErr = ErrExhausted
				default:
					remaining -= n // even if the caller discards the result
				}
				off, err := s.Reserve(n)
				if !errors.Is(err, wantErr) || (err == nil && off != start) {
					t.Fatalf("Reserve(%d) = (%d, %v), expected start %d on success, error %v", n, off, err, start, wantErr)
				}
				check()
			}
			observe := func(id byte) {
				t.Helper()
				var wantErr error
				duplicate := accepted == id
				if accepted == 0 {
					accepted = id
				} else if !duplicate {
					frozen = true
					wantErr = ErrOverlap
				}
				dup, err := s.Observe(0, 1, [32]byte{id})
				if !errors.Is(err, wantErr) || dup != duplicate {
					t.Fatalf("Observe(%c) = (%t, %v), want (%t, %v)", id, dup, err, duplicate, wantErr)
				}
				check()
			}

			check()
			observe('A')
			for range at {
				reserve(remaining + 1)
				reserve(1)
			}
			reserve(remaining + 1)
			observe('A')
			observe('B')
			reserve(1)
			observe('A')
			observe('B') // replay of rejected evidence is not an accepted duplicate
			reserve(1)
		})
	}
}

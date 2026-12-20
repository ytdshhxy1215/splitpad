package ledger

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	crashPrefix       = 7
	crashSize         = 11
	crashCapacity     = 32
	exitAfterReserve  = 71
	exitBeforeCommit  = 72
	exitBeforeWitness = 73
)

// Only the parent supplies the binding and sets the working directory to a
// fresh t.TempDir. The worker never accepts a path or initializes a ledger.
func TestLedgerCrashWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 2 || args[0] != "splitpad-ledger-crash" {
		t.Skip("subprocess only")
	}
	s := Store{Path: "ledger", Capacity: crashCapacity}
	if _, err := io.ReadFull(os.Stdin, s.Binding[:]); err != nil {
		t.Fatal(err)
	}
	if args[1] == "after-reserve" {
		if off, err := s.Reserve(crashSize); err != nil || off != crashPrefix {
			t.Fatalf("Reserve = (%d, %v), want (%d, nil)", off, err, crashPrefix)
		}
		os.Exit(exitAfterReserve) // abandon the allocation without producing output
	}
	err := s.transact(update, func(st *state) error {
		if st.next != crashPrefix || st.firstConflict != nil {
			t.Fatalf("unexpected starting state: next=%d conflict=%v", st.next, st.firstConflict)
		}
		st.next += crashSize
		tx := st.inbox.Tx()
		switch args[1] {
		case "before-commit":
			// apply normally stages the header only AFTER this callback returns.
			// Leave a real pending write, not just a change to a Go variable.
			b := tx.Bucket([]byte("splitpad/ledger/1"))
			if err := b.Put([]byte("header"), s.header(st.next)); err != nil {
				return err
			}
			os.Exit(exitBeforeCommit)
		case "before-witness":
			// bbolt runs this after writing the meta page and closing the tx,
			// but before Update returns to transact for the witness write.
			tx.OnCommit(func() { os.Exit(exitBeforeWitness) })
		default:
			t.Fatalf("unknown crash point %q", args[1])
		}
		return nil
	})
	t.Fatalf("transaction returned instead of exiting: %v", err)
}

// Process exits exercise lock release and reopen, not loss of power or caches.
func TestLedgerCrashRecovery(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		point string
		code  int
	}{
		{"after-reserve", exitAfterReserve},
		{"before-commit", exitBeforeCommit},
		{"before-witness", exitBeforeWitness},
	} {
		t.Run(tc.point, func(t *testing.T) {
			dir := t.TempDir()
			s := Store{Path: filepath.Join(dir, "ledger"), Capacity: crashCapacity}
			rand.Read(s.Binding[:])
			if err := s.Create(); err != nil {
				t.Fatal(err)
			}
			if off, err := s.Reserve(crashPrefix); err != nil || off != 0 {
				t.Fatalf("seed Reserve = (%d, %v)", off, err)
			}
			oldWitness := readCrashFile(t, s, "witness")

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLedgerCrashWorker$", "--", "splitpad-ledger-crash", tc.point)
			cmd.Dir = dir
			cmd.Stdin = bytes.NewReader(s.Binding[:])
			out, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("worker: %v\n%s", ctx.Err(), out)
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != tc.code {
				t.Fatalf("worker: %v, want exit %d\n%s", err, tc.code, out)
			}

			// Store has no open handles: each operation reopens both files.
			if tc.code == exitBeforeWitness {
				checkInterruptedCommit(t, s, oldWitness)
				return
			}
			want := uint64(crashPrefix)
			if tc.code == exitAfterReserve {
				want += crashSize
			}
			if used, frozen, err := s.Status(); err != nil || frozen || used != want {
				t.Fatalf("Status = (%d, %t, %v), want (%d, false, nil)", used, frozen, err, want)
			}
			if off, err := s.Reserve(s.Capacity - want); err != nil || off != want {
				t.Fatalf("remaining Reserve = (%d, %v), want (%d, nil)", off, err, want)
			}
			if used, err := s.Used(); err != nil || used != s.Capacity {
				t.Fatalf("Used = (%d, %v), want (%d, nil)", used, err, s.Capacity)
			}
		})
	}
}

func readCrashFile(t *testing.T, s Store, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.Path, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkInterruptedCommit(t *testing.T, s Store, oldWitness []byte) {
	t.Helper()
	// Prove we hit the intended split, not just an arbitrary open failure.
	if !bytes.Equal(readCrashFile(t, s, "witness"), oldWitness) {
		t.Fatal("witness changed before Update returned")
	}
	committed := readCrashFile(t, s, "ledger.db")
	db, err := bolt.Open(filepath.Join(s.Path, "ledger.db"), 0600, &bolt.Options{ReadOnly: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	err = db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("splitpad/ledger/1"))
		if b == nil || !bytes.Equal(b.Get([]byte("header")), s.header(crashPrefix+crashSize)) {
			return errors.New("missing committed high-water mark")
		}
		return nil
	})
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if _, _, err := s.Status(); !errors.Is(err, errInvalid) {
			t.Fatalf("Status error = %v, want errInvalid", err)
		}
		if _, err := s.Reserve(1); !errors.Is(err, errInvalid) {
			t.Fatalf("Reserve error = %v, want errInvalid", err)
		}
		if err := s.Create(); !errors.Is(err, os.ErrExist) {
			t.Fatalf("Create error = %v, want existing directory", err)
		}
		if !bytes.Equal(readCrashFile(t, s, "ledger.db"), committed) || !bytes.Equal(readCrashFile(t, s, "witness"), oldWitness) {
			t.Fatal("reopening modified the mismatched ledger")
		}
	}
}

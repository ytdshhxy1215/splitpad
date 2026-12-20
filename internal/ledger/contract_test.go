package ledger_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ytdshhxy1215/splitpad/internal/ledger"
)

func newStore(t *testing.T, capacity uint64) ledger.Store {
	t.Helper()
	s := ledger.Store{Path: filepath.Join(t.TempDir(), "ledger"), Capacity: capacity}
	rand.Read(s.Binding[:])
	if err := s.Create(); err != nil {
		t.Fatal(err)
	}
	return s
}

func checkUsed(t *testing.T, s ledger.Store, want uint64) {
	t.Helper()
	got, err := s.Used()
	if err != nil || got != want {
		t.Fatalf("Used() = (%d, %v), want (%d, nil)", got, err, want)
	}
}

func reserve(t *testing.T, s ledger.Store, size, want uint64) {
	t.Helper()
	got, err := s.Reserve(size)
	if err != nil || got != want {
		t.Fatalf("Reserve(%d) = (%d, %v), want (%d, nil)", size, got, err, want)
	}
}

func rejectStore(t *testing.T, s ledger.Store) {
	t.Helper()
	if _, err := s.Used(); err == nil {
		t.Error("Used accepted unavailable or mismatched state")
	}
	if _, err := s.Reserve(1); err == nil {
		t.Error("Reserve accepted unavailable or mismatched state")
	}
	if _, err := s.Observe(0, 1, sha256.Sum256([]byte("first"))); err == nil {
		t.Error("Observe accepted unavailable or mismatched state")
	}
}

func TestExclusiveCreateAndBinding(t *testing.T) {
	s := newStore(t, 1024)
	checkUsed(t, s, 0)
	reserve(t, s, 256, 0)
	if err := s.Create(); err == nil {
		t.Fatal("Create replaced a live ledger")
	}
	wrong := s
	wrong.Binding[0] ^= 1
	rejectStore(t, wrong)
	wrong = s
	wrong.Capacity++
	rejectStore(t, wrong)
	checkUsed(t, s, 256)
	if dup, err := s.Observe(0, 1, sha256.Sum256([]byte("first"))); err != nil || dup {
		t.Fatalf("mismatched access affected observations: (%t, %v)", dup, err)
	}
	reserve(t, s, 256, 256)
}

func TestMissingLedgerIsNotInitialized(t *testing.T) {
	s := ledger.Store{Path: filepath.Join(t.TempDir(), "absent"), Capacity: 1024}
	rand.Read(s.Binding[:])
	rejectStore(t, s)
	if _, err := os.Stat(s.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected directory to remain absent, stat error: %v", err)
	}
	if err := os.Mkdir(s.Path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Create(); err == nil {
		t.Fatal("Create accepted a pre-existing empty directory")
	}
	rejectStore(t, s)
}

func TestReservationSurvivesAbandonmentAndExhaustion(t *testing.T) {
	s := newStore(t, 1024)
	reserve(t, s, 256, 0) // The caller abandons this allocation before producing output.
	reopened := ledger.Store{Path: s.Path, Binding: s.Binding, Capacity: s.Capacity}
	checkUsed(t, reopened, 256)
	if _, err := reopened.Reserve(0); err == nil {
		t.Fatal("zero-length reservation succeeded")
	}
	for _, n := range []uint64{769, math.MaxUint64} {
		if _, err := reopened.Reserve(n); !errors.Is(err, ledger.ErrExhausted) {
			t.Fatalf("Reserve(%d) error = %v, want ErrExhausted", n, err)
		}
		checkUsed(t, s, 256)
	}
	reserve(t, reopened, 768, 256)
	if _, err := s.Reserve(1); !errors.Is(err, ledger.ErrExhausted) {
		t.Fatalf("reserve after exhaustion: %v", err)
	}
	checkUsed(t, s, 1024)
}

func TestObserveIntervals(t *testing.T) {
	s := newStore(t, 1024)
	reserve(t, s, 1024, 0) // Send exhaustion must not block incoming messages.
	observe := func(off, n uint64, label string, duplicate bool, wantErr error) {
		t.Helper()
		dup, err := s.Observe(off, n, sha256.Sum256([]byte(label)))
		if !errors.Is(err, wantErr) || (err == nil && dup != duplicate) {
			t.Fatalf("Observe(%d,%d,%s) = (%t, %v), want (%t, %v)", off, n, label, dup, err, duplicate, wantErr)
		}
	}
	observe(256, 256, "middle", false, nil)
	observe(256, 256, "middle", true, nil)
	observe(256, 256, "different", false, ledger.ErrOverlap)
	observe(255, 2, "left", false, ledger.ErrOverlap)
	observe(511, 2, "right", false, ledger.ErrOverlap)
	observe(300, 10, "inside", false, ledger.ErrOverlap)
	observe(0, 768, "around", false, ledger.ErrOverlap)
	observe(256, 255, "middle", false, ledger.ErrOverlap)
	observe(768, 256, "last", false, nil)
	observe(0, 256, "first", false, nil)
	observe(512, 256, "gap", false, nil)
	observe(256, 256, "middle", true, nil)
	checkUsed(t, s, 1024)
}

func TestObserveRangeChecks(t *testing.T) {
	s := newStore(t, 1024)
	for _, r := range [][2]uint64{{0, 0}, {1024, 1}, {1023, 2}, {math.MaxUint64, 2}, {2, math.MaxUint64}} {
		if _, err := s.Observe(r[0], r[1], sha256.Sum256([]byte("invalid"))); err == nil {
			t.Fatalf("Observe(%d,%d) succeeded", r[0], r[1])
		}
	}
	if dup, err := s.Observe(0, 1024, sha256.Sum256([]byte("full"))); err != nil || dup {
		t.Fatalf("valid full interval after failures: (%t, %v)", dup, err)
	}
	checkUsed(t, s, 0)
}

func TestConcurrentReserve(t *testing.T) {
	const count = 12
	s := newStore(t, count*256)
	start := make(chan struct{})
	type result struct {
		off uint64
		err error
	}
	results := make(chan result, count)
	for range count {
		go func() {
			<-start
			off, err := s.Reserve(256)
			results <- result{off, err}
		}()
	}
	close(start)
	seen := make(map[uint64]bool)
	for range count {
		r := <-results
		if r.err != nil || r.off >= s.Capacity || r.off%256 != 0 || seen[r.off] {
			t.Errorf("invalid or repeated reservation: (%d, %v)", r.off, r.err)
		}
		seen[r.off] = true
	}
	checkUsed(t, s, s.Capacity)
}

func TestReserveAcrossProcesses(t *testing.T) {
	const worker = "SPLITPAD_TEST_RESERVE_WORKER"
	const rounds = 4
	if os.Getenv(worker) == "1" {
		var s ledger.Store
		if err := json.NewDecoder(os.Stdin).Decode(&s); err != nil {
			t.Fatal(err)
		}
		var offsets []uint64
		for range rounds {
			off, err := s.Reserve(256)
			if err != nil {
				t.Fatal(err)
			}
			offsets = append(offsets, off)
		}
		if err := json.NewEncoder(os.Stdout).Encode(offsets); err != nil {
			t.Fatal(err)
		}
		return
	}

	const workers = 3
	s := newStore(t, (workers*rounds+2)*256)
	reserve(t, s, 256, 0)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	// Start all copies before handing them the same already-used ledger.
	var inputs [workers]io.WriteCloser
	var outputs [workers]strings.Builder
	var commands [workers]*exec.Cmd
	for i := range commands {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestReserveAcrossProcesses$")
		cmd.Env = append(os.Environ(), worker+"=1")
		cmd.Stdout, cmd.Stderr = &outputs[i], &outputs[i]
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			in.Close()
			t.Fatal(err)
		}
		commands[i], inputs[i] = cmd, in
		defer func() {
			if cmd.ProcessState == nil {
				cancel()
				in.Close()
				cmd.Wait()
			}
		}()
	}
	for _, in := range inputs {
		if err := json.NewEncoder(in).Encode(s); err != nil {
			t.Errorf("worker input: %v", err)
		}
		in.Close()
	}
	var all []uint64
	for i, cmd := range commands {
		if err := cmd.Wait(); err != nil {
			t.Errorf("worker %d: %v: %s", i, err, outputs[i].String())
			continue
		}
		var offsets []uint64
		if err := json.NewDecoder(strings.NewReader(outputs[i].String())).Decode(&offsets); err != nil || len(offsets) != rounds {
			t.Errorf("worker %d offsets: %v (count %d)", i, err, len(offsets))
		}
		all = append(all, offsets...)
	}
	slices.Sort(all)
	for i, off := range all {
		if want := uint64(i+1) * 256; off != want {
			t.Fatalf("offset %d = %d, want %d", i, off, want)
		}
	}
	checkUsed(t, s, s.Capacity-256)
	reserve(t, s, 256, s.Capacity-256)
}

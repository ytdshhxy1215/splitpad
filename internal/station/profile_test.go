package station_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/ledger"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func freshPad(t *testing.T, path string, n int) string {
	t.Helper()
	raw := make([]byte, n)
	rand.Read(raw)
	if err := station.Publish(path, raw); err != nil {
		t.Fatal(err)
	}
	return path
}

func initSite(t *testing.T, root, home, raw string, role byte) (station.Profile, string) {
	t.Helper()
	p := station.Profile{Home: filepath.Join(root, home), Registry: filepath.Join(root, "registry")}
	fp, err := p.Init(role, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(fp) != 64 {
		t.Fatalf("unexpected fingerprint size %d", len(fp))
	}
	return p, fp
}

func exchange(p station.Profile) string { return filepath.Join(p.Home, station.ExchangeName) }

func pair(t *testing.T, n int) (a, b station.Profile) {
	t.Helper()
	root := t.TempDir()
	src := freshPad(t, filepath.Join(root, "source"), n)
	a, fpA := initSite(t, root, "A", src, 'A')
	b, fpB := initSite(t, root, "B", src, 'B')
	if err := a.Link(exchange(b), fpB); err != nil {
		t.Fatal(err)
	}
	if err := b.Link(exchange(a), fpA); err != nil {
		t.Fatal(err)
	}
	return a, b
}

func TestPairingRules(t *testing.T) {
	root := t.TempDir()
	src := freshPad(t, filepath.Join(root, "shared"), 4096)
	a, fpA := initSite(t, root, "A", src, 'A')
	b, fpB := initSite(t, root, "B", src, 'B')
	anotherA, fpOtherA := initSite(t, root, "another-A", src, 'A')
	other, fpOther := initSite(t, root, "other", freshPad(t, filepath.Join(root, "other-pad"), 4096), 'B')
	if _, err := a.Init('A', src); err == nil {
		t.Fatal("overwrote existing identity")
	}
	if msg, _, err := a.Seal(nil); err == nil || msg != nil {
		t.Fatal("sent before pairing")
	}
	for _, tc := range []struct {
		p  station.Profile
		fp string
	}{{a, fpA}, {anotherA, fpOtherA}, {b, fpA}, {other, fpOther}} {
		if err := a.Link(exchange(tc.p), tc.fp); err == nil {
			t.Fatal("invalid peer accepted")
		}
	}
	ex, err := os.ReadFile(exchange(b))
	if err != nil {
		t.Fatal(err)
	}
	ex[len(ex)-1] ^= 1
	bad := filepath.Join(root, "truncated")
	if err := station.Publish(bad, ex); err != nil {
		t.Fatal(err)
	}
	if err := a.Link(bad, fpB); err == nil {
		t.Fatal("damaged exchange accepted")
	}
	if err := a.Link(exchange(b), fpB); err != nil {
		t.Fatal(err)
	}
	if err := a.Link(exchange(b), fpB); err == nil {
		t.Fatal("repeated link permitted")
	}
	if err := anotherA.Link(exchange(b), fpB); err == nil {
		t.Fatal("second writer claimed same half")
	}
	if err := b.Link(exchange(a), fpA); err != nil {
		t.Fatal(err)
	}
}

func TestBadImportAndLocalChanges(t *testing.T) {
	root := t.TempDir()
	for _, n := range []int{0, 511, 513, 1024} {
		d := t.TempDir()
		path := filepath.Join(d, "raw")
		if err := station.Publish(path, make([]byte, n)); err != nil {
			t.Fatal(err)
		}
		p := station.Profile{Home: filepath.Join(d, "new"), Registry: root}
		if _, err := p.Init('A', path); err == nil {
			t.Fatalf("invalid size or identical halves n=%d accepted", n)
		}
	}
	a, _ := pair(t, 2048)
	for _, name := range []string{"material.spad", "identity.key", station.ExchangeName, filepath.Join("paired", "peer.spkey")} {
		path := filepath.Join(a.Home, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data[0] ^= 1
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := a.Seal([]byte("x")); err == nil {
			t.Fatalf("accepted changed %s", name)
		}
		data[0] ^= 1
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if st, err := a.Status(); err != nil || st.Used != 0 {
		t.Fatalf("invalid input advanced cursor: %d %v", st.Used, err)
	}
}

func TestExhaustionDoesNotDisableReceive(t *testing.T) {
	a, b := pair(t, 512)
	var inbound []byte
	for _, p := range []station.Profile{a, b} {
		msg, n, err := p.Seal(nil)
		if p == b {
			inbound = msg
		}
		if err != nil || n != 256 {
			t.Fatalf("empty: %v, %d", err, n)
		}
		if _, _, err := p.Seal(nil); !errors.Is(err, ledger.ErrExhausted) {
			t.Fatalf("exhaustion: %v", err)
		}
	}
	if r, err := a.Open(inbound, false); err != nil || !r.Checked {
		t.Fatalf("receive after exhaustion: %v", err)
	}
	st, err := a.Status()
	if err != nil || st.Used != st.Capacity {
		t.Fatalf("status: %+v %v", st, err)
	}
}

func TestHistoryNeedsNoWriter(t *testing.T) {
	a, b := pair(t, 2048)
	m, _, err := a.Seal([]byte("history"))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := b.Open(m, true); err != nil || r.Checked {
		t.Fatalf("historical read: %v", err)
	}
	if r, err := b.Open(m, false); err != nil || !r.Checked || r.Duplicate {
		t.Fatalf("first delivery: %v", err)
	}
	if err := os.Rename(b.Registry, b.Registry+".unavailable"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Seal(nil); err == nil {
		t.Fatal("sent with lost ledger")
	}
	if r, err := b.Open(m, false); err == nil || r.Data != nil {
		t.Fatal("silent history fallback")
	}
	r, err := b.Open(m, true)
	if err != nil || r.Checked || string(r.Data) != "history" {
		t.Fatalf("explicit read failed: %v", err)
	}
	m[len(m)-1] ^= 1
	if r, err := b.Open(m, true); err == nil || r.Data != nil {
		t.Fatal("unchecked authentication in history mode")
	}
	if _, err := os.Stat(b.Registry); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("ledger implicitly recreated")
	}
}

func TestPublishConcurrentNoOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	var wg sync.WaitGroup
	winners := make(chan byte, 8)
	for i := byte(1); i <= 8; i++ {
		wg.Go(func() {
			if err := station.Publish(path, bytes.Repeat([]byte{i}, 2048)); err == nil {
				winners <- i
			}
		})
	}
	wg.Wait()
	close(winners)
	if len(winners) != 1 {
		t.Fatalf("published %d copies", len(winners))
	}
	b, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(b, bytes.Repeat([]byte{<-winners}, 2048)) {
		t.Fatal("output mismatch")
	}
}

func TestAuthenticationBeforeMaterialAccess(t *testing.T) {
	a, b := pair(t, 1024)
	valid, _, err := a.Seal([]byte("ok"))
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.Clone(valid)
	bad[len(bad)-1] ^= 1
	path := filepath.Join(b.Home, "material.spad")
	if err := os.Rename(path, path+".offline"); err != nil {
		t.Fatal(err)
	}
	// When the pad is absent, malformed input must still yield an envelope
	// error, while an authentic message reaches material verification.
	for _, msg := range [][]byte{nil, bad} {
		if r, err := b.Open(msg, false); err == nil || r.Data != nil || !strings.Contains(err.Error(), "invalid envelope") {
			t.Fatalf("bad envelope read material first: %v", err)
		}
	}
	if _, err := b.Open(valid, false); err == nil || !strings.Contains(err.Error(), "local pad") {
		t.Fatalf("valid envelope skipped local integrity check: %v", err)
	}
	if err := os.Rename(path+".offline", path); err != nil {
		t.Fatal(err)
	}
	if r, err := b.Open(valid, false); err != nil || r.Duplicate || string(r.Data) != "ok" {
		t.Fatalf("first receipt: %v", err)
	}
}

// Use a synthetic copy of the initial sender state to simulate the whole-root
// rollback that a single local ledger cannot detect. An intact receiver that
// has seen both deliveries must alarm, preserve history, and stop sending.
func TestConflictStopsPairedSite(t *testing.T) {
	a, b := pair(t, 2048)
	stale := a
	stale.Registry = filepath.Join(t.TempDir(), "synthetic-snapshot")
	if err := os.CopyFS(stale.Registry, os.DirFS(a.Registry)); err != nil {
		t.Fatal(err)
	}
	first, _, err := a.Seal([]byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.Open(first, false); err != nil {
		t.Fatal(err)
	}
	other, _, err := stale.Seal([]byte("different"))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := b.Open(other, false); !errors.Is(err, ledger.ErrOverlap) || r.Data != nil {
		t.Fatalf("expected rejection without delivery: %v", err)
	}
	next := station.Profile{Home: b.Home, Registry: b.Registry}
	st, err := next.Status()
	if err != nil || !st.Frozen || st.Used != 0 {
		t.Fatalf("freeze: %+v %v", st, err)
	}
	if msg, _, err := next.Seal(nil); !errors.Is(err, ledger.ErrFrozen) || msg != nil {
		t.Fatalf("send after freeze: %v", err)
	}
	if r, err := next.Open(first, false); err != nil || !r.Duplicate || string(r.Data) != "first" {
		t.Fatalf("lost original receipt: %v", err)
	}
}

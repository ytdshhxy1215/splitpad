package station_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/ledger"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected published file: %v", err)
	}
	debris, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".splitpad-*"))
	if err != nil || len(debris) != 0 {
		t.Fatalf("unreleased temporary files: %v (%v)", debris, err)
	}
}

func TestStreamStationDelivery(t *testing.T) {
	a, b := pair(t, 20<<20)
	dir := t.TempDir()
	input, env, dest := filepath.Join(dir, "source"), filepath.Join(dir, "envelope"), filepath.Join(dir, "received")
	data := make([]byte, (8<<20)+13)
	rand.Read(data)
	if err := station.Publish(input, data); err != nil {
		t.Fatal(err)
	}
	plan, err := station.PlanFile(input, false)
	if err != nil || plan.Format != "SP02" || plan.Cost != (8<<20)+256 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	if st := volumeStatus(t, a); st.Used != 0 {
		t.Fatal("preview spent material")
	}
	actual, err := a.SealFile(input, env, false)
	if err != nil || plan != actual {
		t.Fatalf("send: %+v %v", actual, err)
	}
	if st, err := os.Stat(env); err != nil || uint64(st.Size()) != plan.EnvelopeBytes {
		t.Fatal("wire size prediction differs from output")
	}
	if _, err := a.SealFile(input, env, true); err == nil {
		t.Fatal("existing output replaced")
	}
	if r, err := b.OpenFile(env, dest, false); err != nil || !r.Checked || r.Duplicate || r.Data != nil {
		t.Fatalf("open: %v", err)
	}
	if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, data) {
		t.Fatal("stream contents differ")
	}
	if r, err := b.OpenFile(env, dest+".2", false); err != nil || !r.Duplicate {
		t.Fatalf("duplicate: %v", err)
	}
	if st := volumeStatus(t, b); st.Used != 0 {
		t.Fatal("changed receiver send state")
	}
	if _, err := a.SealFile(input, env+".over", true); !errors.Is(err, ledger.ErrExhausted) {
		t.Fatalf("exhaustion: %v", err)
	}
	absent(t, env+".over")
	if st := volumeStatus(t, a); st.Used != plan.Cost {
		t.Fatal("unexpected reservation")
	}
	if err := os.Rename(b.Registry, b.Registry+".offline"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.OpenFile(env, dest+".blocked", false); err == nil {
		t.Fatal("accepted missing ledger")
	}
	absent(t, dest+".blocked")
	if r, err := b.OpenFile(env, dest+".history", true); err != nil || r.Checked {
		t.Fatalf("historical read: %v", err)
	}
}

func TestDamagedStreamsNeverPublishOrRegister(t *testing.T) {
	a, b := pair(t, 6<<20)
	dir := t.TempDir()
	in := freshPad(t, filepath.Join(dir, "in"), 2<<20)
	encoded := filepath.Join(dir, "msg")
	if _, err := a.SealFile(in, encoded, true); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(encoded)
	if err != nil {
		t.Fatal(err)
	}
	for _, damage := range []string{"first", "last", "append", "truncate", "suite", "magic", "reorder"} {
		t.Run(damage, func(t *testing.T) {
			msg := bytes.Clone(raw)
			switch damage {
			case "first":
				msg[90] ^= 1
			case "last":
				msg[len(msg)-1] ^= 1
			case "append":
				msg = append(msg, 0)
			case "truncate":
				msg = msg[:len(msg)-256]
			case "suite":
				msg[4] ^= 1
			case "magic":
				msg[0] ^= 1
			case "reorder":
				x := 5 + (1 << 20)
				y := x + (1 << 20)
				copy(msg[5:x], raw[x:y])
				copy(msg[x:y], raw[5:x])
			}
			d := t.TempDir()
			src := filepath.Join(d, "bad")
			dst := filepath.Join(d, "out")
			if err := station.Publish(src, msg); err != nil {
				t.Fatal(err)
			}
			if _, err := b.OpenFile(src, dst, false); err == nil {
				t.Fatal("accepted invalid envelope")
			}
			absent(t, dst)
			if _, err := b.OpenFile(src, dst, true); err == nil {
				t.Fatal("history accepted invalid envelope")
			}
			absent(t, dst)
		})
	}
	if r, err := b.OpenFile(encoded, filepath.Join(dir, "legit"), false); err != nil || r.Duplicate {
		t.Fatalf("original not accepted as first: %v", err)
	}
}

func TestSP01AndSP02ShareHistory(t *testing.T) {
	a, b := pair(t, 4096)
	other := a
	other.Registry = filepath.Join(t.TempDir(), "synthetic-snapshot")
	if err := os.CopyFS(other.Registry, os.DirFS(a.Registry)); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := freshPad(t, filepath.Join(dir, "source"), 80)
	for _, step := range []struct {
		p      station.Profile
		stream bool
		name   string
	}{{a, false, "one"}, {other, true, "two"}} {
		env := filepath.Join(dir, step.name)
		if _, err := step.p.SealFile(src, env, step.stream); err != nil {
			t.Fatal(err)
		}
		_, err := b.OpenFile(env, env+".out", false)
		if step.stream {
			if !errors.Is(err, ledger.ErrOverlap) {
				t.Fatalf("missing overlap: %v", err)
			}
			absent(t, env+".out")
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if !volumeStatus(t, b).Frozen {
		t.Fatal("shared allocator was not frozen")
	}
	if _, err := b.SealFile(src, src+".frozen", true); !errors.Is(err, ledger.ErrFrozen) {
		t.Fatal(err)
	}
	absent(t, src+".frozen")
}

// Opt-in end-to-end I/O rehearsal: no huge slices, no real key material.
// It uses about 9x the input size on the local temporary filesystem.
func TestLargeFileRehearsal(t *testing.T) {
	if os.Getenv("SPLITPAD_LARGE_TEST") != "1" {
		t.Skip("set SPLITPAD_LARGE_TEST=1 for a 128 MiB rehearsal")
	}
	const size = 128 << 20
	dir := t.TempDir()
	makeFile := func(name string, n int64) (string, [32]byte) {
		t.Helper()
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		h := sha256.New()
		if _, err = io.CopyN(io.MultiWriter(f, h), rand.Reader, n); err != nil {
			t.Fatal(err)
		}
		var digest [32]byte
		h.Sum(digest[:0])
		return path, digest
	}
	raw, _ := makeFile("synthetic", 2*size+512)
	a, fpA := initSite(t, dir, "a", raw, 'A')
	b, fpB := initSite(t, dir, "b", raw, 'B')
	if err := a.Link(exchange(b), fpB); err != nil {
		t.Fatal(err)
	}
	if err := b.Link(exchange(a), fpA); err != nil {
		t.Fatal(err)
	}
	in, want := makeFile("input", size)
	env, dest := filepath.Join(dir, "stream"), filepath.Join(dir, "restored")
	if plan, err := a.SealFile(in, env, false); err != nil || plan.Cost != size+256 {
		t.Fatal(plan, err)
	}
	if _, err := b.OpenFile(env, dest, false); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if n, err := io.Copy(h, f); err != nil || n != size || !bytes.Equal(h.Sum(nil), want[:]) {
		t.Fatal("large file mismatch")
	}
}

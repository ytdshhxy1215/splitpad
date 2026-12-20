package station_test

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func volumeExchange(p station.Profile) string {
	return filepath.Join(p.VolumeDir(), station.ExchangeName)
}

func volumeStatus(t *testing.T, p station.Profile) station.Status {
	t.Helper()
	s, err := p.Status()
	if err != nil {
		t.Fatalf("volume %d status: %v", p.Volume, err)
	}
	return s
}

func linkVolumePair(t *testing.T, a, b station.Profile, id uint32, src string) (station.Profile, station.Profile) {
	t.Helper()
	fpA, fpB := volumeStatus(t, b).PeerFingerprint, volumeStatus(t, a).PeerFingerprint
	a.Volume, b.Volume = id, id
	for _, side := range []struct {
		p    station.Profile
		role byte
		fp   string
	}{{a, 'A', fpA}, {b, 'B', fpB}} {
		fp, err := side.p.Init(side.role, src)
		if err != nil || fp != side.fp {
			t.Fatalf("volume %d role %c: init failed or identity changed: %v", id, side.role, err)
		}
	}
	if err := a.Link(volumeExchange(b), fpB); err != nil {
		t.Fatalf("volume %d link A: %v", id, err)
	}
	if err := b.Link(volumeExchange(a), fpA); err != nil {
		t.Fatalf("volume %d link B: %v", id, err)
	}
	return a, b
}

func volumeMessage(t *testing.T, p station.Profile, text string) []byte {
	t.Helper()
	msg, cost, err := p.Seal([]byte(text))
	if err != nil || cost != 256 || len(msg) == 0 {
		t.Fatalf("volume %d send: cost=%d err=%v", p.Volume, cost, err)
	}
	return msg
}

func TestVolumeIsolation(t *testing.T) {
	a, b := pair(t, 2048)
	if a.VolumeDir() != a.Home || volumeExchange(a) != exchange(a) {
		t.Fatal("volume zero moved the legacy profile")
	}
	if ids, err := a.VolumeIDs(); err != nil || !slices.Equal(ids, []uint32{0}) {
		t.Fatalf("legacy volumes: %v %v", ids, err)
	}
	original := volumeMessage(t, a, "root")
	a10, b10 := linkVolumePair(t, a, b, 10, freshPad(t, filepath.Join(t.TempDir(), "ten"), 1024))
	a2, b2 := linkVolumePair(t, a, b, 2, freshPad(t, filepath.Join(t.TempDir(), "two"), 1536))
	for _, p := range []station.Profile{a, b, a10, b2} {
		if ids, err := p.VolumeIDs(); err != nil || !slices.Equal(ids, []uint32{0, 2, 10}) {
			t.Fatalf("volumes from %d: %v %v", p.Volume, ids, err)
		}
	}

	// Compare only the sending key field in these temporary SPK1 exchanges.
	// Different material, identifiers or signatures alone do not imply new keys.
	const keyStart = 4 + 1 + 8 + 32 + 16 + ed25519.PublicKeySize
	const keyEnd = keyStart + 32
	seen := make(map[[32]byte]bool)
	for _, p := range []station.Profile{a, b, a10, b10, a2, b2} {
		data, err := os.ReadFile(volumeExchange(p))
		if err != nil || len(data) != keyEnd+ed25519.SignatureSize || string(data[:4]) != "SPK1" {
			t.Fatalf("volume %d: invalid exchange: %v", p.Volume, err)
		}
		key := [32]byte(data[keyStart:keyEnd])
		if seen[key] {
			t.Fatalf("volume %d reused a sending key", p.Volume)
		}
		seen[key] = true
	}

	ten := volumeMessage(t, a10, "ten")
	for _, tc := range []struct {
		p    station.Profile
		msg  []byte
		text string
	}{{b, original, "root"}, {b10, ten, "ten"}, {b2, volumeMessage(t, a2, "two"), "two"}} {
		for _, dst := range []station.Profile{b, b2, b10} {
			r, err := dst.Open(tc.msg, false)
			if dst.Volume != tc.p.Volume {
				if err == nil || r.Data != nil {
					t.Fatalf("volume %d delivered volume %d message", dst.Volume, tc.p.Volume)
				}
			} else if err != nil || !r.Checked || r.Duplicate || string(r.Data) != tc.text {
				t.Fatalf("volume %d first delivery: %v", dst.Volume, err)
			}
		}
	}
	volumeMessage(t, a10, "last")
	if msg, _, err := a10.Seal(nil); err == nil || msg != nil {
		t.Fatal("exhausted volume sent using another volume's capacity")
	}
	for _, tc := range []struct {
		p              station.Profile
		used, capacity uint64
	}{{a, 256, 1024}, {a2, 256, 768}, {a10, 512, 512}, {b, 0, 1024}, {b2, 0, 768}, {b10, 0, 512}} {
		s := volumeStatus(t, tc.p)
		if s.Used != tc.used || s.Capacity != tc.capacity || s.Frozen {
			t.Fatalf("volume %d role %c: used=%d/%d frozen=%t", tc.p.Volume, s.Role, s.Used, s.Capacity, s.Frozen)
		}
	}
}

func TestVolumeRootBinding(t *testing.T) {
	a, b := pair(t, 1024)
	_, otherB := pair(t, 1024)
	src := freshPad(t, filepath.Join(t.TempDir(), "new"), 1024)
	missing := station.Profile{Home: filepath.Join(t.TempDir(), "missing"), Registry: a.Registry, Volume: 1}
	if _, err := missing.Init('A', src); err == nil {
		t.Fatal("initialized a child without a root identity")
	}
	wrongRole := a
	wrongRole.Volume = 3
	if _, err := wrongRole.Init('B', src); err == nil {
		t.Fatal("changed role on a child volume")
	}

	fpA, fpB := volumeStatus(t, b).PeerFingerprint, volumeStatus(t, a).PeerFingerprint
	a.Volume, b.Volume, otherB.Volume = 1, 1, 1
	if _, err := a.Init('A', src); err != nil {
		t.Fatal(err)
	}
	if msg, _, err := a.Seal(nil); err == nil || msg != nil {
		t.Fatal("unlinked child sent using root pairing")
	}
	// Same volume number, material and correct fingerprint for the other B.
	// Only the root's pinned peer distinguishes this from the intended peer.
	otherFP, err := otherB.Init('B', src)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Link(volumeExchange(otherB), otherFP); err == nil {
		t.Fatal("accepted a peer other than the root peer")
	}
	if _, err := b.Init('B', src); err != nil {
		t.Fatal(err)
	}
	if err := a.Link(volumeExchange(b), fpA); err == nil {
		t.Fatal("accepted wrong fingerprint for child")
	}
	if err := a.Link(volumeExchange(b), fpB); err != nil {
		t.Fatal(err)
	}
	if err := a.Link(volumeExchange(b), fpB); err == nil {
		t.Fatal("linked a child twice")
	}
	if _, err := a.Init('A', freshPad(t, filepath.Join(t.TempDir(), "replacement"), 1024)); err == nil {
		t.Fatal("replaced an existing volume")
	}
	if s := volumeStatus(t, a); s.Role != 'A' || s.PeerFingerprint != fpB {
		t.Fatal("child did not preserve root binding")
	}
}

func TestVolumeRetire(t *testing.T) {
	a, b := pair(t, 1024)
	// Include a tail smaller than one envelope in the amount to burn.
	x, y := linkVolumePair(t, a, b, 7, freshPad(t, filepath.Join(t.TempDir(), "seven"), 1538))
	volumeMessage(t, x, "before retirement")
	old := volumeMessage(t, y, "old")
	if r, err := x.Open(old, false); err != nil || !r.Checked || r.Duplicate {
		t.Fatalf("first receipt: %v", err)
	}
	if n, err := x.Retire(); err != nil || n != 513 {
		t.Fatalf("retire: burned=%d want 513, err=%v", n, err)
	}
	reopened := station.Profile{Home: a.Home, Registry: a.Registry, Volume: 7}
	if s := volumeStatus(t, reopened); s.Used != 769 || s.Capacity != 769 || s.Frozen {
		t.Fatalf("retired: used=%d/%d frozen=%t", s.Used, s.Capacity, s.Frozen)
	}
	if n, err := reopened.Retire(); err != nil || n != 0 {
		t.Fatalf("retire again: burned=%d err=%v", n, err)
	}
	if msg, _, err := reopened.Seal(nil); err == nil || msg != nil {
		t.Fatal("retired sender issued a new envelope")
	}
	if r, err := reopened.Open(old, false); err != nil || !r.Checked || !r.Duplicate || string(r.Data) != "old" {
		t.Fatalf("lost previous receipt: %v", err)
	}
	late := volumeMessage(t, y, "late")
	if r, err := reopened.Open(late, true); err != nil || r.Checked || string(r.Data) != "late" {
		t.Fatalf("history read after retirement: %v", err)
	}
	if r, err := reopened.Open(late, false); err != nil || !r.Checked || r.Duplicate || string(r.Data) != "late" {
		t.Fatalf("late receipt after retirement: %v", err)
	}
	if ids, err := a.VolumeIDs(); err != nil || !slices.Equal(ids, []uint32{0, 7}) {
		t.Fatalf("retired volume missing: %v %v", ids, err)
	}
	volumeMessage(t, a, "root still available")
	if n, err := a.Retire(); err != nil || n != 256 {
		t.Fatalf("retire volume zero: burned=%d err=%v", n, err)
	}
}

func TestVolumeDuplicateMaterial(t *testing.T) {
	a, b := pair(t, 1024)
	rootCopy := a
	rootCopy.Volume = 3
	if _, err := rootCopy.Init('A', filepath.Join(a.Home, "material.spad")); err == nil {
		t.Fatal("imported the root pad as new material")
	}
	fpB := volumeStatus(t, a).PeerFingerprint
	src := freshPad(t, filepath.Join(t.TempDir(), "original"), 1024)
	x, _ := linkVolumePair(t, a, b, 1, src)
	if _, err := x.Retire(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "renamed")
	if err := station.Publish(copyPath, data); err != nil {
		t.Fatal(err)
	}
	a.Volume, b.Volume = 2, 2
	// Implementations may refuse at import or at the registry claim in Link.
	if _, err := a.Init('A', copyPath); err == nil {
		if _, err := b.Init('B', copyPath); err == nil && a.Link(volumeExchange(b), fpB) == nil {
			t.Fatal("reclaimed the retired sending half under a new volume ID")
		}
	}
	if msg, _, err := a.Seal(nil); err == nil || msg != nil {
		t.Fatal("duplicate material became writable")
	}
}

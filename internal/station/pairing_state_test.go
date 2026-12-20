package station_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func TestPairingStateDistinguishesPartialGate(t *testing.T) {
	root := t.TempDir()
	src := freshPad(t, filepath.Join(root, "test"), 4096)
	p, _ := initSite(t, root, "local", src, 'A')
	if role, pending, err := p.PairingState(); err != nil || role != 'A' || !pending {
		t.Fatalf("expected pending: %v", err)
	}
	if err := os.Mkdir(filepath.Join(p.Home, "paired"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, pending, err := p.PairingState(); err == nil || pending {
		t.Fatal("interrupted pairing interpreted as a free slot")
	}
	a, b := pair(t, 2048)
	for _, tc := range []struct {
		p    station.Profile
		role byte
	}{{a, 'A'}, {b, 'B'}} {
		if role, pending, err := tc.p.PairingState(); err != nil || role != tc.role || pending {
			t.Fatalf("paired: %v", err)
		}
	}
}

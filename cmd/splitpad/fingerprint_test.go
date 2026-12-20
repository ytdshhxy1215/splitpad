package main

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func TestDesktopAndCLIFingerprintBeforePairing(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "raw")
	p := station.Profile{Home: filepath.Join(dir, "alice"), Registry: filepath.Join(dir, "no-registry")}
	material := make([]byte, 4096)
	rand.Read(material)
	if err := station.Publish(src, material); err != nil {
		t.Fatal(err)
	}
	fp, err := p.Init('A', src)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if err := run([]string{"fingerprint", "-home", p.Home}, p.Registry, &stdout); err != nil || stdout.String() != "fingerprint="+fp+"\n" {
		t.Fatal("CLI fingerprint mismatch", err)
	}
	req := desktop.Request{Action: "fingerprint", Home: p.Home, Volume: "0"}
	result, err := desktop.Run(p.Registry, req, [32]byte{})
	if err != nil || !strings.Contains(result.Text, fp) || result.Confirm != "" {
		t.Fatal("GUI fingerprint mismatch", err)
	}
	if _, err := os.Stat(p.Registry); !os.IsNotExist(err) {
		t.Fatal("unexpected registry")
	}
	if err := os.WriteFile(filepath.Join(p.Home, "identity.key"), make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := p.LocalFingerprint(); err == nil || got != "" {
		t.Fatal("mismatched identity accepted")
	}
}

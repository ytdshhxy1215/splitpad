package main

import (
	"bytes"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHardwareCommandsFailClosed(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"entropy"}, "", &out); err != nil || !strings.Contains(out.String(), "entropy=unverified") {
		t.Fatal(out.String(), err)
	}
	dir := filepath.Join(t.TempDir(), "missing")
	for _, args := range [][]string{{"benchmark", "-bytes", "12"}, {"benchmark", "-out", dir}, {"generate", "-out", dir}, {"generate", "-bytes", "512", "-out", dir, "-review", dir, "-assessment", dir}, {"generate", "-bytes", "512", "-out", dir, "-force"}} {
		if err := run(args, "", io.Discard); err == nil {
			t.Fatal("ineligible hardware action allowed")
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("unexpected hardware output")
	}
}

func TestCLIAdditionalVolume(t *testing.T) {
	root := t.TempDir()
	reg := filepath.Join(root, "ledger")
	cli := func(success bool, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := run(args, reg, &out); (err == nil) != success {
			t.Fatalf("command %s: %v", args[0], err)
		}
		return out.String()
	}
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, v := range []string{"0", "5"} {
		material := make([]byte, 2048)
		rand.Read(material)
		file := filepath.Join(root, v)
		if err := os.WriteFile(file, material, 0600); err != nil {
			t.Fatal(err)
		}
		init := func(home, role string) (string, string) {
			s := cli(true, "init", "-home", home, "-role", role, "-pad", file, "-volume", v)
			lines := strings.Split(s, "\n")
			return strings.TrimPrefix(lines[1], "fingerprint="), strings.TrimPrefix(lines[2], "exchange=")
		}
		fpA, exA := init(a, "A")
		fpB, exB := init(b, "B")
		cli(true, "link", "-home", a, "-peer", exB, "-fingerprint", fpB, "-volume", v)
		cli(true, "link", "-home", b, "-peer", exA, "-fingerprint", fpA, "-volume", v)
	}
	for _, invalid := range []string{"00", "-1", "+1", "1.1", "..", "4294967296", ""} {
		cli(false, "status", "-home", a, "-volume", invalid)
	}
	list := cli(true, "volumes", "-home", a)
	if !strings.Contains(list, "volume=5 source=external-unverified") {
		t.Fatal(list)
	}
	cli(false, "retire", "-home", b, "--home="+a, "-volume", "5", "-confirm-retire")
	cli(false, "retire", "-home", a, "-volume=0", "--volume", "5", "-confirm-retire")
	cli(false, "retire", "-home", a, "-confirm-retire")
	cli(false, "retire", "-home", a, "-volume", "5")
	cli(true, "retire", "-home", a, "-volume", "5", "-confirm-retire")
	if !strings.Contains(cli(true, "status", "-home", a, "-volume", "5"), "remaining=0\n") {
		t.Fatal("retirement lost")
	}
	if !strings.Contains(cli(true, "status", "-home", a), "remaining=1024\n") {
		t.Fatal("unexpected root change")
	}
}

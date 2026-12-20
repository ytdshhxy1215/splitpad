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

func TestFileCommands(t *testing.T) {
	dir := t.TempDir()
	path := func(file string) string { return filepath.Join(dir, file) }
	ok := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := run(args, path("private-registry"), &out); err != nil {
			t.Fatalf("%s failed: %v", args[0], err)
		}
		return out.String()
	}
	fail := func(args ...string) {
		t.Helper()
		if run(args, path("private-registry"), io.Discard) == nil {
			t.Fatalf("unexpected success: %s", args[0])
		}
	}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(path(name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(path(name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	absent := func(name string) {
		t.Helper()
		if _, err := os.Stat(path(name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected output: %s", name)
		}
	}
	pad := make([]byte, 4096)
	rand.Read(pad)
	write("raw", pad)
	fp := func(role string) string {
		t.Helper()
		output := ok("init", "-home", path(role), "-role", role, "-pad", path("raw"))
		for _, line := range strings.Split(output, "\n") {
			if f, yes := strings.CutPrefix(line, "fingerprint="); yes {
				return f
			}
		}
		t.Fatal("no fingerprint")
		return ""
	}
	alice, bob := fp("A"), fp("B")
	ok("link", "-home", path("A"), "-peer", path("B/exchange.spkey"), "-fingerprint", bob)
	ok("link", "-home", path("B"), "-peer", path("A/exchange.spkey"), "-fingerprint", alice)
	for _, file := range []string{"文本", "bytes"} {
		write(file, append([]byte(file), 0, 0xff))
		ok("seal", "-home", path("A"), "-in", path(file), "-out", path(file+".spmsg"))
	}
	fail("seal", "-home", path("A"), "-in", path("bytes"), "-out", path("文本.spmsg"))
	if out := ok("status", "-home", path("A")); !strings.Contains(out, "used=512\n") || !strings.Contains(out, "frozen=false") {
		t.Fatal("unexpected A status", out)
	}
	damaged := read("文本.spmsg")
	damaged[0] ^= 1
	write("broken", damaged)
	fail("open", "-home", path("B"), "-in", path("broken"), "-out", path("rejected"))
	absent("rejected")
	for _, file := range []string{"bytes", "文本"} {
		out := ok("open", "-home", path("B"), "-in", path(file+".spmsg"), "-out", path(file+".out"))
		if !strings.Contains(out, "duplicate=false") || !bytes.Equal(read(file), read(file+".out")) {
			t.Fatal("wrong delivery")
		}
	}
	again := ok("open", "-home", path("B"), "-in", path("文本.spmsg"), "-out", path("again"))
	if !strings.Contains(again, "duplicate=true") || !bytes.Equal(read("again"), read("文本")) {
		t.Fatal("cannot reread")
	}
	fail("open", "-home", path("B"), "-in", path("bytes.spmsg"), "-out", path("again"))
	if !bytes.Equal(read("again"), read("文本")) {
		t.Fatal("clobbered output")
	}
	if out := ok("status", "-home", path("B")); !strings.Contains(out, "used=0\n") {
		t.Fatal("receive changed outgoing high-water mark")
	}
	if err := os.Rename(path("private-registry"), path("missing")); err != nil {
		t.Fatal(err)
	}
	fail("seal", "-home", path("B"), "-in", path("bytes"), "-out", path("rejected"))
	absent("rejected")
	history := ok("open", "-home", path("B"), "-in", path("bytes.spmsg"), "-out", path("old"), "-history-only")
	if !strings.Contains(history, "警告") || !bytes.Equal(read("old"), read("bytes")) {
		t.Fatal("explicit history read failed")
	}
	absent("private-registry")
}

func TestDemoAndNoImplicitDefaults(t *testing.T) {
	registry := filepath.Join(t.TempDir(), "unused")
	var out bytes.Buffer
	if err := run([]string{"demo"}, registry, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "duplicate=true") {
		t.Fatal("demo did not verify repeated delivery")
	}
	for _, args := range [][]string{{"demo", "x"}, {"init"}, {"link", "-home", "."}, {"seal", "-home", "."}, {"open"}, {"reset"}} {
		if run(args, registry, io.Discard) == nil {
			t.Errorf("expected refusal for %v", args)
		}
	}
	if _, err := os.Stat(registry); !os.IsNotExist(err) {
		t.Fatal("demo or invalid commands created a real registry")
	}
}

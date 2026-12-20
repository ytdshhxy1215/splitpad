//go:build windows && (amd64 || arm64)

package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Exercise real Win32 controls on a hidden top-level window. No interactive
// modal dialogues, session data or general-purpose screen access are needed.
func TestWindowControls(t *testing.T) {
	root := t.TempDir()
	a, err := build(filepath.Join(root, "registry"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { destroy(a.window); a.freeFonts(); runtime.UnlockOSThread() }()
	if len(a.controls) < 22 || a.current != 0 || text(a.controls[volumeEdit]) != "0" {
		t.Fatal("window initialization")
	}
	field := filepath.Join(root, "合成站点")
	setText(a.controls[homeEdit], field)
	click := func(id int) { t.Helper(); send(a.window, 0x111, uintptr(id), uintptr(a.controls[id])) }
	for i, m := range modes {
		setText(a.controls[outputEdit], "old")
		click(navStart + i)
		if a.current != i || text(a.controls[primary]) != m.first || text(a.controls[homeEdit]) != field || text(a.controls[outputEdit]) != "" {
			t.Fatalf("navigation %d", i)
		}
	}
	click(navStart + 3)
	send(a.controls[roleA], 0xf1, 1, 0)
	if a.request("init").Role != "A" {
		t.Fatal("A role not captured")
	}
	click(navStart + 2)
	if a.request("check").Role != "" {
		t.Fatal("role leaked across pages")
	}
	click(primary)
	if !a.busy {
		t.Fatal("worker not running")
	}
	click(navStart + 1)
	if a.current != 2 {
		t.Fatal("navigation allowed during pending operation")
	}
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for a.busy && time.Now().Before(deadline) {
			send(a.window, 0x113, workerTimer, 0)
			runtime.Gosched()
			time.Sleep(time.Millisecond)
		}
		if a.busy {
			t.Fatal("worker stalled")
		}
	}
	wait()
	if !strings.Contains(text(a.controls[reportBox]), "未完成") {
		t.Fatal("missing status")
	}
	// Drive cancel and confirm via the actual controls and owner-thread timer.
	// No MessageBox or interactive file picker is shown by the test.
	click(navStart + 3)
	raw := make([]byte, 4096)
	rand.Read(raw)
	src := filepath.Join(root, "synthetic.raw")
	if err := os.WriteFile(src, raw, 0600); err != nil {
		t.Fatal(err)
	}
	setText(a.controls[inputEdit], src)
	send(a.controls[roleA], 0xf1, 1, 0)
	prompts := 0
	a.confirm = func(h hwnd, body string) bool {
		if h != a.window || !strings.Contains(body, field) {
			t.Fatal("incorrect confirmation")
		}
		prompts++
		return prompts == 2
	}
	click(primary)
	wait()
	if _, err := os.Stat(field); !os.IsNotExist(err) || prompts != 1 {
		t.Fatal("cancel had side effects")
	}
	click(primary)
	wait()
	if _, err := os.Stat(filepath.Join(field, "exchange.spkey")); err != nil || prompts != 2 {
		t.Fatal("confirmed init failed", err)
	}
	if !strings.Contains(text(a.controls[reportBox]), "公钥指纹") {
		t.Fatal("missing fingerprint after confirmation")
	}
}

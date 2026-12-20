//go:build windows && (amd64 || arm64)

package main

import (
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestNativeHelpAndPageLayouts(t *testing.T) {
	a, _ := testApp(t)
	if got := send(a.tips, 0x400+13, 0, 0); got != uintptr(len(hints)) {
		t.Fatalf("tooltip count: %d", got)
	}
	// Read the registered UTF-16 text back from comctl32, not the Go map.
	for i, expected := range hints {
		var buf [4096]uint16
		tool := tipInfo{owner: a.window, id: uintptr(a.controls[helpStart+i]), flags: 1, text: &buf[0]}
		tool.size = uint32(unsafe.Offsetof(tool.reserved))
		send(a.tips, 0x400+56, uintptr(len(buf)), uintptr(unsafe.Pointer(&tool))) // TTM_GETTEXTW
		if expected == "" || windows.UTF16ToString(buf[:]) != expected {
			t.Fatalf("tooltip %d not registered correctly: %q", i, windows.UTF16ToString(buf[:]))
		}
	}
	seen := map[int]bool{}
	check := func() {
		t.Helper()
		a.layout()
		for id, c := range a.visible {
			if c.x < 0 || c.y < 0 || c.x+c.w > windowW || c.y+c.h > windowH || a.controls[id] == 0 {
				t.Fatalf("control %d outside page %d", id, a.page)
			}
			if c.kind == helpButton {
				seen[id-helpStart] = true
			}
			for j, b := range a.visible {
				if j <= id {
					continue
				}
				if c.x < b.x+b.w && b.x < c.x+c.w && c.y < b.y+b.h && b.y < c.y+c.h {
					t.Fatalf("page %d: overlap %d %+v and %d %+v", a.page, id, c, j, b)
				}
			}
		}
	}
	for _, item := range menu {
		a.page = item.page
		for _, receive := range []bool{false, true} {
			a.receive = receive
			for _, public := range []bool{false, true} {
				a.publicMode = public
				for _, done := range []bool{false, true} {
					a.fileDone = done
					a.innerBook = done
					check()
				}
			}
		}
	}
	a.page = books
	a.profile.Home = "example"
	a.ids = []uint32{0, 1}
	for _, section := range []int{overview, newBook, binding, appendBook} {
		a.bookPage = section
		check()
	}
	for i := range hints {
		if !seen[i] {
			t.Errorf("help %d not available on any form", i)
		}
	}
}
func TestWindowChooseCipherWithoutLosingPaste(t *testing.T) {
	a, _ := testApp(t)
	press(t, a, navStart+messages)
	press(t, a, modeReceive)
	a.confirm = func(hwnd, string) bool { t.Fatal("changing mode before decryption should keep draft"); return false }
	const pasted = "SplitpadAge:example"
	setText(a.controls[messageBox], pasted)
	send(a.window, 0x111, uintptr(messageBox|0x300<<16), uintptr(a.controls[messageBox]))
	if !strings.Contains(a.status, "公钥") || a.publicMode {
		t.Fatal("missing guidance or silent switch")
	}
	press(t, a, useKey)
	if !a.publicMode || a.value(messageBox) != pasted {
		t.Fatal("lost pasted text on selecting public key mode")
	}
	setText(a.controls[messageBox], "Splitpad:example")
	send(a.window, 0x111, uintptr(messageBox|0x300<<16), uintptr(a.controls[messageBox]))
	if !strings.Contains(a.status, "密码本") || !a.publicMode {
		t.Fatal("missing OTP hint")
	}
	press(t, a, useBook)
	if a.publicMode || a.value(messageBox) != "Splitpad:example" {
		t.Fatal("lost pasted text on selecting book mode")
	}
}

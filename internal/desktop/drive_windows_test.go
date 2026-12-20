//go:build windows

package desktop_test

import (
	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"testing"
)

func TestRejectNonLocalWindowsPaths(t *testing.T) {
	if !desktop.LocalPath(t.TempDir()) {
		t.Fatal("expected a local test drive")
	}
	for _, s := range []string{`\\server\share\path`, `\/server/share/path`, `/\server\share\path`, `//server/share/path`, `\\?\C:\site`, `\\.\C:\site`, `C:relative`, `C:\file:stream`, `\path`, "C:\\file\x00tail"} {
		if desktop.LocalPath(s) {
			t.Errorf("not a local path: %q", s)
		}
	}
}

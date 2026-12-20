package localstate_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/localstate"
)

func TestRegistryKeepsPriorCLILocation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("APPDATA", filepath.Join(root, "must-not-roam"))
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("HOME", root)
	want := root
	if runtime.GOOS != "windows" {
		var err error
		want, err = os.UserConfigDir()
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := localstate.Registry()
	if err != nil || got != filepath.Join(want, "splitpad", "ledger-v1") {
		t.Fatalf("registry root changed: %q %v", got, err)
	}
	if _, err := os.Stat(got); !os.IsNotExist(err) {
		t.Fatal("lookup created registry")
	}
}

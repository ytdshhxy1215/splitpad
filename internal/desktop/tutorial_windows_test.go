package desktop_test

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// Directory junctions work on Windows without symlink creation privileges.
func makeTutorialLink(t *testing.T, link, target string) {
	t.Helper()
	dir := filepath.Dir(link)
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Base(link), rel)
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create junction: %v: %s", err, output)
	}
}

func TestTutorialWindowsNames(t *testing.T) {
	isolatedSites(t)
	tut := newExercise(t)
	for _, name := range []string{`NUL`, `COM1`, `CONIN$`, `file:stream`, `..\B\private`, `.. \B\private`, `file.`, `file `} {
		path := tut.Home(0) + `\` + name
		if tut.Check(0, path) == nil || tut.Check(0, "", "", path) == nil {
			t.Errorf("accepted Windows alias or traversal %q", name)
		}
	}
}

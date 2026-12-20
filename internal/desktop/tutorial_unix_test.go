//go:build unix

package desktop_test

import (
	"os"
	"testing"
)

func makeTutorialLink(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

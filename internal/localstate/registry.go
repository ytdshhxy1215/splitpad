// Package localstate keeps the per-account registry identical across clients.
package localstate

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// Registry computes a location without creating a directory.
func Registry() (string, error) {
	var root string
	var err error
	if runtime.GOOS == "windows" {
		root = os.Getenv("LOCALAPPDATA")
	} else {
		root, err = os.UserConfigDir()
	}
	if err != nil || !filepath.IsAbs(root) {
		return "", errors.New("no absolute local configuration directory")
	}
	return filepath.Join(root, "splitpad", "ledger-v1"), nil
}

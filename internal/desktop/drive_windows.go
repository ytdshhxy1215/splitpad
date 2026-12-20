//go:build windows

package desktop

import (
	"golang.org/x/sys/windows"
	"strings"
)

// Accept local drive-letter paths only. Mapped network drives, UNC and device
// namespaces (including mixed slashes), ADS and drive-relative paths are not
// desktop targets. This is not a sandbox against local directory redirection.
func localDrive(path string) bool {
	if len(path) < 3 || path[1] != ':' || (path[2] != '\\' && path[2] != '/') || strings.Contains(path[2:], ":") {
		return false
	}
	letter := path[0]
	if !(letter >= 'a' && letter <= 'z' || letter >= 'A' && letter <= 'Z') {
		return false
	}
	root := [4]uint16{uint16(letter), ':', '\\', 0}
	kind := windows.GetDriveType(&root[0])
	return kind == windows.DRIVE_FIXED || kind == windows.DRIVE_REMOVABLE
}

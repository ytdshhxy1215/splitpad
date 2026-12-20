//go:build !windows

package desktop

// Only used by cross-platform action tests; the GUI is Windows-only.
func localDrive(string) bool { return true }

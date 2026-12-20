package ledger

import (
	"os"

	"golang.org/x/sys/windows"
)

func lock(f *os.File) error {
	// os.File uses a synchronous handle. Wait for the preceding owner,
	// including when the competing handle belongs to this same process.
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

// Windows has no portable directory fsync. Both regular files are flushed
// on their own handles; updates never rename or replace either entry.
func syncCreation(string) error { return nil }

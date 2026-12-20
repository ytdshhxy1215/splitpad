package desktop

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func tutorialDirectory(info os.FileInfo) bool { return info.IsDir() }

func (s *tutorialSession) safeEntry(path string, info os.FileInfo, cleaning bool) bool {
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Dev != s.info.Sys().(*syscall.Stat_t).Dev {
		return false
	}
	if !cleaning && !info.IsDir() && (!info.Mode().IsRegular() || stat.Nlink != 1) {
		return false
	}
	// A Linux bind mount can expose an unrelated tree on the same device.
	// O_PATH inspects the entry without reading it or blocking on a FIFO.
	f, err := s.root.OpenFile(path, unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	var st unix.Statx_t
	err = unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_TYPE, &st)
	return err == nil && st.Attributes&unix.STATX_ATTR_MOUNT_ROOT == 0
}

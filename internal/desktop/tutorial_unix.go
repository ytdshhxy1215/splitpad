//go:build unix && !linux

package desktop

import (
	"os"
	"syscall"
)

func tutorialDirectory(info os.FileInfo) bool { return info.IsDir() }

func (s *tutorialSession) safeEntry(_ string, info os.FileInfo, cleaning bool) bool {
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Dev != s.info.Sys().(*syscall.Stat_t).Dev {
		return false
	}
	return cleaning || info.IsDir() || info.Mode().IsRegular() && stat.Nlink == 1
}

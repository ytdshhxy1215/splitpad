package desktop

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

func tutorialDirectory(info os.FileInfo) bool {
	return info.IsDir() && info.Sys().(*syscall.Win32FileAttributeData).FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func (s *tutorialSession) safeEntry(path string, info os.FileInfo, _ bool) bool {
	if info.IsDir() {
		return tutorialDirectory(info)
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Win32FileAttributeData).FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return false
	}
	f, err := s.root.Open(path)
	if err != nil {
		return false
	}
	var data windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &data)
	return f.Close() == nil && err == nil && data.NumberOfLinks == 1 && data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

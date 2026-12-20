//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"golang.org/x/sys/windows"
)

var (
	pickerCoCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	pickerCLSIDOpen        = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	pickerCLSIDSave        = windows.GUID{Data1: 0xc0b4e2f3, Data2: 0xba21, Data3: 0x4773, Data4: [8]byte{0x8d, 0xba, 0x33, 0x5e, 0xc9, 0x46, 0xeb, 0x8b}}
	pickerIIDFileDialog    = windows.GUID{Data1: 0x42f85136, Data2: 0xdb7e, Data3: 0x439c, Data4: [8]byte{0x85, 0xf1, 0xe4, 0x07, 0x5d, 0x13, 0x5f, 0xc8}}
)

const (
	pickerFOSOverwritePrompt  = 0x00000002
	pickerFOSNoChangeDir      = 0x00000008
	pickerFOSPickFolders      = 0x00000020
	pickerFOSForceFileSystem  = 0x00000040
	pickerFOSPathMustExist    = 0x00000800
	pickerFOSFileMustExist    = 0x00001000
	pickerFOSNoTestFileCreate = 0x00010000
	pickerFOSDontAddToRecent  = 0x02000000
	pickerSIGDNFileSysPath    = 0x80058000
	pickerCancelled           = 0x80070000 | uint32(windows.ERROR_CANCELLED)
)

// Only the required prefixes of the IFileDialog and IShellItem vtables.
type pickerDialog struct {
	vtbl *struct {
		_                      [2]uintptr // QueryInterface, AddRef
		release                uintptr
		show                   uintptr
		_                      [5]uintptr // SetFileTypes through Unadvise
		setOptions, getOptions uintptr
		_                      [6]uintptr // SetDefaultFolder through GetFileName
		setTitle               uintptr
		_                      [2]uintptr // SetOkButtonLabel, SetFileNameLabel
		getResult              uintptr
	}
}

type pickerItem struct {
	vtbl *struct {
		_              [2]uintptr
		release        uintptr
		_              [2]uintptr // BindToHandler, GetParent
		getDisplayName uintptr
	}
}

func chooseFile(owner hwnd, title string, save bool) (string, error) {
	if save {
		return pickerChoose(owner, title, &pickerCLSIDSave, pickerFOSNoTestFileCreate)
	}
	return pickerChoose(owner, title, &pickerCLSIDOpen, pickerFOSFileMustExist)
}

func chooseFolder(owner hwnd, title string) (string, error) {
	return pickerChoose(owner, title, &pickerCLSIDOpen, pickerFOSPickFolders|pickerFOSFileMustExist)
}

func pickerCheck(op string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s: HRESULT 0x%08X", op, uint32(hr))
	}
	return nil
}

// The UI loop keeps this goroutine on the same OS thread throughout the call.
func pickerChoose(owner hwnd, title string, clsid *windows.GUID, flags uint32) (string, error) {
	caption, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return "", err
	}
	// x/sys reports S_FALSE as an error, but it too requires CoUninitialize.
	err = windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if err != nil && err != syscall.Errno(windows.S_FALSE) {
		return "", fmt.Errorf("CoInitializeEx: %w", err)
	}
	defer windows.CoUninitialize()

	var dialog *pickerDialog
	hr, _, _ := syscall.SyscallN(pickerCoCreateInstance.Addr(), uintptr(unsafe.Pointer(clsid)), 0,
		windows.CLSCTX_INPROC_SERVER, uintptr(unsafe.Pointer(&pickerIIDFileDialog)), uintptr(unsafe.Pointer(&dialog)))
	if err := pickerCheck("CoCreateInstance", hr); err != nil {
		return "", err
	}
	defer syscall.SyscallN(dialog.vtbl.release, uintptr(unsafe.Pointer(dialog)))

	var options uint32
	hr, _, _ = syscall.SyscallN(dialog.vtbl.getOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&options)))
	if err := pickerCheck("IFileDialog.GetOptions", hr); err != nil {
		return "", err
	}
	options |= flags | pickerFOSNoChangeDir | pickerFOSForceFileSystem | pickerFOSPathMustExist | pickerFOSDontAddToRecent
	save := clsid == &pickerCLSIDSave
	if save {
		// An existing target is never accepted, even with user confirmation.
		options &^= pickerFOSOverwritePrompt
	}
	hr, _, _ = syscall.SyscallN(dialog.vtbl.setOptions, uintptr(unsafe.Pointer(dialog)), uintptr(options))
	if err := pickerCheck("IFileDialog.SetOptions", hr); err != nil {
		return "", err
	}
	hr, _, _ = syscall.SyscallN(dialog.vtbl.setTitle, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(caption)))
	runtime.KeepAlive(caption)
	if err := pickerCheck("IFileDialog.SetTitle", hr); err != nil {
		return "", err
	}
	hr, _, _ = syscall.SyscallN(dialog.vtbl.show, uintptr(unsafe.Pointer(dialog)), uintptr(owner))
	if uint32(hr) == pickerCancelled {
		return "", nil
	}
	if err := pickerCheck("IFileDialog.Show", hr); err != nil {
		return "", err
	}

	var item *pickerItem
	hr, _, _ = syscall.SyscallN(dialog.vtbl.getResult, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item)))
	if err := pickerCheck("IFileDialog.GetResult", hr); err != nil {
		return "", err
	}
	defer syscall.SyscallN(item.vtbl.release, uintptr(unsafe.Pointer(item)))

	var path *uint16
	hr, _, _ = syscall.SyscallN(item.vtbl.getDisplayName, uintptr(unsafe.Pointer(item)), pickerSIGDNFileSysPath, uintptr(unsafe.Pointer(&path)))
	if err := pickerCheck("IShellItem.GetDisplayName", hr); err != nil {
		return "", err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	selected := windows.UTF16PtrToString(path)
	if !desktop.LocalPath(selected) {
		return "", fmt.Errorf("请选择完整的本地磁盘路径")
	}
	if save {
		// Selection cannot reserve the name. The writer must still create exclusively.
		switch _, err := windows.GetFileAttributes(path); err {
		case nil:
			return "", windows.ERROR_FILE_EXISTS
		case windows.ERROR_FILE_NOT_FOUND:
			// The parent exists and the requested name is unused.
		default:
			return "", fmt.Errorf("GetFileAttributesW: %w", err)
		}
	}
	return selected, nil
}

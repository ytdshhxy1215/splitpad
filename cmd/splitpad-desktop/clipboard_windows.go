//go:build windows && (amd64 || arm64)

package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"golang.org/x/sys/windows"
)

var clipboardKernel32 = windows.NewLazySystemDLL("kernel32.dll")

// validPublicClipboard checks public framing only. It cannot establish origin.
func validPublicClipboard(value string) bool {
	if desktop.IsAgeCiphertext(value) {
		return true
	}
	if len(value) == 64 {
		for i := range len(value) {
			c := value[i]
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
		return true
	}

	// SP01 has 94 fixed bytes and a padded body in 256-byte blocks.
	// The desktop's 64 KiB text limit plus 68 inner bytes needs one extra block.
	const fixed, block = 94, 256
	const maxEnvelope = fixed + (64 << 10) + block
	body, ok := strings.CutPrefix(value, "Splitpad:")
	if !ok || len(body) < base64.StdEncoding.EncodedLen(fixed+block) ||
		len(body) > base64.StdEncoding.EncodedLen(maxEnvelope) || len(body)%4 != 0 {
		return false
	}
	// Even Strict ignores CR and LF. Never trim or normalize clipboard input.
	if strings.ContainsAny(body, "\r\n") {
		return false
	}
	envelope, err := base64.StdEncoding.Strict().DecodeString(body)
	return err == nil && bytes.HasPrefix(envelope, []byte("SP01\x01")) &&
		len(envelope) >= fixed+block && len(envelope) <= maxEnvelope && (len(envelope)-fixed)%block == 0
}

// copyPublic is for an explicit Copy click on a generated ciphertext or a
// displayed fingerprint. Never pass an input control or a decryption result.
func copyPublic(h hwnd, value string) error {
	if h == 0 || !validPublicClipboard(value) {
		return errors.New("clipboard: expected an owner and a complete public value")
	}
	const (
		cfUnicodeText = 13
		gmemMoveable  = 0x0002
		gmemZeroInit  = 0x0040
		cpUTF8        = 65001
	)
	// Windows Clipboard Formats, Cloud Clipboard and Clipboard History.
	// Request exclusion before publishing text. Registration alone does not
	// prove the OS or any third-party clipboard manager honors these requests.
	items := [...]struct {
		name        string
		format, mem uintptr
	}{
		{name: "ExcludeClipboardContentFromMonitorProcessing"},
		{name: "CanIncludeInClipboardHistory"},
		{name: "CanUploadToCloudClipboard"},
		{format: cfUnicodeText},
	}
	kernel := clipboardKernel32
	alloc := kernel.NewProc("GlobalAlloc")
	free := kernel.NewProc("GlobalFree")
	register := nativeUser32.NewProc("RegisterClipboardFormatW")
	defer func() {
		for _, item := range items {
			if item.mem != 0 {
				free.Call(item.mem)
			}
		}
	}()

	// Stage all four independent handles before disturbing the old clipboard.
	for i := range items {
		item := &items[i]
		size := uintptr(4) // zero DWORD for each opt-out
		if item.format == cfUnicodeText {
			size = 2 * uintptr(len(value)+1) // ASCII, plus a zero UTF-16 terminator
		} else {
			name, err := windows.UTF16PtrFromString(item.name)
			if err != nil {
				return err
			}
			id, _, err := register.Call(uintptr(unsafe.Pointer(name)))
			runtime.KeepAlive(name)
			if id == 0 {
				return fmt.Errorf("RegisterClipboardFormatW: %w", err)
			}
			item.format = id
		}
		mem, _, err := alloc.Call(gmemMoveable|gmemZeroInit, size)
		if mem == 0 {
			return fmt.Errorf("GlobalAlloc: %w", err)
		}
		item.mem = mem
	}

	// Convert directly into locked native memory. The address stays a uintptr
	// and is used only until GlobalUnlock. The final zero word is untouched.
	text := items[len(items)-1].mem
	dst, _, err := kernel.NewProc("GlobalLock").Call(text)
	if dst == 0 {
		return fmt.Errorf("GlobalLock: %w", err)
	}
	n := uintptr(len(value))
	written, _, convertErr := kernel.NewProc("MultiByteToWideChar").Call(
		cpUTF8, 0, uintptr(unsafe.Pointer(unsafe.StringData(value))), n, dst, n)
	runtime.KeepAlive(value)
	locked, _, err := kernel.NewProc("GlobalUnlock").Call(text)
	if locked != 0 {
		return errors.New("GlobalUnlock: clipboard memory still locked")
	}
	if err != windows.ERROR_SUCCESS {
		return fmt.Errorf("GlobalUnlock: %w", err)
	}
	if written != n {
		return fmt.Errorf("MultiByteToWideChar: %w", convertErr)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, err := nativeUser32.NewProc("OpenClipboard").Call(uintptr(h)); ok == 0 {
		return fmt.Errorf("OpenClipboard: %w", err)
	}
	var result error
	if ok, _, err := nativeUser32.NewProc("EmptyClipboard").Call(); ok == 0 {
		result = fmt.Errorf("EmptyClipboard: %w", err)
	} else {
		set := nativeUser32.NewProc("SetClipboardData")
		for i, item := range items {
			if handle, _, err := set.Call(item.format, item.mem); handle == 0 {
				result = fmt.Errorf("SetClipboardData(%d): %w", item.format, err)
				break
			}
			items[i].mem = 0 // Windows now owns this handle.
		}
	}
	if ok, _, err := nativeUser32.NewProc("CloseClipboard").Call(); ok == 0 {
		return errors.Join(result, fmt.Errorf("CloseClipboard: %w", err))
	}
	return result
}

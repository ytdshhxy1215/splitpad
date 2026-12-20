//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

type hwnd uintptr

type nativeHandler = func(hwnd, uint32, uintptr, uintptr) (uintptr, bool)

// WNDCLASSEXW and MSG use the normal Win64 alignment on both targets.
type nativeWndClassEx struct {
	size, style              uint32
	wndProc                  uintptr
	classExtra, windowExtra  int32
	instance                 windows.Handle
	icon, cursor, background uintptr
	menuName, className      *uint16
	smallIcon                uintptr
}

type nativeMsg struct {
	window         hwnd
	message        uint32
	wParam, lParam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

var (
	nativeUser32 = windows.NewLazySystemDLL("user32.dll")
	nativeGDI32  = windows.NewLazySystemDLL("gdi32.dll")

	nativeSetProcessDPIAware       = nativeUser32.NewProc("SetProcessDPIAware")
	nativeGetDC                    = nativeUser32.NewProc("GetDC")
	nativeReleaseDC                = nativeUser32.NewProc("ReleaseDC")
	nativeGetDeviceCaps            = nativeGDI32.NewProc("GetDeviceCaps")
	nativeLoadCursor               = nativeUser32.NewProc("LoadCursorW")
	nativeRegisterClassEx          = nativeUser32.NewProc("RegisterClassExW")
	nativeDefWindowProc            = nativeUser32.NewProc("DefWindowProcW")
	nativePostQuitMessage          = nativeUser32.NewProc("PostQuitMessage")
	nativeAdjustWindowRectEx       = nativeUser32.NewProc("AdjustWindowRectEx")
	nativeSystemParametersInfo     = nativeUser32.NewProc("SystemParametersInfoW")
	nativeCreateWindowEx           = nativeUser32.NewProc("CreateWindowExW")
	nativeGetWindowThreadProcessID = nativeUser32.NewProc("GetWindowThreadProcessId")
	nativeShowWindow               = nativeUser32.NewProc("ShowWindow")
	nativeGetMessage               = nativeUser32.NewProc("GetMessageW")
	nativeIsDialogMessage          = nativeUser32.NewProc("IsDialogMessageW")
	nativeTranslateMessage         = nativeUser32.NewProc("TranslateMessage")
	nativeDispatchMessage          = nativeUser32.NewProc("DispatchMessageW")
	nativeGetWindowTextLength      = nativeUser32.NewProc("GetWindowTextLengthW")
	nativeGetWindowText            = nativeUser32.NewProc("GetWindowTextW")
	nativeSetWindowText            = nativeUser32.NewProc("SetWindowTextW")
	nativeEnableWindow             = nativeUser32.NewProc("EnableWindow")
	nativeDestroyWindow            = nativeUser32.NewProc("DestroyWindow")
	nativeSetTimer                 = nativeUser32.NewProc("SetTimer")
	nativeKillTimer                = nativeUser32.NewProc("KillTimer")
	nativeSendMessage              = nativeUser32.NewProc("SendMessageW")
	nativeCreateFont               = nativeGDI32.NewProc("CreateFontW")
	nativeDeleteObject             = nativeGDI32.NewProc("DeleteObject")
)

func init() {
	// A manifest may already have set the process DPI awareness.
	nativeSetProcessDPIAware.Call()
}

func dpiScale() int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc, _, _ := nativeGetDC.Call(0)
	if dc == 0 {
		return 96
	}
	dpi, _, _ := nativeGetDeviceCaps.Call(dc, 88) // LOGPIXELSX
	nativeReleaseDC.Call(0, dc)
	if dpi == 0 {
		return 96
	}
	// Keep the fixed-size form within the primary work area on small screens.
	var rect windows.Rect
	if ok, _, _ := nativeSystemParametersInfo.Call(0x0030, 0, uintptr(unsafe.Pointer(&rect)), 0); ok != 0 {
		return max(72, min(int(dpi), (int(rect.Right-rect.Left)-40)*96/820, (int(rect.Bottom-rect.Top)-84)*96/578))
	}
	return int(dpi)
}

const nativeClassName = "SplitPad.Desktop.Window"

var nativeRegister = sync.OnceValues(func() (windows.Handle, error) {
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &instance); err != nil {
		return 0, fmt.Errorf("GetModuleHandleExW: %w", err)
	}
	cursor, _, err := nativeLoadCursor.Call(0, 32512) // IDC_ARROW
	if cursor == 0 {
		return 0, fmt.Errorf("LoadCursorW: %w", err)
	}
	name, _ := windows.UTF16PtrFromString(nativeClassName)
	wc := nativeWndClassEx{
		size:       uint32(unsafe.Sizeof(nativeWndClassEx{})),
		wndProc:    windows.NewCallback(nativeWindowProc),
		instance:   instance,
		cursor:     cursor,
		background: 15 + 1, // COLOR_BTNFACE + 1
		className:  name,
	}
	atom, _, err := nativeRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return 0, fmt.Errorf("RegisterClassExW: %w", err)
	}
	return instance, nil
})

// CreateWindowExW calls the window procedure before returning its HWND. Keep
// Go closures on the Go side, never in a Win32 LPARAM or window extra bytes.
var (
	nativePending  sync.Map // OS thread ID -> nativeHandler, until WM_NCCREATE
	nativeHandlers sync.Map // hwnd -> nativeHandler, until WM_NCDESTROY
)

func nativeWindowProc(h hwnd, msg uint32, w, l uintptr) uintptr {
	const (
		wmNCCreate  = 0x0081
		wmNCDestroy = 0x0082
		wmDestroy   = 0x0002
	)
	if msg == wmNCCreate {
		if fn, ok := nativePending.LoadAndDelete(windows.GetCurrentThreadId()); ok {
			nativeHandlers.Store(h, fn)
		}
	}
	if msg == wmNCDestroy {
		defer nativeHandlers.Delete(h)
	}
	if msg == wmDestroy {
		defer nativePostQuitMessage.Call(0)
	}
	if fn, ok := nativeHandlers.Load(h); ok {
		if result, handled := fn.(nativeHandler)(h, msg, w, l); handled {
			return result
		}
	}
	result, _, _ := nativeDefWindowProc.Call(uintptr(h), uintptr(msg), w, l)
	return result
}

// On success, call showAndRun on this same goroutine. All intervening UI
// work (including creating the children) stays on the window's owner thread.
func createWindow(title string, width, height int, handler func(hwnd, uint32, uintptr, uintptr) (uintptr, bool)) (hwnd, error) {
	const style = 0x00C00000 | 0x00080000 | 0x00020000 // WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX
	if width <= 0 || height <= 0 || width > 1<<31-1 || height > 1<<31-1 {
		return 0, fmt.Errorf("invalid client size: %dx%d", width, height)
	}
	frame := windows.Rect{Right: int32(width), Bottom: int32(height)}
	if ok, _, err := nativeAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&frame)), style, 0, 0); ok == 0 {
		return 0, fmt.Errorf("AdjustWindowRectEx: %w", err)
	}
	var area windows.Rect
	const spiGetWorkArea = 0x0030
	if ok, _, err := nativeSystemParametersInfo.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&area)), 0); ok == 0 {
		return 0, fmt.Errorf("SystemParametersInfoW: %w", err)
	}
	w, h := int(frame.Right-frame.Left), int(frame.Bottom-frame.Top)
	x := int(area.Left) + (int(area.Right-area.Left)-w)/2
	y := int(area.Top) + (int(area.Bottom-area.Top)-h)/2

	runtime.LockOSThread()
	if handler != nil {
		tid := windows.GetCurrentThreadId()
		nativePending.Store(tid, handler)
		defer nativePending.Delete(tid)
	}
	window, err := nativeCreate(0, nativeClassName, title, 0, style, 0, x, y, w, h)
	if err != nil {
		runtime.UnlockOSThread()
	}
	return window, err
}

func child(parent hwnd, class, text string, id int, style uint32, x, y, w, h int) (hwnd, error) {
	var exStyle uint32
	if strings.EqualFold(class, "EDIT") {
		exStyle = 0x00000200 // WS_EX_CLIENTEDGE
	}
	style |= 0x40000000 | 0x10000000 // WS_CHILD | WS_VISIBLE
	return nativeCreate(parent, class, text, id, style, exStyle, x, y, w, h)
}

func nativeCreate(parent hwnd, class, title string, id int, style, exStyle uint32, x, y, w, h int) (hwnd, error) {
	instance, err := nativeRegister()
	if err != nil {
		return 0, err
	}
	name, err := windows.UTF16PtrFromString(class)
	if err != nil {
		return 0, fmt.Errorf("window class: %w", err)
	}
	caption, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0, fmt.Errorf("window text: %w", err)
	}
	window, _, err := nativeCreateWindowEx.Call(uintptr(exStyle), uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(caption)), uintptr(style), uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		uintptr(parent), uintptr(id), uintptr(instance), 0)
	if window == 0 {
		return 0, fmt.Errorf("CreateWindowExW(%s): %w", class, err)
	}
	return hwnd(window), nil
}

func showAndRun(h hwnd) error {
	tid, _, err := nativeGetWindowThreadProcessID.Call(uintptr(h), 0)
	if tid == 0 {
		return fmt.Errorf("GetWindowThreadProcessId: %w", err)
	}
	if uint32(tid) != windows.GetCurrentThreadId() {
		return fmt.Errorf("showAndRun must run on the window's owner thread")
	}
	defer runtime.UnlockOSThread()
	nativeShowWindow.Call(uintptr(h), 5) // SW_SHOW
	var msg nativeMsg
	for {
		result, _, err := nativeGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(result) {
		case -1:
			return fmt.Errorf("GetMessageW: %w", err)
		case 0:
			return nil // WM_QUIT
		}
		if handled, _, _ := nativeIsDialogMessage.Call(uintptr(h), uintptr(unsafe.Pointer(&msg))); handled == 0 {
			nativeTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			nativeDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

func text(h hwnd) string {
	length, _, _ := nativeGetWindowTextLength.Call(uintptr(h))
	if length == 0 {
		return ""
	}
	buf := make([]uint16, length+1)
	n, _, _ := nativeGetWindowText.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func setText(h hwnd, s string) {
	if p, err := windows.UTF16PtrFromString(s); err == nil {
		nativeSetWindowText.Call(uintptr(h), uintptr(unsafe.Pointer(p)))
	}
}

func enable(h hwnd, b bool) {
	var enabled uintptr
	if b {
		enabled = 1
	}
	nativeEnableWindow.Call(uintptr(h), enabled)
}

// show changes a child control's visibility without activating it.
func show(h hwnd, b bool) {
	var cmd uintptr // SW_HIDE
	if b {
		cmd = 8 // SW_SHOWNA
	}
	nativeShowWindow.Call(uintptr(h), cmd)
}

func destroy(h hwnd) {
	nativeDestroyWindow.Call(uintptr(h))
}

// A timer installed before starting the worker lets the owner thread drain
// completion without depending on a fallible PostMessage from the worker.
func pollWorker(h hwnd) bool {
	id, _, _ := nativeSetTimer.Call(uintptr(h), workerTimer, 100, 0)
	return id != 0
}
func stopPolling(h hwnd) { nativeKillTimer.Call(uintptr(h), workerTimer) }

// For synchronous pointer arguments, convert directly in the call to send.
// The receiving control must not retain Go pointers after the call.
//
//go:uintptrescapes
func send(h hwnd, msg uint32, w, l uintptr) uintptr {
	result, _, _ := nativeSendMessage.Call(uintptr(h), uintptr(msg), w, l)
	return result
}

func dialog(h hwnd, title, body string, flags uint32) int {
	caption, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0
	}
	message, err := windows.UTF16PtrFromString(body)
	if err != nil {
		return 0
	}
	result, _ := windows.MessageBox(windows.HWND(h), message, caption, flags)
	return int(result)
}

func font(heightPx int, bold bool) uintptr {
	if heightPx <= 0 || heightPx > 1<<31-1 {
		return 0
	}
	weight := 400 // FW_NORMAL
	if bold {
		weight = 700 // FW_BOLD
	}
	face, _ := windows.UTF16PtrFromString("Microsoft YaHei UI")
	handle, _, _ := nativeCreateFont.Call(uintptr(-heightPx), 0, 0, 0, uintptr(weight),
		0, 0, 0, 1, 0, 0, 0, 0, uintptr(unsafe.Pointer(face))) // DEFAULT_CHARSET
	return handle
}

func releaseFont(handle uintptr) {
	if handle != 0 {
		nativeDeleteObject.Call(handle)
	}
}

// Use the system dialog background and keep the normal system colors when
// high contrast is requested. No handles obtained here need to be released.
func accentLabel(dc uintptr) uintptr {
	const colorFace = 15
	bg, _, _ := nativeUser32.NewProc("GetSysColor").Call(colorFace)
	nativeGDI32.NewProc("SetBkColor").Call(dc, bg)
	var hc struct {
		Size, Flags uint32
		Scheme      *uint16
	}
	hc.Size = uint32(unsafe.Sizeof(hc))
	ok, _, _ := nativeSystemParametersInfo.Call(0x42, uintptr(hc.Size), uintptr(unsafe.Pointer(&hc)), 0)
	if ok != 0 && hc.Flags&1 == 0 && bg&255 > 185 {
		nativeGDI32.NewProc("SetTextColor").Call(dc, 0x645807) // COLORREF 07 58 64
	}
	brush, _, _ := nativeUser32.NewProc("GetSysColorBrush").Call(colorFace)
	return brush
}

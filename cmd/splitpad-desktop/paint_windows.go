//go:build windows && (amd64 || arm64)

package main

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const windowW, windowH, railW = 1000, 686, 200

type color uint32 // RGB, kept in design order
const (
	navy color = 0x112d34
	deep color = 0x1d4248

	mint  color = 0x96efd1
	dim   color = 0xa6c3c5
	white color = 0xffffff
	ink   color = 0x152f36
	muted color = 0x526a73
	hint  color = 0x6b8087
	line  color = 0xd6e1e2
	paper color = 0xf3f7f7
	tint  color = 0xe2f6ef
	green color = 0x076e5b
	pine  color = 0x045246
	pale  color = 0xf0faf6
	coral color = 0xc74d3b

	gold color = 0xf7be67
)
const (
	regularFace = iota
	boldFace
	captionFace
	titleFace
	sectionFace
	brandFace
	miniFace
	faceCount
)

func (c color) win() uintptr { return uintptr((c&0xff)<<16 | (c & 0xff00) | c>>16) }

var (
	solid        = nativeGDI32.NewProc("CreateSolidBrush")
	createPen    = nativeGDI32.NewProc("CreatePen")
	selectObj    = nativeGDI32.NewProc("SelectObject")
	roundRect    = nativeGDI32.NewProc("RoundRect")
	ellipse      = nativeGDI32.NewProc("Ellipse")
	moveTo       = nativeGDI32.NewProc("MoveToEx")
	lineTo       = nativeGDI32.NewProc("LineTo")
	polygon      = nativeGDI32.NewProc("Polygon")
	fillRect     = nativeUser32.NewProc("FillRect")
	drawText     = nativeUser32.NewProc("DrawTextW")
	textColor    = nativeGDI32.NewProc("SetTextColor")
	bgColor      = nativeGDI32.NewProc("SetBkColor")
	setMode      = nativeGDI32.NewProc("SetBkMode")
	drawFocus    = nativeUser32.NewProc("DrawFocusRect")
	invalidate   = nativeUser32.NewProc("InvalidateRect")
	moveWindow   = nativeUser32.NewProc("MoveWindow")
	setFocus     = nativeUser32.NewProc("SetFocus")
	getFocus     = nativeUser32.NewProc("GetFocus")
	beginPaint   = nativeUser32.NewProc("BeginPaint")
	endPaint     = nativeUser32.NewProc("EndPaint")
	copyNative   = windows.NewLazySystemDLL("kernel32.dll").NewProc("RtlMoveMemory")
	createDC     = nativeGDI32.NewProc("CreateCompatibleDC")
	createBitmap = nativeGDI32.NewProc("CreateCompatibleBitmap")
	deleteDC     = nativeGDI32.NewProc("DeleteDC")
	blit         = nativeGDI32.NewProc("BitBlt")
)

type bounds struct{ x, y, w, h int }
type point struct{ x, y int32 }
type paintInfo struct {
	dc           uintptr
	erase        int32
	rect         windows.Rect
	restore, inc int32
	rest         [32]byte
}
type drawInfo struct {
	kind, id, action, stateAction, state uint32
	control                              hwnd
	dc                                   uintptr
	rect                                 windows.Rect
	data                                 uintptr
}
type painter struct {
	*app
	dc uintptr
}

func (a *app) px(n int) int { return (n*a.dpi + 48) / 96 }
func (a *app) rect(b bounds) windows.Rect {
	return windows.Rect{Left: int32(a.px(b.x)), Top: int32(a.px(b.y)), Right: int32(a.px(b.x + b.w)), Bottom: int32(a.px(b.y + b.h))}
}
func (a *app) repaint() { invalidate.Call(uintptr(a.window), 0, 0) }
func (a *app) makePalette() {
	for i, p := range []struct {
		size int
		bold bool
	}{{15, false}, {15, true}, {13, false}, {27, true}, {19, true}, {22, true}, {13, true}} {
		a.fonts[i] = font(a.px(p.size), p.bold)
	}
	a.brush = make(map[color]uintptr)
	var hc struct {
		size, flags uint32
		name        *uint16
	}
	hc.size = uint32(unsafe.Sizeof(hc))
	ok, _, _ := nativeSystemParametersInfo.Call(0x42, uintptr(hc.size), uintptr(unsafe.Pointer(&hc)), 0)
	a.highContrast = ok != 0 && hc.flags&1 != 0
}
func (a *app) freeFonts() {
	a.tipPins.Unpin()
	for _, v := range a.fonts {
		releaseFont(v)
	}
	for _, v := range a.brush {
		nativeDeleteObject.Call(v)
	}
}
func (a *app) shade(c color) uintptr {
	if !a.highContrast {
		return c.win()
	}
	var index uintptr = 8 // COLOR_WINDOWTEXT
	switch c {
	case white, paper, tint, pale:
		index = 5
	case green, pine, deep, navy:
		index = 13
	case mint, dim:
		index = 14
	}
	v, _, _ := nativeUser32.NewProc("GetSysColor").Call(index)
	return v
}
func (a *app) solid(c color) uintptr {
	if a.brush[c] == 0 {
		v, _, _ := solid.Call(a.shade(c))
		a.brush[c] = v
	}
	return a.brush[c]
}
func (p painter) fill(x, y, w, h int, c color) {
	b := p.rect(bounds{x, y, w, h})
	fillRect.Call(p.dc, uintptr(unsafe.Pointer(&b)), p.solid(c))
}
func (p painter) shape(x, y, w, h, r int, fg, edge color) {
	b := p.rect(bounds{x, y, w, h})
	brush, _, _ := selectObj.Call(p.dc, p.solid(fg))
	pen, _, _ := createPen.Call(0, 1, p.shade(edge))
	old, _, _ := selectObj.Call(p.dc, pen)
	if r < 0 {
		ellipse.Call(p.dc, uintptr(b.Left), uintptr(b.Top), uintptr(b.Right), uintptr(b.Bottom))
	} else {
		d := uintptr(p.px(2 * r))
		roundRect.Call(p.dc, uintptr(b.Left), uintptr(b.Top), uintptr(b.Right), uintptr(b.Bottom), d, d)
	}
	selectObj.Call(p.dc, old)
	selectObj.Call(p.dc, brush)
	nativeDeleteObject.Call(pen)
}
func (p painter) circle(x, y, r int, c color) { p.shape(x-r, y-r, r*2, r*2, -1, c, c) }
func (p painter) stroke(c color, n int, coords ...int) {
	pen, _, _ := createPen.Call(0, uintptr(max(p.px(n), 1)), p.shade(c))
	old, _, _ := selectObj.Call(p.dc, pen)
	moveTo.Call(p.dc, uintptr(p.px(coords[0])), uintptr(p.px(coords[1])), 0)
	for i := 2; i+1 < len(coords); i += 2 {
		lineTo.Call(p.dc, uintptr(p.px(coords[i])), uintptr(p.px(coords[i+1])))
	}
	selectObj.Call(p.dc, old)
	nativeDeleteObject.Call(pen)
}
func (p painter) poly(c color, xy ...int) {
	pts := make([]point, len(xy)/2)
	for i := range pts {
		pts[i] = point{int32(p.px(xy[2*i])), int32(p.px(xy[2*i+1]))}
	}
	pen, _, _ := createPen.Call(0, 1, p.shade(c))
	old, _, _ := selectObj.Call(p.dc, pen)
	b, _, _ := selectObj.Call(p.dc, p.solid(c))
	polygon.Call(p.dc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	selectObj.Call(p.dc, old)
	selectObj.Call(p.dc, b)
	nativeDeleteObject.Call(pen)
}
func (p painter) label(b bounds, msg string, face int, c color, flags uintptr) {
	if msg == "" {
		return
	}
	s, err := windows.UTF16PtrFromString(msg)
	if err != nil {
		return
	}
	box := p.rect(b)
	old, _, _ := selectObj.Call(p.dc, p.fonts[face])
	setMode.Call(p.dc, 1)
	textColor.Call(p.dc, p.shade(c))
	drawText.Call(p.dc, uintptr(unsafe.Pointer(s)), ^uintptr(0), uintptr(unsafe.Pointer(&box)), flags|0x800)
	runtime.KeepAlive(s)
	selectObj.Call(p.dc, old)
}
func (p painter) say(x, y, w, h int, msg string, face int, c color) {
	p.label(bounds{x, y, w, h}, msg, face, c, 0x8024)
}
func (p painter) center(x, y, w, h int, msg string, face int, c color) {
	p.label(bounds{x, y, w, h}, msg, face, c, 0x8025)
}
func (p painter) wrap(x, y, w, h int, msg string, face int, c color) {
	p.label(bounds{x, y, w, h}, msg, face, c, 0x10|0x2000)
}
func (p painter) mark(x, y int) {
	p.shape(x, y, 36, 36, 10, mint, mint)
	p.poly(navy, x+7, y+10, x+28, y+10, x+18, y+19)
	p.poly(green, x+7, y+14, x+16, y+22, x+28, y+14, x+28, y+26, x+7, y+26)
}
func (p painter) icon(i, x, y int, fg, bg color) {
	switch i {
	case 0:
		p.poly(fg, x, y+7, x+12, y+1, x+24, y+7, x+12, y+13)
		p.stroke(fg, 2, x+4, y+12, x+4, y+17, x+12, y+21, x+20, y+17, x+20, y+12)
	case 1:
		p.shape(x+1, y+2, 22, 17, 5, bg, fg)
		p.stroke(fg, 2, x+5, y+18, x+5, y+22, x+10, y+18)
		for j := range 3 {
			p.circle(x+7+5*j, y+10, 1, fg)
		}
	case 2:
		p.stroke(fg, 1, x+4, y+2, x+14, y+2, x+21, y+9, x+21, y+22, x+4, y+22, x+4, y+2)
		p.stroke(fg, 1, x+14, y+2, x+14, y+9, x+21, y+9)
		p.stroke(fg, 1, x+8, y+13, x+17, y+13)
		p.stroke(fg, 1, x+8, y+17, x+15, y+17)
	case 3:
		p.shape(x+3, y+1, 18, 22, 4, bg, fg)
		p.stroke(fg, 1, x+8, y+2, x+8, y+22)
		p.stroke(fg, 2, x+12, y+7, x+18, y+7)
	case keys:
		p.circle(x+7, y+8, 6, fg)
		p.circle(x+7, y+8, 4, bg)
		p.stroke(fg, 2, x+11, y+12, x+21, y+22, x+23, y+20)
		p.stroke(fg, 2, x+17, y+18, x+20, y+15)
	case randomFiles:
		p.shape(x+2, y+2, 20, 20, 6, bg, fg)
		for _, pos := range [][2]int{{7, 7}, {17, 7}, {12, 12}, {7, 17}, {17, 17}} {
			p.circle(x+pos[0], y+pos[1], 2, fg)
		}
	case pictures:
		p.shape(x+1, y+3, 22, 18, 4, bg, fg)
		p.circle(x+8, y+8, 2, fg)
		p.stroke(fg, 1, x+2, y+18, x+8, y+13, x+11, y+16, x+17, y+10, x+22, y+16)
	}
}

func (a *app) button(l uintptr) {
	if l == 0 {
		return
	}
	var d drawInfo
	copyNative.Call(uintptr(unsafe.Pointer(&d)), l, unsafe.Sizeof(d))
	id := int(d.id)
	spec, ok := a.visible[id]
	if !ok || d.dc == 0 || a.controls[id] != d.control {
		return
	}
	p := painter{a, d.dc}
	w, h := spec.w, spec.h
	bg, fg, border, base := white, ink, line, white
	if spec.x < railW {
		base = navy
	} else if spec.y < 100 {
		base = paper
	}
	if spec.kind == navButton {
		bg, fg, border, base = navy, dim, navy, navy
		if id-navStart == a.page {
			bg, fg, border = deep, mint, deep
		}
	}
	if spec.kind == mainButton {
		bg, fg, border = green, white, green
	}
	if spec.kind == softButton {
		bg, fg, border = tint, green, tint
	}
	if spec.kind == flatButton {
		bg, fg, border, base = paper, green, paper, paper
	}
	if spec.kind == helpButton {
		bg, fg, border = tint, green, tint
		if spec.y < 100 {
			base = paper
		}
	}
	if spec.kind == chosenButton {
		bg, fg, border = tint, green, green
	}
	if d.state&1 != 0 {
		bg, border, fg = pine, pine, white
	}
	if d.state&4 != 0 {
		bg, border, fg = paper, line, hint
		if spec.kind == navButton {
			bg, border, fg = navy, navy, dim
		}
	}
	if a.highContrast {
		if spec.kind == mainButton || spec.kind == navButton && id-navStart == a.page || spec.kind == chosenButton || d.state&1 != 0 {
			bg, fg, border = green, mint, green
		} else {
			bg, fg, border = white, ink, ink
		}
	}
	fillRect.Call(p.dc, uintptr(unsafe.Pointer(&d.rect)), p.solid(base))
	radius := 8
	if spec.kind == helpButton {
		radius = -1
	}
	p.shape(0, 0, w-1, h-1, radius, bg, border)
	if spec.kind == navButton {
		p.icon(id-navStart, 12, (h-24)/2, fg, bg)
		p.say(49, 0, w-51, h, spec.label, boldFace, fg)
		if id-navStart == a.page {
			p.shape(0, 9, 3, h-18, 2, mint, mint)
		}
	} else {
		p.center(2, 0, w-4, h, spec.label, boldFace, fg)
	}
	if d.state&16 != 0 && d.state&0x200 == 0 {
		r := p.rect(bounds{4, 4, w - 8, h - 8})
		drawFocus.Call(p.dc, uintptr(unsafe.Pointer(&r)))
	}
}

func (a *app) render(dc uintptr) {
	if dc == 0 || a.brush == nil {
		return
	}
	w, h := uintptr(a.px(windowW)), uintptr(a.px(windowH))
	mem, _, _ := createDC.Call(dc)
	bmp, _, _ := createBitmap.Call(dc, w, h)
	if mem == 0 || bmp == 0 {
		if mem != 0 {
			deleteDC.Call(mem)
		}
		if bmp != 0 {
			nativeDeleteObject.Call(bmp)
		}
		a.draw(painter{a, dc})
		return
	}
	old, _, _ := selectObj.Call(mem, bmp)
	a.draw(painter{a, mem})
	blit.Call(dc, 0, 0, w, h, mem, 0, 0, 0x00CC0020)
	selectObj.Call(mem, old)
	nativeDeleteObject.Call(bmp)
	deleteDC.Call(mem)
}

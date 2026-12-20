//go:build windows && (amd64 || arm64)

// Command splitpad-desktop is the offline native Windows companion to Splitpad.
package main

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/localstate"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

const (
	workerTimer = 0x8001
	tab         = 0x10000
	navStart    = 100
	learn       = 0
	messages    = 1
	files       = 2
	books       = 3
	keys        = 4
	randomFiles = 5
	pictures    = 6
)
const (
	modeSend = iota + 120
	modeReceive
	bookOpen
	bookNew
	bookSwitch
	bookManage
	prevVol
	nextVol
	bookAdd
	bookLink
	bookStatus
	fingerprint
	copyFP
	chooseInput
	chooseOutput
	chooseBundle
	roleA
	roleB
	opt
	primary
	secondary
	reset
	copyResult
	erase
	back
	resume
	chooseParent
	toFiles
	toText
	asLin
	asXia
	useBook
	useKey
	chooseKey
	chooseImage
	chooseReview
	chooseAssessment
	algorithmClassic
	algorithmHybrid
	checkKey
	sizeSmall
	sizeMedium
	sizeLarge
	cancelJob
	addLayer
	toPicture
	toKeys
	lastBtn
)
const (
	homeEdit = iota + 200
	volumeEdit
	inputEdit
	outputEdit
	fpEdit
	messageBox
	resultBox
	nameEdit
	reportBox
	keyEdit
	imageEdit
	reviewEdit
	assessmentEdit
	sizeEdit
	lastEdit
)
const (
	plainButton = iota
	mainButton
	softButton
	flatButton
	navButton
	chosenButton
	helpButton
	field
	multiField
	resultField
)
const (
	overview = iota
	newBook
	binding
	appendBook
)

var names = []string{"新手练习", "文字收发", "文件收发", "我的密码本", "公私钥", "随机文件", "图片隐写"}
var people = []string{"小林", "小夏"}

type control struct {
	bounds
	kind  int
	label string
}
type outcome struct {
	confirm     string
	token       [32]byte
	msg, output string
	cost        uint64
	duplicate   bool
	lesson      *desktop.Tutorial
	ids         []uint32
	info        station.Inspection
	localFP     string
	role        string
	pending     bool
	err         error
}
type operation struct {
	label string
	work  func([32]byte) outcome
	apply func(outcome)
}
type app struct {
	window                                    hwnd
	registry                                  string
	boundRole                                 string
	pendingPair                               bool
	copied, dirty, cleanupFailed              bool
	dpi                                       int
	fonts                                     [faceCount]uintptr
	brush                                     map[color]uintptr
	highContrast                              bool
	controls                                  map[int]hwnd
	visible                                   map[int]control
	scene                                     []func(painter)
	page, bookPage, who                       int
	receive, stream, busy, refreshing, failed bool
	role                                      string
	profile                                   station.Profile
	ids                                       []uint32
	localFP                                   string
	lesson                                    *desktop.Tutorial
	daily                                     bookState
	players                                   [2]bookState
	publicMode, classic                       bool
	fileDone, practiceRead, innerBook         bool
	cancel                                    context.CancelFunc
	jobStopped                                bool
	tips                                      hwnd
	tipPins                                   runtime.Pinner
	pick                                      func(hwnd, pickSpec) (string, error)
	status, public                            string
	done                                      chan outcome
	op                                        operation
	confirm                                   func(hwnd, string) bool
	copy                                      func(hwnd, string) error
}

func build(registry string) (*app, error) {
	a := &app{registry: registry, controls: make(map[int]hwnd), done: make(chan outcome, 1), dpi: dpiScale(), copy: copyPublic, pick: nativePick,
		confirm: func(h hwnd, prompt string) bool { return dialog(h, "Splitpad · 请确认", prompt, 4|0x30|0x100) == 6 }}
	win, err := createWindow("Splitpad    /    双人离线加密工具箱", a.px(windowW), a.px(windowH), a.handle)
	if err != nil {
		return nil, err
	}
	a.window = win
	a.makePalette()
	setup := func(id int, class string, style uint32) {
		if err != nil {
			return
		}
		var h hwnd
		h, err = child(win, class, "", id, style, 1, 1, 10, 10)
		if err != nil {
			return
		}
		a.controls[id] = h
		send(h, 0x30, a.fonts[regularFace], 1)
		if class == "EDIT" {
			// Leave enough room for an over-limit paste to be rejected, not silently shortened.
			send(h, 0xc5, 2*desktop.MaxTokenChars, 0)
			send(h, 0xd3, 3, 4|(4<<16))
		}
	}
	for _, item := range menu {
		setup(navStart+item.page, "BUTTON", tab|11)
	} // native owner-drawn buttons
	for _, id := range []int{modeSend, modeReceive, bookOpen, bookNew, bookSwitch, bookManage, prevVol, nextVol, chooseParent, roleA, roleB} {
		setup(id, "BUTTON", tab|11)
	}
	for id := homeEdit; id < lastEdit; id++ {
		style := uint32(tab | 4 | 0x80)
		if id == messageBox || id == resultBox || id == reportBox {
			style = tab | 4 | 0x40 | 0x1000 | 0x200000
		}
		if id == resultBox || id == reportBox {
			style |= 0x800
		}
		setup(id, "EDIT", style)
	}
	for id := modeSend; id < lastBtn; id++ {
		if a.controls[id] == 0 {
			setup(id, "BUTTON", tab|11)
		}
	}
	for i := range hints {
		setup(helpStart+i, "BUTTON", tab|11)
	}
	if err == nil {
		err = a.initHelp()
	}
	if err != nil {
		destroy(win)
		a.freeFonts()
		runtime.UnlockOSThread()
		return nil, err
	}
	a.layout()
	return a, nil
}
func (a *app) value(id int) string { return text(a.controls[id]) }
func (a *app) put(id int, s string) {
	was := a.refreshing
	a.refreshing = true
	setText(a.controls[id], strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n"))
	send(a.controls[id], 0xcd, 0, 0) // EM_EMPTYUNDOBUFFER, discard prior drafts
	a.refreshing = was
}
func (a *app) focus(id int) {
	if _, ok := a.visible[id]; ok {
		setFocus.Call(uintptr(a.controls[id]))
	}
}
func (a *app) note(s string, isError bool) { a.status = s; a.failed = isError; a.repaint() }
func (a *app) layout() {
	a.refreshing = true
	defer func() { a.refreshing = false }()
	if a.tips != 0 {
		send(a.tips, 0x400+28, 0, 0)
	} // TTM_POP: dismiss help before reusing a page
	old := a.visible
	a.visible = map[int]control{}
	a.scene = nil
	a.rail()
	if a.cleanupFailed {
		a.header("练习已停止", "有临时文件未能清理。请先关闭可能占用它的程序，再重试。")
		a.btn(reset, 232, 134, 164, 42, "重试清理", mainButton)
	} else {
		switch a.page {
		case learn:
			a.lessonView()
		case messages:
			a.messageView()
		case files:
			a.fileView()
		case books:
			a.bookView()
		case keys:
			a.keysView()
		case randomFiles:
			a.randomView()
		case pictures:
			a.pictureView()
		}
	}
	for id := range old {
		if _, ok := a.visible[id]; !ok {
			show(a.controls[id], false)
		}
	}
	for id, c := range a.visible {
		h := a.controls[id]
		before, had := old[id]
		if !had || before.bounds != c.bounds {
			r := a.rect(c.bounds)
			moveWindow.Call(uintptr(h), uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0)
		}
		if c.kind < field && (!had || c.label != before.label) {
			setText(h, c.label)
		}
		if !had {
			show(h, true)
		}
		enable(h, !a.busy)
		invalidate.Call(uintptr(h), 0, 1)
	}
	// Lock the original send draft while an already-paid ciphertext is visible.
	readOnly := uintptr(0)
	if a.page == messages && !a.receive && a.public != "" {
		readOnly = 1
	}
	send(a.controls[messageBox], 0xcf, readOnly, 0) // EM_SETREADONLY
	lockKey := readOnly
	if a.page == messages && a.publicMode && lockKey != 0 {
		enable(a.controls[chooseKey], false)
	}
	send(a.controls[keyEdit], 0xcf, lockKey, 0)
	a.repaint()
}
func (a *app) clearPage() {
	send(a.controls[messageBox], 0xcf, 0, 0)
	a.copied = false
	a.dirty = false
	for id := homeEdit; id < lastEdit; id++ {
		a.put(id, "")
	}
	a.public = ""
	a.status = ""
	a.failed = false
	a.role = ""
	a.stream = false
	a.fileDone = false
	a.innerBook = false
	send(a.controls[keyEdit], 0xcf, 0, 0)
}
func (a *app) mayLeave() bool {
	if a.page >= keys && a.dirty && !a.fileDone {
		return a.confirm(a.window, "切换会清空本页尚未提交的选择。继续吗？")
	}
	if a.page == files && !a.fileDone && (a.value(inputEdit) != "" || a.value(outputEdit) != "") {
		return a.confirm(a.window, "切换后将清除本页选择的路径，不会删除文件。继续吗？")
	}
	if a.page == books && a.bookPage != overview && (a.dirty || a.value(inputEdit) != "" || a.value(fpEdit) != "" || a.value(homeEdit) != "" || a.bookPage == newBook && a.value(nameEdit) != "和朋友的密码本") {
		return a.confirm(a.window, "离开会清空还没提交的配对信息。继续吗？")
	}
	if a.page == messages && a.public != "" && a.copied {
		return true
	}
	if a.page == messages && a.receive && a.value(resultBox) != "" {
		return a.confirm(a.window, "离开后将清空本页密文和原文，确定继续吗？")
	}
	if a.page == messages && (a.value(messageBox) != "" || a.value(resultBox) != "") {
		if a.public != "" {
			if a.publicMode {
				return a.confirm(a.window, "还没有复制这条公钥密文。确定丢弃它吗？")
			}
			return a.confirm(a.window, "还没有复制这条密文。确定丢弃它吗？\n如果重新加密，将再次消耗密码本。")
		}
		return a.confirm(a.window, "离开会清空还未处理的文字。确定继续吗？")
	}
	return true
}
func (a *app) navigate(page int) bool {
	if page < 0 || page >= len(names) || a.busy || page == a.page {
		return false
	}
	if a.cleanupFailed || !a.mayLeave() {
		return false
	}
	a.clearPage()
	if page == books {
		a.publicMode = false
	}
	if page == books && a.profile.Home != "" {
		a.put(reportBox, "点击“刷新检查”查看当前剩余用量，或选择另一本密码本。")
	}
	a.page = page
	a.receive = false
	a.bookPage = overview
	if page == randomFiles {
		a.put(sizeEdit, "1048576")
	}
	if page == keys {
		a.classic = false
	}
	a.layout()
	if a.page == messages {
		a.focus(messageBox)
	}
	if a.page == files {
		a.focus(chooseInput)
	}
	if a.page == learn {
		a.focus(primary)
	}
	if a.page == books && a.profile.Home != "" {
		a.openBook(a.profile)
	}
	return true
}
func (a *app) start(op operation, token [32]byte) {
	if !pollWorker(a.window) {
		a.busy = false
		a.endJob()
		a.layout()
		a.note("没有启动操作。请重新打开窗口后再试。", true)
		return
	}
	a.busy = true
	a.op = op
	for id := range a.visible {
		enable(a.controls[id], id == cancelJob && a.cancel != nil)
	}
	a.note(op.label+"… 请勿修改文件或关闭程序。", false)
	go func() { a.done <- op.work(token) }()
}
func (a *app) finish(r outcome) {
	stopPolling(a.window)
	op := a.op
	a.op = operation{}
	// A preview can be waiting in the channel when Stop is clicked. Do not
	// ask to resume it. A write that already committed must still be reported.
	if a.jobStopped && r.confirm != "" {
		r.err = context.Canceled
	}
	if r.err == nil && r.confirm != "" {
		if a.confirm != nil && a.confirm(a.window, r.confirm) {
			a.start(op, r.token)
			return
		}
		a.busy = false
		a.endJob()
		a.layout()
		a.note("已取消，未提交写入。", false)
		return
	}
	a.busy = false
	a.endJob()
	if r.err != nil {
		a.fileDone = false
		a.innerBook = false
		if a.page == files || a.page >= keys || (a.page == books && a.bookPage == overview) {
			a.put(reportBox, "")
			a.public = ""
		}

		a.layout()
		a.note(friendly(r.err), true)
		return
	}
	a.status = ""
	a.failed = false
	op.apply(r)
	a.layout()
	if a.page == messages && a.public != "" {
		a.focus(copyResult)
	} else if a.page == learn || a.page == books && a.bookPage == binding {
		a.focus(primary)
	}
}
func (a *app) edited(id int) {
	if a.busy || a.refreshing {
		return
	}
	if _, ok := a.visible[id]; !ok {
		return
	}
	if a.page == books && a.bookPage != overview && id != reportBox {
		a.dirty = true
	}
	if a.page >= keys || a.page == files {
		a.dirty = true
		a.fileDone = false
		a.innerBook = false
		if a.value(reportBox) != "" {
			a.put(reportBox, "")
			a.layout()
		}
	}
	if (id == messageBox || id == keyEdit) && a.page == messages && a.receive && a.value(resultBox) != "" {
		a.put(resultBox, "")
		a.public = ""
		a.layout()
	}

	a.note("", false)
	if id == messageBox && a.page == messages && a.receive {
		pasted := strings.TrimSpace(a.value(id))
		if !a.publicMode && strings.HasPrefix(pasted, "SplitpadAge:") {
			a.note("这是公钥密文。请在上方选“公钥加密”，再选自己的私钥。已粘贴的内容会保留。", false)
		}
		if a.publicMode && strings.HasPrefix(pasted, "Splitpad:") {
			a.note("这是密码本密文。请在上方选“密码本”，打开与发件人配对的密码本。已粘贴的内容会保留。", false)
		}
	}
}
func (a *app) handle(h hwnd, msg uint32, w, l uintptr) (uintptr, bool) {
	switch msg {
	case 0x14: // WM_ERASEBKGND
		if a.brush != nil {
			return 1, true
		}
	case 0xf:
		var pi paintInfo
		dc, _, _ := beginPaint.Call(uintptr(h), uintptr(unsafe.Pointer(&pi)))
		a.render(dc)
		endPaint.Call(uintptr(h), uintptr(unsafe.Pointer(&pi)))
		return 0, true
	case 0x318: // WM_PRINTCLIENT
		a.render(w)
		return 0, true
	case 0x317: // WM_PRINT: supply the same background when the window is hidden
		if l&4 != 0 {
			a.render(w)
			if l&16 != 0 {
				nativeDefWindowProc.Call(uintptr(h), uintptr(msg), w, l&^uintptr(8|2|4))
			}
			return 0, true
		}
	case 0x2b:
		a.button(l)
		return 1, true
	case 0x133, 0x138:
		if a.brush != nil {
			textColor.Call(w, a.shade(ink))
			bgColor.Call(w, a.shade(white))
			return a.solid(white), true
		}
	case 0x10: // WM_CLOSE
		if a.busy {
			return 0, true
		}
		if !a.mayLeave() {
			return 0, true
		}
		if a.lesson != nil && !a.stopLesson() {
			return 0, true
		}
	case 2:
		if a.lesson != nil && !a.busy {
			_ = a.lesson.Close()
		}
	case 0x113:
		if w != workerTimer || !a.busy {
			return 0, false
		}
		select {
		case r := <-a.done:
			a.finish(r)
		default:
		}
		return 0, true
	case 0x111:
		id := int(w & 0xffff)
		if l == 0 || hwnd(l) != a.controls[id] {
			return 0, false
		}
		if w>>16 == 0x501 && id >= homeEdit && id < lastEdit {
			a.note("内容太长。请缩短文字或改用文件收发。", true)
			return 0, true
		}
		if w>>16 == 0x300 {
			a.edited(id)
			return 0, true
		}
		if (w>>16 == 0x100 || w>>16 == 0x200) && !a.refreshing {
			a.repaint()
		}
		if w>>16 == 0 && id == cancelJob && a.busy && a.cancel != nil {
			a.jobStopped = true
			a.cancel()
			a.note("正在停止生成，请等待清理临时文件…", false)
			return 0, true
		}
		if w>>16 == 0 && !a.busy && !a.refreshing {
			if c, ok := a.visible[id]; ok && c.kind < field {
				a.click(id)
				return 0, true
			}
		}
	}
	return 0, false
}
func (a *app) click(id int) {
	if id >= helpStart && id < helpStart+len(hints) {
		dialog(a.window, "Splitpad · 使用说明", hints[id-helpStart], 0x40)
		return
	}
	if id >= navStart && id < navStart+len(names) {
		a.navigate(id - navStart)
		return
	}
	switch id {
	case asLin, asXia:
		a.changeActor(id - asLin)
	case reset:
		a.stopLesson()
	case useBook, useKey:
		if a.publicMode == (id == useKey) {
			return
		}
		// Changing how an unsent draft will be encrypted need not discard it.
		if a.page == messages && a.value(resultBox) == "" {
			a.put(keyEdit, "")
			a.note("", false)
		} else {
			if !a.mayLeave() {
				return
			}
			a.clearPage()
		}
		a.publicMode = id == useKey
		a.layout()
	case chooseKey, chooseImage, chooseReview, chooseAssessment:
		a.choose(id)
	case toKeys:
		a.navigate(keys)
	case addLayer, toPicture:
		a.nextLayer(id)
	case bookOpen, bookSwitch:
		a.chooseBook()
	case bookNew:
		a.goSetup(false)
	case bookManage:
		a.navigate(books)
	case toFiles, toText:
		a.publicMode = a.page == keys
		if id == toFiles {
			a.navigate(files)
		} else {
			a.navigate(messages)
		}
	case copyResult, copyFP:
		if a.public == "" || a.copy(a.window, a.public) != nil {
			a.note("复制失败。请选中完整密文或指纹，按 Ctrl+C 手动复制。", true)
			return
		}
		a.copied = true
		a.note("已复制。发送时只把密文交给对方，切勿转发密码本。", false)
		if a.lesson != nil {
			a.note("密文已复制。请从左下角切换角色，在“文字收发”选择“我已收到”，再粘贴密文。", false)
		}
		if id == copyFP {
			note := "已复制本方指纹，请让对方当面核对。"
			if a.lesson != nil {
				note = "已复制" + people[a.who] + "的指纹。切换到" + people[1-a.who] + "后，在对方指纹栏按 Ctrl+V 粘贴。"
				if a.bookPage == binding && a.value(fpEdit) != "" {
					note = "已复制本方指纹。请先核对并完成本方配对，再切换到另一方。"
				}
			}
			a.note(note, false)
		}
	default:
		switch a.page {
		case learn:
			a.lessonClick(id)
		case messages:
			a.messageClick(id)
		case files:
			a.fileClick(id)
		case books:
			a.bookClick(id)
		case keys, pictures, randomFiles:
			a.toolClick(id)
		}
	}
}
func (a *app) displayName() string {
	if a.profile.Home == "" {
		return "尚未选择"
	}
	return filepath.Base(a.profile.Home)
}
func countLabel(s string) string {
	n, err := desktop.TextCost(s)
	if err != nil {
		if len(s) > desktop.MaxTextBytes {
			return "超过 64 KiB，请改用文件收发"
		}
		if s == "" {
			return "最多 64 KiB · 支持中文和换行"
		}
		return fmt.Sprintf("%d 字节 / 65,536 字节", len(s))
	}
	return fmt.Sprintf("%d 字  ·  预计消耗 %d 字节", utf8.RuneCountInString(strings.ReplaceAll(s, "\r\n", "\n")), n)
}
func main() {
	root, err := localstate.Registry()
	if err == nil {
		var a *app
		a, err = build(root)
		if err == nil {
			defer a.freeFonts()
			err = showAndRun(a.window)
		}
	}
	if err != nil {
		dialog(0, "Splitpad", "无法启动，请检查本机账户目录和窗口环境。", 0x10)
	}
}

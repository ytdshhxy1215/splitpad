//go:build windows && (amd64 || arm64)

// Command splitpad-desktop is a local native companion to the Splitpad CLI.
package main

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/localstate"
)

const (
	workerTimer  = 0x8001
	tab          = 0x00010000
	editStyle    = tab | 0x0080 | 0x0004
	navStart     = 100
	homeEdit     = 110
	volumeEdit   = 111
	chooseHome   = 112
	inputEdit    = 113
	chooseInput  = 114
	outputEdit   = 115
	chooseOutput = 116
	opt          = 117
	roleA        = 118
	roleB        = 119
	chooseBundle = 120
	fpEdit       = 121
	primary      = 130
	secondary    = 131
	reportBox    = 132
	siteLabel    = 150
	sourceLabel  = 151
	sourceHint   = 152
	targetLabel  = 153
	detail       = 154
	targetHint   = 155
	fpLabel      = 156
	statusLine   = 157
)

type page struct {
	name, info, input            string
	first, action, second, other string
}

var modes = []page{
	{"文件加密", "选择原文件和新的密文路径。文件超过 8 MiB 时自动改用 SP02。", "原始文件", "生成密文", "seal", "预览消耗", "plan"},
	{"文件解密", "只核验不会写入明文或接收记录。解密保存会先检查完整性与接收历史。", "密文信封", "解密保存", "open", "只核验", "verify"},
	{"站点检查", "查看卷号，或检查所选卷。这里只读本地数据，不能修复账本或验证物理熵。", "", "检查当前卷", "check", "列出分卷", "volumes"},
	{"新建站点 / 卷", "卷 0 请填尚不存在的目录；追加卷请选已配对站点。禁止复用或重组旧材料。", "新卷材料", "初始化", "init", "", ""},
	{"绑定对方", "核对角色后，选择对方的机密交换件。另从对方屏幕核对公钥指纹。", "对方交换件", "核对并绑定", "link", "本方指纹", "fingerprint"},
}

type completion struct {
	req    desktop.Request
	result desktop.Result
	err    error
}
type app struct {
	window   hwnd
	registry string
	controls map[int]hwnd
	fonts    [3]uintptr
	current  int
	busy     bool
	done     chan completion
	confirm  func(hwnd, string) bool
}

func build(registry string) (*app, error) {
	a := &app{registry: registry, controls: map[int]hwnd{}, done: make(chan completion, 1), confirm: func(parent hwnd, prompt string) bool {
		// MB_YESNO | MB_ICONWARNING | MB_DEFBUTTON2. Only explicit Yes writes.
		return dialog(parent, "Splitpad · 确认本次操作", prompt, 4|0x30|0x100) == 6
	}}
	dpi := dpiScale()
	px := func(n int) int { return (n*dpi + 48) / 96 }
	win, err := createWindow("Splitpad   ·   离线文件工具箱", px(820), px(578), a.handle)
	if err != nil {
		return nil, err
	}
	a.window = win
	a.fonts = [3]uintptr{font(px(15), false), font(px(25), true), font(px(14), true)}
	add := func(id int, class, caption string, style uint32, x, y, w, h, face int) {
		if err != nil {
			return
		}
		var item hwnd
		item, err = child(win, class, caption, id, style, px(x), px(y), px(w), px(h))
		if err != nil {
			return
		}
		a.controls[id] = item
		send(item, 0x30, a.fonts[face], 1) // WM_SETFONT
		if class == "EDIT" {
			send(item, 0xd3, 3, 6|(6<<16))
		} // EM_SETMARGINS
	}
	add(201, "STATIC", "Splitpad", 0, 26, 16, 156, 39, 1)
	add(202, "STATIC", "双人离线文件工具箱     /     实验版 · 请勿用于敏感通信", 0, 183, 27, 595, 26, 0)
	for i, m := range modes {
		add(navStart+i, "BUTTON", m.name, tab|0x1000|2, 26+i*154, 66, 150, 36, 2)
	}
	add(detail, "STATIC", "", 0, 28, 115, 762, 28, 0)
	add(siteLabel, "STATIC", "站点目录", 0, 28, 158, 97, 25, 2)
	add(homeEdit, "EDIT", "", editStyle, 130, 151, 411, 33, 0)
	add(chooseHome, "BUTTON", "选择目录", tab, 550, 150, 96, 35, 0)
	add(205, "STATIC", "卷号", 0, 664, 158, 48, 25, 2)
	add(volumeEdit, "EDIT", "0", editStyle|0x2000, 709, 151, 83, 33, 0)
	send(a.controls[volumeEdit], 0xc5, 10, 0)
	add(sourceLabel, "STATIC", "", 0, 28, 212, 100, 24, 2)
	add(inputEdit, "EDIT", "", editStyle, 130, 205, 526, 33, 0)
	add(chooseInput, "BUTTON", "选择文件", tab, 666, 204, 126, 35, 0)
	add(targetLabel, "STATIC", "输出路径", 0, 28, 266, 98, 24, 2)
	add(outputEdit, "EDIT", "", editStyle, 130, 259, 526, 33, 0)
	add(chooseOutput, "BUTTON", "另存为…", tab, 666, 258, 126, 35, 0)
	add(opt, "BUTTON", "小文件也用 SP02  流式格式", tab|3, 130, 304, 320, 30, 0)
	add(sourceHint, "STATIC", "不更改任何记录。状态正常不代表熵质量已经通过认证。", 0, 130, 214, 615, 29, 0)
	add(targetHint, "STATIC", "请确认原始卷和交换件仅通过可信的保密渠道传递。", 0, 130, 308, 655, 28, 0)
	add(roleA, "BUTTON", "角色 A", tab|0x20000|9, 130, 262, 110, 31, 0)
	add(roleB, "BUTTON", "角色 B", tab|9, 244, 262, 110, 31, 0)
	add(chooseBundle, "BUTTON", "选择生成包目录…", tab, 373, 258, 188, 35, 0)
	add(fpLabel, "STATIC", "对方指纹", 0, 28, 266, 98, 24, 2)
	add(fpEdit, "EDIT", "", editStyle, 130, 259, 662, 33, 0)
	add(statusLine, "STATIC", "操作结果   /   当前窗口", 0, 28, 374, 339, 27, 2)
	add(secondary, "BUTTON", "", tab, 497, 356, 139, 41, 0)
	add(primary, "BUTTON", "", tab|1, 648, 356, 144, 41, 2)
	add(reportBox, "EDIT", "", tab|0x0004|0x0040|0x0800|0x00200000, 26, 409, 766, 120, 0)
	add(203, "STATIC", "本地处理    ·    不上传文件    ·    不自动覆盖    ·    不提供前向保密", 0, 28, 543, 757, 26, 0)
	if err != nil {
		destroy(win)
		runtime.UnlockOSThread()
		a.freeFonts()
		return nil, err
	}
	a.selectMode(0)
	return a, nil
}

func (a *app) freeFonts() {
	for _, f := range a.fonts {
		releaseFont(f)
	}
}
func (a *app) report(s string) { setText(a.controls[reportBox], strings.ReplaceAll(s, "\n", "\r\n")) }
func (a *app) selectMode(i int) {
	if i < 0 || i >= len(modes) || a.busy {
		return
	}
	a.current = i
	m := modes[i]
	for j := range modes {
		var checked uintptr
		if i == j {
			checked = 1
		}
		send(a.controls[navStart+j], 0xf1, checked, 0)
	}
	for _, id := range []int{inputEdit, outputEdit, fpEdit} {
		setText(a.controls[id], "")
	}
	for _, id := range []int{opt, roleA, roleB} {
		send(a.controls[id], 0xf1, 0, 0)
	}
	setText(a.controls[detail], m.info)
	setText(a.controls[sourceLabel], m.input)
	setText(a.controls[primary], m.first)
	setText(a.controls[secondary], m.second)
	show(a.controls[secondary], m.second != "")
	for _, id := range []int{sourceLabel, inputEdit, chooseInput} {
		show(a.controls[id], m.input != "")
	}
	for _, id := range []int{targetLabel, outputEdit, chooseOutput} {
		show(a.controls[id], i <= 1)
	}
	for _, id := range []int{roleA, roleB, chooseBundle} {
		show(a.controls[id], i == 3)
	}
	for _, id := range []int{fpLabel, fpEdit} {
		show(a.controls[id], i == 4)
	}
	show(a.controls[opt], i == 0)
	show(a.controls[sourceHint], i == 2)
	show(a.controls[targetHint], i == 3 || i == 4)
	h := "选择目录"
	if i == 3 {
		h = "选定路径"
	}
	setText(a.controls[chooseHome], h)
	hint := []string{
		"首次使用：新建站点 / 卷 → 线下交换 → 绑定对方。\n预览不消耗材料。确认加密后将永久消费相应区间。",
		"选择对方发给你的 .spmsg 文件，不要选择原始密码本或 .spkey。\n“只核验”不判断重放。需要正式接收时，请选择新文件路径并解密保存。",
		"列出分卷后，在上方填入想检查的本地卷号。\n整套历史快照同时恢复无法被本机识别。不要删除账本或重置游标。",
		"新建主卷：卷号填 0，选定一个新目录名，再选择新材料和角色。\n追加新卷：先填新的卷号，再选已有站点。每个方向只能有一个发送端。",
		"只接受面对面核验过的对方指纹。对方的交换件含秘密，不能公开。\n请选择与初始化相同的站点目录及卷号。",
	}
	a.report(hint[i])
}

func (a *app) request(action string) desktop.Request {
	value := func(id int) string { return text(a.controls[id]) }
	checked := func(id int) bool { return send(a.controls[id], 0xf0, 0, 0) == 1 }
	r := desktop.Request{Action: action, Home: value(homeEdit), Volume: value(volumeEdit), Input: value(inputEdit), Output: value(outputEdit), PeerFingerprint: strings.TrimSpace(value(fpEdit)), Stream: checked(opt)}
	if checked(roleA) {
		r.Role = "A"
	} else if checked(roleB) {
		r.Role = "B"
	}
	return r
}
func (a *app) block(b bool) {
	a.busy = b
	for id, h := range a.controls {
		if id != reportBox {
			enable(h, !b)
		}
	}
}
func (a *app) start(req desktop.Request, token [32]byte) {
	if !pollWorker(a.window) {
		a.block(false)
		a.report("无法启动状态通知，本次操作未执行。请关闭窗口重试。")
		return
	}
	a.block(true)
	a.report("正在本地核验，请稍候。大卷可能需要完整读取，请不要修改输入文件或关闭程序。")
	go func() {
		r, err := desktop.Run(a.registry, req, token)
		a.done <- completion{req, r, err}
	}()
}
func (a *app) finish(c completion) {
	stopPolling(a.window)
	if c.err != nil {
		a.block(false)
		a.report("未完成   /   " + c.err.Error())
		return
	}
	if c.result.Confirm != "" {
		if a.confirm != nil && a.confirm(a.window, c.result.Confirm) {
			a.start(c.req, c.result.Token)
			return
		}
		a.block(false)
		a.report("操作已取消，未提交写入。")
		return
	}
	a.block(false)
	a.report(c.result.Text)
}
func (a *app) choose(id int) {
	var path string
	var err error
	dest := inputEdit
	switch id {
	case chooseHome:
		dest = homeEdit
		if a.current == 3 && text(a.controls[volumeEdit]) == "0" {
			path, err = chooseFile(a.window, "指定新站点目录名（只选择，不会建立文件）", true)
		} else {
			path, err = chooseFolder(a.window, "选择已有站点目录")
		}
	case chooseBundle:
		path, err = chooseFolder(a.window, "选择包含履历及完整材料的生成包目录")
	case chooseOutput:
		dest = outputEdit
		path, err = chooseFile(a.window, "选择尚不存在的新文件", true)
	case chooseInput:
		path, err = chooseFile(a.window, "选择"+modes[a.current].input, false)
	}
	if err != nil {
		a.report("选择失败：" + err.Error())
		return
	}
	if path != "" {
		setText(a.controls[dest], path)
	}
}
func (a *app) handle(_ hwnd, msg uint32, w, l uintptr) (uintptr, bool) {
	switch msg {
	case 0x138: // WM_CTLCOLORSTATIC: system brush, no application-owned GDI handle.
		if h := hwnd(l); h != 0 && (h == a.controls[201] || h == a.controls[statusLine]) {
			return accentLabel(w), true
		}
	case 0x10: // WM_CLOSE
		if a.busy {
			return 0, true
		}
	case 0x113: // WM_TIMER
		if w != workerTimer || !a.busy {
			return 0, false
		}
		select {
		case result := <-a.done:
			a.finish(result)
		default:
		}
		return 0, true
	case 0x111: // WM_COMMAND, BN_CLICKED
		id := int(w & 0xffff)
		if a.busy || l == 0 || w>>16 != 0 || hwnd(l) != a.controls[id] {
			return 0, false
		}
		switch {
		case id >= navStart && id < navStart+len(modes):
			a.selectMode(id - navStart)
		case id == primary || id == secondary:
			cmd := modes[a.current].action
			if id == secondary {
				cmd = modes[a.current].other
			}
			if cmd != "" {
				a.start(a.request(cmd), [32]byte{})
			}
		case id == chooseHome || id == chooseOutput || id == chooseInput || id == chooseBundle:
			a.choose(id)
		default:
			return 0, false
		}
		return 0, true
	}
	return 0, false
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
		dialog(0, "Splitpad", fmt.Sprintf("无法启动：%v", err), 0x10)
	}
}

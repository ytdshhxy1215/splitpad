//go:build windows && (amd64 || arm64)

package main

import (
	"path/filepath"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func (p painter) avatar(x, y, i int) {
	bg, shirt, skin, hair := color(0xd7eee8), color(0x137864), color(0xf6c8a0), navy
	if i == 1 {
		bg, shirt, skin, hair = 0xfbe7cf, 0xd57a44, 0xf8d2af, 0x603d36
	}
	p.circle(x, y, 44, bg)
	if i == 1 {
		p.shape(x-23, y-29, 46, 57, 20, hair, hair)
		p.circle(x+15, y-25, 11, hair)
	}
	p.shape(x-28, y+15, 56, 23, 11, shirt, shirt)
	p.shape(x-8, y+5, 16, 18, 7, skin, skin)
	p.circle(x, y-6, 21, skin)
	p.circle(x-20, y-5, 4, skin)
	p.circle(x+20, y-5, 4, skin)
	p.circle(x-7, y-7, 2, hair)
	p.circle(x+7, y-7, 2, hair)
	p.stroke(hair, 1, x-4, y+2, x, y+4, x+4, y+2)
	if i == 0 {
		p.shape(x-22, y-30, 44, 17, 8, hair, hair)
		p.poly(hair, x-19, y-19, x-22, y-6, x-10, y-17, x+3, y-13, x+1, y-19, x+21, y-9, x+17, y-24)
		p.stroke(white, 2, x-8, y+23, x, y+28, x+8, y+23)
	} else {
		p.poly(hair, x-21, y-10, x-21, y-24, x-10, y-30, x+11, y-28, x+21, y-17, x+22, y-6, x-5, y-22)
		p.circle(x-20, y-1, 2, gold)
		p.circle(x+20, y-1, 2, gold)
	}
}
func (p painter) bookArt(x, y int, paired bool) {
	for i := 0; i < 2; i++ {
		off := x - 132
		if i == 1 {
			off = x + 51
		}
		for j := range 6 {
			p.circle(off+14*j, y, 2, 0x82bfae)
		}
	}
	p.shape(x-35, y-30, 70, 64, 8, 0x94d7be, 0x94d7be)
	p.shape(x-31, y-31, 62, 61, 6, white, green)
	p.shape(x-35, y-35, 66, 59, 7, green, green)
	p.fill(x-24, y-34, 2, 57, 0x76c3aa)
	p.circle(x+2, y-10, 8, mint)
	p.fill(x, y-5, 4, 10, mint)
	p.poly(gold, x+13, y+13, x+22, y+13, x+22, y+38, x+18, y+34, x+13, y+38)
	if paired {
		p.circle(x+28, y-25, 13, navy)
		p.stroke(mint, 2, x+22, y-25, x+27, y-20, x+35, y-29)
	}
}

// The tutorial has no special pairing, send or receive operations. Only the
// selected directories, account state, and the short cues change with the actor.
type bookState struct {
	registry, boundRole, localFP string
	profile                      station.Profile
	ids                          []uint32
	pending                      bool
}

func (a *app) state() bookState {
	return bookState{a.registry, a.boundRole, a.localFP, a.profile, a.ids, a.pendingPair}
}
func (a *app) restore(s bookState) {
	a.clearPage()
	a.registry, a.profile, a.ids, a.localFP, a.boundRole, a.pendingPair = s.registry, s.profile, s.ids, s.localFP, s.boundRole, s.pending
	a.receive, a.publicMode = false, false
	a.page, a.bookPage = books, overview
	if s.pending {
		a.showPairing()
	} else if s.profile.Home != "" {
		a.put(reportBox, "已配对。点“刷新检查”查看余额，或直接去写消息。")
	}
	a.layout()
}
func (a *app) changeActor(who int) {
	if a.lesson == nil || a.who == who || a.cleanupFailed || !a.mayLeave() {
		return
	}
	a.players[a.who] = a.state()
	a.who = who
	a.restore(a.players[who])
	if a.profile.Home != "" && !a.pendingPair {
		a.note("已切换到"+people[who]+"。有密文要打开？点“文字收发” → “我已收到”，再按 Ctrl+V 粘贴。", false)
	}
}
func (a *app) stopLesson() bool {
	if a.lesson == nil {
		return true
	}
	if !a.cleanupFailed && !a.confirm(a.window, "退出练习并清理临时文件？\n练习区里两人的身份、密码本、生成的文件和收发记录都会删除。日常数据不受影响。系统剪贴板不会随之清空。") {
		return false
	}
	if err := a.lesson.Close(); err != nil {
		a.cleanupFailed = true
		a.clearPage()
		a.layout()
		a.note("未能清理练习目录。请关闭占用文件的程序并重试。", true)
		return false
	}
	a.lesson = nil
	a.cleanupFailed = false
	a.players = [2]bookState{}
	a.who = 0
	a.practiceRead = false
	a.restore(a.daily)
	a.daily = bookState{}
	a.note("已退出练习，回到日常密码本。", false)
	return true
}
func (a *app) lessonView() {
	title := "在一台电脑上，练习两人收发"
	sub := "你将轮流扮演小林和小夏，使用和日常收发相同的按钮、文件选择器和确认步骤。"
	button := "开始练习"
	if a.lesson != nil {
		title = "练习指南"
		sub = "左下角可以切换身份。练习区内的文件会在退出时清理。"
		button = "回到我的密码本"
	}
	a.header(title, sub)
	if a.lesson == nil {
		a.help(hintLesson, 598, 34)
	} else {
		a.help(hintLesson, 354, 34)
	}
	a.onPaint(func(p painter) {
		p.card(116, 498)
		p.shape(255, 137, 690, 139, 15, pale, pale)
		p.avatar(394, 194, 0)
		p.avatar(806, 194, 1)
		p.bookArt(600, 197, a.practiceRead)
		p.center(316, 240, 156, 26, "小林  /  A", boldFace, ink)
		p.center(728, 240, 156, 26, "小夏  /  B", boldFace, ink)
		for i, row := range [][2]string{{"各建一本", "分别取名、选择保存位置和同一份练习材料。小林选 A，小夏选 B。"}, {"当面配对", "分别选择对方的配对文件，核对并粘贴对方的指纹。"}, {"亲手收发", "一方输入文字、加密、复制。切换角色后，另一方粘贴密文并解密。"}} {
			y := 298 + i*68
			p.badge(260, y, 39, []string{"01", "02", "03"}[i])
			p.say(314, y, 110, 28, row[0], boldFace, ink)
			p.say(426, y, 512, 28, row[1], captionFace, muted)
			if i != 2 {
				p.fill(260, y+47, 679, 1, line)
			}
		}
		p.fill(260, 498, 679, 1, line)
		p.say(260, 514, 451, 26, "仅在本机练习，退出后清理临时文件。", boldFace, ink)
		p.say(260, 545, 462, 24, "合成材料仅供练习使用。请勿放入任何真实密钥或资料。", captionFace, muted)
	})
	a.btn(primary, 755, 526, 187, 45, button, mainButton)
}
func (a *app) lessonClick(id int) {
	if id != primary {
		return
	}
	if a.lesson != nil {
		a.navigate(books)
		return
	}
	a.start(operation{"正在准备隔离的练习文件夹", func(_ [32]byte) outcome {
		l, err := desktop.NewTutorial()
		return outcome{lesson: l, err: err}
	}, func(o outcome) {
		a.daily = a.state()
		a.lesson = o.lesson
		a.who = 0
		for i := range a.players {
			a.players[i] = bookState{registry: a.lesson.Registry(i)}
		}
		a.restore(a.players[0])
		a.note("练习已开始。请点“新建配对”，亲手建立小林的密码本。", false)
	}}, [32]byte{})
}
func (a *app) practiceHint() string {
	if a.lesson == nil || a.cleanupFailed {
		return ""
	}
	me, other := people[a.who], people[1-a.who]
	peer := a.players[1-a.who]
	prefix := "练习 · " + me + "    "
	switch a.page {
	case books:
		if a.bookPage == newBook {
			return prefix + "取名，选择当前文件夹，再选“原始文件”里的 " + filepath.Base(a.lesson.Material()) + "。选 " + []string{"A", "B"}[a.who] + "。"
		}
		if a.bookPage == binding {
			if peer.profile.Home == "" {
				return prefix + "先复制我的指纹，再从左下角切换到" + other + "，为对方新建配对。"
			}
			if peer.pending {
				return prefix + "选对方的 exchange.spkey，粘贴对方指纹，再复制我的指纹，最后确认。"
			}
			return prefix + "选择" + other + "的 exchange.spkey，粘贴对方指纹，核对并完成配对。"
		}
		if a.profile.Home == "" {
			return prefix + "点“新建配对”，建立自己的密码本。材料已放在共享区。"
		}
		if a.pendingPair {
			return prefix + "点“继续配对”，核对对方的配对文件与指纹。"
		}
		if peer.pending {
			return prefix + "从左下角切到" + other + "，为对方完成配对。需要时点“本方指纹”再复制。"
		}
		if peer.profile.Home != "" {
			return prefix + "两人都已配对。点“去写消息”输入文字，也可以选择“我已收到”粘贴密文。"
		}
	case messages:
		if a.publicMode {
			break
		}
		if a.receive && a.value(resultBox) != "" {
			return prefix + "收发成功。你可以切回“我要发送”回复，也可以退出练习。"
		}
		if a.receive {
			return prefix + "粘贴刚复制的整行密文，再点“解密并显示”。"
		}
		if a.public != "" {
			return prefix + "复制密文，切到" + other + "，打开“文字收发”，点“我已收到”并粘贴。"
		}
		return prefix + "输入一句话并加密，或选“我已收到”粘贴对方的密文。"
	}
	return ""
}

// Both the preview and the eventual write must run in the selected workspace.
func (a *app) checkPractice(home string, paths ...string) error {
	if a.lesson == nil {
		return nil
	}
	return a.lesson.Check(a.who, home, paths...)
}

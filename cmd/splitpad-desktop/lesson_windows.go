//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"strings"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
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
func (a *app) lessonView() {
	if a.cleanupFailed {
		a.header("请重试清理", "练习已停止，但临时文件未能清理。关闭占用这些文件的程序后再试。")
		a.btn(reset, 245, 145, 150, 43, "重试清理", mainButton)
		return
	}
	title := "第一次用 Splitpad？"
	if a.step > intro {
		title = "练习一次双人收发"
	}
	if a.step == complete {
		title = "练习完成"
	}
	a.header(title, "在这台电脑上扮演两个人，亲手发出并读回一条消息。无需准备任何文件。")
	a.onPaint(func(p painter) {
		p.badge(835, 32, 131, "仅本机练习")
		p.card(116, 67)
		for i, name := range []string{"建密码本", "配对", "写消息", "传密文", "解密"} {
			x := 256 + i*144
			bg, fg, number := paper, muted, muted
			switch {
			case i < a.step:
				bg, fg, number = tint, green, green
			case i == a.step:
				bg, fg, number = green, green, white
			}
			p.circle(x+14, 149, 14, bg)
			if i < a.step {
				p.stroke(green, 2, x+8, 149, x+12, 153, x+20, 144)
			} else {
				p.center(x+1, 134, 26, 29, fmt.Sprint(i+1), miniFace, number)
			}
			p.say(x+37, 133, 76, 32, name, boldFace, fg)
			if i != 4 {
				p.fill(x+111, 149, 23, 1, line)
			}
		}
		p.card(198, 416)
	})
	sender, recipient := people[a.from], people[1-a.from]
	switch a.step {
	case intro, exchange:
		paired := a.step == exchange
		title, desc, button := "先给小林和小夏建一本密码本", "密码本是一份两人共享的秘密。小林用前半本发消息，小夏用后半本。", "创建练习密码本  →"
		if paired {
			title, desc, button = "同一本密码本，两人各有一份", "平时要当面交换配对文件，核对双方身份。这次点击下方按钮，让两人自动配对。", "模拟当面配对  →"
		}
		a.onPaint(func(p painter) {
			p.shape(262, 223, 676, 165, 12, pale, pale)
			for i, x := range []int{417, 783} {
				p.avatar(x, 289, i)
				p.center(x-70, 337, 140, 32, people[i]+[]string{" · 发送人", " · 收件人"}[i], boldFace, ink)
			}
			p.bookArt(600, 290, paired)
			caption := "共用一本"
			if paired {
				caption = "每人一份副本"
			}
			p.center(507, 338, 186, 30, caption, captionFace, green)
			p.center(257, 406, 686, 38, title, sectionFace, ink)
			p.center(245, 452, 710, 29, desc, regularFace, muted)
			if !paired {
				p.center(243, 560, 714, 25, "约 1 分钟 · 使用临时练习材料，请不要输入真实秘密。", captionFace, hint)
			} else {
				p.center(243, 560, 714, 25, "配对文件里有秘密，不能像普通消息一样转发。", captionFace, hint)
			}
		})
		a.btn(primary, 481, 495, 238, 48, button, mainButton)
	case compose, handoff, readCipher, complete:
		heading := "你是" + sender + "，给" + recipient + "写一句话"
		caption := "可以改写下面的示例。点击加密后，看看原文会变成什么。"
		action := "加密这条消息  →"
		if a.step == handoff {
			heading = "这就是要交给" + recipient + "的密文"
			caption = "实际发送时，只把下方这一整段交给对方。这次切换角色就会自动传递。"
			action = "切换到" + recipient + "  →"
		}
		if a.step == readCipher {
			heading = "现在你是" + recipient + "，收到了密文"
			caption = "密文已经替你填好。点击解密，使用自己的那份密码本查看原文。"
			action = "解密并查看原文  →"
		}
		if a.step == complete {
			heading = "成功！" + recipient + "读到了" + sender + "的消息"
			caption = "下方是核验通过的原文。你可以换个方向回复一次，或结束练习。"
			action = "以" + recipient + "的身份回复"
		}
		a.onPaint(func(p painter) {
			p.say(258, 222, 675, 37, heading, sectionFace, ink)
			p.say(258, 266, 681, 27, caption, regularFace, muted)
			note := "只输入练习内容，别填真实秘密。"
			switch a.step {
			case compose:
				note = countLabel(a.value(messageBox)) + "    ·    只消耗练习密码本"
			case handoff:
				note = fmt.Sprintf("已消耗 %d 字节。转发同一段密文无需再加密。", a.spent)
			case readCipher:
				note = "可以试着改动密文，再用“恢复密文”找回原来的内容。"
			case complete:
				note = "你已经完成建本、配对、加密、传递和解密。"
			}
			p.say(258, 484, 680, 30, note, captionFace, green)
		})
		if a.step == compose || a.step == readCipher {
			a.box(messageBox, 256, 310, 687, 161, multiField)
		} else {
			a.box(resultBox, 256, 310, 687, 161, resultField)
		}
		a.btn(primary, 733, 540, 210, 46, action, mainButton)
		if a.step == handoff {
			a.btn(copyResult, 258, 540, 132, 46, "复制密文", plainButton)
		}
		if a.step == readCipher {
			a.btn(recover, 258, 540, 132, 46, "恢复密文", plainButton)
		}
		if a.step == complete {
			label := "结束，去配对"
			if a.profile.Home != "" {
				label = "返回我的密码本"
			}
			a.btn(secondary, 258, 540, 172, 46, label, softButton)
		}
	}
	if a.step != intro {
		a.btn(reset, 681, 29, 130, 36, "重新练习", flatButton)
	}
}
func (a *app) lessonClick(id int) {
	switch id {
	case reset:
		if (a.cleanupFailed || a.confirm(a.window, "清除当前练习的密码本和消息，回到第一步？")) && a.leaveLesson() {
			a.clearPage()
			a.layout()
		}
		return
	case recover:
		a.put(messageBox, a.cipher)
		a.note("已恢复收到的密文，再试一次解密。", false)
		return
	case secondary:
		a.navigate(books)
		return
	case primary:
	default:
		return
	}
	t := a.lesson
	switch a.step {
	case intro:
		a.start(operation{"正在建立双方的练习密码本", func(_ [32]byte) outcome { t, err := desktop.NewTutorial(); return outcome{lesson: t, err: err} }, func(r outcome) { a.lesson = r.lesson; a.step = exchange }}, [32]byte{})
	case exchange:
		a.start(operation{"正在为两人配对", func(_ [32]byte) outcome { return outcome{err: t.Pair()} }, func(r outcome) { a.step = compose; a.put(messageBox, "周六下午三点，老地方见！") }}, [32]byte{})
	case compose:
		msg := a.value(messageBox)
		if _, err := desktop.TextCost(msg); err != nil {
			a.note(err.Error(), true)
			return
		}
		a.start(operation{"正在用练习密码本加密", func(_ [32]byte) outcome { v, n, err := t.Encrypt(msg); return outcome{output: v, cost: n, err: err} }, func(r outcome) {
			a.cipher = r.output
			a.spent = r.cost
			a.public = r.output
			a.step = handoff
			a.put(messageBox, "")
			a.put(resultBox, r.output)
		}}, [32]byte{})
	case handoff:
		a.public = ""
		a.step = readCipher
		a.put(resultBox, "")
		a.put(messageBox, a.cipher)
		a.status = ""
		a.layout()
		a.focus(messageBox)
	case readCipher:
		msg := a.value(messageBox)
		if strings.TrimSpace(msg) != a.cipher {
			a.note("这段密文与刚才发送的不同。点击“恢复密文”，再解密。", true)
			return
		}
		a.start(operation{"正在核验并解密", func(_ [32]byte) outcome {
			v, dup, err := t.Decrypt(msg)
			return outcome{output: v, duplicate: dup, err: err}
		}, func(r outcome) {
			a.step = complete
			a.cipher = ""
			a.put(messageBox, "")
			a.put(resultBox, r.output)
		}}, [32]byte{})
	case complete:
		a.from = 1 - a.from
		a.clearPage()
		a.step = compose
		a.put(messageBox, "收到，到时见！")
		a.layout()
		a.focus(messageBox)
	}
}

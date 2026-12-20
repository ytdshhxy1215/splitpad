//go:build windows && (amd64 || arm64)

package main

import "fmt"

// All coordinates are logical pixels. Page descriptions provide both the
// native controls and their painted surrounds from the same layout pass.
func (a *app) btn(id, x, y, w, h int, s string, style int) {
	a.visible[id] = control{bounds{x, y, w, h}, style, s}
}
func (a *app) box(id, x, y, w, h int, kind int) {
	a.visible[id] = control{bounds{x + 9, y + 7, w - 18, h - 14}, kind, ""}
	a.onPaint(func(p painter) {
		edge := line
		if focus, _, _ := getFocus.Call(); focus == uintptr(a.controls[id]) {
			edge = green
		}
		p.shape(x, y, w, h, 8, white, edge)
	})
}
func (a *app) onPaint(f func(painter)) { a.scene = append(a.scene, f) }

var menu = []struct{ page, y int }{
	{messages, 121}, {files, 163}, {books, 237}, {keys, 279}, {randomFiles, 321}, {pictures, 396}, {learn, 470},
}

func (a *app) rail() {
	if a.cleanupFailed {
		return
	}
	for _, item := range menu {
		a.btn(navStart+item.page, 14, item.y, 172, 38, names[item.page], navButton)
	}
	if a.lesson != nil {
		a.btn(asLin, 17, 563, 79, 35, "小林  A", selected(a.who == 0))
		a.btn(asXia, 103, 563, 79, 35, "小夏  B", selected(a.who == 1))
		a.btn(reset, 17, 612, 165, 38, "退出练习", softButton)
	}
}
func selected(on bool) int {
	if on {
		return chosenButton
	}
	return plainButton
}
func (a *app) draw(p painter) {
	p.fill(0, 0, windowW, windowH, paper)
	p.fill(0, 0, railW, windowH, navy)
	p.mark(24, 23)
	p.say(71, 21, 119, 39, "Splitpad", brandFace, white)
	p.say(24, 63, 164, 21, "双人离线工具箱", captionFace, dim)
	for _, g := range []struct {
		title string
		y     int
	}{{"日常收发", 94}, {"密钥管理", 210}, {"载体工具", 369}, {"入门", 443}} {
		p.say(25, g.y, 80, 22, g.title, miniFace, dim)
		p.fill(92, g.y+11, 83, 1, deep)
	}
	p.fill(22, 520, 155, 1, deep)
	if a.lesson != nil {
		p.circle(27, 543, 4, gold)
		p.say(39, 531, 155, 25, "练习中   /   "+people[a.who], boldFace, white)
	} else {
		p.circle(28, 563, 4, mint)
		p.say(41, 550, 151, 26, "日常模式  ·  离线", miniFace, white)
		p.wrap(24, 592, 155, 63, "当前为实验版。\n请勿发送敏感信息。", captionFace, dim)
	}
	for _, f := range a.scene {
		f(p)
	}
	if a.status != "" {
		c := green
		if a.failed {
			c = coral
		}
		p.circle(240, 642, 4, c)
		p.wrap(254, 631, 711, 51, a.status, regularFace, c)
	} else {
		msg := "将鼠标停在  ?  上查看说明，也可以用 Tab 选中后按空格。"
		if a.lesson != nil {
			msg = "练习文件只保存在临时目录，退出练习后清理。请勿使用真实资料。"
		}
		p.say(234, 629, 730, 32, msg, captionFace, muted)
	}
}
func (a *app) header(title, sub string) {
	a.onPaint(func(p painter) {
		p.say(233, 23, 503, 43, title, titleFace, ink)
		if cue := a.practiceHint(); cue != "" {
			p.say(234, 72, 734, 25, cue, regularFace, green)
		} else {
			p.say(234, 72, 734, 25, sub, regularFace, muted)
		}
	})
}
func (p painter) card(y, h int) { p.shape(232, y, 736, h, 15, white, line) }
func (p painter) badge(x, y, w int, msg string) {
	p.shape(x, y, w, 29, 14, tint, tint)
	p.center(x, y, w, 28, msg, miniFace, green)
}
func (p painter) inputTitle(x, y int, msg string) { p.say(x, y, 360, 25, msg, boldFace, ink) }
func bookLabel(id uint32) string {
	if id == 0 {
		return "主密码本"
	}
	return fmt.Sprintf("密码本 %d", id)
}
func (a *app) selector() {
	a.btn(useBook, 435, 28, 103, 38, "密码本", selected(!a.publicMode))
	a.btn(useKey, 544, 28, 130, 38, "公钥加密", selected(a.publicMode))
	a.help(hintMode, 682, 35)
	if a.publicMode {
		title := "对方公钥"
		if a.receive {
			title = "我的私钥"
		}
		a.onPaint(func(p painter) { p.card(116, 68); p.say(255, 128, 73, 43, title, boldFace, ink) })
		a.help(hintKey, 326, 138)
		a.box(keyEdit, 361, 129, 353, 42, field)
		a.btn(chooseKey, 724, 131, 112, 38, "选择密钥…", plainButton)
		a.btn(toKeys, 845, 131, 101, 38, "管理密钥", softButton)
		return
	}
	a.onPaint(func(p painter) {
		p.card(116, 68)
		p.icon(3, 253, 137, green, white)
		if a.profile.Home == "" {
			p.say(291, 127, 405, 46, "选择与这位朋友配对时保存的密码本", boldFace, ink)
		} else {
			p.say(291, 126, 500, 26, a.displayName()+"    /    "+bookLabel(a.profile.Volume), boldFace, ink)
			p.say(291, 152, 504, 22, a.profile.Home, captionFace, muted)
		}
	})
	if a.profile.Home == "" {
		a.btn(bookOpen, 699, 132, 120, 36, "打开密码本", plainButton)
		a.btn(bookNew, 828, 132, 118, 36, "新建配对", softButton)
	} else {
		label := "更换密码本"
		if a.pendingPair {
			label = "继续配对"
		}
		a.btn(bookManage, 801, 132, 145, 36, label, softButton)
	}
}
func (a *app) toggle() {
	sendKind, receiveKind := chosenButton, plainButton
	if a.receive {
		sendKind, receiveKind = plainButton, chosenButton
	}
	a.btn(modeSend, 755, 28, 101, 38, "我要发送", sendKind)
	a.btn(modeReceive, 863, 28, 104, 38, "我已收到", receiveKind)
}
func (a *app) messageView() {
	desc := "写好消息，点击加密，再把生成的一整行密文复制给对方。"
	if a.receive {
		desc = "请粘贴对方发来的整条密文。只有通过验证，原文才会显示在下方。"
	}
	if a.publicMode {
		desc = "使用对方公钥加密，接收用自己的私钥。请核对指纹，公钥加密不能证明发件人身份。"
	}
	a.header("文字收发", desc)
	a.toggle()
	a.selector()
	a.onPaint(func(p painter) {
		p.card(198, 416)
		first, second := "要发送的文字", "加密结果"
		if a.receive {
			first, second = "收到的密文  ·  以 Splitpad: 开头", "解密后的原文"
			if a.publicMode {
				first = "收到的密文  ·  以 SplitpadAge: 开头"
			}
		}
		p.inputTitle(256, 216, first)
		if !a.receive {
			counter := countLabel(a.value(messageBox))
			if a.publicMode {
				counter = fmt.Sprintf("%d / 65,536 字节  ·  不消耗密码本", len(a.value(messageBox)))
			}
			if a.public != "" {
				counter = "已加密  ·  原文只读"
			}
			p.label(bounds{614, 216, 330, 25}, counter, captionFace, muted, 0x8026)
		}
		p.inputTitle(256, 393, second)
		if a.value(resultBox) == "" {
			p.shape(255, 428, 690, 100, 9, paper, paper)
			p.say(271, 461, 638, 30, "完成后，结果会显示在这里。", captionFace, muted)
		}
	})
	if a.receive {
		a.help(hintCipher, 526, 217)
	} else {
		a.help(hintMessage, 359, 217)
	}
	a.box(messageBox, 255, 250, 690, 130, multiField)
	// Keep an empty result out of the tab order until it exists.
	if a.value(resultBox) != "" {
		a.box(resultBox, 255, 428, 690, 100, resultField)
	}
	action := "加密文字"
	if a.receive {
		action = "解密并显示"
	}
	label := "清空"
	if !a.receive && a.public != "" {
		label = "写下一条"
	}
	a.btn(erase, 255, 550, 120, 40, label, plainButton)
	if a.public != "" {
		a.btn(copyResult, 790, 550, 155, 40, "复制密文", mainButton)
		return
	}
	a.btn(primary, 790, 550, 155, 40, action, mainButton)
}
func (a *app) fileView() {
	desc := "选择原文件，检查保存位置，再把生成的 .spmsg 文件发给对方。"
	if a.receive {
		desc = "选择收到的 .spmsg 文件。可以先核验来源，再保存原文件。"
	}
	if a.publicMode {
		desc = "使用单个接收者的 age 密钥，支持经典和混合后量子方案。公钥加密不能证明发件人身份。"
	}
	a.header("文件收发", desc)
	a.toggle()
	a.selector()
	a.onPaint(func(p painter) {
		p.card(198, 416)
		first, second := "1    要发送的文件", "2    密文保存位置"
		if a.receive {
			first, second = "1    收到的密文文件", "2    解密后保存到"
		}
		p.inputTitle(256, 217, first)
		p.inputTitle(256, 304, second)
		if a.receive {
			p.say(256, 393, 680, 31, "请使用新文件名。密文不包含原文件名，扩展名请向对方确认。", captionFace, muted)
		}
	})
	a.box(inputEdit, 255, 250, 549, 41, field)
	a.btn(chooseInput, 815, 250, 130, 41, "选择文件…", plainButton)
	a.box(outputEdit, 255, 337, 549, 41, field)
	a.btn(chooseOutput, 815, 337, 130, 41, "另存为…", plainButton)
	a.help(hintOutput, 389, 305)
	if !a.receive && !a.publicMode {
		a.help(hintStream, 467, 399)
		caption := "文件格式   自动选择"
		style := plainButton
		if a.stream {
			caption = "始终使用新版格式"
			style = chosenButton
		}
		a.btn(opt, 255, 392, 203, 36, caption, style)
		a.onPaint(func(p painter) {
			p.say(502, 393, 427, 32, "超过 8 MiB 自动使用新版格式。一般无需更改。", captionFace, muted)
		})
	}
	if !a.receive && a.publicMode {
		a.onPaint(func(p painter) {
			p.say(256, 391, 675, 37, "可以直接选择已加密的 .spmsg 文件，再加一层公钥保护。", captionFace, green)
		})
		a.help(hintLayer, 645, 398)
	}
	if a.value(reportBox) != "" {
		a.box(reportBox, 255, 442, 690, 87, resultField)
	} else {
		a.onPaint(func(p painter) {
			helper := "可以先预览消耗，不会扣除额度。"
			if a.receive {
				helper = "只核验不会写出文件，也不会登记这条消息。"
			}
			if a.publicMode {
				helper = "确认窗口会显示密钥算法和公钥指纹。请先通过可信渠道逐位核对。"
			}
			p.shape(255, 443, 690, 80, 9, paper, paper)
			p.say(270, 451, 642, 25, "操作结果", miniFace, muted)
			p.say(270, 481, 648, 25, helper, captionFace, muted)
		})
	}
	first, second := "加密文件", "预览消耗"
	if a.receive {
		first, second = "解密并保存", "只核验"
	}
	if a.fileDone && !a.receive {
		a.btn(toPicture, 255, 550, 119, 40, "藏入图片", softButton)
		if !a.publicMode {
			a.btn(addLayer, 383, 550, 139, 40, "再加公钥层", softButton)
			a.help(hintLayer, 532, 558)
		}
	} else if a.fileDone && a.receive && a.publicMode && a.innerBook {
		a.btn(addLayer, 255, 550, 175, 40, "继续解密码本层", softButton)
	}
	if !a.publicMode {
		a.btn(secondary, 641, 550, 137, 40, second, plainButton)
	}
	a.btn(primary, 790, 550, 155, 40, first, mainButton)
}
func (a *app) bookView() {
	if a.bookPage != overview {
		a.setupView()
		return
	}
	a.header("我的密码本", "每位联系人对应一个私密文件夹。打开一次，这个窗口里的文字和文件都可使用。")
	a.onPaint(func(p painter) {
		p.card(116, 498)
		if a.profile.Home == "" {
			p.say(262, 143, 654, 32, "选择一种方式开始", sectionFace, ink)
			steps := [][2]string{{"我已经和对方配过对", "打开原来保存身份和密码本的文件夹，不是单个文件。"}, {"第一次和朋友配对", "双方分别导入同一份全新材料，再当面交换配对文件、核对身份。"}, {"还没有材料，想先试一下", "用本机临时密码本扮演两个人，无需提前准备文件。"}}
			if a.lesson != nil {
				steps[2] = [2]string{"需要回顾流程", "查看两人配对、交换指纹和收发文字的操作顺序。"}
			}
			for i, r := range steps {
				y := 205 + i*120
				p.badge(261, y, 48, fmt.Sprintf("0%d", i+1))
				p.say(324, y-2, 405, 30, r[0], boldFace, ink)
				p.wrap(324, y+34, 403, 53, r[1], captionFace, muted)
				if i != 2 {
					p.fill(261, y+93, 678, 1, line)
				}
			}
		} else {
			p.say(259, 139, 459, 32, a.displayName(), sectionFace, ink)
			p.say(260, 177, 672, 25, a.profile.Home, captionFace, muted)
			p.fill(259, 219, 681, 1, line)
			p.inputTitle(261, 243, "当前使用")
			p.center(398, 241, 161, 32, bookLabel(a.profile.Volume), boldFace, green)
			p.say(259, 291, 680, 27, "只有一本时使用主密码本。双方另加的新密码本可在这里切换。", captionFace, muted)
			p.inputTitle(260, 335, "检查结果和本方指纹")
		}
	})
	if a.profile.Home == "" {
		a.btn(bookOpen, 773, 211, 161, 42, "打开密码本", mainButton)
		a.btn(bookNew, 773, 331, 161, 42, "新建配对", softButton)
		tutorial := "进入新手练习"
		if a.lesson != nil {
			tutorial = "查看练习指南"
		}
		a.btn(resume, 773, 451, 161, 42, tutorial, plainButton)
		a.help(hintSource, 475, 331)
		return
	}
	a.help(hintBalance, 408, 335)
	a.help(hintVolume, 328, 244)
	a.btn(bookSwitch, 798, 136, 145, 38, "打开其他文件夹", plainButton)
	if len(a.ids) > 1 {
		a.btn(prevVol, 352, 239, 42, 37, "‹", plainButton)
		a.btn(nextVol, 562, 239, 42, 37, "›", plainButton)
	}
	if !a.pendingPair {
		a.btn(bookAdd, 644, 239, 143, 37, "追加密码本", plainButton)
	}
	a.btn(bookNew, 796, 239, 147, 37, "新建其他配对", plainButton)
	a.box(reportBox, 259, 367, 684, 104, resultField)
	a.btn(bookStatus, 260, 484, 125, 36, "刷新检查", plainButton)
	a.btn(fingerprint, 395, 484, 125, 36, "本方指纹", plainButton)
	if a.public != "" {
		a.btn(copyFP, 530, 484, 125, 36, "复制指纹", softButton)
	}
	if a.pendingPair {
		a.btn(bookLink, 260, 546, 148, 41, "继续配对", mainButton)
		return
	}
	a.btn(toFiles, 633, 546, 144, 41, "去处理文件", plainButton)
	a.btn(toText, 790, 546, 153, 41, "去写消息", mainButton)
}
func (a *app) setupView() {
	a.btn(back, 819, 33, 148, 36, "返回我的密码本", flatButton)
	if a.bookPage == binding {
		a.header("和对方配对", "第 2 步，共 2 步。请在见面时交换私密配对文件，再当面核对双方的公钥指纹。")
		a.onPaint(func(p painter) {
			p.card(116, 498)
			p.inputTitle(258, 136, "给对方的文件和我的指纹")
			p.say(258, 261, 671, 24, "指纹是用来核对身份的一串字符。对方也要把自己的指纹展示给你。", captionFace, muted)
			p.inputTitle(258, 302, "选择对方的配对文件（.spkey）")
			p.inputTitle(258, 396, "输入对方展示的 64 位公钥指纹")
			p.say(258, 493, 657, 30, "配对文件包含秘密，只能当面交给对方。不要把整个密码本文件夹发给别人。", captionFace, muted)
		})
		a.help(hintPeer, 502, 302)
		a.help(hintFP, 494, 396)
		a.box(reportBox, 256, 167, 687, 87, resultField)
		a.btn(copyFP, 812, 132, 131, 31, "复制我的指纹", softButton)
		a.box(inputEdit, 255, 336, 545, 43, field)
		a.btn(chooseInput, 810, 336, 133, 43, "选择文件…", plainButton)
		a.box(fpEdit, 255, 432, 688, 43, field)
		a.btn(primary, 765, 546, 178, 42, "核对并完成配对", mainButton)
		return
	}
	extra := a.bookPage == appendBook
	title := "新建配对"
	if extra {
		title = "追加密码本"
	}
	a.header(title, "第 1 步，共 2 步。请先准备双方共同持有的全新材料。")
	a.onPaint(func(p painter) {
		p.card(116, 498)
		p.inputTitle(258, 136, "密码本名称")
		if extra {
			p.say(258, 173, 674, 34, a.displayName()+"   /   追加到已有配对", regularFace, green)
		}
		p.say(258, 302, 672, 25, "双方都持有的新材料（原始文件或生成包）", boldFace, ink)
		p.inputTitle(258, 403, "我在这次配对里的角色")
		p.say(258, 483, 678, 35, "双方必须选不同角色。请用私密的本机文件夹保存，不要存到云盘或同步盘。", captionFace, muted)
		if extra {
			p.say(260, 235, 207, 38, "新密码本编号", regularFace, muted)
		}
	})
	a.help(hintSource, 571, 302)
	a.help(hintRole, 420, 403)
	if extra {
		a.help(hintVolume, 367, 242)
		a.box(volumeEdit, 415, 234, 127, 41, field)
	} else {
		a.help(hintName, 348, 136)
		a.help(hintFolder, 308, 242)
		a.box(nameEdit, 255, 171, 688, 42, field)
		a.onPaint(func(p painter) { p.say(257, 234, 107, 42, "保存在", boldFace, ink) })
		a.box(homeEdit, 335, 234, 465, 42, field)
		a.btn(chooseParent, 810, 234, 133, 42, "选择位置…", plainButton)
	}
	a.box(inputEdit, 255, 336, 409, 42, field)
	a.btn(chooseInput, 675, 336, 118, 42, "原始文件…", plainButton)
	a.btn(chooseBundle, 803, 336, 140, 42, "生成包目录…", plainButton)
	kindA, kindB := plainButton, plainButton
	if a.role == "A" {
		kindA = chosenButton
	}
	if a.role == "B" {
		kindB = chosenButton
	}
	if extra {
		a.onPaint(func(p painter) {
			p.say(258, 436, 656, 39, "沿用最初的角色 "+a.boundRole+"，不用重新选择。", boldFace, green)
		})
	} else {
		a.btn(roleA, 255, 436, 210, 39, "我是发起人  A", kindA)
		a.btn(roleB, 474, 436, 210, 39, "我是另一方  B", kindB)
	}
	a.btn(primary, 738, 545, 205, 43, "创建并核对身份", mainButton)
}

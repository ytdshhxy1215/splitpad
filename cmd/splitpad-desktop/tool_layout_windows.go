//go:build windows && (amd64 || arm64)

package main

import "github.com/ytdshhxy1215/splitpad/internal/desktop"

func (a *app) toolTabs(title, desc, left, right string) {
	a.header(title, desc)
	a.btn(modeSend, 677, 28, 142, 38, left, selected(!a.receive))
	a.btn(modeReceive, 826, 28, 141, 38, right, selected(a.receive))
	a.onPaint(func(p painter) { p.card(116, 498) })
}
func (a *app) pathField(y int, label string, topic, x, edit, pick int, action string) {
	a.onPaint(func(p painter) { p.inputTitle(256, y, label) })
	a.help(topic, x, y+1)
	a.box(edit, 255, y+30, 547, 41, field)
	a.btn(pick, 814, y+30, 131, 41, action, plainButton)
}
func (a *app) toolReport(y, height int, title, desc string) {
	if a.value(reportBox) != "" {
		a.box(reportBox, 255, y, 690, height, resultField)
		return
	}
	a.onPaint(func(p painter) {
		p.shape(255, y, 690, height, 10, paper, paper)
		p.say(271, y+9, 653, 25, title, miniFace, green)
		p.wrap(271, y+39, 656, height-44, desc, captionFace, muted)
	})
}
func (a *app) keysView() {
	a.toolTabs("公私钥", "收件人生成密钥，把公钥交给发件人。私钥只留在自己的电脑上。", "生成密钥对", "重新导出公钥")
	if a.receive {
		a.onPaint(func(p painter) {
			p.say(256, 139, 680, 35, "从已有私钥恢复对应的公钥，原有密钥和历史密文仍然有效。", boldFace, ink)
		})
		a.pathField(205, "我的私钥文件", hintSecret, 364, keyEdit, chooseKey, "选择私钥…")
	} else {
		a.btn(algorithmHybrid, 255, 139, 291, 40, "混合后量子  ·  推荐", selected(!a.classic))
		a.help(hintHybrid, 554, 148)
		a.btn(algorithmClassic, 602, 139, 301, 40, "经典  ·  X25519", selected(a.classic))
		a.help(hintClassic, 913, 148)
		a.pathField(205, "私钥保存位置  ·  仅自己保管", hintSecret, 450, keyEdit, chooseKey, "另存为…")
	}
	a.pathField(296, "公钥保存位置  ·  可交给对方", hintPublic, 452, outputEdit, chooseOutput, "另存为…")
	title, desc := "混合后量子  /  X25519 + ML-KEM-768", "使用一个接收者的混合密钥。请先确认对方支持这种 age 格式。无需量子硬件，也不消耗密码本。"
	if a.classic {
		title, desc = "经典  /  X25519", "适合与使用经典 age 密钥的朋友互通。该方案不提供后量子保护，不消耗密码本。"
	}
	if a.receive {
		title, desc = "核对公钥指纹", "选择你自己的私钥后，可以只查看对应公钥的指纹，无需再次导出。"
	}
	a.toolReport(391, 137, title, desc)
	label := "生成密钥对"
	if a.receive {
		label = "导出公钥"
		a.btn(checkKey, 255, 550, 150, 40, "查看公钥指纹", plainButton)
	}
	if a.fileDone {
		a.btn(toText, 478, 550, 140, 40, "去文字收发", softButton)
		a.btn(toFiles, 629, 550, 140, 40, "去文件收发", softButton)
	}
	a.btn(primary, 782, 550, 163, 40, label, mainButton)
}
func (a *app) randomView() {
	a.toolTabs("随机文件", "选择来源和大小。普通随机文件用于通用数据，只有物理采样会生成带来源记录的密码本材料。", "系统随机文件", "物理生成包")
	a.onPaint(func(p painter) { p.inputTitle(256, 133, "文件大小（字节）") })
	a.help(hintSize, 394, 134)
	a.box(sizeEdit, 255, 164, 271, 41, field)
	for i, size := range []string{"1 MiB", "64 MiB", "1 GiB"} {
		a.btn(sizeSmall+i, 541+137*i, 164, 129, 41, size, plainButton)
	}
	if a.receive {
		a.pathField(217, "新生成包目录", hintHardware, 361, outputEdit, chooseOutput, "指定新目录…")
		for i, row := range []struct {
			title           string
			help, edit, btn int
		}{{"本机审核记录", hintReview, reviewEdit, chooseReview}, {"独立评估文件", hintEvidence, assessmentEdit, chooseAssessment}} {
			x := 255 + i*354
			a.onPaint(func(p painter) { p.inputTitle(x, 304, row.title) })
			a.help(row.help, x+105, 305)
			a.box(row.edit, x, 336, 235, 40, field)
			a.btn(row.btn, x+243, 336, 93, 40, "选择…", plainButton)
		}
		a.toolReport(390, 138, "本机硬件诊断", desktop.HardwareInfo())
	} else {
		a.pathField(230, "保存位置  ·  .random", hintRandom, 414, outputEdit, chooseOutput, "另存为…")
		a.onPaint(func(p painter) {
			p.say(256, 315, 677, 32, "系统密码学随机源按块写入，不会一次把整份文件读进内存。", captionFace, muted)
		})
		a.toolReport(382, 144, "普通随机数据", "适合测试、模拟和一般用途。它没有经过物理熵源审核，不能直接导入正式密码本。需要物理材料时，请选择上方的“物理生成包”。")
	}
	if a.cancel != nil {
		a.btn(cancelJob, 622, 550, 144, 40, "停止生成", plainButton)
	}
	label := "生成随机文件"
	if a.receive {
		label = "核验并生成"
	}
	a.btn(primary, 778, 550, 167, 40, label, mainButton)
}
func (a *app) pictureView() {
	a.toolTabs("图片隐写", "用 PNG 携带已经加密的文件。隐写可以被识别，发送时请保留原文件。", "嵌入密文", "提取密文")
	label := "嵌入并保存"
	if a.receive {
		label = "提取密文"
		a.pathField(142, "收到的 PNG 图片", hintImage, 393, imageEdit, chooseImage, "选择图片…")
		a.pathField(242, "密文保存位置", hintOutput, 363, outputEdit, chooseOutput, "另存为…")
		a.onPaint(func(p painter) {
			p.say(256, 338, 670, 31, "提取后可进入文件收发，用对应的私钥或密码本解密。", captionFace, muted)
		})
	} else {
		a.pathField(138, "原始 PNG 图片", hintImage, 374, imageEdit, chooseImage, "选择图片…")
		a.pathField(225, "已加密文件  ·  .spmsg 或 .age", hintPayload, 475, inputEdit, chooseInput, "选择密文…")
		a.pathField(312, "新图片保存位置", hintOutput, 376, outputEdit, chooseOutput, "另存为…")
	}
	a.toolReport(401, 126, "静态 PNG  ·  最多 1,600 万像素", "仅支持位深不超过 8 位、文件不超过 64 MiB 的静态图片。保存前会显示可用容量。截图、裁剪或压缩可能损坏密文，原图的附加信息不会保留。")
	if a.fileDone && a.receive {
		a.btn(addLayer, 255, 550, 154, 40, "继续解密文件", softButton)
	}
	a.btn(primary, 778, 550, 167, 40, label, mainButton)
}

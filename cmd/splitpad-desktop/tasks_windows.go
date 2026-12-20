//go:build windows && (amd64 || arm64)

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/ledger"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func friendly(err error) string {
	if errors.Is(err, context.Canceled) {
		return "已停止生成。请检查输出位置，未完成的物理目录不应作为密码本使用。"
	}
	var spent *desktop.SpentError
	if errors.As(err, &spent) {
		return fmt.Sprintf("已永久消耗 %d 字节，密文未保存。%s", spent.Bytes, friendly(spent.Cause))
	}
	var saved *station.RegisteredError
	if errors.As(err, &saved) {
		return "已登记收件，但没有保存原文。可重新打开同一密文。" + friendly(saved.Cause)
	}
	if strings.HasPrefix(err.Error(), "已消耗 ") || strings.HasPrefix(err.Error(), "请从 Splitpad:") {
		return err.Error()
	}
	switch {
	case errors.Is(err, ledger.ErrFrozen), errors.Is(err, ledger.ErrOverlap):
		return "发现收发记录冲突，已停止发送。请保留记录，和对方重新核对。"
	case errors.Is(err, ledger.ErrExhausted):
		return "密码本余量不足。请缩短内容，或和对方一起追加全新的密码本。"
	case errors.Is(err, os.ErrNotExist):
		return "找不到文件或密码本。请重新选择正确的文件夹和文件，切勿删除收发记录。"
	case errors.Is(err, os.ErrPermission):
		return "无法读取或写入。请选择有权限的本机文件夹。"
	case errors.Is(err, os.ErrExist):
		return "名称已存在。请选择新名称，别覆盖已有文件。"
	}
	s := err.Error()
	for _, pair := range [][2]string{
		{"refusing to replace", "输出文件已存在，请换一个文件名。"},
		{"does not match", "文件和所选密码本不匹配，请检查选择。"},
		{"fingerprint mismatch", "指纹对不上，请让对方重新展示指纹，并检查配对文件。"},
		{"opposite roles", "请确认你们选择了不同的角色和正确的配对文件。"},
		{"not match", "双方的密码本材料不同。请见面时核对，不要重新使用旧材料。"},
		{"exchange", "请确认这是对方交给你的配对文件（.spkey）。"},
		{"envelope", "解密验证失败。请检查文件是否完整、所选密码本和发件人是否正确。"},
		{"ledger", "收发记录不可用，请保留现状并检查原始文件夹，不要重建旧密码本。"},
		{"local pad", "无法核对密码本。请检查本地材料文件是否完整。"},
		{"pad must be", "密码本材料需要为偶数字节，至少 512 字节。请勿使用普通文档或照片。"},
		{"pad halves", "密码本的两半相同，不能用于双向收发。请使用独立生成的新材料。"},
		{"writer claim", "这份材料已登记过或无法登记。请勿重置记录，换一份新材料。"},
		{"fresh material", "请使用没有用过的新材料。"},
		{"role", "请选用最初配对时的角色。"},
		{"bundle", "请选择完整的生成包文件夹。"},
		{"regular file", "请选择普通文件。"},
	} {
		if strings.Contains(s, pair[0]) {
			return pair[1]
		}
	}
	for _, r := range s {
		if r > 127 {
			return s
		}
	}
	return "未能完成。请检查所选密码本、文件和本地权限，然后重试。"
}
func (a *app) switchDirection(id int) bool {
	if id != modeSend && id != modeReceive {
		return false
	}
	next := id == modeReceive
	if next == a.receive || !a.mayLeave() {
		return true
	}
	a.clearPage()
	a.receive = next
	a.layout()
	if a.page == messages {
		a.focus(messageBox)
	}
	return true
}
func (a *app) messageClick(id int) {
	if a.switchDirection(id) {
		return
	}
	if id == erase {
		if !a.receive && !a.copied && !a.mayLeave() {
			return
		}
		a.clearPage()
		a.layout()
		a.focus(messageBox)
		return
	}
	if id != primary {
		return
	}
	if a.publicMode {
		a.runAge()
		return
	}
	if a.pendingPair {
		a.note("这个密码本还没有配对，请先点上方的“继续配对”。", true)
		return
	}
	if a.profile.Home == "" {
		a.note("请先点上方的“打开密码本”或“新建配对”。没有材料时，可以先去新手练习。", true)
		return
	}
	msg := a.value(messageBox)
	p := a.profile
	decrypt := a.receive
	if !decrypt && msg == "" {
		a.note("先在上方输入想发送的话。", true)
		a.focus(messageBox)
		return
	}
	if decrypt && msg == "" {
		a.note("请将对方发来的整段密文粘贴到上方。", true)
		a.focus(messageBox)
		return
	}
	if a.value(resultBox) != "" && !decrypt {
		a.note("这条消息已加密，请直接复制密文。发送新内容时先点“写下一条”。", false)
		return
	}
	a.start(operation{"正在核对密码本与文字", func(t [32]byte) outcome {
		if err := a.checkPractice(p.Home); err != nil {
			return outcome{err: err}
		}
		v, err := desktop.RunText(p, decrypt, msg, t)
		return outcome{confirm: v.Confirm, token: v.Token, output: v.Output, cost: v.Cost, duplicate: v.Duplicate, err: err}
	}, func(r outcome) {
		a.copied = false
		a.put(resultBox, r.output)
		a.public = ""
		if !decrypt {
			a.public = r.output
			note := "点“复制密文”后，到聊天工具中粘贴发送。"
			if a.lesson != nil {
				note = "请点“复制密文”，再切换练习角色。"
			}
			a.note(fmt.Sprintf("已加密，消耗 %d 字节。%s", r.cost, note), false)
		} else {
			if a.lesson != nil {
				a.practiceRead = true
			}
			note := "验证通过，原文已显示。看完请点“清空”。"
			if r.duplicate {
				note = "这条消息以前解密过。本次没有再次消耗密码本。"
			}
			a.note(note, false)
		}
	}}, [32]byte{})
}
func (a *app) fileClick(id int) {
	if a.switchDirection(id) {
		return
	}
	switch id {
	case chooseInput, chooseOutput:
		a.choose(id)
		return
	case opt:
		a.stream = !a.stream
		a.fileDone = false
		a.put(reportBox, "")
		a.note("", false)
		a.layout()
		return
	case primary, secondary:
	default:
		return
	}
	if a.publicMode {
		a.runAge()
		return
	}
	if a.pendingPair {
		a.note("这个密码本还没有配对，请先点上方的“继续配对”。", true)
		return
	}
	if a.profile.Home == "" {
		a.note("还没有打开密码本。请选择已有的密码本，或先和对方配对。", true)
		return
	}
	if a.value(inputEdit) == "" {
		a.note("请先点“选择文件”，选中要处理的文件。", true)
		return
	}
	if id == primary && a.value(outputEdit) == "" {
		a.note("请点“另存为”，指定新文件的保存位置。", true)
		return
	}
	action := "seal"
	if a.receive {
		action = "open"
	}
	if id == secondary {
		action = "plan"
		if a.receive {
			action = "verify"
		}
	}
	r := desktop.Request{Action: action, Home: a.profile.Home, Volume: fmt.Sprint(a.profile.Volume), Input: a.value(inputEdit), Stream: a.stream}
	if id == primary {
		r.Output = a.value(outputEdit)
	}
	a.stationAction(r, func(o outcome) {
		a.fileDone = id == primary
		a.put(reportBox, o.msg)
		if action == "seal" {
			a.note("只把新生成的 .spmsg 文件发给对方。重发时不用再加密。", false)
		}
		if action == "open" {
			a.note("已核验并保存。请在你选择的位置查看文件。", false)
		}
	})
}
func (a *app) stationAction(req desktop.Request, apply func(outcome)) {
	root := a.registry
	a.start(operation{"正在核对本地文件", func(token [32]byte) outcome {
		paths := []string{"", req.Input, req.Output}
		if req.Action == "link" {
			paths = []string{req.Input}
		}
		if err := a.checkPractice(req.Home, paths...); err != nil {
			return outcome{err: err}
		}
		v, err := desktop.Run(root, req, token)
		return outcome{confirm: v.Confirm, token: v.Token, msg: v.Text, err: err}
	}, apply}, [32]byte{})
}
func (a *app) resetBook(p station.Profile) {
	a.profile = p
	a.localFP = ""
	a.public = ""
	a.ids = nil
}
func (a *app) chooseBook() {
	if a.profile.Home != "" && !a.mayLeave() {
		return
	}
	spec := pickSpec{title: "选择已保存配对的密码本文件夹（内有 exchange.spkey）", folder: true}
	if a.lesson != nil {
		spec.start = a.lesson.Home(a.who)
	}
	path, err := a.pick(a.window, spec)
	if err != nil {
		a.note("无法打开。请选择本机上的密码本文件夹。", true)
		return
	}
	if path == "" {
		return
	}
	a.openBook(station.Profile{Home: path, Registry: a.registry})
}
func (a *app) openBook(p station.Profile) {
	if !desktop.LocalPath(p.Home) {
		a.note("请选择本机上的密码本文件夹。", true)
		return
	}
	a.start(operation{"正在识别密码本", func(_ [32]byte) outcome {
		if err := a.checkPractice(p.Home); err != nil {
			return outcome{err: err}
		}
		ids, err := p.VolumeIDs()
		if err != nil {
			return outcome{err: errors.New("无法读取密码本列表。请选最初保存的完整文件夹。")}
		}
		f, err := p.LocalFingerprint()
		if err != nil {
			return outcome{err: errors.New("这里没有找到你的身份。请选择含 identity.key 和 exchange.spkey 的密码本文件夹。")}
		}
		role, pending, err := p.PairingState()
		if err != nil {
			return outcome{err: errors.New("现有配对记录不完整。请保留文件并检查原文件夹，不要重复配对。")}
		}
		return outcome{ids: ids, localFP: f, role: string(role), pending: pending, info: p.Inspect()}
	}, func(o outcome) {
		retainDraft := a.profile.Home == "" && (a.page == messages && a.value(messageBox) != "" || a.page == files && (a.value(inputEdit) != "" || a.value(outputEdit) != ""))
		if retainDraft && (o.pending || o.info.Pair != "ok" || o.info.Ledger != "ok" || o.info.Material != "ok" || o.info.Frozen) {
			a.note("该密码本尚未配好或需要检查。已保留你的输入，请在“我的密码本”中处理。", true)
			return
		}
		if !retainDraft {
			a.clearPage()
		}
		a.resetBook(p)
		a.boundRole = o.role
		a.pendingPair = o.pending

		a.ids = o.ids
		a.localFP = o.localFP
		a.bookPage = overview
		if o.pending {
			a.page = books
			a.showPairing()
			return
		}
		if a.page == books || o.info.Material != "ok" || o.info.Ledger != "ok" || o.info.Frozen {
			a.put(reportBox, summary(o.info))
		}
		if o.info.Material != "ok" || o.info.Ledger != "ok" || o.info.Frozen {
			a.page = books
			a.note("此密码本需要检查，请保留原文件和收发记录。", true)
		} else {
			a.note("已打开“"+a.displayName()+"”。当前窗口内切换工具时会保留选择。", false)
		}
	}}, [32]byte{})
}
func summary(s station.Inspection) string {
	if s.Pair == "" || s.Pair == "ok" && s.Material == "" {
		return "尚未刷新。点击“刷新检查”查看此密码本的剩余用量。"
	}
	if s.Pair != "ok" {
		return "还没配好对。点击“继续配对”，核对对方的配对文件和身份指纹。"
	}
	if s.Material != "ok" {
		return "缺少原始材料或材料有变化，请检查密码本文件夹。"
	}
	if s.Ledger != "ok" {
		return "收发记录不可用，已停止发送。请保留原文件，切勿重置。"
	}
	if s.Frozen {
		return "发现收发记录冲突，已暂停发送。请与对方当面核对。"
	}
	left := s.Capacity - s.Used
	if !s.SendReady {
		return fmt.Sprintf("本方剩余 %d 字节，不足一条消息。可追加新密码本，历史消息仍可解密。", left)
	}
	return fmt.Sprintf("本地检查通过，可发送。\n你的发送额度还剩 %d 字节，已用 %d 字节。\n每次加密至少消耗 256 字节。材料的随机性未经认证。", left, s.Used)
}
func (a *app) goSetup(extra bool) {
	if !a.mayLeave() {
		return
	}
	a.clearPage()
	a.page = books
	a.publicMode = false
	a.bookPage = newBook
	if extra {
		a.role = a.boundRole
		a.bookPage = appendBook
		next := uint64(1)
		if len(a.ids) > 0 {
			next = uint64(a.ids[len(a.ids)-1]) + 1
		}
		a.put(volumeEdit, fmt.Sprint(next))
	} else {
		a.put(nameEdit, "和朋友的密码本")
	}
	a.layout()
}
func (a *app) showPairing() {
	a.clearPage()
	a.page = books
	a.bookPage = binding
	a.pendingPair = true
	a.public = a.localFP
	a.put(reportBox, "本方指纹："+a.localFP+"\n文件："+filepath.Join(a.profile.VolumeDir(), station.ExchangeName))
}
func (a *app) bookClick(id int) {
	if a.profile.Home != "" && (id == fingerprint || id == bookLink || id == prevVol || id == nextVol) {
		if err := a.checkPractice(a.profile.Home); err != nil {
			a.note(friendly(err), true)
			return
		}
	}
	switch id {
	case chooseParent, chooseInput, chooseBundle:
		a.choose(id)
	case resume:
		a.navigate(learn)
	case back:
		if !a.mayLeave() {
			return
		}
		a.clearPage()
		a.bookPage = overview
		if a.profile.Home != "" {
			a.put(reportBox, "请点“刷新检查”获取当前余量。若还没有完成配对，请点“继续配对”。")
		}
		a.layout()
	case bookAdd:
		a.goSetup(true)
	case roleA, roleB:
		a.note("", false)
		a.dirty = true
		a.role = "A"
		if id == roleB {
			a.role = "B"
		}
		a.layout()
	case prevVol, nextVol:
		i := slices.Index(a.ids, a.profile.Volume)
		if i < 0 || len(a.ids) < 2 {
			return
		}
		delta := 1
		if id == prevVol {
			delta = -1
		}
		p := a.profile
		for j := 1; j < len(a.ids); j++ {
			p.Volume = a.ids[(i+j*delta+len(a.ids))%len(a.ids)]
			if _, _, err := p.PairingState(); err == nil {
				a.openBook(p)
				return
			}
		}
		a.note("没有其他完整的密码本。请保留原文件，检查未完成的配对。", true)
	case bookStatus:
		a.openBook(a.profile)
	case fingerprint:
		fp, err := a.profile.LocalFingerprint()
		if err != nil {
			a.note("读不到本方指纹，请检查最初保存的身份文件。", true)
			return
		}
		a.localFP = fp
		a.public = fp
		a.put(reportBox, "这是你的公钥指纹。请当面让对方核对：\n"+fp)
		a.layout()
	case bookLink:
		_, pending, err := a.profile.PairingState()
		if err != nil {
			a.note("无法确定配对状态，请保留现有数据，不要重新绑定。", true)
			return
		}
		if !pending {
			a.note("已配对，无需再次绑定。需要新的材料时请点“追加密码本”。", false)
			return
		}
		a.localFP, err = a.profile.LocalFingerprint()
		if err != nil {
			a.note("无法读取本方指纹，请检查身份文件。", true)
			return
		}
		a.showPairing()
		a.layout()
	case primary:
		if a.bookPage == binding {
			a.bind()
			return
		}
		if a.bookPage == newBook || a.bookPage == appendBook {
			a.create()
		}
	}
}
func (a *app) create() {
	extra := a.bookPage == appendBook
	p := a.profile
	if extra {
		n, err := strconv.ParseUint(a.value(volumeEdit), 10, 32)
		if err != nil || n == 0 || fmt.Sprint(n) != a.value(volumeEdit) {
			a.note("追加编号从 1 开始，请填未使用的整数。", true)
			return
		}
		p.Volume = uint32(n)
	} else {
		name := strings.TrimSpace(a.value(nameEdit))
		folder := a.value(homeEdit)
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:*?"<>|`) || !filepath.IsLocal(name) || strings.HasSuffix(name, ".") {
			a.note("请取一个简单的密码本名称，例如“和小夏的密码本”。", true)
			return
		}
		if !desktop.LocalPath(folder) {
			a.note("请先选择保存位置。这里会新建一个以密码本命名的私密文件夹。", true)
			return
		}
		p = station.Profile{Home: filepath.Join(folder, name), Registry: a.registry}
	}
	if a.value(inputEdit) == "" {
		a.note("请选择双方都持有的全新原始文件或完整生成包。没有材料可以先试“新手练习”。", true)
		return
	}
	if strings.HasSuffix(strings.ToLower(strings.TrimRight(a.value(inputEdit), " .")), ".random") {
		a.note("所选文件由普通随机源生成。请使用另行核验的原始材料或完整的物理生成包。", true)
		return
	}
	if a.role == "" {
		a.note("请选择角色。两个人需要分别选 A 和 B。", true)
		return
	}
	// The tutorial labels its two accounts A and B. Catch an accidental swap
	// before this participant permanently registers the only practice pad.
	if a.lesson != nil && !extra && a.role != []string{"A", "B"}[a.who] {
		a.note("本轮约定小林选 A、小夏选 B。请核对左下角的当前身份，再选对应角色。", true)
		return
	}
	r := desktop.Request{Action: "init", Home: p.Home, Volume: fmt.Sprint(p.Volume), Input: a.value(inputEdit), Role: a.role}
	a.stationAction(r, func(o outcome) {
		a.clearPage()
		a.resetBook(p)
		a.boundRole = r.Role
		a.pendingPair = true
		a.ids, _ = p.VolumeIDs()
		a.localFP, _ = p.LocalFingerprint()
		if a.localFP == "" {
			a.bookPage = overview
			a.note("已创建，但暂时不能读取身份。请保留该文件夹并检查权限。", true)
			return
		}
		a.showPairing()
		if a.lesson != nil {
			a.note("已创建。配对还没有完成，请按上方的绿色提示继续。", false)
		} else {
			a.note("已创建。接下来请双方交换配对文件，并当面核对指纹。", false)
		}
	})
}
func (a *app) bind() {
	if a.value(inputEdit) == "" {
		a.note("请先选择对方当面给你的配对文件，不要选自己的。", true)
		return
	}
	p := a.profile
	req := desktop.Request{Action: "link", Home: p.Home, Volume: fmt.Sprint(p.Volume), Input: a.value(inputEdit), PeerFingerprint: strings.TrimSpace(a.value(fpEdit))}
	a.stationAction(req, func(o outcome) {
		a.clearPage()
		a.bookPage = overview
		a.pendingPair = false
		a.put(reportBox, "配对成功！等对方也完成配对，就可以使用下方的文字或文件工具。\n需要查看剩余用量时，点“刷新检查”。")
		if a.lesson != nil {
			a.note(people[a.who]+"已完成配对。请按上方提示继续。", false)
		} else {
			a.note("完成。把这个密码本文件夹留在本机，下次打开它即可。", false)
		}
	})
}

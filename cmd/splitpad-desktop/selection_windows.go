//go:build windows && (amd64 || arm64)

package main

import (
	"crypto/rand"
	"path/filepath"
	"strings"
)

// The native picker is shared by both modes. In practice it opens at a useful
// directory, but the user still has to choose every file and folder.
func (a *app) selection(id int) (target int, spec pickSpec) {
	target = inputEdit
	if a.lesson != nil {
		spec.start = a.lesson.Shared()
	}
	switch id {
	case chooseParent:
		target, spec.folder, spec.title = homeEdit, true, "选择保存密码本的私密文件夹"
		if a.lesson != nil {
			spec.start = a.lesson.Home(a.who)
		}
	case chooseInput:
		spec.title = "选择要加密的文件"
		if a.receive || a.page == pictures {
			spec.title = "选择要处理的密文文件"
		}
		if a.page == books {
			spec.title = "选择全新的原始密码本材料"
			if a.bookPage == binding {
				spec.title = "选择对方当面交给你的 exchange.spkey 文件"
				if a.lesson != nil {
					peer := a.players[1-a.who].profile
					if peer.Home != "" {
						spec.start = peer.VolumeDir()
					} else {
						spec.start = a.lesson.Home(1 - a.who)
					}
				}
			}
		}
	case chooseBundle:
		spec.folder, spec.title = true, "选择完整的密码本生成包目录"
	case chooseOutput:
		target, spec.save, spec.title = outputEdit, true, "选择尚不存在的输出文件"
		if a.page == keys {
			spec.title = "保存可分享的公钥文件"
		}
		if a.page == randomFiles {
			spec.title = "保存普通随机文件（.random）"
			if a.receive {
				spec.title = "输入一个新文件夹名，保存物理生成包"
			}
		}
		if a.page == pictures && !a.receive {
			spec.title = "保存含密文的新图片（.png）"
		}
	case chooseKey:
		target, spec.title = keyEdit, "选择对方的 age 公钥文件"
		if a.receive {
			spec.title = "选择自己的 age 私钥文件"
		}
		if a.page == keys && !a.receive {
			spec.save, spec.title = true, "保存私钥文件（请勿共享）"
		}
		if a.lesson != nil && (a.receive || a.page == keys) {
			spec.start = a.lesson.Home(a.who)
		}
	case chooseImage:
		target, spec.title = imageEdit, "选择无损 PNG 图片"
	case chooseReview:
		target, spec.title = reviewEdit, "选择本机物理熵源审核记录 JSON"
	case chooseAssessment:
		target, spec.title = assessmentEdit, "选择与审核记录匹配的评估文件"
	}
	return
}
func (a *app) choose(id int) {
	target, spec := a.selection(id)
	s, err := a.pick(a.window, spec)
	if err != nil {
		a.note("无法选择此路径。请选择本机文件，输出请使用新文件名。", true)
		return
	}
	if s == "" {
		return
	}
	if id == chooseOutput && !a.receive {
		if a.page == randomFiles && !strings.HasSuffix(s, ".random") {
			s += ".random"
		}
		if a.page == pictures && !strings.EqualFold(filepath.Ext(s), ".png") {
			s += ".png"
		}
	}
	a.put(target, s)
	a.edited(target)
	if a.page == files && id == chooseInput {
		suggested := ""
		if !a.receive {
			suggested = a.suggest(s)
		}
		a.put(outputEdit, suggested)
	}
	if a.page == keys && id == chooseKey && a.value(outputEdit) == "" {
		dir := filepath.Dir(s)
		if a.lesson != nil {
			dir = a.lesson.Shared()
		}
		a.put(outputEdit, filepath.Join(dir, "公钥-"+rand.Text()[:8]+".pub"))
	}
	a.layout()
}
func (a *app) suggest(input string) string {
	ext := ".spmsg"
	if a.publicMode {
		ext = ".age"
	}
	dir := filepath.Dir(input)
	if a.lesson != nil {
		dir = a.lesson.Shared()
	}
	return filepath.Join(dir, "消息-"+rand.Text()[:8]+ext)
}

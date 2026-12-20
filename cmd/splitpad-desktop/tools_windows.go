//go:build windows && (amd64 || arm64)

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
)

func (a *app) toolClick(id int) {
	switch id {
	case chooseInput, chooseOutput:
		a.choose(id)
	case modeSend, modeReceive:
		if a.receive == (id == modeReceive) || !a.mayLeave() {
			return
		}
		a.clearPage()
		a.receive = id == modeReceive
		if a.page == randomFiles {
			a.put(sizeEdit, "1048576")
		}
		a.layout()
	case algorithmHybrid, algorithmClassic:
		a.classic = id == algorithmClassic
		if a.fileDone {
			a.clearPage()
		}
		a.layout()
	case sizeSmall, sizeMedium, sizeLarge:
		a.put(sizeEdit, []string{"1048576", "67108864", "1073741824"}[id-sizeSmall])
		a.edited(sizeEdit)
		a.layout()
	case checkKey:
		path := a.value(keyEdit)
		a.start(operation{"正在读取公钥指纹", func(_ [32]byte) outcome {
			if err := a.checkPractice("", "", path); err != nil {
				return outcome{err: err}
			}
			fp, err := desktop.AgeFingerprint(path, true)
			return outcome{output: fp, err: err}
		}, func(r outcome) { a.put(reportBox, "本方公钥指纹（SHA-256）\n"+r.output) }}, [32]byte{})
	case primary:
		switch a.page {
		case keys:
			a.runAge()
		case randomFiles:
			a.runRandom()
		case pictures:
			a.runPicture()
		}
	}
}
func (a *app) runAge() {
	req := desktop.AgeRequest{Key: a.value(keyEdit), Output: a.value(outputEdit), Action: "encrypt"}
	if a.page == keys {
		req.Action = "public"
		if !a.receive {
			req.Action = "generate"
			req.Hybrid = !a.classic
		}
	} else {
		if a.receive {
			req.Action = "decrypt"
		}
		if a.page == messages {
			if !a.receive && a.public != "" {
				return
			}
			req.IsText = true
			req.Text = a.value(messageBox)
		} else {
			req.Input = a.value(inputEdit)
		}
	}
	if req.Key == "" {
		a.note("请先选择密钥文件或指定新私钥的保存位置。", true)
		a.focus(chooseKey)
		return
	}
	a.start(operation{"正在核对密钥和输入", func(t [32]byte) outcome {
		if err := a.checkPractice("", "", req.Key, req.Input, req.Output); err != nil {
			return outcome{err: err}
		}
		r, err := desktop.RunAge(req, t)
		return outcome{confirm: r.Confirm, token: r.Token, output: r.Output, err: err}
	}, func(r outcome) {
		if req.IsText {
			a.put(resultBox, r.output)
			a.public = ""
			a.copied = false
			if req.Action == "encrypt" {
				a.public = r.output
				a.note("已加密。请复制整条密文，发给持有对应私钥的收件人。", false)
			} else {
				a.note("已解密。公钥加密无法确认是谁发送了这条消息。", false)
			}
			return
		}
		a.put(reportBox, r.output)
		a.fileDone = true
		switch req.Action {
		case "public", "generate":
			a.note("请只交付公钥，并请对方在加密前核对公钥指纹。私钥必须保密。", false)
		case "encrypt":
			a.note("已保存 age 密文。只把最外层密文发给对方，也可以继续藏入 PNG。", false)
		case "decrypt":
			a.innerBook = bookHeader(req.Output)
			a.note("解密完成。请核对文件的实际来源，谨慎打开收到的内容。", false)
		}
	}}, [32]byte{})
}

// A format hint can enable the next button, never open content or choose a
// recipient. The next operation performs all normal authentication and review.
func bookHeader(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var h [4]byte
	_, err = io.ReadFull(f, h[:])
	return err == nil && (string(h[:]) == "SP01" || string(h[:]) == "SP02")
}
func (a *app) nextLayer(id int) {
	if !a.fileDone {
		return
	}
	path := a.value(outputEdit)
	mode := !a.innerBook
	a.clearPage()
	if id == toPicture {
		a.page = pictures
		a.receive = false
	} else {
		a.page = files
		a.publicMode = mode
		if !a.receive {
			a.put(outputEdit, a.suggest(path))
		}
	}
	a.put(inputEdit, path)
	a.dirty = true
	a.layout()
}
func (a *app) endJob() {
	a.jobStopped = false
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
}
func (a *app) runRandom() {
	n, err := strconv.ParseInt(strings.TrimSpace(a.value(sizeEdit)), 10, 64)
	if err != nil || n <= 0 {
		a.note("请输入大于零的整数字节数。", true)
		return
	}
	req := desktop.RandomRequest{Size: n, Physical: a.receive, Output: a.value(outputEdit), Review: a.value(reviewEdit), Assessment: a.value(assessmentEdit)}
	if !req.Physical && req.Output != "" && !strings.HasSuffix(req.Output, ".random") {
		req.Output += ".random"
		a.put(outputEdit, req.Output)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.layout()
	a.start(operation{"正在核对参数或生成数据", func(t [32]byte) outcome {
		if err := a.checkPractice("", "", req.Output, req.Review, req.Assessment); err != nil {
			return outcome{err: err}
		}
		r, err := desktop.RunRandom(ctx, req, t)
		return outcome{err: err, token: r.Token, confirm: r.Confirm, msg: r.Message}
	}, func(r outcome) {
		a.fileDone = true
		a.put(reportBox, r.msg)
		a.note("生成完成。请核对保存位置并妥善保管文件。", false)
	}}, [32]byte{})
}
func (a *app) runPicture() {
	req := desktop.PNGRequest{Extract: a.receive, Image: a.value(imageEdit), Input: a.value(inputEdit), Output: a.value(outputEdit)}
	if !req.Extract && req.Output != "" && !strings.HasSuffix(strings.ToLower(req.Output), ".png") {
		req.Output += ".png"
		a.put(outputEdit, req.Output)
	}
	a.start(operation{"正在核对 PNG 和密文", func(t [32]byte) outcome {
		if err := a.checkPractice("", "", req.Image, req.Input, req.Output); err != nil {
			return outcome{err: err}
		}
		r, err := desktop.RunPNG(req, t)
		return outcome{confirm: r.Confirm, token: r.Token, err: err, msg: fmt.Sprintf("已处理 %d 字节密文，图片容量 %d 字节。\n%s", r.Size, r.Capacity, req.Output)}
	}, func(r outcome) {
		a.fileDone = true
		a.put(reportBox, r.msg)
		if req.Extract {
			a.innerBook = bookHeader(req.Output)
			a.note("已提取密文。请继续解密并核验内容。", false)
		} else {
			a.note("已保存新图片。发送时请选择原文件，不要截图或压缩。", false)
		}
	}}, [32]byte{})
}

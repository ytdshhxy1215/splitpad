// Package desktop adapts explicit user actions to the shared offline station.
// It owns no keys, configuration files, network service, or alternate ledger.
package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

type Request struct {
	Action, Home, Volume, Input, Output, PeerFingerprint, Role string
	Stream                                                     bool
}

type Result struct {
	Text, Confirm string
	Token         [32]byte
}

// LocalPath is shared by the picker and action layer before filesystem access.
func LocalPath(s string) bool {
	if !utf8.ValidString(s) || !filepath.IsAbs(s) || strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, "//") {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return false
		}
	}
	return localDrive(s)
}

func snapshot(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() && !fi.Mode().IsRegular() {
		return "", errors.New("请选择普通文件或已完成的材料目录")
	}
	return fmt.Sprintf("%d/%d/%d", fi.Mode(), fi.Size(), fi.ModTime().UnixNano()), nil
}

// confirmation is an accidental-click guard, not an authorization primitive.
// Editing form values, file metadata or the displayed plan requires a new review.
func confirmation(req Request, root, prompt string) (Result, error) {
	stamp, err := snapshot(req.Input)
	if err != nil {
		return Result{}, err
	}
	b, err := json.Marshal([]any{req, root, stamp, prompt})
	if err != nil {
		return Result{}, err
	}
	return Result{Confirm: prompt, Token: sha256.Sum256(b)}, nil
}

// SpentError keeps the irreversible charge visible even when the underlying
// I/O error would otherwise be translated to a generic filename recommendation.
type SpentError struct {
	Bytes uint64
	Cause error
}

func (e *SpentError) Error() string {
	return fmt.Sprintf("已永久消耗 %d 字节，写出失败：%v", e.Bytes, e.Cause)
}
func (e *SpentError) Unwrap() error { return e.Cause }

func Run(registry string, req Request, token [32]byte) (Result, error) {
	if !LocalPath(req.Home) || !LocalPath(registry) {
		return Result{}, errors.New("请选择本机保存密码本的文件夹，不要使用网络共享")
	}
	id, err := strconv.ParseUint(req.Volume, 10, 32)
	if err != nil || strconv.FormatUint(id, 10) != req.Volume {
		return Result{}, errors.New("密码本编号应是整数，请勿在开头多写 0")
	}
	p := station.Profile{Home: req.Home, Registry: registry, Volume: uint32(id)}
	for _, path := range []string{req.Input, req.Output} {
		if path != "" && !LocalPath(path) {
			return Result{}, errors.New("输入和输出须使用完整的本地路径")
		}
	}
	if req.Action == "fingerprint" || req.Action == "check" || req.Action == "volumes" || req.Action == "verify" || req.Action == "plan" {
		if token != [32]byte{} {
			return Result{}, errors.New("只读操作不接受写入确认")
		}
		return inspect(p, req)
	}
	if req.Input == "" {
		return Result{}, errors.New("请先选择输入文件")
	}
	book := "主密码本"
	if id != 0 {
		book = fmt.Sprintf("密码本 %d", id)
	}
	prompt := fmt.Sprintf("%s：%s\n选中的文件或文件夹：%s\n", book, p.Home, req.Input)
	switch req.Action {
	case "init":
		if req.Role != "A" && req.Role != "B" {
			return Result{}, errors.New("请选择双方预先约定的 A 或 B 角色")
		}
		if _, err := os.Lstat(p.VolumeDir()); !os.IsNotExist(err) {
			return Result{}, errors.New("该名称已存在或不能使用，请换个新名称。不要删除已有密码本")
		}
		prompt += fmt.Sprintf("角色：%s\n会将秘密材料复制到本地。请确认双方使用的是同一份全新材料。软件不能验证它是否真正随机。", req.Role)
	case "link":
		fp, err := hex.DecodeString(req.PeerFingerprint)
		if err != nil || len(fp) != 32 {
			return Result{}, errors.New("请输入对方当面展示的完整 64 位十六进制指纹")
		}
		prompt += "配对后不能直接更换联系人。请当面再核对一遍对方的指纹：\n" + req.PeerFingerprint
	case "seal", "open":
		if req.Output == "" {
			return Result{}, errors.New("请指定尚不存在的输出文件")
		}
		if err := station.CheckOutput(req.Output); err != nil {
			return Result{}, err
		}
		prompt += "输出：" + req.Output + "\n"
		if req.Action == "seal" {
			details, err := plan(p, req)
			if err != nil {
				return Result{}, err
			}
			prompt += details + "\n确认后开始扣除额度。即使没能保存密文，已扣除的部分也无法收回。"
		} else {
			id, err := p.VerifyFile(req.Input)
			if err != nil {
				return Result{}, err
			}
			prompt += fmt.Sprintf("验证通过 · %x\n将登记接收记录并写出明文，请确认保存位置不在共享或同步目录里。", id)
		}
	default:
		return Result{}, errors.New("未知操作")
	}
	next, err := confirmation(req, registry, prompt)
	if err != nil {
		return Result{}, err
	}
	if token == [32]byte{} {
		return next, nil
	}
	if token != next.Token {
		return Result{}, errors.New("操作参数、输入或额度已变，请重新预览")
	}
	switch req.Action {
	case "init":
		fp, err := p.Init(req.Role[0], req.Input)
		if err != nil {
			return Result{}, err
		}
		return Result{Text: fmt.Sprintf("密码本已创建。向对方当面展示下列公钥指纹：\n%s\n只通过保密渠道交换：%s", fp, filepath.Join(p.VolumeDir(), station.ExchangeName))}, nil
	case "link":
		if err := p.Link(req.Input, strings.ToLower(req.PeerFingerprint)); err != nil {
			return Result{}, err
		}
		return Result{Text: "配对成功。等对方也完成配对，就能开始收发。"}, nil
	case "seal":
		v, err := p.SealFile(req.Input, req.Output, req.Stream)
		if err != nil {
			if v.Cost != 0 {
				return Result{}, &SpentError{Bytes: v.Cost, Cause: err}
			}
			return Result{}, err
		}
		return Result{Text: fmt.Sprintf("已生成 %s 密文文件，消耗 %d 字节。重发请复制此文件。\n%s", v.Format, v.Cost, req.Output)}, nil
	case "open":
		r, err := p.OpenFile(req.Input, req.Output, false)
		if err != nil {
			return Result{}, err
		}
		action := "第一次收到"
		if r.Duplicate {
			action = "以前已解密过的文件"
		}
		return Result{Text: fmt.Sprintf("身份与内容验证通过 · %s\n明文已保存到：%s", action, req.Output)}, nil
	}
	return Result{}, errors.New("未知操作")
}

func plan(p station.Profile, r Request) (string, error) {
	v, err := station.PlanFile(r.Input, r.Stream)
	if err != nil {
		return "", err
	}
	s, err := p.Status()
	if err != nil {
		return "", err
	}
	if s.Frozen {
		return "", errors.New("已冻结。请停止使用并与对方线下核对")
	}
	left := s.Capacity - s.Used
	if v.Cost > left {
		return "", fmt.Errorf("本次需要 %d 字节，密码本只剩 %d 字节。请缩短内容或追加密码本", v.Cost, left)
	}
	return fmt.Sprintf("文件格式 %s  ·  原文件 %d 字节  ·  密文 %d 字节\n将消耗 %d 字节  ·  当前 %d 字节  ·  预计剩余 %d 字节\n对方指纹：%s", v.Format, v.ContentBytes, v.EnvelopeBytes, v.Cost, left, left-v.Cost, s.PeerFingerprint), nil
}

func inspect(p station.Profile, r Request) (Result, error) {
	switch r.Action {
	case "fingerprint":
		fp, err := p.LocalFingerprint()
		if err != nil {
			return Result{}, err
		}
		return Result{Text: "这是本方公钥指纹，供对方当面核验。请勿在对方指纹栏粘贴此值。\n" + fp}, nil
	case "check":
		s := p.Inspect()
		if s.Pair != "ok" || s.Material != "ok" || s.Ledger != "ok" || s.Frozen {
			return Result{}, fmt.Errorf("停止发送。配对 %s · 材料 %s · 账本 %s · 冻结 %t", s.Pair, s.Material, s.Ledger, s.Frozen)
		}
		msg := fmt.Sprintf("密码本 %d · 检查通过。已用 %d B / 共 %d B · 余量 %d B\n来源 %s（熵未认证）", s.Volume, s.Used, s.Capacity, s.Capacity-s.Used, s.Source)
		if !s.SendReady {
			msg += "\n剩余不足一个发送区间，历史文件仍可核验。"
		}
		return Result{Text: msg}, nil
	case "volumes":
		ids, err := p.VolumeIDs()
		if err != nil {
			return Result{}, err
		}
		return Result{Text: fmt.Sprintf("本地密码本（含待配对）：%v\n请选中要使用的密码本，再执行检查。", ids)}, nil
	case "plan":
		txt, err := plan(p, r)
		if err != nil {
			return Result{}, err
		}
		return Result{Text: txt + "\n仅预览，不会预留额度。"}, nil
	case "verify":
		id, err := p.VerifyFile(r.Input)
		if err != nil {
			return Result{}, err
		}
		return Result{Text: fmt.Sprintf("核验通过。消息编号：%x\n没有写出文件或登记接收记录，未检查是否重复。", id)}, nil
	}
	return Result{}, errors.New("未知操作")
}

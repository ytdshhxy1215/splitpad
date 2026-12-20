package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/ytdshhxy1215/splitpad/internal/carrier"
	"github.com/ytdshhxy1215/splitpad/internal/ledger"
	"github.com/ytdshhxy1215/splitpad/internal/station"
	"github.com/ytdshhxy1215/splitpad/internal/wire"
)

const (
	MaxTextBytes  = 64 << 10
	MaxTokenChars = 100000
	textPrefix    = "Splitpad:"
)

type TextResult struct {
	Confirm, Output string
	Token           [32]byte
	Cost            uint64
	Duplicate       bool
}

// TextCost counts the original UTF-8 bytes, including all surrounding whitespace.
func TextCost(plain string) (uint64, error) {
	if len(plain) > MaxTextBytes {
		return 0, errors.New("文字超过 65536 字节，请缩短内容或改用文件加密")
	}
	if !validText([]byte(plain)) {
		return 0, errors.New("请输入非空白文字，请移除空字符并检查文字编码")
	}
	return wire.Cost(len(plain))
}

func validText(data []byte) bool {
	return len(data) <= MaxTextBytes && utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 && len(bytes.TrimSpace(data)) > 0
}

func unpackText(input string) ([]byte, error) {
	if len(input) > MaxTokenChars {
		return nil, errors.New("粘贴内容过长，请只粘贴一条完整密文")
	}
	body, ok := strings.CutPrefix(strings.TrimSpace(input), textPrefix)
	var envelope bytes.Buffer
	if !ok || carrier.Unpack("base64", &envelope, strings.NewReader(body)) != nil || !bytes.HasPrefix(envelope.Bytes(), []byte("SP01")) {
		return nil, errors.New("请从 Splitpad: 开始复制整行密文，中间不要加空格或换行")
	}
	return envelope.Bytes(), nil
}

// RunText previews with a zero token. As in Run, the token guards against
// accidental changes between review and confirmation.
func RunText(p station.Profile, decrypt bool, input string, token [32]byte) (TextResult, error) {
	if !LocalPath(p.Home) || !LocalPath(p.Registry) {
		return TextResult{}, errors.New("请选择本机上的密码本和收发记录目录，请使用完整路径")
	}
	var envelope []byte
	var cost uint64
	var err error
	if decrypt {
		envelope, err = unpackText(input)
	} else {
		cost, err = TextCost(input)
	}
	if err != nil {
		return TextResult{}, err
	}

	// Authenticate before scanning a potentially very large book in Status.
	// A read-only preview does not register or disclose the plaintext.
	if decrypt {
		r, err := p.Open(envelope, true)
		if err != nil {
			return TextResult{}, errors.New("密文验证失败，请核对密码本和发送人，再复制完整密文")
		}
		valid := validText(r.Data)
		clear(r.Data)
		if !valid {
			return TextResult{}, errors.New("内容不适合显示为文字，请确认对方发送的是不超过 65536 字节的有效文字")
		}
	}
	// History-only Open skips the ledger. Require a working ledger even for preview.
	s, err := p.Status()
	if err != nil {
		return TextResult{}, errors.New("无法核对密码本或收发记录，请检查所选目录和配对状态，勿删除或重建记录")
	}
	book := "主密码本"
	if p.Volume != 0 {
		book = fmt.Sprintf("密码本 %d", p.Volume)
	}
	prompt := fmt.Sprintf("%s · %s\n对方指纹 %s\n", filepath.Base(p.Home), book, s.PeerFingerprint)
	if decrypt {
		prompt += "验证通过。确认解密后将登记接收记录并在屏幕上显示原文，请注意周围环境。"
	} else {
		if s.Frozen {
			return TextResult{}, errors.New("此密码本已暂停发送，请与对方当面核对收发记录，勿重置记录")
		}
		left := s.Capacity - s.Used
		if cost > left {
			return TextResult{}, fmt.Errorf("密码本余量不足，需要 %d 字节，剩余 %d 字节。请缩短文字或选择其他已配对的密码本", cost, left)
		}
		prompt += fmt.Sprintf("当前剩余 %d 字节。加密将消耗 %d 字节，预计剩余 %d 字节。\n一经扣除无法恢复，重发时请复制同一条密文。", left, cost, left-cost)
	}

	// Bind the full paths and exact input, including whitespace omitted from display.
	plan, err := json.Marshal([]any{"desktop/text", p, s.Role, decrypt, sha256.Sum256([]byte(input)), prompt})
	if err != nil {
		return TextResult{}, errors.New("无法生成确认信息，请重新选择密码本并预览")
	}
	next := sha256.Sum256(plan)
	if token == [32]byte{} {
		return TextResult{Confirm: prompt, Token: next, Cost: cost}, nil
	}
	if token != next {
		return TextResult{}, errors.New("输入、操作、密码本或余额已变化，请重新预览并确认")
	}
	if decrypt {
		return openText(p, envelope)
	}
	return sealText(p, input)
}

func openText(p station.Profile, envelope []byte) (TextResult, error) {
	r, err := p.Open(envelope, false)
	if errors.Is(err, ledger.ErrOverlap) {
		return TextResult{}, errors.New("接收记录冲突，已暂停发送。请停止使用此密码本并与对方当面核对，勿重置记录")
	}
	if err != nil || !r.Checked {
		return TextResult{}, errors.New("无法核对或登记接收记录，请检查密码本和记录目录，勿删除或重建记录")
	}
	defer clear(r.Data)
	return TextResult{Output: string(r.Data), Duplicate: r.Duplicate}, nil
}

func sealText(p station.Profile, input string) (TextResult, error) {
	data := []byte(input)
	defer clear(data)
	envelope, cost, err := p.Seal(data)
	if err != nil && cost == 0 {
		return TextResult{}, errors.New("加密失败，请检查密码本余量和收发记录后重新预览，勿重置记录")
	}
	var out strings.Builder
	out.WriteString(textPrefix)
	if err != nil || carrier.Pack("base64", &out, bytes.NewReader(envelope)) != nil {
		return TextResult{Cost: cost}, fmt.Errorf("已消耗 %d 字节，未能生成密文。请检查余额后重新预览，勿重置记录", cost)
	}
	return TextResult{Output: out.String(), Cost: cost}, nil
}

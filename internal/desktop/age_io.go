package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
)

const ageTextPrefix = "SplitpadAge:"

// IsAgeCiphertext accepts one clipboard line with no surrounding whitespace.
// RunAge with the private key can authenticate the complete ciphertext.
func IsAgeCiphertext(s string) bool {
	return len(s) <= MaxTokenChars && s == strings.TrimSpace(s) && unpackAgeText(s) != nil
}

func unpackAgeText(s string) []byte {
	if len(s) > MaxTokenChars {
		return nil
	}
	body, ok := strings.CutPrefix(strings.TrimSpace(s), ageTextPrefix)
	if !ok || strings.ContainsAny(body, "\r\n") {
		return nil
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(body)
	if err != nil {
		return nil
	}
	header, err := age.ExtractHeader(bytes.NewReader(raw))
	if err != nil || !bytes.HasPrefix(raw, header) || bytes.Count(header, []byte("\n-> ")) != 1 {
		return nil
	}
	if !bytes.Contains(header, []byte("\n-> X25519 ")) && !bytes.Contains(header, []byte("\n-> mlkem768x25519 ")) {
		return nil
	}
	// Non-empty text fits one age chunk with a 16-byte nonce and 16-byte tag.
	if n := len(raw) - len(header) - 32; n < 1 || n > MaxTextBytes {
		return nil
	}
	return raw
}

func (k ageKey) runText(req AgeRequest, prompt string, token [32]byte) (AgeResult, error) {
	var out bytes.Buffer
	defer func() { clear(out.Bytes()) }()
	if k.private != nil {
		raw := unpackAgeText(req.Text)
		if raw == nil {
			return AgeResult{}, errors.New("请从 " + ageTextPrefix + " 开始复制一整行 age 文字密文，中间不要加空格或换行")
		}
		if err := k.transform(bytes.NewReader(raw), &out); err != nil {
			return AgeResult{}, err
		}
		if !validText(out.Bytes()) {
			return AgeResult{}, errors.New("解密内容不是有效文字，请确认对方发送了不超过 65536 字节的非空白文字")
		}
		prompt += "密文完整性验证通过。确认解密后将在屏幕上显示原文，请注意周围环境。"
	} else {
		if len(req.Text) > MaxTextBytes {
			return AgeResult{}, errors.New("文字超过 65536 字节，请缩短内容或改用文件加密")
		}
		if !validText([]byte(req.Text)) {
			return AgeResult{}, errors.New("请输入非空白文字，请移除空字符并检查文字编码")
		}
		prompt += fmt.Sprintf("将为该接收者加密 %d 字节文字。", len(req.Text))
	}
	if preview, err := reviewAge(req, prompt, nil, token); err != nil || token == [32]byte{} {
		return preview, err
	}
	if k.private != nil {
		return AgeResult{Output: out.String()}, nil
	}
	if err := k.transform(strings.NewReader(req.Text), &out); err != nil {
		return AgeResult{}, err
	}
	return AgeResult{Output: ageTextPrefix + base64.StdEncoding.EncodeToString(out.Bytes())}, nil
}

func (k ageKey) runFile(req AgeRequest, prompt string, token [32]byte) (AgeResult, error) {
	invalid := errors.New("请选择可读取的本机普通文件，请使用完整路径")
	if !LocalPath(req.Input) {
		return AgeResult{}, invalid
	}
	info, err := os.Lstat(req.Input)
	if err != nil || !info.Mode().IsRegular() {
		return AgeResult{}, invalid
	}
	f, err := os.Open(req.Input)
	if err != nil {
		return AgeResult{}, invalid
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return AgeResult{}, errAgeChanged
	}
	prompt += fmt.Sprintf("输入（%d 字节）：%s\n输出：%s\n", opened.Size(), req.Input, req.Output)
	if k.private != nil {
		prompt += "密文完整性验证通过。确认解密后将保存原文件，请避免共享或同步目录。"
	} else {
		prompt += "确认后将加密为标准 age 文件。"
	}

	// Verify decrypt previews without creating a plaintext file. On confirmation
	// check the input hash before staging, then hash the actual stream again.
	h := sha256.New()
	if k.private != nil && token == [32]byte{} {
		if err := k.transform(io.TeeReader(f, h), io.Discard); err != nil {
			return AgeResult{}, err
		}
	} else if _, err := io.Copy(h, f); err != nil {
		return AgeResult{}, invalid
	}
	digest := h.Sum(nil)
	if preview, err := reviewAge(req, prompt, digest, token); err != nil || token == [32]byte{} {
		return preview, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return AgeResult{}, invalid
	}
	h.Reset()
	err = publishAgeFile(req.Output, func(w io.Writer) error {
		if err := k.transform(io.TeeReader(f, h), w); err != nil {
			return err
		}
		if !bytes.Equal(h.Sum(nil), digest) {
			return errAgeChanged
		}
		return nil
	})
	if err != nil {
		return AgeResult{}, err
	}
	return AgeResult{Output: "文件已保存：" + req.Output}, nil
}

// Use the same no-replace protocol as station.Publish, with a streaming producer.
func publishAgeFile(path string, produce func(io.Writer) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".splitpad-age-*")
	if err != nil {
		return errAgePublish
	}
	defer os.Remove(tmp.Name())
	if err := produce(tmp); err != nil {
		tmp.Close()
		return err
	}
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if syncErr != nil || closeErr != nil || os.Link(tmp.Name(), path) != nil {
		return errAgePublish
	}
	return nil
}

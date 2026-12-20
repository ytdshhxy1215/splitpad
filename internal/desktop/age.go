package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

// AgeRequest uses Hybrid only for generation. Key names the private key except
// for encryption, which accepts one recipient's public key. Text replaces the
// two data paths in text mode.
type AgeRequest struct {
	Action                   string // generate, public, encrypt, decrypt
	Hybrid                   bool
	Key, Input, Output, Text string
	IsText                   bool
}

type AgeResult struct {
	Confirm string
	Token   [32]byte
	Output  string
}

var (
	errAgeChanged = errors.New("操作、密钥或输入已变化，请重新预览并确认")
	errAgeOutput  = errors.New("请为输出选择本机已有目录下尚不存在的新文件，不能覆盖已有文件")
	errAgePublish = errors.New("文件保存失败，请检查磁盘空间、权限和文件名，并选择支持硬链接的本地目录")
	errAgeDecrypt = errors.New("age 密文验证失败，请核对私钥并检查单一接收者密文是否完整")
	errAgeEncrypt = errors.New("age 加密失败，请检查接收者公钥和输入内容")
)

const ageWarning = "无发件人认证，任何持有公钥的人都能向该公钥加密。"

func ageAlgorithm(hybrid bool) string {
	if hybrid {
		return "混合 X25519+ML-KEM-768"
	}
	return "经典 X25519"
}

type ageRecipient interface {
	age.Recipient
	fmt.Stringer
}

type ageKey struct {
	public  ageRecipient
	private age.Identity
}

func (k ageKey) fingerprint() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(k.public.String())))
}

func (k ageKey) summary() string {
	_, hybrid := k.public.(*age.HybridRecipient)
	return ageAlgorithm(hybrid) + "\n公钥摘要（SHA-256，请线下逐位核对）\n" + k.fingerprint()
}

// AgeFingerprint hashes the canonical public age string without a newline.
// Set private to derive it from an identity file instead of a recipient file.
func AgeFingerprint(keyPath string, private bool) (string, error) {
	k, err := readAgeKey(keyPath, private)
	if err != nil {
		return "", err
	}
	return k.fingerprint(), nil
}

func readAgeKey(path string, private bool) (ageKey, error) {
	if !LocalPath(path) {
		return ageKey{}, errors.New("请选择本机密钥文件，请使用完整路径")
	}
	data, err := station.ReadBounded(path, 64<<10)
	if err != nil {
		return ageKey{}, errors.New("无法读取密钥，请选择不超过 64 KiB 的本机普通文件")
	}
	defer clear(data)
	// Do not propagate parser diagnostics. Even recipient input may be a secret.
	if private {
		ids, err := age.ParseIdentities(bytes.NewReader(data))
		if err == nil && len(ids) == 1 {
			switch id := ids[0].(type) {
			case *age.X25519Identity:
				return ageKey{public: id.Recipient(), private: id}, nil
			case *age.HybridIdentity:
				return ageKey{public: id.Recipient(), private: id}, nil
			}
		}
		return ageKey{}, errors.New("请选择只含一把经典或混合 age 私钥的文件")
	}
	// Classic recipients are explicitly supported alongside hybrid ones.
	recipients, err := age.ParseRecipients(bytes.NewReader(data))
	if err == nil && len(recipients) == 1 {
		switch pub := recipients[0].(type) {
		case *age.X25519Recipient:
			return ageKey{public: pub}, nil
		case *age.HybridRecipient:
			return ageKey{public: pub}, nil
		}
	}
	return ageKey{}, errors.New("请选择只含一把经典或混合 age 公钥的文件，切勿发送私钥")
}

// RunAge previews with a zero token. Confirmation reopens the inputs and binds
// the exact request, canonical recipient, displayed plan and file contents.
func RunAge(req AgeRequest, token [32]byte) (AgeResult, error) {
	switch req.Action {
	case "generate", "public":
		if req.IsText {
			return AgeResult{}, errors.New("生成密钥或导出公钥时请选择文件模式")
		}
	case "encrypt", "decrypt":
	default:
		return AgeResult{}, errors.New("未知的 age 操作")
	}
	if !req.IsText && (!LocalPath(req.Output) || station.CheckOutput(req.Output) != nil) {
		return AgeResult{}, errAgeOutput
	}
	if req.Action == "generate" {
		return generateAge(req, token)
	}
	k, err := readAgeKey(req.Key, req.Action != "encrypt")
	if err != nil {
		return AgeResult{}, err
	}
	prompt := k.summary() + "\n" + ageWarning + "\n"
	if req.Action == "public" {
		prompt += "从私钥文件导出公钥：" + req.Key + "\n新公钥文件：" + req.Output
		if preview, err := reviewAge(req, prompt, nil, token); err != nil || token == [32]byte{} {
			return preview, err
		}
		return k.export(req.Output)
	}
	if req.Action == "encrypt" {
		prompt += "接收者公钥文件：" + req.Key + "\n"
	} else {
		prompt += "本方私钥文件：" + req.Key + "\n"
	}
	if req.IsText {
		return k.runText(req, prompt, token)
	}
	return k.runFile(req, prompt, token)
}

func reviewAge(req AgeRequest, prompt string, digest []byte, token [32]byte) (AgeResult, error) {
	req.Text = fmt.Sprintf("%x", sha256.Sum256([]byte(req.Text)))
	plan, err := json.Marshal([]any{"desktop/age", req, prompt, digest})
	if err != nil {
		return AgeResult{}, errors.New("无法生成确认信息，请重新预览")
	}
	next := sha256.Sum256(plan)
	if token == [32]byte{} {
		return AgeResult{Confirm: prompt, Token: next}, nil
	}
	if token != next {
		return AgeResult{}, errAgeChanged
	}
	return AgeResult{}, nil
}

func generateAge(req AgeRequest, token [32]byte) (AgeResult, error) {
	if !LocalPath(req.Key) || station.CheckOutput(req.Key) != nil {
		return AgeResult{}, errors.New("请为私钥选择本机私密目录下尚不存在的新文件")
	}
	// Account for directory aliases and case-insensitive Windows file names.
	a, errA := os.Stat(filepath.Dir(req.Key))
	b, errB := os.Stat(filepath.Dir(req.Output))
	if errA != nil || errB != nil || (os.SameFile(a, b) && strings.EqualFold(
		strings.TrimRight(filepath.Base(req.Key), " ."), strings.TrimRight(filepath.Base(req.Output), " ."))) {
		return AgeResult{}, errors.New("请为私钥和公钥分别指定不同的新文件")
	}
	prompt := fmt.Sprintf("生成%s 密钥对\n%s\n私钥（未加密，切勿分享或同步）：%s\n公钥（可分享）：%s\n确认生成后将显示公钥摘要，供双方线下核对。", ageAlgorithm(req.Hybrid), ageWarning, req.Key, req.Output)
	if preview, err := reviewAge(req, prompt, nil, token); err != nil || token == [32]byte{} {
		return preview, err
	}
	var pub ageRecipient
	var secret []byte
	if req.Hybrid {
		id, err := age.GenerateHybridIdentity()
		if err != nil {
			return AgeResult{}, errors.New("生成混合密钥失败")
		}
		pub, secret = id.Recipient(), []byte(id.String()+"\n")
	} else {
		id, err := age.GenerateX25519Identity()
		if err != nil {
			return AgeResult{}, errors.New("生成经典密钥失败")
		}
		pub, secret = id.Recipient(), []byte(id.String()+"\n")
	}
	defer clear(secret)
	// Publish the recoverable half first. Never remove a published key if the
	// second path is taken concurrently. The public action can retry export.
	if station.Publish(req.Key, secret) != nil {
		return AgeResult{}, errAgePublish
	}
	result, err := (ageKey{public: pub}).export(req.Output)
	if err != nil {
		return AgeResult{}, errors.New("私钥已保存，公钥写出失败。请保管好私钥，选择新路径重新导出公钥")
	}
	return result, nil
}

func (k ageKey) export(path string) (AgeResult, error) {
	if station.Publish(path, []byte(k.public.String()+"\n")) != nil {
		return AgeResult{}, errAgePublish
	}
	return AgeResult{Output: "公钥已保存。请只分享公钥文件，妥善保管私钥。\n" + k.summary()}, nil
}

// Restrict incoming messages too. A native age identity by itself would also
// accept a file that was encrypted to additional recipients.
type singleAgeIdentity struct{ age.Identity }

func (id singleAgeIdentity) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	if len(stanzas) != 1 {
		return nil, errAgeDecrypt
	}
	return id.Identity.Unwrap(stanzas)
}

func (k ageKey) transform(src io.Reader, dst io.Writer) error {
	var r io.Reader
	var err error
	failure := errAgeEncrypt
	if k.private != nil {
		failure = errAgeDecrypt
		r, err = age.Decrypt(src, singleAgeIdentity{k.private})
	} else {
		r, err = age.EncryptReader(src, k.public)
	}
	if err != nil {
		return failure
	}
	// Read through EOF, including the final chunk authentication check.
	if _, err := io.Copy(dst, r); err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) && pathErr.Op == "write" {
			return errAgePublish
		}
		return failure
	}
	return nil
}

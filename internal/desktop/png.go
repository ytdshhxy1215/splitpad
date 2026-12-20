package desktop

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ytdshhxy1215/splitpad/internal/carrier"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

// PNGRequest always reads Image. Input is a ciphertext file for embedding
// and is ignored when extracting. Output must be a new local file.
type PNGRequest struct {
	Extract              bool
	Image, Input, Output string
}

type PNGResult struct {
	Confirm        string
	Token          [32]byte
	Capacity, Size int64 // usable bytes and ciphertext bytes, in either direction
}

// RunPNG previews with a zero token. Confirmation repeats all checks and
// publishes from the same in-memory snapshot used to verify the token.
func RunPNG(req PNGRequest, token [32]byte) (PNGResult, error) {
	if !LocalPath(req.Image) || !LocalPath(req.Output) || (!req.Extract && !LocalPath(req.Input)) {
		return PNGResult{}, errors.New("请选择本机文件，并使用完整路径")
	}
	if err := station.CheckOutput(req.Output); err != nil {
		return PNGResult{}, errors.New("请选择已有目录中的新文件名，不能覆盖现有文件")
	}
	data, err := station.ReadBounded(req.Image, carrier.MaxPNGBytes)
	if err != nil {
		return PNGResult{}, fmt.Errorf("无法读取图片，请选择不超过 %d MiB 的本机普通文件", carrier.MaxPNGBytes>>20)
	}
	img, err := carrier.DecodePNG(data)
	if err != nil {
		return PNGResult{}, fmt.Errorf("请选择完整的静态 PNG，位深不超过 8 位，单边不超过 %d，像素总数不超过 %d", carrier.MaxPNGSide, carrier.MaxPNGPixels)
	}
	capacity := img.Capacity()
	var ciphertext []byte
	var action string
	if req.Extract {
		action = "从 PNG 提取密文"
		ciphertext, err = img.Extract()
		if err != nil {
			return PNGResult{}, errors.New("未找到完整的受支持密文，或校验失败。请使用未经缩放、转码或重压缩的 PNG 原文件")
		}
	} else {
		action = "将密文嵌入 PNG\n密文文件：" + req.Input
		ciphertext, err = station.ReadBounded(req.Input, capacity)
		if err != nil {
			return PNGResult{}, fmt.Errorf("无法读取密文或密文过大，请检查文件。图片可用容量为 %d 字节", capacity)
		}
		if err := img.Check(ciphertext); err != nil {
			return PNGResult{}, errors.New("只支持完整的 Splitpad SP01、SP02 或二进制 age v1 密文文件")
		}
	}
	prompt := fmt.Sprintf("%s\n图片：%s\n新文件：%s\n可用容量 %d 字节 · 密文大小 %d 字节\n"+
		"请按原文件传输。缩放、转码或有损重压缩可能破坏密文。\n仅检查格式和载体完整性，收件人仍须用 Splitpad 或 age 解密验证。",
		action, req.Image, req.Output, capacity, len(ciphertext))
	plan, err := json.Marshal([]any{"desktop/png/v1", req, sha256.Sum256(data), sha256.Sum256(ciphertext), prompt})
	if err != nil {
		return PNGResult{}, errors.New("无法生成确认信息，请重新预览")
	}
	next := sha256.Sum256(plan)
	result := PNGResult{Capacity: int64(capacity), Size: int64(len(ciphertext))}
	if token == [32]byte{} {
		result.Confirm, result.Token = prompt, next
		return result, nil
	}
	if token != next {
		return PNGResult{}, errors.New("操作参数、图片或密文已变化，请重新预览并确认")
	}
	out := ciphertext
	if !req.Extract {
		out, err = img.Embed(ciphertext)
		if err != nil {
			return PNGResult{}, errors.New("无法生成 PNG，请更换图片后重试")
		}
	}
	if err := station.Publish(req.Output, out); err != nil {
		return PNGResult{}, errors.New("无法保存新文件，请检查文件名、目录权限、磁盘空间及本机文件系统的硬链接支持")
	}
	return result, nil
}

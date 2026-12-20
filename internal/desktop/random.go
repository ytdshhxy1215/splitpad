package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ytdshhxy1215/splitpad/internal/entropy"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

// RandomRequest selects a new .random file, or a new directory and both
// local evidence files for physical generation. Size is in bytes.
type RandomRequest struct {
	Physical                   bool
	Size                       int64
	Output, Review, Assessment string
}

type RandomResult struct {
	Confirm string
	Token   [32]byte
	Message string
}

// HardwareInfo only queries the device report. It never samples RDSEED.
func HardwareInfo() string { return hardwareInfo(entropy.Probe()) }

func hardwareInfo(d entropy.Device) string {
	if d == (entropy.Device{}) {
		return "当前平台未提供处理器报告，无法判断 RDSEED 支持情况和虚拟化状态。\n不支持生成物理材料，设备报告也不能证明熵质量。"
	}
	rdseed, virtual := "未报告支持", "未报告（不能证明是裸机）"
	if d.RDSEED {
		rdseed = "报告支持"
	}
	if d.Hypervisor {
		virtual = "已报告"
	}
	status := "生成物理材料仍需本机审核记录和独立评估文件。"
	switch {
	case !d.Supported():
		status = "处理器或平台不支持本程序的物理采样，禁止生成物理材料。"
	case d.Signature == 0:
		status = "缺少处理器签名，禁止生成物理材料。"
	case d.Hypervisor:
		status = "虚拟化环境仅允许诊断，禁止生成物理材料。"
	}
	return fmt.Sprintf("处理器 %q · 签名 %08x\nRDSEED %s · 虚拟化%s\n%s设备报告不能证明熵质量。", d.Vendor, d.Signature, rdseed, virtual, status)
}

// RunRandom previews with a zero token. The confirmation guards against edits
// between clicks. Only station.Generate can approve and retain physical data.
func RunRandom(ctx context.Context, req RandomRequest, token [32]byte) (RandomResult, error) {
	if ctx == nil {
		return RandomResult{}, errors.New("缺少任务上下文")
	}
	if err := ctx.Err(); err != nil {
		return RandomResult{}, err
	}
	next, err := randomPreview(req)
	if err != nil {
		return RandomResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return RandomResult{}, err
	}
	if token == [32]byte{} {
		return next, nil
	}
	if token != next.Token {
		return RandomResult{}, errors.New("生成参数、设备报告或审核文件已变，请重新预览")
	}
	if req.Physical {
		stats, err := station.Generate(ctx, req.Output, req.Size, req.Review, req.Assessment)
		if err != nil {
			return RandomResult{}, fmt.Errorf("物理材料生成失败，未改用普通随机数：%w", err)
		}
		return RandomResult{Message: fmt.Sprintf("物理材料已生成（%d 字节）。整个目录均须保密，软件不认证熵质量。\n%s", stats.Bytes, req.Output)}, nil
	}
	if err := publishRandom(ctx, req.Output, req.Size); err != nil {
		return RandomResult{}, fmt.Errorf("普通随机文件生成失败：%w", err)
	}
	return RandomResult{Message: fmt.Sprintf("普通随机文件已保存（%d 字节）。这不是物理材料，请勿用于正式密码本。\n%s", req.Size, req.Output)}, nil
}

func randomPreview(req RandomRequest) (RandomResult, error) {
	if req.Size <= 0 {
		return RandomResult{}, errors.New("生成字节数必须大于零")
	}
	if !LocalPath(req.Output) {
		return RandomResult{}, errors.New("请指定完整的本地输出路径")
	}
	if err := station.CheckOutput(req.Output); err != nil {
		return RandomResult{}, fmt.Errorf("请在已有的本地目录中选择尚不存在的输出路径：%w", err)
	}
	var prompt string
	var review, assessment [32]byte
	if req.Physical {
		if req.Size%512 != 0 || req.Size > 1<<40 {
			return RandomResult{}, errors.New("物理材料大小须为 512 字节的正整数倍，最大 1 TiB")
		}
		if !LocalPath(req.Review) || !LocalPath(req.Assessment) {
			return RandomResult{}, errors.New("请选择本机审核记录 JSON 和对应的独立评估文件，均须使用完整本地路径")
		}
		var err error
		review, err = randomFileDigest(req.Review, 16<<10)
		if err != nil {
			return RandomResult{}, fmt.Errorf("无法读取审核记录：%w", err)
		}
		assessment, err = randomFileDigest(req.Assessment, 64<<20)
		if err != nil {
			return RandomResult{}, fmt.Errorf("无法读取独立评估文件：%w", err)
		}
		prompt = fmt.Sprintf("物理材料 · %d 字节\n新建保密目录：%s\n审核记录：%s\n独立评估：%s\n%s\n确认后核验，未通过即停止，绝不回退到普通随机数。", req.Size, req.Output, req.Review, req.Assessment, HardwareInfo())
	} else {
		if req.Review != "" || req.Assessment != "" {
			return RandomResult{}, errors.New("普通随机文件不使用审核或评估文件，请核对生成模式")
		}
		if !strings.HasSuffix(req.Output, ".random") {
			return RandomResult{}, errors.New("普通随机文件名必须以 .random 结尾")
		}
		prompt = fmt.Sprintf("普通随机文件 · %d 字节\n新建文件：%s\n使用系统安全随机数（crypto/rand），不是物理材料，请勿用于正式密码本。", req.Size, req.Output)
	}
	b, err := json.Marshal([]any{req, prompt, review, assessment})
	if err != nil {
		return RandomResult{}, err
	}
	return RandomResult{Confirm: prompt, Token: sha256.Sum256(b)}, nil
}

func randomFileDigest(path string, limit int) ([32]byte, error) {
	b, err := station.ReadBounded(path, limit)
	if err != nil {
		return [32]byte{}, err
	}
	if len(b) == 0 {
		return [32]byte{}, errors.New("文件为空")
	}
	return sha256.Sum256(b), nil
}

// Keep even interrupted staging files marked .random. Link is the no-replace
// commit point, regardless of whether the path was free at preview time.
func publishRandom(ctx context.Context, path string, size int64) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".splitpad-*.random")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = writeRandom(ctx, f, size); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Link(f.Name(), path); err != nil {
		return fmt.Errorf("无法保存，请检查是否重名及本地磁盘是否支持硬链接：%w", err)
	}
	return nil
}

func writeRandom(ctx context.Context, dst io.Writer, size int64) error {
	buf := make([]byte, min(size, 64<<10))
	defer clear(buf)
	for size > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := buf[:min(size, int64(len(buf)))]
		if _, err := io.ReadFull(rand.Reader, chunk); err != nil {
			return fmt.Errorf("读取系统随机数失败：%w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := dst.Write(chunk)
		if err != nil {
			return err
		}
		if n != len(chunk) {
			return io.ErrShortWrite
		}
		size -= int64(n)
	}
	return ctx.Err()
}

package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/cryptotest"
	"testing/iotest"

	"github.com/ytdshhxy1215/splitpad/internal/entropy"
)

func previewRandom(t *testing.T, req RandomRequest, details ...string) RandomResult {
	t.Helper()
	res, err := RunRandom(t.Context(), req, [32]byte{})
	if err != nil || res.Confirm == "" || res.Token == [32]byte{} || res.Message != "" {
		t.Fatalf("expected preview only, got %+v, %v", res, err)
	}
	for _, s := range append(details, req.Output) {
		if !strings.Contains(res.Confirm, s) {
			t.Fatalf("missing %q in %q", s, res.Confirm)
		}
	}
	if _, err := os.Lstat(req.Output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview affected destination: %v", err)
	}
	return res
}

func TestRandomConfirmationAndFile(t *testing.T) {
	// Only synthetic bytes ever reach the test directory.
	cryptotest.SetGlobalRandom(t, 17)
	dir := t.TempDir()
	req := RandomRequest{Size: 131075, Output: filepath.Join(dir, "示例.random")}
	preview := previewRandom(t, req, "131075", "普通随机", "不是物理材料")
	bad := preview.Token
	bad[0] ^= 1
	if _, err := RunRandom(t.Context(), req, bad); err == nil {
		t.Fatal("accepted wrong token")
	}
	for _, edited := range []RandomRequest{
		{Size: req.Size + 1, Output: req.Output},
		{Size: req.Size, Output: filepath.Join(dir, "other.random")},
	} {
		if _, err := RunRandom(t.Context(), edited, preview.Token); err == nil {
			t.Fatal("accepted edited request")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := RunRandom(ctx, req, preview.Token); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled confirmation: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("premature output: %v, %v", entries, err)
	}
	res, err := RunRandom(t.Context(), req, preview.Token)
	if err != nil || res.Confirm != "" || res.Token != [32]byte{} || !strings.Contains(res.Message, req.Output) || !strings.Contains(res.Message, "不是物理材料") {
		t.Fatalf("unexpected commit: %+v, %v", res, err)
	}
	cryptotest.SetGlobalRandom(t, 17)
	want := make([]byte, req.Size)
	rand.Read(want)
	if got, err := os.ReadFile(req.Output); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("expected exact synthetic crypto/rand stream, got %d bytes, %v", len(got), err)
	}
	if _, err := RunRandom(t.Context(), req, preview.Token); err == nil {
		t.Fatal("accepted existing destination")
	}
	// Bypass preflight to exercise a competing writer winning before Link.
	if err := publishRandom(t.Context(), req.Output, 1); !errors.Is(err, os.ErrExist) {
		t.Fatalf("publication did not reject a competing file: %v", err)
	}
	if got, err := os.ReadFile(req.Output); err != nil || !bytes.Equal(got, want) {
		t.Fatal("existing output changed")
	}
	if err := publishRandom(ctx, filepath.Join(dir, "cancel.random"), 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel during staging: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected staging files: %v, %v", entries, err)
	}
}

func TestRandomSourceFailure(t *testing.T) {
	dir := t.TempDir()
	req := RandomRequest{Size: 1, Output: filepath.Join(dir, "failed.random")}
	failure := errors.New("synthetic source failure")
	original := rand.Reader
	t.Cleanup(func() { rand.Reader = original })
	rand.Reader = iotest.ErrReader(failure)
	preview := previewRandom(t, req)
	if _, err := RunRandom(t.Context(), req, preview.Token); !errors.Is(err, failure) {
		t.Fatalf("expected source error: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("failed generation left outputs: %v, %v", entries, err)
	}
}

func TestRandomRejectInvalidRequests(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.random")
	for _, req := range []RandomRequest{
		{Size: 0, Output: path}, {Size: -1, Output: path},
		{Size: 1, Output: "relative.random"},
		{Size: 1, Output: path + ".raw"},
		{Size: 1, Output: filepath.Join(dir, "file")},
		{Size: 1, Output: filepath.Join(dir, "missing", "file.random")},
		{Size: 1, Output: path, Review: path},
		{Size: 1, Output: path, Assessment: path},
		{Physical: true, Size: 512, Output: path},
	} {
		if res, err := RunRandom(t.Context(), req, [32]byte{}); err == nil || res != (RandomResult{}) {
			t.Errorf("accepted invalid request %+v", req)
		}
	}
}

type randomTestWriter func([]byte) (int, error)

func (w randomTestWriter) Write(p []byte) (int, error) { return w(p) }

func TestRandomStreaming(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 21)
	req := RandomRequest{Size: 1 << 30, Output: filepath.Join(t.TempDir(), "large.random")}
	previewRandom(t, req, "1073741824")
	var total int64
	count := randomTestWriter(func(b []byte) (int, error) {
		if len(b) == 0 || len(b) > 64<<10 {
			t.Fatalf("unexpected block size %d", len(b))
		}
		total += int64(len(b))
		return len(b), nil
	})
	if err := writeRandom(t.Context(), count, req.Size); err != nil || total != req.Size {
		t.Fatalf("streamed %d bytes, %v", total, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	stop := randomTestWriter(func(b []byte) (int, error) {
		calls++
		cancel()
		return len(b), nil
	})
	if err := writeRandom(ctx, stop, req.Size); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancellation: %d writes, %v", calls, err)
	}
	short := randomTestWriter(func(b []byte) (int, error) { return len(b) - 1, nil })
	if err := writeRandom(t.Context(), short, 9); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write: %v", err)
	}
}

func TestRandomPhysicalRequiresStationApproval(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 23)
	dir := t.TempDir()
	req := RandomRequest{Physical: true, Size: 512, Output: filepath.Join(dir, "new.spbundle"),
		Review: filepath.Join(dir, "review.json"), Assessment: filepath.Join(dir, "assessment.txt")}
	put := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Structurally invalid on every device. Never authorize hardware sampling.
	put(req.Review, `{}`)
	put(req.Assessment, "synthetic")
	preview := previewRandom(t, req, "物理材料", "512", "目录", req.Review, req.Assessment, "不回退")
	for _, size := range []int64{1, 513, (1 << 40) + 512} {
		edited := req
		edited.Size = size
		if _, err := RunRandom(t.Context(), edited, [32]byte{}); err == nil {
			t.Errorf("accepted physical size %d", size)
		}
	}
	for _, change := range []struct{ path, before, after string }{
		{req.Review, `{}`, `[]`}, {req.Assessment, "synthetic", "SYNTHETIC"},
	} {
		put(change.path, change.after)
		if _, err := RunRandom(t.Context(), req, preview.Token); err == nil || !strings.Contains(err.Error(), "重新预览") {
			t.Fatalf("changed file did not invalidate confirmation: %v", err)
		}
		put(change.path, change.before)
	}
	if res, err := RunRandom(t.Context(), req, preview.Token); err == nil || res != (RandomResult{}) || !strings.Contains(err.Error(), "物理材料生成失败") {
		t.Fatalf("expected rejection by station, got %+v, %v", res, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("unexpected fallback or partial output: %v, %v", entries, err)
	}
}

func TestRandomHardwareInfo(t *testing.T) {
	if info := HardwareInfo(); !strings.Contains(info, "虚拟化") || !strings.Contains(info, "支持") || !strings.Contains(info, "不能证明熵质量") {
		t.Fatalf("incomplete hardware report: %q", info)
	}
	d := entropy.Device{Vendor: "GenuineIntel", Signature: 123, RDSEED: true}
	if s := hardwareInfo(d); d.Supported() && (!strings.Contains(s, "独立评估") || !strings.Contains(s, "不能证明是裸机")) {
		t.Fatalf("unqualified hardware claim: %q", s)
	}
	d.Hypervisor = true
	if s := hardwareInfo(d); !strings.Contains(s, "虚拟化已报告") || !strings.Contains(s, "禁止生成") {
		t.Fatalf("reported hypervisor: %q", s)
	}
	d.Hypervisor, d.Signature = false, 0
	if !strings.Contains(hardwareInfo(d), "禁止生成") || !strings.Contains(hardwareInfo(entropy.Device{}), "不支持") {
		t.Fatal("missing device information must not indicate eligibility")
	}
}

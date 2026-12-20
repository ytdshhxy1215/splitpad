package desktop_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/carrier"
	"github.com/ytdshhxy1215/splitpad/internal/desktop"
)

func pngImage(t *testing.T, shade byte) []byte {
	t.Helper()
	im := image.NewGray(image.Rect(0, 0, 64, 64))
	im.Pix[0] = shade
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func pngPreview(t *testing.T, req desktop.PNGRequest) desktop.PNGResult {
	t.Helper()
	dir := filepath.Dir(req.Output)
	before := tree(t, dir)
	preview, err := desktop.RunPNG(req, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(before, tree(t, dir)) || preview.Token == [32]byte{} || preview.Capacity != 1496 {
		t.Fatal("preview wrote files or returned incorrect token/capacity")
	}
	for _, want := range []string{"容量", "1496", fmt.Sprint(preview.Size), "重压缩", req.Image, req.Output} {
		if !strings.Contains(preview.Confirm, want) {
			t.Fatalf("confirmation missing %q", want)
		}
	}
	return preview
}

func pngCommit(t *testing.T, req desktop.PNGRequest, size int) {
	t.Helper()
	plan := pngPreview(t, req)
	result, err := desktop.RunPNG(req, plan.Token)
	if err != nil || plan.Size != int64(size) || result != (desktop.PNGResult{Size: plan.Size, Capacity: plan.Capacity}) {
		t.Fatalf("confirmation: %+v, %v", result, err)
	}
}

func TestPNGDesktopSplitpad(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			a, b := newSites(t)
			pair(t, a, b, 4096)
			path := func(name string) string { return filepath.Join(a.root, name) }
			source := write(t, path("source"), []byte("private test\x00\xff"))
			ciphertext := path("sealed")
			if _, err := a.SealFile(source, ciphertext, stream); err != nil {
				t.Fatal(err)
			}
			original := read(t, ciphertext)
			imagePath := write(t, path("图片.png"), pngImage(t, 0))
			embed := desktop.PNGRequest{Image: imagePath, Input: ciphertext, Output: path("送出.png")}
			extract := desktop.PNGRequest{Extract: true, Image: embed.Output, Output: path("提取")}
			before := tree(t, a.root)
			pngCommit(t, embed, len(original))
			pngCommit(t, extract, len(original))
			after := tree(t, a.root)
			delete(after, embed.Output)
			delete(after, extract.Output)
			if !maps.Equal(before, after) || !bytes.Equal(original, read(t, extract.Output)) {
				t.Fatal("unexpected changes to ciphertext, image or station files")
			}
			if _, err := b.OpenFile(extract.Output, path("received"), false); err != nil || !bytes.Equal(read(t, source), read(t, path("received"))) {
				t.Fatalf("recipient validation failed: %v", err)
			}
		})
	}
}

func pngRequest(t *testing.T) desktop.PNGRequest {
	t.Helper()
	dir := t.TempDir()
	field := strings.Repeat("A", 43)
	data := "age-encryption.org/v1\n-> X25519 " + field + "\n" + field + "\n--- " + field + "\n" + strings.Repeat("\xff", 32)
	return desktop.PNGRequest{
		Image:  write(t, filepath.Join(dir, "cover.png"), pngImage(t, 0)),
		Input:  write(t, filepath.Join(dir, "encrypted.age"), []byte(data)),
		Output: filepath.Join(dir, "embedded.png"),
	}
}

func pngReject(t *testing.T, dir string, req desktop.PNGRequest, token [32]byte) {
	t.Helper()
	before := tree(t, dir)
	result, err := desktop.RunPNG(req, token)
	if err == nil || result != (desktop.PNGResult{}) || !maps.Equal(before, tree(t, dir)) || strings.Contains(err.Error(), "private test") {
		t.Fatalf("rejection leaked output or changed files: %+v, %v", result, err)
	}
}

func TestPNGDesktopConfirmation(t *testing.T) {
	req := pngRequest(t)
	dir := filepath.Dir(req.Output)
	plan := pngPreview(t, req)
	changed := req
	changed.Output += ".other"
	pngReject(t, dir, changed, plan.Token)
	changed = req
	changed.Input = write(t, req.Input+".copy", read(t, req.Input))
	pngReject(t, dir, changed, plan.Token)
	ciphertext := read(t, req.Input)
	ciphertext[len(ciphertext)-1] ^= 1
	write(t, req.Input, ciphertext)
	pngReject(t, dir, req, plan.Token)
	ciphertext[len(ciphertext)-1] ^= 1
	write(t, req.Input, ciphertext)
	write(t, req.Image, pngImage(t, 42))
	pngReject(t, dir, req, plan.Token)
	pngCommit(t, req, len(ciphertext))
	pngReject(t, dir, req, plan.Token)
	extract := desktop.PNGRequest{Extract: true, Image: req.Output, Output: req.Output + ".age"}
	review := pngPreview(t, extract)
	pngReject(t, dir, extract, plan.Token)
	// Another file appeared after preview. It must remain untouched.
	write(t, extract.Output, []byte("winner"))
	pngReject(t, dir, extract, review.Token)
	extract.Output += ".new"
	pngCommit(t, extract, len(ciphertext))
	if !bytes.Equal(read(t, extract.Output), ciphertext) {
		t.Fatal("binary age file changed")
	}
	// Damage one payload bit while keeping the PNG itself valid.
	im, err := png.Decode(bytes.NewReader(read(t, req.Output)))
	if err != nil {
		t.Fatal(err)
	}
	im.(*image.RGBA).Pix[4*300] ^= 1
	var damaged bytes.Buffer
	if err := png.Encode(&damaged, im); err != nil {
		t.Fatal(err)
	}
	write(t, req.Output, damaged.Bytes())
	extract.Output += ".damaged"
	pngReject(t, dir, extract, [32]byte{})
}

func TestPNGDesktopRejectInputs(t *testing.T) {
	req := pngRequest(t)
	dir := filepath.Dir(req.Output)
	for _, edit := range []func(*desktop.PNGRequest){
		func(r *desktop.PNGRequest) { r.Image = "relative.png" },
		func(r *desktop.PNGRequest) { r.Input = "" },
		func(r *desktop.PNGRequest) { r.Output = "relative" },
		func(r *desktop.PNGRequest) { r.Input = dir },
		func(r *desktop.PNGRequest) { r.Image = r.Input },
		func(r *desktop.PNGRequest) { r.Output = r.Image },
		func(r *desktop.PNGRequest) { r.Output = r.Input },
		func(r *desktop.PNGRequest) { r.Extract = true },
		func(r *desktop.PNGRequest) { r.Output = filepath.Join(dir, "missing", "out") },
	} {
		changed := req
		edit(&changed)
		pngReject(t, dir, changed, [32]byte{})
	}
	write(t, req.Input, []byte("private test"))
	pngReject(t, dir, req, [32]byte{})
	write(t, req.Input, make([]byte, 1497))
	if _, err := desktop.RunPNG(req, [32]byte{}); err == nil || !strings.Contains(err.Error(), "1496") {
		t.Fatal("missing usable capacity on overflow")
	}
	if err := os.Truncate(req.Image, carrier.MaxPNGBytes+1); err != nil {
		t.Fatal(err)
	}
	if res, err := desktop.RunPNG(req, [32]byte{}); err == nil || !strings.Contains(err.Error(), "64 MiB") || res != (desktop.PNGResult{}) {
		t.Fatalf("expected image file size limit, got %v", err)
	}
}

func TestPNGConcurrentPublish(t *testing.T) {
	req := pngRequest(t)
	plan := pngPreview(t, req)
	start := make(chan struct{})
	results := make(chan error, 4)
	for range cap(results) {
		go func() {
			<-start
			_, err := desktop.RunPNG(req, plan.Token)
			results <- err
		}()
	}
	close(start)
	success := 0
	for range cap(results) {
		if <-results == nil {
			success++
		}
	}
	files, err := os.ReadDir(filepath.Dir(req.Output))
	if err != nil || success != 1 || len(files) != 3 {
		t.Fatalf("published %d times, %d files including inputs: %v", success, len(files), err)
	}
	p, err := carrier.DecodePNG(read(t, req.Output))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.Extract(); err != nil || !bytes.Equal(got, read(t, req.Input)) {
		t.Fatalf("incomplete output: %v", err)
	}
}

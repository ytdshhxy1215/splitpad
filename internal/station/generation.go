package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ytdshhxy1215/splitpad/internal/entropy"
)

// A local configuration gate, NOT a certificate checker. The operator must
// have assessed this device, firmware and acquisition path outside Splitpad.
type review struct {
	Format    string `json:"format"`
	Signature string `json:"cpuid_signature"`
	Source    string `json:"source"`
	BareMetal bool   `json:"bare_metal_confirmed"`
	Evidence  string `json:"assessment_sha256"`
}

func approve(d entropy.Device, record []byte) error {
	if !d.Supported() || d.Signature == 0 || d.Hypervisor {
		return errors.New("retention disabled: require supported Intel RDSEED without a reported hypervisor")
	}
	var r review
	if err := canonicalJSON(record, &r); err != nil {
		return err
	}
	if r.Format != "splitpad/review/1" || r.Signature != fmt.Sprintf("%08x", d.Signature) || r.Source != rdseedSource || !r.BareMetal || !validHex(r.Evidence, 64) {
		return errors.New("missing or mismatched operator review")
	}
	return nil
}

// The operator supplies both the review and its referenced assessment. They
// remain local, and are not included in exchanges or in the generation bundle.
func checkEvidence(record []byte, path string) error {
	var r review
	if err := canonicalJSON(record, &r); err != nil {
		return err
	}
	f, err := regular(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, (64<<20)+1))
	if err != nil || n == 0 || n > 64<<20 || hex.EncodeToString(h.Sum(nil)) != r.Evidence {
		return errors.New("assessment absent, oversized or inconsistent with review")
	}
	return nil
}

func validGenerationSize(n int64) bool { return n >= 512 && n%512 == 0 && n <= 1<<40 }

type sampler interface {
	io.Reader
	Retries() uint64
}

type SampleStats struct {
	Bytes   int64
	Retries uint64
	Elapsed time.Duration
}

// Generate has exactly one production source. There is no reader flag, software
// fallback, or command that can retain data from the diagnostic path.
func Generate(ctx context.Context, dir string, n int64, reviewPath, assessmentPath string) (SampleStats, error) {
	if !validGenerationSize(n) {
		return SampleStats{}, errors.New("generation size must be a positive multiple of 512 bytes, up to 1 TiB")
	}
	d := entropy.Probe()
	record, err := ReadBounded(reviewPath, maxRecord)
	if err != nil {
		return SampleStats{}, err
	}
	if err := approve(d, record); err != nil {
		return SampleStats{}, err
	}
	if err := checkEvidence(record, assessmentPath); err != nil {
		return SampleStats{}, err
	}
	src, err := entropy.OpenReviewed(ctx, d)
	if err != nil {
		return SampleStats{}, err
	}
	if entropy.Probe() != d {
		return SampleStats{}, errors.New("device changed after review")
	}
	receipt := sourceRecord{Format: recordVersion, Source: rdseedSource, Bytes: n, Signature: fmt.Sprintf("%08x", d.Signature), Review: privateSHA256(record)}
	return collect(ctx, dir, receipt, src, func() bool { return entropy.Probe() == d })
}

// capture enforces full reads and checks for terminal errors even when a
// reader returns the requested byte count AND an error. Never persist a prefix
// of a failed attempt as an eligible source.
func capture(ctx context.Context, src sampler, dst io.Writer, n int64, deviceOK func() bool) (SampleStats, error) {
	var stats SampleStats
	buf := make([]byte, 64<<10)
	defer clear(buf)
	start := time.Now()
	for stats.Bytes < n {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		if !deviceOK() {
			return stats, errors.New("sampling environment changed")
		}
		chunk := buf[:min(int64(len(buf)), n-stats.Bytes)]
		got, err := src.Read(chunk)
		if err != nil {
			return stats, err
		}
		if got != len(chunk) {
			return stats, io.ErrUnexpectedEOF
		}
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		written, err := dst.Write(chunk)
		if err != nil {
			return stats, err
		}
		if written != len(chunk) {
			return stats, io.ErrShortWrite
		}
		stats.Bytes += int64(written)
	}
	stats.Elapsed = time.Since(start)
	stats.Retries = src.Retries()
	if !deviceOK() {
		return stats, errors.New("sampling environment changed")
	}
	return stats, ctx.Err()
}

// Benchmark discards everything. A throughput estimate is not a qualification.
func Benchmark(ctx context.Context, n int64) (SampleStats, error) {
	if n < 4096 || n > 1<<30 || n%8 != 0 {
		return SampleStats{}, errors.New("benchmark requires 4096..1073741824 bytes in whole words")
	}
	d := entropy.Probe()
	src, err := entropy.Open(ctx)
	if err != nil {
		return SampleStats{}, err
	}
	return capture(ctx, src, io.Discard, n, func() bool { return entropy.Probe() == d })
}

func collect(ctx context.Context, dir string, r sourceRecord, src sampler, deviceOK func() bool) (SampleStats, error) {
	if err := ctx.Err(); err != nil {
		return SampleStats{}, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return SampleStats{}, err
	}
	f, err := os.CreateTemp(dir, ".splitpad-generating-")
	if err != nil {
		return SampleStats{}, err
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	stats, err := capture(ctx, src, io.MultiWriter(f, h), r.Bytes, deviceOK)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return stats, errors.Join(err, closeErr)
	}
	r.Digest = hex.EncodeToString(h.Sum(nil))
	r.Created = time.Now().UTC()
	r.Retries = stats.Retries
	r.Guard = "adjacent64-pass"
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return stats, err
	}
	if _, err = parseSource(b); err != nil {
		return stats, err
	}
	if err = ctx.Err(); err != nil {
		return stats, err
	}
	// Only the complete data link makes this bundle importable. A crash
	// before that point leaves at most private metadata and a staging file.
	if err = Publish(filepath.Join(dir, sourceName), b); err != nil {
		return stats, err
	}
	if err = ctx.Err(); err != nil {
		return stats, err
	}
	if !deviceOK() {
		return stats, errors.New("device changed before publish")
	}
	return stats, os.Link(f.Name(), filepath.Join(dir, bundleData))
}

// Package entropy reads Intel RDSEED without a fallback. It checks instruction
// availability and guards against adjacent repeats, not entropy quality. Callers
// must discard diagnostic output and independently authorize any retention.
package entropy

import (
	"context"
	"encoding/binary"
	"errors"
	"sync"
	"sync/atomic"
)

// Device describes what CPUID reports, not an attestation of bare metal.
type Device struct {
	Vendor             string
	Signature          uint32
	RDSEED, Hypervisor bool
}

// Supported permits a discard-only diagnostic, including on a hypervisor.
func (d Device) Supported() bool {
	return platformSupported && d.Vendor == "GenuineIntel" && d.RDSEED
}

// Open probes again without sampling. Retention requires a separate bare-metal
// check and external review by the caller. A hypervisor permits diagnostics only.
func Open(ctx context.Context) (*Reader, error) {
	return openDevice(ctx, Probe(), nil)
}

// OpenReviewed re-probes and requires the exact reviewed physical-device
// report. The caller is still responsible for checking the external evidence.
func OpenReviewed(ctx context.Context, reviewed Device) (*Reader, error) {
	return openDevice(ctx, Probe(), &reviewed)
}

func openDevice(ctx context.Context, current Device, reviewed *Device) (*Reader, error) {
	if ctx == nil {
		return nil, errors.New("entropy: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if reviewed != nil && (current != *reviewed || current.Hypervisor || current.Signature == 0) {
		return nil, errors.New("entropy: physical sampling device differs from review")
	}
	if !current.Supported() {
		return nil, errors.New("entropy: unsupported platform or CPU; require GenuineIntel RDSEED on linux/windows/darwin amd64")
	}
	return newReader(ctx, rdseed), nil
}

// Reader serializes reads from one sampling stream. Do not copy it.
type Reader struct {
	mu        sync.Mutex
	ctx       context.Context
	sample    func() (uint64, bool)
	retries   atomic.Uint64
	last      uint64
	haveLast  bool
	remaining int // unread suffix of last, in little-endian order
	err       error
}

// sample makes exactly one attempt. Only its carry flag indicates success.
func newReader(ctx context.Context, sample func() (uint64, bool)) *Reader {
	return &Reader{ctx: ctx, sample: sample}
}

// Retries counts additional attempts after the first attempt for each word.
func (r *Reader) Retries() uint64 { return r.retries.Load() }

const maxRetries = 1024

func (r *Reader) nextWord() error {
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			pause()
			if err := r.ctx.Err(); err != nil {
				return err
			}
			r.retries.Add(1)
		}
		word, ok := r.sample()
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if !ok {
			continue
		}
		// A conservative misuse sentinel, not a statistical health assessment.
		if r.haveLast && word == r.last {
			return errors.New("entropy: repeated consecutive RDSEED word")
		}
		r.last, r.haveLast, r.remaining = word, true, 8
		return nil
	}
	return errors.New("entropy: RDSEED timeout (retry limit reached)")
}

// Read fills p in little-endian order. On failure it returns the prefix already
// copied and a terminal error; the caller must discard the failed acquisition.
func (r *Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return 0, r.err
	}
	if r.ctx == nil || r.sample == nil {
		return 0, errors.New("entropy: uninitialized reader")
	}
	n := 0
	for n < len(p) {
		// Cancellation also invalidates any suffix buffered by an earlier Read.
		r.err = r.ctx.Err()
		if r.err == nil && r.remaining == 0 {
			r.err = r.nextWord()
		}
		if r.err != nil {
			r.last, r.remaining = 0, 0
			return n, r.err
		}
		var buf [8]byte
		binary.LittleEndian.PutUint64(buf[:], r.last)
		used := copy(p[n:], buf[8-r.remaining:])
		r.remaining -= used
		n += used
	}
	return n, nil
}

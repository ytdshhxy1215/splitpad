package station

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/ytdshhxy1215/splitpad/internal/wire"
)

// Plan is a snapshot, not a reservation or a claim of entropy quality.
type Plan struct {
	Format              string
	ContentBytes        int64
	Cost, EnvelopeBytes uint64
}

func planSize(size int64, forceStream bool) (Plan, error) {
	if size < 0 || size > wire.MaxStreamContent {
		return Plan{}, errors.New("input outside supported range (0..1 TiB)")
	}
	if !forceStream && size <= wire.MaxContent {
		cost, err := wire.Cost(int(size))
		if err != nil {
			return Plan{}, err
		}
		return Plan{Format: "SP01", ContentBytes: size, Cost: cost, EnvelopeBytes: 94 + cost}, nil
	}
	cost, err := wire.StreamCost(size)
	if err != nil {
		return Plan{}, err
	}
	return Plan{Format: "SP02", ContentBytes: size, Cost: cost, EnvelopeBytes: streamSize(cost)}, nil
}

// Tink AES256-GCM-HKDF: 40-byte stream header in segment 0; each
// 1 MiB segment includes a 16-byte tag. SP02 has a separate five-byte header.
func streamSize(cost uint64) uint64 {
	const payload = (1 << 20) - 16
	total := 40 + 49 + cost
	return 5 + total + 16*((total+payload-1)/payload)
}

func planForFile(f *os.File, forceStream bool) (Plan, error) {
	info, err := f.Stat()
	if err != nil {
		return Plan{}, err
	}
	return planSize(info.Size(), forceStream)
}

func PlanFile(path string, forceStream bool) (Plan, error) {
	f, err := regular(path)
	if err != nil {
		return Plan{}, err
	}
	defer f.Close()
	return planForFile(f, forceStream)
}

type countWriter struct {
	io.Writer
	n uint64
}

func (w *countWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.n += uint64(n)
	return n, err
}

// SealFile reserves the complete range once. A nonzero returned Cost on
// error is intentional: these bytes must never be recovered for later use.
func (p Profile) SealFile(source, dest string, forceStream bool) (Plan, error) {
	if err := CheckOutput(dest); err != nil {
		return Plan{}, err
	}
	f, err := regular(source)
	if err != nil {
		return Plan{}, err
	}
	defer f.Close()
	plan, err := planForFile(f, forceStream)
	if err != nil {
		return Plan{}, err
	}
	if plan.Format == "SP01" {
		data, err := readBoundedFile(f, wire.MaxContent)
		if err != nil {
			return Plan{}, err
		}
		defer clear(data)
		if int64(len(data)) != plan.ContentBytes {
			return Plan{}, errors.New("input length changed")
		}
		msg, n, err := p.Seal(data)
		if n == 0 {
			return Plan{}, err
		}
		if err != nil {
			return plan, err
		}
		return plan, Publish(dest, msg)
	}
	s, err := p.paired()
	if err != nil {
		return Plan{}, err
	}
	pad, err := s.pad.verified()
	if err != nil {
		return Plan{}, err
	}
	defer pad.Close()
	var reserved Plan
	err = staged(dest, func(w io.Writer) error {
		offset, err := s.ledger.Reserve(plan.Cost)
		if err != nil {
			return fmt.Errorf("stream reservation denied: %w", ledgerError(err))
		}
		reserved = plan
		dst := &countWriter{Writer: w}
		if err := s.endpoint.SealStream(pad, offset, f, plan.ContentBytes, dst); err != nil {
			return err
		}
		if dst.n != plan.EnvelopeBytes {
			return errors.New("unexpected SP02 length")
		}
		return nil
	})
	return reserved, err
}

// Delay opening and scanning the material until the stream authenticated its
// first segment, direction and bounds. Verify the pad only once per open.
type lazyPad struct {
	ref  padRef
	file *os.File
}

func (l *lazyPad) ReadAt(b []byte, off int64) (int, error) {
	if l.file == nil {
		f, err := l.ref.verified()
		if err != nil {
			return 0, err
		}
		l.file = f
	}
	return l.file.ReadAt(b, off)
}
func (l *lazyPad) close() {
	if l.file != nil {
		l.file.Close()
	}
}

// RegisteredError means verification and receive accounting have succeeded,
// but the caller has not received a published file. Retrying is safe.
type RegisteredError struct{ Cause error }

func (e *RegisteredError) Error() string {
	return "receipt already registered; no plaintext published: " + e.Cause.Error()
}
func (e *RegisteredError) Unwrap() error { return e.Cause }
func publishFailure(err error, r Receipt) error {
	if r.Checked {
		return &RegisteredError{Cause: err}
	}
	return err
}

// OpenFile dispatches by authenticated format, never by a filename extension.
// Unknown formats and failures do not fall back to other suites or volumes.
func (p Profile) OpenFile(source, dest string, historyOnly bool) (Receipt, error) {
	if err := CheckOutput(dest); err != nil {
		return Receipt{}, err
	}
	f, err := regular(source)
	if err != nil {
		return Receipt{}, err
	}
	defer f.Close()
	var head [5]byte
	if _, err = f.ReadAt(head[:], 0); err != nil {
		return Receipt{}, err
	}
	switch string(head[:]) {
	case "SP01\x01":
		msg, err := readBoundedFile(f, wire.MaxEnvelope)
		if err != nil {
			return Receipt{}, err
		}
		receipt, err := p.Open(msg, historyOnly)
		if err != nil {
			return Receipt{}, err
		}
		defer clear(receipt.Data)
		if err := Publish(dest, receipt.Data); err != nil {
			return Receipt{}, publishFailure(err, receipt)
		}
		receipt.Data = nil
		return receipt, nil
	case "SP02\x01":
		return p.openLarge(f, dest, historyOnly)
	default:
		return Receipt{}, errors.New("unknown envelope version or suite")
	}
}

func streamInputSize(f *os.File) (int64, error) {
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	maxCost, _ := wire.StreamCost(wire.MaxStreamContent)
	if st.Size() < int64(streamSize(256)) || st.Size() > int64(streamSize(maxCost)) {
		return 0, errors.New("SP02 length outside bounds")
	}
	return st.Size(), nil
}

func (s *session) verifiedPass(f *os.File, size int64, pad *lazyPad, w io.Writer) (wire.Message, [32]byte, error) {
	var digest [32]byte
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return wire.Message{}, digest, err
	}
	h := sha256.New()
	msg, err := s.endpoint.OpenStream(pad, io.TeeReader(f, h), w)
	if err != nil {
		return wire.Message{}, digest, err
	}
	end, err := f.Seek(0, io.SeekCurrent)
	if err != nil || end != size || uint64(end) != streamSize(msg.Length) {
		return wire.Message{}, digest, errors.New("noncanonical or changing stream length")
	}
	var extra [1]byte
	if n, err := f.Read(extra[:]); n != 0 || err != io.EOF {
		return wire.Message{}, digest, errors.New("expected exact stream EOF")
	}
	h.Sum(digest[:0])
	return msg, digest, nil
}

func (p Profile) openLarge(f *os.File, dest string, historyOnly bool) (Receipt, error) {
	size, err := streamInputSize(f)
	if err != nil {
		return Receipt{}, err
	}
	s, err := p.paired()
	if err != nil {
		return Receipt{}, err
	}
	pad := &lazyPad{ref: s.pad}
	defer pad.close()
	// Two passes: verify signature, authenticated EOF and receipt before
	// staging any plaintext. Use the same descriptor and verify again. This
	// trades local reads for not needing an unverified plaintext spool.
	msg, hash, err := s.verifiedPass(f, size, pad, io.Discard)
	if err != nil {
		return Receipt{}, err
	}
	receipt, err := s.accept(msg, hash, historyOnly)
	if err != nil {
		return Receipt{}, err
	}
	err = staged(dest, func(w io.Writer) error {
		_, again, err := s.verifiedPass(f, size, pad, w)
		if err != nil {
			return err
		}
		if again != hash {
			return errors.New("stream changed after verification")
		}
		return nil
	})
	if err != nil {
		return Receipt{}, publishFailure(err, receipt)
	}
	return receipt, nil
}

// ConvertFile hands the compiled-in carrier only streams, never site objects,
// keys or an output path. File visibility is controlled by the caller.
func ConvertFile(src, dst string, convert func(io.Writer, io.Reader) error) error {
	f, err := regular(src)
	if err != nil {
		return err
	}
	defer f.Close()
	return staged(dst, func(w io.Writer) error {
		return convert(struct{ io.Writer }{w}, struct{ io.Reader }{f})
	})
}

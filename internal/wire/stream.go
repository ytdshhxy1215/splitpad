package wire

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"reflect"

	tink "github.com/tink-crypto/tink-go/v2/streamingaead/subtle"
)

const (
	// MaxStreamContent is the largest plaintext in an SP02 envelope.
	MaxStreamContent = int64(1 << 40)

	streamPrefix    = "SP02\x01"
	streamDomain    = "splitpad/SP02/1"
	streamChunkSize = 64 << 10
	streamOverhead  = 8 + ed25519.SignatureSize
)

// StreamCost returns the exact pad reservation for size bytes, including
// the length, Ed25519ph signature and minimal zero padding.
func StreamCost(size int64) (uint64, error) {
	if size < 0 || size > MaxStreamContent {
		return 0, errors.New("wire: invalid stream content length")
	}
	return uint64((size + streamOverhead + blockSize - 1) / blockSize * blockSize), nil
}

func streamAEAD(key []byte) (*tink.AESGCMHKDF, error) {
	ikm, err := hkdf.Key(sha256.New, key, nil, streamDomain+"/stream", 32)
	if err != nil {
		return nil, err
	}
	defer clear(ikm) // Tink copies the key in its constructor.
	return tink.NewAESGCMHKDF(ikm, "SHA256", 32, 1<<20, 0)
}

func streamPrehash(meta []byte, sender, recipient ed25519.PublicKey, size []byte) hash.Hash {
	h := sha512.New()
	h.Write([]byte(streamDomain))
	h.Write(meta)
	h.Write(sender)
	h.Write(recipient)
	h.Write(size)
	return h
}

func missingStreamIO(v any) bool {
	rv := reflect.ValueOf(v)
	return v == nil || (rv.Kind() == reflect.Pointer && rv.IsNil())
}

// ReadFull can discard an error returned with the last requested byte, and
// Tink treats io.ErrUnexpectedEOF as a segment boundary. Keep source errors
// distinct from a clean EOF, even when the reader also returned data.
type streamReader struct {
	src io.Reader
	eof bool
}

func (r *streamReader) Read(p []byte) (int, error) {
	if r.eof {
		return 0, io.EOF
	}
	n, err := r.src.Read(p)
	if n < 0 || n > len(p) {
		return 0, errors.New("wire: invalid stream read count")
	}
	if err == io.EOF {
		r.eof = true
	} else if err != nil {
		return 0, fmt.Errorf("wire: read stream: %w", err)
	} else if n == 0 && len(p) != 0 {
		return 0, io.ErrNoProgress
	}
	return n, err
}

func requireStreamEOF(r io.Reader) error {
	var extra [1]byte
	n, err := r.Read(extra[:])
	if n != 0 || err == nil {
		return errEnvelope
	}
	if err != io.EOF {
		return err
	}
	return nil
}

// Check every write, including the Tink header and the segment emitted by Close.
type streamWriter struct{ dst io.Writer }

func (w streamWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}

// streamPad reads only within a previously validated sender interval. Reuse
// the scratch space rather than allocating a new pad slice for every chunk.
type streamPad struct {
	section *io.SectionReader
	key     [streamChunkSize]byte
}

func (p *streamPad) xor(b []byte) error {
	key := p.key[:len(b)]
	defer clear(key)
	n, err := p.section.Read(key)
	if err != nil && err != io.EOF {
		return fmt.Errorf("wire: read pad: %w", err)
	}
	if n != len(b) {
		return io.ErrUnexpectedEOF
	}
	subtle.XORBytes(b, b, key)
	return nil
}

// SealStream requires a committed StreamCost(size) reservation. Never reclaim
// the interval on failure; discard any partial ciphertext written to dst.
func (e Endpoint) SealStream(pad io.ReaderAt, offset uint64, src io.Reader, size int64, dst io.Writer) error {
	cost, err := StreamCost(size)
	if err != nil {
		return err
	}
	if !e.valid() {
		return errEndpoint
	}
	if missingStreamIO(pad) || missingStreamIO(src) || missingStreamIO(dst) {
		return errors.New("wire: missing stream input or output")
	}
	pos, err := e.position(e.Role, offset, cost)
	if err != nil {
		return err
	}
	var meta [metaSize]byte
	copy(meta[:16], e.BookID[:])
	meta[16] = e.Role
	binary.BigEndian.PutUint64(meta[17:25], offset)
	binary.BigEndian.PutUint64(meta[25:33], cost)
	if _, err := rand.Read(meta[33:]); err != nil {
		return err
	}

	aead, err := streamAEAD(e.SendKey[:])
	if err != nil {
		return err
	}
	out := streamWriter{dst}
	if _, err := out.Write([]byte(streamPrefix)); err != nil {
		return err
	}
	enc, err := aead.NewEncryptingWriter(out, []byte(streamPrefix))
	if err != nil {
		return err
	}
	if _, err := enc.Write(meta[:]); err != nil {
		return err
	}
	mask := streamPad{section: io.NewSectionReader(pad, pos, int64(cost))}
	writeInner := func(b []byte) error {
		if err := mask.xor(b); err != nil {
			return err
		}
		_, err := enc.Write(b)
		return err
	}

	buf := make([]byte, streamChunkSize)
	defer clear(buf)
	binary.BigEndian.PutUint64(buf[:8], uint64(size))
	h := streamPrehash(meta[:], e.Self.Public().(ed25519.PublicKey), e.Peer, buf[:8])
	if err := writeInner(buf[:8]); err != nil {
		return err
	}
	in := &streamReader{src: src}
	for left := size; left > 0; {
		chunk := buf[:min(left, streamChunkSize)]
		if _, err := io.ReadFull(in, chunk); err != nil {
			return err
		}
		h.Write(chunk)
		if err := writeInner(chunk); err != nil {
			return err
		}
		left -= int64(len(chunk))
	}
	if err := requireStreamEOF(in); err != nil {
		return err
	}
	sig, err := e.Self.Sign(nil, h.Sum(nil), &ed25519.Options{Hash: crypto.SHA512})
	if err != nil {
		return err
	}
	defer clear(sig)
	tail := buf[:int64(cost)-8-size]
	copy(tail, sig)
	clear(tail[ed25519.SignatureSize:])
	if err := writeInner(tail); err != nil {
		return err
	}
	return enc.Close()
}

// OpenStream writes unverified content to the caller's private stage. Discard
// it on error; publish only after success and a committed receive ledger update.
// The returned message describes the interval and ID only; Data is nil.
func (e Endpoint) OpenStream(pad io.ReaderAt, src io.Reader, stage io.Writer) (Message, error) {
	if !e.valid() {
		return Message{}, errEndpoint
	}
	if missingStreamIO(pad) || missingStreamIO(src) || missingStreamIO(stage) {
		return Message{}, errors.New("wire: missing stream input or output")
	}
	in := &streamReader{src: src}
	var prefix [len(streamPrefix)]byte
	if _, err := io.ReadFull(in, prefix[:]); err != nil || string(prefix[:]) != streamPrefix {
		return Message{}, errEnvelope
	}
	aead, err := streamAEAD(e.ReceiveKey[:])
	if err != nil {
		return Message{}, err
	}
	dec, err := aead.NewDecryptingReader(in, prefix[:])
	if err != nil {
		return Message{}, errEnvelope
	}
	// Tink authenticates the first segment before releasing any metadata.
	var meta [metaSize]byte
	if _, err := io.ReadFull(dec, meta[:]); err != nil {
		return Message{}, errEnvelope
	}
	sender := meta[16]
	if !bytes.Equal(meta[:16], e.BookID[:]) || (sender != 'A' && sender != 'B') || sender == e.Role {
		return Message{}, errEnvelope
	}
	offset := binary.BigEndian.Uint64(meta[17:25])
	cost := binary.BigEndian.Uint64(meta[25:33])
	maxCost, _ := StreamCost(MaxStreamContent)
	if cost > maxCost || cost%blockSize != 0 {
		return Message{}, errEnvelope
	}
	pos, err := e.position(sender, offset, cost)
	if err != nil {
		return Message{}, errEnvelope
	}
	mask := streamPad{section: io.NewSectionReader(pad, pos, int64(cost))}
	readInner := func(b []byte) error {
		if _, err := io.ReadFull(dec, b); err != nil {
			return errEnvelope
		}
		return mask.xor(b)
	}

	buf := make([]byte, streamChunkSize)
	defer clear(buf)
	if err := readInner(buf[:8]); err != nil {
		return Message{}, err
	}
	size := int64(binary.BigEndian.Uint64(buf[:8]))
	want, err := StreamCost(size)
	if err != nil || want != cost {
		return Message{}, errEnvelope
	}
	h := streamPrehash(meta[:], e.Peer, e.Self.Public().(ed25519.PublicKey), buf[:8])
	out := streamWriter{stage}
	for left := size; left > 0; {
		chunk := buf[:min(left, streamChunkSize)]
		if err := readInner(chunk); err != nil {
			return Message{}, err
		}
		h.Write(chunk)
		if _, err := out.Write(chunk); err != nil {
			return Message{}, err
		}
		left -= int64(len(chunk))
	}
	tail := buf[:int64(cost)-8-size]
	if err := readInner(tail); err != nil {
		return Message{}, err
	}
	// Reading exactly cost bytes is not proof of an authenticated final segment.
	if err := requireStreamEOF(dec); err != nil || !in.eof {
		return Message{}, errEnvelope
	}
	for _, b := range tail[ed25519.SignatureSize:] {
		if b != 0 {
			return Message{}, errEnvelope
		}
	}
	if err := ed25519.VerifyWithOptions(e.Peer, h.Sum(nil), tail[:ed25519.SignatureSize], &ed25519.Options{Hash: crypto.SHA512}); err != nil {
		return Message{}, errEnvelope
	}
	return Message{Offset: offset, Length: cost, ID: [16]byte(meta[33:])}, nil
}

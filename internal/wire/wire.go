// Package wire encodes and verifies SP01 envelopes. Reservation and receive
// history belong to the caller; neither operation here updates a ledger.
package wire

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	prefix        = "SP01\x01" // magic and suite
	signDomain    = "splitpad/SP01/1"
	headerSize    = 4 + 1 + chacha20poly1305.NonceSizeX
	metaSize      = 16 + 1 + 8 + 8 + 16
	overhead      = headerSize + metaSize + chacha20poly1305.Overhead
	blockSize     = 256
	innerOverhead = 4 + ed25519.SignatureSize

	// MaxContent is the largest plaintext in one envelope.
	MaxContent = 8 << 20
	// MaxEnvelope includes the largest padded inner message and all framing.
	MaxEnvelope = overhead + (MaxContent+innerOverhead+blockSize-1)/blockSize*blockSize
)

var (
	errEndpoint = errors.New("wire: invalid endpoint")
	errEnvelope = errors.New("wire: invalid envelope")
)

// Endpoint holds the local identity and the keys of a paired site.
type Endpoint struct {
	BookID              [16]byte
	Role                byte   // 'A' or 'B'
	Capacity            uint64 // bytes in one half of the book
	Self                ed25519.PrivateKey
	Peer                ed25519.PublicKey
	SendKey, ReceiveKey [32]byte
}

// Message identifies the consumed interval relative to the sender's half.
type Message struct {
	Offset, Length uint64
	ID             [16]byte
	Data           []byte
}

// Cost returns the exact number of pad bytes to reserve, including padding.
func Cost(contentLen int) (uint64, error) {
	if contentLen < 0 || contentLen > MaxContent {
		return 0, errors.New("wire: invalid content length")
	}
	return uint64((contentLen + innerOverhead + blockSize - 1) / blockSize * blockSize), nil
}

func (e Endpoint) valid() bool {
	// The entire book must fit in the signed file offset space of ReaderAt.
	return (e.Role == 'A' || e.Role == 'B') && e.Capacity > 0 && e.Capacity <= math.MaxInt64/2 &&
		len(e.Self) == ed25519.PrivateKeySize && len(e.Peer) == ed25519.PublicKeySize
}

// position converts a validated sender role and relative interval to a file offset.
func (e Endpoint) position(sender byte, offset, n uint64) (int64, error) {
	if n == 0 || offset > e.Capacity || n > e.Capacity-offset {
		return 0, errors.New("wire: interval outside sender half")
	}
	if sender == 'B' {
		offset += e.Capacity
	}
	return int64(offset), nil
}

func xorPad(pad io.ReaderAt, pos int64, inner []byte) error {
	reader := reflect.ValueOf(pad)
	if pad == nil || (reader.Kind() == reflect.Pointer && reader.IsNil()) {
		return errors.New("wire: missing pad reader")
	}
	key := make([]byte, len(inner))
	defer clear(key)
	n, err := pad.ReadAt(key, pos)
	// ReaderAt permits EOF alongside a complete final read.
	if err != nil && err != io.EOF {
		return fmt.Errorf("wire: read pad: %w", err)
	}
	if n != len(key) {
		return io.ErrUnexpectedEOF
	}
	subtle.XORBytes(inner, inner, key)
	return nil
}

// framed contains just the big-endian length and data, not the signature or padding.
func signatureInput(meta []byte, sender, recipient ed25519.PublicKey, framed []byte) []byte {
	buf := make([]byte, 0, len(signDomain)+metaSize+2*ed25519.PublicKeySize+len(framed))
	buf = append(buf, signDomain...)
	buf = append(buf, meta...)
	buf = append(buf, sender...)
	buf = append(buf, recipient...)
	return append(buf, framed...)
}

// Seal requires an already committed reservation of Cost(len(content)) bytes.
// The caller must not reclaim the interval even if Seal fails.
func (e Endpoint) Seal(pad io.ReaderAt, offset uint64, content []byte) ([]byte, error) {
	cost, err := Cost(len(content))
	if err != nil {
		return nil, err
	}
	if !e.valid() {
		return nil, errEndpoint
	}
	pos, err := e.position(e.Role, offset, cost)
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.NewX(e.SendKey[:])
	if err != nil {
		return nil, err
	}
	var header [headerSize]byte
	copy(header[:], prefix)
	nonce := header[len(prefix):]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}

	body := make([]byte, metaSize+int(cost))
	defer clear(body)
	meta, inner := body[:metaSize], body[metaSize:]
	copy(meta[:16], e.BookID[:])
	meta[16] = e.Role
	binary.BigEndian.PutUint64(meta[17:25], offset)
	binary.BigEndian.PutUint64(meta[25:33], cost)
	if _, err := rand.Read(meta[33:]); err != nil {
		return nil, err
	}

	end := 4 + len(content)
	binary.BigEndian.PutUint32(inner[:4], uint32(len(content)))
	copy(inner[4:end], content)
	input := signatureInput(meta, e.Self.Public().(ed25519.PublicKey), e.Peer, inner[:end])
	sig, err := e.Self.Sign(nil, input, &ed25519.Options{})
	clear(input)
	if err != nil {
		return nil, err
	}
	copy(inner[end:], sig) // remaining bytes are zero padding
	if err := xorPad(pad, pos, inner); err != nil {
		return nil, err
	}

	out := make([]byte, headerSize, overhead+int(cost))
	copy(out, header[:])
	return aead.Seal(out, nonce, body, header[:]), nil
}

// Open authenticates an inbound envelope before reading any pad bytes. On
// success the caller must still check receive history before delivering Data.
func (e Endpoint) Open(pad io.ReaderAt, envelope []byte) (Message, error) {
	if len(envelope) < overhead+blockSize || len(envelope) > MaxEnvelope || (len(envelope)-overhead)%blockSize != 0 {
		return Message{}, errEnvelope
	}
	header := envelope[:headerSize]
	if string(header[:len(prefix)]) != prefix {
		return Message{}, errEnvelope
	}
	if !e.valid() {
		return Message{}, errEndpoint
	}
	aead, err := chacha20poly1305.NewX(e.ReceiveKey[:])
	if err != nil {
		return Message{}, err
	}
	body, err := aead.Open(nil, header[len(prefix):], envelope[headerSize:], header)
	if err != nil {
		return Message{}, errEnvelope
	}
	defer clear(body)
	meta, inner := body[:metaSize], body[metaSize:]
	sender := meta[16]
	if !bytes.Equal(meta[:16], e.BookID[:]) || (sender != 'A' && sender != 'B') || sender == e.Role {
		return Message{}, errEnvelope
	}
	offset := binary.BigEndian.Uint64(meta[17:25])
	cost := binary.BigEndian.Uint64(meta[25:33])
	if cost != uint64(len(inner)) {
		return Message{}, errEnvelope
	}
	pos, err := e.position(sender, offset, cost)
	if err != nil {
		return Message{}, errEnvelope
	}
	if err := xorPad(pad, pos, inner); err != nil {
		return Message{}, err
	}

	// Exact minimal cost bounds both slices below, even for a forged length.
	size := binary.BigEndian.Uint32(inner[:4])
	if size > MaxContent {
		return Message{}, errEnvelope
	}
	want, err := Cost(int(size))
	if err != nil || want != cost {
		return Message{}, errEnvelope
	}
	end := 4 + int(size)
	sig := inner[end : end+ed25519.SignatureSize]
	for _, b := range inner[end+ed25519.SignatureSize:] {
		if b != 0 {
			return Message{}, errEnvelope
		}
	}
	input := signatureInput(meta, e.Peer, e.Self.Public().(ed25519.PublicKey), inner[:end])
	verified := ed25519.Verify(e.Peer, input, sig)
	clear(input)
	if !verified {
		return Message{}, errEnvelope
	}
	return Message{Offset: offset, Length: cost, ID: [16]byte(meta[33:]), Data: bytes.Clone(inner[4:end])}, nil
}

package wire_test

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"testing"
	"testing/iotest"

	tink "github.com/tink-crypto/tink-go/v2/streamingaead/subtle"
	"github.com/ytdshhxy1215/splitpad/internal/wire"
)

const (
	streamHeader  = "SP02\x01"
	streamSegment = 1 << 20
	// Tink header (40) is part of the first segment. Each segment has a tag.
	firstData = streamSegment - 40 - 16 - 49 - 8
)

func TestStreamCost(t *testing.T) {
	const limit int64 = 1 << 40
	if wire.MaxStreamContent != limit {
		t.Fatalf("MaxStreamContent = %d, want %d", wire.MaxStreamContent, limit)
	}
	for _, tc := range []struct{ size, want int64 }{
		{0, 256}, {1, 256}, {184, 256}, {185, 512}, {440, 512}, {441, 768},
		{1 << 32, 1<<32 + 256}, {limit - 72, limit}, {limit - 71, limit + 256}, {limit, limit + 256},
	} {
		if got, err := wire.StreamCost(tc.size); err != nil || got != uint64(tc.want) {
			t.Errorf("StreamCost(%d) = (%d, %v), want (%d, nil)", tc.size, got, err, tc.want)
		}
	}
	for _, size := range []int64{math.MinInt64, -1, limit + 1, math.MaxInt64} {
		if _, err := wire.StreamCost(size); err == nil {
			t.Errorf("StreamCost(%d) succeeded", size)
		}
	}
}

func sealStream(t *testing.T, from wire.Endpoint, pad []byte, off uint64, data []byte) []byte {
	t.Helper()
	var env bytes.Buffer
	src := iotest.DataErrReader(bytes.NewReader(data))
	if err := from.SealStream(bytes.NewReader(pad), off, src, int64(len(data)), &env); err != nil {
		t.Fatalf("SealStream: %v", err)
	}
	cost := (len(data) + 72 + 255) / 256 * 256
	body := 40 + 49 + cost
	const capacity = streamSegment - 16
	segments := (body + capacity - 1) / capacity
	if want := len(streamHeader) + body + 16*segments; env.Len() != want || !bytes.HasPrefix(env.Bytes(), []byte(streamHeader+"\x28")) {
		t.Fatalf("incorrect SP02 framing: size %d, want %d with SP02 suite 1 and Tink header", env.Len(), want)
	}
	return env.Bytes()
}

func openStream(t *testing.T, to wire.Endpoint, pad, env []byte, off uint64, want []byte) wire.Message {
	t.Helper()
	var stage bytes.Buffer
	m, err := to.OpenStream(bytes.NewReader(pad), iotest.HalfReader(bytes.NewReader(env)), &stage)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	cost := uint64((len(want) + 72 + 255) / 256 * 256)
	if m.Offset != off || m.Length != cost || m.Data != nil || !bytes.Equal(stage.Bytes(), want) {
		t.Fatalf("OpenStream: offset=%d length=%d Data nil=%t staged=%d, want %d/%d/true/%d", m.Offset, m.Length, m.Data == nil, stage.Len(), off, cost, len(want))
	}
	return m
}

func rejectStream(t *testing.T, to wire.Endpoint, pad io.ReaderAt, src io.Reader) {
	t.Helper()
	// Unverified bytes may reach private staging. Never treat them as delivered.
	m, err := to.OpenStream(pad, src, io.Discard)
	if err == nil || m.Data != nil {
		t.Fatalf("invalid OpenStream: err=%v, Data nil=%t", err, m.Data == nil)
	}
}

func TestStreamRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, 184, 185, 440, 441, firstData - 1, firstData, firstData + 1, 2*streamSegment + 37} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			const off = 256
			half := off + (n+72+255)/256*256
			a, b, pad := pair(t, half)
			data := bytes.Repeat([]byte{0, 0x80, 0xff, 1, 2}, n/5+1)[:n]
			var previous [16]byte
			for _, d := range []struct {
				from, to wire.Endpoint
				other    int
			}{{a, b, half}, {b, a, 0}} {
				t.Run(string(d.from.Role), func(t *testing.T) {
					env := sealStream(t, d.from, pad, off, data)
					local := bytes.Clone(pad)
					clear(local[d.other : d.other+half])
					m := openStream(t, d.to, local, env, off, data)
					if m.ID == [16]byte{} || m.ID == previous {
						t.Error("missing or repeated message ID")
					}
					previous = m.ID
					if n == 185 && openStream(t, d.to, pad, env, off, data).ID != m.ID {
						t.Error("message ID changed on reread")
					}
				})
			}
		})
	}
}

func TestStreamFirstSegmentBeforePad(t *testing.T) {
	a, b, pad := pair(t, streamSegment+256)
	env := sealStream(t, a, pad, 0, make([]byte, streamSegment))
	const end = len(streamHeader) + streamSegment
	for _, cut := range []int{0, 4, 5, 44, end - 1, end} {
		t.Run(fmt.Sprintf("truncated-%d", cut), func(t *testing.T) {
			rejectStream(t, b, unreadable{t}, bytes.NewReader(env[:cut]))
		})
	}
	for name, pos := range map[string]int{"magic": 0, "version": 3, "suite": 4, "header": 5, "salt": 6, "body": 45, "first tag": end - 1} {
		t.Run(name, func(t *testing.T) {
			bad := bytes.Clone(env)
			bad[pos] ^= 1
			rejectStream(t, b, unreadable{t}, bytes.NewReader(bad))
		})
	}
	for name, change := range map[string]func(*wire.Endpoint){
		"wrong book":      func(e *wire.Endpoint) { e.BookID[0] ^= 1 },
		"wrong direction": func(e *wire.Endpoint) { e.Role = 'A' },
		"wrong key":       func(e *wire.Endpoint) { e.ReceiveKey[0] ^= 1 },
		"short volume":    func(e *wire.Endpoint) { e.Capacity-- },
	} {
		t.Run(name, func(t *testing.T) {
			wrong := b
			change(&wrong)
			rejectStream(t, wrong, unreadable{t}, bytes.NewReader(env))
		})
	}
}

func TestStreamFinalValidation(t *testing.T) {
	const off = 256
	const n = 2*streamSegment + 37
	a, b, pad := pair(t, off+2*streamSegment+256)
	env := sealStream(t, a, pad, off, bytes.Repeat([]byte{0x71}, n))
	for name, bad := range map[string][]byte{
		"truncated": env[:len(env)-1], "missing last segment": env[:len(streamHeader)+2*streamSegment],
		"trailing byte": append(bytes.Clone(env), 0), "extra segment": append(bytes.Clone(env), env[len(streamHeader):len(streamHeader)+streamSegment]...),
	} {
		t.Run(name, func(t *testing.T) { rejectStream(t, b, bytes.NewReader(pad), bytes.NewReader(bad)) })
	}
	t.Run("last tag", func(t *testing.T) {
		bad := bytes.Clone(env)
		bad[len(bad)-1] ^= 1
		rejectStream(t, b, bytes.NewReader(pad), bytes.NewReader(bad))
	})
	// The Tink stream is intact. Change just one byte of the receiver's
	// synthetic pad, leaving frame length and padding intact for signature checks.
	for name, pos := range map[string]int{
		"oversize": 0, "size": 7, "early content": 8, "last content": 8 + n - 1,
		"signature": 8 + n, "last signature byte": 8 + n + 63, "padding": len(pad)/2 - off - 1,
	} {
		t.Run(name, func(t *testing.T) {
			wrong := bytes.Clone(pad)
			wrong[off+pos] ^= 1
			rejectStream(t, b, bytes.NewReader(wrong), bytes.NewReader(env))
		})
	}
	_, other, _ := pair(t, 256)
	wrong := b
	wrong.Peer = other.Peer
	rejectStream(t, wrong, bytes.NewReader(pad), bytes.NewReader(env))
	wrong = b
	wrong.Self = other.Self
	rejectStream(t, wrong, bytes.NewReader(pad), bytes.NewReader(env))
}

func TestStreamLengthAndIO(t *testing.T) {
	a, b, pad := pair(t, 512)
	const off = 256
	data := []byte("data")
	env := sealStream(t, b, pad, off, data)
	for _, size := range []int64{-1, 0, 3, 5, wire.MaxStreamContent + 1, math.MaxInt64} {
		if err := b.SealStream(bytes.NewReader(pad), off, bytes.NewReader(data), size, io.Discard); err == nil {
			t.Errorf("SealStream accepted size %d for %d bytes", size, len(data))
		}
	}
	for _, offset := range []uint64{257, 512, math.MaxUint64 - 255, math.MaxUint64} {
		if err := b.SealStream(unreadable{t}, offset, bytes.NewReader(data), 4, io.Discard); err == nil {
			t.Errorf("SealStream accepted offset %d", offset)
		}
	}
	short := bytes.NewReader(pad[:len(pad)-1])
	if err := b.SealStream(short, off, bytes.NewReader(data), 4, io.Discard); err == nil {
		t.Error("SealStream ignored short pad")
	}
	rejectStream(t, a, short, bytes.NewReader(env))
	for _, length := range []int{2, len(data)} {
		src := io.MultiReader(bytes.NewReader(data[:length]), iotest.ErrReader(io.ErrClosedPipe))
		if err := b.SealStream(bytes.NewReader(pad), off, src, 4, io.Discard); err == nil {
			t.Errorf("SealStream ignored reader failure after %d bytes", length)
		}
	}
	for _, length := range []int{2, len(env) - 1, len(env)} {
		src := io.MultiReader(bytes.NewReader(env[:length]), iotest.ErrReader(io.ErrClosedPipe))
		rejectStream(t, a, bytes.NewReader(pad), src)
	}
	// A final (n, non-EOF error) must not be mistaken for clean completion.
	terminalError := func(p []byte) io.Reader {
		return iotest.DataErrReader(io.MultiReader(bytes.NewReader(p), iotest.ErrReader(io.ErrUnexpectedEOF)))
	}
	if err := b.SealStream(bytes.NewReader(pad), off, terminalError(data), 4, io.Discard); err == nil {
		t.Error("SealStream ignored error alongside final data")
	}
	rejectStream(t, a, bytes.NewReader(pad), terminalError(env))
	for _, limit := range []int{0, len(env) - 1} {
		dst := streamSink(limit)
		if err := b.SealStream(bytes.NewReader(pad), off, bytes.NewReader(data), 4, &dst); err == nil {
			t.Errorf("SealStream ignored write failure after %d bytes", limit)
		}
	}
	stage := streamSink(len(data) - 1)
	if m, err := a.OpenStream(bytes.NewReader(pad), bytes.NewReader(env), &stage); err == nil || m.Data != nil {
		t.Errorf("OpenStream ignored stage failure: err=%v, Data nil=%t", err, m.Data == nil)
	}
}

type streamSink int

func (left *streamSink) Write(p []byte) (int, error) {
	if len(p) > int(*left) {
		n := int(*left)
		*left = 0
		return n, io.ErrClosedPipe
	}
	*left -= streamSink(len(p))
	return len(p), nil
}

// Construct inbound fixtures without SealStream or StreamCost. The malformed
// bodies still have complete Tink streams, so truncated/extra plaintext is
// distinct from a truncated/extended ciphertext.
func TestStreamInteroperability(t *testing.T) {
	const off = 256
	const domain = "splitpad/SP02/1"
	const cost = streamSegment
	a, b, pad := pair(t, off+cost+256)
	key, err := hkdf.Key(sha256.New, a.SendKey[:], nil, domain+"/stream", 32)
	if err != nil {
		t.Fatal(err)
	}
	box, err := tink.NewAESGCMHKDF(key, "SHA256", 32, streamSegment, 0)
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte{0x93}, firstData-1)
	id := [16]byte{1, 2, 3, 15: 0xff}
	fixture := func(t *testing.T, reserved, bodyLen int, aad string) []byte {
		t.Helper()
		meta := append([]byte{}, a.BookID[:]...)
		meta = append(meta, 'A')
		meta = binary.BigEndian.AppendUint64(meta, off)
		meta = binary.BigEndian.AppendUint64(meta, uint64(reserved))
		meta = append(meta, id[:]...)
		frame := binary.BigEndian.AppendUint64(nil, uint64(len(data)))
		frame = append(frame, data...)
		input := bytes.Join([][]byte{[]byte(domain), meta, b.Peer, a.Peer, frame}, nil)
		digest := sha512.Sum512(input)
		sig, err := a.Self.Sign(nil, digest[:], &ed25519.Options{Hash: crypto.SHA512})
		if err != nil {
			t.Fatal(err)
		}
		inner := make([]byte, bodyLen)
		copy(inner, append(frame, sig...))
		for i := range inner {
			inner[i] ^= pad[off+i]
		}
		var env bytes.Buffer
		env.WriteString(streamHeader)
		w, err := box.NewEncryptingWriter(&env, []byte(aad))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(append(meta, inner...)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return env.Bytes()
	}
	env := fixture(t, cost, cost, streamHeader)
	if got := openStream(t, b, pad, env, off, data); got.ID != id {
		t.Error("message ID differs from metadata")
	}
	t.Run("wrong AAD", func(t *testing.T) {
		rejectStream(t, b, unreadable{t}, bytes.NewReader(fixture(t, cost, cost, "SP02\x02")))
	})
	for _, tc := range []struct {
		name              string
		reserved, bodyLen int
	}{
		{"short body", cost, cost - 1},
		{"extra byte", cost, cost + 1},
		{"nonminimal cost", cost + 256, cost + 256},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := fixture(t, tc.reserved, tc.bodyLen, streamHeader)
			rejectStream(t, b, bytes.NewReader(pad), bytes.NewReader(bad))
		})
	}
}

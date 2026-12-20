package wire_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"math"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/wire"
)

const overhead = 29 + 49 + 16 // SP01 public header, metadata, authentication tag

func pair(t *testing.T, half int) (wire.Endpoint, wire.Endpoint, []byte) {
	t.Helper()
	pubA, privA, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB, privB, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := wire.Endpoint{Role: 'A', Capacity: uint64(half), Self: privA, Peer: pubB}
	rand.Read(a.BookID[:])
	rand.Read(a.SendKey[:])
	rand.Read(a.ReceiveKey[:])
	b := wire.Endpoint{Role: 'B', Capacity: a.Capacity, Self: privB, Peer: pubA,
		BookID: a.BookID, SendKey: a.ReceiveKey, ReceiveKey: a.SendKey}
	pad := make([]byte, 2*half)
	rand.Read(pad)
	return a, b, pad
}

func seal(t *testing.T, from wire.Endpoint, pad []byte, off uint64, data []byte) []byte {
	t.Helper()
	env, err := from.Seal(bytes.NewReader(pad), off, data)
	if err != nil {
		t.Fatalf("Seal at %d: %v", off, err)
	}
	cost, err := wire.Cost(len(data))
	if err != nil || uint64(len(env)) != overhead+cost {
		t.Fatalf("unexpected envelope size %d for cost (%d, %v)", len(env), cost, err)
	}
	if string(env[:5]) != "SP01\x01" {
		t.Fatal("incorrect SP01 header")
	}
	return env
}

func open(t *testing.T, to wire.Endpoint, pad, env []byte, off uint64, want []byte) wire.Message {
	t.Helper()
	m, err := to.Open(bytes.NewReader(pad), env)
	if err != nil {
		t.Fatalf("Open at %d: %v", off, err)
	}
	if m.Offset != off || m.Length != uint64(len(env)-overhead) || !bytes.Equal(m.Data, want) {
		t.Fatalf("unexpected message: offset=%d length=%d content size=%d", m.Offset, m.Length, len(m.Data))
	}
	return m
}

func rejectOpen(t *testing.T, to wire.Endpoint, pad io.ReaderAt, env []byte) {
	t.Helper()
	m, err := to.Open(pad, env)
	if err == nil || len(m.Data) != 0 {
		t.Fatalf("invalid Open: err=%v, returned %d content bytes", err, len(m.Data))
	}
}

func rejectSeal(t *testing.T, from wire.Endpoint, pad io.ReaderAt, off uint64, data []byte) {
	t.Helper()
	env, err := from.Seal(pad, off, data)
	if err == nil || len(env) != 0 {
		t.Fatalf("invalid Seal: err=%v, returned %d envelope bytes", err, len(env))
	}
}

// Used only where the contract requires rejection before any material is read.
type unreadable struct{ t *testing.T }

func (u unreadable) ReadAt([]byte, int64) (int, error) {
	u.t.Error("unexpected material read")
	return 0, io.ErrUnexpectedEOF
}

func TestCostBoundaries(t *testing.T) {
	const limit = 8 << 20
	if wire.MaxContent != limit || wire.MaxEnvelope != limit+256+overhead {
		t.Fatalf("unexpected limits: content=%d envelope=%d", wire.MaxContent, wire.MaxEnvelope)
	}
	for _, tc := range []struct {
		n    int
		want uint64
	}{
		{0, 256}, {1, 256}, {188, 256}, {189, 512}, {444, 512}, {445, 768},
		{limit - 68, limit}, {limit - 67, limit + 256}, {limit, limit + 256},
	} {
		if got, err := wire.Cost(tc.n); err != nil || got != tc.want {
			t.Errorf("Cost(%d) = (%d, %v), want (%d, nil)", tc.n, got, err, tc.want)
		}
	}
	for _, n := range []int{math.MinInt, -1, limit + 1, math.MaxInt} {
		if _, err := wire.Cost(n); err == nil {
			t.Errorf("Cost(%d) succeeded", n)
		}
	}
}

func TestBidirectionalOutOfOrderAndReread(t *testing.T) {
	const half = 1024
	a, b, pad := pair(t, half)
	for _, dir := range []struct {
		from, to wire.Endpoint
		base     int
	}{{a, b, 0}, {b, a, half}} {
		t.Run(string(dir.from.Role), func(t *testing.T) {
			first := bytes.Repeat([]byte{0, 0xff}, 94)
			last := bytes.Repeat([]byte{0x55}, 189)
			early := seal(t, dir.from, pad, 0, first)
			empty := seal(t, dir.from, pad, 256, nil)
			late := seal(t, dir.from, pad, 512, last)
			// Only the sender's half is required, including its final byte.
			local := bytes.Clone(pad)
			rand.Read(local[half-dir.base : 2*half-dir.base])
			m := open(t, dir.to, local, late, 512, last)
			open(t, dir.to, local, empty, 256, nil)
			n := open(t, dir.to, local, early, 0, first)
			if n.ID == m.ID || bytes.Equal(early[5:29], late[5:29]) {
				t.Error("distinct messages reused an ID or nonce")
			}
			m.Data[0] ^= 1
			if again := open(t, dir.to, pad, late, 512, last); again.ID != m.ID {
				t.Error("message ID changed on reread")
			}
			rejectOpen(t, dir.to, bytes.NewReader(pad[:dir.base+half-1]), late)
		})
	}
}

func TestEndpointAndMaterialMismatch(t *testing.T) {
	a, b, pad := pair(t, 1024)
	_, other, _ := pair(t, 1024)
	const off = 256
	data := []byte("fixture")
	env := seal(t, a, pad, off, data)
	for name, change := range map[string]func(*wire.Endpoint){
		"book":         func(e *wire.Endpoint) { e.BookID[0] ^= 1 },
		"direction":    func(e *wire.Endpoint) { e.Role = 'A' },
		"unknown role": func(e *wire.Endpoint) { e.Role = 'X' },
		"receive key":  func(e *wire.Endpoint) { e.ReceiveKey[0] ^= 1 },
		"smaller half": func(e *wire.Endpoint) { e.Capacity = off + 255 },
	} {
		t.Run(name, func(t *testing.T) {
			wrong := b
			change(&wrong)
			rejectOpen(t, wrong, unreadable{t}, env)
		})
	}
	t.Run("sender public key", func(t *testing.T) {
		wrong := b
		wrong.Peer = other.Peer
		rejectOpen(t, wrong, bytes.NewReader(pad), env)
	})
	t.Run("recipient identity", func(t *testing.T) {
		wrong := b
		wrong.Self = other.Self
		rejectOpen(t, wrong, bytes.NewReader(pad), env)
	})
	for name, pos := range map[string]int{"content": 4, "signature": 4 + len(data), "padding": 255} {
		t.Run("wrong material at "+name, func(t *testing.T) {
			wrong := bytes.Clone(pad)
			wrong[off+pos] ^= 1
			rejectOpen(t, b, bytes.NewReader(wrong), env)
		})
	}
	open(t, b, pad, env, off, data)
}

func TestRejectInvalidEnvelopeBeforeMaterialRead(t *testing.T) {
	a, b, pad := pair(t, 512)
	env := seal(t, a, pad, 0, []byte("fixture"))
	for _, size := range []int{0, 4, 5, 28, 29, 94, len(env) - 1} {
		t.Run(fmt.Sprintf("truncated-%d", size), func(t *testing.T) {
			rejectOpen(t, b, unreadable{t}, env[:size])
		})
	}
	for name, i := range map[string]int{"magic": 0, "version": 3, "suite": 4, "nonce": 5, "ciphertext": 29, "tag": len(env) - 1} {
		t.Run(name, func(t *testing.T) {
			bad := bytes.Clone(env)
			bad[i] ^= 1
			rejectOpen(t, b, unreadable{t}, bad)
		})
	}
	rejectOpen(t, b, unreadable{t}, append(bytes.Clone(env), 0))
}

func TestSealInvalidRoleRangeAndShortRead(t *testing.T) {
	a, b, pad := pair(t, 512)
	for _, off := range []uint64{257, 512, 513, math.MaxInt64, math.MaxUint64 - 255, math.MaxUint64} {
		rejectSeal(t, b, unreadable{t}, off, nil)
	}
	a.Role = 'X'
	rejectSeal(t, a, unreadable{t}, 0, nil)
	rejectSeal(t, b, bytes.NewReader(pad[:len(pad)-1]), 256, []byte("short read"))
}

func TestMaximumMessage(t *testing.T) {
	const limit = 8 << 20
	a, b, pad := pair(t, limit+256)
	data := make([]byte, limit+1)
	rand.Read(data)
	rejectSeal(t, a, unreadable{t}, 0, data)
	env := seal(t, a, pad, 0, data[:limit])
	if len(env) != int(wire.MaxEnvelope) {
		t.Fatalf("maximum envelope size = %d", len(env))
	}
	open(t, b, pad, env, 0, data[:limit])
	rejectOpen(t, b, unreadable{t}, append(env, 0))
}

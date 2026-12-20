package wire_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"math"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/wire"
	"golang.org/x/crypto/chacha20poly1305"
)

// Generate each inbound fixture independently of Endpoint.Seal. Even the
// noncanonical cases have a matching outer tag, so rejection cannot rely on
// a stale tag. All keys and material belong to this one test case.
type sp01Case struct {
	name                     string
	header                   string
	role                     byte
	offset                   uint64
	cost                     int
	badSignature, badPadding bool
}

func (c sp01Case) envelope(t *testing.T, a wire.Endpoint, pad, data []byte) ([]byte, [16]byte) {
	t.Helper()
	var id [16]byte
	rand.Read(id[:])
	meta := append([]byte{}, a.BookID[:]...)
	meta = append(meta, c.role)
	meta = binary.BigEndian.AppendUint64(meta, c.offset)
	meta = binary.BigEndian.AppendUint64(meta, uint64(c.cost))
	meta = append(meta, id[:]...)

	body := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	body = append(body, data...)
	signed := append([]byte("splitpad/SP01/1"), meta...)
	signed = append(signed, a.Self.Public().(ed25519.PublicKey)...)
	signed = append(signed, a.Peer...)
	signed = append(signed, body...)
	signature := ed25519.Sign(a.Self, signed)
	if c.badSignature {
		signature[0] ^= 1
	}
	inner := make([]byte, c.cost)
	copy(inner, append(body, signature...))
	if c.badPadding {
		inner[len(inner)-1] = 1
	}
	// Out-of-range metadata is rejected before the receiver reads material.
	if c.offset <= a.Capacity && uint64(c.cost) <= a.Capacity-c.offset {
		for i := range inner {
			inner[i] ^= pad[int(c.offset)+i]
		}
	}
	box, err := chacha20poly1305.NewX(a.SendKey[:])
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, box.NonceSize())
	rand.Read(nonce)
	header := append([]byte(c.header), nonce...)
	sealed := box.Seal(nil, nonce, append(meta, inner...), header)
	return append(header, sealed...), id
}

func TestSP01Interoperability(t *testing.T) {
	const header = "SP01\x01"
	data := []byte("independent SP01 fixture")
	for _, tc := range []sp01Case{
		{name: "canonical", header: header, role: 'A', offset: 256, cost: 256},
		{name: "unsupported version", header: "SP02\x01", role: 'A', offset: 256, cost: 256},
		{name: "unsupported suite", header: "SP01\x02", role: 'A', offset: 256, cost: 256},
		{name: "wrong direction", header: header, role: 'B', offset: 256, cost: 256},
		{name: "invalid role", header: header, role: 'X', offset: 256, cost: 256},
		{name: "wrapped interval", header: header, role: 'A', offset: math.MaxUint64 - 1, cost: 256},
		{name: "extra zero block", header: header, role: 'A', offset: 256, cost: 512},
		{name: "unaligned cost", header: header, role: 'A', offset: 256, cost: 255},
		{name: "nonzero padding", header: header, role: 'A', offset: 256, cost: 256, badPadding: true},
		{name: "invalid signature", header: header, role: 'A', offset: 256, cost: 256, badSignature: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b, pad := pair(t, 1024)
			env, id := tc.envelope(t, a, pad, data)
			if tc.name == "canonical" {
				if m := open(t, b, pad, env, tc.offset, data); m.ID != id {
					t.Error("incorrect message ID")
				}
				return
			}
			if tc.role != 'A' || tc.header != header || tc.offset > b.Capacity {
				rejectOpen(t, b, unreadable{t}, env)
				return
			}
			rejectOpen(t, b, bytes.NewReader(pad), env)
		})
	}
}

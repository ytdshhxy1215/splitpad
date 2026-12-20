package station

import (
	"errors"
	"io"
	"os"

	"github.com/ytdshhxy1215/splitpad/internal/wire"
)

// Inspection is a single-volume snapshot, not a reservation or an entropy claim.
// Used and Frozen are meaningful only when Ledger is "ok".
type Inspection struct {
	Volume                         uint32
	Pair, Material, Ledger, Source string
	Used, Capacity                 uint64
	Frozen, SendReady              bool
}

// Inspect checks the original material and the writer ledger independently
// once the pairing is known. Neither check initializes or repairs local state.
func (p Profile) Inspect() Inspection {
	result := Inspection{
		Volume: p.Volume, Pair: "unavailable", Material: "unchecked",
		Ledger: "unchecked", Source: "unavailable",
	}
	s, err := p.paired()
	if err != nil {
		return result
	}
	result.Pair = "ok"
	result.Capacity = s.endpoint.Capacity
	if source, err := p.Provenance(); err == nil {
		if source == rawSource {
			result.Source = rawSource
		} else {
			result.Source = "recorded-unverified"
		}
	}
	result.Material = "unavailable"
	if s.pad.check() == nil {
		result.Material = "ok"
	}
	used, frozen, err := s.ledger.Status()
	if err != nil {
		result.Ledger = "unavailable"
		return result
	}
	result.Ledger = "ok"
	result.Used, result.Frozen = used, frozen
	result.SendReady = result.Material == "ok" && !frozen &&
		used <= result.Capacity && result.Capacity-used >= 256
	return result
}

// Keep paths and local verification details out of the public result.
var errVerifyFile = errors.New("envelope verification failed")

// VerifyFile authenticates a historical inbound envelope without delivering
// plaintext, consulting the ledger or making any replay determination.
func (p Profile) VerifyFile(path string) ([16]byte, error) {
	f, err := regular(path)
	if err != nil {
		return [16]byte{}, errVerifyFile
	}
	defer f.Close()
	var head [5]byte
	if _, err := f.ReadAt(head[:], 0); err != nil {
		return [16]byte{}, errVerifyFile
	}
	// load requires a nonempty registry name even for history-only reads.
	// This local copy only constructs a store; neither branch opens it.
	if p.Registry == "" {
		p.Registry = "."
	}
	switch string(head[:]) {
	case "SP01\x01":
		data, err := readBoundedFile(f, wire.MaxEnvelope)
		if err != nil {
			return [16]byte{}, errVerifyFile
		}
		receipt, err := p.Open(data, true)
		clear(data)
		clear(receipt.Data)
		if err != nil {
			return [16]byte{}, errVerifyFile
		}
		return receipt.ID, nil
	case "SP02\x01":
		return p.verifyStream(f)
	default:
		return [16]byte{}, errVerifyFile
	}
}

// Use exactly the same validation pass as file delivery without staging or
// consulting the ledger. No incoming bytes are ever published by verify.
func (p Profile) verifyStream(f *os.File) ([16]byte, error) {
	n, err := streamInputSize(f)
	if err != nil {
		return [16]byte{}, errVerifyFile
	}
	s, err := p.paired()
	if err != nil {
		return [16]byte{}, errVerifyFile
	}
	pad := &lazyPad{ref: s.pad}
	defer pad.close()
	msg, _, err := s.verifiedPass(f, n, pad, io.Discard)
	if err != nil {
		return [16]byte{}, errVerifyFile
	}
	return msg.ID, nil
}

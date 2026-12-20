package station

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"

	"github.com/ytdshhxy1215/splitpad/internal/wire"
)

func (p Profile) paired() (*session, error) {
	return p.load(nil)
}

type Status struct {
	Frozen          bool
	Role            byte
	PeerFingerprint string
	Used, Capacity  uint64
}

func (p Profile) Status() (Status, error) {
	s, err := p.paired()
	if err != nil {
		return Status{}, err
	}
	return s.status()
}

func (s *session) status() (Status, error) {
	if err := s.pad.check(); err != nil {
		return Status{}, err
	}
	used, frozen, err := s.ledger.Status()
	if err != nil {
		return Status{}, fmt.Errorf("ledger unavailable; sending disabled: %w", ledgerError(err))
	}
	return Status{Frozen: frozen, Role: s.endpoint.Role, PeerFingerprint: fingerprint(s.endpoint.Peer), Used: used, Capacity: s.endpoint.Capacity}, nil
}

// Seal never returns a new envelope unless the reservation is already durable.
// Once Reserve succeeds, even a later failure permanently consumes the range.
func (p Profile) Seal(data []byte) ([]byte, uint64, error) {
	cost, err := wire.Cost(len(data))
	if err != nil {
		return nil, 0, err
	}
	s, err := p.paired()
	if err != nil {
		return nil, 0, err
	}
	pad, err := s.pad.verified()
	if err != nil {
		return nil, 0, err
	}
	defer pad.Close()
	offset, err := s.ledger.Reserve(cost)
	if err != nil {
		return nil, 0, fmt.Errorf("send reservation denied; never reset a ledger: %w", ledgerError(err))
	}
	envelope, err := s.endpoint.Seal(pad, offset, data)
	return envelope, cost, err
}

type Receipt struct {
	Data               []byte
	ID                 [16]byte
	Checked, Duplicate bool
}

// Open authenticates the body and context before committing an inbound record.
// Explicit historical reads neither consult nor recreate a missing ledger.
func (p Profile) Open(envelope []byte, historyOnly bool) (Receipt, error) {
	s, err := p.paired()
	if err != nil {
		return Receipt{}, err
	}
	m, err := s.endpoint.Open(s.pad, envelope)
	if err != nil {
		return Receipt{}, err
	}
	return s.accept(m, sha256.Sum256(envelope), historyOnly)
}

// Both formats share one inbound history and one send freeze per volume.
func (s *session) accept(m wire.Message, digest [32]byte, historyOnly bool) (Receipt, error) {
	var err error
	r := Receipt{ID: m.ID, Data: m.Data}
	if !historyOnly {
		r.Duplicate, err = s.ledger.Observe(m.Offset, m.Length, digest)
		if err != nil {
			clear(m.Data)
			return Receipt{}, fmt.Errorf("receive history rejected delivery: %w", ledgerError(err))
		}
		r.Checked = true
	}
	return r, nil
}

// File errors can contain a private pad fingerprint in the registry path.
func ledgerError(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return fmt.Errorf("registry I/O: %w", pathErr.Err)
	}
	return err
}

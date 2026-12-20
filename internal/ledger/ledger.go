// Package ledger tracks irreversible send allocations and verified inbound
// intervals for a single pairing.
package ledger

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"

	bolt "go.etcd.io/bbolt"
)

var (
	ErrOverlap   = errors.New("ledger: conflicting verified intervals overlap")
	ErrExhausted = errors.New("ledger: insufficient capacity")
	ErrFrozen    = errors.New("ledger: sending frozen after a verified overlap")

	errInvalid   = errors.New("ledger: invalid or inconsistent state")
	errUnchanged = errors.New("ledger: no change to verified history")
)

// Store identifies a dedicated ledger directory, not a database file.
type Store struct {
	Path     string
	Binding  [32]byte
	Capacity uint64
}

// Create is the only operation that can initialize state. Even on failure,
// leave the directory in place: a partial ledger must never be reset here.
func (s Store) Create() error {
	if s.Capacity == 0 {
		return errors.New("ledger: zero capacity")
	}
	if err := os.Mkdir(s.Path, 0700); err != nil {
		return err
	}
	return s.transact(create, nil)
}

// Used reports the send high-water mark, including abandoned allocations.
func (s Store) Used() (uint64, error) {
	used, _, err := s.Status()
	return used, err
}

// Status reads the high-water mark and send freeze in one verified snapshot.
func (s Store) Status() (used uint64, frozen bool, err error) {
	err = s.transact(inspect, func(st *state) error {
		used, frozen = st.next, st.firstConflict != nil
		return nil
	})
	if err != nil {
		return 0, false, err
	}
	return used, frozen, nil
}

// Reserve permanently consumes n bytes before returning the starting offset.
func (s Store) Reserve(n uint64) (uint64, error) {
	var offset uint64
	err := s.transact(update, func(st *state) error {
		if st.firstConflict != nil {
			return ErrFrozen
		}
		if n == 0 {
			return errors.New("ledger: zero-length reservation")
		}
		if n > s.Capacity-st.next {
			return ErrExhausted
		}
		offset = st.next
		st.next += n
		return nil
	})
	if err != nil {
		return 0, err
	}
	return offset, nil
}

func (s Store) validInterval(offset, n uint64) bool {
	return n > 0 && offset <= s.Capacity && n <= s.Capacity-offset
}

// Observe records an already verified envelope. Only an exact match of both
// the half-open interval and the full envelope digest counts as a duplicate.
// A conflict permanently freezes sending without replacing accepted history.
func (s Store) Observe(offset, n uint64, envelopeHash [32]byte) (bool, error) {
	if !s.validInterval(offset, n) {
		return false, errors.New("ledger: invalid inbound interval")
	}
	key := binary.BigEndian.AppendUint64(nil, offset)
	end := offset + n
	value := binary.BigEndian.AppendUint64(nil, end)
	value = append(value, envelopeHash[:]...)

	var duplicate, overlap bool
	err := s.transact(update, func(st *state) error {
		// Big-endian starts sort numerically. Since accepted intervals are
		// disjoint, only the successor and predecessor can conflict.
		c := st.inbox.Cursor()
		k, v := c.Seek(key)
		if k != nil {
			if !validRecord(k, v, s.Capacity) {
				return errInvalid
			}
			if bytes.Equal(k, key) && bytes.Equal(v, value) {
				duplicate = true
				return errUnchanged
			}
			overlap = binary.BigEndian.Uint64(k) < end
			k, v = c.Prev()
		} else {
			k, v = c.Last()
		}
		if k != nil {
			if !validRecord(k, v, s.Capacity) {
				return errInvalid
			}
			overlap = overlap || binary.BigEndian.Uint64(v) > offset
		}
		// The rejected envelope is evidence, never an accepted duplicate.
		// Its range may extend beyond the original accepted interval.
		if first := st.firstConflict; first != nil {
			overlap = overlap || (first.Offset < end && offset < first.Offset+first.Length)
			if overlap {
				return errUnchanged
			}
		}
		if !overlap {
			return st.inbox.Put(key, value)
		}
		st.firstConflict = &conflict{Offset: offset, Length: n, Hash: envelopeHash}
		return nil // returning ErrOverlap here would roll back the freeze
	})
	// Only a clean no-op rollback or a completed commit (including witness
	// sync and close) may report a semantic result. Do not mask I/O failures.
	if err != nil && err != errUnchanged {
		return false, err
	}
	if overlap {
		return false, ErrOverlap
	}
	return duplicate, nil
}

func validRecord(key, value []byte, capacity uint64) bool {
	if len(key) != 8 || len(value) != 8+32 {
		return false
	}
	end := binary.BigEndian.Uint64(value)
	return binary.BigEndian.Uint64(key) < end && end <= capacity
}

type state struct {
	next          uint64
	inbox         *bolt.Bucket
	firstConflict *conflict
}

// The optional, fixed-width header suffix is itself the freeze marker. Old
// readers require an exact base header, so cannot spend from a frozen ledger.
type conflict struct {
	Offset uint64
	Length uint64
	Hash   [32]byte
}

// The base header is also used in the witness hash, which covers the full DB.
func (s Store) header(next uint64) []byte {
	h := binary.BigEndian.AppendUint64(s.Binding[:], s.Capacity)
	return binary.BigEndian.AppendUint64(h, next)
}

func (s Store) readHeader(raw []byte, next uint64) (*conflict, error) {
	base := s.header(next)
	if next > s.Capacity || !bytes.HasPrefix(raw, base) {
		return nil, errors.New("ledger: binding, capacity or high-water mark mismatch")
	}
	suffix := raw[len(base):]
	if len(suffix) == 0 {
		return nil, nil
	}
	var first conflict
	n, err := binary.Decode(suffix, binary.BigEndian, &first)
	if err != nil || n != len(suffix) || !s.validInterval(first.Offset, first.Length) {
		return nil, errInvalid
	}
	return &first, nil
}

func (s Store) apply(tx *bolt.Tx, mode access, next *uint64, op func(*state) error) error {
	bucket := []byte("splitpad/ledger/1")
	header := []byte("header")
	inbox := []byte("inbox")
	if mode == create {
		b, err := tx.CreateBucket(bucket)
		if err != nil {
			return err
		}
		if _, err := b.CreateBucket(inbox); err != nil {
			return err
		}
		return b.Put(header, s.header(0))
	}

	b := tx.Bucket(bucket)
	if b == nil {
		return errInvalid
	}
	first, err := s.readHeader(b.Get(header), *next)
	if err != nil {
		return err
	}
	st := state{next: *next, inbox: b.Bucket(inbox), firstConflict: first}
	if st.inbox == nil {
		return errInvalid
	}
	if err := op(&st); err != nil {
		return err
	}
	if st.firstConflict != nil {
		if st.next != *next {
			return ErrFrozen
		}
		if first != nil {
			return nil // never rewrite the first evidence on later observations
		}
		frozen, err := binary.Append(s.header(*next), binary.BigEndian, *st.firstConflict)
		if err != nil {
			return err
		}
		return b.Put(header, frozen)
	}
	if st.next == *next {
		return nil
	}
	*next = st.next
	return b.Put(header, s.header(*next))
}

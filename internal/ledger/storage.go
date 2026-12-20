package ledger

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"

	bolt "go.etcd.io/bbolt"
)

type access int

const (
	create access = iota
	inspect
	update
)

// The witness is a second copy of next followed by SHA-256(header || DB).
// Cover the entire file, including both bbolt meta pages, before letting
// bbolt parse it. A fallback to an older valid meta page is not recovery.
// This detects accidental damage and one-sided rollback, not a coordinated
// restore of both files or malicious rewriting by the local account.
type witness [8 + sha256.Size]byte

func (s Store) snapshot(f *os.File, next uint64) (w witness, err error) {
	info, err := f.Stat()
	if err != nil {
		return w, err
	}
	if info.Size() == 0 {
		return w, errInvalid
	}
	h := sha256.New()
	h.Write(s.header(next))
	if _, err := io.CopyN(h, io.NewSectionReader(f, 0, info.Size()), info.Size()); err != nil {
		return w, err
	}
	binary.BigEndian.PutUint64(w[:8], next)
	copy(w[8:], h.Sum(nil))
	return w, nil
}

func readWitness(f *os.File) (w witness, err error) {
	info, err := f.Stat()
	if err != nil {
		return w, err
	}
	if info.Size() != int64(len(w)) {
		return w, errInvalid
	}
	_, err = f.ReadAt(w[:], 0)
	return w, err
}

// No ordinary open may create, truncate or follow a replacement symlink.
func openState(dir *os.Root, name string, mode access) (*os.File, error) {
	if mode == create {
		return dir.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	}
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errInvalid
	}
	if mode == inspect {
		return dir.Open(name)
	}
	return dir.OpenFile(name, os.O_RDWR, 0)
}

// Preserve operation errors, but never report success after a close failure.
func finish(c io.Closer, result *error) {
	if err := c.Close(); err != nil {
		*result = errors.Join(*result, err)
	}
}

// Lock the stable witness file BEFORE opening the DB, and keep it locked
// through DB close. A crash between the two synchronous commits leaves an
// unusable pair, never a reason to rewind, repair or initialize either file.
func (s Store) transact(mode access, op func(*state) error) (err error) {
	info, err := os.Lstat(s.Path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errInvalid
	}
	dir, err := os.OpenRoot(s.Path)
	if err != nil {
		return err
	}
	defer finish(dir, &err)
	guard, err := openState(dir, "witness", mode)
	if err != nil {
		return err
	}
	defer finish(guard, &err) // closing the handle releases the exclusive lock
	if err := lock(guard); err != nil {
		return err
	}

	var saved witness
	if mode != create {
		saved, err = readWitness(guard)
		if err != nil {
			return err
		}
	}
	next := binary.BigEndian.Uint64(saved[:8])

	// bbolt normally requests O_CREATE and initializes even pre-existing
	// empty files. Supply only the exact handle we verified, never a reopen.
	var data *os.File
	opts := &bolt.Options{ReadOnly: mode == inspect}
	opts.OpenFile = func(name string, _ int, _ os.FileMode) (*os.File, error) {
		f, err := openState(dir, name, mode)
		if err != nil {
			return nil, err
		}
		if mode != create {
			actual, err := s.snapshot(f, next)
			if err != nil || actual != saved {
				f.Close()
				return nil, errors.Join(errInvalid, err)
			}
		}
		data = f
		return f, nil // bbolt owns the descriptor from here on
	}
	db, err := bolt.Open("ledger.db", 0600, opts)
	if err != nil {
		return err
	}
	defer finish(db, &err)

	apply := func(tx *bolt.Tx) error { return s.apply(tx, mode, &next, op) }
	if mode == inspect {
		return db.View(apply)
	}
	if err := db.Update(apply); err != nil {
		return err
	}
	if mode == create {
		if err := syncCreation(s.Path); err != nil {
			return err
		}
	}
	current, err := s.snapshot(data, next)
	if err != nil {
		return err
	}
	if _, err := guard.WriteAt(current[:], 0); err != nil {
		return err
	}
	return guard.Sync()
}

package station

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// VolumeDir returns the local directory without creating it. Volume numbers are
// local selectors, not the randomly generated book IDs used in SP01.
func (p Profile) VolumeDir() string {
	if p.Volume == 0 {
		return p.Home
	}
	return filepath.Join(p.Home, "volumes", strconv.FormatUint(uint64(p.Volume), 10))
}

// Like regular, reject static symlinks; the site must still be in a trusted
// directory that is not being replaced during an operation.
func requireDir(path string) error {
	if path == "" {
		return errors.New("missing directory path")
	}
	info, err := os.Lstat(filepath.Clean(path))
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("real directory required")
	}
	return nil
}

func (p Profile) checkVolumeDir() error {
	if err := requireDir(p.Home); err != nil {
		return err
	}
	if p.Volume == 0 {
		return nil
	}
	if err := requireDir(filepath.Dir(p.VolumeDir())); err != nil {
		return err
	}
	return requireDir(p.VolumeDir())
}

func (p Profile) createVolumeDir() error {
	if p.Volume != 0 {
		// Only the shared parent can already exist, including concurrent Init
		// of distinct volumes. The root pairing has already been checked.
		parent := filepath.Dir(p.VolumeDir())
		if err := os.Mkdir(parent, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := requireDir(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(p.VolumeDir(), 0700); err != nil {
		return fmt.Errorf("new profile or volume required: %w", err)
	}
	return nil
}

// VolumeIDs lists local directories, including volumes awaiting Link. It does
// not attempt to activate them or inspect any ledger.
func (p Profile) VolumeIDs() ([]uint32, error) {
	if err := requireDir(p.Home); err != nil {
		return nil, err
	}
	ids := []uint32{0}
	parent := filepath.Join(p.Home, "volumes")
	if err := requireDir(parent); errors.Is(err, os.ErrNotExist) {
		return ids, nil
	} else if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		n, err := strconv.ParseUint(name, 10, 32)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != name {
			return nil, errors.New("noncanonical volume number")
		}
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return nil, errors.New("invalid volume directory")
		}
		ids = append(ids, uint32(n))
	}
	slices.Sort(ids)
	return ids, nil
}

func (p Profile) rootPair() (*sitePair, error) {
	p.Volume = 0
	pair, err := p.readPair(nil)
	if err != nil {
		return nil, fmt.Errorf("valid root pairing required: %w", err)
	}
	return pair, nil
}

func (v *sitePair) checkAnchor(root *sitePair) error {
	// Both pairs already have opposite roles and matching material internally.
	if v.self.role != root.self.role || !v.self.public.Equal(root.self.public) || !v.peer.public.Equal(root.peer.public) {
		return errors.New("volume identities or roles differ from the root pairing")
	}
	if v.self.digest == root.self.digest {
		return errors.New("a new volume requires fresh material")
	}
	for _, e := range []exchange{v.self, v.peer} {
		if e.id == root.self.id || e.id == root.peer.id || e.key == root.self.key || e.key == root.peer.key {
			return errors.New("volume must not reuse root identifiers or keys")
		}
	}
	return nil
}

// Retire permanently consumes the remaining local send range, including any
// tail too small for an envelope. Never retry a raced reservation or modify
// the material or the inbound history.
func (p Profile) Retire() (uint64, error) {
	s, err := p.paired()
	if err != nil {
		return 0, err
	}
	st, err := s.status()
	if err != nil {
		return 0, err
	}
	remaining := st.Capacity - st.Used
	if remaining == 0 {
		return 0, nil
	}
	if _, err := s.ledger.Reserve(remaining); err != nil {
		return 0, fmt.Errorf("retirement denied: %w", ledgerError(err))
	}
	return remaining, nil
}

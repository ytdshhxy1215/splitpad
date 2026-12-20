package station

import (
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
)

// LocalFingerprint recovers the public identifier shown at Init. This does
// not require a paired peer, a working ledger, or reading the secret pad.
func (p Profile) LocalFingerprint() (string, error) {
	if err := p.checkVolumeDir(); err != nil {
		return "", err
	}
	seed, err := readExact(filepath.Join(p.Home, identityName), ed25519.SeedSize)
	if err != nil {
		return "", err
	}
	defer clear(seed)
	private := ed25519.NewKeyFromSeed(seed)
	defer clear(private)
	raw, err := readExact(filepath.Join(p.VolumeDir(), ExchangeName), exchangeSize)
	if err != nil {
		return "", err
	}
	defer clear(raw)
	self, err := parseExchange(raw)
	if err != nil || !self.public.Equal(private.Public()) {
		return "", errors.New("local identity and exchange do not match")
	}
	if p.Volume != 0 {
		root, err := p.rootPair()
		if err != nil || self.role != root.self.role || !self.public.Equal(root.self.public) {
			return "", errors.New("identity differs from root")
		}
	}
	return fingerprint(self.public), nil
}

// PairingState distinguishes an unpaired volume from a damaged/partial
// pairing gate. Never invite a user to bind again over uncertain state.
func (p Profile) PairingState() (role byte, pending bool, err error) {
	if _, err = p.LocalFingerprint(); err != nil {
		return 0, false, err
	}
	raw, err := readExact(filepath.Join(p.VolumeDir(), ExchangeName), exchangeSize)
	if err != nil {
		return 0, false, err
	}
	defer clear(raw)
	e, err := parseExchange(raw)
	if err != nil {
		return 0, false, err
	}
	if _, err = os.Lstat(filepath.Dir(p.linkedPath())); errors.Is(err, os.ErrNotExist) {
		return e.role, true, nil
	} else if err != nil {
		return 0, false, err
	}
	if _, err = p.paired(); err != nil {
		return 0, false, errors.New("incomplete or invalid pairing; preserve the original records")
	}
	return e.role, false, nil
}

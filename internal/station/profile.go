// Package station connects an offline identity to immutable volumes, each with
// its own local writer ledger. Its files are confidential, not portable backups.
package station

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ytdshhxy1215/splitpad/internal/ledger"
	"github.com/ytdshhxy1215/splitpad/internal/wire"
)

const (
	ExchangeName = "exchange.spkey"
	identityName = "identity.key"
	materialName = "material.spad"
	peerName     = "peer.spkey"
	// SPK1 || role || length || private digest || random ID || public key || sending key || signature.
	signedSize   = 4 + 1 + 8 + 32 + 16 + ed25519.PublicKeySize + 32
	exchangeSize = signedSize + ed25519.SignatureSize
)

// Profile is intentionally local. Registry is supplied by the launcher, never by
// an envelope or a peer. Do not share it over a network file system.
type Profile struct {
	Home, Registry string
	Volume         uint32 // zero selects the original site layout
}

type exchange struct {
	role   byte
	length uint64
	digest [32]byte
	id     [16]byte
	public ed25519.PublicKey
	key    [32]byte
}

func (e exchange) encode(sk ed25519.PrivateKey) []byte {
	b := make([]byte, 0, exchangeSize)
	b = append(b, "SPK1"...)
	b = append(b, e.role)
	b = binary.BigEndian.AppendUint64(b, e.length)
	b = append(b, e.digest[:]...)
	b = append(b, e.id[:]...)
	b = append(b, e.public...)
	b = append(b, e.key[:]...)
	return append(b, ed25519.Sign(sk, b)...)
}

func parseExchange(b []byte) (exchange, error) {
	if len(b) != exchangeSize || string(b[:4]) != "SPK1" || (b[4] != 'A' && b[4] != 'B') {
		return exchange{}, errors.New("invalid SPK1 exchange")
	}
	var e exchange
	e.role = b[4]
	e.length = binary.BigEndian.Uint64(b[5:13])
	copy(e.digest[:], b[13:45])
	copy(e.id[:], b[45:61])
	e.public = ed25519.PublicKey(b[61:93])
	copy(e.key[:], b[93:signedSize])
	if !ed25519.Verify(e.public, b[:signedSize], b[signedSize:]) {
		return exchange{}, errors.New("invalid exchange signature")
	}
	return e, nil
}

func fingerprint(pub ed25519.PublicKey) string {
	fp := sha256.Sum256(pub)
	return hex.EncodeToString(fp[:])
}

// Init copies the material using bounded memory; it cannot establish its entropy.
// An interrupted new profile is deliberately never resumed in-place.
func (p Profile) Init(role byte, source string) (string, error) {
	if role != 'A' && role != 'B' {
		return "", errors.New("role must be A or B")
	}
	var anchor *sitePair
	var priv ed25519.PrivateKey
	var err error
	if p.Volume != 0 {
		anchor, err = p.rootPair()
		if err != nil {
			return "", err
		}
		if role != anchor.self.role {
			return "", errors.New("volume role must match the root pairing")
		}
		priv, err = p.signingKey(anchor.self.public)
		if err != nil {
			return "", err
		}
	}
	rawPath, manifest, err := materialSource(source)
	if err != nil {
		return "", err
	}
	raw, err := regular(rawPath)
	if err != nil {
		return "", err
	}
	defer raw.Close()
	info, err := raw.Stat()
	if err != nil {
		return "", err
	}
	if err = validPadSize(info.Size()); err != nil {
		return "", err
	}
	if err = p.createVolumeDir(); err != nil {
		return "", err
	}
	dst, err := os.OpenFile(filepath.Join(p.VolumeDir(), materialName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	digest, err := inspectPad(raw, dst, info.Size())
	if err == nil {
		err = dst.Sync()
	}
	closeErr := dst.Close()
	if err != nil || closeErr != nil {
		return "", errors.Join(err, closeErr)
	}

	if anchor != nil && digest == anchor.self.digest {
		return "", errors.New("a new volume requires fresh material")
	}
	if err = saveProvenance(p.VolumeDir(), manifest, digest, info.Size()); err != nil {
		return "", err
	}
	if p.Volume == 0 {
		_, priv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", err
		}
		if err = Publish(filepath.Join(p.Home, identityName), priv.Seed()); err != nil {
			return "", err
		}
	}
	pub := priv.Public().(ed25519.PublicKey)
	self := exchange{role: role, length: uint64(info.Size()), public: pub, digest: digest}
	rand.Read(self.id[:])
	rand.Read(self.key[:])
	if err = Publish(filepath.Join(p.VolumeDir(), ExchangeName), self.encode(priv)); err != nil {
		return "", err
	}
	return fingerprint(pub), nil
}

func validPadSize(size int64) error {
	minCost, err := wire.Cost(0)
	if err != nil {
		return err
	}
	if size <= 0 || size%2 != 0 || uint64(size/2) < minCost {
		return errors.New("pad must be even-sized with room for one envelope per half")
	}
	return nil
}

// This is a byte-for-byte integrity check, not an entropy test. Identical
// halves would assign the same sequence to both directions, so reject them.
func inspectPad(raw *os.File, dst io.Writer, size int64) ([32]byte, error) {
	var digest [32]byte
	whole := sha256.New()
	var halves [2][32]byte
	for i := range halves {
		half := sha256.New()
		if _, err := io.CopyN(io.MultiWriter(whole, half, dst), raw, size/2); err != nil {
			return digest, err
		}
		half.Sum(halves[i][:0])
	}
	var extra [1]byte
	if n, err := raw.Read(extra[:]); n != 0 || err != io.EOF {
		return digest, errors.New("unexpected pad length")
	}
	if halves[0] == halves[1] {
		return digest, errors.New("identical pad halves refused")
	}
	whole.Sum(digest[:0])
	return digest, nil
}

type session struct {
	endpoint wire.Endpoint
	ledger   ledger.Store
	pad      padRef
}

// All volumes share the single signing seed at the root. Check it against
// the signed public identity before using it, even for historical reads.
func (p Profile) signingKey(public ed25519.PublicKey) (ed25519.PrivateKey, error) {
	seed, err := readExact(filepath.Join(p.Home, identityName), ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	sk := ed25519.NewKeyFromSeed(seed)
	clear(seed)
	if !public.Equal(sk.Public()) {
		return nil, errors.New("invalid local identity or exchange")
	}
	return sk, nil
}

// A sitePair holds signed metadata only; neither material nor ledger needs
// to be online to validate it.
type sitePair struct {
	self, peer exchange
	binding    [32]byte
}

// A nil other selects the pinned exchange; Link supplies the candidate instead.
func (p Profile) readPair(other []byte) (*sitePair, error) {
	if err := p.checkVolumeDir(); err != nil {
		return nil, err
	}
	if other == nil {
		if err := requireDir(filepath.Dir(p.linkedPath())); err != nil {
			return nil, fmt.Errorf("cannot load paired site: %w", err)
		}
		var err error
		other, err = readExact(p.linkedPath(), exchangeSize)
		if err != nil {
			return nil, fmt.Errorf("cannot load paired site: %w", err)
		}
	}
	own, err := readExact(filepath.Join(p.VolumeDir(), ExchangeName), exchangeSize)
	if err != nil {
		return nil, err
	}
	me, err := parseExchange(own)
	if err != nil {
		return nil, errors.New("invalid local identity or exchange")
	}
	peer, err := parseExchange(other)
	if err != nil {
		return nil, err
	}
	if me.role == peer.role || me.public.Equal(peer.public) || me.id == peer.id || me.key == peer.key {
		return nil, errors.New("pair needs opposite roles and independent identities and keys")
	}
	if me.length != peer.length || me.digest != peer.digest {
		return nil, errors.New("the two pads do not match")
	}
	if err = validPadSize(int64(me.length)); err != nil {
		return nil, err
	}
	// Preserve the original binding verbatim for volume zero. A copied
	// subdirectory cannot reuse the writer claim under a different number.
	records := bytes.Join([][]byte{own, other}, nil)
	if p.Volume != 0 {
		records = binary.BigEndian.AppendUint32(records, p.Volume)
	}
	return &sitePair{self: me, peer: peer, binding: sha256.Sum256(records)}, nil
}

func (p Profile) load(other []byte) (*session, error) {
	pair, err := p.readPair(other)
	if err != nil {
		return nil, err
	}
	if p.Volume != 0 {
		anchor, err := p.rootPair()
		if err != nil {
			return nil, err
		}
		if err := pair.checkAnchor(anchor); err != nil {
			return nil, err
		}
	}
	me, peer := pair.self, pair.peer
	sk, err := p.signingKey(me.public)
	if err != nil {
		return nil, err
	}
	book := me.id
	if me.role == 'B' {
		book = peer.id
	}
	ep := wire.Endpoint{BookID: book, Role: me.role, Capacity: me.length / 2, Self: sk, Peer: peer.public, SendKey: me.key, ReceiveKey: peer.key}
	if p.Registry == "" {
		return nil, errors.New("no ledger root configured")
	}
	// The registry name is private and independent of file names and peer IDs.
	// Copying the source file to a second profile cannot reset this direction.
	root := filepath.Join(p.Registry, hex.EncodeToString(me.digest[:]), string(me.role))
	store := ledger.Store{Path: root, Binding: pair.binding, Capacity: ep.Capacity}
	pad := padRef{name: filepath.Join(p.VolumeDir(), materialName), size: int64(me.length), digest: me.digest}
	return &session{endpoint: ep, ledger: store, pad: pad}, nil
}

// padRef defers ALL access to the bulk material until wire.Open asks for
// the authenticated sender range. Do not move its verification into load.
type padRef struct {
	name   string
	size   int64
	digest [32]byte
}

var errPad = errors.New("cannot verify local pad")

func (r padRef) verified() (*os.File, error) {
	f, err := regular(r.name)
	if err != nil {
		return nil, errPad
	}
	d, err := inspectPad(f, io.Discard, r.size)
	if err != nil || d != r.digest {
		f.Close()
		return nil, errPad
	}
	return f, nil
}

func (r padRef) check() error {
	f, err := r.verified()
	if err != nil {
		return err
	}
	return f.Close()
}

func (r padRef) ReadAt(b []byte, off int64) (int, error) {
	f, err := r.verified()
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.ReadAt(b, off)
}

func (p Profile) linkedPath() string { return filepath.Join(p.VolumeDir(), "paired", peerName) }

// Link pins a separately verified public fingerprint. First acquire an
// exclusive local pairing gate, then the per-user pad+direction writer claim.
// If the second step fails, never silently reactivate a damaged profile.
func (p Profile) Link(path, fp string) error {
	b, err := readExact(path, exchangeSize)
	if err != nil {
		return err
	}
	peer, err := parseExchange(b)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(fingerprint(peer.public)), []byte(fp)) != 1 {
		return errors.New("peer fingerprint mismatch")
	}
	s, err := p.load(b)
	if err != nil {
		return err
	}
	if err := s.pad.check(); err != nil {
		return err
	}
	if err = os.Mkdir(filepath.Dir(p.linkedPath()), 0700); err != nil {
		return fmt.Errorf("pairing gate already claimed or unavailable: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(s.ledger.Path), 0700); err != nil {
		return errors.New("cannot prepare private registry")
	}
	if err = s.ledger.Create(); err != nil {
		return errors.New("writer claim unavailable or already used; do not reset or reuse this pad")
	}
	return Publish(p.linkedPath(), b)
}

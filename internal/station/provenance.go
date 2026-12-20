package station

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	bundleData    = "content.private.spad"
	sourceName    = "source.private.json"
	maxRecord     = 16 << 10
	recordVersion = "splitpad/source/1"
	rdseedSource  = "intel-rdseed64"
	rawSource     = "external-unverified"
)

// This receipt is confidential inventory metadata, not evidence produced by
// the chip. Only the digest of the operator's private review travels with it.
type sourceRecord struct {
	Format    string    `json:"format"`
	Source    string    `json:"source"`
	Bytes     int64     `json:"bytes"`
	Digest    string    `json:"sha256"`
	Created   time.Time `json:"created_utc"`
	Signature string    `json:"cpuid_signature"`
	Review    string    `json:"review_sha256"`
	Retries   uint64    `json:"retries"`
	Guard     string    `json:"guard"`
}

func canonicalJSON(data []byte, dst any) error {
	// Exact field names, types, order and no duplicate, unknown or missing
	// keys. Whitespace is unimportant, including CRLF from Windows tools.
	var compact bytes.Buffer
	if len(data) > maxRecord || json.Compact(&compact, data) != nil || json.Unmarshal(data, dst) != nil {
		return errors.New("invalid or oversized JSON record")
	}
	encoded, err := json.Marshal(dst)
	if err != nil || !bytes.Equal(encoded, compact.Bytes()) {
		return errors.New("noncanonical record; check field order, names and values")
	}
	return nil
}

func validHex(s string, n int) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == n && strings.ToLower(s) == s && strings.Trim(s, "0") != ""
}

func parseSource(data []byte) (sourceRecord, error) {
	var r sourceRecord
	if err := canonicalJSON(data, &r); err != nil {
		return r, err
	}
	if r.Format != recordVersion || r.Source != rdseedSource || r.Created.IsZero() || !validHex(r.Digest, 64) || !validHex(r.Review, 64) || !validHex(r.Signature, 8) || r.Guard != "adjacent64-pass" || !validGenerationSize(r.Bytes) {
		return sourceRecord{}, errors.New("invalid or incomplete material receipt")
	}
	return r, nil
}

// A bundle is never silently read as a raw file on missing/bad provenance.
// Only a complete receipt plus its matching, fully published data may import.
func materialSource(source string) (string, []byte, error) {
	info, err := os.Lstat(source)
	if err != nil {
		return "", nil, err
	}
	if info.Mode().IsRegular() {
		name := strings.ToLower(strings.TrimRight(filepath.Base(source), " ."))
		if strings.HasSuffix(name, ".random") {
			return "", nil, errors.New("system .random files are not physical pad material")
		}
		if name == bundleData || name == sourceName {
			return "", nil, errors.New("supply the whole bundle directory, not an internal file")
		}
		if strings.HasPrefix(name, ".splitpad-") {
			return "", nil, errors.New("refusing unfinished generation file")
		}
		return source, nil, nil
	}
	if !info.IsDir() {
		return "", nil, errors.New("supply a regular raw file or a completed generation directory")
	}
	data, err := ReadBounded(filepath.Join(source, sourceName), maxRecord)
	if err != nil {
		return "", nil, fmt.Errorf("incomplete generation directory: %w", err)
	}
	if _, err := parseSource(data); err != nil {
		return "", nil, err
	}
	return filepath.Join(source, bundleData), data, nil
}

func saveProvenance(dir string, manifest []byte, digest [32]byte, size int64) error {
	if manifest == nil {
		return nil
	} // Also the representation of batch 01 imports.
	r, err := parseSource(manifest)
	if err != nil {
		return err
	}
	if r.Bytes != size || r.Digest != hex.EncodeToString(digest[:]) {
		return errors.New("material does not match its private receipt")
	}
	return Publish(filepath.Join(dir, sourceName), manifest)
}

// Provenance never prints private hashes or assigns a verified entropy level.
// It compares a receipt to the signed local exchange, not to a remote authority.
func (p Profile) Provenance() (string, error) {
	b, err := readExact(filepath.Join(p.VolumeDir(), ExchangeName), exchangeSize)
	if err != nil {
		return "", err
	}
	e, err := parseExchange(b)
	if err != nil {
		return "", err
	}
	manifest, err := ReadBounded(filepath.Join(p.VolumeDir(), sourceName), maxRecord)
	if errors.Is(err, os.ErrNotExist) {
		return rawSource, nil
	}
	if err != nil {
		return "", err
	}
	r, err := parseSource(manifest)
	if err != nil {
		return "", err
	}
	if r.Bytes != int64(e.length) || r.Digest != hex.EncodeToString(e.digest[:]) {
		return "", errors.New("receipt does not match signed material digest")
	}
	return fmt.Sprintf("%s (operator record only; cpuid=%s retries=%d guard=%s; entropy unverified)", r.Source, r.Signature, r.Retries, r.Guard), nil
}

func privateSHA256(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

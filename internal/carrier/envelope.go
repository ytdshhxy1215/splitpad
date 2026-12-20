package carrier

import (
	"bufio"
	"errors"
	"io"
)

// Mirror the public framing limits without importing any key-bearing package.
const (
	sp01    = "SP01\x01"
	sp02    = "SP02\x01"
	block   = 256
	fixed01 = 94
	max01   = fixed01 + (8 << 20) + block // wire.MaxEnvelope

	fixed02   = 40 + 49
	segment   = 1 << 20
	tag       = 16
	maxCost02 = (1 << 40) + block
)

var errEnvelope = errors.New("carrier: invalid envelope framing")

func size02(cost int64) int64 {
	body := fixed02 + cost
	const capacity = segment - tag
	return int64(len(sp02)) + body + tag*((body+capacity-1)/capacity)
}

func validSize(prefix string, size int64) bool {
	switch prefix {
	case sp01:
		return size >= fixed01+block && size <= max01 && (size-fixed01)%block == 0
	case sp02:
		// Each full segment includes its tag. Recheck the forward formula
		// to reject lengths that fall in the gap at a segment boundary.
		framed := size - int64(len(sp02))
		segments := (framed + segment - 1) / segment
		cost := framed - segments*tag - fixed02
		return cost >= block && cost <= maxCost02 && cost%block == 0 && size == size02(cost)
	default:
		return false
	}
}

// Check the same decoded-byte boundaries in both directions. Never forward
// more than the version's limit, and require real EOF even at that limit.
func copyEnvelope(dst io.Writer, src io.Reader) error {
	r := bufio.NewReader(src)
	p, err := r.Peek(len(sp01))
	if err == io.EOF {
		return errEnvelope
	}
	if err != nil {
		return err
	}
	prefix := string(p)
	var limit int64
	switch prefix {
	case sp01:
		limit = max01
	case sp02:
		// Fixed AES256-GCM-HKDF stream header: 1 + 32 (salt) + 7 (prefix).
		// This is a public framing check only, not an authentication tag.
		head, err := r.Peek(len(sp02) + 1)
		if err != nil || head[len(sp02)] != 40 {
			return errEnvelope
		}
		limit = size02(maxCost02)
	default:
		return errEnvelope
	}

	n, err := io.Copy(dst, io.LimitReader(r, limit))
	if err != nil {
		return err
	}
	if n == limit {
		if _, err := r.ReadByte(); err == nil {
			return errEnvelope
		} else if err != io.EOF {
			return err
		}
	}
	if !validSize(prefix, n) {
		return errEnvelope
	}
	return nil
}

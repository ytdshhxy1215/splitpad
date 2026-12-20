package carrier

import (
	"bytes"
	"encoding/base64"
)

// Check the public framing in C2SP/age v1 without decrypting, loading
// recipient plugins, or interpreting ciphertext bytes as text.
func validPNGAge(data []byte) bool {
	rest, ok := bytes.CutPrefix(data, []byte("age-encryption.org/v1\n"))
	if !ok {
		return false
	}
	for count := 0; ; count++ {
		line, tail, ok := bytes.Cut(rest, []byte{'\n'})
		if !ok {
			return false
		}
		if mac, end := bytes.CutPrefix(line, []byte("--- ")); end {
			// 16-byte nonce, then 64 KiB chunks with 16-byte tags.
			// An empty final chunk is legal only as the sole chunk.
			n := len(tail) - 16
			last := n % (65536 + 16)
			return count > 0 && ageField(mac, 32) && n >= 16 && (n == 16 || last == 0 || last > 16)
		}
		args, ok := bytes.CutPrefix(line, []byte("-> "))
		if !ok {
			return false
		}
		for arg := range bytes.SplitSeq(args, []byte{' '}) {
			if len(arg) == 0 {
				return false
			}
			for _, c := range arg {
				if c < 33 || c > 126 {
					return false
				}
			}
		}
		rest = tail
		bodySize := 0
		for {
			line, rest, ok = bytes.Cut(rest, []byte{'\n'})
			if !ok || len(line) > 64 || bytes.IndexByte(line, '\r') >= 0 {
				return false
			}
			var buf [48]byte
			n, err := base64.RawStdEncoding.Strict().Decode(buf[:], line)
			if err != nil {
				return false
			}
			bodySize += n
			if len(line) < 64 {
				break
			}
		}
		kind, fields, _ := bytes.Cut(args, []byte{' '})
		if !ageRecipient(kind, fields, bodySize) {
			return false
		}
		if string(kind) == "scrypt" && (count != 0 || !bytes.HasPrefix(rest, []byte("--- "))) {
			return false
		}
	}
}

func ageField(field []byte, size int) bool {
	enc := base64.RawStdEncoding.Strict()
	if len(field) != enc.EncodedLen(size) || bytes.IndexByte(field, '\r') >= 0 {
		return false
	}
	_, err := enc.Decode(make([]byte, size), field)
	return err == nil
}

// Other recipient types are extensible. Only their common stanza grammar
// is checkable here. Never attempt to resolve a plugin named in a header.
func ageRecipient(kind, fields []byte, bodySize int) bool {
	switch string(kind) {
	case "X25519":
		return bodySize == 32 && ageField(fields, 32)
	case "mlkem768x25519":
		return bodySize == 32 && ageField(fields, 1120)
	case "scrypt":
		salt, work, ok := bytes.Cut(fields, []byte{' '})
		if !ok || bodySize != 32 || !ageField(salt, 16) || len(work) == 0 || work[0] == '0' {
			return false
		}
		for _, c := range work {
			if c < '0' || c > '9' {
				return false
			}
		}
		return true
	case "p256tag", "mlkem768p256tag":
		tag, key, ok := bytes.Cut(fields, []byte{' '})
		size := 65
		if string(kind) == "mlkem768p256tag" {
			size = 1153
		}
		return ok && bodySize == 32 && ageField(tag, 4) && ageField(key, size)
	default:
		return true
	}
}

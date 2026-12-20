//go:build windows && (amd64 || arm64)

package main

import (
	"encoding/base64"
	"strings"
	"testing"
)

// Use synthetic public framing. Never call copyPublic or any clipboard API.
func TestValidPublicClipboard(t *testing.T) {
	const prefix = "Splitpad:"
	const header = "SP01\x01"
	const largest = 94 + 257*256 // 64 KiB plus inner framing, rounded to blocks
	token := func(magic string, size int) string {
		data := make([]byte, size)
		copy(data, magic)
		data[5] = 0xff // exercise the standard alphabet
		return prefix + base64.StdEncoding.EncodeToString(data)
	}
	fp := strings.Repeat("0123456789abcdef", 4)
	one := token(header, 350)
	two := token(header, 606)
	three := token(header, 862)
	for _, good := range []string{fp, one, two, three, token(header, largest)} {
		if !validPublicClipboard(good) {
			t.Errorf("rejected valid value of length %d", len(good))
		}
	}

	for name, bad := range map[string]string{
		"empty":             "",
		"plaintext":         "copy this text",
		"short fingerprint": fp[:63],
		"long fingerprint":  fp + "0",
		"upper case":        strings.ToUpper(fp),
		"non hex":           fp[:63] + "g",
		"embedded zero":     fp[:63] + "\x00",
		"prefix alone":      prefix,
		"bare base64":       one[len(prefix):],
		"wrong prefix":      "splitpad:" + one[len(prefix):],
		"leading space":     " " + one,
		"trailing space":    one + " ",
		"wrapped":           one[:40] + "\r\n\r\n" + one[40:],
		"trailing newline":  one + "\n",
		"encoded plaintext": prefix + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("A", 350))),
		"wrong version":     token("SP02\x01", 350),
		"wrong suite":       token("SP01\x02", 350),
		"header only":       prefix + base64.StdEncoding.EncodeToString([]byte(header)),
		"no block":          token(header, 94),
		"truncated":         token(header, 349),
		"unaligned":         token(header, 351),
		"oversized block":   token(header, largest+256),
		"URL alphabet":      strings.Replace(one, "/", "_", 1),
		"missing padding":   one[:len(one)-1],
		"extra padding":     two + "====",
		"nonzero pad bits":  one[:len(one)-2] + "B=",
		"joined tokens":     one + one[len(prefix):],
		"invalid tail":      two[:len(two)-1] + "!",
	} {
		if validPublicClipboard(bad) {
			t.Errorf("accepted %s", name)
		}
	}
}

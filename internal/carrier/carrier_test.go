package carrier_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/ytdshhxy1215/splitpad/internal/carrier"
)

const (
	sp01  = "SP01\x01"
	sp02  = "SP02\x01"
	min01 = 94 + 256
	max01 = min01 + (8 << 20)
	min02 = 5 + 40 + 49 + 256 + 16
)

// Opaque, intentionally unauthenticated fixtures: carriers only see framing.
func envelope(prefix string, length int) []byte {
	p := bytes.Repeat([]byte{0xfb, 0xff, 0, 1}, (length+3)/4)[:length]
	copy(p, prefix)
	if prefix == sp02 {
		p[5] = 40
	}
	return p
}

func encoded(name string, env []byte) []byte {
	if name == "raw" {
		return env
	}
	out := make([]byte, base64.StdEncoding.EncodedLen(len(env)))
	base64.StdEncoding.Encode(out, env)
	return out
}

func TestNames(t *testing.T) {
	want := []string{"base64", "raw"}
	names := carrier.Names()
	if !slices.Equal(names, want) {
		t.Fatalf("Names() = %q, want %q", names, want)
	}
	names[0] = "changed"
	if !slices.Equal(carrier.Names(), want) {
		t.Error("Names exposes mutable registry state")
	}
}

func TestCarrierRoundTrip(t *testing.T) {
	const segment = 1 << 20
	for _, tc := range []struct {
		prefix string
		size   int
	}{
		{sp01, min01}, {sp01, min01 + 256}, {sp01, min01 + 512}, {sp01, max01},
		{sp02, min02}, {sp02, min02 + 256}, {sp02, min02 + 512},
		// The next aligned cost after segment-256 needs a second tag.
		{sp02, min02 + segment - 512}, {sp02, min02 + segment - 256 + 16},
		// Larger than SP01's file limit; nine Tink segments in all.
		{sp02, min02 + 8*segment + 8*16},
	} {
		for _, name := range []string{"raw", "base64"} {
			t.Run(fmt.Sprintf("%s/%s/%d", name, tc.prefix[:4], tc.size), func(t *testing.T) {
				env := envelope(tc.prefix, tc.size)
				var packed, decoded bytes.Buffer
				if err := carrier.Pack(name, &packed, iotest.HalfReader(bytes.NewReader(env))); err != nil {
					t.Fatalf("Pack: %v", err)
				}
				if !bytes.Equal(packed.Bytes(), encoded(name, env)) {
					t.Fatal("Pack differs from canonical encoding")
				}
				if err := carrier.Unpack(name, &decoded, iotest.DataErrReader(&packed)); err != nil {
					t.Fatalf("Unpack: %v", err)
				}
				if !bytes.Equal(decoded.Bytes(), env) {
					t.Fatalf("round trip changed envelope (got %d bytes, want %d)", decoded.Len(), len(env))
				}
			})
		}
	}
}

func TestCarrierRejectsInvalidFraming(t *testing.T) {
	for _, tc := range []struct {
		label, prefix string
		size          int
	}{
		{"empty", sp01, 0}, {"short header", sp01, 4}, {"header only", sp01, 5},
		{"bad magic", "XX01\x01", min01}, {"unknown version", "SP03\x01", min02},
		{"suite01", "SP01\x02", min01}, {"suite02", "SP02\x00", min02},
		{"zero cost01", sp01, min01 - 256}, {"short01", sp01, min01 - 1}, {"long01", sp01, min01 + 1},
		{"zero cost02", sp02, min02 - 256}, {"short02", sp02, min02 - 1}, {"long02", sp02, min02 + 1},
		{"version length mismatch", sp02, min01}, {"missing second tag", sp02, min02 + (1 << 20) - 256},
		{"oversized01", sp01, max01 + 256},
	} {
		t.Run(tc.label, func(t *testing.T) {
			env := envelope(tc.prefix, tc.size)
			for _, name := range []string{"raw", "base64"} {
				if err := carrier.Pack(name, io.Discard, bytes.NewReader(env)); err == nil {
					t.Errorf("Pack(%q) accepted invalid framing", name)
				}
				if err := carrier.Unpack(name, io.Discard, bytes.NewReader(encoded(name, env))); err == nil {
					t.Errorf("Unpack(%q) accepted invalid framing", name)
				}
			}
		})
	}
}

func TestBase64CanonicalOnly(t *testing.T) {
	env := envelope(sp01, min01)
	std := base64.StdEncoding.EncodeToString
	good := std(env)
	// Both padded forms must reject nonzero unused bits, even when a
	// permissive decoder would return exactly the original framed bytes.
	for _, n := range []int{min01, min01 + 512} {
		p := envelope(sp01, n)
		p[n-1] = 0
		s := std(p)
		i := len(strings.TrimRight(s, "=")) - 1 // last significant sextet is A
		if err := carrier.Unpack("base64", io.Discard, strings.NewReader(s[:i]+"B"+s[i+1:])); err == nil {
			t.Errorf("accepted nonzero padding bits for %d decoded bytes", n)
		}
	}
	for label, bad := range map[string]string{
		"leading space": " " + good, "trailing LF": good + "\n", "CR": good[:4] + "\r" + good[4:],
		"wrapped": good[:76] + "\r\n" + good[76:], "tab": good[:8] + "\t" + good[8:],
		"URL alphabet": base64.URLEncoding.EncodeToString(env), "invalid symbol": good[:8] + "!" + good[9:],
		"no padding": strings.TrimSuffix(good, "="), "extra padding": good + "=", "trailing junk": good + "!",
		// A decoder accepting separately padded chunks could recover a valid envelope.
		"joined tokens": std(env[:7]) + std(env[7:]),
	} {
		t.Run(label, func(t *testing.T) {
			if err := carrier.Unpack("base64", io.Discard, iotest.OneByteReader(strings.NewReader(bad))); err == nil {
				t.Error("accepted noncanonical base64")
			}
		})
	}
}

func TestCarrierUnsupported(t *testing.T) {
	env := envelope(sp01, min01)
	for _, name := range []string{"", "RAW", "Base64", "raw ", "base64url", "unknown"} {
		if err := carrier.Pack(name, io.Discard, bytes.NewReader(env)); err == nil {
			t.Errorf("Pack accepted %q", name)
		}
		for _, input := range [][]byte{env, encoded("base64", env)} {
			if err := carrier.Unpack(name, io.Discard, bytes.NewReader(input)); err == nil {
				t.Errorf("Unpack accepted %q", name)
			}
		}
	}
}

// Fail on the last byte, including the base64 encoder's final flush.
type limitedSink struct {
	remaining int
	err       error
}

func (w *limitedSink) Write(p []byte) (int, error) {
	n := min(len(p), w.remaining)
	w.remaining -= n
	if n < len(p) {
		return n, w.err
	}
	return n, nil
}

func TestCarrierIOErrors(t *testing.T) {
	env := envelope(sp01, min01)
	for _, name := range []string{"raw", "base64"} {
		text := encoded(name, env)
		for _, tc := range []struct {
			label     string
			fn        func(string, io.Writer, io.Reader) error
			src, want []byte
		}{{"pack", carrier.Pack, env, text}, {"unpack", carrier.Unpack, text, env}} {
			t.Run(name+"/"+tc.label, func(t *testing.T) {
				for _, pos := range []int{0, 3, len(tc.src)} {
					src := io.MultiReader(bytes.NewReader(tc.src[:pos]), iotest.ErrReader(io.ErrClosedPipe))
					if err := tc.fn(name, io.Discard, src); err == nil {
						t.Errorf("ignored read failure after %d bytes", pos)
					}
				}
				for _, cause := range []error{io.ErrClosedPipe, nil} {
					dst := &limitedSink{remaining: len(tc.want) - 1, err: cause}
					if err := tc.fn(name, dst, bytes.NewReader(tc.src)); err == nil {
						t.Errorf("ignored short write with error %v", cause)
					}
				}
			})
		}
	}
}

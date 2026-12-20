package entropy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

var _ io.Reader = (*Reader)(nil)

func TestDiagnosticSupport(t *testing.T) {
	for _, tc := range []struct {
		dev  Device
		want bool
	}{
		{Device{}, false},
		{Device{Vendor: "GenuineIntel"}, false},
		{Device{Vendor: "AuthenticAMD", RDSEED: true}, false},
		{Device{Vendor: "GenuineIntel", RDSEED: true}, platformSupported},
		{Device{Vendor: "GenuineIntel", RDSEED: true, Hypervisor: true}, platformSupported},
	} {
		if got := tc.dev.Supported(); got != tc.want {
			t.Errorf("Supported(%+v) = %t, want %t", tc.dev, got, tc.want)
		}
	}

	// Probe and Open check availability only. Never read from the live device.
	dev := Probe()
	r, err := Open(context.Background())
	if dev.Supported() {
		if err != nil || r == nil {
			t.Fatalf("opening supported device: %v", err)
		}
	} else if r != nil || err == nil {
		t.Fatal("opened unsupported device")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r, err := Open(ctx); r != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("opening with canceled context: %v", err)
	}
}

func TestShortReadsKeepWordSuffix(t *testing.T) {
	// Only success flags matter: ignore nonzero failures and accept a valid zero.
	steps := []struct {
		word uint64
		ok   bool
	}{{99, false}, {0x0807060504030201, true}, {10, false}, {0, false}, {0, true}, {0x0807060504030201, true}}
	calls := 0
	r := newReader(context.Background(), func() (uint64, bool) {
		if calls >= len(steps) {
			t.Fatal("sampled beyond requested bytes")
		}
		s := steps[calls]
		calls++
		return s.word, s.ok
	})
	var got [24]byte
	want := [24]byte{1, 2, 3, 4, 5, 6, 7, 8, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8}
	pos := 0
	for _, tc := range []struct {
		size, calls int
		retries     uint64
	}{{0, 0, 0}, {1, 2, 1}, {0, 2, 1}, {6, 2, 1}, {4, 5, 3}, {13, 6, 3}} {
		n, err := r.Read(got[pos : pos+tc.size])
		if n != tc.size || err != nil || calls != tc.calls || r.Retries() != tc.retries {
			t.Fatalf("Read(%d) = (%d, %v), calls=%d retries=%d; want %+v", tc.size, n, err, calls, r.Retries(), tc)
		}
		pos += n
	}
	if got != want {
		t.Fatalf("split stream = %x, want %x", got, want)
	}
}

func TestRetryBoundaryPerWord(t *testing.T) {
	for _, recoverLast := range []bool{false, true} {
		calls := 0
		r := newReader(context.Background(), func() (uint64, bool) {
			calls++
			if calls > 2*(maxRetries+1) {
				t.Fatal("exceeded retry budget")
			}
			if calls == maxRetries+1 {
				return 1, true
			}
			return 2, recoverLast && calls == 2*(maxRetries+1)
		})
		var buf [16]byte
		n, err := r.Read(buf[:])
		if calls != 2*(maxRetries+1) || r.Retries() != 2*maxRetries {
			t.Fatalf("calls=%d retries=%d; want one full retry budget per word", calls, r.Retries())
		}
		if recoverLast {
			if n != 16 || err != nil || buf != [16]byte{1, 8: 2} {
				t.Fatalf("last permitted retry: n=%d err=%v data=%x", n, err, buf)
			}
			continue
		}
		if n != 8 || err == nil || buf != [16]byte{1} {
			t.Fatalf("timeout after prefix: n=%d err=%v data=%x", n, err, buf)
		}
		if n, err := r.Read(buf[:]); n != 0 || err == nil {
			t.Fatalf("resumed after timeout: n=%d err=%v", n, err)
		}
	}
}

func TestRepeatAcrossReadsStopsStream(t *testing.T) {
	calls := 0
	r := newReader(context.Background(), func() (uint64, bool) {
		calls++
		switch calls {
		case 1, 3:
			return 0xabababababababab, true
		case 2:
			return 42, false // not a new word; must not reset the repeat guard
		default:
			t.Fatal("resampled after repetition")
			return 0, false
		}
	})
	var buf [9]byte
	if n, err := r.Read(buf[:3]); n != 3 || err != nil {
		t.Fatalf("first read: n=%d err=%v", n, err)
	}
	n, err := r.Read(buf[3:])
	if n != 5 || err == nil || calls != 3 || r.Retries() != 1 || !bytes.Equal(buf[:8], bytes.Repeat([]byte{0xab}, 8)) {
		t.Fatalf("repeat after suffix: n=%d err=%v calls=%d data=%x", n, err, calls, buf)
	}
	if n, err := r.Read(buf[:]); n != 0 || err == nil {
		t.Fatalf("resumed after repetition: n=%d err=%v", n, err)
	}
}

func TestReaderCancellation(t *testing.T) {
	for _, when := range []string{"before", "buffered", "success", "failure"} {
		t.Run(when, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			r := newReader(ctx, func() (uint64, bool) {
				calls++
				if when == "before" || calls > 1 {
					t.Fatal("sampled after cancellation")
				}
				if when != "buffered" {
					cancel()
				}
				return 123, when != "failure"
			})
			var buf [1]byte
			if when == "buffered" {
				if n, err := r.Read(buf[:]); n != 1 || err != nil {
					t.Fatalf("prime suffix: n=%d err=%v", n, err)
				}
			}
			if when == "before" || when == "buffered" {
				cancel()
			}
			if n, err := r.Read(buf[:]); n != 0 || !errors.Is(err, context.Canceled) || r.Retries() != 0 {
				t.Fatalf("after cancellation: n=%d err=%v retries=%d", n, err, r.Retries())
			}
		})
	}
}

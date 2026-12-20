package entropy

import "testing"

func TestRetentionRechecksDevice(t *testing.T) {
	good := Device{Vendor: "GenuineIntel", Signature: 1, RDSEED: true}
	virtual := good
	virtual.Hypervisor = true
	changed := good
	changed.Signature++
	for _, tc := range [][2]Device{{good, virtual}, {virtual, virtual}, {good, changed}, {changed, good}} {
		if r, err := openDevice(t.Context(), tc[1], &tc[0]); r != nil || err == nil {
			t.Fatal("retention opened on virtual or changed CPU")
		}
	}
	if _, err := openDevice(t.Context(), good, &good); (err == nil) != platformSupported {
		t.Fatal("retention platform mismatch")
	}
}

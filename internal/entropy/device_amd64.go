//go:build amd64 && (linux || windows || darwin) && !android && !ios

package entropy

import "encoding/binary"

const platformSupported = true

func cpuid(leaf, subleaf uint32) (eax, ebx, ecx, edx uint32)
func rdseed() (word uint64, ok bool)
func pause()

// Probe reads only CPUID, never RDSEED. Check the maximum basic leaf before
// querying features, since unsupported leaves may return unrelated registers.
func Probe() Device {
	maxLeaf, b, c, d := cpuid(0, 0)
	var vendor [12]byte
	binary.LittleEndian.PutUint32(vendor[0:4], b)
	binary.LittleEndian.PutUint32(vendor[4:8], d)
	binary.LittleEndian.PutUint32(vendor[8:12], c)
	dev := Device{Vendor: string(vendor[:])}
	if maxLeaf >= 1 {
		signature, _, features, _ := cpuid(1, 0)
		dev.Signature = signature
		dev.Hypervisor = features&(1<<31) != 0
	}
	if maxLeaf >= 7 {
		_, features, _, _ := cpuid(7, 0)
		dev.RDSEED = features&(1<<18) != 0
	}
	return dev
}

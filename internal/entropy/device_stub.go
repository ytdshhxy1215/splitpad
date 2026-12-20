//go:build !amd64 || (!linux && !windows && !darwin) || android || ios

package entropy

const platformSupported = false

// Probe reports no device on unsupported targets. Open always rejects them.
func Probe() Device { return Device{} }

func rdseed() (uint64, bool) { panic("entropy: RDSEED unavailable on this platform") }
func pause()                 {}

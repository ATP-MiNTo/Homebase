//go:build !windows && !linux && !darwin

package proc

// PortHolder is not available on this OS.
func PortHolder(int) (Holder, bool) { return Holder{}, false }

//go:build !windows

package winsys

// SystemCPUTimes returns ErrUnsupported.
func SystemCPUTimes() (CPUTimes, error) {
	return CPUTimes{}, ErrUnsupported
}

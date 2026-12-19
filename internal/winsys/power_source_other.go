//go:build !windows

package winsys

// SystemPowerStatus returns ErrUnsupported.
func SystemPowerStatus() (PowerStatus, error) {
	return PowerStatus{}, ErrUnsupported
}

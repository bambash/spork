//go:build !windows

package winsys

// SystemPowerCapabilities returns ErrUnsupported.
func SystemPowerCapabilities() (PowerCapabilities, error) {
	return PowerCapabilities{}, ErrUnsupported
}

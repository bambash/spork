//go:build !windows

package winsys

// ActivePowerScheme returns ErrUnsupported.
func ActivePowerScheme() (string, error) {
	return "", ErrUnsupported
}

// ReadPowerTimeout returns ErrUnsupported.
func ReadPowerTimeout(scheme string, setting PowerTimeoutSetting, source PowerSource) (PowerTimeout, error) {
	return PowerTimeout{}, ErrUnsupported
}

// ReadPowerAction returns ErrUnsupported.
func ReadPowerAction(scheme string, setting PowerActionSetting, source PowerSource) (PowerAction, error) {
	return 0, ErrUnsupported
}

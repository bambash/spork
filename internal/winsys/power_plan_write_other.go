//go:build !windows

package winsys

// WritePowerTimeout returns ErrUnsupported.
func WritePowerTimeout(scheme string, setting PowerTimeoutSetting, source PowerSource, timeout PowerTimeout) error {
	return ErrUnsupported
}

// WritePowerAction returns ErrUnsupported.
func WritePowerAction(scheme string, setting PowerActionSetting, source PowerSource, action PowerAction) error {
	return ErrUnsupported
}

//go:build !windows

package winsys

// Device returns ErrUnsupported.
func Device() (DeviceInfo, error) {
	return DeviceInfo{}, ErrUnsupported
}

// OSVersion returns ErrUnsupported.
func OSVersion() (WindowsVersion, error) {
	return WindowsVersion{}, ErrUnsupported
}

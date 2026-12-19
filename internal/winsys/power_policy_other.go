//go:build !windows

package winsys

// PowerTimeoutSetByPolicy returns ErrUnsupported.
func PowerTimeoutSetByPolicy(setting PowerTimeoutSetting, source PowerSource) (bool, error) {
	return false, ErrUnsupported
}

// PowerActionSetByPolicy returns ErrUnsupported.
func PowerActionSetByPolicy(setting PowerActionSetting, source PowerSource) (bool, error) {
	return false, ErrUnsupported
}

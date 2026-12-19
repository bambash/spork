//go:build !windows

package winsys

// EffectivePowerMode returns ErrUnsupported.
func EffectivePowerMode() (PowerMode, error) {
	return PowerModeOther, ErrUnsupported
}

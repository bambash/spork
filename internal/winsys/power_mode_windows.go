package winsys

import (
	"fmt"
	"unsafe"
)

var procPowerGetEffectiveOverlayScheme = powrprof.NewProc("PowerGetEffectiveOverlayScheme")

// EffectivePowerMode returns the power mode that Windows uses now: the
// overlay of the power mode setting, after the battery saver.
//
// powrprof.dll exports PowerGetEffectiveOverlayScheme and Windows does not
// document it. The read fails, and calls nothing, when the call is missing.
func EffectivePowerMode() (PowerMode, error) {
	if err := findProcs(procPowerGetEffectiveOverlayScheme); err != nil {
		return PowerModeOther, fmt.Errorf("read power mode: %w", err)
	}
	var overlay guid
	result, _, _ := procPowerGetEffectiveOverlayScheme.Call(uintptr(unsafe.Pointer(&overlay)))
	if err := codeError(result); err != nil {
		return PowerModeOther, fmt.Errorf("read power mode: PowerGetEffectiveOverlayScheme: %w", err)
	}
	return powerModeFromOverlay(overlay), nil
}

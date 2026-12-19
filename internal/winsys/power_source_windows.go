package winsys

import (
	"fmt"
	"unsafe"
)

var procGetSystemPowerStatus = kernel32.NewProc("GetSystemPowerStatus")

// systemPowerStatus is the SYSTEM_POWER_STATUS structure. The blank fields
// are members that this package does not read.
type systemPowerStatus struct {
	acLineStatus       byte
	_                  byte // BatteryFlag
	batteryLifePercent byte
	systemStatusFlag   byte
	_                  uint32 // BatteryLifeTime
	_                  uint32 // BatteryFullLifeTime
}

// The size of SYSTEM_POWER_STATUS in the Windows header.
var (
	_ [unsafe.Sizeof(systemPowerStatus{}) - 12]struct{}
	_ [12 - unsafe.Sizeof(systemPowerStatus{})]struct{}
)

// SystemPowerStatus returns the power source of the machine, the charge of
// its battery, and whether the battery saver is on.
func SystemPowerStatus() (PowerStatus, error) {
	if err := findProcs(procGetSystemPowerStatus); err != nil {
		return PowerStatus{}, fmt.Errorf("read power status: %w", err)
	}
	var status systemPowerStatus
	result, _, callErr := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&status)))
	if !succeeded(result) {
		return PowerStatus{}, fmt.Errorf("read power status: GetSystemPowerStatus: %w", lastError(callErr))
	}
	return powerStatusFrom(status.acLineStatus, status.batteryLifePercent, status.systemStatusFlag), nil
}

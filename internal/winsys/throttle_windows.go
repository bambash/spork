package winsys

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetProcessInformation = kernel32.NewProc("GetProcessInformation")
	procSetProcessInformation = kernel32.NewProc("SetProcessInformation")
)

// processPowerThrottling is the value of PROCESS_INFORMATION_CLASS that
// selects the power throttling state.
const processPowerThrottling = 4

// processPowerThrottlingVersion is the version of the structure that this
// package fills: PROCESS_POWER_THROTTLING_CURRENT_VERSION.
const processPowerThrottlingVersion = 1

// processPowerThrottlingState is the PROCESS_POWER_THROTTLING_STATE
// structure.
type processPowerThrottlingState struct {
	version     uint32
	controlMask uint32
	stateMask   uint32
}

// The size of PROCESS_POWER_THROTTLING_STATE in the Windows header.
var (
	_ [unsafe.Sizeof(processPowerThrottlingState{}) - 12]struct{}
	_ [12 - unsafe.Sizeof(processPowerThrottlingState{})]struct{}
)

// PowerThrottling returns the power throttling state of the process. It
// needs ProcessQueryLimited. On a nil *Process it returns ErrNilHandle.
//
// The state says what was set for the process. For a kind that is
// ThrottleSystemManaged, Windows decides by itself, and the state does not
// say what Windows decided.
//
// The read needs a recent Windows 11. It is reported to work from build
// 22621, and by Microsoft's account an older build answers
// ERROR_INVALID_PARAMETER. No test has measured an older build.
func (p *Process) PowerThrottling() (PowerThrottling, error) {
	if p == nil {
		return PowerThrottling{}, nilHandle("read power throttling")
	}
	if err := findProcs(procGetProcessInformation); err != nil {
		return PowerThrottling{}, fmt.Errorf("read power throttling: %w", err)
	}
	state := processPowerThrottlingState{version: processPowerThrottlingVersion}
	result, _, callErr := procGetProcessInformation.Call(
		uintptr(p.handle),
		processPowerThrottling,
		uintptr(unsafe.Pointer(&state)),
		unsafe.Sizeof(state))
	if !succeeded(result) {
		return PowerThrottling{}, fmt.Errorf("read power throttling: GetProcessInformation: %w", lastError(callErr))
	}
	return throttlingFromMasks(state.controlMask, state.stateMask), nil
}

// SetPowerThrottling sets the power throttling state of the process. The
// call replaces the whole state: a kind that is ThrottleSystemManaged in the
// argument goes back to Windows. The state belongs to the process and ends
// with it. It needs ProcessSetInformation. On a nil *Process it returns
// ErrNilHandle.
//
// IgnoreTimerResolution needs Windows 11. Windows 10 knows ExecutionSpeed
// only, from version 1709, and is expected to answer a state that sets the
// other kind with ERROR_INVALID_PARAMETER. No test has measured an older
// build.
func (p *Process) SetPowerThrottling(throttling PowerThrottling) error {
	if p == nil {
		return nilHandle("set power throttling")
	}
	control, on, err := throttlingMasks(throttling)
	if err != nil {
		return fmt.Errorf("set power throttling: %w", err)
	}
	if err := findProcs(procSetProcessInformation); err != nil {
		return fmt.Errorf("set power throttling: %w", err)
	}
	state := processPowerThrottlingState{
		version:     processPowerThrottlingVersion,
		controlMask: control,
		stateMask:   on,
	}
	result, _, callErr := procSetProcessInformation.Call(
		uintptr(p.handle),
		processPowerThrottling,
		uintptr(unsafe.Pointer(&state)),
		unsafe.Sizeof(state))
	if !succeeded(result) {
		return fmt.Errorf("set power throttling: SetProcessInformation: %w", lastError(callErr))
	}
	return nil
}

// PriorityClass returns the priority class of the process. It needs
// ProcessQueryLimited. On a nil *Process it returns ErrNilHandle.
func (p *Process) PriorityClass() (PriorityClass, error) {
	if p == nil {
		return 0, nilHandle("read priority class")
	}
	class, err := windows.GetPriorityClass(p.handle)
	if err != nil {
		return 0, fmt.Errorf("read priority class: GetPriorityClass: %w", err)
	}
	return PriorityClass(class), nil
}

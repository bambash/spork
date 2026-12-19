package winsys

import "fmt"

// ProcessSetInformation is an access right for OpenProcess. It allows
// SetPowerThrottling.
const ProcessSetInformation uint32 = 0x0200

// ThrottleMode says who decides about one kind of power throttling for a
// process.
type ThrottleMode int

const (
	// ThrottleSystemManaged leaves the decision to Windows. A process is in
	// this state until someone changes it.
	ThrottleSystemManaged ThrottleMode = iota
	// ThrottleOff turns the throttling off for the process. Windows does
	// not turn it on by itself any more.
	ThrottleOff
	// ThrottleOn turns the throttling on for the process.
	ThrottleOn
)

// PowerThrottling is the power throttling state of a process. The zero value
// leaves both kinds of throttling to Windows.
type PowerThrottling struct {
	// ExecutionSpeed is the throttling of the execution speed. While it is
	// on, Windows runs the process for low power and not for speed. Windows
	// calls that EcoQoS.
	ExecutionSpeed ThrottleMode
	// IgnoreTimerResolution is the throttling of timers. While it is on,
	// Windows ignores the timer resolution that the process has asked for.
	IgnoreTimerResolution ThrottleMode
}

// PriorityClass is the priority class of a process. The numbers are the
// values of Windows.
type PriorityClass uint32

// The priority classes of Windows, from the lowest to the highest.
const (
	// PriorityClassIdle is IDLE_PRIORITY_CLASS.
	PriorityClassIdle PriorityClass = 0x00000040
	// PriorityClassBelowNormal is BELOW_NORMAL_PRIORITY_CLASS.
	PriorityClassBelowNormal PriorityClass = 0x00004000
	// PriorityClassNormal is NORMAL_PRIORITY_CLASS.
	PriorityClassNormal PriorityClass = 0x00000020
	// PriorityClassAboveNormal is ABOVE_NORMAL_PRIORITY_CLASS.
	PriorityClassAboveNormal PriorityClass = 0x00008000
	// PriorityClassHigh is HIGH_PRIORITY_CLASS.
	PriorityClassHigh PriorityClass = 0x00000080
	// PriorityClassRealtime is REALTIME_PRIORITY_CLASS.
	PriorityClassRealtime PriorityClass = 0x00000100
)

// Bits of the two masks of the PROCESS_POWER_THROTTLING_STATE structure. A
// bit in the control mask says that the caller decides about that kind of
// throttling. The same bit in the state mask then turns the throttling on.
const (
	throttleExecutionSpeed        uint32 = 0x1
	throttleIgnoreTimerResolution uint32 = 0x4
)

// throttlingMasks returns the control mask and the state mask for a power
// throttling state.
func throttlingMasks(throttling PowerThrottling) (control, state uint32, err error) {
	kinds := []struct {
		mode ThrottleMode
		bit  uint32
	}{
		{throttling.ExecutionSpeed, throttleExecutionSpeed},
		{throttling.IgnoreTimerResolution, throttleIgnoreTimerResolution},
	}
	for _, kind := range kinds {
		switch kind.mode {
		case ThrottleSystemManaged:
		case ThrottleOff:
			control |= kind.bit
		case ThrottleOn:
			control |= kind.bit
			state |= kind.bit
		default:
			return 0, 0, fmt.Errorf("no throttle mode has the number %d", kind.mode)
		}
	}
	return control, state, nil
}

// throttlingFromMasks returns the power throttling state that the two masks
// describe. Bits that this package does not know are left out.
func throttlingFromMasks(control, state uint32) PowerThrottling {
	mode := func(bit uint32) ThrottleMode {
		switch {
		case control&bit == 0:
			return ThrottleSystemManaged
		case state&bit == 0:
			return ThrottleOff
		default:
			return ThrottleOn
		}
	}
	return PowerThrottling{
		ExecutionSpeed:        mode(throttleExecutionSpeed),
		IgnoreTimerResolution: mode(throttleIgnoreTimerResolution),
	}
}

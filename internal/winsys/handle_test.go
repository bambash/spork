package winsys

import (
	"errors"
	"testing"
)

// This file has no build constraint: the test runs against the Windows code
// and against the code for other systems, and both must give the same error.
//
// On Windows no call below reaches the system. Each method returns before it
// uses its handle, so the test changes no power request and no process.
func TestMethodsOnANilPointer(t *testing.T) {
	var request *PowerRequest
	var process *Process
	calls := []struct {
		name string
		call func() error
	}{
		{"PowerRequest.Set", func() error { return request.Set(PowerRequestSystemRequired) }},
		{"PowerRequest.Clear", func() error { return request.Clear(PowerRequestSystemRequired) }},
		{"PowerRequest.Close", func() error { return request.Close() }},
		{"Process.PowerThrottling", func() error { _, err := process.PowerThrottling(); return err }},
		{"Process.SetPowerThrottling", func() error { return process.SetPowerThrottling(PowerThrottling{}) }},
		{"Process.PriorityClass", func() error { _, err := process.PriorityClass(); return err }},
	}
	for _, tt := range calls {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if !errors.Is(err, ErrNilHandle) {
				t.Errorf("error = %v, want ErrNilHandle", err)
			}
			if errors.Is(err, ErrUnsupported) {
				t.Errorf("error = %v, which is also ErrUnsupported: the error must be the same on every system", err)
			}
		})
	}
}

// A state that is not valid must not hide the nil pointer: the check of the
// pointer comes first.
func TestSetPowerThrottlingOnANilPointerWithABadState(t *testing.T) {
	var process *Process
	err := process.SetPowerThrottling(PowerThrottling{ExecutionSpeed: ThrottleMode(99)})
	if !errors.Is(err, ErrNilHandle) {
		t.Errorf("error = %v, want ErrNilHandle", err)
	}
}

//go:build !windows

package winsys

// The three methods return ErrNilHandle when they are called on a nil
// *Process, as they do on Windows.

// PowerThrottling returns ErrUnsupported.
func (p *Process) PowerThrottling() (PowerThrottling, error) {
	if p == nil {
		return PowerThrottling{}, nilHandle("read power throttling")
	}
	return PowerThrottling{}, ErrUnsupported
}

// SetPowerThrottling returns ErrUnsupported.
func (p *Process) SetPowerThrottling(throttling PowerThrottling) error {
	if p == nil {
		return nilHandle("set power throttling")
	}
	return ErrUnsupported
}

// PriorityClass returns ErrUnsupported.
func (p *Process) PriorityClass() (PriorityClass, error) {
	if p == nil {
		return 0, nilHandle("read priority class")
	}
	return 0, ErrUnsupported
}

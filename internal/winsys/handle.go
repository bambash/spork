package winsys

import (
	"errors"
	"fmt"
)

// ErrNilHandle is the error of a method that is called on a nil pointer. The
// methods of PowerRequest return it, and so do the methods PowerThrottling,
// SetPowerThrottling and PriorityClass of Process. They return it on every
// system, and they make no call to Windows then.
var ErrNilHandle = errors.New("winsys: the method was called on a nil pointer")

// nilHandle returns ErrNilHandle with what the method was doing.
func nilHandle(doing string) error {
	return fmt.Errorf("%s: %w", doing, ErrNilHandle)
}

package fleet

import (
	"context"
	"time"
)

// Clock is the time source of the fleet. A test passes a clock that it
// moves itself, so a load of ten seconds takes no time.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// Sleep waits for d, or until ctx ends. It returns nil after the whole
	// wait, and the error of ctx when ctx ended first.
	Sleep(ctx context.Context, d time.Duration) error
}

// systemClock is the real time.
type systemClock struct{}

// Now returns the time of the system.
func (systemClock) Now() time.Time { return time.Now() }

// Sleep waits for d on a timer of the system, or until ctx ends.
func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

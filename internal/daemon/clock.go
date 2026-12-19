package daemon

import (
	"context"
	"time"
)

// clock is the time source of the daemon. Tests replace it.
type clock interface {
	Now() time.Time
	// Sleep waits for d or until ctx ends. It returns the error of ctx when
	// ctx ended first.
	Sleep(ctx context.Context, d time.Duration) error
}

// realClock is the clock of the system.
type realClock struct{}

// Now returns the time of the system.
func (realClock) Now() time.Time { return time.Now() }

// Sleep waits for d or until ctx ends.
func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

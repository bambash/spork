package proc

import (
	"context"
	"time"
)

// clock is the time source of the package. Tests replace it.
type clock interface {
	now() time.Time
	// sleep waits for d or until ctx ends. It returns the error of ctx when
	// ctx ended first.
	sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) now() time.Time { return time.Now() }

func (realClock) sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

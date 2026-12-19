package fake

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestManualClockMovesOnlyWhenTold(t *testing.T) {
	clock := NewManualClock(testStart())
	if !clock.Now().Equal(testStart()) {
		t.Fatalf("Now() = %v, want the start", clock.Now())
	}
	clock.Advance(3 * time.Second)
	if err := clock.Sleep(context.Background(), 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := clock.Now().Sub(testStart()); got != 5*time.Second {
		t.Errorf("the clock moved by %v, want 5s", got)
	}
	// A sleep of no time, or of less, moves nothing.
	if err := clock.Sleep(context.Background(), -time.Second); err != nil {
		t.Fatal(err)
	}
	if got := clock.Now().Sub(testStart()); got != 5*time.Second {
		t.Errorf("a negative sleep moved the clock to %v", got)
	}

	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := clock.Sleep(ended, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("a sleep with an ended context: error = %v", err)
	}
	if got := clock.Now().Sub(testStart()); got != 5*time.Second {
		t.Errorf("a sleep with an ended context moved the clock to %v", got)
	}
}

func TestSystemClockWaits(t *testing.T) {
	var clock systemClock
	start := time.Now()
	if err := clock.Sleep(context.Background(), 30*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got := time.Since(start); got < 25*time.Millisecond {
		t.Errorf("a sleep of 30ms took %v", got)
	}
	if now := clock.Now(); now.Before(start) {
		t.Errorf("Now() = %v, which is before %v", now, start)
	}
	if err := clock.Sleep(context.Background(), 0); err != nil {
		t.Errorf("a sleep of no time: %v", err)
	}

	ended, cancel := context.WithCancel(context.Background())
	cancel()
	start = time.Now()
	for _, d := range []time.Duration{time.Hour, 0} {
		if err := clock.Sleep(ended, d); !errors.Is(err, context.Canceled) {
			t.Errorf("a sleep of %v with an ended context: error = %v", d, err)
		}
	}
	if got := time.Since(start); got > 5*time.Second {
		t.Errorf("a sleep with an ended context took %v", got)
	}
}

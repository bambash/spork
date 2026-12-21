package prep

import "time"

// Clock gives the time and the waits of the service. The daemon uses the system
// clock. Tests give a clock that does not wait.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// Sleep pauses for d.
	Sleep(d time.Duration)
	// After returns a channel that receives once, after d.
	After(d time.Duration) <-chan time.Time
	// Every returns a channel that receives every d, and a function that stops it.
	Every(d time.Duration) (ticks <-chan time.Time, stop func())
}

// systemClock is the clock of the system.
type systemClock struct{}

// Now returns the current time of the system.
func (systemClock) Now() time.Time { return time.Now() }

// Sleep pauses the calling goroutine for d.
func (systemClock) Sleep(d time.Duration) { time.Sleep(d) }

// After returns a channel that receives once, after d.
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Every returns a ticker's channel, and the function that stops the ticker.
func (systemClock) Every(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

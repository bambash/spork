package daemon

import (
	"errors"
	"log/slog"
	"testing"
	"time"
)

// TestStillWrittenFailsOpen checks that the rule holds a model only when the
// writer question gives "yes" twice. An error, or a "no" at either ask, lists
// the model.
func TestStillWrittenFailsOpen(t *testing.T) {
	type answer struct {
		held bool
		err  error
	}
	errNo := errors.New("no answer")
	tests := []struct {
		name    string
		answers []answer
		want    bool
	}{
		{"error at the first ask", []answer{{false, errNo}}, false},
		{"yes, then an error", []answer{{true, nil}, {false, errNo}}, false},
		{"no at the first ask", []answer{{false, nil}}, false},
		{"yes, then no", []answer{{true, nil}, {false, nil}}, false},
		{"yes twice", []answer{{true, nil}, {true, nil}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newModelLibrary(nil, slog.New(slog.DiscardHandler))
			n := 0
			l.held = func(string) (bool, error) {
				a := tt.answers[min(n, len(tt.answers)-1)]
				n++
				return a.held, a.err
			}
			if got := l.stillWritten("model.basalt"); got != tt.want {
				t.Errorf("stillWritten = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestFreshIsQuietTime checks the window of the fallback rule: a file with a
// problem is "still being written" for quietTime after its time, and for the
// same time before it.
func TestFreshIsQuietTime(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	l := newModelLibrary(nil, slog.New(slog.DiscardHandler))
	l.now = func() time.Time { return now }
	tests := []struct {
		age  time.Duration
		want bool
	}{
		{10 * time.Second, true},
		{29 * time.Second, true},
		{31 * time.Second, false},
		{-10 * time.Second, true},
		{-40 * time.Second, false},
	}
	for _, tt := range tests {
		if got := l.fresh(now.Add(-tt.age)); got != tt.want {
			t.Errorf("fresh at an age of %v = %v, want %v", tt.age, got, tt.want)
		}
	}
}

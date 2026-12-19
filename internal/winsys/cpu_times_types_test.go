package winsys

import (
	"testing"
	"time"
)

// The signature of SystemCPUTimes is the same on every system.
var _ func() (CPUTimes, error) = SystemCPUTimes

func TestFiletimeDuration(t *testing.T) {
	tests := []struct {
		low, high uint32
		want      time.Duration
	}{
		{0, 0, 0},
		{10, 0, time.Microsecond},
		{10_000_000, 0, time.Second},
		{0, 1, time.Duration(1<<32) * 100},
	}
	for _, tt := range tests {
		if got := filetimeDuration(tt.low, tt.high); got != tt.want {
			t.Errorf("filetimeDuration(%d, %d) = %v, want %v", tt.low, tt.high, got, tt.want)
		}
	}
}

package winsys

import (
	"testing"
	"time"
)

func TestTicksBetween(t *testing.T) {
	const halfRange = 1 << 31
	tests := []struct {
		name    string
		earlier uint32
		later   uint32
		want    time.Duration
	}{
		{"the same reading", 5000, 5000, 0},
		{"one minute later", 1000, 61000, time.Minute},
		{"the count started again at zero between the readings", 0xFFFFFF00, 0x100, 512 * time.Millisecond},
		{"the longest time that is taken as real", 0, halfRange - 1, (halfRange - 1) * time.Millisecond},
		{"the longest time that is taken as real, across the start at zero", 0xFFFFFFFF, halfRange - 2, (halfRange - 1) * time.Millisecond},
		// From here the reading called earlier is the newer one.
		{"the earlier reading is one millisecond newer", 5001, 5000, 0},
		{"the earlier reading is one minute newer", 61000, 1000, 0},
		{"the earlier reading is newer, and the count started again before it", 0x100, 0xFFFFFF00, 0},
		{"a difference of exactly 2^31 milliseconds", 0, halfRange, 0},
		{"a difference of 2^31 milliseconds, across the start at zero", 0xFFFFFFFF, halfRange - 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ticksBetween(tt.earlier, tt.later); got != tt.want {
				t.Errorf("ticksBetween(%d, %d) = %v, want %v", tt.earlier, tt.later, got, tt.want)
			}
		})
	}
}

package telemetry

import (
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

func TestCPUPercent(t *testing.T) {
	before := winsys.CPUTimes{Idle: 1000 * time.Second, Kernel: 1500 * time.Second, User: 500 * time.Second}
	tests := []struct {
		name  string
		after winsys.CPUTimes
		want  *float64
	}{
		{"a quarter busy", winsys.CPUTimes{Idle: 1300 * time.Second, Kernel: 1850 * time.Second, User: 550 * time.Second}, ptr(25.0)},
		{"all idle", winsys.CPUTimes{Idle: 1100 * time.Second, Kernel: 1600 * time.Second, User: 500 * time.Second}, ptr(0.0)},
		{"no time passed", before, nil},
		{"a counter went back", winsys.CPUTimes{Idle: 900 * time.Second, Kernel: 1600 * time.Second, User: 600 * time.Second}, nil},
		{"idle grew more than the whole", winsys.CPUTimes{Idle: 1300 * time.Second, Kernel: 1600 * time.Second, User: 500 * time.Second}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cpuPercent(before, tt.after)
			switch {
			case tt.want == nil && got != nil:
				t.Errorf("cpuPercent = %v, want nil", *got)
			case tt.want != nil && (got == nil || *got != *tt.want):
				t.Errorf("cpuPercent = %v, want %v", got, *tt.want)
			}
		})
	}
}

// ptr returns a pointer to a copy of v.
func ptr[T any](v T) *T { return &v }

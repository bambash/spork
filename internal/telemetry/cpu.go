package telemetry

import (
	"math"

	"github.com/bambash/spork/internal/winsys"
)

// cpuPercent returns the use of the processors between two readings, in
// percent of all logical processors together, with one decimal. It returns
// nil when no time passed between the readings, when a counter went back,
// or when the idle time grew more than the whole time: none of these can be
// right.
func cpuPercent(before, after winsys.CPUTimes) *float64 {
	if after.Idle < before.Idle || after.Kernel < before.Kernel || after.User < before.User {
		return nil
	}
	idle := after.Idle - before.Idle
	total := (after.Kernel - before.Kernel) + (after.User - before.User)
	if total <= 0 || idle > total {
		return nil
	}
	percent := math.Round(1000*float64(total-idle)/float64(total)) / 10
	return &percent
}

package winsys

import "time"

// CPUTimes holds the processor times of the whole machine since Windows
// started, added up over all logical processors.
//
// The use of the processors between two readings is the change of Kernel
// plus User, less the change of Idle, out of the change of Kernel plus User.
type CPUTimes struct {
	// Idle is the time that the processors were idle.
	Idle time.Duration
	// Kernel is the time in kernel mode. It holds Idle: Windows counts the
	// idle time as kernel time.
	Kernel time.Duration
	// User is the time in user mode.
	User time.Duration
}

// filetimeDuration turns the two halves of a FILETIME that holds a span of
// time into a duration. A FILETIME counts units of 100 nanoseconds.
func filetimeDuration(low, high uint32) time.Duration {
	return time.Duration(uint64(high)<<32|uint64(low)) * 100
}

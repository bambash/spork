package winsys

import "time"

// ticksBetween returns the time from one reading of the tick count of
// Windows to a later reading. The tick count is a number of milliseconds
// that starts again at zero after 2^32 milliseconds, about 49.7 days. The
// subtraction wraps in the same way, so the result is also right when the
// count started again between the two readings.
//
// A difference of 2^31 milliseconds or more means that the reading called
// earlier is in fact the newer one. The result is zero then. So the result
// is right when less than 2^31 milliseconds, about 24.9 days, lie between the
// two readings.
func ticksBetween(earlier, later uint32) time.Duration {
	elapsed := later - earlier
	if elapsed >= 1<<31 {
		return 0
	}
	return time.Duration(elapsed) * time.Millisecond
}

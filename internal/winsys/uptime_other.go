//go:build !windows

package winsys

import "time"

// Uptime returns ErrUnsupported.
func Uptime() (time.Duration, error) {
	return 0, ErrUnsupported
}

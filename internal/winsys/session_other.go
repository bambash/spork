//go:build !windows

package winsys

import "time"

// IdleTime returns ErrUnsupported.
func IdleTime() (time.Duration, error) {
	return 0, ErrUnsupported
}

// Session returns ErrUnsupported.
func Session() (SessionInfo, error) {
	return SessionInfo{}, ErrUnsupported
}

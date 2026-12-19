//go:build !windows

package daemon

import (
	"errors"
	"syscall"
)

// addressInUse reports whether a bind failed because the address and port
// are taken.
func addressInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}

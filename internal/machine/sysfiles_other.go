//go:build !linux

package machine

import "github.com/bambash/spork/internal/winsys"

// newSystemFiles returns the files of Linux. On this system there are none to
// read, so every read gives the error of the stubs of package winsys.
func newSystemFiles() SystemFiles {
	return noSystemFiles{}
}

// noSystemFiles is the SystemFiles of a system that is not Linux.
type noSystemFiles struct{}

// ReadFile returns winsys.ErrUnsupported.
func (noSystemFiles) ReadFile(SystemFile) ([]byte, error) {
	return nil, winsys.ErrUnsupported
}

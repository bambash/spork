package winsys

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// HeldForWriting reports whether a program has the file open for writing. It
// opens the file for reading only, and asks for a read lease. The kernel
// refuses the lease with EAGAIN while another open of the file can write. The
// lease is given back at once, so a writer that comes meanwhile waits for the
// length of the call and no more. A file system that gives no leases, and a
// file that Spork may not open, give an error: the caller then cannot tell.
// The error holds no path.
func HeldForWriting(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return false, fmt.Errorf("ask who writes a file: open: %w", err)
	}
	defer f.Close()
	_, err = unix.FcntlInt(f.Fd(), unix.F_SETLEASE, unix.F_RDLCK)
	switch {
	case err == nil:
		_, _ = unix.FcntlInt(f.Fd(), unix.F_SETLEASE, unix.F_UNLCK)
		return false, nil
	case errors.Is(err, unix.EAGAIN):
		return true, nil
	}
	return false, fmt.Errorf("ask who writes a file: read lease: %w", err)
}

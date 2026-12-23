package winsys

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// zfsSuperMagic is the magic number of ZFS, which x/sys/unix does not name.
const zfsSuperMagic = 0x2fc12fc1

// HeldForWriting reports whether a program has the file open for writing. It
// opens the file for reading only, and asks for a read lease. The kernel
// refuses the lease with EAGAIN while another open of the file can write. The
// lease is given back at once, so a writer that comes meanwhile waits for the
// length of the call and no more.
//
// EAGAIN means a writer only on a local file system. On NFS and SMB the
// client also answers EAGAIN when it holds no delegation or no lease, so the
// answer there is unknown and the call returns an error. The error holds no
// path.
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
		var st unix.Statfs_t
		if err := unix.Fstatfs(int(f.Fd()), &st); err != nil {
			return false, fmt.Errorf("ask who writes a file: file system: %w", err)
		}
		if leaseMeansWriter(st.Type) {
			return true, nil
		}
		return false, errors.New("ask who writes a file: the file system does not say whether a writer has the file")
	}
	return false, fmt.Errorf("ask who writes a file: read lease: %w", err)
}

// leaseMeansWriter reports whether EAGAIN for a read lease means that a writer
// has the file, on a file system of the given magic number. It is true only
// for local file systems. A network file system, such as NFS, SMB or 9p, also
// answers EAGAIN when it has no delegation or no lease, so for those the
// answer is unknown.
// The type parameter takes the type of the field on every system: int32 on
// some 32-bit systems, int64 on others.
func leaseMeansWriter[T int32 | int64](fsType T) bool {
	switch int64(fsType) {
	case unix.EXT4_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC,
		unix.TMPFS_MAGIC, unix.F2FS_SUPER_MAGIC, zfsSuperMagic, unix.OVERLAYFS_SUPER_MAGIC:
		return true
	}
	return false
}

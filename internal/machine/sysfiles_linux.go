package machine

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// newSystemFiles returns the files of the running Linux system.
func newSystemFiles() SystemFiles {
	return rootFiles{root: "/"}
}

// rootFiles reads the files of the list from under root. On Linux the root is
// "/", and a test gives a folder of its own.
type rootFiles struct {
	root string
}

// ReadFile tries each place of the file in order. It goes on to the next
// place only when the file is missing there. It never returns a part of a
// file: a file over its limit is an error.
func (r rootFiles) ReadFile(file SystemFile) ([]byte, error) {
	for _, rel := range file.paths() {
		data, err := readLimited(filepath.Join(r.root, rel), file.limit())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return data, err
	}
	return nil, fs.ErrNotExist
}

// paths returns the places of a file, relative to the root of the system, in
// the order in which Spork looks for it.
func (f SystemFile) paths() []string {
	switch f {
	case FileOSRelease:
		return []string{"etc/os-release", "usr/lib/os-release"}
	case FileCPUInfo:
		return []string{"proc/cpuinfo"}
	case FileProductName:
		return []string{"sys/class/dmi/id/product_name"}
	case FileProductVendor:
		return []string{"sys/class/dmi/id/sys_vendor"}
	case FileKernelRelease:
		return []string{"proc/sys/kernel/osrelease"}
	case FileMountInfo:
		return []string{"proc/self/mountinfo"}
	}
	return nil
}

// limit returns the largest size, in bytes, that Spork reads from a file. A
// real file of the list is far below it.
func (f SystemFile) limit() int64 {
	switch f {
	case FileOSRelease:
		return 64 << 10
	case FileCPUInfo:
		return 4 << 20
	case FileMountInfo:
		return 1 << 20
	}
	return 4 << 10
}

// readLimited reads a file of at most limit bytes. Its error holds the path
// of the file, so a caller must report it with cause, which leaves the path
// out.
func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrFileTooLarge
	}
	return data, nil
}

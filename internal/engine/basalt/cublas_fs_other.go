//go:build !windows

package basalt

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// osFolderSystem is the folder check on the real disk. Its calls are the only
// ones that the folder check makes outside a test.
type osFolderSystem struct{}

// Resolve returns the path with every link followed.
func (osFolderSystem) Resolve(path string) (string, error) {
	return filepath.EvalSymlinks(path)
}

// Entries returns at most limit+1 names of the folder dir.
func (osFolderSystem) Entries(dir string, limit int) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(limit + 1)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return names, err
}

// Lstat returns the entry at path, and the owner id of it when the system
// gives one.
func (osFolderSystem) Lstat(path string) (entryInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return entryInfo{}, err
	}
	var out entryInfo
	switch mode := info.Mode(); {
	case mode.IsDir():
		out.Kind = kindDir
	case mode&fs.ModeSymlink != 0:
		out.Kind = kindLink
	case mode.IsRegular():
		out.Kind = kindFile
	}
	out.Mode = info.Mode()
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		out.Owner, out.Known = int(st.Uid), true
	}
	return out, nil
}

// Readlink returns the target of the link at path.
func (osFolderSystem) Readlink(path string) (string, error) {
	return os.Readlink(path)
}

//go:build !windows

package basalt

import (
	"io/fs"
	"os"
	"syscall"
)

// ownerOf returns the owner id and the mode of a file or folder. known is
// false when the system gives no owner id.
func ownerOf(path string) (uid int, mode fs.FileMode, known bool, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, false, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, info.Mode(), false, nil
	}
	return int(st.Uid), info.Mode(), true, nil
}

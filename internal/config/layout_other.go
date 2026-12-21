//go:build !windows

package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// systemFolderOps gives the steps of Ensure on this system. The mode 0o700 of
// a new folder keeps it private, so only mkdirAll is used.
func systemFolderOps() folderOps {
	return folderOps{
		mkdirAll: os.MkdirAll,
		openness: statOpenness,
		resolve:  filepath.EvalSymlinks,
	}
}

// statOpenness reads the mode and the owner of a folder. os.Stat follows a
// link, so a link reads as the folder that it leads to.
func statOpenness(path string) (Openness, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Openness{}, err
	}
	if !info.IsDir() {
		return Openness{}, &fs.PathError{Op: "stat", Path: path, Err: syscall.ENOTDIR}
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Openness{}, errors.New("the owner of the folder is not known on this system")
	}
	trusted := stat.Uid == 0 || int(stat.Uid) == os.Getuid()
	return modeOpenness(info.Mode(), trusted), nil
}

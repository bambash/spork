//go:build !windows

package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// privacySystem gives the steps for the home folder on a system with mode
// bits. The rights are the mode, and the record is the mode in octal with the
// prefix "mode:". A POSIX access list needs no record: mode 0700 sets its mask
// to nothing, and the old mode sets the mask back.
//
// Every step opens the folder without following a link, so a folder that is
// swapped for a link is not changed.
func privacySystem() privacyOps {
	return privacyOps{
		admits:       "your account",
		recordPrefix: "mode:",
		link: func(path string) (bool, error) {
			info, err := os.Lstat(path)
			if err != nil {
				return false, err
			}
			return info.Mode()&os.ModeSymlink != 0, nil
		},
		keeps: keepsModes,
		owned: func(path string) (bool, error) {
			var st syscall.Stat_t
			if err := statFolder(path, &st); err != nil {
				return false, err
			}
			// Root's folder counts as not owned: the user cannot change it.
			return int(st.Uid) == os.Geteuid(), nil
		},
		profile:  os.UserHomeDir,
		openness: statOpenness,
		private: func(path string) (bool, error) {
			mode, err := folderMode(path)
			return mode&07777 == 0700, err
		},
		protect: func(path string) error {
			return withFolder(path, func(fd int) error {
				if err := syscall.Fchmod(fd, 0o700); err != nil {
					return fmt.Errorf("chmod: %w", err)
				}
				return nil
			})
		},
		record: func(path string) (string, error) {
			mode, err := folderMode(path)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("mode:%04o", mode&07777), nil
		},
		restore: restoreMode,
	}
}

// withFolder opens a folder without following a link, calls use with its
// descriptor and closes it. A path that is a link gives an error.
func withFolder(path string, use func(fd int) error) error {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer func() { _ = syscall.Close(fd) }()
	return use(fd)
}

// statFolder fills st with the status of a folder, without following a link.
func statFolder(path string, st *syscall.Stat_t) error {
	return withFolder(path, func(fd int) error {
		if err := syscall.Fstat(fd, st); err != nil {
			return &os.PathError{Op: "stat", Path: path, Err: err}
		}
		return nil
	})
}

// folderMode returns the mode bits of a folder, without following a link.
func folderMode(path string) (uint32, error) {
	var st syscall.Stat_t
	if err := statFolder(path, &st); err != nil {
		return 0, err
	}
	return modeBits(st.Mode), nil
}

// restoreMode sets the mode of the folder to the mode of the record, and reads
// it back. A record that is not a mode is refused, and so is a mode that has
// bits above 07777.
func restoreMode(path, record string) error {
	if !strings.HasPrefix(record, "mode:") {
		return errors.New("the record is not a mode")
	}
	mode, err := strconv.ParseUint(strings.TrimPrefix(record, "mode:"), 8, 32)
	if err != nil {
		return fmt.Errorf("read the mode of the record: %w", err)
	}
	if mode > 07777 {
		return errors.New("the mode of the record is out of range")
	}
	return withFolder(path, func(fd int) error {
		if err := syscall.Fchmod(fd, uint32(mode)); err != nil {
			return fmt.Errorf("chmod: %w", err)
		}
		var st syscall.Stat_t
		if err := syscall.Fstat(fd, &st); err != nil {
			return fmt.Errorf("stat: %w", err)
		}
		if modeBits(st.Mode)&07777 != uint32(mode) {
			return errors.New("the mode after the restore is not the mode of the record")
		}
		return nil
	})
}

// modeBits returns the mode of a status as a 32-bit number. The width of the
// field of the status differs between systems.
func modeBits[M uint16 | uint32](mode M) uint32 {
	return uint32(mode)
}

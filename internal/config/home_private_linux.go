//go:build linux

package config

import "syscall"

// Types of the file systems that keep no mode bits Spork can set: a Windows
// drive in WSL 2 (9p), FUSE, FAT, exFAT, NTFS and SMB.
var noModeFileSystems = map[uint32]bool{
	0x01021997: true, // 9p
	0x65735546: true, // FUSE
	0x4d44:     true, // FAT
	0x2011BAB0: true, // exFAT
	0x5346544e: true, // NTFS
	0x7366746e: true, // NTFS (fuseblk)
	0xFF534D42: true, // CIFS
	0xFE534D42: true, // SMB2
	0x517B:     true, // SMB
}

// keepsModes reports whether the volume of a folder keeps the mode bits that
// Spork sets. The verify step of the change catches any other file system that
// ignores chmod.
func keepsModes(path string) (bool, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return false, err
	}
	return !noModeFileSystems[uint32(st.Type)], nil
}

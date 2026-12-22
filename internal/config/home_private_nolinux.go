//go:build !windows && !linux

package config

// keepsModes reports that the volume keeps the mode bits. Only Linux has the
// file system table that tells the others apart; the verify step catches a
// volume that ignores chmod.
func keepsModes(path string) (bool, error) { return true, nil }

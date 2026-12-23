package winsys

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestLeaseMeansWriterOnlyOnLocalFileSystems checks which file systems give a
// writer answer to EAGAIN. The network file systems must not: their client
// answers EAGAIN when it holds no delegation, so a model would leave the list
// with no writer.
func TestLeaseMeansWriterOnlyOnLocalFileSystems(t *testing.T) {
	tests := []struct {
		name   string
		fsType int64
		want   bool
	}{
		{"ext4", unix.EXT4_SUPER_MAGIC, true},
		{"xfs", unix.XFS_SUPER_MAGIC, true},
		{"btrfs", unix.BTRFS_SUPER_MAGIC, true},
		{"tmpfs", unix.TMPFS_MAGIC, true},
		{"f2fs", unix.F2FS_SUPER_MAGIC, true},
		{"zfs", zfsSuperMagic, true},
		{"overlay", unix.OVERLAYFS_SUPER_MAGIC, true},
		{"nfs", unix.NFS_SUPER_MAGIC, false},
		{"smb2", unix.SMB2_SUPER_MAGIC, false},
		{"cifs", unix.CIFS_SUPER_MAGIC, false},
		{"9p", unix.V9FS_MAGIC, false},
		{"unknown", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := leaseMeansWriter(tt.fsType); got != tt.want {
				t.Errorf("leaseMeansWriter(%#x) = %v, want %v", tt.fsType, got, tt.want)
			}
		})
	}
}

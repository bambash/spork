//go:build !windows

package fetch

import (
	"archive/tar"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestExtractTarGzDropsUnsafeModes checks the exact mode that each entry has on
// disk. Setuid, setgid and world-writable bits never reach the disk. The test
// sets the umask to 0 for its run. The usual umask hides a world-write bit
// that the extract kept, so the test would pass with the bit in place.
func TestExtractTarGzDropsUnsafeModes(t *testing.T) {
	old := syscall.Umask(0)
	t.Cleanup(func() { syscall.Umask(old) })

	l := newLayout(t)
	const top = "pkg/"
	archive := writeTar(t, l.dir,
		tarEntry{name: top + "setuid", data: []byte("invented"), mode: 0o4755},
		tarEntry{name: top + "setgid", data: []byte("invented"), mode: 0o2755},
		tarEntry{name: top + "world-writable", data: []byte("invented"), mode: 0o666},
		tarEntry{name: top + "world-writable-program", data: []byte("invented"), mode: 0o777},
		tarEntry{name: top + "folder/", kind: tar.TypeDir, mode: 0o1777},
	)
	if err := extractTar(context.Background(), archive, l.dest, Limits{}); err != nil {
		t.Fatalf("ExtractTarGz: %v", err)
	}
	want := map[string]fs.FileMode{
		"pkg/setuid":                 0o755,
		"pkg/setgid":                 0o755,
		"pkg/world-writable":         0o644,
		"pkg/world-writable-program": 0o755,
		"pkg/folder":                 fs.ModeDir | 0o755,
	}
	for name, mode := range want {
		info, err := os.Lstat(filepath.Join(l.dest, filepath.FromSlash(name)))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if info.Mode() != mode {
			t.Errorf("%s: mode = %v, want %v", name, info.Mode(), mode)
		}
	}
}

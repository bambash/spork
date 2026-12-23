//go:build linux

package machine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestSystemFilesReadFromARoot writes the files of the list under a folder of
// the test, and reads them with a rootFiles that points there. No file of the
// real system is read.
func TestSystemFilesReadFromARoot(t *testing.T) {
	const (
		osRelease = "NAME=\"Example Linux\"\nVERSION_ID=\"1.0\"\n"
		kernel    = "6.8.0-45-generic\n"
		product   = "Example Tower 1\n"
	)
	write := func(t *testing.T, root, rel, text string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name  string
		setup func(t *testing.T, root string)
		file  SystemFile
		want  string
		err   error
	}{
		{"os-release in etc", func(t *testing.T, root string) {
			write(t, root, "etc/os-release", osRelease)
		}, FileOSRelease, osRelease, nil},
		{"os-release in usr/lib, when etc has none", func(t *testing.T, root string) {
			write(t, root, "usr/lib/os-release", osRelease)
		}, FileOSRelease, osRelease, nil},
		{"the first place wins", func(t *testing.T, root string) {
			write(t, root, "etc/os-release", osRelease)
			write(t, root, "usr/lib/os-release", "NAME=Other\n")
		}, FileOSRelease, osRelease, nil},
		{"kernel release", func(t *testing.T, root string) {
			write(t, root, "proc/sys/kernel/osrelease", kernel)
		}, FileKernelRelease, kernel, nil},
		{"product name", func(t *testing.T, root string) {
			write(t, root, "sys/class/dmi/id/product_name", product)
		}, FileProductName, product, nil},
		{"a missing file", func(t *testing.T, root string) {}, FileCPUInfo, "", fs.ErrNotExist},
		{"exactly at the limit", func(t *testing.T, root string) {
			write(t, root, "sys/class/dmi/id/product_name", strings.Repeat("a", 4096))
		}, FileProductName, strings.Repeat("a", 4096), nil},
		{"one byte over the limit", func(t *testing.T, root string) {
			write(t, root, "sys/class/dmi/id/product_name", strings.Repeat("a", 4097))
		}, FileProductName, "", ErrFileTooLarge},
		{"the mount table is read from its place", func(t *testing.T, root string) {
			write(t, root, "proc/self/mountinfo", mountTable(rootLine, drvfsLine))
		}, FileMountInfo, mountTable(rootLine, drvfsLine), nil},
		{"the mount table at its limit", func(t *testing.T, root string) {
			write(t, root, "proc/self/mountinfo", strings.Repeat("a", 1<<20))
		}, FileMountInfo, strings.Repeat("a", 1<<20), nil},
		{"the mount table one byte over its limit", func(t *testing.T, root string) {
			write(t, root, "proc/self/mountinfo", strings.Repeat("a", 1<<20+1))
		}, FileMountInfo, "", ErrFileTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.setup(t, root)
			got, err := rootFiles{root: root}.ReadFile(tt.file)
			switch {
			case tt.err == nil && err != nil:
				t.Fatalf("ReadFile error = %v, want none", err)
			case tt.err != nil && !errors.Is(err, tt.err):
				t.Fatalf("ReadFile error = %v, want %v", err, tt.err)
			}
			if string(got) != tt.want {
				t.Errorf("ReadFile = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestReadThisLinux reads the real system with a fake tool. It checks the
// rules of the profile and the words that name the system, and it logs no
// value that the files give.
func TestReadThisLinux(t *testing.T) {
	reader := New(Deps{
		Facts:   winsysFacts{},
		Tool:    &fakeTool{err: ErrToolMissing},
		Folders: func() Folders { return Folders{} },
		Now:     time.Now,
		GOOS:    "linux",
		GOARCH:  runtime.GOARCH,
		Files:   newSystemFiles(),
	})
	got, err := reader.Read(t.Context())
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	checkProfile(t, got)
	if got.OS != OSLinux {
		t.Errorf("OS = %q, want %q", got.OS, OSLinux)
	}
	if got.Linux == nil {
		t.Error("the Linux part is not set on Linux")
	}
	if got.Architecture != runtime.GOARCH {
		t.Errorf("Architecture = %q, want %q", got.Architecture, runtime.GOARCH)
	}
	if got.Windows != nil {
		t.Error("the profile of Linux holds a Windows part")
	}
}

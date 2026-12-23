package machine

import (
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
)

// wsl2Release is the kernel release of WSL2 that the profile reads as WSL2.
const wsl2Release = "5.15.167.4-microsoft-standard-WSL2\n"

// Lines of a mount table, in the shape the kernel writes. The first one is the
// recorded line of a Windows drive under WSL2, with another drive letter.
const (
	drvfsLine   = `408 358 0:119 / /mnt/c rw,noatime - 9p D:\134 rw,aname=drvfs;path=D:\;uid=1000;gid=1000;symlinkroot=/mnt/,cache=0x5,access=client,msize=65536,trans=fd,rfd=6,wfd=6`
	rootLine    = `1 0 8:1 / / rw,relatime - ext4 /dev/root rw`
	spaceLine   = `409 358 0:120 / /mnt/my\040drive rw,noatime - 9p E:\134 rw,aname=drvfs;path=E:\;uid=1000`
	dataLine    = `410 358 0:121 / /mnt/data rw,noatime - 9p F:\134 rw,aname=drvfs;path=F:\;uid=1000`
	shareLine   = `411 358 0:122 / /mnt/share rw,noatime - 9p share rw,aname=share;path=/srv`
	virtioLine  = `412 358 0:123 / /mnt/v rw,relatime - virtiofs share rw,relatime,aname=drvfs`
	overlayLine = `413 358 0:124 / /mnt/c/models rw,relatime - ext4 /dev/sdb1 rw`
)

// mountTable joins lines into a mount table.
func mountTable(lines ...string) string {
	return strings.Join(lines, "\n") + "\n"
}

// countingFiles is a SystemFiles that counts the reads of each file.
type countingFiles struct {
	fakeFiles
	reads map[SystemFile]int
}

// ReadFile counts the read and returns the recorded file.
func (c *countingFiles) ReadFile(file SystemFile) ([]byte, error) {
	c.reads[file]++
	return c.fakeFiles.ReadFile(file)
}

// linkResolver returns a resolver that maps the names of the test to their
// targets. A name that is not in the map does not resolve.
func linkResolver(targets map[string]string) func(string) (string, error) {
	return func(name string) (string, error) {
		if t, ok := targets[name]; ok {
			return t, nil
		}
		return "", fs.ErrNotExist
	}
}

// TestWindowsDriveFolders checks which folders are on a Windows drive. The
// rules hold on every system, because the test gives the files and the links.
func TestWindowsDriveFolders(t *testing.T) {
	identity := func(name string) (string, error) { return name, nil }
	tests := []struct {
		name    string
		release string
		table   string
		readErr error // the error of the mount table, when it cannot be read
		unknown bool  // the answer is unknown: the table cannot be read
		folders []string
		resolve func(string) (string, error)
		want    []string
	}{
		{
			name:    "a folder on the drive mount",
			release: wsl2Release,
			table:   mountTable(rootLine, drvfsLine),
			folders: []string{"/mnt/c/models"},
			resolve: identity,
			want:    []string{"/mnt/c/models"},
		},
		{
			name:    "the drive mount point itself",
			release: wsl2Release,
			table:   mountTable(rootLine, drvfsLine),
			folders: []string{"/mnt/c"},
			resolve: identity,
			want:    []string{"/mnt/c"},
		},
		{
			name:    "a mount point with a space is decoded",
			release: wsl2Release,
			table:   mountTable(rootLine, spaceLine),
			folders: []string{"/mnt/my drive/models"},
			resolve: identity,
			want:    []string{"/mnt/my drive/models"},
		},
		{
			name:    "a folder on the Linux disk",
			release: wsl2Release,
			table:   mountTable(rootLine, drvfsLine),
			folders: []string{"/srv/models"},
			resolve: identity,
		},
		{
			name:    "a folder whose name starts like a mount point",
			release: wsl2Release,
			table:   mountTable(rootLine, dataLine),
			folders: []string{"/mnt/data2/models"},
			resolve: identity,
		},
		{
			name:    "a folder under a drive, with the same name in front",
			release: wsl2Release,
			table:   mountTable(rootLine, dataLine),
			folders: []string{"/mnt/data/models"},
			resolve: identity,
			want:    []string{"/mnt/data/models"},
		},
		{
			name:    "a 9p mount that is no drive",
			release: wsl2Release,
			table:   mountTable(rootLine, shareLine),
			folders: []string{"/mnt/share/models"},
			resolve: identity,
		},
		{
			name:    "virtiofs is not a Windows drive, even with the drive option",
			release: wsl2Release,
			table:   mountTable(rootLine, virtioLine),
			folders: []string{"/mnt/v/models"},
			resolve: identity,
		},
		{
			name:    "a mount on top of the drive holds the folder",
			release: wsl2Release,
			table:   mountTable(rootLine, drvfsLine, overlayLine),
			folders: []string{"/mnt/c/models"},
			resolve: identity,
		},
		{
			name:    "a later mount on the same point wins",
			release: wsl2Release,
			table:   mountTable(rootLine, drvfsLine, `414 358 0:125 / /mnt/c rw - ext4 /dev/sdc1 rw`),
			folders: []string{"/mnt/c/models"},
			resolve: identity,
		},
		{
			name:    "a link to a folder on the drive",
			release: wsl2Release,
			table:   mountTable(rootLine, drvfsLine),
			folders: []string{"/srv/link-to-drive"},
			resolve: linkResolver(map[string]string{"/srv/link-to-drive": "/mnt/c/models"}),
			want:    []string{"/srv/link-to-drive"},
		},
		{
			name:    "a folder that does not resolve is left out",
			release: wsl2Release,
			table:   mountTable(rootLine, drvfsLine),
			folders: []string{"/mnt/c/gone"},
			resolve: linkResolver(nil),
		},
		{
			name:    "the folders keep their order",
			release: wsl2Release,
			table:   mountTable(rootLine, drvfsLine, spaceLine),
			folders: []string{"/mnt/my drive/a", "/srv/b", "/mnt/c/c"},
			resolve: identity,
			want:    []string{"/mnt/my drive/a", "/mnt/c/c"},
		},
		{
			name:    "not WSL2: a drive is no drive",
			release: "6.8.0-45-generic\n",
			table:   mountTable(rootLine, drvfsLine),
			folders: []string{"/mnt/c/models"},
			resolve: identity,
		},
		{
			name:    "WSL1 is not WSL2",
			release: "4.4.0-19041-Microsoft\n",
			table:   mountTable(rootLine, drvfsLine),
			folders: []string{"/mnt/c/models"},
			resolve: identity,
		},
		{
			name:    "a missing mount table gives none, and the answer is unknown",
			release: wsl2Release,
			readErr: fs.ErrNotExist,
			folders: []string{"/mnt/c/models"},
			resolve: identity,
			unknown: true,
		},
		{
			name:    "a mount table over its limit gives none, and the answer is unknown",
			release: wsl2Release,
			readErr: ErrFileTooLarge,
			folders: []string{"/mnt/c/models"},
			resolve: identity,
			unknown: true,
		},
		{
			name:    "a mount table that cannot be read gives none, and the answer is unknown",
			release: wsl2Release,
			readErr: errors.New("example failure"),
			folders: []string{"/mnt/c/models"},
			resolve: identity,
			unknown: true,
		},
		{
			name:    "a table with only damaged lines is known: none",
			release: wsl2Release,
			table:   "garbage\n - \n",
			folders: []string{"/mnt/c/models"},
			resolve: identity,
		},
		{
			name:    "a damaged table gives none",
			release: wsl2Release,
			table:   "408 358 0:119 / /mnt/c rw,noatime\n - \n\x00\xff garbage\n\n- 9p x\n",
			folders: []string{"/mnt/c/models"},
			resolve: identity,
		},
		{
			name:    "a cut line is skipped and the next one counts",
			release: wsl2Release,
			table:   "408 358 0:119 / /mnt/c rw,no" + "\n" + drvfsLine + "\n",
			folders: []string{"/mnt/c/models"},
			resolve: identity,
			want:    []string{"/mnt/c/models"},
		},
		{
			name:    "a mount point that is not absolute is no mount",
			release: wsl2Release,
			table:   mountTable(`414 358 0:126 / c rw - 9p D:\134 rw,aname=drvfs`),
			folders: []string{"/c/models"},
			resolve: identity,
		},
		{
			name:    "a table longer than the line cap: a drive after it is not read",
			release: wsl2Release,
			table:   strings.Repeat(rootLine+"\n", maxMountLines) + drvfsLine + "\n",
			folders: []string{"/mnt/c/models"},
			resolve: identity,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := &countingFiles{
				fakeFiles: fakeFiles{
					texts: map[SystemFile]string{
						FileKernelRelease: tt.release,
						FileMountInfo:     tt.table,
					},
					errs: map[SystemFile]error{},
				},
				reads: map[SystemFile]int{},
			}
			if tt.readErr != nil {
				files.errs[FileMountInfo] = tt.readErr
			}
			got, known := windowsDriveFolders(files, tt.resolve, tt.folders)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("windowsDriveFolders = %q, want %q", got, tt.want)
			}
			if known == tt.unknown {
				t.Errorf("known = %v, want %v", known, !tt.unknown)
			}
		})
	}
}

// TestWindowsDriveFoldersReadsNothingOffWSL2 checks that a system that is not
// WSL2 reads no mount table, and that no folder is resolved.
func TestWindowsDriveFoldersReadsNothingOffWSL2(t *testing.T) {
	resolved := 0
	files := &countingFiles{
		fakeFiles: fakeFiles{texts: map[SystemFile]string{
			FileKernelRelease: "6.8.0-45-generic\n",
			FileMountInfo:     mountTable(rootLine, drvfsLine),
		}},
		reads: map[SystemFile]int{},
	}
	resolve := func(name string) (string, error) {
		resolved++
		return name, nil
	}
	if got, _ := windowsDriveFolders(files, resolve, []string{"/mnt/c/models"}); got != nil {
		t.Errorf("windowsDriveFolders = %q, want none", got)
	}
	if files.reads[FileMountInfo] != 0 {
		t.Errorf("the mount table was read %d times, want none", files.reads[FileMountInfo])
	}
	if resolved != 0 {
		t.Errorf("%d folders were resolved, want none", resolved)
	}
}

// TestWindowsDriveFoldersReadErrors checks that a failed read of the kernel
// release gives none, and that no error reaches the caller.
func TestWindowsDriveFoldersReadErrors(t *testing.T) {
	files := fakeFiles{errs: map[SystemFile]error{FileKernelRelease: errors.New("example failure")}}
	if got, _ := windowsDriveFolders(files, linkResolver(nil), []string{"/mnt/c/models"}); got != nil {
		t.Errorf("windowsDriveFolders = %q, want none", got)
	}
}

// TestParseMountLine checks the fields that the parser keeps for each shape of
// line, including the lines that it leaves out.
func TestParseMountLine(t *testing.T) {
	tests := []struct {
		name string
		line string
		ok   bool
		want mount
	}{
		{"the drive line", drvfsLine, true, mount{point: "/mnt/c", fsType: "9p",
			options: []string{"rw", "aname=drvfs", "path=D:\\", "uid=1000", "gid=1000", "symlinkroot=/mnt/", "cache=0x5", "access=client", "msize=65536", "trans=fd", "rfd=6", "wfd=6"}}},
		{"the escaped space", spaceLine, true, mount{point: "/mnt/my drive", fsType: "9p",
			options: []string{"rw", "aname=drvfs", "path=E:\\", "uid=1000"}}},
		{"an escaped backslash in the point", `1 0 8:1 / /mnt/a\134b rw - ext4 /dev/x rw`, true, mount{point: `/mnt/a\b`, fsType: "ext4", options: []string{"rw"}}},
		{"a tab and a newline in the point", `1 0 8:1 / /mnt/a\011b\012c rw - ext4 /dev/x rw`, true, mount{point: "/mnt/a\tb\nc", fsType: "ext4", options: []string{"rw"}}},
		{"no separator", "408 358 0:119 / /mnt/c rw,noatime", false, mount{}},
		{"too few fields before the separator", "408 358 0:119 / - 9p x rw", false, mount{}},
		{"no type after the separator", "408 358 0:119 / /mnt/c rw - 9p", false, mount{}},
		{"a relative point", "408 358 0:119 / c rw - 9p x rw", false, mount{}},
		{"empty", "", false, mount{}},
		{"only the separator", " - ", false, mount{}},
		{"no options after the source", "408 358 0:119 / /mnt/c rw - 9p C:", true, mount{point: "/mnt/c", fsType: "9p"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseMountLine(tt.line)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("mount = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestHoldsByPathElements checks that a mount point holds a folder only at a
// "/" boundary: /mnt/c does not hold /mnt/cache.
func TestHoldsByPathElements(t *testing.T) {
	tests := []struct {
		point, p string
		want     bool
	}{
		{"/mnt/c", "/mnt/c", true},
		{"/mnt/c", "/mnt/c/models", true},
		{"/mnt/c", "/mnt/cache", false},
		{"/mnt/c", "/mnt/c2/models", false},
		{"/mnt/c", "/mnt", false},
		{"/", "/anything/at/all", true},
		{"/mnt/c/models", "/mnt/c/models/sub", true},
	}
	for _, tt := range tests {
		if got := holds(tt.point, tt.p); got != tt.want {
			t.Errorf("holds(%q, %q) = %v, want %v", tt.point, tt.p, got, tt.want)
		}
	}
}

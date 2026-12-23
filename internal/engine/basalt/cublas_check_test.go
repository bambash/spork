package basalt

import (
	"errors"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// fakeMe is the user of the daemon in the table tests.
const fakeMe = 1000

// fakeBase returns a full path under which the table places its folders. On
// Windows it is a UNC path, which is full and holds no colon.
func fakeBase(rel string) string {
	if runtime.GOOS == "windows" {
		return `\\srv\share` + strings.ReplaceAll(rel, "/", `\`)
	}
	return rel
}

// fakeDisk is a folder system that the test fills. A path that is not in the
// map does not exist.
type fakeDisk struct {
	entries  map[string]entryInfo
	targets  map[string]string
	resolves map[string]string
	broken   map[string]bool
}

func (d *fakeDisk) Resolve(path string) (string, error) {
	if r, ok := d.resolves[path]; ok {
		return r, nil
	}
	if _, ok := d.entries[path]; ok {
		return path, nil
	}
	return "", fs.ErrNotExist
}

func (d *fakeDisk) Entries(dir string, limit int) ([]string, error) {
	var names []string
	for p := range d.entries {
		if filepath.Dir(p) == dir {
			names = append(names, filepath.Base(p))
		}
	}
	slices.Sort(names)
	if len(names) > limit+1 {
		names = names[:limit+1]
	}
	return names, nil
}

func (d *fakeDisk) Lstat(path string) (entryInfo, error) {
	if d.broken[path] {
		return entryInfo{}, errors.New("broken")
	}
	info, ok := d.entries[path]
	if !ok {
		return entryInfo{}, fs.ErrNotExist
	}
	return info, nil
}

func (d *fakeDisk) Readlink(path string) (string, error) {
	t, ok := d.targets[path]
	if !ok {
		return "", errors.New("not a link")
	}
	return t, nil
}

// add puts an entry of the given kind, owner and mode at path.
func (d *fakeDisk) add(path string, kind entryKind, owner int, mode fs.FileMode) {
	d.entries[path] = entryInfo{Kind: kind, Owner: owner, Known: true, Mode: mode}
}

// link puts a link at path that leads to target. The link is owned by me.
func (d *fakeDisk) link(path, target string) {
	d.add(path, kindLink, fakeMe, 0o777)
	d.targets[path] = target
}

// newFakeDisk returns a folder of the daemon's user with both libraries in it.
func newFakeDisk(dir string) *fakeDisk {
	d := &fakeDisk{entries: map[string]entryInfo{}, targets: map[string]string{}, resolves: map[string]string{}, broken: map[string]bool{}}
	d.add(dir, kindDir, fakeMe, fs.ModeDir|0o755)
	for _, name := range LoaderLibraries() {
		d.add(filepath.Join(dir, name), kindFile, fakeMe, 0o644)
	}
	return d
}

// folderRow is one case of the table. says is a part of the message that the
// refusal must hold; an empty says means the folder passes.
type folderRow struct {
	name  string
	input string
	// dir is the folder that holds the entries. It is the input unless the row
	// sets a link to it.
	dir   string
	setup func(d *fakeDisk)
	says  string
}

func TestCublasFolderRules(t *testing.T) {
	dir := fakeBase("/opt/cublas")
	in := func(name string) string { return filepath.Join(dir, name) }
	rows := []folderRow{
		{name: "a good folder", input: dir, dir: dir},
		{name: "a folder of the daemon's user with a mode of 0700", input: dir, dir: dir,
			setup: func(d *fakeDisk) { d.add(dir, kindDir, fakeMe, fs.ModeDir|0o700) }},
		{name: "a folder that root owns", input: dir, dir: dir,
			setup: func(d *fakeDisk) { d.add(dir, kindDir, 0, fs.ModeDir|0o755) }},
		{name: "a relative folder", input: "cublas", dir: dir, says: "not a full path"},
		{name: "a folder with two dots", input: dir + string(filepath.Separator) + ".." + string(filepath.Separator) + "cublas", dir: dir, says: `has ".."`},
		{name: "a folder that does not exist", input: fakeBase("/opt/missing"), dir: fakeBase("/opt/missing"),
			setup: func(d *fakeDisk) { delete(d.entries, fakeBase("/opt/missing")) }, says: "does not exist"},
		{name: "a folder with a colon", input: fakeBase("/opt/a:b"), dir: fakeBase("/opt/a:b"), says: "colon, a semicolon or a dollar sign"},
		{name: "a folder with a semicolon", input: fakeBase("/opt/a;b"), dir: fakeBase("/opt/a;b"), says: "colon, a semicolon or a dollar sign"},
		{name: "a folder with a dollar sign", input: fakeBase("/opt/$LIB"), dir: fakeBase("/opt/$LIB"), says: "colon, a semicolon or a dollar sign"},
		{name: "a link to a folder with a colon", input: fakeBase("/opt/link"), dir: fakeBase("/opt/a:b"), says: "colon, a semicolon or a dollar sign",
			setup: func(d *fakeDisk) {
				d.resolves[fakeBase("/opt/link")] = fakeBase("/opt/a:b")
			}},
		{name: "a path that is not a folder", input: dir, dir: dir, says: "is not a folder",
			setup: func(d *fakeDisk) { d.add(dir, kindFile, fakeMe, 0o644) }},
		{name: "a folder that another account owns", input: dir, dir: dir, says: "another account can change",
			setup: func(d *fakeDisk) { d.add(dir, kindDir, 1001, fs.ModeDir|0o755) }},
		{name: "a folder that the group can change", input: dir, dir: dir, says: "another account can change",
			setup: func(d *fakeDisk) { d.add(dir, kindDir, fakeMe, fs.ModeDir|0o775) }},
		{name: "a folder whose owner is not known", input: dir, dir: dir, says: "another account can change",
			setup: func(d *fakeDisk) { d.entries[dir] = entryInfo{Kind: kindDir, Mode: fs.ModeDir | 0o755} }},
		{name: "a folder with more entries than the limit", input: dir, dir: dir, says: "more than",
			setup: func(d *fakeDisk) {
				for i := range maxFolderEntries {
					d.add(in("extra-"+itoa(i)), kindFile, fakeMe, 0o644)
				}
			}},
		{name: "a folder without libcublas.so.13", input: dir, dir: dir, says: "has no file libcublas.so.13",
			setup: func(d *fakeDisk) { delete(d.entries, in("libcublas.so.13")) }},
		{name: "a folder without libcublasLt.so.13", input: dir, dir: dir, says: "has no file libcublasLt.so.13",
			setup: func(d *fakeDisk) { delete(d.entries, in("libcublasLt.so.13")) }},
		{name: "a folder with glibc-hwcaps", input: dir, dir: dir, says: "glibc-hwcaps",
			setup: func(d *fakeDisk) { d.add(in("glibc-hwcaps"), kindDir, fakeMe, fs.ModeDir|0o755) }},
		{name: "a folder with tls", input: dir, dir: dir, says: "tls",
			setup: func(d *fakeDisk) { d.add(in("tls"), kindFile, fakeMe, 0o644) }},
		{name: "a subfolder of the daemon's user with mode 0755 passes", input: dir, dir: dir,
			setup: func(d *fakeDisk) { d.add(in("stubs"), kindDir, fakeMe, fs.ModeDir|0o755) }},
		{name: "a stubs subfolder of root with mode 0755 passes", input: dir, dir: dir,
			setup: func(d *fakeDisk) { d.add(in("stubs"), kindDir, 0, fs.ModeDir|0o755) }},
		{name: "a subfolder that another account owns", input: dir, dir: dir, says: "another account can change the folder stubs in",
			setup: func(d *fakeDisk) { d.add(in("stubs"), kindDir, 1001, fs.ModeDir|0o755) }},
		{name: "a subfolder with a world write bit", input: dir, dir: dir, says: "another account can change the folder stubs in",
			setup: func(d *fakeDisk) { d.add(in("stubs"), kindDir, fakeMe, fs.ModeDir|0o757) }},
		{name: "a subfolder with a group write bit", input: dir, dir: dir, says: "another account can change the folder stubs in",
			setup: func(d *fakeDisk) { d.add(in("stubs"), kindDir, fakeMe, fs.ModeDir|0o775) }},
		{name: "a library file that another account owns", input: dir, dir: dir, says: "another account can change the file libstdc++.so.6",
			setup: func(d *fakeDisk) { d.add(in("libstdc++.so.6"), kindFile, 1001, 0o644) }},
		{name: "a library file that the group can change", input: dir, dir: dir, says: "another account can change the file libcudart.so.13",
			setup: func(d *fakeDisk) { d.add(in("libcudart.so.13"), kindFile, fakeMe, 0o664) }},
		{name: "an entry that is neither a file nor a link", input: dir, dir: dir, says: "is not a regular file or a link",
			setup: func(d *fakeDisk) { d.add(in("fifo"), kindOther, fakeMe, 0o600) }},
		{name: "a link to a file in the folder", input: dir, dir: dir,
			setup: func(d *fakeDisk) {
				d.add(in("libcublas.so.13.1.2"), kindFile, 0, 0o644)
				d.link(in("libcudart.so.13"), in("libcublas.so.13.1.2"))
			}},
		{name: "a chain of two links in the folder", input: dir, dir: dir,
			setup: func(d *fakeDisk) {
				d.add(in("libcublas.so.13.1.2"), kindFile, 0, 0o644)
				d.link(in("libcudart.so.13"), in("libcublas.so.13"))
			}},
		{name: "a link to a file that another account owns", input: dir, dir: dir, says: "another account can change the file libw.so",
			setup: func(d *fakeDisk) {
				d.add(in("libw.so"), kindFile, 1001, 0o644)
				d.link(in("libz.so"), in("libw.so"))
			}},
		{name: "a link that another account owns", input: dir, dir: dir, says: "another account can change the link",
			setup: func(d *fakeDisk) {
				d.add(in("libz.so"), kindLink, 1001, 0o777)
				d.targets[in("libz.so")] = in("libcublas.so.13")
			}},
		{name: "a link that leads out of the folder", input: dir, dir: dir, says: "leads out of the folder",
			setup: func(d *fakeDisk) {
				d.add(fakeBase("/elsewhere/libz.so"), kindFile, fakeMe, 0o644)
				d.link(in("libz.so"), fakeBase("/elsewhere/libz.so"))
			}},
		{name: "a chain that leaves the folder and comes back", input: dir, dir: dir, says: "leads out of the folder",
			setup: func(d *fakeDisk) {
				d.link(in("libz.so"), in("libw.so"))
				d.link(in("libw.so"), fakeBase("/elsewhere/libz.so"))
			}},
		{name: "a link with a relative target that leaves by a parent", input: dir, dir: dir, says: "leads out of the folder",
			setup: func(d *fakeDisk) { d.link(in("libz.so"), filepath.Join("..", "libz.so")) }},
		{name: "a link with an unclean target", input: dir, dir: dir, says: "leads out of the folder",
			setup: func(d *fakeDisk) { d.link(in("libz.so"), "libcublas.so.13/") }},
		{name: "a link to a target that does not exist", input: dir, dir: dir, says: "does not lead to a file",
			setup: func(d *fakeDisk) { d.link(in("libz.so"), "missing.so") }},
		{name: "a link to a folder", input: dir, dir: dir, says: "is not a file",
			setup: func(d *fakeDisk) {
				d.add(in("sub"), kindDir, fakeMe, fs.ModeDir|0o755)
				d.link(in("libz.so"), "sub")
			}},
		{name: "a loop of links", input: dir, dir: dir, says: "too long",
			setup: func(d *fakeDisk) {
				d.link(in("libz.so"), "libw.so")
				d.link(in("libw.so"), "libz.so")
			}},
		{name: "an entry that Spork cannot read", input: dir, dir: dir, says: "Spork cannot read",
			setup: func(d *fakeDisk) {
				d.broken[in("libcudart.so.13")] = true
				d.add(in("libcudart.so.13"), kindFile, fakeMe, 0o644)
			}},
		{name: "a CUDA library folder with version links, root-owned libraries and a stubs folder", input: dir, dir: dir,
			setup: func(d *fakeDisk) {
				d.add(in("libcublas.so.13.1.2"), kindFile, 0, 0o755)
				d.add(in("libcublasLt.so.13.1.2"), kindFile, 0, 0o755)
				d.link(in("libcublas.so.13"), in("libcublas.so.13.1.2"))
				d.link(in("libcublasLt.so.13"), in("libcublasLt.so.13.1.2"))
				d.add(in("libcudart.so.13"), kindFile, 0, 0o755)
				d.add(in("libnvrtc.so.13"), kindFile, 0, 0o644)
				d.add(in("stubs"), kindDir, 0, fs.ModeDir|0o755)
			}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			d := newFakeDisk(row.dir)
			if row.input != row.dir {
				if _, ok := d.resolves[row.input]; !ok {
					d.resolves[row.input] = row.dir
				}
			}
			if row.setup != nil {
				row.setup(d)
			}
			resolved, err := checkLoaderFolder(d, row.input, "the folder of engines.cublas_dir", cublasDirKey, fakeMe)
			if row.says == "" {
				if err != nil {
					t.Fatalf("checkLoaderFolder = %v, want the folder to pass", err)
				}
				if resolved != row.dir {
					t.Errorf("resolved = %q, want %q", resolved, row.dir)
				}
				return
			}
			if !engine.HasCode(err, CodeCublasDir) {
				t.Fatalf("checkLoaderFolder = %v, want %s", err, CodeCublasDir)
			}
			if !strings.Contains(err.Error(), row.says) {
				t.Errorf("message %q does not hold %q", err.Error(), row.says)
			}
			if filepath.IsAbs(row.input) && strings.Contains(err.Error(), row.input) {
				t.Errorf("the message holds the folder: %q", err.Error())
			}
		})
	}
}

// itoa returns the decimal text of n, without a dependency on strconv.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// TestSafeOwnership is the owner rule of the folder and of a file. It is a pure
// function, so the table runs on every system.
func TestSafeOwnership(t *testing.T) {
	const me = 1000
	for _, tc := range []struct {
		kind  string
		uid   int
		known bool
		mode  fs.FileMode
		want  bool
	}{
		{"folder", me, true, fs.ModeDir | 0o755, true},
		{"folder", 0, true, fs.ModeDir | 0o755, true},
		{"folder", me, true, fs.ModeDir | 0o700, true},
		{"folder", 1001, true, fs.ModeDir | 0o755, false},
		{"folder", me, true, fs.ModeDir | 0o775, false},
		{"folder", me, true, fs.ModeDir | 0o757, false},
		{"folder", me, false, fs.ModeDir | 0o755, false},
		{"file", me, true, 0o644, true},
		{"file", 0, true, 0o644, true},
		{"file", me, true, 0o600, true},
		{"file", me, true, 0o666, false},
		{"file", me, true, 0o664, false},
		{"file", 1001, true, 0o644, false},
		{"file", me, false, 0o644, false},
	} {
		if got := safeOwnership(tc.uid, tc.known, tc.mode, me); got != tc.want {
			t.Errorf("%s owned by %d (known %v) with mode %v: safe = %v, want %v", tc.kind, tc.uid, tc.known, tc.mode, got, tc.want)
		}
	}
}

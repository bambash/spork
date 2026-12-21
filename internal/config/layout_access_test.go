package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/winsys"
)

func TestIsUnder(t *testing.T) {
	tests := []struct {
		name          string
		parent, child string
		want          bool
	}{
		{"the folder itself", `C:\Users\ada`, `C:\Users\ada`, true},
		{"a folder below", `C:\Users\ada`, `C:\Users\ada\AppData\Local\Spork`, true},
		{"another case", `C:\Users\Ada`, `c:\users\ADA\appdata\spork`, true},
		{"forward slashes", `C:\Users\ada`, `C:/Users/ada/data`, true},
		{"a trailing separator", `C:\Users\ada\`, `C:\Users\ada\data`, true},
		{"dots in the path", `C:\Users\ada`, `C:\Users\ada\data\..\more`, true},
		{"a sibling with the same prefix", `C:\Users\ada`, `C:\Users\adam\data`, false},
		{"a dot-dot out of the folder", `C:\Users\ada`, `C:\Users\ada\..\bob`, false},
		{"a dot-dot out of the volume", `C:\Users\ada`, `C:\..\..\Users\ada\x`, true},
		{"another drive", `C:\Users\ada`, `D:\Users\ada\data`, false},
		{"the parent of the folder", `C:\Users\ada`, `C:\Users`, false},
		{"a drive root as the profile", `C:\`, `C:\data`, true},
		{"no profile", ``, `C:\data`, false},
		{"no folder", `C:\Users\ada`, ``, false},
	}
	for _, tt := range tests {
		if got := isUnder(tt.parent, tt.child); got != tt.want {
			t.Errorf("%s: isUnder(%q, %q) = %v, want %v", tt.name, tt.parent, tt.child, got, tt.want)
		}
	}
}

// calls records the steps that a fake took, and holds the access lists that
// the fake reports.
type calls struct {
	log []string
	// protected holds the folders that were made or set owner only.
	protected map[string]bool
	// lists holds a list for a path, which replaces the default.
	lists map[string]winsys.AccessList
	// open holds the openness that the fake rule reports for a folder. A
	// folder that exists and is not in it is private.
	open map[string]Openness
}

func (c *calls) add(s string) { c.log = append(c.log, s) }
func (c *calls) has(s string) bool {
	for _, got := range c.log {
		if got == s {
			return true
		}
	}
	return false
}

var (
	ownerOnlyList = winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: true, Entries: []winsys.AccessEntry{
		{Trustee: winsys.TrusteeCurrentUser, Allow: true, FullControl: true},
		{Trustee: winsys.TrusteeSystem, Allow: true, FullControl: true},
	}}
	inheritedList = winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Entries: []winsys.AccessEntry{
		{Trustee: winsys.TrusteeCurrentUser, Allow: true, FullControl: true, Inherited: true},
	}}
	openList = winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Entries: []winsys.AccessEntry{
		{Trustee: winsys.TrusteeOther, Allow: true, Inherited: true},
	}}
)

// fakeFolderOps makes folders for real inside a temporary folder and records
// which step made each one. The profile is an invented folder. A folder that
// was made or protected reports an owner-only list, what is inside it reports
// an inherited list, and anything else reports an open list.
func fakeFolderOps(c *calls, profile string) folderOps {
	if c.protected == nil {
		c.protected = map[string]bool{}
	}
	return folderOps{
		ownerOnly: true,
		mkdirAll: func(path string, perm os.FileMode) error {
			c.add("mkdirAll " + filepath.Base(path))
			return os.MkdirAll(path, perm)
		},
		mkdirOwnerOnly: func(path string) error {
			c.add("mkdirOwnerOnly " + filepath.Base(path))
			if err := os.Mkdir(path, 0o700); err != nil {
				return err
			}
			c.protected[path] = true
			return nil
		},
		access: func(path string) (winsys.AccessList, error) {
			c.add("access " + filepath.Base(path))
			if list, ok := c.lists[path]; ok {
				return list, nil
			}
			switch {
			case c.protected[path]:
				return ownerOnlyList, nil
			case c.protected[filepath.Dir(path)]:
				return inheritedList, nil
			}
			return openList, nil
		},
		protect: func(path string) error {
			c.add("protect " + filepath.Base(path))
			c.protected[path] = true
			return nil
		},
		keeps: func(string) (bool, error) { return true, nil },
		reparse: func(path string) (bool, error) {
			info, err := os.Lstat(path)
			if err != nil {
				return false, err
			}
			return info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0, nil
		},
		profile: func() (string, error) { return profile, nil },
		openness: func(path string) (Openness, error) {
			if _, err := os.Stat(path); err != nil {
				return Openness{}, err
			}
			return c.open[path], nil
		},
		resolve: func(path string) (string, error) { return path, nil },
	}
}

func TestMakeHomeDecision(t *testing.T) {
	parent := t.TempDir()
	tests := []struct {
		name    string
		profile string
		want    string
	}{
		{"a home outside the profile", filepath.Join(parent, "elsewhere"), "mkdirOwnerOnly home"},
		{"a home under the profile", parent, "mkdirAll home"},
	}
	for _, tt := range tests {
		home := filepath.Join(parent, strings.ReplaceAll(tt.name, " ", "-"), "home")
		var c calls
		ops := fakeFolderOps(&c, tt.profile)
		if err := (Layout{Home: home}).makeHome(ops); err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if !c.has(tt.want) {
			t.Errorf("%s: steps %q, want %q", tt.name, c.log, tt.want)
		}
		if info, err := os.Stat(home); err != nil || !info.IsDir() {
			t.Errorf("%s: the home was not made", tt.name)
		}
	}
}

func TestMakeHomeRefusesAVolumeWithoutAccessLists(t *testing.T) {
	var c calls
	ops := fakeFolderOps(&c, filepath.Join(t.TempDir(), "profile"))
	ops.keeps = func(string) (bool, error) { return false, nil }
	ops.mkdirOwnerOnly = func(string) error { return errors.New("this volume keeps no access lists") }
	err := (Layout{Home: filepath.Join(t.TempDir(), "home")}).makeHome(ops)
	wantNoAccessLists(t, err)
}

// wantNoAccessLists checks the Problem for a volume without access lists.
func wantNoAccessLists(t *testing.T, err error) {
	t.Helper()
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeHomeUnprotected {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeHomeUnprotected)
	}
	for _, want := range []string{"NTFS", EnvHome, "access lists"} {
		if !strings.Contains(p.Message, want) {
			t.Errorf("message %q lacks %q", p.Message, want)
		}
	}
}

func TestMakeHomeLeavesAHomeThatExists(t *testing.T) {
	home := t.TempDir()
	var c calls
	ops := fakeFolderOps(&c, filepath.Join(t.TempDir(), "profile"))
	if err := (Layout{Home: home}).makeHome(ops); err != nil {
		t.Fatal(err)
	}
	for _, step := range c.log {
		if strings.HasPrefix(step, "mkdirOwnerOnly") || strings.HasPrefix(step, "protect") {
			t.Errorf("step %q on a home that exists", step)
		}
	}
}

func TestMakeHomeReportsAnOwnerOnlyFolderThatCannotBeMade(t *testing.T) {
	cause := errors.New("boom")
	var c calls
	ops := fakeFolderOps(&c, filepath.Join(t.TempDir(), "profile"))
	ops.mkdirOwnerOnly = func(string) error { return cause }
	err := (Layout{Home: filepath.Join(t.TempDir(), "home")}).makeHome(ops)
	if !errors.Is(err, cause) {
		t.Errorf("error = %v, want the cause", err)
	}
}

func TestMakeHomeWithAProfileThatCannotBeFound(t *testing.T) {
	var c calls
	ops := fakeFolderOps(&c, "")
	ops.profile = func() (string, error) { return "", errors.New("no profile") }
	if err := (Layout{Home: filepath.Join(t.TempDir(), "home")}).makeHome(ops); err != nil {
		t.Fatal(err)
	}
	if !c.has("mkdirOwnerOnly home") {
		t.Errorf("steps %q, want the home made owner only", c.log)
	}
}

func TestMakeRun(t *testing.T) {
	tests := []struct {
		name   string
		exists bool
		list   *winsys.AccessList
		want   string
		not    string
	}{
		{"no run folder", false, nil, "mkdirOwnerOnly run", "protect run"},
		{"a run folder that admits others", true, nil, "protect run", "mkdirOwnerOnly run"},
		{"a run folder that is owner only", true, &ownerOnlyList, "access run", "protect run"},
	}
	for _, tt := range tests {
		l := Layout{Home: t.TempDir()}
		var c calls
		ops := fakeFolderOps(&c, "")
		if tt.exists {
			if err := os.Mkdir(l.RunDir(), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if tt.list != nil {
			c.lists = map[string]winsys.AccessList{l.RunDir(): *tt.list}
		}
		if err := l.makeRun(ops); err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if !c.has(tt.want) || c.has(tt.not) {
			t.Errorf("%s: steps %q, want %q and not %q", tt.name, c.log, tt.want, tt.not)
		}
	}
}

func TestMakeRunRefusesAVolumeWithoutAccessLists(t *testing.T) {
	var c calls
	ops := fakeFolderOps(&c, "")
	ops.keeps = func(string) (bool, error) { return false, nil }
	l := Layout{Home: t.TempDir()}
	wantNoAccessLists(t, l.makeRun(ops))
	if _, err := os.Stat(l.RunDir()); err == nil {
		t.Error("the run folder was made on a volume that keeps no access lists")
	}
}

func TestMakeRunFailsWithAProblem(t *testing.T) {
	cause := errors.New("boom")
	tests := []struct {
		name  string
		exist bool
		set   func(c *calls, ops *folderOps, run string)
	}{
		{"the folder cannot be made", false, func(c *calls, ops *folderOps, run string) { ops.mkdirOwnerOnly = func(string) error { return cause } }},
		{"the list cannot be read", true, func(c *calls, ops *folderOps, run string) {
			ops.access = func(string) (winsys.AccessList, error) { return winsys.AccessList{}, cause }
		}},
		{"the list cannot be set", true, func(c *calls, ops *folderOps, run string) { ops.protect = func(string) error { return cause } }},
		{"the volume cannot be asked", false, func(c *calls, ops *folderOps, run string) {
			ops.keeps = func(string) (bool, error) { return false, cause }
		}},
		{"the attributes cannot be read", true, func(c *calls, ops *folderOps, run string) {
			ops.reparse = func(string) (bool, error) { return false, cause }
		}},
	}
	for _, tt := range tests {
		l := Layout{Home: t.TempDir()}
		if tt.exist {
			if err := os.Mkdir(l.RunDir(), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		var c calls
		ops := fakeFolderOps(&c, "")
		tt.set(&c, &ops, l.RunDir())
		err := l.ensure(ops)
		wantUnprotected(t, tt.name, err, cause)
	}
}

// wantUnprotected checks a Problem with the code home_unprotected whose
// message says what to do. A nil cause is not checked.
func wantUnprotected(t *testing.T, name string, err, cause error) Problem {
	t.Helper()
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeHomeUnprotected || cause != nil && !errors.Is(err, cause) {
		t.Errorf("%s: error = %#v, want a Problem with the code %s", name, err, CodeHomeUnprotected)
		return p
	}
	for _, want := range []string{"admin token", EnvHome, "private"} {
		if !strings.Contains(p.Message, want) {
			t.Errorf("%s: message %q lacks %q", name, p.Message, want)
		}
	}
	return p
}

func TestMakeRunRefusesAFolderThatAnotherAccountOwns(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	if err := os.Mkdir(l.RunDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	// The list looks right. The owner is another account.
	foreign := ownerOnlyList
	foreign.Owner = winsys.TrusteeOther
	c := calls{lists: map[string]winsys.AccessList{l.RunDir(): foreign}}
	err := l.ensure(fakeFolderOps(&c, ""))
	wantUnprotected(t, "owned by another account", err, nil)
	if c.has("protect run") {
		t.Error("Ensure changed the list of a folder that another account owns")
	}
}

func TestMakeRunRefusesALink(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	var c calls
	ops := fakeFolderOps(&c, "")
	// The fake reports the folder as a reparse point, as Windows does for a
	// symbolic link and for a junction.
	ops.reparse = func(string) (bool, error) { return true, nil }
	if err := os.Mkdir(l.RunDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	err := l.ensure(ops)
	wantUnprotected(t, "a link", err, nil)
	if c.has("protect run") || c.has("access run") {
		t.Errorf("steps %q on a link, want none", c.log)
	}
}

func TestMakeRunChecksTheListAgainAfterTheChange(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	if err := os.Mkdir(l.RunDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	var c calls
	ops := fakeFolderOps(&c, "")
	// The call reports success and changes nothing.
	ops.protect = func(string) error { return nil }
	wantUnprotected(t, "a change that did not work", l.ensure(ops), nil)
}

func TestMakeRunWalksTheContents(t *testing.T) {
	ownerOnlyChild := ownerOnlyList
	tests := []struct {
		name string
		list winsys.AccessList
		ok   bool
	}{
		{"an inherited entry", inheritedList, true},
		{"an owner-only file", ownerOnlyChild, true},
		{"a file open to others", openList, false},
		{"a file that another account owns", winsys.AccessList{Owner: winsys.TrusteeOther, Entries: inheritedList.Entries}, false},
		{"a protected list that admits others", winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: true, Entries: openList.Entries}, false},
	}
	for _, tt := range tests {
		l := Layout{Home: t.TempDir()}
		inner := filepath.Join(l.RunDir(), "inner")
		file := filepath.Join(inner, "admin.token")
		if err := os.MkdirAll(inner, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		c := calls{lists: map[string]winsys.AccessList{file: tt.list}}
		err := l.ensure(fakeFolderOps(&c, ""))
		if tt.ok {
			if err != nil {
				t.Errorf("%s: %v", tt.name, err)
			}
			continue
		}
		p := wantUnprotected(t, tt.name, err, nil)
		want := filepath.Join("run", "inner", "admin.token")
		if !strings.Contains(p.Message, want) {
			t.Errorf("%s: message %q does not name %q", tt.name, p.Message, want)
		}
	}
}

func TestMakeRunLeavesAFileInTheWay(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	if err := os.WriteFile(l.RunDir(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var c calls
	err := l.ensure(fakeFolderOps(&c, ""))
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeHomeUnwritable {
		t.Errorf("error = %#v, want a Problem with the code %s", err, CodeHomeUnwritable)
	}
}

var (
	openToChange = Openness{Change: true, Read: true, Reason: Reason{Holder: HolderOther, Right: RightChange}}
	openToRead   = Openness{Read: true, Reason: Reason{Holder: HolderOther, Right: RightRead}}
)

// wantHomeOpen checks a Problem with the code home_open that names the folder
// and the next step.
func wantHomeOpen(t *testing.T, err error, folder string) Problem {
	t.Helper()
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeHomeOpen {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeHomeOpen)
	}
	for _, want := range []string{folder, EnvHome} {
		if !strings.Contains(p.Message, want) {
			t.Errorf("message %q lacks %q", p.Message, want)
		}
	}
	return p
}

func TestEnsureRefusesAHomeOpenToChange(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	c := calls{open: map[string]Openness{l.Home: openToChange}}
	p := wantHomeOpen(t, l.ensure(fakeFolderOps(&c, "")), l.Home)
	if !strings.Contains(p.Message, "spork doctor") {
		t.Errorf("message %q does not name spork doctor", p.Message)
	}
	entries, err := os.ReadDir(l.Home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("Ensure made %d entries in a home that it refused", len(entries))
	}
	for _, step := range c.log {
		if strings.HasPrefix(step, "protect") || strings.HasPrefix(step, "mkdirOwnerOnly") {
			t.Errorf("step %q on a home that Ensure refused", step)
		}
	}
}

func TestEnsureRefusesAnOpenEnginesOrToolsFolder(t *testing.T) {
	for _, folder := range []func(Layout) string{Layout.EnginesDir, Layout.ToolsDir} {
		l := Layout{Home: t.TempDir()}
		dir := folder(l)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		c := calls{open: map[string]Openness{dir: openToChange}}
		wantHomeOpen(t, l.ensure(fakeFolderOps(&c, "")), dir)
		if _, err := os.Stat(l.RunDir()); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the run folder was made in a home that Ensure refused: %v", filepath.Base(dir), err)
		}
	}
}

func TestEnsureRefusesALinkToAnOpenFolder(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	target := t.TempDir()
	if err := os.Mkdir(l.EnginesDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	c := calls{open: map[string]Openness{target: openToChange}}
	ops := fakeFolderOps(&c, "")
	// The fake treats the engines folder as a link to target.
	ops.resolve = func(path string) (string, error) {
		if path == l.EnginesDir() {
			return target, nil
		}
		return path, nil
	}
	wantHomeOpen(t, l.ensure(ops), l.EnginesDir())
}

func TestEnsureRefusesAnEnginesFolderOnAVolumeWithoutAccessLists(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	if err := os.Mkdir(l.EnginesDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	var c calls
	ops := fakeFolderOps(&c, "")
	ops.keeps = fakeKeeps(l.EnginesDir())
	p := wantHomeOpen(t, l.ensure(ops), l.EnginesDir())
	if !strings.Contains(p.Message, "NTFS") {
		t.Errorf("message %q does not name NTFS", p.Message)
	}
}

// A home on a volume without access lists keeps the code and the words of the
// run folder rule.
func TestEnsureLeavesAHomeWithoutAccessListsToTheRunRule(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	var c calls
	ops := fakeFolderOps(&c, "")
	ops.keeps = fakeKeeps(l.Home)
	wantNoAccessLists(t, l.ensure(ops))
}

func TestEnsureAcceptsAFolderOpenToReading(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	if err := os.Mkdir(l.EnginesDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	c := calls{open: map[string]Openness{l.Home: openToRead, l.EnginesDir(): openToRead}}
	if err := l.ensure(fakeFolderOps(&c, "")); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := os.Stat(l.ToolsDir()); err != nil {
		t.Errorf("the tools folder was not made: %v", err)
	}
}

// A list that cannot be read is no proof of an open folder, so Ensure does not
// refuse on it.
func TestEnsureAcceptsAFolderItCannotRead(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	var c calls
	ops := fakeFolderOps(&c, "")
	ops.openness = func(string) (Openness, error) { return Openness{}, errors.New("access is denied") }
	if err := l.ensure(ops); err != nil {
		t.Fatalf("ensure: %v, want no refusal for a list that cannot be read", err)
	}
}

func TestEnsurePassesAHomeThatItMakes(t *testing.T) {
	parent := t.TempDir()
	l := Layout{Home: filepath.Join(parent, "data", "spork")}
	var c calls
	if err := l.ensure(fakeFolderOps(&c, filepath.Join(parent, "profile"))); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if !c.has("mkdirOwnerOnly spork") {
		t.Errorf("steps %q, want the home made owner only", c.log)
	}
}

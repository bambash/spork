package config

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/bambash/spork/internal/winsys"
)

// needAccessLists returns a temporary folder on a volume that keeps access
// lists, for a test that reads them. The test logs counts and kinds, never a
// name or a path.
func needAccessLists(t *testing.T) string {
	t.Helper()
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads access lists of the real machine: tools/preflight.ps1 runs it with SPORK_TEST_HARDWARE=1")
	}
	dir := t.TempDir()
	keeps, err := winsys.KeepsAccessLists(dir)
	if err != nil {
		t.Fatalf("KeepsAccessLists of the temporary folder: %v", err)
	}
	if !keeps {
		t.Skip("the volume of the temporary folder keeps no access lists")
	}
	return dir
}

func accessOf(t *testing.T, path string) winsys.AccessList {
	t.Helper()
	list, err := winsys.Access(path)
	if err != nil {
		t.Fatalf("Access: %v", err)
	}
	return list
}

func TestEnsureMakesTheRunFolderOwnerOnly(t *testing.T) {
	dir := needAccessLists(t)
	l := Layout{Home: filepath.Join(dir, "spork")}
	if err := l.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	run := accessOf(t, l.RunDir())
	t.Logf("run folder: protected=%v, %d entries", run.Protected, len(run.Entries))
	if !run.OwnerOnly() || len(run.Entries) != 3 {
		t.Errorf("the run folder: OwnerOnly() = %v with %d entries, want true with 3", run.OwnerOnly(), len(run.Entries))
	}
	// A file that is made in the run folder in the usual way takes the list.
	token := l.AdminTokenFile()
	if err := os.WriteFile(token, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantInheritedOwnerOnly(t, accessOf(t, token))
}

// wantInheritedOwnerOnly checks that a file took the three entries of an
// owner-only folder and has no entry for another trustee.
func wantInheritedOwnerOnly(t *testing.T, list winsys.AccessList) {
	t.Helper()
	if len(list.Entries) != 3 {
		t.Errorf("the file has %d entries, want 3", len(list.Entries))
	}
	for _, entry := range list.Entries {
		if entry.Trustee == winsys.TrusteeOther || !entry.Inherited || !entry.Allow || !entry.FullControl {
			t.Errorf("an entry of the file is not an inherited allow entry with full control for the owner, the system or the administrators")
		}
	}
}

func TestEnsureProtectsARunFolderThatExists(t *testing.T) {
	dir := needAccessLists(t)
	l := Layout{Home: filepath.Join(dir, "spork")}
	if err := os.MkdirAll(l.RunDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	token := l.AdminTokenFile()
	if err := os.WriteFile(token, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if accessOf(t, l.RunDir()).OwnerOnly() {
		t.Skip("the folder that the test made is owner only already, so the test shows nothing")
	}
	if err := l.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !accessOf(t, l.RunDir()).OwnerOnly() {
		t.Error("the run folder that existed is not owner only")
	}
	wantInheritedOwnerOnly(t, accessOf(t, token))
}

func TestEnsureNeverChangesAHomeThatExists(t *testing.T) {
	dir := needAccessLists(t)
	home := filepath.Join(dir, "spork")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	before := accessOf(t, home)
	l := Layout{Home: home}
	for range 2 {
		if err := l.Ensure(); err != nil {
			t.Fatalf("Ensure: %v", err)
		}
	}
	if after := accessOf(t, home); !reflect.DeepEqual(before, after) {
		t.Errorf("the access list of the home changed: %d entries before, %d after", len(before.Entries), len(after.Entries))
	}
	if !accessOf(t, l.RunDir()).OwnerOnly() {
		t.Error("the run folder is not owner only")
	}
}

// The real steps make a home outside the profile owner only. The test gives
// the step a profile that is not an ancestor of the temporary folder.
func TestEnsureMakesAHomeOutsideTheProfileOwnerOnly(t *testing.T) {
	dir := needAccessLists(t)
	l := Layout{Home: filepath.Join(dir, "data", "spork")}
	ops := systemFolderOps()
	ops.profile = func() (string, error) { return filepath.Join(dir, "profile"), nil }
	if err := l.ensure(ops); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	home := accessOf(t, l.Home)
	t.Logf("home: protected=%v, %d entries", home.Protected, len(home.Entries))
	if !home.OwnerOnly() || len(home.Entries) != 3 || !home.Protected {
		t.Errorf("the home: OwnerOnly() = %v with %d entries, want true with 3", home.OwnerOnly(), len(home.Entries))
	}
	if accessOf(t, filepath.Dir(l.Home)).Protected {
		t.Error("the parent of the home is protected, want it made in the usual way")
	}
	if !accessOf(t, l.RunDir()).OwnerOnly() {
		t.Error("the run folder is not owner only")
	}
}

// mkJunction makes a junction with mklink, which needs no privilege.
func mkJunction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v (%d bytes of output)", err, len(out))
	}
}

// A run folder that is a link of any kind is refused, whatever the folder
// behind it holds. The test never changes the folder behind the link.
func TestEnsureRefusesARunFolderThatIsALink(t *testing.T) {
	dir := needAccessLists(t)
	makers := []struct {
		name string
		make func(link, target string) error
		skip bool
	}{
		{"a junction", func(link, target string) error { mkJunction(t, link, target); return nil }, false},
		{"a symbolic link", func(link, target string) error { return os.Symlink(target, link) }, true},
	}
	for _, protected := range []bool{true, false} {
		for _, m := range makers {
			name := filepath.Join(dir, strings.ReplaceAll(m.name, " ", "-")+map[bool]string{true: "-safe", false: "-open"}[protected])
			home := name + "-home"
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			target := name + "-target"
			if protected {
				if err := winsys.MkdirOwnerOnly(target); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			l := Layout{Home: home}
			if err := m.make(l.RunDir(), target); err != nil {
				if m.skip {
					t.Logf("%s: this account cannot make one", m.name)
					continue
				}
				t.Fatal(err)
			}
			before := accessOf(t, target)
			var p Problem
			if err := l.Ensure(); !errors.As(err, &p) || p.Code != CodeHomeUnprotected {
				t.Errorf("%s, owner-only target=%v: error = %#v, want a Problem with the code %s", m.name, protected, err, CodeHomeUnprotected)
			}
			if after := accessOf(t, target); !reflect.DeepEqual(before, after) {
				t.Errorf("%s: Ensure changed the list of the folder behind the link", m.name)
			}
		}
	}
}

// A file inside run that has a list of its own with an entry for another
// group stays open after the list of the folder is set. Ensure names it.
func TestEnsureRefusesAnEntryInsideRunThatIsOpen(t *testing.T) {
	dir := needAccessLists(t)
	l := Layout{Home: filepath.Join(dir, "spork")}
	if err := os.MkdirAll(l.RunDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	open := filepath.Join(l.RunDir(), "open.file")
	if err := os.WriteFile(open, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Protect the file with a list that has an entry for the users group.
	users, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatal(err)
	}
	var pinner runtime.Pinner
	pinner.Pin(users)
	defer pinner.Unpin()
	list, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.FILE_GENERIC_READ,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee:           windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeValue: windows.TrusteeValueFromSID(users)},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const information = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	if err := windows.SetNamedSecurityInfo(open, windows.SE_FILE_OBJECT, information, nil, nil, list, nil); err != nil {
		t.Fatalf("SetNamedSecurityInfoW: %v", err)
	}

	err = l.Ensure()
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeHomeUnprotected || !strings.Contains(p.Message, filepath.Join("run", "open.file")) {
		t.Errorf("error = %#v, want a Problem with the code %s that names the file under the home", err, CodeHomeUnprotected)
	}
}

// The real steps read the owner of the folders that Ensure makes: the current
// user, the system account or the administrators group. The test cannot make
// a folder that another account owns; the rule for that is tested with the
// pure type and with fakes.
func TestEnsureGivesTheRunFolderATrustedOwner(t *testing.T) {
	dir := needAccessLists(t)
	l := Layout{Home: filepath.Join(dir, "spork")}
	if err := l.Ensure(); err != nil {
		t.Fatal(err)
	}
	run := accessOf(t, l.RunDir())
	t.Logf("run folder owner is trusted: %v", run.OwnedByTrusted())
	if !run.OwnedByTrusted() {
		t.Error("the owner of the run folder is another account")
	}
}

// usersGrant is one entry for the users group in a list that a test sets.
type usersGrant struct {
	mode        windows.ACCESS_MODE
	rights      windows.ACCESS_MASK
	inheritance uint32
}

// setUsersEntries replaces the list of a folder that the test made with the
// given entries for the users group, in that order. The owner keeps the right
// to change the list, so the temporary folder can still be removed.
func setUsersEntries(t *testing.T, path string, grants ...usersGrant) {
	t.Helper()
	users, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatalf("CreateWellKnownSid for the users group: %v", err)
	}
	var pinner runtime.Pinner
	pinner.Pin(users)
	defer pinner.Unpin()
	entries := make([]windows.EXPLICIT_ACCESS, 0, len(grants))
	for _, g := range grants {
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: g.rights,
			AccessMode:        g.mode,
			Inheritance:       g.inheritance,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeValue: windows.TrusteeValueFromSID(users),
			},
		})
	}
	list, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		t.Fatalf("SetEntriesInAclW: %v", err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, list, nil); err != nil {
		t.Fatalf("SetNamedSecurityInfoW: %v", err)
	}
}

// setUsersEntryOn gives the users group the rights of a folder that the test
// made, with inheritance to what is made inside it.
func setUsersEntryOn(t *testing.T, path string, rights windows.ACCESS_MASK) {
	t.Helper()
	setUsersEntries(t, path, usersGrant{windows.GRANT_ACCESS, rights, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT})
}

// TestCheckHomeAccessOnWindows reads three folders that the test makes: one
// that only the owner can open, one that the users group can change, and one
// that the users group can read. The check reports each, and it leaves each
// list as it was.
func TestCheckHomeAccessOnWindows(t *testing.T) {
	dir := needAccessLists(t)
	closed := filepath.Join(dir, "closed")
	if err := winsys.MkdirOwnerOnly(closed); err != nil {
		t.Fatalf("MkdirOwnerOnly: %v", err)
	}
	changed := filepath.Join(dir, "changed")
	if err := os.Mkdir(changed, 0o700); err != nil {
		t.Fatal(err)
	}
	setUsersEntryOn(t, changed, 0x001F01FF) // FILE_ALL_ACCESS
	read := filepath.Join(dir, "read")
	if err := os.Mkdir(read, 0o700); err != nil {
		t.Fatal(err)
	}
	setUsersEntryOn(t, read, windows.FILE_GENERIC_READ)

	tests := []struct {
		name          string
		home          string
		change, reads bool
	}{
		{"owner only", closed, false, false},
		{"users group can change", changed, true, true},
		{"users group can read", read, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := accessOf(t, tt.home)
			got, err := CheckHomeAccess(Layout{Home: tt.home})
			if err != nil {
				t.Fatalf("CheckHomeAccess: %v", err)
			}
			home := got.Folders[0]
			if home.Err != nil {
				t.Fatalf("the home is unknown: %v", home.Err)
			}
			if home.Open.Change != tt.change || home.Open.Read != tt.reads {
				t.Errorf("Change=%v Read=%v, want %v and %v", home.Open.Change, home.Open.Read, tt.change, tt.reads)
			}
			if after := accessOf(t, tt.home); !reflect.DeepEqual(before, after) {
				t.Errorf("the check changed the access list: before %+v, after %+v", before, after)
			}
		})
	}
}

// TestCheckHomeAccessOnWindowsEntryKinds reads folders whose lists hold an
// inherit-only entry, a deny entry beside an allow entry, and the default list
// of a folder made in the temporary folder.
func TestCheckHomeAccessOnWindowsEntryKinds(t *testing.T) {
	dir := needAccessLists(t)

	inheritOnly := filepath.Join(dir, "inherit-only")
	if err := os.Mkdir(inheritOnly, 0o700); err != nil {
		t.Fatal(err)
	}
	setUsersEntries(t, inheritOnly, usersGrant{windows.GRANT_ACCESS, windows.FILE_GENERIC_WRITE,
		windows.CONTAINER_INHERIT_ACE | windows.OBJECT_INHERIT_ACE | windows.INHERIT_ONLY_ACE})

	deniedBeside := filepath.Join(dir, "denied-beside")
	if err := os.Mkdir(deniedBeside, 0o700); err != nil {
		t.Fatal(err)
	}
	// The deny entry comes first, so it applies before the allow entry.
	setUsersEntries(t, deniedBeside,
		usersGrant{windows.DENY_ACCESS, windows.FILE_WRITE_DATA, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT},
		usersGrant{windows.GRANT_ACCESS, windows.FILE_GENERIC_READ, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT})

	fresh := filepath.Join(dir, "fresh")
	if err := os.Mkdir(fresh, 0o700); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name          string
		home          string
		change, reads bool
	}{
		{"an inherit-only write entry for users", inheritOnly, true, false},
		{"a deny entry beside an allow entry", deniedBeside, false, true},
		{"the default list of a new folder", fresh, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CheckHomeAccess(Layout{Home: tt.home})
			if err != nil {
				t.Fatalf("CheckHomeAccess: %v", err)
			}
			home := got.Folders[0]
			if home.Err != nil {
				t.Fatalf("the home is unknown: %v", home.Err)
			}
			if home.Open.Change != tt.change || home.Open.Read != tt.reads {
				t.Errorf("Change=%v Read=%v, want %v and %v; list %+v", home.Open.Change, home.Open.Read, tt.change, tt.reads, accessOf(t, tt.home))
			}
		})
	}
}

// TestEnsureRefusesAnOpenHomeOnWindows gives the users group the right to
// change a home that the test made. Ensure refuses it, makes nothing in it,
// and leaves its list as it was.
func TestEnsureRefusesAnOpenHomeOnWindows(t *testing.T) {
	dir := needAccessLists(t)
	home := filepath.Join(dir, "spork")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	setUsersEntryOn(t, home, 0x001F01FF) // FILE_ALL_ACCESS
	before := accessOf(t, home)
	err := Layout{Home: home}.Ensure()
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeHomeOpen {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeHomeOpen)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("Ensure made %d entries in a home that it refused", len(entries))
	}
	if after := accessOf(t, home); !reflect.DeepEqual(before, after) {
		t.Errorf("Ensure changed the access list: %d entries before, %d after", len(before.Entries), len(after.Entries))
	}
}

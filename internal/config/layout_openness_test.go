package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/bambash/spork/internal/winsys"
)

// The rights of the tables below, as Windows stores them in an entry.
const (
	maskReadData    = 0x00000001 // FILE_READ_DATA
	maskReadControl = 0x00020000 // READ_CONTROL: neither a change nor a read of the content
	maskSynchronize = 0x00100000 // SYNCHRONIZE: neither
	maskGenericRead = 0x80000000
)

// changeRights holds one right of each kind that the rule counts as a change.
var changeRights = []struct {
	name string
	mask uint32
}{
	{"FILE_WRITE_DATA", 0x00000002},
	{"FILE_APPEND_DATA", 0x00000004},
	{"FILE_WRITE_EA", 0x00000010},
	{"FILE_DELETE_CHILD", 0x00000040},
	{"FILE_WRITE_ATTRIBUTES", 0x00000100},
	{"DELETE", 0x00010000},
	{"WRITE_DAC", 0x00040000},
	{"WRITE_OWNER", 0x00080000},
	{"MAXIMUM_ALLOWED", 0x02000000},
	{"GENERIC_ALL", 0x10000000},
	{"GENERIC_WRITE", 0x40000000},
}

// readRights holds one right of each kind that the rule counts as a read.
var readRights = []struct {
	name string
	mask uint32
}{
	{"FILE_READ_DATA", maskReadData},
	{"GENERIC_READ", maskGenericRead},
	{"GENERIC_ALL", 0x10000000},
}

// entry is an allow entry of a trustee with the given mask.
func entry(trustee winsys.Trustee, mask uint32) winsys.AccessEntry {
	return winsys.AccessEntry{Trustee: trustee, Allow: true, Mask: mask}
}

// trusted is the entries of the three trusted accounts, full control.
func trusted() []winsys.AccessEntry {
	full := uint32(0x001F01FF)
	return []winsys.AccessEntry{
		{Trustee: winsys.TrusteeCurrentUser, Allow: true, FullControl: true, Mask: full},
		{Trustee: winsys.TrusteeSystem, Allow: true, FullControl: true, Mask: full},
		{Trustee: winsys.TrusteeAdministrators, Allow: true, FullControl: true, Mask: full},
	}
}

func TestAccessOpenness(t *testing.T) {
	owned := func(entries ...winsys.AccessEntry) winsys.AccessList {
		return winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: true, Entries: entries}
	}
	changeOther := Openness{Change: true, Reason: Reason{Holder: HolderOther, Right: RightChange}}
	changeAndRead := Openness{Change: true, Read: true, Reason: Reason{Holder: HolderOther, Right: RightChange}}
	readOther := Openness{Read: true, Reason: Reason{Holder: HolderOther, Right: RightRead}}
	ownerOpen := Openness{Change: true, Reason: Reason{Holder: HolderOwner, Right: RightChange}}
	tests := []struct {
		name string
		list winsys.AccessList
		want Openness
	}{
		{"the three trusted entries", owned(trusted()...), Openness{}},
		{"owned by the system account", winsys.AccessList{Owner: winsys.TrusteeSystem, Protected: true, Entries: trusted()}, Openness{}},
		{"owned by the administrators group", winsys.AccessList{Owner: winsys.TrusteeAdministrators, Protected: true, Entries: trusted()}, Openness{}},
		{"owned by another account", winsys.AccessList{Owner: winsys.TrusteeOther, Protected: true, Entries: trusted()}, ownerOpen},
		{"owned by CREATOR OWNER", winsys.AccessList{Owner: winsys.TrusteeCreatorOwner, Protected: true, Entries: trusted()}, ownerOpen},
		{"owner not read", winsys.AccessList{Protected: true, Entries: trusted()}, ownerOpen},
		{"the zero value", winsys.AccessList{}, ownerOpen},
		{"no entry at all, owned by the user", owned(), Openness{}},
		{"the three entries inherited", winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Entries: inheritedAll(trusted())}, Openness{}},
		{"an entry for CREATOR OWNER with full control", owned(append(trusted(), entry(winsys.TrusteeCreatorOwner, 0x001F01FF))...), Openness{}},
		{"an inherited entry for CREATOR OWNER", winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Entries: append(inheritedAll(trusted()), inherit(entry(winsys.TrusteeCreatorOwner, 0x001F01FF)))}, Openness{}},
		{"CREATOR OWNER with a read right", owned(entry(winsys.TrusteeCreatorOwner, maskGenericRead)), Openness{}},
		{"a read-only right for the system account", owned(entry(winsys.TrusteeSystem, maskGenericRead)), Openness{}},
		{"a deny entry for another account with change rights", owned(append(trusted(), winsys.AccessEntry{Trustee: winsys.TrusteeOther, Mask: 0x001F01FF})...), Openness{}},
		{"an entry with a right that is neither change nor read", owned(entry(winsys.TrusteeOther, maskReadControl|maskSynchronize)), Openness{}},
		{"an allow entry for another account with no right", owned(entry(winsys.TrusteeOther, 0)), Openness{}},
		{"an inherited entry for another account with change rights", winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Entries: []winsys.AccessEntry{inherit(entry(winsys.TrusteeOther, 0x001F01FF))}}, changeAndRead},
		{"a kind of trustee that the rule does not know", owned(entry(winsys.Trustee(99), 0x001F01FF)), changeAndRead},
	}
	for _, r := range changeRights {
		want := changeOther
		if r.name == "GENERIC_ALL" {
			want = changeAndRead
		}
		tests = append(tests, struct {
			name string
			list winsys.AccessList
			want Openness
		}{"another account with " + r.name, owned(entry(winsys.TrusteeOther, r.mask)), want})
	}
	for _, r := range readRights {
		want := readOther
		if r.mask == 0x10000000 {
			want = changeAndRead
		}
		tests = append(tests, struct {
			name string
			list winsys.AccessList
			want Openness
		}{"another account with " + r.name, owned(entry(winsys.TrusteeOther, r.mask)), want})
	}
	for _, tt := range tests {
		if got := accessOpenness(tt.list); got != tt.want {
			t.Errorf("%s: accessOpenness = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// inherit marks an entry as one that the folder above passed on.
func inherit(e winsys.AccessEntry) winsys.AccessEntry {
	e.Inherited = true
	return e
}

// inheritedAll marks every entry of a list as inherited.
func inheritedAll(entries []winsys.AccessEntry) []winsys.AccessEntry {
	out := make([]winsys.AccessEntry, len(entries))
	for i, e := range entries {
		out[i] = inherit(e)
	}
	return out
}

// TestAccessOpennessByTrustee sets each kind of trustee against each kind of
// right. Only an allow entry for another account can make a folder open.
func TestAccessOpennessByTrustee(t *testing.T) {
	trustees := []struct {
		name    string
		trustee winsys.Trustee
		open    bool
	}{
		{"the current user", winsys.TrusteeCurrentUser, false},
		{"the system account", winsys.TrusteeSystem, false},
		{"the administrators group", winsys.TrusteeAdministrators, false},
		{"CREATOR OWNER", winsys.TrusteeCreatorOwner, false},
		{"another account", winsys.TrusteeOther, true},
	}
	rights := []struct {
		name string
		mask uint32
		// change and read say what the right gives to the account when it is
		// an allow entry for another account.
		change, read bool
	}{
		{"a change right", 0x00000002, true, false},
		{"the read right", maskReadData, false, true},
		{"neither", maskReadControl | maskSynchronize, false, false},
	}
	for _, tr := range trustees {
		for _, r := range rights {
			for _, deny := range []bool{false, true} {
				e := entry(tr.trustee, r.mask)
				if deny {
					e.Allow = false
				}
				list := winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: true, Entries: append(trusted(), e)}
				got := accessOpenness(list)
				wantChange := tr.open && r.change && !deny
				wantRead := tr.open && r.read && !deny
				if got.Change != wantChange || got.Read != wantRead {
					t.Errorf("%s with %s (deny %v): Change=%v Read=%v, want %v and %v", tr.name, r.name, deny, got.Change, got.Read, wantChange, wantRead)
				}
			}
		}
	}
}

// TestAccessOpennessOfAnOwnerNotTrusted checks the owner that is not one of
// the trusted accounts, with and without an entry for another account.
func TestAccessOpennessOfAnOwnerNotTrusted(t *testing.T) {
	list := winsys.AccessList{Owner: winsys.TrusteeOther, Protected: true, Entries: trusted()}
	got := accessOpenness(list)
	if !got.Change || got.Reason != (Reason{Holder: HolderOwner, Right: RightChange}) {
		t.Errorf("an owner that is not trusted: %+v, want change by the owner", got)
	}
	if got.Read {
		t.Errorf("an owner that is not trusted reads as open to read")
	}
}

// TestAccessOpennessKeepsTheFirstReason checks that the reason names the
// first entry in the list that makes the folder open to change.
func TestAccessOpennessKeepsTheFirstReason(t *testing.T) {
	list := winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: true, Entries: append(trusted(),
		entry(winsys.TrusteeOther, maskReadData),
		entry(winsys.TrusteeOther, 0x00000010))}
	got := accessOpenness(list)
	want := Openness{Change: true, Read: true, Reason: Reason{Holder: HolderOther, Right: RightChange}}
	if got != want {
		t.Errorf("accessOpenness = %+v, want %+v", got, want)
	}
	read := winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: true, Entries: append(trusted(), entry(winsys.TrusteeOther, maskReadData))}
	readWant := Openness{Read: true, Reason: Reason{Holder: HolderOther, Right: RightRead}}
	if got := accessOpenness(read); got != readWant {
		t.Errorf("a list open to read = %+v, want %+v", got, readWant)
	}
}

func TestModeOpenness(t *testing.T) {
	changeGroup := Openness{Change: true, Reason: Reason{Holder: HolderGroup, Right: RightChange}}
	changeOther := Openness{Change: true, Reason: Reason{Holder: HolderOther, Right: RightChange}}
	readGroup := Openness{Read: true, Reason: Reason{Holder: HolderGroup, Right: RightRead}}
	ownerChange := Openness{Change: true, Reason: Reason{Holder: HolderOwner, Right: RightChange}}
	// A folder that is open to change also reads: the write bit and the read
	// bit of the same holder are both set. The reason is the first change.
	changeAndRead := func(r Reason) Openness {
		return Openness{Change: true, Read: true, Reason: r}
	}
	tests := []struct {
		name    string
		mode    fs.FileMode
		trusted bool
		want    Openness
	}{
		{"0700", 0o700, true, Openness{}},
		{"0750, the group reads", 0o750, true, readGroup},
		{"0755, everyone reads, the group first", 0o755, true, readGroup},
		{"0770, the group writes and reads", 0o770, true, changeAndRead(changeGroup.Reason)},
		{"0777, everyone writes and reads", 0o777, true, changeAndRead(changeGroup.Reason)},
		{"0707, everyone writes and reads, the group has no bits", 0o707, true, changeAndRead(changeOther.Reason)},
		{"0600, the owner only", 0o600, true, Openness{}},
		{"0700, owned by another account", 0o700, false, ownerChange},
		{"0755, owned by another account", 0o755, false, Openness{Change: true, Read: true, Reason: ownerChange.Reason}},
		{"0o1700, the sticky bit and no group or other bit", 0o1700, true, Openness{}},
		{"0o1777, the sticky bit and everyone writes", 0o1777, true, changeAndRead(changeGroup.Reason)},
	}
	for _, tt := range tests {
		if got := modeOpenness(tt.mode, tt.trusted); got != tt.want {
			t.Errorf("%s: modeOpenness = %+v, want %+v", tt.name, got, tt.want)
		}
	}
	// A group write bit alone counts as a change.
	if got := modeOpenness(0o720, true); got.Reason != (Reason{Holder: HolderGroup, Right: RightChange}) || !got.Change {
		t.Errorf("0720: %+v, want the group write bit as the reason", got)
	}
}

// fakeFolders is a set of folders that the steps of the rule read. Each path
// has an openness or an error, and a target when it is a link.
type fakeFolders struct {
	open    map[string]Openness
	errs    map[string]error
	targets map[string]string
}

func (f fakeFolders) ops() folderOps {
	return folderOps{
		openness: func(path string) (Openness, error) {
			if err, ok := f.errs[path]; ok {
				return Openness{}, err
			}
			o, ok := f.open[path]
			if !ok {
				return Openness{}, &fs.PathError{Op: "read", Path: path, Err: fs.ErrNotExist}
			}
			return o, nil
		},
		resolve: func(path string) (string, error) {
			if target, ok := f.targets[path]; ok {
				return target, nil
			}
			return path, nil
		},
	}
}

// homeLayout is a layout with a home that is a full path on this system, and
// the folders of the home. The paths are not read: the fakes answer.
func homeLayout(t *testing.T) Layout {
	t.Helper()
	return Layout{Home: filepath.Join(t.TempDir(), "spork")}
}

func TestCheckHomeAccessFollowsALink(t *testing.T) {
	l := homeLayout(t)
	target := filepath.Join(t.TempDir(), "elsewhere")
	closed := Openness{}
	changeOther := Openness{Change: true, Reason: Reason{Holder: HolderOther, Right: RightChange}}
	tests := []struct {
		name       string
		homeOpen   Openness
		targetOpen Openness
		want       bool
	}{
		{"a link to a private folder", closed, closed, false},
		{"a link to an open folder", closed, changeOther, true},
		{"a link to a private folder, with an open link", changeOther, closed, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fakeFolders{
				open:    map[string]Openness{l.Home: tt.homeOpen, target: tt.targetOpen},
				targets: map[string]string{l.Home: target},
			}
			got, err := checkHomeAccess(l, f.ops())
			if err != nil {
				t.Fatalf("checkHomeAccess: %v", err)
			}
			if got.Folders[0].Err != nil {
				t.Fatalf("the home is unknown: %v", got.Folders[0].Err)
			}
			if got.Folders[0].Open.Change != tt.want {
				t.Errorf("the home open to change = %v, want %v", got.Folders[0].Open.Change, tt.want)
			}
		})
	}
}

func TestCheckHomeAccessReportsAFolderItCannotReadAsUnknown(t *testing.T) {
	l := homeLayout(t)
	denied := errors.New("access is denied")
	f := fakeFolders{
		open: map[string]Openness{l.Home: {}, l.ToolsDir(): {}},
		errs: map[string]error{l.EnginesDir(): denied},
	}
	got, err := checkHomeAccess(l, f.ops())
	if err != nil {
		t.Fatalf("checkHomeAccess: %v", err)
	}
	if len(got.Folders) != 3 {
		t.Fatalf("%d folders, want 3", len(got.Folders))
	}
	engines := got.Folders[1]
	if engines.Role != RoleEngines || !errors.Is(engines.Err, denied) {
		t.Errorf("engines = %+v, want an error and no openness", engines)
	}
	if engines.Open != (Openness{}) {
		t.Errorf("an unknown folder has openness %+v, want none", engines.Open)
	}
	if got.Folders[0].Err != nil || got.Folders[2].Err != nil {
		t.Errorf("the readable folders report errors: %+v, %+v", got.Folders[0].Err, got.Folders[2].Err)
	}
}

func TestCheckHomeAccessAFolderThatDoesNotExistYet(t *testing.T) {
	l := homeLayout(t)
	f := fakeFolders{open: map[string]Openness{l.Home: {}}}
	got, err := checkHomeAccess(l, f.ops())
	if err != nil {
		t.Fatalf("checkHomeAccess: %v", err)
	}
	for _, folder := range got.Folders[1:] {
		if !errors.Is(folder.Err, fs.ErrNotExist) {
			t.Errorf("%s: error %v, want fs.ErrNotExist", folder.Role, folder.Err)
		}
	}
}

func TestCheckHomeAccessRefusesARelativeHome(t *testing.T) {
	if _, err := checkHomeAccess(Layout{Home: "relative"}, fakeFolders{}.ops()); err == nil {
		t.Error("checkHomeAccess of a relative home returned no error")
	}
}

// TestCheckHomeAccessOnThisSystem reads a real folder that the test makes.
// It changes the mode of that folder only, on systems with mode bits, and
// reads the mode back after the rule has run.
func TestCheckHomeAccessOnLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode bits of a folder are read on Linux")
	}
	home := filepath.Join(t.TempDir(), "spork")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	l := Layout{Home: home}
	tests := []struct {
		mode os.FileMode
		open bool
		read bool
	}{
		{0o700, false, false},
		{0o750, false, true},
		{0o770, true, true},
		{0o777, true, true},
		{0o755, false, true},
	}
	for _, tt := range tests {
		if err := os.Chmod(home, tt.mode); err != nil {
			t.Fatal(err)
		}
		got, err := CheckHomeAccess(l)
		if err != nil {
			t.Fatalf("CheckHomeAccess at %o: %v", tt.mode, err)
		}
		if got.Folders[0].Err != nil {
			t.Fatalf("the home at %o is unknown: %v", tt.mode, got.Folders[0].Err)
		}
		if open := got.Folders[0].Open; open.Change != tt.open || open.Read != tt.read {
			t.Errorf("the home at %o: Change=%v Read=%v, want %v and %v", tt.mode, open.Change, open.Read, tt.open, tt.read)
		}
		info, err := os.Stat(home)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != tt.mode {
			t.Errorf("the rule changed the mode to %o, want %o", info.Mode().Perm(), tt.mode)
		}
	}
	// The engines and tools folders are not made, so they are not known yet.
	got, err := CheckHomeAccess(l)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range got.Folders[1:] {
		if !errors.Is(folder.Err, fs.ErrNotExist) {
			t.Errorf("%s: error %v, want fs.ErrNotExist", folder.Role, folder.Err)
		}
	}
}

// fakeKeeps answers the volume question of the rule for the folders of a
// fake set. A folder that is not listed keeps access lists.
func fakeKeeps(noLists ...string) func(string) (bool, error) {
	return func(path string) (bool, error) {
		for _, p := range noLists {
			if p == path {
				return false, nil
			}
		}
		return true, nil
	}
}

// TestCheckHomeAccessFlagsAVolumeWithoutAccessLists checks that a folder on a
// volume that keeps no access lists is flagged, and that a volume that cannot
// be asked is not.
func TestCheckHomeAccessFlagsAVolumeWithoutAccessLists(t *testing.T) {
	l := homeLayout(t)
	f := fakeFolders{open: map[string]Openness{l.Home: {}, l.EnginesDir(): {}}}
	ops := f.ops()
	ops.keeps = fakeKeeps(l.Home)
	got, err := checkHomeAccess(l, ops)
	if err != nil {
		t.Fatalf("checkHomeAccess: %v", err)
	}
	if !got.Folders[0].NoAccessLists {
		t.Error("the home on a volume without access lists is not flagged")
	}
	if got.Folders[1].NoAccessLists {
		t.Error("the engines folder on a volume with access lists is flagged")
	}
	ops.keeps = func(string) (bool, error) { return false, errors.New("no answer") }
	got, err = checkHomeAccess(l, ops)
	if err != nil {
		t.Fatalf("checkHomeAccess: %v", err)
	}
	if got.Folders[0].NoAccessLists {
		t.Error("a volume that cannot be asked is flagged")
	}
}

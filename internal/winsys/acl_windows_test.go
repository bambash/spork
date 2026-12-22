package winsys

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Every test here sets and reads access lists inside its own temporary folder
// and nowhere else. A log line holds counts and kinds of trustee: never a
// name, a SID or a path.

// trusteeNames holds the names of the kinds of trustee, for a log line.
var trusteeNames = map[Trustee]string{
	TrusteeOther:          "other",
	TrusteeCurrentUser:    "current user",
	TrusteeSystem:         "system",
	TrusteeAdministrators: "administrators",
	TrusteeCreatorOwner:   "creator owner",
}

// listText writes an access list for a log line.
func listText(list AccessList) string {
	var text strings.Builder
	fmt.Fprintf(&text, "owner=%s, protected=%v, %d entries", trusteeNames[list.Owner], list.Protected, len(list.Entries))
	for _, entry := range list.Entries {
		action, rights, origin := "deny", fmt.Sprintf("mask %#x", entry.Mask), "own"
		if entry.Allow {
			action = "allow"
		}
		if entry.FullControl {
			rights = "full control"
		}
		if entry.Inherited {
			origin = "inherited"
		}
		fmt.Fprintf(&text, "; %s %s %s (%s)", action, trusteeNames[entry.Trustee], rights, origin)
	}
	return text.String()
}

// accessListFolder returns a temporary folder for a test that sets and reads
// access lists. It skips the test on a volume that keeps none.
func accessListFolder(t *testing.T) string {
	t.Helper()
	needHardware(t)
	folder := t.TempDir()
	keeps, err := KeepsAccessLists(folder)
	if err != nil {
		t.Fatalf("KeepsAccessLists of the temporary folder: %s", withoutFolder(err, folder))
	}
	if !keeps {
		t.Skip("the volume of the temporary folder keeps no access lists")
	}
	return folder
}

// readAccess reads the access list of a path below the temporary folder.
func readAccess(t *testing.T, folder, path string) AccessList {
	t.Helper()
	list, err := Access(path)
	if err != nil {
		t.Fatalf("Access: %s", withoutFolder(err, folder))
	}
	return list
}

// wantThreeEntries checks that a list holds the three entries of an
// owner-only list and nothing else. With inherited false the entries are the
// list's own and the list is protected, which makes it owner only. With
// inherited true the entries come from the folder above.
func wantThreeEntries(t *testing.T, what string, list AccessList, inherited bool) {
	t.Helper()
	t.Logf("%s: %s", what, listText(list))
	if list.Protected == inherited {
		t.Errorf("%s: Protected = %v, want %v", what, list.Protected, !inherited)
	}
	if list.OwnerOnly() == inherited {
		t.Errorf("%s: OwnerOnly() = %v, want %v", what, list.OwnerOnly(), !inherited)
	}
	if !list.OwnedByTrusted() {
		t.Errorf("%s: the owner is another account", what)
	}
	if len(list.Entries) != 3 {
		t.Errorf("%s: %d entries, want 3", what, len(list.Entries))
	}
	seen := map[Trustee]int{}
	for _, entry := range list.Entries {
		seen[entry.Trustee]++
		if !entry.Allow || !entry.FullControl {
			t.Errorf("%s: the entry for %s has Allow = %v and FullControl = %v, want both true",
				what, trusteeNames[entry.Trustee], entry.Allow, entry.FullControl)
		}
		if entry.Inherited != inherited {
			t.Errorf("%s: the entry for %s has Inherited = %v, want %v",
				what, trusteeNames[entry.Trustee], entry.Inherited, inherited)
		}
	}
	for _, trustee := range []Trustee{TrusteeCurrentUser, TrusteeSystem, TrusteeAdministrators} {
		if seen[trustee] != 1 {
			t.Errorf("%s: %d entries for %s, want 1", what, seen[trustee], trusteeNames[trustee])
		}
	}
	if seen[TrusteeOther] != 0 {
		t.Errorf("%s: %d entries for another trustee, want none", what, seen[TrusteeOther])
	}
}

// entriesFor returns the entries of a list for one kind of trustee.
func entriesFor(list AccessList, trustee Trustee) []AccessEntry {
	var entries []AccessEntry
	for _, entry := range list.Entries {
		if entry.Trustee == trustee {
			entries = append(entries, entry)
		}
	}
	return entries
}

// The rights that the tests give to the users group: "read and execute".
const readRights = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_EXECUTE

// setUsersEntry gives a file or folder of the test an access list of its own
// that holds one entry, for the users group of the machine. The entries from
// the folder above stay. The package has no call for that, because Spork
// never opens a file to another account: the tests need it to make a folder
// that is open to others, as a folder on a data drive is.
func setUsersEntry(t *testing.T, folder, path string, mode windows.ACCESS_MODE, rights windows.ACCESS_MASK, inheritance uint32) {
	t.Helper()
	users, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatalf("CreateWellKnownSid for the users group: %v", err)
	}
	var pinner runtime.Pinner
	pinner.Pin(users)
	defer pinner.Unpin()
	list, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: rights,
		AccessMode:        mode,
		Inheritance:       inheritance,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeValue: windows.TrusteeValueFromSID(users),
		},
	}}, nil)
	if err != nil {
		t.Fatalf("SetEntriesInAclW: %v", err)
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, list, nil)
	if err != nil {
		t.Fatalf("SetNamedSecurityInfoW: %s", withoutFolder(err, folder))
	}
}

// openFolder makes a folder inside the temporary folder and lets the users
// group read it and everything that is made in it later. It checks that the
// entry is there, so a test that uses the folder shows something.
func openFolder(t *testing.T, folder, name string) string {
	t.Helper()
	open := filepath.Join(folder, name)
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatalf("make the folder: %s", withoutFolder(err, folder))
	}
	setUsersEntry(t, folder, open, windows.GRANT_ACCESS, readRights, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT)
	list := readAccess(t, folder, open)
	t.Logf("a folder that is open to the users group: %s", listText(list))
	if len(entriesFor(list, TrusteeOther)) == 0 {
		t.Fatal("the folder has no entry for another trustee, so the test shows nothing")
	}
	return open
}

// wantOtherEntry checks that a file or folder that was made in the usual way
// took the entry for the users group from its folder.
func wantOtherEntry(t *testing.T, what string, list AccessList) {
	t.Helper()
	t.Logf("%s: %s", what, listText(list))
	others := entriesFor(list, TrusteeOther)
	if len(others) == 0 {
		t.Fatalf("%s: no entry for another trustee, so the test shows nothing", what)
	}
	for _, entry := range others {
		if !entry.Inherited {
			t.Errorf("%s: the entry for another trustee is not inherited", what)
		}
	}
	if list.Protected || list.OwnerOnly() {
		t.Errorf("%s: Protected = %v and OwnerOnly() = %v, want both false", what, list.Protected, list.OwnerOnly())
	}
}

func writeTestFile(t *testing.T, folder, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write a file: %s", withoutFolder(err, folder))
	}
}

func makeTestFolder(t *testing.T, folder, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("make a folder: %s", withoutFolder(err, folder))
	}
}

func TestMkdirOwnerOnly(t *testing.T) {
	folder := accessListFolder(t)
	private := filepath.Join(folder, "private")

	if err := MkdirOwnerOnly(private); err != nil {
		t.Fatalf("MkdirOwnerOnly: %s", withoutFolder(err, folder))
	}
	info, err := os.Stat(private)
	if err != nil || !info.IsDir() {
		t.Fatalf("the new folder: %s", withoutFolder(err, folder))
	}
	wantThreeEntries(t, "the new folder", readAccess(t, folder, private), false)

	// What is made inside in the usual way takes the three entries.
	file := filepath.Join(private, "a-file")
	writeTestFile(t, folder, file, "x")
	wantThreeEntries(t, "a file made inside with os.WriteFile", readAccess(t, folder, file), true)
	below := filepath.Join(private, "below")
	makeTestFolder(t, folder, below)
	wantThreeEntries(t, "a folder made inside with os.Mkdir", readAccess(t, folder, below), true)
	deep := filepath.Join(below, "a-file")
	writeTestFile(t, folder, deep, "x")
	wantThreeEntries(t, "a file two levels down", readAccess(t, folder, deep), true)

	// A name that exists, as a folder or as a file.
	if err := MkdirOwnerOnly(private); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a second call for the folder: error = %s, want an error that is fs.ErrExist", withoutFolder(err, folder))
	}
	if err := MkdirOwnerOnly(file); !errors.Is(err, fs.ErrExist) {
		t.Errorf("the name of a file: error = %s, want an error that is fs.ErrExist", withoutFolder(err, folder))
	}

	// MkdirOwnerOnly makes one folder, not the folders above it.
	if err := MkdirOwnerOnly(filepath.Join(folder, "missing", "private")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing folder above: error = %s, want an error that is fs.ErrNotExist", withoutFolder(err, folder))
	}
	if _, err := os.Stat(filepath.Join(folder, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("MkdirOwnerOnly made the folder above (stat error: %s)", withoutFolder(err, folder))
	}
}

// The folder above passes an entry for another group on. A folder that is
// made in the usual way takes it. An owner-only folder does not, and so
// nothing inside it does.
func TestMkdirOwnerOnlyInAFolderThatIsOpenToOthers(t *testing.T) {
	folder := accessListFolder(t)
	open := openFolder(t, folder, "open")

	plain := filepath.Join(open, "plain")
	makeTestFolder(t, folder, plain)
	wantOtherEntry(t, "a folder made there with os.Mkdir", readAccess(t, folder, plain))

	private := filepath.Join(open, "private")
	if err := MkdirOwnerOnly(private); err != nil {
		t.Fatalf("MkdirOwnerOnly: %s", withoutFolder(err, folder))
	}
	wantThreeEntries(t, "a folder made there with MkdirOwnerOnly", readAccess(t, folder, private), false)
	file := filepath.Join(private, "a-file")
	writeTestFile(t, folder, file, "x")
	wantThreeEntries(t, "a file made inside it with os.WriteFile", readAccess(t, folder, file), true)
}

func TestCreateOwnerOnly(t *testing.T) {
	folder := accessListFolder(t)
	path := filepath.Join(folder, "secret")

	file, err := CreateOwnerOnly(path)
	if err != nil {
		t.Fatalf("CreateOwnerOnly: %s", withoutFolder(err, folder))
	}
	defer file.Close()
	if file.Name() != path {
		t.Error("the name of the file is not the path that was given")
	}
	// The list is there before the file holds any content.
	wantThreeEntries(t, "the new file, still open and empty", readAccess(t, folder, path), false)

	// The file is open for writing and for reading.
	if _, err := file.WriteString("first"); err != nil {
		t.Fatalf("write: %s", withoutFolder(err, folder))
	}
	if err := file.Sync(); err != nil {
		t.Errorf("sync: %s", withoutFolder(err, folder))
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("seek: %s", withoutFolder(err, folder))
	}
	if back, err := io.ReadAll(file); err != nil || string(back) != "first" {
		t.Errorf("read through the same handle: %q, %s; want %q", back, withoutFolder(err, folder), "first")
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close: %s", withoutFolder(err, folder))
	}
	wantThreeEntries(t, "the file after it was closed", readAccess(t, folder, path), false)

	// A second call does not open the file and does not replace it.
	again, err := CreateOwnerOnly(path)
	if again != nil {
		again.Close()
		t.Error("a second call for the same path returned a file")
	}
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("a second call for the same path: error = %s, want an error that is fs.ErrExist", withoutFolder(err, folder))
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "first" {
		t.Errorf("content after the second call = %q, %s; want %q", content, withoutFolder(err, folder), "first")
	}

	// The name of a folder, and a folder that does not exist.
	below := filepath.Join(folder, "below")
	makeTestFolder(t, folder, below)
	if file, err := CreateOwnerOnly(below); file != nil || !errors.Is(err, fs.ErrExist) {
		t.Errorf("the name of a folder: error = %s, want no file and an error that is fs.ErrExist", withoutFolder(err, folder))
	}
	if file, err := CreateOwnerOnly(filepath.Join(folder, "missing", "secret")); file != nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing folder: error = %s, want no file and an error that is fs.ErrNotExist", withoutFolder(err, folder))
	}
}

// The folder passes an entry for another group on. A file that is made in the
// usual way takes it. An owner-only file never has it.
func TestCreateOwnerOnlyInAFolderThatIsOpenToOthers(t *testing.T) {
	folder := accessListFolder(t)
	open := openFolder(t, folder, "open")

	plain := filepath.Join(open, "plain")
	writeTestFile(t, folder, plain, "x")
	wantOtherEntry(t, "a file made there with os.WriteFile", readAccess(t, folder, plain))

	path := filepath.Join(open, "secret")
	file, err := CreateOwnerOnly(path)
	if err != nil {
		t.Fatalf("CreateOwnerOnly: %s", withoutFolder(err, folder))
	}
	defer file.Close()
	wantThreeEntries(t, "a file made there with CreateOwnerOnly, still open and empty", readAccess(t, folder, path), false)
}

func TestProtectOwnerOnly(t *testing.T) {
	folder := accessListFolder(t)
	plainFolder := filepath.Join(folder, "a-folder")
	makeTestFolder(t, folder, plainFolder)
	plainFile := filepath.Join(folder, "a-file")
	writeTestFile(t, folder, plainFile, "x")

	for _, tt := range []struct{ what, path string }{
		{"a folder made with os.Mkdir", plainFolder},
		{"a file made with os.WriteFile", plainFile},
	} {
		// Before: the list is the one that the temporary folder passes on.
		before := readAccess(t, folder, tt.path)
		t.Logf("%s, before: %s", tt.what, listText(before))
		if before.Protected || before.OwnerOnly() {
			t.Errorf("%s, before: Protected = %v and OwnerOnly() = %v, want both false", tt.what, before.Protected, before.OwnerOnly())
		}
		for range 2 {
			if err := ProtectOwnerOnly(tt.path); err != nil {
				t.Fatalf("%s: ProtectOwnerOnly: %s", tt.what, withoutFolder(err, folder))
			}
			wantThreeEntries(t, tt.what+", after", readAccess(t, folder, tt.path), false)
		}
	}

	// A new file in the protected folder takes the three entries.
	file := filepath.Join(plainFolder, "new-file")
	writeTestFile(t, folder, file, "x")
	wantThreeEntries(t, "a file made in the protected folder", readAccess(t, folder, file), true)

	if err := ProtectOwnerOnly(filepath.Join(folder, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a path that does not exist: error = %s, want an error that is fs.ErrNotExist", withoutFolder(err, folder))
	}
}

// A folder that existed with an open list holds files that took an entry for
// another group. After ProtectOwnerOnly no file or folder inside has that
// entry, and the folder above is as it was.
func TestProtectOwnerOnlyReachesWhatIsInTheFolder(t *testing.T) {
	folder := accessListFolder(t)
	open := openFolder(t, folder, "open")

	tree := filepath.Join(open, "tree")
	makeTestFolder(t, folder, tree)
	file := filepath.Join(tree, "a-file")
	writeTestFile(t, folder, file, "x")
	below := filepath.Join(tree, "below")
	makeTestFolder(t, folder, below)
	deep := filepath.Join(below, "a-file")
	writeTestFile(t, folder, deep, "x")
	// A file with a list of its own: an owner-only file.
	secretPath := filepath.Join(tree, "secret")
	secret, err := CreateOwnerOnly(secretPath)
	if err != nil {
		t.Fatalf("CreateOwnerOnly: %s", withoutFolder(err, folder))
	}
	secret.Close()

	inside := []struct{ what, path string }{
		{"a file in the folder", file},
		{"a folder in the folder", below},
		{"a file two levels down", deep},
	}
	wantOtherEntry(t, "the folder, before", readAccess(t, folder, tree))
	for _, tt := range inside {
		wantOtherEntry(t, tt.what+", before", readAccess(t, folder, tt.path))
	}
	openBefore := readAccess(t, folder, open)

	if err := ProtectOwnerOnly(tree); err != nil {
		t.Fatalf("ProtectOwnerOnly: %s", withoutFolder(err, folder))
	}

	wantThreeEntries(t, "the folder, after", readAccess(t, folder, tree), false)
	for _, tt := range inside {
		wantThreeEntries(t, tt.what+", after", readAccess(t, folder, tt.path), true)
	}
	wantThreeEntries(t, "the owner-only file in the folder, after", readAccess(t, folder, secretPath), false)
	if openAfter := readAccess(t, folder, open); listText(openAfter) != listText(openBefore) {
		t.Errorf("the folder above changed: %s, and before: %s", listText(openAfter), listText(openBefore))
	}
}

// The entries that are not the three of an owner-only list: an allow entry
// and a deny entry for another group, and a file with no list at all.
func TestAccessReadsOtherEntries(t *testing.T) {
	folder := accessListFolder(t)

	open := openFolder(t, folder, "open")
	others := entriesFor(readAccess(t, folder, open), TrusteeOther)
	if len(others) != 1 {
		t.Fatalf("%d entries for another trustee, want 1", len(others))
	}
	want := AccessEntry{Trustee: TrusteeOther, Allow: true, Mask: readRights}
	if others[0] != want {
		t.Errorf("the entry for the users group = %+v, want %+v", others[0], want)
	}

	// The entry denies only the right to write the content. The users group
	// holds the user of the test, and the test must still remove the file.
	denied := filepath.Join(folder, "denied")
	writeTestFile(t, folder, denied, "x")
	setUsersEntry(t, folder, denied, windows.DENY_ACCESS, windows.FILE_WRITE_DATA, windows.NO_INHERITANCE)
	list := readAccess(t, folder, denied)
	t.Logf("a file with a deny entry: %s", listText(list))
	others = entriesFor(list, TrusteeOther)
	if len(others) != 1 || others[0].Allow || others[0].FullControl || others[0].Inherited || others[0].Mask&windows.FILE_WRITE_DATA == 0 {
		t.Errorf("the entries for the users group = %+v, want one deny entry with the right to write", others)
	}
	if list.OwnerOnly() {
		t.Error("a list with a deny entry for another trustee reads as owner only")
	}

	// No list at all: Windows admits every account.
	bare := filepath.Join(folder, "bare")
	writeTestFile(t, folder, bare, "x")
	const information = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	if err := windows.SetNamedSecurityInfo(bare, windows.SE_FILE_OBJECT, information, nil, nil, nil, nil); err != nil {
		t.Fatalf("SetNamedSecurityInfoW with no list: %s", withoutFolder(err, folder))
	}
	list = readAccess(t, folder, bare)
	t.Logf("a file with no access list: %s", listText(list))
	if len(list.Entries) != 1 || list.Entries[0] != openToAll().Entries[0] {
		t.Errorf("entries = %+v, want the one entry that allows another trustee full control", list.Entries)
	}
	if list.OwnerOnly() {
		t.Error("a file with no access list reads as owner only")
	}
	if err := ProtectOwnerOnly(bare); err != nil {
		t.Fatalf("ProtectOwnerOnly of the file with no list: %s", withoutFolder(err, folder))
	}
	wantThreeEntries(t, "the file with no list, after ProtectOwnerOnly", readAccess(t, folder, bare), false)
}

func TestAccessOfAPathThatDoesNotExist(t *testing.T) {
	folder := accessListFolder(t)
	list, err := Access(filepath.Join(folder, "missing"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %s, want an error that is fs.ErrNotExist", withoutFolder(err, folder))
	}
	if list.Protected || len(list.Entries) != 0 {
		t.Errorf("list = %+v with an error, want the empty list", list)
	}
}

func TestKeepsAccessLists(t *testing.T) {
	needHardware(t)

	folder := t.TempDir()
	keeps, err := KeepsAccessLists(folder)
	if err != nil {
		t.Fatalf("KeepsAccessLists of the temporary folder: %s", withoutFolder(err, folder))
	}
	t.Logf("the volume of the temporary folder keeps access lists: %v", keeps)

	// The answer is about the volume, so a file gives the same answer.
	file := filepath.Join(folder, "a-file")
	writeTestFile(t, folder, file, "x")
	if ofFile, err := KeepsAccessLists(file); err != nil || ofFile != keeps {
		t.Errorf("KeepsAccessLists of a file = %v, %s; want %v", ofFile, withoutFolder(err, folder), keeps)
	}

	if _, err := KeepsAccessLists(filepath.Join(folder, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a path that does not exist: error = %s, want an error that is fs.ErrNotExist", withoutFolder(err, folder))
	}
}

// The test makes folders inside its temporary folder until the path is
// longer than the classic limit of Windows, and makes every call through
// that path. The paths go to Windows as they are.
func TestAccessListsOnALongPath(t *testing.T) {
	folder := accessListFolder(t)
	long := folder
	for utf16Length(long) < 300 {
		long = filepath.Join(long, "a-folder-with-a-long-name-for-the-test")
	}
	if err := os.MkdirAll(long, 0o700); err != nil {
		t.Fatalf("make the folders: %s", withoutFolder(err, folder))
	}
	t.Logf("the paths of this test have more than %d characters", utf16Length(long))

	if keeps, err := KeepsAccessLists(long); err != nil || !keeps {
		t.Errorf("KeepsAccessLists = %v, %s; want true", keeps, withoutFolder(err, folder))
	}

	private := filepath.Join(long, "private")
	if err := MkdirOwnerOnly(private); err != nil {
		t.Fatalf("MkdirOwnerOnly: %s", withoutFolder(err, folder))
	}
	wantThreeEntries(t, "a folder made with MkdirOwnerOnly", readAccess(t, folder, private), false)

	secretPath := filepath.Join(private, "secret")
	secret, err := CreateOwnerOnly(secretPath)
	if err != nil {
		t.Fatalf("CreateOwnerOnly: %s", withoutFolder(err, folder))
	}
	secret.Close()
	wantThreeEntries(t, "a file made with CreateOwnerOnly", readAccess(t, folder, secretPath), false)

	plain := filepath.Join(long, "plain")
	makeTestFolder(t, folder, plain)
	file := filepath.Join(plain, "a-file")
	writeTestFile(t, folder, file, "x")
	if err := ProtectOwnerOnly(plain); err != nil {
		t.Fatalf("ProtectOwnerOnly: %s", withoutFolder(err, folder))
	}
	wantThreeEntries(t, "a folder after ProtectOwnerOnly", readAccess(t, folder, plain), false)
	wantThreeEntries(t, "a file in that folder", readAccess(t, folder, file), true)
}

// A link has the name that a creation call gets. The call must fail and must
// not make the file or folder that the link names.
func TestOwnerOnlyCreationDoesNotFollowALink(t *testing.T) {
	folder := accessListFolder(t)
	target := filepath.Join(folder, "target")
	link := filepath.Join(folder, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this account cannot make a link: %s", withoutFolder(err, folder))
	}

	file, err := CreateOwnerOnly(link)
	if file != nil {
		file.Close()
		t.Error("CreateOwnerOnly returned a file for the name of a link")
	}
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("CreateOwnerOnly: error = %s, want an error that is fs.ErrExist", withoutFolder(err, folder))
	}
	if err := MkdirOwnerOnly(link); !errors.Is(err, fs.ErrExist) {
		t.Errorf("MkdirOwnerOnly: error = %s, want an error that is fs.ErrExist", withoutFolder(err, folder))
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a call made what the link names (stat error: %s)", withoutFolder(err, folder))
	}
}

// ProtectOwnerOnly and Access name the link itself. The call never changes
// what the link leads to, and the walk through a folder does not enter a link
// inside it, so a folder outside the protected one keeps its list.
func TestAccessListCallsStayOnALink(t *testing.T) {
	folder := accessListFolder(t)
	open := openFolder(t, folder, "open")

	outside := filepath.Join(open, "outside")
	makeTestFolder(t, folder, outside)
	outsideFile := filepath.Join(outside, "a-file")
	writeTestFile(t, folder, outsideFile, "x")
	outsideBefore := listText(readAccess(t, folder, outside))
	fileBefore := listText(readAccess(t, folder, outsideFile))

	tree := filepath.Join(open, "tree")
	makeTestFolder(t, folder, tree)
	inner := filepath.Join(tree, "link")
	if err := os.Symlink(outside, inner); err != nil {
		t.Skipf("this account cannot make a link: %s", withoutFolder(err, folder))
	}

	// Protect the link by name: the folder that it leads to is not changed.
	if err := ProtectOwnerOnly(inner); err != nil {
		t.Fatalf("ProtectOwnerOnly of the link: %s", withoutFolder(err, folder))
	}
	wantThreeEntries(t, "the link, after ProtectOwnerOnly of the link", readAccess(t, folder, inner), false)
	if after := listText(readAccess(t, folder, outside)); after != outsideBefore {
		t.Errorf("the folder that the link leads to changed: %s, and before: %s", after, outsideBefore)
	}

	// Protect the folder that holds a link: the walk does not enter the link.
	other := filepath.Join(tree, "other-link")
	if err := os.Symlink(outside, other); err != nil {
		t.Fatalf("make a link: %s", withoutFolder(err, folder))
	}
	if err := ProtectOwnerOnly(tree); err != nil {
		t.Fatalf("ProtectOwnerOnly of the folder: %s", withoutFolder(err, folder))
	}
	wantThreeEntries(t, "the folder, after", readAccess(t, folder, tree), false)
	if after := listText(readAccess(t, folder, outside)); after != outsideBefore {
		t.Errorf("the folder outside changed: %s, and before: %s", after, outsideBefore)
	}
	if after := listText(readAccess(t, folder, outsideFile)); after != fileBefore {
		t.Errorf("a file outside changed: %s, and before: %s", after, fileBefore)
	}
}

// A link that leads nowhere has a name too: the creation calls fail with
// fs.ErrExist and make nothing.
func TestOwnerOnlyCreationOverADanglingLink(t *testing.T) {
	folder := accessListFolder(t)
	target := filepath.Join(folder, "target")
	link := filepath.Join(folder, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this account cannot make a link: %s", withoutFolder(err, folder))
	}
	if keeps, err := KeepsAccessLists(link); !errors.Is(err, fs.ErrNotExist) || keeps {
		t.Errorf("KeepsAccessLists of a link that leads nowhere = %v, %s; want false and fs.ErrNotExist", keeps, withoutFolder(err, folder))
	}
	if file, err := CreateOwnerOnly(link); file != nil || !errors.Is(err, fs.ErrExist) {
		t.Errorf("CreateOwnerOnly: error = %s, want no file and an error that is fs.ErrExist", withoutFolder(err, folder))
	}
}

// A name with a colon in its last element is a data stream of a file. The
// calls refuse it and make nothing. A colon in a folder above, such as the
// one after a drive letter, is fine.
func TestOwnerOnlyCreationRefusesAStreamName(t *testing.T) {
	folder := accessListFolder(t)
	existing := filepath.Join(folder, "existing")
	writeTestFile(t, folder, existing, "content")

	for _, name := range []string{existing + ":stream", filepath.Join(folder, "new:stream"), existing + "::$DATA"} {
		if file, err := CreateOwnerOnly(name); file != nil || !errors.Is(err, fs.ErrInvalid) {
			if file != nil {
				file.Close()
			}
			t.Errorf("CreateOwnerOnly with a stream name: error = %s, want no file and an error that is fs.ErrInvalid", withoutFolder(err, folder))
		}
		if err := MkdirOwnerOnly(name); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("MkdirOwnerOnly with a stream name: error = %s, want an error that is fs.ErrInvalid", withoutFolder(err, folder))
		}
	}
	if content, err := os.ReadFile(existing); err != nil || string(content) != "content" {
		t.Errorf("the existing file changed: %q, %v", content, err)
	}
	if names, _ := os.ReadDir(folder); len(names) != 1 {
		t.Errorf("the folder holds %d entries, want 1", len(names))
	}
}

func TestIsReparsePoint(t *testing.T) {
	folder := accessListFolder(t)
	target := filepath.Join(folder, "target")
	makeTestFolder(t, folder, target)
	plainFile := filepath.Join(folder, "a-file")
	writeTestFile(t, folder, plainFile, "x")

	junction := filepath.Join(folder, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v (%d bytes of output)", err, len(out))
	}
	gone := filepath.Join(folder, "gone")
	makeTestFolder(t, folder, gone)
	dangling := filepath.Join(folder, "dangling")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", dangling, gone).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v (%d bytes of output)", err, len(out))
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		what, path string
		want       bool
	}{
		{"a folder", target, false},
		{"a file", plainFile, false},
		{"a junction", junction, true},
		{"a junction that leads nowhere", dangling, true},
	}
	symlink := filepath.Join(folder, "symlink")
	if err := os.Symlink(target, symlink); err == nil {
		cases = append(cases, struct {
			what, path string
			want       bool
		}{"a symbolic link", symlink, true})
	}
	for _, tt := range cases {
		got, err := IsReparsePoint(tt.path)
		if err != nil || got != tt.want {
			t.Errorf("%s: IsReparsePoint = %v, %s; want %v", tt.what, got, withoutFolder(err, folder), tt.want)
		}
	}
	if _, err := IsReparsePoint(filepath.Join(folder, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a path that does not exist: error = %s, want an error that is fs.ErrNotExist", withoutFolder(err, folder))
	}
}

// event is a change that Windows reported for a name in a watched folder.
type event struct {
	action uint32
	name   string
}

const (
	actionAdded    = 1 // FILE_ACTION_ADDED
	actionModified = 3 // FILE_ACTION_MODIFIED
)

// watchChanges reports the creations and the changes of access lists that
// happen in a folder while work runs. It makes a file of its own after work,
// changes its list, and reads events until the event for that file arrives.
// Windows delivers the events of one folder in order, so every event of work
// is in the result.
func watchChanges(t *testing.T, folder string, work func()) []event {
	t.Helper()
	name, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatalf("open the folder to watch it: %v", err)
	}
	events := make(chan event, 256)
	done := make(chan struct{})
	go func() {
		defer close(done)
		buffer := make([]byte, 64<<10)
		for {
			var returned uint32
			const mask = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME | windows.FILE_NOTIFY_CHANGE_SECURITY
			if err := windows.ReadDirectoryChanges(handle, &buffer[0], uint32(len(buffer)), false, mask, &returned, nil, 0); err != nil {
				return
			}
			for offset := uint32(0); returned > 0; {
				next := *(*uint32)(unsafe.Pointer(&buffer[offset]))
				action := *(*uint32)(unsafe.Pointer(&buffer[offset+4]))
				length := *(*uint32)(unsafe.Pointer(&buffer[offset+8]))
				units := unsafe.Slice((*uint16)(unsafe.Pointer(&buffer[offset+12])), length/2)
				events <- event{action, windows.UTF16ToString(units)}
				if next == 0 {
					break
				}
				offset += next
			}
		}
	}()
	defer func() {
		// The cancel is lost when the goroutine is between two reads, so it
		// is repeated until the goroutine ends.
		for range 100 {
			_ = windows.CancelIoEx(handle, nil)
			select {
			case <-done:
				_ = windows.CloseHandle(handle)
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
		t.Error("the watcher did not stop")
	}()

	// Windows keeps no event that happens before the first read is waiting.
	// Make files until the watcher reports one.
	armed := false
	for try := 0; try < 250 && !armed; try++ {
		writeTestFile(t, folder, filepath.Join(folder, "warmup"+strconv.Itoa(try)), "x")
		select {
		case got := <-events:
			armed = strings.HasPrefix(got.name, "warmup")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !armed {
		t.Fatal("the watcher saw no event within five seconds")
	}
	time.Sleep(50 * time.Millisecond)
	drain := true
	for drain {
		select {
		case <-events:
		default:
			drain = false
		}
	}

	work()

	const sentinel = "sentinel"
	writeTestFile(t, folder, filepath.Join(folder, sentinel), "x")
	if err := ProtectOwnerOnly(filepath.Join(folder, sentinel)); err != nil {
		t.Fatalf("ProtectOwnerOnly of the sentinel: %s", withoutFolder(err, folder))
	}
	var seen []event
	timeout := time.After(10 * time.Second)
	for {
		select {
		case got := <-events:
			if got.name == sentinel && got.action == actionModified {
				return seen
			}
			if !strings.HasPrefix(got.name, "warmup") {
				seen = append(seen, got)
			}
		case <-timeout:
			t.Fatal("Windows reported no change of the list of the sentinel file within 10 seconds")
		}
	}
}

// A folder or a file that is made and then protected is seen with a change of
// its list. A creation call that carries the list is seen only as a new name.
// That is the difference between the two ways: with the second, no moment
// exists in which the new file or folder has the list of its folder. (A parent
// that withholds WRITE_DAC from the owner cannot show it: the creation calls
// fail there too, as the owner has no right that they need.)
func TestCreationCallsNeverChangeTheList(t *testing.T) {
	folder := accessListFolder(t)

	count := func(events []event, name string, action uint32) int {
		n := 0
		for _, got := range events {
			if got.name == name && got.action == action {
				n++
			}
		}
		return n
	}

	// The control: create, then protect.
	events := watchChanges(t, folder, func() {
		writeTestFile(t, folder, filepath.Join(folder, "plain"), "x")
		if err := ProtectOwnerOnly(filepath.Join(folder, "plain")); err != nil {
			t.Errorf("ProtectOwnerOnly: %s", withoutFolder(err, folder))
		}
	})
	t.Logf("create, then protect: %d events: %v", len(events), events)
	if count(events, "plain", actionAdded) != 1 || count(events, "plain", actionModified) < 1 {
		t.Fatalf("the watcher did not see the change of the list after the creation, so the test shows nothing (%d events)", len(events))
	}

	events = watchChanges(t, folder, func() {
		file, err := CreateOwnerOnly(filepath.Join(folder, "secret"))
		if err != nil {
			t.Errorf("CreateOwnerOnly: %s", withoutFolder(err, folder))
			return
		}
		if _, err := file.WriteString("content"); err != nil {
			t.Errorf("write: %v", err)
		}
		file.Close()
		if err := MkdirOwnerOnly(filepath.Join(folder, "private")); err != nil {
			t.Errorf("MkdirOwnerOnly: %s", withoutFolder(err, folder))
		}
	})
	t.Logf("creation calls: %d events", len(events))
	for _, name := range []string{"secret", "private"} {
		if count(events, name, actionAdded) != 1 {
			t.Errorf("%d creation events for the %s, want 1", count(events, name, actionAdded), name)
		}
		if n := count(events, name, actionModified); n != 0 {
			t.Errorf("%d changes of the list of the %s after its creation, want none", n, name)
		}
	}
}

// setCreatorOwnerEntry gives CREATOR OWNER full control of a path, with the
// inheritance that the caller passes. It is the entry that a folder of the
// profile carries, so a folder made below it inherits the entry as it is.
func setCreatorOwnerEntry(t *testing.T, folder, path string, inheritance uint32) {
	t.Helper()
	creator, err := windows.CreateWellKnownSid(windows.WinCreatorOwnerSid)
	if err != nil {
		t.Fatalf("CreateWellKnownSid for CREATOR OWNER: %v", err)
	}
	var pinner runtime.Pinner
	pinner.Pin(creator)
	defer pinner.Unpin()
	list, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: fileAllAccess,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       inheritance,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeValue: windows.TrusteeValueFromSID(creator),
		},
	}}, nil)
	if err != nil {
		t.Fatalf("SetEntriesInAclW: %v", err)
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, list, nil)
	if err != nil {
		t.Fatalf("SetNamedSecurityInfoW: %s", withoutFolder(err, folder))
	}
}

// TestAccessReadsCreatorOwner checks that an inherited entry for CREATOR OWNER
// reads as TrusteeCreatorOwner, and that the list is not read as owner only.
func TestAccessReadsCreatorOwner(t *testing.T) {
	folder := accessListFolder(t)

	parent := filepath.Join(folder, "creator")
	makeTestFolder(t, folder, parent)
	setCreatorOwnerEntry(t, folder, parent, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT)

	child := filepath.Join(parent, "child")
	makeTestFolder(t, folder, child)
	list := readAccess(t, folder, child)
	t.Logf("a folder below an inherited creator entry: %s", listText(list))
	creator := entriesFor(list, TrusteeCreatorOwner)
	if len(creator) != 1 || !creator[0].Allow || !creator[0].Inherited {
		t.Fatalf("the creator entries of the child = %+v, want one inherited allow entry", creator)
	}
	if others := entriesFor(list, TrusteeOther); len(others) != 0 {
		t.Errorf("%d entries for another account in the child, want none", len(others))
	}
	if list.OwnerOnly() || list.InheritsOwnerOnly() {
		t.Error("a list with a creator entry reads as owner only")
	}
}

// An open folder with its own entry for the users group, a file inside that
// inherits, and a file with an entry of its own. After ProtectOwnerOnly and
// RestoreAccess, each list is the one from before.
func TestRestoreAccessPutsAnOpenFolderBack(t *testing.T) {
	folder := accessListFolder(t)
	open := openFolder(t, folder, "open-folder")
	inherits := filepath.Join(open, "inherits")
	writeTestFile(t, folder, inherits, "x")
	own := filepath.Join(open, "own")
	writeTestFile(t, folder, own, "x")
	setUsersEntry(t, folder, own, windows.GRANT_ACCESS, fileAllAccess, windows.NO_INHERITANCE)

	paths := []string{open, inherits, own}
	before := make([]AccessList, len(paths))
	for index, path := range paths {
		before[index] = readAccess(t, folder, path)
	}
	text, err := AccessText(open)
	if err != nil {
		t.Fatalf("AccessText: %s", withoutFolder(err, folder))
	}
	if err := ProtectOwnerOnly(open); err != nil {
		t.Fatalf("ProtectOwnerOnly: %s", withoutFolder(err, folder))
	}
	if err := RestoreAccess(open, text); err != nil {
		t.Fatalf("RestoreAccess: %s", withoutFolder(err, folder))
	}
	for index, path := range paths {
		after := readAccess(t, folder, path)
		if listText(after) != listText(before[index]) {
			t.Errorf("entry %d: list after the restore = %s, want %s", index, listText(after), listText(before[index]))
		}
	}
	// The text of the folder is the recorded one. It is never printed.
	again, err := AccessText(open)
	if err != nil {
		t.Fatalf("AccessText after the restore: %s", withoutFolder(err, folder))
	}
	if again != text {
		t.Error("AccessText after the restore differs from the recorded text")
	}
}

// setDenyFirstList gives a folder that exists a protected list. The first
// entry denies the users group, and the owner-only entries follow it, so the
// order decides who gets in. The SIDs are pinned until the list is built, and
// no text of the list is ever printed.
func setDenyFirstList(t *testing.T, folder, path string) {
	t.Helper()
	who, err := readTrustees()
	if err != nil {
		t.Fatalf("readTrustees: %s", withoutFolder(err, folder))
	}
	users, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatalf("CreateWellKnownSid for the users group: %v", err)
	}
	var pinner runtime.Pinner
	defer pinner.Unpin()
	sids := []*windows.SID{users, who.user, who.system, who.administrators}
	for _, sid := range sids {
		pinner.Pin(sid)
	}
	inherit := uint32(windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT)
	entry := func(sid *windows.SID, mode windows.ACCESS_MODE) windows.EXPLICIT_ACCESS {
		return windows.EXPLICIT_ACCESS{
			AccessPermissions: fileAllAccess,
			AccessMode:        mode,
			Inheritance:       inherit,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		}
	}
	list, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{
		entry(users, windows.DENY_ACCESS),
		entry(who.user, windows.GRANT_ACCESS),
		entry(who.system, windows.GRANT_ACCESS),
		entry(who.administrators, windows.GRANT_ACCESS),
	}, nil)
	if err != nil {
		t.Fatalf("SetEntriesInAclW: %v", err)
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, list, nil)
	if err != nil {
		t.Fatalf("SetNamedSecurityInfoW: %s", withoutFolder(err, folder))
	}
	runtime.KeepAlive(list)
}

// A protected folder with a deny entry for the users group first keeps the
// flag, the order of its entries and its text. The change between the record
// and the restore is ProtectOwnerOnly, which rebuilds the list.
func TestRestoreAccessOfAProtectedFolder(t *testing.T) {
	folder := accessListFolder(t)
	protected := filepath.Join(folder, "protected")
	makeTestFolder(t, folder, protected)
	setDenyFirstList(t, folder, protected)
	before := readAccess(t, folder, protected)
	if !before.Protected || len(before.Entries) < 2 || before.Entries[0].Allow {
		t.Fatalf("the test list does not start with a deny entry: %s", listText(before))
	}
	text, err := AccessText(protected)
	if err != nil {
		t.Fatalf("AccessText: %s", withoutFolder(err, folder))
	}
	if err := ProtectOwnerOnly(protected); err != nil {
		t.Fatalf("ProtectOwnerOnly: %s", withoutFolder(err, folder))
	}
	if err := RestoreAccess(protected, text); err != nil {
		t.Fatalf("RestoreAccess: %s", withoutFolder(err, folder))
	}
	after := readAccess(t, folder, protected)
	if !after.Protected {
		t.Errorf("the list after the restore is not protected: %s", listText(after))
	}
	if !reflect.DeepEqual(after, before) {
		t.Errorf("list after the restore = %s, want %s (the order or the entries differ)", listText(after), listText(before))
	}
	again, err := AccessText(protected)
	if err != nil {
		t.Fatalf("AccessText after the restore: %s", withoutFolder(err, folder))
	}
	if again != text {
		t.Error("AccessText after the restore differs from the recorded text")
	}
}

// The entries that come from the folder above come back once, not twice.
func TestRestoreAccessTakesTheInheritedEntriesFromAbove(t *testing.T) {
	folder := accessListFolder(t)
	open := openFolder(t, folder, "inherits-folder")
	before := readAccess(t, folder, open)
	text, err := AccessText(open)
	if err != nil {
		t.Fatalf("AccessText: %s", withoutFolder(err, folder))
	}
	if err := ProtectOwnerOnly(open); err != nil {
		t.Fatalf("ProtectOwnerOnly: %s", withoutFolder(err, folder))
	}
	if err := RestoreAccess(open, text); err != nil {
		t.Fatalf("RestoreAccess: %s", withoutFolder(err, folder))
	}
	after := readAccess(t, folder, open)
	if len(after.Entries) != len(before.Entries) {
		t.Errorf("entries after the restore = %d, want %d", len(after.Entries), len(before.Entries))
	}
}

// A folder with no list of its own has no text to record.
func TestAccessTextOfAFolderWithNoList(t *testing.T) {
	folder := accessListFolder(t)
	nullList := filepath.Join(folder, "null-list")
	makeTestFolder(t, folder, nullList)
	if err := windows.SetNamedSecurityInfo(nullList, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, nil, nil); err != nil {
		t.Fatalf("SetNamedSecurityInfoW without a list: %s", withoutFolder(err, folder))
	}
	if _, err := AccessText(nullList); !errors.Is(err, ErrAccessNotRecorded) {
		t.Errorf("AccessText of a folder with no list: error = %s, want ErrAccessNotRecorded", withoutFolder(err, folder))
	}
}

// Text that is no list is refused, and the list is unchanged. The error does
// not hold the text.
func TestRestoreAccessRefusesTextThatIsNoList(t *testing.T) {
	folder := accessListFolder(t)
	target := openFolder(t, folder, "refuses-folder")
	before := readAccess(t, folder, target)
	// The marker is in no path: a path that holds it would make the check
	// below fail for a reason that has nothing to do with the error.
	const marker = "D:(spork-bad-record)"
	for _, text := range []string{"", marker, "D:NO_ACCESS_CONTROL"} {
		err := RestoreAccess(target, text)
		if err == nil {
			t.Errorf("RestoreAccess of a text that is no list: no error")
			continue
		}
		if text != "" && strings.Contains(err.Error(), marker) {
			t.Errorf("RestoreAccess of the marker text: the error holds the text: %s", withoutFolder(err, folder))
		}
	}
	if after := readAccess(t, folder, target); listText(after) != listText(before) {
		t.Errorf("list after the refusals = %s, want %s", listText(after), listText(before))
	}
}

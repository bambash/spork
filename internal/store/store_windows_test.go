package store

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

func TestHeldByAnotherProgram(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"access denied", syscall.ERROR_ACCESS_DENIED, true},
		{"sharing violation", errSharingViolation, true},
		{"lock violation", errLockViolation, true},
		{"file not found", syscall.ERROR_FILE_NOT_FOUND, false},
		{"path not found", syscall.ERROR_PATH_NOT_FOUND, false},
		{"not a system error", errors.New("other"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wrapped := &os.LinkError{Op: "rename", Old: "a", New: "b", Err: tt.err}
			if got := heldByAnotherProgram(wrapped); got != tt.want {
				t.Errorf("heldByAnotherProgram(%v) = %v, want %v", wrapped, got, tt.want)
			}
		})
	}
}

// A program that reads the target holds it open without the right to delete
// it, which is the state a virus scanner leaves a file in. The rename fails
// until the reader closes the file. The test closes it in the first wait, so
// it needs no real time.
func TestWriteFileAtomicWhileAReaderHoldsTheTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	ops := systemOps()
	var firstErr error
	attempts := 0
	ops.rename = func(oldpath, newpath string) error {
		attempts++
		err := os.Rename(oldpath, newpath)
		if attempts == 1 {
			firstErr = err
		}
		return err
	}
	waits := 0
	ops.sleep = func(time.Duration) {
		waits++
		reader.Close()
	}

	if err := writeFileAtomic(ops, path, []byte("new"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if firstErr == nil {
		t.Fatal("the rename over an open file did not fail, so the test shows nothing")
	}
	if !heldByAnotherProgram(firstErr) {
		t.Errorf("the rename error %v is not seen as a held file", firstErr)
	}
	if attempts != 2 || waits != 1 {
		t.Errorf("attempts = %d and waits = %d, want 2 and 1", attempts, waits)
	}
	if got := readFile(t, path); got != "new" {
		t.Errorf("content = %q, want %q", got, "new")
	}
	wantOnlyFile(t, dir, "state.json")
}

// A program that opens the file with no sharing holds it for reads too. The
// read fails until that handle closes. The test closes it in the first wait,
// so it needs no real time, and the value is read on the second try.
func TestReadJSONWhileAProgramHoldsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte(`{"name": "mirepoix"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Share mode 0: no other handle may read or write or delete the file.
	holder, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the file: %v", err)
	}
	defer syscall.CloseHandle(holder)

	ops := systemOps()
	attempts, waits := 0, 0
	ops.readFile = func(p string) ([]byte, error) {
		attempts++
		return os.ReadFile(p)
	}
	ops.sleep = func(time.Duration) {
		waits++
		syscall.CloseHandle(holder)
	}

	var v record
	if err := readJSON(ops, path, &v); err != nil {
		t.Fatalf("readJSON while the file is held: %v", err)
	}
	if v.Name != "mirepoix" {
		t.Errorf("name = %q, want %q", v.Name, "mirepoix")
	}
	if attempts != 2 || waits != 1 {
		t.Errorf("attempts = %d and waits = %d, want 2 and 1", attempts, waits)
	}
}

// Windows does not remove a file that another program has open. The file is
// passed over, and a later call removes it.
func TestRemoveStaleTempPassesOverAnOpenFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json.spork-1.tmp")
	if err := os.WriteFile(path, []byte("left behind"), 0o600); err != nil {
		t.Fatal(err)
	}
	longAgo := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(path, longAgo, longAgo); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	removed, err := RemoveStaleTemp(dir, time.Hour)
	if removed != 0 || err != nil {
		t.Fatalf("while the file is open: removed = %d and error = %v, want 0 and none", removed, err)
	}
	wantOnlyFile(t, dir, "state.json.spork-1.tmp")

	reader.Close()
	removed, err = RemoveStaleTemp(dir, time.Hour)
	if removed != 1 || err != nil {
		t.Fatalf("after the file is closed: removed = %d and error = %v, want 1 and none", removed, err)
	}
}

// "Access denied" for a read-only target never goes away. The write must
// end with an error and leave the file whole.
func TestWriteFileAtomicGivesUpOnAReadOnlyTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	// TempDir cannot remove a read-only file.
	defer os.Chmod(path, 0o600)

	ops := systemOps()
	waits := 0
	ops.sleep = func(time.Duration) { waits++ }

	err := writeFileAtomic(ops, path, []byte("new"), 0o600)
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("error = %v, want access denied", err)
	}
	if waits == 0 {
		t.Error("the write did not wait before it gave up")
	}
	if got := readFile(t, path); got != "old" {
		t.Errorf("content = %q, want the old content", got)
	}
	wantOnlyFile(t, dir, "state.json")
}

// needAccessLists returns a temporary folder on a volume that keeps access
// lists, for a test that reads them. A test logs counts and kinds, never a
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

func TestWriteFileAtomicOwnerOnlyOnWindows(t *testing.T) {
	dir := needAccessLists(t)
	path := filepath.Join(dir, "secret.json")

	if err := WriteFileAtomic(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	list := accessOf(t, path)
	t.Logf("new file: protected=%v, %d entries", list.Protected, len(list.Entries))
	if !list.OwnerOnly() || len(list.Entries) != 3 {
		t.Errorf("a new file: OwnerOnly() = %v with %d entries, want true with 3", list.OwnerOnly(), len(list.Entries))
	}

	// A write that replaces a file that was not owner only.
	plain := filepath.Join(dir, "plain.json")
	if err := os.WriteFile(plain, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if accessOf(t, plain).OwnerOnly() {
		t.Fatal("the file made with os.WriteFile is owner only, so the test shows nothing")
	}
	if err := WriteFileAtomic(plain, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, plain); got != "new" {
		t.Errorf("content = %q, want %q", got, "new")
	}
	if !accessOf(t, plain).OwnerOnly() {
		t.Error("a file that was replaced is not owner only")
	}

	// WriteJSON passes the mode on.
	jsonPath := filepath.Join(dir, "state.json")
	if err := WriteJSON(jsonPath, map[string]int{"a": 1}, 0o600); err != nil {
		t.Fatal(err)
	}
	if !accessOf(t, jsonPath).OwnerOnly() {
		t.Error("a JSON file is not owner only")
	}

	// A second write replaces an owner-only file; no temporary file is left.
	if err := WriteFileAtomic(path, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !accessOf(t, path).OwnerOnly() {
		t.Error("a file that was replaced by a second write is not owner only")
	}
	for _, name := range fileNames(t, dir) {
		if isTempName(name) {
			t.Errorf("a temporary file is left: %d characters", len(name))
		}
	}
	if n := len(fileNames(t, dir)); n != 3 {
		t.Errorf("folder holds %d files, want 3", n)
	}
}

// A write for a mode that admits others leaves the file with what the folder
// passes on.
func TestWriteFileAtomicOpenModeKeepsTheRulesOfTheFolderOnWindows(t *testing.T) {
	dir := needAccessLists(t)
	path := filepath.Join(dir, "public.json")
	if err := WriteFileAtomic(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	list := accessOf(t, path)
	t.Logf("open mode: protected=%v, %d entries", list.Protected, len(list.Entries))
	if list.Protected || list.OwnerOnly() {
		t.Errorf("Protected = %v, OwnerOnly() = %v, want both false", list.Protected, list.OwnerOnly())
	}
	for _, entry := range list.Entries {
		if !entry.Inherited {
			t.Error("an entry is not inherited")
		}
	}
}

// RemoveStaleTemp knows the name of the owner-only temporary file.
func TestRemoveStaleTempKnowsTheOwnerOnlyTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	f, err := createTempFile(dir, "secret.json", true)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	name := filepath.Base(f.Name())
	if !isTempName(name) {
		t.Fatalf("isTempName = false for the owner-only temporary file")
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(f.Name(), old, old); err != nil {
		t.Fatal(err)
	}
	removed, err := RemoveStaleTemp(dir, time.Hour)
	if err != nil || removed != 1 {
		t.Errorf("RemoveStaleTemp = %d, %v; want 1, nil", removed, err)
	}
}

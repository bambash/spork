package integrations

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bambash/spork/internal/winsys"
)

// mustDo stops the test when err is not nil. The message names the step only:
// an error of a file operation holds a path of this machine.
func mustDo(t *testing.T, err error, step string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s failed", step)
	}
}

// TestAccessListOfASettingsFile checks the real access lists of a settings
// file. A tool with a key has an owner-only list after apply and the first
// list again after undo. A tool without a key keeps its list. The check prints
// counts only, never a path or a list.
func TestAccessListOfASettingsFile(t *testing.T) {
	ok, err := winsys.KeepsAccessLists(t.TempDir())
	mustDo(t, err, "check the volume")
	if !ok {
		t.Skip("this volume keeps no access lists")
	}
	ctx := context.Background()

	t.Run("a tool with a key", func(t *testing.T) {
		e := newTestEnv(t)
		e.install(t)
		writeFile(t, e.settingsPath(), sampleSettings)
		first, err := winsys.Access(e.settingsPath())
		mustDo(t, err, "read the access list before apply")
		e.previewAndApply(t)
		applied, err := winsys.Access(e.settingsPath())
		mustDo(t, err, "read the access list after apply")
		if !applied.OwnerOnly() {
			t.Error("the settings file with a key is not owner only after apply")
		}
		_, err = e.svc.Undo(ctx, "claude-code")
		mustDo(t, err, "undo")
		again, err := winsys.Access(e.settingsPath())
		mustDo(t, err, "read the access list after undo")
		if !reflect.DeepEqual(again, first) {
			t.Errorf("undo gave the settings file another access list: %d entries, want %d", len(again.Entries), len(first.Entries))
		}
	})

	t.Run("a tool without a key", func(t *testing.T) {
		tool := toolByID(t, "pi")
		e := newTestEnv(t, pinnedTool(tool))
		path := filepath.Join(append([]string{e.home}, tool.File...)...)
		mustDo(t, os.MkdirAll(filepath.Dir(path), 0o700), "make the folder of the settings file")
		writeFile(t, path, piSample)
		first, err := winsys.Access(path)
		mustDo(t, err, "read the access list before apply")
		p, err := e.svc.Preview(ctx, "pi")
		mustDo(t, err, "preview")
		_, err = e.svc.Apply(ctx, "pi", p.Token)
		mustDo(t, err, "apply")
		applied, err := winsys.Access(path)
		mustDo(t, err, "read the access list after apply")
		if !reflect.DeepEqual(applied, first) {
			t.Errorf("apply gave the settings file another access list: %d entries, want %d", len(applied.Entries), len(first.Entries))
		}
		_, err = e.svc.Undo(ctx, "pi")
		mustDo(t, err, "undo")
		again, err := winsys.Access(path)
		mustDo(t, err, "read the access list after undo")
		if !reflect.DeepEqual(again, first) {
			t.Errorf("undo gave the settings file another access list: %d entries, want %d", len(again.Entries), len(first.Entries))
		}
	})
}

// TestOpenWrittenHoldsTheName checks that an open settings file cannot be
// renamed over or removed while openWritten holds it. The name then still
// leads to the file that was checked when the rights are set.
func TestOpenWrittenHoldsTheName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	const content = "{}"
	writeFile(t, path, content)
	f, err := openWritten(path, []byte(content))
	mustDo(t, err, "open the settings file")
	defer f.Close()
	other := filepath.Join(dir, "other.json")
	writeFile(t, other, "another file")
	if err := os.Rename(other, path); err == nil {
		t.Error("a rename over the open settings file succeeded")
	}
	if err := os.Rename(path, filepath.Join(dir, "moved.json")); err == nil {
		t.Error("the open settings file was renamed")
	}
	if err := os.Remove(path); err == nil {
		t.Error("the open settings file was removed")
	}
}

// skipWithoutAccessLists skips the test on a volume that keeps no access lists,
// where the rights of a restore cannot be compared.
func skipWithoutAccessLists(t *testing.T) {
	t.Helper()
	ok, err := winsys.KeepsAccessLists(t.TempDir())
	mustDo(t, err, "check the volume")
	if !ok {
		t.Skip("this volume keeps no access lists")
	}
}

// makeOtherRights gives the file at path an owner-only list. Its inherited list
// of the record differs, so a restore that reached the file would show.
func makeOtherRights(t *testing.T, path string) {
	t.Helper()
	mustDo(t, winsys.ProtectOwnerOnly(path), "make the list of the other file owner only")
}

// TestFailedRestoreLeavesOwnerOnly checks a record whose text is not a valid
// access list. The restore fails, the file is owner only, and the answer does
// not say that the rights are not known: Spork could prove the owner-only list.
func TestFailedRestoreLeavesOwnerOnly(t *testing.T) {
	skipWithoutAccessLists(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	const content = "{}"
	writeFile(t, path, content)
	if list, err := winsys.Access(path); err != nil || list.OwnerOnly() {
		t.Fatal("the new file is owner only already, so the fallback cannot run")
	}
	err := systemRights().restore(path, sddlPrefix+"this is not SDDL", []byte(content))
	if err == nil {
		t.Fatal("a restore with an invalid list succeeded")
	}
	if errors.Is(err, errRightsNotKnown) {
		t.Error("the error says the rights are not known, but the owner-only list is proven")
	}
	list, err := winsys.Access(path)
	mustDo(t, err, "read the access list after the failed restore")
	if !list.OwnerOnly() {
		t.Error("the file is not owner only after the failed restore")
	}
}

// TestUndoAfterAnAccessListChange checks a list that the user changed after the
// setup. Undo does not give it back: the file stays owner only, and the note
// says so. The list is changed with icacls on the test file only, and the test
// skips when the account cannot change it.
func TestUndoAfterAnAccessListChange(t *testing.T) {
	skipWithoutAccessLists(t)
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	// The Users group of the system, by its well-known SID. The output of icacls
	// names the path, so it is not printed.
	if err := exec.Command("icacls", e.settingsPath(), "/grant", "*S-1-5-32-545:R").Run(); err != nil {
		t.Skipf("the account cannot change the list of its own file: %v", err)
	}
	res, err := e.svc.Undo(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if n := countNotes(res.Notes, rightsClosed); n != 1 {
		t.Errorf("rights-closed notes = %d, want 1", n)
	}
	list, err := winsys.Access(e.settingsPath())
	mustDo(t, err, "read the access list after undo")
	if !list.OwnerOnly() {
		t.Error("undo left a file that is not owner only")
	}
}

// TestVolumeOfTheTemporaryFolder checks that the volume of a folder can be
// read. It makes no assumption about the file system of the test machine.
func TestVolumeOfTheTemporaryFolder(t *testing.T) {
	v, err := systemRights().volume(t.TempDir())
	mustDo(t, err, "read the volume")
	if v != rightsKept && v != rightsAbsent {
		t.Errorf("volume = %d, want kept or absent", v)
	}
}

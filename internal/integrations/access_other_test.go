//go:build !windows

package integrations

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// modeOf returns the permission bits of a file.
func modeOf(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// skipWithoutAccessLists skips the test on a system that cannot read access
// lists. There a file that Spork restores stays owner only, so the test of the
// rights does not hold.
func skipWithoutAccessLists(t *testing.T) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "probe")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := hasAccessList(f); errors.Is(err, errors.ErrUnsupported) {
		t.Skip("this system cannot read access lists")
	}
}

// TestModesOfASettingsFile checks the real permission bits of a settings file
// around an apply and an undo. A tool with a key makes the file owner only
// until undo. A tool without a key keeps its bits. The copy and the journal
// are owner only.
func TestModesOfASettingsFile(t *testing.T) {
	ctx := context.Background()
	skipWithoutAccessLists(t)
	t.Run("a tool with a key", func(t *testing.T) {
		e := newTestEnv(t)
		e.install(t)
		writeFile(t, e.settingsPath(), sampleSettings)
		if err := os.Chmod(e.settingsPath(), 0o644); err != nil {
			t.Fatal(err)
		}
		p, err := e.svc.Preview(ctx, "claude-code")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Apply(ctx, "claude-code", p.Token); err != nil {
			t.Fatal(err)
		}
		if got := modeOf(t, e.settingsPath()); got != 0o600 {
			t.Errorf("mode after apply = %o, want 600", got)
		}
		backup := e.settingsPath() + ".spork-backup-20260102T030405Z"
		if got := modeOf(t, backup); got != 0o600 {
			t.Errorf("mode of the copy = %o, want 600", got)
		}
		if got := modeOf(t, e.svc.journal.path()); got != 0o600 {
			t.Errorf("mode of the journal = %o, want 600", got)
		}
		if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
			t.Fatal(err)
		}
		if got := modeOf(t, e.settingsPath()); got != 0o644 {
			t.Errorf("mode after undo = %o, want 644", got)
		}
	})
	t.Run("a tool without a key", func(t *testing.T) {
		tool := toolByID(t, "pi")
		e := newTestEnv(t, pinnedTool(tool))
		path := filepath.Join(append([]string{e.home}, tool.File...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, piSample)
		if err := os.Chmod(path, 0o640); err != nil {
			t.Fatal(err)
		}
		p, err := e.svc.Preview(ctx, "pi")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Apply(ctx, "pi", p.Token); err != nil {
			t.Fatal(err)
		}
		if got := modeOf(t, path); got != 0o640 {
			t.Errorf("mode after apply = %o, want 640", got)
		}
		if _, err := e.svc.Undo(ctx, "pi"); err != nil {
			t.Fatal(err)
		}
		if got := modeOf(t, path); got != 0o640 {
			t.Errorf("mode after undo = %o, want 640", got)
		}
	})
}

// TestRestoreRefusesAnUnknownRecord checks that a record that is not of the
// form of this system is refused, and that a refused record changes no mode.
// A record of the form it writes is restored.
func TestRestoreRefusesAnUnknownRecord(t *testing.T) {
	skipWithoutAccessLists(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	content := "{}"
	writeFile(t, path, content)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	rights := systemRights()
	// owner-only is the record that a second apply can write to the journal.
	// Undo reads it and gives no rights back. An older build reads it as an
	// unknown record, so it refuses it.
	for i, record := range []string{"", "sddl:x", "mode:9", "mode:7777", "mode:0640 gid:x", ownerOnlyRecord} {
		if err := rights.restore(path, record, []byte(content)); err == nil {
			t.Errorf("record %d was accepted", i)
		}
	}
	if got := modeOf(t, path); got != 0o640 {
		t.Errorf("a refused record changed the mode to %o", got)
	}

	record, err := rights.record(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := rights.restore(path, record, []byte(content)); err != nil {
		t.Fatalf("restore the record: %v", err)
	}
	if got := modeOf(t, path); got != 0o640 {
		t.Errorf("restore gave mode %o, want 640", got)
	}
}

// groupOf returns the group of a file.
func groupOf(t *testing.T, path string) int {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return int(info.Sys().(*syscall.Stat_t).Gid)
}

// TestGroupOfASettingsFile checks that a settings file with another group of
// the test account keeps its group and its mode after apply and undo. The
// test needs a second group of the account, and skips without one.
func TestGroupOfASettingsFile(t *testing.T) {
	skipWithoutAccessLists(t)
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	other := -1
	for _, g := range groups {
		if g != os.Getgid() && g != os.Getegid() {
			other = g
			break
		}
	}
	if other < 0 {
		t.Skip("the test account has no second group")
	}
	ctx := context.Background()
	tool := toolByID(t, "pi")
	e := newTestEnv(t, pinnedTool(tool))
	path := filepath.Join(append([]string{e.home}, tool.File...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, piSample)
	if err := os.Chown(path, -1, other); err != nil {
		t.Skipf("the account cannot set its second group on a file: %v", err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Preview(ctx, "pi")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Apply(ctx, "pi", p.Token); err != nil {
		t.Fatal(err)
	}
	if got := groupOf(t, path); got != other {
		t.Errorf("apply changed the group of the settings file")
	}
	if got := modeOf(t, path); got != 0o640 {
		t.Errorf("mode after apply = %o, want 640", got)
	}
	if _, err := e.svc.Undo(ctx, "pi"); err != nil {
		t.Fatal(err)
	}
	if got := groupOf(t, path); got != other {
		t.Errorf("undo changed the group of the settings file")
	}
	if got := modeOf(t, path); got != 0o640 {
		t.Errorf("mode after undo = %o, want 640", got)
	}
}

// TestRightsAfterTwoApplies checks the mode that Undo gives back, with real
// modes. The first record is 0644. When the user then sets 0640 and keeps the
// group, Undo gives 0640: the rights that both have. When the user changed
// nothing, the file is owner only as Spork left it, and Undo gives 0644.
func TestRightsAfterTwoApplies(t *testing.T) {
	ctx := context.Background()
	skipWithoutAccessLists(t)
	setup := func(t *testing.T) *testEnv {
		e := newTestEnv(t)
		e.install(t)
		writeFile(t, e.settingsPath(), sampleSettings)
		if err := os.Chmod(e.settingsPath(), 0o644); err != nil {
			t.Fatal(err)
		}
		e.previewAndApply(t)
		return e
	}
	t.Run("the user set 0640 with the same group", func(t *testing.T) {
		e := setup(t)
		if err := os.Chmod(e.settingsPath(), 0o640); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
			t.Fatal(err)
		}
		if got := modeOf(t, e.settingsPath()); got != 0o640 {
			t.Errorf("mode after undo = %o, want 640", got)
		}
	})
	t.Run("the user changed nothing", func(t *testing.T) {
		e := setup(t)
		if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
			t.Fatal(err)
		}
		if got := modeOf(t, e.settingsPath()); got != 0o644 {
			t.Errorf("mode after undo = %o, want 644", got)
		}
	})
}

// TestRightsAfterAKeyRemovedOnLinux is the sequence of the first acceptance box
// with real modes. The first record is 0644. The user removes the key, sets
// 0640 and applies again. Undo gives 0640: the rights that both have.
func TestRightsAfterAKeyRemovedOnLinux(t *testing.T) {
	ctx := context.Background()
	skipWithoutAccessLists(t)
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	if err := os.Chmod(e.settingsPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleSettings+"\n")
	if err := os.Chmod(e.settingsPath(), 0o640); err != nil {
		t.Fatal(err)
	}
	e.previewAndApply(t)
	if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, e.settingsPath()); got != 0o640 {
		t.Errorf("mode after undo = %o, want 640", got)
	}
}

// TestKeyCopyKeepsOwnerOnly checks with real modes the copy of a second apply
// that holds the key of the first. The first record is 0644. The user keeps
// the key, sets 0644 again and applies a second time. Undo puts the copy back
// and leaves the file 0600, the mode that Apply keeps while the key is in it.
func TestKeyCopyKeepsOwnerOnly(t *testing.T) {
	ctx := context.Background()
	skipWithoutAccessLists(t)
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	if err := os.Chmod(e.settingsPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleApplied+"\n")
	if err := os.Chmod(e.settingsPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	e.previewAndApply(t)
	res, err := e.svc.Undo(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, e.settingsPath()); got != 0o600 {
		t.Errorf("mode after undo = %o, want 600", got)
	}
	if n := countNotes(res.Notes, rightsClosed); n != 1 {
		t.Errorf("rights-closed notes = %d, want 1", n)
	}
}

// TestVolumeIsNotKnownBeforeAWrite checks that a system without a flag of its
// volumes reports the rights as unproven, and no error.
func TestVolumeIsNotKnownBeforeAWrite(t *testing.T) {
	v, err := systemRights().volume(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if v != rightsUnproven {
		t.Errorf("volume = %d, want unproven", v)
	}
}

// TestApplyInAFolderThatRefusesTheCopy checks that a folder that refuses a new
// file gives the refusal of the proof, and no key. Root writes to any folder,
// so the test skips for root. The mode of the folder is put back, so that the
// temporary folder can be removed.
func TestApplyInAFolderThatRefusesTheCopy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the test needs an account that a read-only folder stops; root can write to any folder")
	}
	ctx := context.Background()
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	p, err := e.svc.Preview(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(e.settingsPath())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err = e.svc.Apply(ctx, "claude-code", p.Token)
	want := noProofText + keyRemedy(toolByID(t, "claude-code"))
	if codeOf(err) != apitypes.CodeIntegrationCannotApply || err.Error() != want {
		t.Errorf("apply error code %q, want %q with the reason of the proof", codeOf(err), apitypes.CodeIntegrationCannotApply)
	}
	if len(e.keys.values) != 0 {
		t.Errorf("%d keys were created, want none", len(e.keys.values))
	}
	if e.stateOf(t) == apitypes.IntegrationApplied {
		t.Error("the integration is applied after a refusal")
	}
}

// TestOwnerOnlyNeedsTheModeAndTheOwner checks the proof on Linux and macOS: a
// file of mode 0600 that the test made is owner only, and a file of mode 0644
// is not. A file of another owner needs root to make, so the test cannot make
// one. The owner check is in the code all the same: it compares the owner of
// the file with the user that runs the test.
func TestOwnerOnlyNeedsTheModeAndTheOwner(t *testing.T) {
	rights := systemRights()
	path := filepath.Join(t.TempDir(), "owned.json")
	writeFile(t, path, "{}")
	owner, err := rights.ownerOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if !owner {
		t.Error("a file of mode 0600 that the user owns is not owner only")
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	owner, err = rights.ownerOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if owner {
		t.Error("a file of mode 0644 is owner only")
	}
}

// makeOtherRights gives the file at path rights that differ from the rights of
// the record of the tests, so a restore that reached the file would show.
func makeOtherRights(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
}

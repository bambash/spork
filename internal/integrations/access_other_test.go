//go:build !windows

package integrations

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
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

// TestModesOfASettingsFile checks the real permission bits of a settings file
// around an apply and an undo. A tool with a key makes the file owner only
// until undo. A tool without a key keeps its bits. The copy and the journal
// are owner only.
func TestModesOfASettingsFile(t *testing.T) {
	ctx := context.Background()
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
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, "{}")
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	rights := systemRights()
	for i, record := range []string{"", "sddl:x", "mode:9", "mode:7777"} {
		if err := rights.restore(path, record); err == nil {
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
	if err := rights.restore(path, record); err != nil {
		t.Fatalf("restore the record: %v", err)
	}
	if got := modeOf(t, path); got != 0o640 {
		t.Errorf("restore gave mode %o, want 640", got)
	}
}

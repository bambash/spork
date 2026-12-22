package integrations

import (
	"context"
	"os"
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

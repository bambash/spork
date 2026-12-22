package doctor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/winsys"
)

// TestHomePrivateFixOnARealFolder runs the fix on an open temporary home: the
// preview, the apply, a new Doctor that undoes it, and the access list after
// each step. It needs an NTFS temporary folder and runs only with
// SPORK_TEST_HARDWARE=1, which tools/preflight.ps1 sets.
func TestHomePrivateFixOnARealFolder(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test changes the access list of a folder: tools/preflight.ps1 runs it with SPORK_TEST_HARDWARE=1")
	}
	home := filepath.Join(t.TempDir(), "spork")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"run", "state", "recipes", "engines", "tools", "logs", "cache", "history"} {
		if err := os.Mkdir(filepath.Join(home, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The built-in Users group, by its SID, so the name does not depend on the language.
	if out, err := exec.Command("icacls", home, "/grant", "*S-1-5-32-545:(OI)(CI)F").CombinedOutput(); err != nil {
		t.Fatalf("icacls of the temporary folder: %v: %s", err, out)
	}
	before, err := winsys.Access(home)
	if err != nil {
		t.Fatal(err)
	}
	layout := config.Layout{Home: home}
	deps := Deps{Layout: layout}
	ctx := context.Background()

	d, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := d.Preview(ctx, fixHomePrivate)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if _, err := d.Apply(ctx, fixHomePrivate, preview.Token); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if err := layout.Ensure(); err != nil {
		t.Errorf("Ensure of the private home: %v", err)
	}

	again, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.Undo(ctx, fixHomePrivate); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	after, err := winsys.Access(home)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Errorf("access list after the undo differs from the list before the fix")
	}
	if journalExists(home) && len(journalOnDisk(t, home)) != 0 {
		t.Error("the journal still holds the fix after the undo")
	}
}

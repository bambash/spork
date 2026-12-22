//go:build !windows

package doctor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/config"
)

// TestHomePrivateFixOnARealFolder runs the fix on an open temporary home: the
// preview, the apply, a new Doctor that undoes it, and the mode after each.
func TestHomePrivateFixOnARealFolder(t *testing.T) {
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
	if err := os.Chmod(home, 0o777); err != nil {
		t.Fatal(err)
	}
	layout := config.Layout{Home: home}
	_, err := config.NewHomePrivacy(layout).Record(home)
	if err != nil {
		t.Skipf("the volume of the temporary folder keeps no mode bits: %v", err)
	}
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
	if info, err := os.Stat(home); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("mode after the apply: %v, %v; want 0700", info.Mode().Perm(), err)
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
	if info, err := os.Stat(home); err != nil || info.Mode().Perm() != 0o777 {
		t.Errorf("mode after the undo: %v, %v; want 0777", info.Mode().Perm(), err)
	}
	if journalExists(home) && len(journalOnDisk(t, home)) != 0 {
		t.Error("the journal still holds the fix after the undo")
	}
}

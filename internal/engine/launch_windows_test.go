package engine

import (
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/winsys"
)

// TestWriteFilesKeyFileInAnOpenFolderOnWindows writes the key file in a
// folder with the access list of a temporary folder. The key file admits
// the owner only, and the test does not print the key.
func TestWriteFilesKeyFileInAnOpenFolderOnWindows(t *testing.T) {
	dir := t.TempDir()
	keeps, err := winsys.KeepsAccessLists(dir)
	if err != nil {
		t.Fatalf("KeepsAccessLists: %v", err)
	}
	if !keeps {
		t.Skip("the volume of the temporary folder keeps no access lists")
	}
	key, err := KeyFile(dir, NewSecret(testKey))
	if err != nil {
		t.Fatalf("KeyFile: %v", err)
	}
	if err := (LaunchPlan{Files: []PlanFile{key}}).WriteFiles(dir); err != nil {
		t.Fatalf("WriteFiles: %v", err)
	}
	list, err := winsys.Access(filepath.Join(dir, KeyFileName))
	if err != nil {
		t.Fatalf("Access: %v", err)
	}
	if !list.OwnerOnly() {
		t.Error("the key file is open to another account")
	}
}

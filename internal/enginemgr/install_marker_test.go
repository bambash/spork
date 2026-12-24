package enginemgr

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// keepFromRemoval makes the removal of the folder of file fail until the test
// ends. Windows refuses to delete a file that a program holds open. Other
// systems refuse to change a folder that has no write permission.
func keepFromRemoval(t *testing.T, file string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return
	}
	if os.Geteuid() == 0 {
		t.Skip("root removes a folder without write permission")
	}
	dir := filepath.Dir(file)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// TestCleanupPutsTheMarkerBackWhenTheFolderStays: a failed install that cannot
// remove its version folder writes its marker again. Otherwise the next install
// takes the rest of the folder for a copy that a person put there.
func TestCleanupPutsTheMarkerBackWhenTheFolderStays(t *testing.T) {
	fx := newFixture(t)
	folder := fx.finalDir()
	writeFiles(t, folder, map[string]string{markerName: "j-9", "python/lib.pyd": "locked"})
	keepFromRemoval(t, filepath.Join(folder, "python", "lib.pyd"))
	w := &work{
		in: fx.installer(), j: &job{id: "j-9"}, ch: fx.basaltOf(), final: folder,
		staging: filepath.Join(fx.layout.EnginesDir(), ".staging", "j-9"), placed: true,
	}
	w.cleanup(errors.New("the install failed"))
	if !markerHolds(folder, "j-9") {
		t.Error("the folder that stays holds no marker of the failed job")
	}
	if _, err := os.Stat(filepath.Join(folder, "python", "lib.pyd")); err != nil {
		t.Errorf("the folder was removed, so the test did not keep it: %v", err)
	}
}

// TestInstallKeepsTheMarkerOfALeftoverThatStays: the start of an install of the
// same version cannot remove a leftover folder whose file is held. The folder
// keeps its marker, so the next install does not refuse it as a copy that a
// person put there.
func TestInstallKeepsTheMarkerOfALeftoverThatStays(t *testing.T) {
	fx := newFixture(t)
	folder := fx.finalDir()
	writeFiles(t, folder, map[string]string{markerName: "j-old", "python/lib.pyd": "locked"})
	keepFromRemoval(t, filepath.Join(folder, "python", "lib.pyd"))
	_, err := fx.installer().Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err == nil {
		t.Fatal("Install returned no error for a folder that cannot be removed")
	}
	if !hasMarker(folder) {
		t.Error("the folder that stays holds no marker")
	}
}

// TestCleanupAtStartKeepsTheMarkerOfALeftoverThatStays: the sweep at the start
// of the daemon keeps the marker of a leftover folder that cannot be removed.
func TestCleanupAtStartKeepsTheMarkerOfALeftoverThatStays(t *testing.T) {
	fx := newFixture(t)
	folder := fx.finalDir()
	writeFiles(t, folder, map[string]string{markerName: "j-old", "python/lib.pyd": "locked"})
	keepFromRemoval(t, filepath.Join(folder, "python", "lib.pyd"))
	if err := fx.installer().Cleanup(nil); err == nil {
		t.Fatal("Cleanup returned no error for a folder that cannot be removed")
	}
	if !hasMarker(folder) {
		t.Error("the folder that stays holds no marker")
	}
}

// TestAnEmptyVersionFolderIsNoCopy: an empty version folder without a marker
// holds no copy, so the install goes on instead of refusing the version. A
// folder with one file and no marker is still refused by
// TestAVersionThatExistsIsRefused.
func TestAnEmptyVersionFolderIsNoCopy(t *testing.T) {
	fx := newFixture(t)
	if err := os.MkdirAll(fx.finalDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.installer().Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatalf("Install = %v, want the install to go on", err)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallDone {
		t.Errorf("state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
}

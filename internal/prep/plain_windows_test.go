package prep

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// makeJunction makes a junction at link that points at target, with mklink, and
// removes it when the test ends. Both paths must be in the temporary folder of the
// test. A junction needs no administrator rights.
func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	t.Cleanup(func() {
		// rmdir removes the junction itself and leaves its target alone.
		_ = exec.Command("cmd", "/c", "rmdir", link).Run()
	})
}

// TestPlainDirRefusesAJunction: plainDir reports a junction as not plain.
func TestPlainDirRefusesAJunction(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	writeFile(t, filepath.Join(target, "keep.txt"), "keep")
	link := filepath.Join(root, "link")
	makeJunction(t, link, target)
	if err := plainDir(link); err == nil {
		t.Fatal("plainDir accepted a junction")
	}
	if err := plainDir(target); err != nil {
		t.Errorf("plainDir refused a plain folder: %v", err)
	}
}

// TestRemoveWorkRefusesAJunctionWorkFolder: a work folder that is a junction is not
// removed, and the folder it points at keeps its files.
func TestRemoveWorkRefusesAJunctionWorkFolder(t *testing.T) {
	models := t.TempDir()
	const jobID = "p-0123456789ab"
	if err := os.MkdirAll(filepath.Join(models, workFolder), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	writeFile(t, filepath.Join(target, "keep.txt"), "keep")
	work := filepath.Join(models, workFolder, jobID)
	makeJunction(t, work, target)

	s := &Service{opts: Options{RemoveAll: os.RemoveAll, Clock: systemClock{}, Logger: nil}}
	s.opts.Logger = logger(nil)
	if err := s.removeWork(context.Background(), models, jobID, work); err == nil {
		t.Fatal("removeWork accepted a junction work folder")
	}
	keeps(t, target)
}

// TestRemoveWorkRefusesAJunctionWorkArea: a .spork-prep folder that is a junction is
// not used, and the folder it points at keeps its files.
func TestRemoveWorkRefusesAJunctionWorkArea(t *testing.T) {
	models := t.TempDir()
	const jobID = "p-0123456789ab"
	target := filepath.Join(t.TempDir(), "elsewhere")
	writeFile(t, filepath.Join(target, jobID, "keep.txt"), "keep")
	makeJunction(t, filepath.Join(models, workFolder), target)

	s := &Service{opts: Options{RemoveAll: os.RemoveAll, Clock: systemClock{}}}
	s.opts.Logger = logger(nil)
	if err := s.removeWork(context.Background(), models, jobID, filepath.Join(models, workFolder, jobID)); err == nil {
		t.Fatal("removeWork accepted a junction work area")
	}
	if err := checkWorkArea(models); err == nil {
		t.Error("checkWorkArea accepted a junction work area")
	}
	if _, err := os.Stat(filepath.Join(target, jobID, "keep.txt")); err != nil {
		t.Errorf("the folder of the junction lost its file: %v", err)
	}
}

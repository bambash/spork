package enginemgr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// recordOfFinal is a record of the copy in the version folder of the test.
func recordOfFinal(fx *fixture) Record {
	return Record{ID: RecordID(engine.Basalt, fx.finalDir()), Engine: engine.Basalt, Dir: fx.finalDir(),
		Root: fx.finalDir(), Version: testVersion, Health: engine.HealthOK}
}

// wantVersionInstalled checks the refusal of an installed version folder.
func wantVersionInstalled(t *testing.T, err error) {
	t.Helper()
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != apitypes.CodeEngineVersionInstalled {
		t.Fatalf("err = %v, want engine_version_installed", err)
	}
}

func TestInstallKeepsAFolderThatARecordNames(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.finalDir(), map[string]string{markerName: "j-old", "bin/basalt.exe": "installed"})
	fx.host.records = append(fx.host.records, recordOfFinal(fx))
	in := fx.installer()
	_, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	wantVersionInstalled(t, err)
	if data, err := os.ReadFile(filepath.Join(fx.finalDir(), "bin", "basalt.exe")); err != nil || string(data) != "installed" {
		t.Errorf("the installed copy was touched: %q, %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(fx.finalDir(), markerName)); err == nil {
		t.Error("the marker of the installed copy stays")
	}
}

func TestInstallKeepsAFolderThatAnInstanceRunsFrom(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.finalDir(), map[string]string{markerName: "j-old", "bin/basalt.exe": "running"})
	fx.host.runsOn[fx.finalDir()] = true
	in := fx.installer()
	_, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	wantVersionInstalled(t, err)
	if _, err := os.Stat(filepath.Join(fx.finalDir(), "bin", "basalt.exe")); err != nil {
		t.Errorf("the folder of the running copy is gone: %v", err)
	}
}

func TestPanicInAStepEndsTheJobAndTheDaemonStays(t *testing.T) {
	fx := newFixture(t)
	fx.host.panicDriver = true
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.FailedStep != apitypes.EngineInstallStepPreflight || end.Code != apitypes.InstallFailureInternal {
		t.Fatalf("end = state %s, step %s, code %s; want failed at preflight with %s", end.State, end.FailedStep, end.Code, apitypes.InstallFailureInternal)
	}
	if !strings.Contains(end.Message, "fault in Spork") || strings.Contains(end.Message, "invented fault") {
		t.Errorf("message = %q, want the fixed text without the panic value", end.Message)
	}
	fx.assertNothingWritten("c-old")

	// The engine is not refused as running: the job has ended.
	fx.host.mu.Lock()
	fx.host.panicDriver = false
	fx.host.mu.Unlock()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatalf("a new install was refused: %v", err)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallDone {
		t.Errorf("the second install ended %s, code %s", end.State, end.Code)
	}
}

func TestJobTailHoldsNoHomeFolderAndNoPassword(t *testing.T) {
	fx := newFixture(t)
	fx.runner.extraTail = []string{
		"reading " + filepath.Join(fx.layout.Home, "cache", "uv"),
		"proxy https://user:s3cret@proxy.example:8080 in use",
	}
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	tail := strings.Join(end.LogTail, "\n")
	if !strings.Contains(tail, "<spork home>") {
		t.Errorf("tail = %q, want the home folder as <spork home>", tail)
	}
	if strings.Contains(tail, fx.layout.Home) || strings.Contains(tail, "s3cret") {
		t.Errorf("tail = %q, holds the home folder or the password", tail)
	}
}

func TestLibrariesFromASymlinkAreRefused(t *testing.T) {
	fx := newFixture(t)
	other := filepath.Join(t.TempDir(), "elsewhere.dll")
	if err := os.WriteFile(other, []byte("invented"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(fx.oldRoot, "bin", "cublas64_13.dll")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, link); err != nil {
		t.Skipf("symlinks are not permitted here: %v", err)
	}
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.FailedStep != "libraries" || end.Code != apitypes.InstallFailureCublasNotFound {
		t.Errorf("end = state %s, step %s, code %s; want cublas_not_found at libraries", end.State, end.FailedStep, end.Code)
	}
}

func TestLibraryLargerThanTheLimitIsRefused(t *testing.T) {
	fx := newFixture(t)
	in := fx.installer()
	in.libraryLimit = 5
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.FailedStep != "libraries" || end.Code != apitypes.InstallFailureLibraryCopy {
		t.Errorf("end = state %s, step %s, code %s; want library_copy_failed at libraries", end.State, end.FailedStep, end.Code)
	}
}

func TestLibrariesOutsideTheBinFolderAreRefused(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.oldRoot, map[string]string{
		"lib/cublas64_13.dll": "invented cublas", "lib/cublasLt64_13.dll": "invented cublasLt", "lib/basalt.exe": "old",
	})
	fx.host.records[0].Executable = filepath.Join(fx.oldRoot, "lib", "basalt.exe")
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.Code != apitypes.InstallFailureCublasNotFound || !strings.Contains(end.Message, "outside its bin folder") {
		t.Errorf("end = code %s, message %q; want cublas_not_found naming the bin folder", end.Code, end.Message)
	}
}

func TestFailedRegisterKeepsTheFolderThatTheRecordNames(t *testing.T) {
	fx := newFixture(t)
	fx.host.registerWritesThenFails = true
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.FailedStep != apitypes.EngineInstallStepRegister {
		t.Fatalf("end = state %s, step %s; want failed at register", end.State, end.FailedStep)
	}
	if _, err := os.Stat(filepath.Join(fx.finalDir(), "bin", "basalt.exe")); err != nil {
		t.Errorf("the folder that the record names is gone: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(fx.finalDir(), markerName)); err == nil {
		t.Error("the marker of the kept folder stays")
	}
}

func TestInstallRefusesAFolderOutsideTheHome(t *testing.T) {
	fx := newFixture(t)
	outside := t.TempDir()
	if err := os.MkdirAll(fx.layout.Home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(fx.layout.Home, "engines")); err != nil {
		t.Skipf("symlinks are not permitted here: %v", err)
	}
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailurePathOutsideHome {
		t.Errorf("end = state %s, code %s; want path_outside_home", end.State, end.Code)
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Errorf("the folder outside the home holds %d entries (%v); want none", len(entries), err)
	}
}

func TestCleanupRemovesUVLeftovers(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.layout.Home, map[string]string{
		"tools/uv/.download-0.0.1.zip":      "x",
		"tools/uv/.download-0.0.1.zip.part": "x",
		"tools/uv/.unpack-0.0.1/uv.exe":     "x",
	})
	in := fx.installer()
	if err := in.Cleanup(nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".download-0.0.1.zip", ".download-0.0.1.zip.part", ".unpack-0.0.1"} {
		if _, err := os.Lstat(filepath.Join(fx.layout.ToolsDir(), "uv", name)); err == nil {
			t.Errorf("%s stays", name)
		}
	}
}

func TestCancelledUVDownloadLeavesNoTemporaryFiles(t *testing.T) {
	fx := newFixture(t)
	fx.hold(uvPath)
	in := fx.installer()
	job, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	fx.waitStarted()
	if _, err := in.Cancel(t.Context(), "basalt", job.ID); err != nil {
		t.Fatal(err)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallCancelled {
		t.Fatalf("state = %s", end.State)
	}
	entries, err := os.ReadDir(filepath.Join(fx.layout.ToolsDir(), "uv"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".download-") || strings.HasPrefix(e.Name(), ".unpack-") {
			t.Errorf("%s stays after the cancel", e.Name())
		}
	}
}

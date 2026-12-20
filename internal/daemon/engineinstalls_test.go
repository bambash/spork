package daemon

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"spork/internal/api/apitypes"
	"spork/internal/config"
	"spork/internal/engine"
	"spork/internal/enginemgr"
	"spork/internal/fleet"
)

// writeBasaltCopyAt writes the files of a copy of Basalt into dir. Nothing
// runs them: the tests answer for the program.
func writeBasaltCopyAt(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{
		"bin/basalt.exe", "bin/basalt-vision.exe", "bin/cublas64_13.dll", "bin/cublasLt64_13.dll",
		".venv/Scripts/python.exe",
	} {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(name)), nil)
	}
}

// managedInstall returns what an install of the version found in dir.
// Invented values.
func managedInstall(dir, version string) (engine.Installation, enginemgr.Managed) {
	return engine.Installation{
			Engine: engine.Basalt, Version: version, Root: dir,
			Executable: filepath.Join(dir, "bin", "basalt.exe"), Health: engine.HealthOK, Managed: true,
		}, enginemgr.Managed{
			Channel: "upstream", Tag: "v" + version, Commit: strings.Repeat("ab", 20),
			Archive: "basalt-v" + version + "-windows-arm64.zip", ArchiveSHA256: strings.Repeat("cd", 32),
		}
}

// lateUsers names the instances of a fleet that the test builds after the
// setup. Until mgr is set, no instance runs.
type lateUsers struct {
	mgr *fleet.Manager
	// fake names the instances of a test that has no fleet.
	fake []fleet.Use
}

func (u *lateUsers) InUse() []fleet.Use {
	if u.mgr == nil {
		return u.fake
	}
	return u.mgr.InUse()
}

// installSetup is an old adopted copy in engines.dirs, the services of the
// copies over it, and the host of the installs.
type installSetup struct {
	layout  config.Layout
	oldRoot string
	src     *machineSources
	folders *engineFolderSettings
	copies  *engineCopyService
	host    *installHost
}

func newInstallSetup(t *testing.T, users copyUsers, log *slog.Logger, modelDirs []string) installSetup {
	t.Helper()
	layout := config.Layout{Home: t.TempDir()}
	if err := os.MkdirAll(layout.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	oldRoot := writeBasaltCopy(t)
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Engines.Dirs = []string{oldRoot}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	src := newMachineSourcesWith(machineDeps{
		engines: []engine.Engine{basaltFor(log)}, engineDirs: []string{oldRoot}, modelDirs: modelDirs,
		recordsFile: filepath.Join(layout.StateDir(), enginemgr.FileName), getenv: noEnv, log: log,
	})
	folders := newEngineFolderSettings(layout, src.installs, log)
	copies := newEngineCopyService(src.installs, folders, users)
	return installSetup{
		layout: layout, oldRoot: oldRoot, src: src, folders: folders, copies: copies,
		host: &installHost{installs: src.installs, folders: folders, copies: copies, users: users},
	}
}

func TestInstallHostRegistersAManagedCopy(t *testing.T) {
	buf := &syncBuffer{}
	log := testLogger(buf)
	ctx := t.Context()
	s := newInstallSetup(t, stubUsers(nil), log, nil)
	newRoot := filepath.Join(s.layout.EnginesDir(), "basalt", "0.10.0")
	writeBasaltCopyAt(t, newRoot)
	inst, m := managedInstall(newRoot, "0.10.0")

	rec, err := s.host.Register(ctx, engine.Basalt, newRoot, inst, m)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if rec.Adopted || rec.Managed == nil || rec.Managed.Tag != "v0.10.0" {
		t.Fatalf("record = %+v, want a managed copy with the tag v0.10.0", rec)
	}
	cfg, err := config.Load(s.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.Engines.Dirs, "|") != s.oldRoot+"|"+newRoot {
		t.Errorf("engines.dirs = %q, want the old copy and the new one", cfg.Engines.Dirs)
	}

	list, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copies := list.Engines[0].Installations
	if len(copies) != 2 {
		t.Fatalf("copies = %+v, want two", copies)
	}
	got := copies[1]
	if got.ID != rec.ID || got.Version != "0.10.0" || got.Health != "ok" || got.Adopted || got.Default {
		t.Errorf("new copy in the list = %+v", got)
	}

	records, def := s.host.Copies(engine.Basalt)
	if len(records) != 2 || def != "" {
		t.Fatalf("Copies = %d records, default %q; want 2 and none", len(records), def)
	}
	if err := s.copies.SetDefault(ctx, "basalt", rec.ID); err != nil {
		t.Fatalf("SetDefault: %v", err)
	}
	if _, def = s.host.Copies(engine.Basalt); def != rec.ID {
		t.Errorf("default = %q, want %q", def, rec.ID)
	}

	// A start after a restart still finds the managed copy in its folder.
	cfg, err = config.Load(s.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	again := newMachineSourcesWith(machineDeps{
		engines: []engine.Engine{basaltFor(log)}, engineDirs: cfg.Engines.Dirs,
		recordsFile: filepath.Join(s.layout.StateDir(), enginemgr.FileName), getenv: noEnv, log: log,
	})
	back, _ := again.installs.copiesOf(engine.Basalt)
	var kept bool
	for _, r := range back {
		if r.ID == rec.ID && r.Managed != nil {
			kept = true
		}
	}
	if !kept {
		t.Errorf("after a restart the records = %+v, want the managed copy", back)
	}
}

func TestAnUpdateSwitchesTheDefaultAndLeavesTheRunningModel(t *testing.T) {
	buf := &syncBuffer{}
	log := testLogger(buf)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	models := t.TempDir()
	writeTestPack(t, filepath.Join(models, "tern-9b.basalt"), testMeta("Tern 9B", "tern", 8192))

	users := &lateUsers{}
	s := newInstallSetup(t, users, log, []string{models})
	procs := newRecordingProcs()
	mgr := machineFleet(t, s.src, procs, log)
	users.mgr = mgr
	defer func() {
		if err := mgr.Close(ctx); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.copies.SetDefault(ctx, "basalt", enginemgr.RecordID(engine.Basalt, s.oldRoot)); err != nil {
		t.Fatalf("SetDefault of the old copy: %v", err)
	}
	list, err := mgr.Models(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := mgr.Start(ctx, fleet.StartRequest{Model: list[0].ID})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !s.host.RunsOn(engine.Basalt, s.oldRoot) {
		t.Fatal("the running model does not run on the old copy")
	}

	newRoot := filepath.Join(s.layout.EnginesDir(), "basalt", "0.10.0")
	writeBasaltCopyAt(t, newRoot)
	nextInst, m := managedInstall(newRoot, "0.10.0")
	rec, err := s.host.Register(ctx, engine.Basalt, newRoot, nextInst, m)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := s.host.SetDefault(ctx, engine.Basalt, rec.ID); err != nil {
		t.Fatalf("SetDefault of the new copy: %v", err)
	}

	if n := len(procs.started()); n != 1 {
		t.Errorf("started %d processes, want only the first start", n)
	}
	var running []string
	for _, i := range mgr.List() {
		if i.StoppedAt == nil {
			running = append(running, i.ID)
		}
	}
	if len(running) != 1 || running[0] != inst.ID {
		t.Errorf("running instances = %v, want the first one %s", running, inst.ID)
	}
	if !s.host.RunsOn(engine.Basalt, s.oldRoot) || s.host.RunsOn(engine.Basalt, newRoot) {
		t.Error("the running model should still run on the old copy only")
	}
	if _, def := s.host.Copies(engine.Basalt); def != rec.ID {
		t.Errorf("default = %q, want %q", def, rec.ID)
	}
}

func TestRemoveDeletesOnlyTheFolderOfAManagedCopy(t *testing.T) {
	buf := &syncBuffer{}
	log := testLogger(buf)
	ctx := t.Context()
	s := newInstallSetup(t, stubUsers(nil), log, nil)
	if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}

	// A managed copy that is not the default goes, with its folder.
	first := filepath.Join(s.layout.EnginesDir(), "basalt", "0.10.0")
	writeBasaltCopyAt(t, first)
	inst, m := managedInstall(first, "0.10.0")
	rec, err := s.host.Register(ctx, engine.Basalt, first, inst, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.copies.Remove(ctx, "basalt", rec.ID); err != nil {
		t.Fatalf("Remove of a managed copy: %v", err)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Errorf("the folder of the removed managed copy stays: %v", err)
	}
	cfg, err := config.Load(s.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.Engines.Dirs, "|") != s.oldRoot {
		t.Errorf("engines.dirs = %q, want the old copy only", cfg.Engines.Dirs)
	}

	// The default managed copy is refused, and its folder stays.
	second := filepath.Join(s.layout.EnginesDir(), "basalt", "0.11.0")
	writeBasaltCopyAt(t, second)
	inst, m = managedInstall(second, "0.11.0")
	rec, err = s.host.Register(ctx, engine.Basalt, second, inst, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.copies.SetDefault(ctx, "basalt", rec.ID); err != nil {
		t.Fatal(err)
	}
	err = s.copies.Remove(ctx, "basalt", rec.ID)
	var coded *enginemgr.Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeEngineCopyDefault {
		t.Fatalf("Remove of the default managed copy = %v, want engine_copy_default", err)
	}
	if _, err := os.Stat(filepath.Join(second, "bin", "basalt.exe")); err != nil {
		t.Errorf("the default copy lost its files: %v", err)
	}

	// A record that names a folder outside the engines folder is never
	// deleted, even though it is a managed copy.
	elsewhere := filepath.Join(t.TempDir(), "elsewhere", "0.12.0")
	writeBasaltCopyAt(t, elsewhere)
	inst, m = managedInstall(elsewhere, "0.12.0")
	rec, err = s.host.Register(ctx, engine.Basalt, elsewhere, inst, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.copies.Remove(ctx, "basalt", rec.ID); err == nil {
		t.Fatal("Remove of a copy outside the engines folder gave no error")
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "bin", "basalt.exe")); err != nil {
		t.Errorf("a folder outside the engines folder lost its files: %v", err)
	}
	// The refusal comes before the record leaves: the copy is still there.
	if records, _ := s.host.Copies(engine.Basalt); !hasRecord(records, rec.ID) {
		t.Errorf("the record of the refused copy left Spork: %+v", records)
	}
	cfg, err = config.Load(s.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cfg.Engines.Dirs, elsewhere) {
		t.Errorf("engines.dirs = %q, want the refused folder still there", cfg.Engines.Dirs)
	}

	// The default moves to the managed copy in the engines folder, so the
	// adopted copy may leave. Its files stay: Spork never deletes an adopted
	// copy.
	if err := s.copies.SetDefault(ctx, "basalt", enginemgr.RecordID(engine.Basalt, second)); err != nil {
		t.Fatal(err)
	}
	if err := s.copies.Remove(ctx, "basalt", enginemgr.RecordID(engine.Basalt, s.oldRoot)); err != nil {
		t.Fatalf("Remove of the adopted copy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.oldRoot, "bin", "basalt.exe")); err != nil {
		t.Errorf("the adopted copy lost its files: %v", err)
	}
}

func TestDeleteManagedFolderRefusesALink(t *testing.T) {
	enginesDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	writeFile(t, filepath.Join(target, "keep.txt"), []byte("kept"))
	dir := filepath.Join(enginesDir, "basalt", "0.10.0")
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, dir); err != nil {
		t.Skipf("the system gives no symbolic links (FN-17): %v", err)
	}
	r := enginemgr.Record{ID: "b-test", Engine: engine.Basalt, Dir: dir, Managed: &enginemgr.Managed{}}
	if err := deleteManagedFolder(enginesDir, r); err == nil {
		t.Fatal("deleteManagedFolder followed a link")
	}
	if _, err := os.Stat(filepath.Join(target, "keep.txt")); err != nil {
		t.Errorf("the file behind the link was deleted: %v", err)
	}
}

// hasRecord reports whether a record with the ID is in records.
func hasRecord(records []enginemgr.Record, id string) bool {
	for _, r := range records {
		if r.ID == id {
			return true
		}
	}
	return false
}

// fakeJobs lists the install jobs of a test.
type fakeJobs struct {
	list apitypes.EngineInstallList
}

func (f fakeJobs) Installs(_ context.Context, _ string) (apitypes.EngineInstallList, error) {
	return f.list, nil
}

// registerManaged writes a copy of Basalt in the engines folder as version and
// registers it as a managed copy. It returns the record and the folder.
func registerManaged(t *testing.T, s installSetup, version string) (enginemgr.Record, string) {
	t.Helper()
	dir := filepath.Join(s.layout.EnginesDir(), "basalt", version)
	writeBasaltCopyAt(t, dir)
	inst, m := managedInstall(dir, version)
	rec, err := s.host.Register(t.Context(), engine.Basalt, dir, inst, m)
	if err != nil {
		t.Fatalf("Register %s: %v", version, err)
	}
	return rec, dir
}

func TestAManagedCopyWhoseFolderIsGoneIsRemoved(t *testing.T) {
	log := testLogger(&syncBuffer{})
	ctx := t.Context()
	s := newInstallSetup(t, stubUsers(nil), log, nil)
	if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	rec, dir := registerManaged(t, s, "0.10.0")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := s.copies.Remove(ctx, "basalt", rec.ID); err != nil {
		t.Fatalf("Remove of a managed copy whose folder is gone: %v", err)
	}
	if records, _ := s.host.Copies(engine.Basalt); hasRecord(records, rec.ID) {
		t.Error("the record of the removed copy stays")
	}
	cfg, err := config.Load(s.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.Engines.Dirs, "|") != s.oldRoot {
		t.Errorf("engines.dirs = %q, want the old copy only", cfg.Engines.Dirs)
	}
}

func TestAFailedDeleteKeepsTheRecordAndSaysSo(t *testing.T) {
	log := testLogger(&syncBuffer{})
	ctx := t.Context()
	s := newInstallSetup(t, stubUsers(nil), log, nil)
	if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	rec, dir := registerManaged(t, s, "0.10.0")
	s.folders.deleteFolder = func(string, enginemgr.Record) error {
		return errors.New("example: a program holds a file")
	}

	err := s.copies.Remove(ctx, "basalt", rec.ID)
	var coded *enginemgr.Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeEngineCopyInUse {
		t.Fatalf("Remove with a failed delete = %v, want engine_copy_in_use", err)
	}
	if !strings.Contains(coded.Message, dir) || !strings.Contains(coded.Message, "Close that program") {
		t.Errorf("message = %q, want the folder and the advice", coded.Message)
	}
	if records, _ := s.host.Copies(engine.Basalt); !hasRecord(records, rec.ID) {
		t.Error("a failed delete removed the record; the owner could not try again")
	}
	cfg, err := config.Load(s.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cfg.Engines.Dirs, dir) {
		t.Errorf("engines.dirs = %q, want the folder still there", cfg.Engines.Dirs)
	}
	if _, err := os.Stat(filepath.Join(dir, "bin", "basalt.exe")); err != nil {
		t.Errorf("the files of the copy changed: %v", err)
	}
}

func TestAnInstallIntoTheFolderBlocksTheRemove(t *testing.T) {
	tests := []struct {
		name   string
		state  string
		refuse bool
	}{
		{"running", apitypes.EngineInstallRunning, true},
		{"ended", apitypes.EngineInstallDone, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := testLogger(&syncBuffer{})
			ctx := t.Context()
			s := newInstallSetup(t, stubUsers(nil), log, nil)
			if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
				t.Fatal(err)
			}
			rec, dir := registerManaged(t, s, "0.10.0")
			s.copies.jobs = fakeJobs{list: apitypes.EngineInstallList{Installs: []apitypes.EngineInstall{
				{ID: "j-0a0b0c0d0e0f", Engine: "basalt", Version: "0.10.0", State: tt.state},
			}}}

			err := s.copies.Remove(ctx, "basalt", rec.ID)
			var coded *enginemgr.Error
			if tt.refuse {
				if !errors.As(err, &coded) || coded.Code != apitypes.CodeEngineInstallRunning {
					t.Fatalf("Remove during an install = %v, want engine_install_running", err)
				}
				if records, _ := s.host.Copies(engine.Basalt); !hasRecord(records, rec.ID) {
					t.Error("a remove during an install took the record")
				}
				if _, err := os.Stat(filepath.Join(dir, "bin", "basalt.exe")); err != nil {
					t.Errorf("a remove during an install deleted the folder: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Remove after the install ended: %v", err)
			}
		})
	}
}

func TestDeleteManagedFolderRefusesTheEnginesFolderAndTheHome(t *testing.T) {
	home := t.TempDir()
	enginesDir := filepath.Join(home, "engines")
	writeFile(t, filepath.Join(enginesDir, "basalt", "0.10.0", "bin", "basalt.exe"), nil)
	writeFile(t, filepath.Join(home, "keep.txt"), []byte("kept"))
	tests := []struct {
		name string
		dir  string
	}{
		{"the engines folder", enginesDir},
		{"the home", home},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := enginemgr.Record{ID: "b-test", Engine: engine.Basalt, Dir: tt.dir, Managed: &enginemgr.Managed{}}
			var refused *folderRefusal
			if err := deleteManagedFolder(enginesDir, r); !errors.As(err, &refused) {
				t.Fatalf("deleteManagedFolder = %v, want a refusal", err)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(enginesDir, "basalt", "0.10.0", "bin", "basalt.exe")); err != nil {
		t.Errorf("the engines folder lost a copy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "keep.txt")); err != nil {
		t.Errorf("the home lost a file: %v", err)
	}
}

func TestDeleteManagedFolderRefusesALinkAboveTheVersionFolder(t *testing.T) {
	home := t.TempDir()
	enginesDir := filepath.Join(home, "engines")
	if err := os.MkdirAll(enginesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	writeFile(t, filepath.Join(target, "0.10.0", "bin", "basalt.exe"), nil)
	if err := os.Symlink(target, filepath.Join(enginesDir, "basalt")); err != nil {
		t.Skipf("the system gives no symbolic links (FN-17): %v", err)
	}
	dir := filepath.Join(enginesDir, "basalt", "0.10.0")
	r := enginemgr.Record{ID: "b-test", Engine: engine.Basalt, Dir: dir, Managed: &enginemgr.Managed{}}
	var refused *folderRefusal
	if err := deleteManagedFolder(enginesDir, r); !errors.As(err, &refused) {
		t.Fatalf("deleteManagedFolder through a link = %v, want a refusal", err)
	}
	if _, err := os.Stat(filepath.Join(target, "0.10.0", "bin", "basalt.exe")); err != nil {
		t.Errorf("the target of the link lost its files: %v", err)
	}
}

func TestRemoveForgetsARegisteredCopyInsideTheEnginesFolder(t *testing.T) {
	log := testLogger(&syncBuffer{})
	ctx := t.Context()
	s := newInstallSetup(t, stubUsers(nil), log, nil)
	dir := filepath.Join(s.layout.EnginesDir(), "basalt", "0.10.0")
	writeBasaltCopyAt(t, dir)
	// The owner registers the folder: it is adopted, with no managed mark.
	if _, err := s.folders.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{s.oldRoot, dir}}); err != nil {
		t.Fatalf("ApplyEngineFolders: %v", err)
	}
	if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	rec := enginemgr.RecordID(engine.Basalt, dir)
	if err := s.copies.Remove(ctx, "basalt", rec); err != nil {
		t.Fatalf("Remove of a registered copy: %v", err)
	}
	if records, _ := s.host.Copies(engine.Basalt); hasRecord(records, rec) {
		t.Error("the record of the registered copy stays")
	}
	for _, name := range []string{"bin/basalt.exe", "bin/cublas64_13.dll"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Errorf("the registered copy lost %s: %v", name, err)
		}
	}
}

func TestAnInstanceOnAManagedCopyRefusesTheRemove(t *testing.T) {
	// The fleet lists an instance in these states as one that may run. The
	// remove reads that list: each state refuses the remove.
	states := []string{"queued", "starting", "loading", "ready", "stopping"}
	for _, state := range states {
		t.Run(state, func(t *testing.T) {
			log := testLogger(&syncBuffer{})
			ctx := t.Context()
			users := &lateUsers{}
			s := newInstallSetup(t, users, log, nil)
			if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
				t.Fatal(err)
			}
			rec, dir := registerManaged(t, s, "0.10.0")
			users.fake = []fleet.Use{{InstanceID: "i-" + state, Engine: engine.Basalt, Root: dir}}

			err := s.copies.Remove(ctx, "basalt", rec.ID)
			var coded *enginemgr.Error
			if !errors.As(err, &coded) || coded.Code != apitypes.CodeEngineCopyInUse {
				t.Fatalf("Remove with an instance %s = %v, want engine_copy_in_use", state, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "bin", "basalt.exe")); err != nil {
				t.Errorf("the folder of the copy in use changed: %v", err)
			}
			if records, _ := s.host.Copies(engine.Basalt); !hasRecord(records, rec.ID) {
				t.Error("the record of the copy in use left Spork")
			}
		})
	}
}

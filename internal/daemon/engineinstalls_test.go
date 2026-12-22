package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/proc"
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

	// No default is saved, so the default is the copy that a start uses: the
	// first copy that can run, the old copy.
	records, def := s.host.Copies(engine.Basalt)
	if len(records) != 2 || def != enginemgr.RecordID(engine.Basalt, s.oldRoot) {
		t.Fatalf("Copies = %d records, default %q; want 2 and the old copy", len(records), def)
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

// startCopyCase is a set of copies and the saved default, with the copy
// that a start uses.
type startCopyCase struct {
	name    string
	records []enginemgr.Record
	saved   string
	want    string
}

func TestStartCopyID(t *testing.T) {
	ok := func(id string) enginemgr.Record {
		return enginemgr.Record{ID: id, Engine: engine.Basalt, Version: "0.8.0", Health: engine.HealthOK}
	}
	broken := func(id string) enginemgr.Record {
		return enginemgr.Record{ID: id, Engine: engine.Basalt, Version: "0.8.0", Health: engine.HealthBroken}
	}
	degraded := func(id string) enginemgr.Record {
		return enginemgr.Record{ID: id, Engine: engine.Basalt, Version: "0.8.0", Health: engine.HealthDegraded}
	}
	tests := []startCopyCase{
		{name: "no copy", records: nil, saved: "", want: ""},
		{name: "no copy and a saved default that names nothing", records: nil, saved: "c-gone", want: ""},
		{name: "one copy and no saved default", records: []enginemgr.Record{ok("c-a")}, want: "c-a"},
		{name: "the saved default wins over the rule", records: []enginemgr.Record{ok("c-a"), ok("c-b")}, saved: "c-b", want: "c-b"},
		{name: "a broken saved default loses to a copy that can run", records: []enginemgr.Record{ok("c-a"), broken("c-b")}, saved: "c-b", want: "c-a"},
		{name: "a degraded saved default wins", records: []enginemgr.Record{ok("c-a"), degraded("c-b")}, saved: "c-b", want: "c-b"},
		{name: "a saved default that names no copy falls back to the rule", records: []enginemgr.Record{ok("c-a")}, saved: "c-gone", want: "c-a"},
		{name: "no saved default takes the first copy that can run", records: []enginemgr.Record{broken("c-a"), ok("c-b")}, want: "c-b"},
		{name: "no copy can run and the first copy is taken", records: []enginemgr.Record{broken("c-a"), broken("c-b")}, want: "c-a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := startCopyID(tt.records, tt.saved); got != tt.want {
				t.Errorf("startCopyID = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestTheDefaultOfTheInstallerIsTheCopyThatAStartUses checks the copies
// that the installer reads: with one copy and no saved default, and with a
// saved default that is not the copy the rule picks.
func TestTheDefaultOfTheInstallerIsTheCopyThatAStartUses(t *testing.T) {
	buf := &syncBuffer{}
	log := testLogger(buf)
	ctx := t.Context()
	s := newInstallSetup(t, stubUsers(nil), log, nil)
	if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	oldID := enginemgr.RecordID(engine.Basalt, s.oldRoot)

	records, def := s.host.Copies(engine.Basalt)
	if len(records) != 1 || def != oldID {
		t.Fatalf("one copy and no saved default: Copies = %d records, default %q; want the old copy %q", len(records), def, oldID)
	}
	// The engine list flags the same copy as the default.
	list, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c := list.Engines[0].Installations; len(c) != 1 || !c[0].Default {
		t.Errorf("engine list = %+v, want the one copy flagged as the default", c)
	}

	newRoot := filepath.Join(s.layout.EnginesDir(), "basalt", "0.10.0")
	writeBasaltCopyAt(t, newRoot)
	inst, m := managedInstall(newRoot, "0.10.0")
	rec, err := s.host.Register(ctx, engine.Basalt, newRoot, inst, m)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, def = s.host.Copies(engine.Basalt); def != oldID {
		t.Fatalf("two copies and no saved default: default %q, want the copy a start uses %q", def, oldID)
	}
	if err := s.copies.SetDefault(ctx, "basalt", rec.ID); err != nil {
		t.Fatalf("SetDefault: %v", err)
	}
	if _, def = s.host.Copies(engine.Basalt); def != rec.ID {
		t.Errorf("saved default %q, want %q, not the copy the rule picks", def, rec.ID)
	}
}

// TestRemoveRefusesTheCopyThatAStartUsesWithNoSavedDefault checks the guard
// of a removal. The old copy is broken, so the managed copy is the copy that
// a start uses, and no default is saved.
func TestRemoveRefusesTheCopyThatAStartUsesWithNoSavedDefault(t *testing.T) {
	buf := &syncBuffer{}
	log := testLogger(buf)
	ctx := t.Context()
	s := newInstallSetup(t, stubUsers(nil), log, nil)
	if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	newRoot := filepath.Join(s.layout.EnginesDir(), "basalt", "0.10.0")
	writeBasaltCopyAt(t, newRoot)
	inst, m := managedInstall(newRoot, "0.10.0")
	rec, err := s.host.Register(ctx, engine.Basalt, newRoot, inst, m)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	oldRec, ok := s.src.installs.records.Get(enginemgr.RecordID(engine.Basalt, s.oldRoot))
	if !ok {
		t.Fatal("the old copy has no record")
	}
	oldRec.Health = engine.HealthBroken
	if _, err := s.src.installs.records.Note(engine.Basalt, s.oldRoot, oldRec.Installation()); err != nil {
		t.Fatalf("Note of the broken old copy: %v", err)
	}
	if _, def := s.host.Copies(engine.Basalt); def != rec.ID {
		t.Fatalf("the copy a start uses = %q, want the managed copy %q", def, rec.ID)
	}

	err = s.folders.removeCopy(ctx, engine.Basalt, rec.ID, func() []fleet.Use { return nil }, nil)
	var coded *enginemgr.Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeEngineCopyDefault {
		t.Fatalf("remove of the copy that a start uses: err = %v, want %s", err, apitypes.CodeEngineCopyDefault)
	}
	if _, err := os.Stat(newRoot); err != nil {
		t.Errorf("the refused copy's folder was touched: %v", err)
	}
}

// TestTheOnlyManagedCopyIsRemovedOnlyWhenItCannotRun checks the guard with the
// managed copy as the only copy and no default saved. A copy that cannot run
// is not used by a start, so it can be removed. A copy that can run is refused.
func TestTheOnlyManagedCopyIsRemovedOnlyWhenItCannotRun(t *testing.T) {
	for _, tt := range []struct {
		name   string
		health engine.Health
		want   string
	}{
		{name: "a broken managed copy is removed", health: engine.HealthBroken},
		{name: "a managed copy that can run is refused", health: engine.HealthOK, want: apitypes.CodeEngineCopyDefault},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			s := newInstallSetup(t, stubUsers(nil), testLogger(&syncBuffer{}), nil)
			if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
				t.Fatal(err)
			}
			newRoot := filepath.Join(s.layout.EnginesDir(), "basalt", "0.10.0")
			writeBasaltCopyAt(t, newRoot)
			inst, m := managedInstall(newRoot, "0.10.0")
			rec, err := s.host.Register(ctx, engine.Basalt, newRoot, inst, m)
			if err != nil {
				t.Fatalf("Register: %v", err)
			}
			// The adopted copy leaves engines.dirs, so the managed copy is the only one.
			if err := s.folders.removeCopy(ctx, engine.Basalt, enginemgr.RecordID(engine.Basalt, s.oldRoot), func() []fleet.Use { return nil }, nil); err != nil {
				t.Fatalf("remove of the adopted copy: %v", err)
			}
			cur, ok := s.src.installs.records.Get(rec.ID)
			if !ok {
				t.Fatal("the managed copy has no record")
			}
			cur.Health = tt.health
			if _, err := s.src.installs.records.Note(engine.Basalt, newRoot, cur.Installation()); err != nil {
				t.Fatalf("Note: %v", err)
			}

			err = s.folders.removeCopy(ctx, engine.Basalt, rec.ID, func() []fleet.Use { return nil }, nil)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("remove: %v", err)
				}
				if _, statErr := os.Stat(newRoot); !errors.Is(statErr, fs.ErrNotExist) {
					t.Errorf("the folder of the removed copy stays: %v", statErr)
				}
				return
			}
			var coded *enginemgr.Error
			if !errors.As(err, &coded) || coded.Code != tt.want {
				t.Fatalf("remove: err = %v, want %s", err, tt.want)
			}
			if _, statErr := os.Stat(newRoot); statErr != nil {
				t.Errorf("the refused copy's folder was touched: %v", statErr)
			}
		})
	}
}

// TestAnInstallReadsTheCopyThatAStartUses drives a real Installer with one
// registered copy of an old version and no saved default. The release channel
// serves a feed from the test; its install fails at the archive, which is
// enough for the answers that the test reads.
func TestAnInstallReadsTheCopyThatAStartUses(t *testing.T) {
	buf := &syncBuffer{}
	log := testLogger(buf)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	users := &lateUsers{}
	s := newInstallSetup(t, users, log, nil)
	if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	records, _ := s.host.Copies(engine.Basalt)
	if len(records) != 1 {
		t.Fatalf("copies = %d, want the one old copy", len(records))
	}
	oldVersion := records[0].Version

	const owner, repo = "example-owner", "example-engine"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/"+owner+"/"+repo+"/releases" {
			http.NotFound(w, r)
			return
		}
		feed := []map[string]any{
			{"tag_name": "v0.9.0", "published_at": "2026-02-02T00:00:00Z", "assets": []map[string]any{}},
			{"tag_name": "v" + oldVersion, "published_at": "2026-01-01T00:00:00Z", "assets": []map[string]any{}},
		}
		_ = json.NewEncoder(w).Encode(feed)
	}))
	t.Cleanup(srv.Close)
	space := func(string) (uint64, error) { return 1 << 40, nil }
	fopts := fetch.Options{HTTPClient: srv.Client(), CacheDir: filepath.Join(t.TempDir(), "releases"), FreeSpace: space}
	online := fetch.New(fopts)
	fopts.Offline = true
	cached := fetch.New(fopts)

	ended := make(chan apitypes.EngineInstall, 1)
	in, err := enginemgr.NewInstaller(enginemgr.InstallOptions{
		Layout:    s.layout,
		Channels:  []enginemgr.Channel{testReleaseChannel{feed: fetch.Feed{BaseURL: srv.URL, Owner: owner, Repo: repo}}},
		Host:      s.host,
		Fetch:     online,
		Cached:    cached,
		Runner:    refusingRunner{},
		Platform:  "windows-arm64",
		FreeSpace: space,
		FreePort:  func() (int, error) { return 1, nil },
		Environ:   func() []string { return nil },
		OnEnd:     func(j apitypes.EngineInstall) { ended <- j },
		Now:       time.Now,
		Logger:    log,
	})
	if err != nil {
		t.Fatalf("NewInstaller: %v", err)
	}
	t.Cleanup(func() { _ = in.Close(context.Background()) })

	out, err := in.Releases(ctx, "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	if out.DefaultVersion != oldVersion {
		t.Fatalf("default_version = %q, want the old copy's version %q", out.DefaultVersion, oldVersion)
	}
	var newer, installed bool
	for _, r := range out.Releases {
		switch r.Version {
		case "0.9.0":
			newer = r.Newer
		case oldVersion:
			installed = r.Installed && !r.Newer
		}
	}
	if !newer || !installed {
		t.Errorf("releases = %+v, want 0.9.0 newer and the old copy installed and not newer", out.Releases)
	}

	// An instance runs on the old copy while the install makes the new copy
	// the default.
	users.fake = []fleet.Use{{InstanceID: "i-test", Engine: engine.Basalt, Root: s.oldRoot}}
	job, err := in.Install(ctx, "basalt", apitypes.EngineInstallRequest{Version: "0.9.0", MakeDefault: true})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if job.PreviousDefaultVersion != oldVersion {
		t.Errorf("previous_default_version = %q, want %q", job.PreviousDefaultVersion, oldVersion)
	}
	select {
	case j := <-ended:
		if !j.RunningOnPrevious {
			t.Errorf("running_on_previous = false, want true while an instance runs on the old copy")
		}
	case <-ctx.Done():
		t.Fatal("the install did not end")
	}
}

// testReleaseChannel is the release channel of TestAnInstallReadsTheCopyThatAStartUses.
// It has no archive: the install fails at the first step that needs one.
type testReleaseChannel struct {
	feed fetch.Feed
}

var _ enginemgr.Channel = testReleaseChannel{}

func (c testReleaseChannel) Engine() engine.ID              { return engine.Basalt }
func (c testReleaseChannel) Feed(enginemgr.Repo) fetch.Feed { return c.feed }
func (c testReleaseChannel) SourceOf(enginemgr.Repo) string { return "upstream" }
func (c testReleaseChannel) Sources() []enginemgr.Source {
	return []enginemgr.Source{{ID: "upstream", Repository: "example/basalt"}}
}
func (c testReleaseChannel) ChecksumSource(enginemgr.Repo) string    { return "publisher_manifest" }
func (c testReleaseChannel) ChecksumAssets(enginemgr.Repo) []string  { return nil }
func (c testReleaseChannel) SignatureAssets(enginemgr.Repo) []string { return nil }
func (c testReleaseChannel) Libraries() []string                     { return nil }
func (c testReleaseChannel) LibrariesLicence(enginemgr.Repo, string) string {
	return ""
}
func (c testReleaseChannel) BinDir(root string) string  { return root }
func (c testReleaseChannel) NeedsEnvironment() bool     { return false }
func (c testReleaseChannel) CheckComplete(string) error { return nil }

func (c testReleaseChannel) ReleaseVersion(_ enginemgr.Repo, r fetch.Release) (string, bool, bool) {
	version := strings.TrimPrefix(r.Tag, "v")
	return version, r.Prerelease || strings.Contains(version, "-"), version != ""
}

func (c testReleaseChannel) PickArchive(_ enginemgr.Repo, r fetch.Release, platform string) (fetch.Asset, bool) {
	name := "basalt-v" + strings.TrimPrefix(r.Tag, "v") + "-" + platform + ".zip"
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return fetch.Asset{}, false
}

func (c testReleaseChannel) Resolve(context.Context, *fetch.Client, enginemgr.Repo, string, string) (enginemgr.Archive, error) {
	return enginemgr.Archive{}, errors.New("invented: the test channel has no archive")
}

func (c testReleaseChannel) CheckLayout(string, string, string) (string, error) {
	return "", errors.New("invented: the test channel has no copy")
}

func (c testReleaseChannel) DoctorCommand(string, int, []string) (enginemgr.Command, error) {
	return enginemgr.Command{}, errors.New("invented: the test channel runs no doctor")
}

func (c testReleaseChannel) Probe(context.Context, string) (engine.Installation, error) {
	return engine.Installation{}, errors.New("invented: the test channel probes no copy")
}

// refusingRunner is the runner of the test install. Nothing runs.
type refusingRunner struct{}

func (refusingRunner) Run(context.Context, enginemgr.Command) (enginemgr.RunResult, error) {
	return enginemgr.RunResult{}, errors.New("invented: the test runner runs nothing")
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

func TestAddManagedKeepsAChangeOfAnotherKey(t *testing.T) {
	s := newInstallSetup(t, stubUsers(nil), testLogger(&syncBuffer{}), nil)
	newRoot := filepath.Join(s.layout.EnginesDir(), "basalt", "0.10.0")
	writeBasaltCopyAt(t, newRoot)
	inst, m := managedInstall(newRoot, "0.10.0")
	release := holdConfigLock(t, s.layout.ConfigFile(), func(c *config.Config) { c.Updates.Check = false })
	result := make(chan error, 1)
	go func() {
		_, err := s.folders.addManaged(t.Context(), engine.Basalt, newRoot, inst, m)
		result <- err
	}()
	release()
	if err := <-result; err != nil {
		t.Fatalf("addManaged: %v", err)
	}
	cfg, err := config.Load(s.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{s.oldRoot, newRoot}; !slices.Equal(cfg.Engines.Dirs, want) {
		t.Errorf("engines.dirs = %q, want %q", cfg.Engines.Dirs, want)
	}
	if cfg.Updates.Check {
		t.Error("updates.check = true, want the false that the other change saved")
	}
}

func TestAddManagedKeepsAFolderThatIsThere(t *testing.T) {
	s := newInstallSetup(t, stubUsers(nil), testLogger(&syncBuffer{}), nil)
	body, err := os.ReadFile(s.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	hand := "# a comment that a hand edit put here\n" + string(body)
	writeFile(t, s.layout.ConfigFile(), []byte(hand))
	inst, m := managedInstall(s.oldRoot, "0.10.0")

	if _, err := s.folders.addManaged(t.Context(), engine.Basalt, s.oldRoot, inst, m); err != nil {
		t.Fatalf("addManaged: %v", err)
	}
	got, err := os.ReadFile(s.layout.ConfigFile())
	if err != nil || string(got) != hand {
		t.Errorf("the config file changed: %v; want it byte-identical", err)
	}
}

func TestRemoveCopyWritesAfterAContextEndsDuringTheDelete(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := newInstallSetup(t, stubUsers(nil), testLogger(&syncBuffer{}), nil)
	if _, err := newEngineList(s.src.engines, s.src.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(s.layout.EnginesDir(), "basalt", "0.10.0")
	writeBasaltCopyAt(t, first)
	inst, m := managedInstall(first, "0.10.0")
	rec, err := s.host.Register(ctx, engine.Basalt, first, inst, m)
	if err != nil {
		t.Fatal(err)
	}
	// The request ends right after the folder is deleted.
	deleteFolder := s.folders.deleteFolder
	s.folders.deleteFolder = func(enginesDir string, r enginemgr.Record) error {
		err := deleteFolder(enginesDir, r)
		cancel()
		return err
	}

	if err := s.copies.Remove(ctx, "basalt", rec.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	cfg, err := config.Load(s.layout.ConfigFile())
	if err != nil || strings.Join(cfg.Engines.Dirs, "|") != s.oldRoot {
		t.Errorf("engines.dirs = %q, %v; want the old copy only", cfg.Engines.Dirs, err)
	}
}

// occupiedFleet answers Occupied with a fixed count, as the fleet does.
type occupiedFleet struct{ n int }

func (f occupiedFleet) Occupied() int { return f.n }

// TestInstallHostBusyAsksTheFleet checks that Busy follows the count of the
// fleet, and that a host without a fleet reads as idle.
func TestInstallHostBusyAsksTheFleet(t *testing.T) {
	ctx := t.Context()
	s := newInstallSetup(t, stubUsers(nil), testLogger(&syncBuffer{}), nil)
	if s.host.Busy(ctx) {
		t.Error("a host without a fleet is busy, want idle")
	}
	for _, tc := range []struct {
		occupied int
		want     bool
	}{
		{0, false},
		{1, true},
		{3, true},
	} {
		s.host.fleet = occupiedFleet{n: tc.occupied}
		if got := s.host.Busy(ctx); got != tc.want {
			t.Errorf("Busy with %d occupied = %v, want %v", tc.occupied, got, tc.want)
		}
	}
}

// TestEngineInstallsHaveTheLlamaCppChannel checks that the installer of the
// daemon has a channel for llama.cpp on Windows on Arm, and refuses it
// elsewhere. Without one, the answer is engine_channel_not_found. The read uses
// the cache only and sends no request.
func TestEngineInstallsHaveTheLlamaCppChannel(t *testing.T) {
	buf := &syncBuffer{}
	log := testLogger(buf)
	s := newInstallSetup(t, stubUsers(nil), log, nil)
	w := &wiring{layout: s.layout, log: log, clock: realClock{}, installs: s.src.installs, procs: proc.New(log)}
	w.services.EngineFolders = s.folders
	w.services.EngineCopies = s.copies
	in, err := buildInstaller(w, nil)
	if err != nil {
		t.Fatalf("buildInstaller: %v", err)
	}
	out, err := in.Releases(t.Context(), "llamacpp", false)
	if enginemgr.Platform() != llamacpp.Platform {
		var refusal *enginemgr.Error
		if !errors.As(err, &refusal) || refusal.Code != apitypes.CodeEngineChannelNotFound {
			t.Fatalf("Releases(llamacpp) on %s: err = %v, want engine_channel_not_found", enginemgr.Platform(), err)
		}
		return
	}
	if err != nil {
		t.Fatalf("Releases(llamacpp): %v", err)
	}
	if out.Engine != "llamacpp" || out.Repository != "ggml-org/llama.cpp" {
		t.Errorf("answer = engine %q, repository %q", out.Engine, out.Repository)
	}
}

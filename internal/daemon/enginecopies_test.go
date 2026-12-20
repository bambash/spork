package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fleet"
)

// stubUsers names fixed copies in use.
type stubUsers []fleet.Use

func (s stubUsers) InUse() []fleet.Use { return s }

// The acceptance of the issue: with the fake engine, adopt, default and
// remove work, the state survives a restart, and Spork deletes no file of an
// adopted copy.
func TestEngineCopiesSurviveARestart(t *testing.T) {
	ctx := t.Context()
	layout := config.Layout{Home: t.TempDir()}
	if err := os.MkdirAll(layout.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	recordsFile := filepath.Join(layout.StateDir(), enginemgr.FileName)
	adapter := fake.New(fake.AdapterOptions{Executable: filepath.Join(t.TempDir(), "spork")})
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if err := fake.WriteInstall(dir, fake.Marker{Version: "1.0.0"}); err != nil {
			t.Fatal(err)
		}
	}
	log := testLogger(&syncBuffer{})
	start := func(dirs []string) (*foundInstalls, *engineCopyService) {
		installs := newFoundInstallsWith([]engine.Engine{adapter}, dirs, noEnv, log, recordsFile)
		folders := newEngineFolderSettings(layout, installs, log)
		return installs, newEngineCopyService(installs, folders, stubUsers(nil))
	}
	savedDirs := func() []string {
		t.Helper()
		cfg, err := config.Load(layout.ConfigFile())
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Engines.Dirs
	}
	firstID, secondID := enginemgr.RecordID(engine.Fake, first), enginemgr.RecordID(engine.Fake, second)

	_, copies := start(nil)
	if _, err := copies.folders.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{first, second}}); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if err := copies.SetDefault(ctx, "fake", secondID); err != nil {
		t.Fatalf("SetDefault: %v", err)
	}

	// A restart reads the config file and the record file again.
	installs, copies := start(savedDirs())
	got, err := newEngineList([]engine.Engine{adapter}, installs).Engines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copiesOf := got.Engines[0].Installations
	if len(copiesOf) != 2 || copiesOf[0].ID != firstID || copiesOf[1].ID != secondID ||
		copiesOf[0].Default || !copiesOf[1].Default || copiesOf[1].Version != "1.0.0" || !copiesOf[1].Adopted {
		t.Fatalf("copies after a restart = %+v", copiesOf)
	}
	inst, _, err := installs.Installation(ctx, engine.Fake)
	if err != nil || inst.Root != second {
		t.Errorf("the start took %q, %v; want the default copy in %q", inst.Root, err, second)
	}

	// The removal of the first copy takes its folder out of the config and
	// leaves its files on the disk.
	if err := copies.Remove(ctx, "fake", firstID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if dirs := savedDirs(); !slices.Equal(dirs, []string{second}) {
		t.Errorf("saved dirs = %q, want %q", dirs, []string{second})
	}
	if _, err := os.Stat(filepath.Join(first, fake.MarkerName)); err != nil {
		t.Errorf("a file of the removed copy is gone: %v", err)
	}

	// After another restart the record holds the second copy, still the default.
	installs, _ = start(savedDirs())
	got, err = newEngineList([]engine.Engine{adapter}, installs).Engines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c := got.Engines[0].Installations; len(c) != 1 || c[0].ID != secondID || !c[0].Default {
		t.Errorf("copies after the second restart = %+v", c)
	}
}

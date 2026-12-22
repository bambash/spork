package daemon

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/store"
)

// unreadInstalls returns the installs of a fake engine whose record file holds
// two copies, with the second one as the default. The file then becomes a folder,
// which a read fails at once. The clock is the test's. The returned bytes are the
// content of the file before the change, and the first copy is the one a search
// finds first.
func unreadInstalls(t *testing.T) (installs *foundInstalls, recordsFile string, saved []byte, now *time.Time, first, def string) {
	t.Helper()
	ctx := t.Context()
	recordsFile = filepath.Join(t.TempDir(), "state", enginemgr.FileName)
	if err := os.MkdirAll(filepath.Dir(recordsFile), 0o700); err != nil {
		t.Fatal(err)
	}
	adapter := fake.New(fake.AdapterOptions{Executable: filepath.Join(t.TempDir(), "spork")})
	first, def = t.TempDir(), t.TempDir()
	for _, dir := range []string{first, def} {
		if err := fake.WriteInstall(dir, fake.Marker{Version: "1.0.0"}); err != nil {
			t.Fatal(err)
		}
	}
	log := testLogger(&syncBuffer{})
	dirs := []string{first, def}

	seed := newFoundInstallsWith([]engine.Engine{adapter}, dirs, noEnv, log, recordsFile)
	for _, dir := range dirs {
		inst, err := adapter.Probe(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := seed.records.Note(engine.Fake, dir, inst); err != nil {
			t.Fatal(err)
		}
	}
	if err := seed.records.SetDefault(engine.Fake, enginemgr.RecordID(engine.Fake, def)); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(recordsFile)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(recordsFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(recordsFile, 0o700); err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	installs = newFoundInstallsWith([]engine.Engine{adapter}, dirs, noEnv, log, recordsFile)
	// The records keep the clock of the test, so a retry needs no real wait.
	installs.records = enginemgr.Open(recordsFile, func(id engine.ID) bool { return id == engine.Fake },
		func() time.Time { return clock }, log)
	return installs, recordsFile, saved, &clock, first, def
}

// TestTheSavedDefaultCountsAgainWhenTheRecordsCanBeRead: a search while the records
// are unknown does not know the default, and its copy is not kept. When the records
// can be read, the next start takes the saved default.
func TestTheSavedDefaultCountsAgainWhenTheRecordsCanBeRead(t *testing.T) {
	ctx := t.Context()
	installs, recordsFile, saved, now, first, def := unreadInstalls(t)

	inst, _, err := installs.Installation(ctx, engine.Fake)
	if err != nil {
		t.Fatalf("Installation while the records are unknown: %v", err)
	}
	if inst.Root != first {
		t.Fatalf("Installation while the records are unknown = %q, want the first runnable folder %q", inst.Root, first)
	}

	if err := os.Remove(recordsFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recordsFile, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Second)

	inst, _, err = installs.Installation(ctx, engine.Fake)
	if err != nil {
		t.Fatalf("Installation after the records can be read: %v", err)
	}
	if inst.Root != def {
		t.Errorf("Installation after the records can be read = %q, want the saved default %q", inst.Root, def)
	}
}

// probeHook is an engine whose first probe runs once before it probes. The test
// uses it to make the record file readable during a search.
type probeHook struct {
	engine.Engine
	once func()
}

func (h *probeHook) Probe(ctx context.Context, dir string) (engine.Installation, error) {
	if fn := h.once; fn != nil {
		h.once = nil
		fn()
	}
	return h.Engine.Probe(ctx, dir)
}

// TestACopyFoundBeforeTheRecordsWereReadIsNotKept: the records are unknown when a
// search starts, and they become readable during it. The copy that the search
// found has no saved default, so it is not kept: the next call takes the default.
func TestACopyFoundBeforeTheRecordsWereReadIsNotKept(t *testing.T) {
	ctx := t.Context()
	installs, recordsFile, saved, now, _, def := unreadInstalls(t)
	installs.engines = []engine.Engine{&probeHook{Engine: installs.engines[0], once: func() {
		*now = now.Add(2 * time.Second)
		if err := os.Remove(recordsFile); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(recordsFile, saved, 0o600); err != nil {
			t.Error(err)
		}
	}}}

	if _, _, err := installs.Installation(ctx, engine.Fake); err != nil {
		t.Fatalf("Installation while the records become readable: %v", err)
	}
	inst, _, err := installs.Installation(ctx, engine.Fake)
	if err != nil {
		t.Fatalf("second Installation: %v", err)
	}
	if inst.Root != def {
		t.Errorf("second Installation = %q, want the saved default %q", inst.Root, def)
	}
}

// TestAnAddedCopyIsRefusedWhileTheRecordsAreUnknown: a managed copy is not added
// to engines.dirs while the records are unknown. The config file and the folder
// stay as they are.
func TestAnAddedCopyIsRefusedWhileTheRecordsAreUnknown(t *testing.T) {
	ctx := t.Context()
	installs, _, _, _, _, _ := unreadInstalls(t)
	layout := config.Layout{Home: t.TempDir()}
	folders := newEngineFolderSettings(layout, installs, testLogger(&syncBuffer{}))
	adapter := fake.New(fake.AdapterOptions{Executable: filepath.Join(t.TempDir(), "spork")})
	dir := t.TempDir()
	if err := fake.WriteInstall(dir, fake.Marker{Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	inst, err := adapter.Probe(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}

	before, errBefore := os.ReadFile(layout.ConfigFile())
	var unread *store.NotReadError
	if _, err := folders.addManaged(ctx, engine.Fake, dir, inst, enginemgr.Managed{Channel: "upstream"}); !errors.As(err, &unread) {
		t.Fatalf("addManaged while the records are unknown = %v, want a *store.NotReadError", err)
	}
	after, errAfter := os.ReadFile(layout.ConfigFile())
	if !bytes.Equal(after, before) || errors.Is(errAfter, fs.ErrNotExist) != errors.Is(errBefore, fs.ErrNotExist) {
		t.Error("the config file changed while the records were unknown")
	}
	if _, err := os.Stat(filepath.Join(dir, fake.MarkerName)); err != nil {
		t.Errorf("the folder of the copy was touched: %v", err)
	}
}

// TestCopyChangesAreRefusedWhileTheRecordsAreUnknown: a change of a copy answers
// the error of the record file, not that the copy is unknown, because the copy
// may be in the file.
func TestCopyChangesAreRefusedWhileTheRecordsAreUnknown(t *testing.T) {
	ctx := t.Context()
	installs, _, _, _, _, _ := unreadInstalls(t)

	var unread *store.NotReadError
	if err := installs.setDefault(engine.Fake, "c-not-probed-yet"); !errors.As(err, &unread) {
		t.Errorf("setDefault while the records are unknown = %v, want a *store.NotReadError", err)
	}
	if _, _, err := installs.check(ctx, engine.Fake, "c-not-probed-yet"); !errors.As(err, &unread) {
		t.Errorf("check while the records are unknown = %v, want a *store.NotReadError", err)
	}
}

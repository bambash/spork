package daemon

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fleet"
)

// newTestEngineFolderSettings returns engine folder settings on a temporary
// home, over an install source with no folder that knows the engines.
func newTestEngineFolderSettings(t *testing.T, engines ...engine.Engine) (*engineFolderSettings, config.Layout) {
	t.Helper()
	layout := config.Layout{Home: t.TempDir()}
	installs := newFoundInstalls(engines, nil, noEnv, testLogger(&syncBuffer{}))
	return newEngineFolderSettings(layout, installs, testLogger(&syncBuffer{})), layout
}

func TestEngineFolderSettingsSaveAndUseTheNewFolders(t *testing.T) {
	ctx := t.Context()
	first, second := t.TempDir(), t.TempDir()
	// The first folder holds a copy that cannot run, so the card shows the second.
	broken := okCopy(first)
	broken.Health = engine.HealthBroken
	broken.Problems = []engine.Problem{{Code: "python_env_missing", Message: "The Python environment is missing."}}
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{first: broken, second: okCopy(second)})
	s, layout := newTestEngineFolderSettings(t, e)
	list := newEngineList([]engine.Engine{e}, s.installs)

	got, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{" " + first + " ", second}})
	if err != nil {
		t.Fatalf("ApplyEngineFolders: %v", err)
	}
	want := apitypes.EngineFolders{Dirs: []string{first, second}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("answer = %+v, want %+v", got, want)
	}
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil || !slices.Equal(cfg.Engines.Dirs, want.Dirs) {
		t.Errorf("saved dirs = %q, %v; want %q", cfg.Engines.Dirs, err, want.Dirs)
	}
	if read, err := s.EngineFolders(ctx); err != nil || !reflect.DeepEqual(read, want) {
		t.Errorf("EngineFolders = %+v, %v; want %+v", read, err, want)
	}
	engines, err := list.Engines(ctx)
	if err != nil || engines.Engines[0].State != apitypes.EngineStateWorking || engines.Engines[0].Folder != second {
		t.Fatalf("Engines = %+v, %v; want the copy in the new folder", engines, err)
	}

	// A removal takes effect at the next list, without a restart.
	if _, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{first}}); err != nil {
		t.Fatalf("ApplyEngineFolders without the second folder: %v", err)
	}
	engines, err = list.Engines(ctx)
	if err != nil || engines.Engines[0].Folder != first || len(engines.Engines[0].Installations) != 1 {
		t.Errorf("Engines = %+v, %v; want only the copy in the first folder", engines, err)
	}
	if _, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{}); err != nil {
		t.Fatalf("ApplyEngineFolders with no folder: %v", err)
	}
	if read, err := s.EngineFolders(ctx); err != nil || read.Dirs == nil || len(read.Dirs) != 0 {
		t.Errorf("EngineFolders = %+v, %v; want an empty list", read, err)
	}
}

func TestEngineFolderSettingsRefuseABadFolder(t *testing.T) {
	existing := t.TempDir()
	file := filepath.Join(t.TempDir(), "notes.txt")
	writeFile(t, file, []byte("text"))
	missing := filepath.Join(t.TempDir(), "gone")
	tests := []struct {
		name string
		dirs []string
		code string
	}{
		{"a folder that is not a full path", []string{"engines"}, config.CodePathNotAbsolute},
		{"an empty folder", []string{"  "}, config.CodePathNotAbsolute},
		{"a folder that does not exist", []string{missing}, apitypes.CodeFolderNotFound},
		{"a file", []string{file}, apitypes.CodeFolderNotFound},
		{"a folder given twice", []string{existing, existing + string(filepath.Separator)}, apitypes.CodeFolderRepeated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, layout := newTestEngineFolderSettings(t)
			_, err := s.ApplyEngineFolders(context.Background(), apitypes.EngineFoldersRequest{Dirs: tt.dirs})
			var p config.Problem
			if !errors.As(err, &p) || p.Code != tt.code || p.Key != "engines.dirs" {
				t.Fatalf("error = %v, want a problem %s of engines.dirs", err, tt.code)
			}
			if _, statErr := os.Stat(layout.ConfigFile()); !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("the config file was written: %v", statErr)
			}
			if len(s.installs.dirs) != 0 {
				t.Errorf("the install source looks in %q, want no folder", s.installs.dirs)
			}
		})
	}
}

func TestEngineFolderSettingsKeepASavedFolderThatIsGone(t *testing.T) {
	other := t.TempDir()
	s, layout := newTestEngineFolderSettings(t, listed(engine.Basalt, "Basalt", engine.FormatBasaltPack,
		map[string]engine.Installation{other: okCopy(other)}))
	ctx := t.Context()
	gone := filepath.Join(t.TempDir(), "gone")
	cfg := config.Default()
	cfg.Engines.Dirs = []string{gone}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{gone, other}}); err != nil {
		t.Fatalf("a folder that was saved before was checked again: %v", err)
	}
	if _, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{other}}); err != nil {
		t.Fatalf("the removal of a folder that is gone: %v", err)
	}
	if !slices.Equal(s.installs.dirs, []string{other}) {
		t.Errorf("the install source looks in %q, want %q", s.installs.dirs, []string{other})
	}
}

func TestEngineFolderSettingsRefuseAFolderWithoutAnEngine(t *testing.T) {
	ctx := t.Context()
	s, layout := newTestEngineFolderSettings(t, listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, nil))
	_, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{t.TempDir()}})
	var p config.Problem
	if !errors.As(err, &p) || p.Code != apitypes.CodeNotAnEngine || p.Key != "engines.dirs" ||
		!strings.Contains(p.Message, "Basalt: no copy here") {
		t.Fatalf("error = %v, want a not_an_engine problem of engines.dirs with the reason of Basalt", err)
	}
	if _, statErr := os.Stat(layout.ConfigFile()); !errors.Is(statErr, fs.ErrNotExist) {
		t.Errorf("the config file was written: %v", statErr)
	}
	if len(s.installs.dirs) != 0 || len(s.installs.records.Records()) != 0 {
		t.Errorf("dirs = %q, records = %+v; want nothing kept", s.installs.dirs, s.installs.records.Records())
	}
}

func TestEngineFolderSettingsRecordTheAdoptedCopy(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{dir: okCopy(dir)})
	s, _ := newTestEngineFolderSettings(t, e)
	if _, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{dir}}); err != nil {
		t.Fatalf("ApplyEngineFolders: %v", err)
	}
	r, ok := s.installs.records.Get(enginemgr.RecordID(engine.Basalt, dir))
	if !ok || !r.Adopted || r.Health != engine.HealthOK || r.Version != "0.8.0" || r.Added.IsZero() {
		t.Errorf("record = %+v, %v; want an adopted ok copy of version 0.8.0 with its added time", r, ok)
	}
	if want := []string{dir}; !slices.Equal(e.probes(), want) {
		t.Errorf("probed = %q, want %q", e.probes(), want)
	}
	if _, err := newEngineList([]engine.Engine{e}, s.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	if want := []string{dir}; !slices.Equal(e.probes(), want) {
		t.Errorf("a list after the adoption probed again: %q", e.probes())
	}
}

func TestRemoveCopyTakesTheFolderOutAndDeletesNothing(t *testing.T) {
	ctx := t.Context()
	keep, gone := t.TempDir(), t.TempDir()
	programFile := filepath.Join(gone, "engine-program")
	writeFile(t, programFile, []byte("example"))
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack,
		map[string]engine.Installation{keep: okCopy(keep), gone: okCopy(gone)})
	s, layout := newTestEngineFolderSettings(t, e)
	if _, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{keep, gone}}); err != nil {
		t.Fatal(err)
	}
	goneID := enginemgr.RecordID(engine.Basalt, gone)
	if err := s.installs.setDefault(engine.Basalt, goneID); err != nil {
		t.Fatal(err)
	}

	if err := s.removeCopy(ctx, engine.Basalt, goneID, func() []fleet.Use { return nil }, nil); err != nil {
		t.Fatalf("removeCopy: %v", err)
	}
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil || !slices.Equal(cfg.Engines.Dirs, []string{keep}) {
		t.Errorf("saved dirs = %q, %v; want %q", cfg.Engines.Dirs, err, []string{keep})
	}
	if !slices.Equal(s.installs.dirs, []string{keep}) {
		t.Errorf("install source dirs = %q, want %q", s.installs.dirs, []string{keep})
	}
	if _, ok := s.installs.records.Get(goneID); ok {
		t.Error("the record of the removed copy is kept")
	}
	if d := s.installs.records.Default(engine.Basalt); d != "" {
		t.Errorf("default = %q, want none", d)
	}
	if _, err := os.Stat(programFile); err != nil {
		t.Errorf("a file of the removed copy is gone: %v", err)
	}

	err = s.removeCopy(ctx, engine.Basalt, goneID, func() []fleet.Use { return nil }, nil)
	var coded *enginemgr.Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeEngineCopyNotFound {
		t.Errorf("a second removal = %v, want engine_copy_not_found", err)
	}
}

func TestRemoveCopyRefusesACopyInUse(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, layout := newTestEngineFolderSettings(t, listed(engine.Basalt, "Basalt", engine.FormatBasaltPack,
		map[string]engine.Installation{dir: okCopy(dir)}))
	if _, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{dir}}); err != nil {
		t.Fatal(err)
	}
	id := enginemgr.RecordID(engine.Basalt, dir)
	uses := []fleet.Use{{InstanceID: "i-abcd2345", Engine: engine.Basalt, Root: dir}}

	err := s.removeCopy(ctx, engine.Basalt, id, func() []fleet.Use { return uses }, nil)
	var coded *enginemgr.Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeEngineCopyInUse || !strings.Contains(coded.Message, "i-abcd2345") {
		t.Fatalf("removeCopy = %v, want engine_copy_in_use naming the instance", err)
	}
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil || !slices.Equal(cfg.Engines.Dirs, []string{dir}) {
		t.Errorf("saved dirs = %q, %v; want the folder kept", cfg.Engines.Dirs, err)
	}
	if _, ok := s.installs.records.Get(id); !ok {
		t.Error("the record of the copy in use is gone")
	}
}

func TestRemoveCopyRefusesAnInstanceOfAnotherEngineUnderTheFolder(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	basalt := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{dir: okCopy(dir)})
	llamaCopy := okCopy(dir)
	llamaCopy.Engine = engine.LlamaCpp
	llama := listed(engine.LlamaCpp, "llama.cpp", engine.FormatGGUF, map[string]engine.Installation{dir: llamaCopy})
	s, layout := newTestEngineFolderSettings(t, basalt, llama)
	cfg := config.Default()
	cfg.Engines.Dirs = []string{dir}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	s.installs.setDirs([]string{dir})
	// Only the Basalt copy is recorded: the list asks for Basalt alone.
	if _, err := newEngineList([]engine.Engine{basalt}, s.installs).Engines(ctx); err != nil {
		t.Fatal(err)
	}
	id := enginemgr.RecordID(engine.Basalt, dir)
	uses := []fleet.Use{{InstanceID: "i-abcd2345", Engine: engine.LlamaCpp, Root: filepath.Join(dir, "bin")}}

	err := s.removeCopy(ctx, engine.Basalt, id, func() []fleet.Use { return uses }, nil)
	var coded *enginemgr.Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeEngineCopyInUse {
		t.Fatalf("removeCopy = %v, want engine_copy_in_use for an instance of another engine under the folder", err)
	}
	saved, err := config.Load(layout.ConfigFile())
	if err != nil || !slices.Equal(saved.Engines.Dirs, []string{dir}) {
		t.Errorf("saved dirs = %q, %v; want the folder kept", saved.Engines.Dirs, err)
	}
}

func TestUnderFolder(t *testing.T) {
	tests := []struct {
		name string
		dir  string
		path string
		want bool
	}{
		{"the folder itself", "/a/engines", "/a/engines", true},
		{"a folder under it", "/a/engines", "/a/engines/copy/bin", true},
		{"a sibling with the same letters", "/a/engines", "/a/engines2", false},
		{"a parent", "/a/engines", "/a", false},
		{"a path that goes up out of the folder", "/a/engines", "/a/engines/../other", false},
		{"two dots", "/a/engines", "..", false},
		{"an empty path", "/a/engines", "", false},
		{"an empty folder", "", "/a/engines", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := underFolder(tt.dir, tt.path); got != tt.want {
				t.Errorf("underFolder(%q, %q) = %v, want %v", tt.dir, tt.path, got, tt.want)
			}
		})
	}
}

func TestEngineFolderSettingsKeepASavedPathThatIsNotAFolder(t *testing.T) {
	s, layout := newTestEngineFolderSettings(t)
	saved := filepath.Join(t.TempDir(), "saved.txt")
	writeFile(t, saved, []byte("not a folder"))
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Engines.Dirs = []string{saved}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}

	got, err := s.ApplyEngineFolders(t.Context(), apitypes.EngineFoldersRequest{Dirs: []string{saved}})
	if err != nil {
		t.Fatalf("ApplyEngineFolders: %v", err)
	}
	if !slices.Equal(got.Dirs, []string{saved}) {
		t.Errorf("answer = %q, want the saved path", got.Dirs)
	}
	cfg, err = config.Load(layout.ConfigFile())
	if err != nil || !slices.Equal(cfg.Engines.Dirs, []string{saved}) {
		t.Errorf("saved dirs = %q, %v; want the saved path", cfg.Engines.Dirs, err)
	}
}

func TestEngineFolderSettingsKeepAChangeOfAnotherKey(t *testing.T) {
	s, layout := newTestEngineFolderSettings(t)
	dir := t.TempDir()
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Engines.Dirs = []string{dir}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	// ready closes once ApplyEngineFolders has read the file, so the other
	// change lands after that read.
	ready := make(chan struct{})
	s.beforeWrite = func() { close(ready) }
	release := holdConfigLock(t, layout.ConfigFile(), func(c *config.Config) { c.Updates.Check = false })
	result := make(chan error, 1)
	go func() {
		_, err := s.ApplyEngineFolders(t.Context(), apitypes.EngineFoldersRequest{Dirs: []string{dir}})
		result <- err
	}()
	<-ready
	release()
	if err := <-result; err != nil {
		t.Fatalf("ApplyEngineFolders: %v", err)
	}
	cfg, err = config.Load(layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Engines.Dirs, []string{dir}) {
		t.Errorf("engines.dirs = %q, want %q", cfg.Engines.Dirs, []string{dir})
	}
	if cfg.Updates.Check {
		t.Error("updates.check = true, want the false that the other change saved")
	}
}

func TestRemoveCopyKeepsAChangeOfAnotherKey(t *testing.T) {
	ctx := t.Context()
	keep, gone := t.TempDir(), t.TempDir()
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack,
		map[string]engine.Installation{keep: okCopy(keep), gone: okCopy(gone)})
	s, layout := newTestEngineFolderSettings(t, e)
	if _, err := s.ApplyEngineFolders(ctx, apitypes.EngineFoldersRequest{Dirs: []string{keep, gone}}); err != nil {
		t.Fatal(err)
	}
	goneID := enginemgr.RecordID(engine.Basalt, gone)
	release := holdConfigLock(t, layout.ConfigFile(), func(c *config.Config) { c.Updates.Check = false })
	result := make(chan error, 1)
	go func() {
		result <- s.removeCopy(ctx, engine.Basalt, goneID, func() []fleet.Use { return nil }, nil)
	}()
	release()
	if err := <-result; err != nil {
		t.Fatalf("removeCopy: %v", err)
	}
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil || !slices.Equal(cfg.Engines.Dirs, []string{keep}) {
		t.Errorf("saved dirs = %q, %v; want %q", cfg.Engines.Dirs, err, []string{keep})
	}
	if cfg.Updates.Check {
		t.Error("updates.check = true, want the false that the other change saved")
	}
}

package daemon

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"spork/internal/api/apitypes"
	"spork/internal/config"
	"spork/internal/engine"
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
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{second: okCopy(second)})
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
	if err != nil || engines.Engines[0].State != apitypes.EngineStateNotFound {
		t.Errorf("Engines = %+v, %v; want no copy", engines, err)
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
	s, layout := newTestEngineFolderSettings(t)
	ctx := t.Context()
	gone := filepath.Join(t.TempDir(), "gone")
	cfg := config.Default()
	cfg.Engines.Dirs = []string{gone}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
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

package daemon

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// newTestFolderSettings returns folder settings on a temporary home, over a
// library with no folder.
func newTestFolderSettings(t *testing.T) (*folderSettings, config.Layout) {
	t.Helper()
	layout := config.Layout{Home: t.TempDir()}
	lib := newModelLibrary(nil, testLogger(&syncBuffer{}))
	return newFolderSettings(layout, lib, testLogger(&syncBuffer{})), layout
}

func TestFolderSettingsSaveAndScanTheNewFolders(t *testing.T) {
	s, layout := newTestFolderSettings(t)
	ctx := t.Context()
	main, more := t.TempDir(), t.TempDir()
	writeTestPack(t, filepath.Join(main, "tern-9b.basalt"), nil)
	writeTestPack(t, filepath.Join(more, "plover-3b.basalt"), nil)

	got, err := s.ApplyModelFolders(ctx, apitypes.ModelFoldersRequest{Dir: " " + main + " ", ExtraDirs: []string{more}})
	if err != nil {
		t.Fatalf("ApplyModelFolders: %v", err)
	}
	want := apitypes.ModelFolders{Dir: main, ExtraDirs: []string{more}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("answer = %+v, want %+v", got, want)
	}
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil || cfg.Models.Dir != main || !slices.Equal(cfg.Models.ExtraDirs, []string{more}) {
		t.Errorf("saved models = %+v, %v; want %+v", cfg.Models, err, want)
	}
	if read, err := s.ModelFolders(ctx); err != nil || !reflect.DeepEqual(read, want) {
		t.Errorf("ModelFolders = %+v, %v; want %+v", read, err, want)
	}
	models, err := s.library.List(ctx)
	if err != nil || len(models) != 2 {
		t.Fatalf("List = %+v, %v; want the models of both folders", models, err)
	}

	// A removal takes effect at the next list, without a restart.
	if _, err := s.ApplyModelFolders(ctx, apitypes.ModelFoldersRequest{Dir: main}); err != nil {
		t.Fatalf("ApplyModelFolders without the other folder: %v", err)
	}
	models, err = s.library.List(ctx)
	if err != nil || len(models) != 1 || models[0].Ref.Path != filepath.Join(main, "tern-9b.basalt") {
		t.Errorf("List = %+v, %v; want the model of the main folder only", models, err)
	}
	if read, err := s.ModelFolders(ctx); err != nil || read.ExtraDirs == nil || len(read.ExtraDirs) != 0 {
		t.Errorf("ModelFolders = %+v, %v; want an empty list of other folders", read, err)
	}
}

func TestFolderSettingsRefuseABadFolder(t *testing.T) {
	existing := t.TempDir()
	file := filepath.Join(t.TempDir(), "notes.txt")
	writeFile(t, file, []byte("text"))
	missing := filepath.Join(t.TempDir(), "gone")
	tests := []struct {
		name string
		req  apitypes.ModelFoldersRequest
		code string
		key  string
	}{
		{"a main folder that is not a full path", apitypes.ModelFoldersRequest{Dir: "models"}, config.CodePathNotAbsolute, "models.dir"},
		{"another folder that is not a full path", apitypes.ModelFoldersRequest{ExtraDirs: []string{"models"}}, config.CodePathNotAbsolute, "models.extra_dirs"},
		{"an empty folder", apitypes.ModelFoldersRequest{ExtraDirs: []string{"  "}}, config.CodePathNotAbsolute, "models.extra_dirs"},
		{"a folder that does not exist", apitypes.ModelFoldersRequest{ExtraDirs: []string{missing}}, apitypes.CodeFolderNotFound, "models.extra_dirs"},
		{"a file", apitypes.ModelFoldersRequest{Dir: file}, apitypes.CodeFolderNotFound, "models.dir"},
		{
			"a folder given twice",
			apitypes.ModelFoldersRequest{Dir: existing, ExtraDirs: []string{existing + string(filepath.Separator)}},
			apitypes.CodeFolderRepeated, "models.extra_dirs",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, layout := newTestFolderSettings(t)
			_, err := s.ApplyModelFolders(t.Context(), tt.req)
			var p config.Problem
			if !errors.As(err, &p) || p.Code != tt.code || p.Key != tt.key {
				t.Fatalf("error = %v, want a problem %s of %s", err, tt.code, tt.key)
			}
			if _, statErr := os.Stat(layout.ConfigFile()); !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("the config file was written: %v", statErr)
			}
			if len(s.library.dirs) != 0 {
				t.Errorf("the library scans %q, want no folder", s.library.dirs)
			}
		})
	}
}

func TestFolderSettingsKeepASavedFolderThatIsGone(t *testing.T) {
	s, layout := newTestFolderSettings(t)
	ctx := t.Context()
	gone := filepath.Join(t.TempDir(), "gone")
	cfg := config.Default()
	cfg.Models.ExtraDirs = []string{gone}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	more := t.TempDir()
	if _, err := s.ApplyModelFolders(ctx, apitypes.ModelFoldersRequest{ExtraDirs: []string{gone, more}}); err != nil {
		t.Fatalf("a folder that was saved before was checked again: %v", err)
	}
	if _, err := s.ApplyModelFolders(ctx, apitypes.ModelFoldersRequest{ExtraDirs: []string{more}}); err != nil {
		t.Fatalf("the removal of a folder that is gone: %v", err)
	}
	if !slices.Equal(s.library.dirs, []string{more}) {
		t.Errorf("the library scans %q, want %q", s.library.dirs, []string{more})
	}
}

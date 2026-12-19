package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"spork/internal/api/apitypes"
	"spork/internal/config"
	"spork/internal/engine"
	"spork/internal/fleet"
	"spork/internal/models"
)

// fakeModelUsers is the fleet as the delete sees it.
type fakeModelUsers struct {
	list []apitypes.Instance
	uses []fleet.Use
}

func (f *fakeModelUsers) List() []apitypes.Instance { return f.list }
func (f *fakeModelUsers) InUse() []fleet.Use        { return f.uses }

// deleteFixture is a delete service over a temporary home, a managed
// folder and an extra folder. No test touches a real models folder.
type deleteFixture struct {
	d          *modelDeleter
	lib        *modelLibrary
	users      *fakeModelUsers
	layout     config.Layout
	main, more string
}

func newDeleteFixture(t *testing.T, downloading func(context.Context) ([]string, error)) *deleteFixture {
	t.Helper()
	f := &deleteFixture{
		layout: config.Layout{Home: t.TempDir()}, main: t.TempDir(), more: t.TempDir(), users: &fakeModelUsers{},
	}
	f.setMainFolder(t, f.main)
	f.lib = newModelLibrary([]string{f.main, f.more}, testLogger(&syncBuffer{}))
	d, err := newModelDeleter(modelDeleteDeps{
		Layout: f.layout, Library: f.lib, Fleet: f.users, Downloading: downloading,
		Rand:   strings.NewReader(strings.Repeat("k", deleteKeyBytes)),
		Delete: models.DeleteOptions{Sleep: func(context.Context, time.Duration) error { return nil }},
		Logger: testLogger(&syncBuffer{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	f.d = d
	return f
}

// setMainFolder saves the config file with dir as models.dir and the extra
// folder as models.extra_dirs.
func (f *deleteFixture) setMainFolder(t *testing.T, dir string) {
	t.Helper()
	cfg := config.Default()
	cfg.Models = config.Models{Dir: dir, ExtraDirs: []string{f.more}}
	if err := config.Save(f.layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
}

// gguf writes a GGUF model at path and returns its model ID and its size.
func (f *deleteFixture) gguf(t *testing.T, path string) (string, int64) {
	t.Helper()
	size := writeGGUF(t, path, ggufModel("Tern 9B", "tern", 4096)...)
	return f.idOf(t, path), size
}

// idOf returns the ID of the model that the library lists at path.
func (f *deleteFixture) idOf(t *testing.T, path string) string {
	t.Helper()
	list, err := f.lib.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.Ref.Path == path {
			return e.Ref.ID
		}
	}
	t.Fatalf("the library lists no model at %s", path)
	return ""
}

func wantDeleteCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *models.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("error = %v, want the code %s", err, code)
	}
}

// fileExists reports whether something is at path. It does not follow a
// link.
func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestModelDeleteRemovesAModelOfTheManagedFolder(t *testing.T) {
	f := newDeleteFixture(t, nil)
	path := filepath.Join(f.main, "tern", "tern-9b.gguf")
	id, size := f.gguf(t, path)
	ctx := t.Context()

	pv, err := f.d.PreviewDelete(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Model != id || pv.Name != "Tern 9B" || pv.Root != f.main || pv.TotalBytes != size || pv.Token == "" {
		t.Errorf("preview = %+v, want the model, its name, the main folder, %d bytes and a token", pv, size)
	}
	if len(pv.Paths) != 1 || pv.Paths[0] != (apitypes.ModelDeletePath{Path: path, SizeBytes: size}) {
		t.Errorf("paths = %+v, want the one file", pv.Paths)
	}
	if !fileExists(path) {
		t.Fatal("the preview removed the file")
	}

	res, err := f.d.DeleteModel(ctx, id, pv.Token)
	if err != nil {
		t.Fatal(err)
	}
	if res.Model != id || res.FreedBytes != size || len(res.Deleted) != 1 {
		t.Errorf("result = %+v, want one path and %d bytes", res, size)
	}
	if fileExists(path) || fileExists(filepath.Join(f.main, "tern")) {
		t.Error("the file or its emptied folder is still there")
	}
	if !fileExists(f.main) {
		t.Error("the delete removed the managed folder")
	}
	if list, err := f.lib.List(ctx); err != nil || len(list) != 0 {
		t.Errorf("list after the delete = %+v, %v, want no model", list, err)
	}
}

func TestModelDeleteRemovesEveryFileOfASplitSet(t *testing.T) {
	f := newDeleteFixture(t, nil)
	first := filepath.Join(f.main, "plover", "plover-3b-00001-of-00002.gguf")
	second := filepath.Join(f.main, "plover", "plover-3b-00002-of-00002.gguf")
	writeGGUF(t, first, append(ggufModel("Plover 3B", "plover", 4096), ggufSplit(0, 2)...)...)
	writeGGUF(t, second, ggufSplit(1, 2)...)
	id := f.idOf(t, first)
	pv, err := f.d.PreviewDelete(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.Paths) != 2 || pv.Paths[0].Path != first || pv.Paths[1].Path != second {
		t.Errorf("paths = %+v, want both files of the set", pv.Paths)
	}
	if _, err := f.d.DeleteModel(t.Context(), id, pv.Token); err != nil {
		t.Fatal(err)
	}
	if fileExists(first) || fileExists(second) {
		t.Error("a file of the set is still there")
	}
}

func TestModelDeleteRemovesACheckpointFolder(t *testing.T) {
	f := newDeleteFixture(t, nil)
	dir := filepath.Join(f.main, "mapleworks", "heron-7b")
	writeCheckpoint(t, dir, 4096)
	id := f.idOf(t, dir)
	pv, err := f.d.PreviewDelete(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.Paths) != 3 || pv.Paths[0].Path != dir || !pv.Paths[0].Folder {
		t.Errorf("paths = %+v, want the folder, config.json and the weights", pv.Paths)
	}
	if _, err := f.d.DeleteModel(t.Context(), id, pv.Token); err != nil {
		t.Fatal(err)
	}
	if fileExists(dir) || fileExists(filepath.Join(f.main, "mapleworks")) || !fileExists(f.main) {
		t.Error("want the checkpoint and its emptied parent gone, and the managed folder kept")
	}
}

func TestModelDeleteRemovesAPack(t *testing.T) {
	f := newDeleteFixture(t, nil)
	path := filepath.Join(f.main, "tern-9b.basalt")
	writeTestPack(t, path, nil)
	id := f.idOf(t, path)
	pv, err := f.d.PreviewDelete(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.Paths) != 1 || pv.Paths[0].Path != path {
		t.Errorf("paths = %+v, want the pack file", pv.Paths)
	}
	if _, err := f.d.DeleteModel(t.Context(), id, pv.Token); err != nil {
		t.Fatal(err)
	}
	if fileExists(path) {
		t.Error("the pack is still there")
	}
}

func TestModelDeleteRefusesAModelOfAnExtraFolder(t *testing.T) {
	f := newDeleteFixture(t, nil)
	path := filepath.Join(f.more, "tern-9b.gguf")
	id, _ := f.gguf(t, path)
	_, err := f.d.PreviewDelete(t.Context(), id)
	wantDeleteCode(t, err, apitypes.CodeModelNotManaged)
	_, err = f.d.DeleteModel(t.Context(), id, "any-token")
	wantDeleteCode(t, err, apitypes.CodeModelNotManaged)
	if !fileExists(path) {
		t.Error("a refused delete removed the file")
	}
}

func TestModelDeleteReadsTheMainFolderAtEachCall(t *testing.T) {
	f := newDeleteFixture(t, nil)
	path := filepath.Join(f.main, "tern-9b.gguf")
	id, _ := f.gguf(t, path)
	f.setMainFolder(t, "")
	_, err := f.d.PreviewDelete(t.Context(), id)
	wantDeleteCode(t, err, apitypes.CodeModelNotManaged)
	if !fileExists(path) {
		t.Error("a refused delete removed the file")
	}
}

func TestModelDeleteRefusesAModelThatIsInUse(t *testing.T) {
	tests := []struct {
		name    string
		state   apitypes.InstanceState
		unended bool
		other   bool
		refused bool
	}{
		{"ready", apitypes.InstanceReady, false, false, true},
		{"loading", apitypes.InstanceLoading, false, false, true},
		{"stopping", apitypes.InstanceStopping, false, false, true},
		{"stopped, the end not confirmed", apitypes.InstanceStopped, true, false, true},
		{"stopped", apitypes.InstanceStopped, false, false, false},
		{"failed", apitypes.InstanceFailed, false, false, false},
		{"another model ready", apitypes.InstanceReady, false, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newDeleteFixture(t, nil)
			id, _ := f.gguf(t, filepath.Join(f.main, "tern-9b.gguf"))
			model := id
			if tt.other {
				model = "gguf-plover-3b-00000000"
			}
			f.users.list = []apitypes.Instance{{ID: "i-test0001", Model: model, State: tt.state}}
			if tt.unended {
				f.users.uses = []fleet.Use{{InstanceID: "i-test0001"}}
			}
			_, err := f.d.PreviewDelete(t.Context(), id)
			if tt.refused {
				wantDeleteCode(t, err, apitypes.CodeModelInUse)
			} else if err != nil {
				t.Errorf("preview: %v", err)
			}
		})
	}
}

func TestModelDeleteRefusesAModelThatWasLoadedAfterThePreview(t *testing.T) {
	f := newDeleteFixture(t, nil)
	path := filepath.Join(f.main, "tern-9b.gguf")
	id, _ := f.gguf(t, path)
	pv, err := f.d.PreviewDelete(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	f.users.list = []apitypes.Instance{{ID: "i-test0001", Model: id, State: apitypes.InstanceReady}}
	_, err = f.d.DeleteModel(t.Context(), id, pv.Token)
	wantDeleteCode(t, err, apitypes.CodeModelInUse)
	if !fileExists(path) {
		t.Error("a refused delete removed the file")
	}
}

func TestModelDeleteRefusesAModelThatIsDownloaded(t *testing.T) {
	var folders []string
	f := newDeleteFixture(t, func(context.Context) ([]string, error) { return folders, nil })
	path := filepath.Join(f.main, "mapleworks", "tern-9b.gguf")
	id, _ := f.gguf(t, path)
	folders = []string{filepath.Join(f.main, "mapleworks")}
	_, err := f.d.PreviewDelete(t.Context(), id)
	wantDeleteCode(t, err, apitypes.CodeModelDownloading)
	_, err = f.d.DeleteModel(t.Context(), id, "any-token")
	wantDeleteCode(t, err, apitypes.CodeModelDownloading)
	if !fileExists(path) {
		t.Error("a refused delete removed the file")
	}
	folders = []string{filepath.Join(f.main, "plover")}
	if _, err := f.d.PreviewDelete(t.Context(), id); err != nil {
		t.Errorf("a download into another folder: %v", err)
	}
}

func TestModelDeleteRefusesAnUnknownModel(t *testing.T) {
	f := newDeleteFixture(t, nil)
	_, err := f.d.PreviewDelete(t.Context(), "gguf-nothing-00000000")
	wantDeleteCode(t, err, apitypes.CodeModelNotFound)
	_, err = f.d.DeleteModel(t.Context(), "gguf-nothing-00000000", "any-token")
	wantDeleteCode(t, err, apitypes.CodeModelNotFound)
}

func TestModelDeleteRefusesAListThatChangedSinceThePreview(t *testing.T) {
	f := newDeleteFixture(t, nil)
	path := filepath.Join(f.main, "tern-9b.gguf")
	id, _ := f.gguf(t, path)
	ctx := t.Context()
	pv, err := f.d.PreviewDelete(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// The file changes in place: the path, and so the model ID, stay.
	writeGGUF(t, path, ggufModel("Tern 9B, the second build", "tern", 8192)...)
	_, err = f.d.DeleteModel(ctx, id, pv.Token)
	wantDeleteCode(t, err, apitypes.CodeModelDeleteStale)
	_, err = f.d.DeleteModel(ctx, id, "not-a-token")
	wantDeleteCode(t, err, apitypes.CodeModelDeleteStale)
	if !fileExists(path) {
		t.Fatal("a refused delete removed the file")
	}
	again, err := f.d.PreviewDelete(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.DeleteModel(ctx, id, again.Token); err != nil {
		t.Fatal(err)
	}
	if fileExists(path) {
		t.Error("the file is still there after a delete with the new token")
	}
}

func TestDownloadFoldersListsEveryDownloadThatHasNotEnded(t *testing.T) {
	tests := []struct {
		state apitypes.HubDownloadState
		want  bool
	}{
		{apitypes.HubDownloadQueued, true},
		{apitypes.HubDownloadRunning, true},
		{apitypes.HubDownloadPaused, true},
		{apitypes.HubDownloadFailed, true},
		{apitypes.HubDownloadDone, false},
		{apitypes.HubDownloadCancelled, false},
	}
	for _, tt := range tests {
		got := downloadFolders([]apitypes.HubDownload{{Folder: "/models/main/d-1", State: tt.state}})
		if (len(got) == 1) != tt.want {
			t.Errorf("state %s: folders = %q, want it listed: %v", tt.state, got, tt.want)
		}
	}
}

// flippingUsers answers "free" for the first busyFrom-1 calls of List, and
// "in use" from then on, as a model that gets loaded between two steps does.
type flippingUsers struct {
	calls, busyFrom int
	instance        apitypes.Instance
}

func (f *flippingUsers) List() []apitypes.Instance {
	f.calls++
	if f.calls >= f.busyFrom {
		return []apitypes.Instance{f.instance}
	}
	return nil
}

func (f *flippingUsers) InUse() []fleet.Use { return nil }

func TestModelDeleteRefusesAModelLoadedBeforeTheRemove(t *testing.T) {
	f := newDeleteFixture(t, nil)
	path := filepath.Join(f.main, "tern-9b.gguf")
	id, _ := f.gguf(t, path)
	pv, err := f.d.PreviewDelete(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	// The plan of the delete sees a free model (the first check). The check
	// right before the remove sees the loaded one (the second check).
	users := &flippingUsers{busyFrom: 2, instance: apitypes.Instance{ID: "i-test0001", Model: id, State: apitypes.InstanceReady}}
	f.d.deps.Fleet = users
	_, err = f.d.DeleteModel(t.Context(), id, pv.Token)
	wantDeleteCode(t, err, apitypes.CodeModelInUse)
	if !fileExists(path) {
		t.Error("a delete of a model loaded before the remove removed the file")
	}
}

// The library never lists a model inside a checkpoint folder: such a file is
// part of the checkpoint. So the holds-another check is tested with the
// entries that it would refuse, as a guard for a library that lists them.
func TestHoldsAnotherRefusesAModelInsideThePlannedFolder(t *testing.T) {
	f := newDeleteFixture(t, nil)
	dir := filepath.Join(f.main, "mapleworks", "heron-7b")
	writeCheckpoint(t, dir, 4096)
	inner := filepath.Join(dir, "tern-9b.gguf")
	writeGGUF(t, inner, ggufModel("Tern 9B", "tern", 4096)...)
	plan, err := models.PlanDelete(f.main, models.Unit{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	const id = "safetensors-heron-7b-00000000"
	other := fleet.ModelEntry{Title: "Tern 9B", Ref: engine.ModelRef{ID: "gguf-tern-9b-0a1b2c3d", Format: engine.FormatGGUF, Path: inner}}
	own := fleet.ModelEntry{Title: "Heron 7B", Ref: engine.ModelRef{ID: id, Format: engine.FormatSafetensors, Path: dir}}
	outside := fleet.ModelEntry{Title: "Plover 3B", Ref: engine.ModelRef{ID: "gguf-plover-3b-00000000", Format: engine.FormatGGUF,
		Path: filepath.Join(f.main, "plover-3b.gguf")}}

	err = f.d.holdsAnother(t.Context(), id, plan, []fleet.ModelEntry{own, outside})
	if err != nil {
		t.Errorf("a folder with no other model inside: %v", err)
	}
	err = f.d.holdsAnother(t.Context(), id, plan, []fleet.ModelEntry{own, other})
	wantDeleteCode(t, err, apitypes.CodeModelHoldsAnother)
	var e *models.Error
	if errors.As(err, &e) && !strings.Contains(e.Message, "Tern 9B") {
		t.Errorf("message = %q, want the name of the other model", e.Message)
	}
	if !fileExists(dir) || !fileExists(inner) {
		t.Error("the check removed the folder or the other model")
	}
}

func TestModelDeleteTokenBelongsToOneModel(t *testing.T) {
	f := newDeleteFixture(t, nil)
	tern, _ := f.gguf(t, filepath.Join(f.main, "tern-9b.gguf"))
	ploverPath := filepath.Join(f.main, "plover-3b.gguf")
	plover, _ := f.gguf(t, ploverPath)
	pv, err := f.d.PreviewDelete(t.Context(), tern)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.d.DeleteModel(t.Context(), plover, pv.Token)
	wantDeleteCode(t, err, apitypes.CodeModelDeleteStale)
	if !fileExists(ploverPath) {
		t.Error("a token of another model removed a file")
	}
}

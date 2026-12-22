package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models"
	"github.com/bambash/spork/internal/store"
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

// idOf returns the ID of the model that the library lists at path, a file of
// an unknown type included.
func (f *deleteFixture) idOf(t *testing.T, path string) string {
	t.Helper()
	list, err := f.lib.ListAll(t.Context())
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

// While the download list cannot be read, the preview and the delete answer
// its error, and no file of the model goes.
func TestDeleteIsRefusedWhileTheDownloadListIsUnread(t *testing.T) {
	unread := &store.NotReadError{File: filepath.Join("state", "downloads.json"), Err: errors.New("held")}
	f := newDeleteFixture(t, func(context.Context) ([]string, error) { return nil, unread })
	path := filepath.Join(f.main, "mapleworks", "tern-9b.gguf")
	id, _ := f.gguf(t, path)
	wantUnread := func(what string, err error) {
		t.Helper()
		var got *store.NotReadError
		if !errors.As(err, &got) || got.File != unread.File {
			t.Errorf("%s = %v, want the unread download list", what, err)
		}
	}
	_, err := f.d.PreviewDelete(t.Context(), id)
	wantUnread("the preview", err)
	_, err = f.d.DeleteModel(t.Context(), id, "any-token")
	wantUnread("the delete", err)
	if !fileExists(path) {
		t.Error("a refused delete removed the file")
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

	_, err = f.d.holdsAnother(t.Context(), id, plan, []fleet.ModelEntry{own, outside})
	if err != nil {
		t.Errorf("a folder with no other model inside: %v", err)
	}
	_, err = f.d.holdsAnother(t.Context(), id, plan, []fleet.ModelEntry{own, other})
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

const (
	testDownloadRepo   = "mapleworks/tern-9b-gguf"
	testDownloadChoice = "gguf:tern-9b-Q4_K_M.gguf"
)

// writeDownloadRecord writes the record of a finished download into dir, in
// the form that the download manager of package hub writes. Package hub
// owns the form; its own tests write the record with the manager's writer.
func writeDownloadRecord(t *testing.T, dir, kind, choice string, files ...string) {
	t.Helper()
	type file struct {
		Path      string `json:"path"`
		SizeBytes int64  `json:"size_bytes"`
		Check     string `json:"check"`
	}
	list := []file{}
	for _, f := range files {
		list = append(list, file{Path: f, SizeBytes: 1, Check: "size"})
	}
	b, err := json.Marshal(map[string]any{
		"job": "d-0a1b2c3d", "repo": testDownloadRepo, "revision": "main", "commit": strings.Repeat("0", 40),
		"choice": choice, "kind": kind, "complete": true, "files": list,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "spork-download.json"), b)
}

// downloadedModel writes a finished download of a GGUF model with a
// projector into the main folder, as the download manager leaves it, and
// returns the folder and the model ID.
func (f *deleteFixture) downloadedModel(t *testing.T) (dir, id string) {
	t.Helper()
	dir = filepath.Join(f.main, "mapleworks--tern-9b-gguf--Q4_K_M")
	model := filepath.Join(dir, "tern-9b-Q4_K_M.gguf")
	writeGGUF(t, model, ggufModel("Tern 9B", "tern", 4096)...)
	writeGGUF(t, filepath.Join(dir, "mmproj-tern-9b-F16.gguf"),
		ggufKV{"general.architecture", "clip"}, ggufKV{"general.type", "mmproj"})
	writeDownloadRecord(t, dir, "gguf", testDownloadChoice, "tern-9b-Q4_K_M.gguf", "mmproj-tern-9b-F16.gguf")
	return dir, f.idOf(t, model)
}

func TestModelDeleteRemovesTheWholeDownload(t *testing.T) {
	f := newDeleteFixture(t, nil)
	dir, id := f.downloadedModel(t)
	part := filepath.Join(dir, "mmproj-tern-9b-F16.gguf.part")
	writeFile(t, part, []byte("left over"))
	var forgot []string
	f.d.deps.ForgetDownload = func(_ context.Context, folder string) error {
		forgot = append(forgot, folder)
		return nil
	}
	ctx := t.Context()
	pv, err := f.d.PreviewDelete(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	want := apitypes.ModelDeleteDownload{Folder: dir, Repo: testDownloadRepo, Label: "Q4_K_M", Stays: []string{}}
	if pv.Download == nil || pv.Download.Folder != want.Folder || pv.Download.Repo != want.Repo ||
		pv.Download.Label != want.Label || len(pv.Download.Stays) != 0 || pv.Download.StaysCount != 0 {
		t.Fatalf("download = %+v, want %+v", pv.Download, want)
	}
	if len(pv.Paths) != 5 || pv.Paths[0].Path != dir || !pv.Paths[0].Folder || len(pv.OtherModels) != 0 {
		t.Errorf("paths = %+v, others = %+v, want the folder, the model, the projector, its part file and the record", pv.Paths, pv.OtherModels)
	}
	if _, err := f.d.DeleteModel(ctx, id, pv.Token); err != nil {
		t.Fatal(err)
	}
	if fileExists(dir) || !fileExists(f.main) {
		t.Error("want the download folder gone and the main folder kept")
	}
	if !slices.Equal(forgot, []string{dir}) {
		t.Errorf("forgotten folders = %q, want %q", forgot, dir)
	}
}

func TestModelDeleteLeavesAFileThatTheDownloadDoesNotOwn(t *testing.T) {
	f := newDeleteFixture(t, nil)
	dir, id := f.downloadedModel(t)
	notes := filepath.Join(dir, "notes.txt")
	writeFile(t, notes, []byte("mine"))
	called := false
	f.d.deps.ForgetDownload = func(context.Context, string) error {
		called = true
		return nil
	}
	pv, err := f.d.PreviewDelete(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Download == nil || !slices.Equal(pv.Download.Stays, []string{notes}) || pv.Download.StaysCount != 1 {
		t.Fatalf("download = %+v, want notes.txt listed as staying", pv.Download)
	}
	if _, err := f.d.DeleteModel(t.Context(), id, pv.Token); err != nil {
		t.Fatal(err)
	}
	if !fileExists(notes) || !fileExists(dir) {
		t.Error("the file that stays, or its folder, is gone")
	}
	if fileExists(filepath.Join(dir, "mmproj-tern-9b-F16.gguf")) || fileExists(filepath.Join(dir, "spork-download.json")) {
		t.Error("the projector or the record is still there")
	}
	if called {
		t.Error("a download whose folder stays left the download list")
	}
}

func TestModelDeleteWithAnEditedRecordDeletesNothingOutsideTheFolder(t *testing.T) {
	for _, bad := range []string{"../keep.txt", "sub/../../keep.txt", "/keep.txt"} {
		t.Run(bad, func(t *testing.T) {
			f := newDeleteFixture(t, nil)
			dir, id := f.downloadedModel(t)
			keep := filepath.Join(f.main, "keep.txt")
			writeFile(t, keep, []byte("keep"))
			writeDownloadRecord(t, dir, "gguf", testDownloadChoice, "tern-9b-Q4_K_M.gguf", "mmproj-tern-9b-F16.gguf", bad)
			pv, err := f.d.PreviewDelete(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if pv.Download != nil || len(pv.Paths) != 1 {
				t.Fatalf("download = %+v, paths = %+v, want the model file only", pv.Download, pv.Paths)
			}
			if _, err := f.d.DeleteModel(t.Context(), id, pv.Token); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{keep, filepath.Join(dir, "mmproj-tern-9b-F16.gguf"), filepath.Join(dir, "spork-download.json")} {
				if !fileExists(path) {
					t.Errorf("%s is gone", path)
				}
			}
		})
	}
}

func TestModelDeleteIgnoresARecordCopiedIntoAnotherFolder(t *testing.T) {
	f := newDeleteFixture(t, nil)
	dir := filepath.Join(f.main, "mapleworks--tern-9b-gguf--Q8_0")
	model := filepath.Join(dir, "tern-9b-Q4_K_M.gguf")
	writeGGUF(t, model, ggufModel("Tern 9B", "tern", 4096)...)
	writeDownloadRecord(t, dir, "gguf", testDownloadChoice, "tern-9b-Q4_K_M.gguf")
	pv, err := f.d.PreviewDelete(t.Context(), f.idOf(t, model))
	if err != nil {
		t.Fatal(err)
	}
	if pv.Download != nil || len(pv.Paths) != 1 || pv.Paths[0].Path != model {
		t.Errorf("download = %+v, paths = %+v, want the model file only", pv.Download, pv.Paths)
	}
}

func TestModelDeleteRemovesEveryModelOfADownload(t *testing.T) {
	f := newDeleteFixture(t, nil)
	dir := filepath.Join(f.main, "mapleworks--tern-9b-gguf--Q4_K_M")
	first := filepath.Join(dir, "tern-9b-Q4_K_M.gguf")
	second := filepath.Join(dir, "tern-9b-Q8_0.gguf")
	writeGGUF(t, first, ggufModel("Tern 9B", "tern", 4096)...)
	writeGGUF(t, second, ggufModel("Tern 9B", "tern", 4096)...)
	writeDownloadRecord(t, dir, "gguf", testDownloadChoice, "tern-9b-Q4_K_M.gguf", "tern-9b-Q8_0.gguf")
	id, other := f.idOf(t, first), f.idOf(t, second)

	pv, err := f.d.PreviewDelete(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.OtherModels) != 1 || pv.OtherModels[0].ID != other {
		t.Fatalf("other models = %+v, want %s", pv.OtherModels, other)
	}
	f.users.list = []apitypes.Instance{{ID: "i-test0001", Model: other, State: apitypes.InstanceReady}}
	_, err = f.d.PreviewDelete(t.Context(), id)
	wantDeleteCode(t, err, apitypes.CodeModelInUse)
	_, err = f.d.DeleteModel(t.Context(), id, pv.Token)
	wantDeleteCode(t, err, apitypes.CodeModelInUse)

	f.users.list = nil
	if _, err := f.d.DeleteModel(t.Context(), id, pv.Token); err != nil {
		t.Fatal(err)
	}
	if fileExists(first) || fileExists(second) || fileExists(dir) {
		t.Error("a model of the download, or its folder, is still there")
	}
}

func TestModelDeleteRefusesADownloadThatHasNotEnded(t *testing.T) {
	var folders []string
	f := newDeleteFixture(t, func(context.Context) ([]string, error) { return folders, nil })
	dir, id := f.downloadedModel(t)
	folders = []string{dir}
	_, err := f.d.PreviewDelete(t.Context(), id)
	wantDeleteCode(t, err, apitypes.CodeModelDownloading)
	_, err = f.d.DeleteModel(t.Context(), id, "any-token")
	wantDeleteCode(t, err, apitypes.CodeModelDownloading)
	if !fileExists(filepath.Join(dir, "spork-download.json")) {
		t.Error("a refused delete removed a file")
	}
}

func TestModelDeleteOfADownloadRefusesAFolderThatChangedSinceThePreview(t *testing.T) {
	f := newDeleteFixture(t, nil)
	dir, id := f.downloadedModel(t)
	pv, err := f.d.PreviewDelete(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "notes.txt"), []byte("new"))
	_, err = f.d.DeleteModel(t.Context(), id, pv.Token)
	wantDeleteCode(t, err, apitypes.CodeModelDeleteStale)
	if !fileExists(filepath.Join(dir, "tern-9b-Q4_K_M.gguf")) {
		t.Error("a refused delete removed the model")
	}
}

// A checkpoint folder with a record that counts is a download folder, but its
// record does not name a model inside the folder. The plan takes the whole
// folder, so the check must refuse another model inside it, as before.
func TestHoldsAnotherRefusesAModelInsideACheckpointOfARecord(t *testing.T) {
	f := newDeleteFixture(t, nil)
	dir := filepath.Join(f.main, "mapleworks--tern-9b-gguf--checkpoint")
	writeCheckpoint(t, dir, 4096)
	inner := filepath.Join(dir, "tern-9b.gguf")
	writeGGUF(t, inner, ggufModel("Tern 9B", "tern", 4096)...)
	writeDownloadRecord(t, dir, "checkpoint", "checkpoint", "config.json", "model.safetensors")
	unit := models.Unit{Dir: dir}
	if attachDownload(f.main, &unit) == nil {
		t.Fatal("the record of the checkpoint does not count")
	}
	plan, err := models.PlanDelete(f.main, unit)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Download != dir || plan.Owned {
		t.Fatalf("download = %q, owned = %v, want the folder and owned false", plan.Download, plan.Owned)
	}
	const id = "safetensors-tern-9b-00000000"
	own := fleet.ModelEntry{Title: "Tern 9B checkpoint", Ref: engine.ModelRef{ID: id, Format: engine.FormatSafetensors, Path: dir}}
	other := fleet.ModelEntry{Title: "Tern 9B", Ref: engine.ModelRef{ID: "gguf-tern-9b-0a1b2c3d", Format: engine.FormatGGUF, Path: inner}}
	_, err = f.d.holdsAnother(t.Context(), id, plan, []fleet.ModelEntry{own, other})
	wantDeleteCode(t, err, apitypes.CodeModelHoldsAnother)
	if !fileExists(dir) || !fileExists(inner) {
		t.Error("the check removed the folder or the other model")
	}
}

func TestHoldsAnotherRefusesAModelThatSharesAFile(t *testing.T) {
	f := newDeleteFixture(t, nil)
	first := filepath.Join(f.main, "tern", "tern-9b-00001-of-00002.gguf")
	shared := filepath.Join(f.main, "tern", "tern-9b-00002-of-00002.gguf")
	writeFile(t, first, []byte("first part"))
	writeFile(t, shared, []byte("second part"))
	plan, err := models.PlanDelete(f.main, models.Unit{Files: []string{first, shared}})
	if err != nil {
		t.Fatal(err)
	}
	const id = "gguf-tern-9b-0a1b2c3d"
	other := fleet.ModelEntry{Title: "Tern 9B Copy", Ref: engine.ModelRef{
		ID: "gguf-tern-9b-copy-1a2b3c4d", Format: engine.FormatGGUF,
		Path:  filepath.Join(f.main, "copy", "tern-9b-copy.gguf"),
		Extra: []engine.ModelFile{{Role: engine.RoleSplit, Path: shared}},
	}}
	_, err = f.d.holdsAnother(t.Context(), id, plan, []fleet.ModelEntry{other})
	wantDeleteCode(t, err, apitypes.CodeModelHoldsAnother)
	if !fileExists(first) || !fileExists(shared) {
		t.Error("the check removed a file")
	}
}

func TestModelDeleteRemovesAFileOfAnUnknownType(t *testing.T) {
	f := newDeleteFixture(t, nil)
	path := filepath.Join(f.main, "tern", "tern-stats.gguf")
	size := writeGGUF(t, path, ggufOther("seasoning")...)
	id := f.idOf(t, path)
	ctx := t.Context()

	pv, err := f.d.PreviewDelete(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.Paths) != 1 || pv.Paths[0] != (apitypes.ModelDeletePath{Path: path, SizeBytes: size}) || pv.Token == "" {
		t.Fatalf("preview = %+v, want the one file, its size and a token", pv)
	}
	if _, err := f.d.DeleteModel(ctx, id, pv.Token); err != nil {
		t.Fatal(err)
	}
	if fileExists(path) {
		t.Error("the delete left the file of the unknown type")
	}
}

func TestModelDeleteKeepsItsGuardsForAnUnknownType(t *testing.T) {
	var folders []string
	f := newDeleteFixture(t, func(context.Context) ([]string, error) { return folders, nil })

	extra := filepath.Join(f.more, "tern-stats.gguf")
	writeGGUF(t, extra, ggufOther("seasoning")...)
	_, err := f.d.PreviewDelete(t.Context(), f.idOf(t, extra))
	wantDeleteCode(t, err, apitypes.CodeModelNotManaged)

	path := filepath.Join(f.main, "tern-stats.gguf")
	writeGGUF(t, path, ggufOther("seasoning")...)
	id := f.idOf(t, path)
	if _, err := f.d.PreviewDelete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	_, err = f.d.DeleteModel(t.Context(), id, "any-token")
	wantDeleteCode(t, err, apitypes.CodeModelDeleteStale)
	if !fileExists(path) {
		t.Error("a delete with a wrong token removed the file")
	}

	folders = []string{filepath.Join(f.main, "tern")}
	moved := filepath.Join(f.main, "tern", "tern-stats.gguf")
	if err := os.MkdirAll(filepath.Join(f.main, "tern"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	_, err = f.d.PreviewDelete(t.Context(), f.idOf(t, moved))
	wantDeleteCode(t, err, apitypes.CodeModelDownloading)
}

func TestModelDeleteNamesAFileOfAnUnknownTypeInADownload(t *testing.T) {
	f := newDeleteFixture(t, nil)
	dir, id := f.downloadedModel(t)
	other := filepath.Join(dir, "tern-stats.gguf")
	writeGGUF(t, other, ggufOther("seasoning")...)
	writeDownloadRecord(t, dir, "gguf", testDownloadChoice, "tern-9b-Q4_K_M.gguf", "mmproj-tern-9b-F16.gguf", "tern-stats.gguf")

	pv, err := f.d.PreviewDelete(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.OtherModels) != 1 || pv.OtherModels[0].ID != f.idOf(t, other) {
		t.Errorf("other models = %+v, want the file of the unknown type", pv.OtherModels)
	}
}

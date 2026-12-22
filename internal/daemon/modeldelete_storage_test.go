package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/models"
	"github.com/bambash/spork/internal/winsys"
)

// storageFixture is the storage view over the folders of a delete fixture,
// with a clock and a disk that the test controls.
type storageFixture struct {
	*deleteFixture
	s    *modelStorage
	uses *models.UseLog
	now  time.Time
	// reads counts the reads of the space of a disk: one for each folder of
	// each measure.
	reads int
}

func newStorageFixture(t *testing.T, change func(*modelStorageDeps)) *storageFixture {
	t.Helper()
	f := &storageFixture{deleteFixture: newDeleteFixture(t, nil), now: time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)}
	clock := func() time.Time { return f.now }
	f.uses = models.OpenUseLog(filepath.Join(t.TempDir(), modelUseFile), clock, testLogger(&syncBuffer{}))
	deps := modelStorageDeps{
		Layout: f.layout, Library: f.lib, Fleet: f.users, Uses: f.uses, Now: clock,
		DiskSpace: func(string) (winsys.DiskSpace, error) {
			f.reads++
			return winsys.DiskSpace{FreeBytes: 40 << 30, TotalBytes: 100 << 30}, nil
		},
	}
	if change != nil {
		change(&deps)
	}
	f.s = newModelStorage(deps)
	return f
}

// download writes a finished download of one GGUF file of the invented repo
// into the main folder, and returns the folder and the model ID.
func (f *storageFixture) download(t *testing.T, quant string) (dir, id string) {
	t.Helper()
	file := "tern-9b-" + quant + ".gguf"
	dir = filepath.Join(f.main, "mapleworks--tern-9b-gguf--"+quant)
	writeGGUF(t, filepath.Join(dir, file), ggufModel("Tern 9B "+quant, "tern", 4096)...)
	writeDownloadRecord(t, dir, "gguf", "gguf:"+file, file)
	return dir, f.idOf(t, filepath.Join(dir, file))
}

func (f *storageFixture) storage(t *testing.T) apitypes.LibraryStorage {
	t.Helper()
	got, err := f.s.Storage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestModelStorageMeasuresEachFolder(t *testing.T) {
	f := newStorageFixture(t, nil)
	ternID, _ := f.gguf(t, filepath.Join(f.main, "tern-9b.gguf"))
	writeCheckpoint(t, filepath.Join(f.more, "heron-7b"), 4096)
	got := f.storage(t)

	if len(got.Folders) != 2 || got.Folders[0].Path != f.main || !got.Folders[0].Managed ||
		got.Folders[1].Path != f.more || got.Folders[1].Managed {
		t.Fatalf("folders = %+v, want the main folder, then the other folder", got.Folders)
	}
	main, more := got.Folders[0], got.Folders[1]
	if len(main.Models) != 1 || main.Models[0].ID != ternID || !main.Models[0].Deletable ||
		main.Models[0].SizeBytes <= 0 || main.Models[0].Partial || main.Models[0].Format != "gguf" {
		t.Errorf("main models = %+v, want the GGUF model, deletable and measured", main.Models)
	}
	if main.ModelBytes != main.Models[0].SizeBytes {
		t.Errorf("main folder = %d bytes, want the sum of its models %d", main.ModelBytes, main.Models[0].SizeBytes)
	}
	if len(more.Models) != 1 || more.Models[0].Deletable || more.Models[0].Format != "safetensors" || more.Models[0].SizeBytes <= 0 {
		t.Errorf("other models = %+v, want the checkpoint, measured and not deletable", more.Models)
	}
	if main.FreeBytes == nil || *main.FreeBytes != 40<<30 || main.TotalBytes == nil || *main.TotalBytes != 100<<30 {
		t.Errorf("disk of the main folder = %v of %v, want the space of the fake disk", main.FreeBytes, main.TotalBytes)
	}
	if got.Partial || got.Duplicates == nil || len(got.Duplicates) != 0 || !got.MeasuredAt.Equal(f.now) {
		t.Errorf("storage = %+v, want a whole measure at the time of the clock and no duplicates", got)
	}
}

func TestModelStorageSortsTheModelsOfAFolderBySize(t *testing.T) {
	f := newStorageFixture(t, nil)
	small, _ := f.gguf(t, filepath.Join(f.main, "tern-9b.gguf"))
	bigPath := filepath.Join(f.main, "plover-3b.gguf")
	writeGGUF(t, bigPath, append(ggufModel("Plover 3B", "plover", 4096),
		ggufKV{"general.description", strings.Repeat("x", 64<<10)})...)
	big := f.idOf(t, bigPath)
	got := f.storage(t).Folders[0].Models
	if len(got) != 2 || got[0].ID != big || got[1].ID != small {
		t.Errorf("models = %+v, want the larger model first", got)
	}
}

func TestModelStorageSaysThatASizeIsALowerBound(t *testing.T) {
	f := newStorageFixture(t, func(d *modelStorageDeps) { d.MaxFiles = 1 })
	writeCheckpoint(t, filepath.Join(f.main, "heron-7b"), 4096)
	got := f.storage(t)
	if !got.Partial || len(got.Folders[0].Models) != 1 || !got.Folders[0].Models[0].Partial {
		t.Errorf("storage = %+v, want the checkpoint marked as a lower bound", got)
	}
}

func TestModelStorageGroupsTheDownloadsOfOneRepo(t *testing.T) {
	f := newStorageFixture(t, nil)
	_, q4 := f.download(t, "Q4_K_M")
	_, q8 := f.download(t, "Q8_0")
	f.gguf(t, filepath.Join(f.main, "plover-3b.gguf"))
	got := f.storage(t)
	if len(got.Duplicates) != 1 {
		t.Fatalf("duplicates = %+v, want one group", got.Duplicates)
	}
	d := got.Duplicates[0]
	want := []string{q4, q8}
	slices.Sort(want)
	if d.Repo != testDownloadRepo || !slices.Equal(d.Models, want) || d.TotalBytes <= 0 {
		t.Errorf("group = %+v, want the two downloads of %s", d, testDownloadRepo)
	}
}

func TestModelStorageNamesNoLoneDownloadAsADuplicate(t *testing.T) {
	f := newStorageFixture(t, nil)
	f.download(t, "Q4_K_M")
	if got := f.storage(t).Duplicates; len(got) != 0 {
		t.Errorf("duplicates = %+v, want none for one download", got)
	}
}

func TestModelStorageKeepsItsMeasureForThirtySeconds(t *testing.T) {
	f := newStorageFixture(t, nil)
	f.gguf(t, filepath.Join(f.main, "tern-9b.gguf"))
	f.storage(t)
	f.storage(t)
	if f.reads != 2 {
		t.Fatalf("disk reads = %d after two calls, want one measure of two folders", f.reads)
	}
	f.now = f.now.Add(storageCacheTime)
	f.storage(t)
	if f.reads != 4 {
		t.Fatalf("disk reads = %d after 30 seconds, want a second measure", f.reads)
	}
	f.gguf(t, filepath.Join(f.main, "plover-3b.gguf"))
	if got := f.storage(t); f.reads != 6 || len(got.Folders[0].Models) != 2 {
		t.Errorf("disk reads = %d, models = %+v, want a new measure for a new model", f.reads, got.Folders[0].Models)
	}
}

func TestModelStorageGivesTheLastUse(t *testing.T) {
	f := newStorageFixture(t, nil)
	ternID, _ := f.gguf(t, filepath.Join(f.main, "tern-9b.gguf"))
	ploverID, _ := f.gguf(t, filepath.Join(f.main, "plover-3b.gguf"))
	unusedID, _ := f.gguf(t, filepath.Join(f.more, "wren-1b.gguf"))
	used := f.now.Add(-48 * time.Hour)
	if err := f.uses.Note(ternID, used, true); err != nil {
		t.Fatal(err)
	}
	ready, last := f.now.Add(-time.Hour), f.now.Add(-time.Minute)
	f.users.list = []apitypes.Instance{
		{ID: "i-ready", Model: ploverID, State: apitypes.InstanceReady, ReadyAt: &ready, LastUsedAt: &last},
		{ID: "i-loading", Model: unusedID, State: apitypes.InstanceLoading},
	}
	byID := map[string]*time.Time{}
	for _, folder := range f.storage(t).Folders {
		for _, m := range folder.Models {
			byID[m.ID] = m.LastUsedAt
		}
	}
	if byID[ternID] == nil || !byID[ternID].Equal(used) {
		t.Errorf("last use of the recorded model = %v, want %v", byID[ternID], used)
	}
	if byID[ploverID] == nil || !byID[ploverID].Equal(last) {
		t.Errorf("last use of the loaded model = %v, want its last request %v", byID[ploverID], last)
	}
	if byID[unusedID] != nil {
		t.Errorf("last use of a model that never was ready = %v, want none", byID[unusedID])
	}
}

func TestModelStorageNamesNoPathBehindALink(t *testing.T) {
	f := newStorageFixture(t, nil)
	f.gguf(t, filepath.Join(f.main, "tern-9b.gguf"))
	outside := t.TempDir()
	writeGGUF(t, filepath.Join(outside, "secret.gguf"), ggufModel("Secret 1B", "secret", 4096)...)
	if err := os.Symlink(filepath.Join(outside, "secret.gguf"), filepath.Join(f.main, "linked.gguf")); err != nil {
		t.Skipf("symbolic links are not available: %v", err)
	}
	got := f.storage(t)
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), outside) || strings.Contains(string(b), "linked.gguf") || len(got.Folders[0].Models) != 1 {
		t.Errorf("storage = %s, want only the plain model and no path behind the link", b)
	}
}

func TestModelUseShutdownNotesAReadyInstance(t *testing.T) {
	const id = "gguf-tern-9b-0a1b2c3d"
	at := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	ready := at.Add(-time.Hour)
	w := &wiring{
		layout: config.Layout{Home: t.TempDir()},
		log:    testLogger(&syncBuffer{}),
		clock:  &fakeClock{now: at},
		hub:    events.NewHub(),
	}
	if err := os.MkdirAll(w.layout.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	users := &fakeModelUsers{list: []apitypes.Instance{
		{ID: "i-1", Model: id, State: apitypes.InstanceReady, ReadyAt: &ready},
	}}
	startModelUse(w, users)
	if len(w.stops) != 1 {
		t.Fatalf("shutdown steps = %d, want the record of model use", len(w.stops))
	}
	if err := w.stops[0].stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := models.OpenUseLog(filepath.Join(w.layout.StateDir(), modelUseFile), nil, testLogger(&syncBuffer{})).Last()
	if !got[id].Equal(at) {
		t.Errorf("record = %v, want the ready model in use until the shutdown, %v", got, at)
	}
}

func TestWatchModelUseNotesReadyAndEnd(t *testing.T) {
	hub := events.NewHub()
	sub := hub.Subscribe([]string{apitypes.TopicFleetInstance}, 8)
	path := filepath.Join(t.TempDir(), modelUseFile)
	uses := models.OpenUseLog(path, nil, testLogger(&syncBuffer{}))
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchModelUse(sub, uses, testLogger(&syncBuffer{}))
	}()
	ready := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	stopped := ready.Add(time.Hour)
	hub.Publish(apitypes.TopicFleetInstance, apitypes.Instance{ID: "i-1", Model: "gguf-wren-1b-00000001", State: apitypes.InstanceLoading})
	hub.Publish(apitypes.TopicFleetInstance, apitypes.Instance{ID: "i-2", Model: "gguf-tern-9b-0a1b2c3d", State: apitypes.InstanceReady, ReadyAt: &ready})
	hub.Publish(apitypes.TopicFleetInstance, apitypes.Instance{ID: "i-3", Model: "gguf-plover-3b-1a2b3c4d", State: apitypes.InstanceStopped, ReadyAt: &ready, StoppedAt: &stopped})
	sub.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the watch did not end after the subscription closed")
	}
	got := models.OpenUseLog(path, nil, testLogger(&syncBuffer{})).Last()
	if len(got) != 2 || !got["gguf-tern-9b-0a1b2c3d"].Equal(ready) || !got["gguf-plover-3b-1a2b3c4d"].Equal(stopped) {
		t.Errorf("record = %v, want the ready model and the end of the stopped one", got)
	}
}

func TestModelStorageCountsAFileOfAnUnknownType(t *testing.T) {
	f := newStorageFixture(t, nil)
	path := filepath.Join(f.main, "tern-stats.gguf")
	writeGGUF(t, path, ggufOther("seasoning")...)
	id := f.idOf(t, path)
	got := f.storage(t).Folders[0]
	if len(got.Models) != 1 || got.Models[0].ID != id || !got.Models[0].Deletable || got.Models[0].SizeBytes <= 0 {
		t.Fatalf("main models = %+v, want the file of the unknown type, deletable and measured", got.Models)
	}
	if got.ModelBytes != got.Models[0].SizeBytes {
		t.Errorf("main folder = %d bytes, want the size of the file %d", got.ModelBytes, got.Models[0].SizeBytes)
	}
}

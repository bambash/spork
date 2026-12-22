package daemon

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fleet"
	hubclient "github.com/bambash/spork/internal/hub"
	"github.com/bambash/spork/internal/models"
	"github.com/bambash/spork/internal/winsys"
)

const (
	// storageCacheTime is how long one measure of the model folders answers
	// the storage route. A change of the folders or of the list of models
	// measures again at once.
	storageCacheTime = 30 * time.Second
	// modelUseFile is the record of the last use of each model, in the state
	// folder.
	modelUseFile = "model-use.json"
	// modelUseBuffer is the number of events of the fleet that the record
	// of use holds while it writes.
	modelUseBuffer = 64
)

// modelStorageDeps is what newModelStorage needs.
type modelStorageDeps struct {
	// Layout gives the config file, which names the model folders.
	Layout config.Layout
	// Library lists the models of the model folders.
	Library *modelLibrary
	// Fleet gives the instances, for the last use of a model that is loaded
	// now. *fleet.Manager satisfies it.
	Fleet modelUsers
	// Uses is the record of the last use of each model.
	Uses *models.UseLog
	// DiskSpace reads the space of the disk of a folder. Nil means
	// winsys.DiskFreeSpace.
	DiskSpace func(path string) (winsys.DiskSpace, error)
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// MaxFiles and MaxTime bound one measure. 0 means models.SizeMaxFiles
	// and models.SizeMaxTime. Tests lower them.
	MaxFiles int
	MaxTime  time.Duration
}

// modelStorage answers the storage route: the space of the models of each
// model folder, the space of its disk, the models that Spork downloaded
// from one repo more than once, and the last use of each model. It reads
// sizes only, follows no link, and names no path outside the folders of the
// config. It satisfies api.ModelStorage.
type modelStorage struct {
	deps modelStorageDeps
	// mu lets one measure run at a time and guards the cache.
	mu sync.Mutex
	// cached is the last measure, without the last use. key names the
	// folders and the models that it measured, and at is its time.
	cached apitypes.LibraryStorage
	key    string
	at     time.Time
}

var _ api.ModelStorage = (*modelStorage)(nil)

// repoGroup is the models of one repo that a measure found in download
// folders of the main folder.
type repoGroup struct {
	repo  string
	ids   []string
	dirs  map[string]bool
	bytes int64
}

// newModelStorage returns the storage view with the defaults of deps
// filled in.
func newModelStorage(deps modelStorageDeps) *modelStorage {
	if deps.DiskSpace == nil {
		deps.DiskSpace = winsys.DiskFreeSpace
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.MaxFiles <= 0 {
		deps.MaxFiles = models.SizeMaxFiles
	}
	if deps.MaxTime <= 0 {
		deps.MaxTime = models.SizeMaxTime
	}
	return &modelStorage{deps: deps}
}

// Storage measures the model folders, or gives the measure of the last
// storageCacheTime while the folders and the list of models are the same.
// It reads the folders from the config file at each call, never from a
// request. The last use is read at each call.
func (s *modelStorage) Storage(ctx context.Context) (apitypes.LibraryStorage, error) {
	cfg, err := config.Load(s.deps.Layout.ConfigFile())
	if err != nil {
		return apitypes.LibraryStorage{}, fmt.Errorf("read the config file: %w", err)
	}
	list, err := s.deps.Library.ListAll(ctx)
	if err != nil {
		return apitypes.LibraryStorage{}, fmt.Errorf("list the models: %w", err)
	}
	main := ""
	if filepath.IsAbs(cfg.Models.Dir) {
		main = filepath.Clean(cfg.Models.Dir)
	}
	folders := modelFolders(cfg.Models)
	key := storageKey(main, folders, list)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.deps.Now()
	if s.at.IsZero() || key != s.key || now.Before(s.at) || now.Sub(s.at) >= storageCacheTime {
		measured := s.measure(ctx, main, folders, list, now)
		if err := ctx.Err(); err != nil {
			return apitypes.LibraryStorage{}, fmt.Errorf("measure the model folders: %w", err)
		}
		s.cached, s.key, s.at = measured, key, now
	}
	return withLastUse(s.cached, s.lastUses()), nil
}

// measure measures the models of the folders under one budget of files and
// time, reads the space of each disk, and groups the downloads of one repo.
func (s *modelStorage) measure(ctx context.Context, main string, folders []string, list []fleet.ModelEntry, now time.Time) apitypes.LibraryStorage {
	meter := models.NewSizeMeter(s.deps.MaxFiles, s.deps.MaxTime, s.deps.Now)
	out := apitypes.LibraryStorage{
		Folders:    make([]apitypes.StorageFolder, 0, len(folders)),
		Duplicates: []apitypes.StorageDuplicate{},
		MeasuredAt: now.UTC(),
	}
	for _, dir := range folders {
		f := apitypes.StorageFolder{Path: dir, Managed: dir == main, Models: []apitypes.StorageModel{}}
		if space, err := s.deps.DiskSpace(dir); err == nil {
			free, total := clampSize(space.FreeBytes), clampSize(space.TotalBytes)
			f.FreeBytes, f.TotalBytes = &free, &total
		}
		out.Folders = append(out.Folders, f)
	}
	groups := map[string]*repoGroup{}
	records := map[string]string{}
	for _, e := range list {
		i := folderIndex(e.Ref.Path, folders)
		if i < 0 {
			continue
		}
		m := apitypes.StorageModel{
			ID: e.Ref.ID, Name: e.Title, Format: string(e.Ref.Format), Engine: string(e.Engine),
			Path: e.Ref.Path, Deletable: out.Folders[i].Managed,
		}
		m.SizeBytes, m.Partial = sizeOfModel(ctx, meter, e)
		out.Partial = out.Partial || m.Partial
		if m.Deletable {
			if dir, repo := downloadRepo(main, e, records); repo != "" {
				k := strings.ToLower(repo)
				g := groups[k]
				if g == nil {
					g = &repoGroup{repo: repo, dirs: map[string]bool{}}
					groups[k] = g
				}
				g.ids = append(g.ids, m.ID)
				g.dirs[dir] = true
				g.bytes += m.SizeBytes
			}
		}
		out.Folders[i].ModelBytes += m.SizeBytes
		out.Folders[i].Models = append(out.Folders[i].Models, m)
	}
	for i := range out.Folders {
		slices.SortFunc(out.Folders[i].Models, func(a, b apitypes.StorageModel) int {
			return cmp.Or(cmp.Compare(b.SizeBytes, a.SizeBytes),
				strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
		})
	}
	for _, g := range groups {
		if len(g.dirs) < 2 {
			continue
		}
		slices.Sort(g.ids)
		out.Duplicates = append(out.Duplicates, apitypes.StorageDuplicate{Repo: g.repo, Models: g.ids, TotalBytes: g.bytes})
	}
	slices.SortFunc(out.Duplicates, func(a, b apitypes.StorageDuplicate) int {
		return cmp.Or(cmp.Compare(b.TotalBytes, a.TotalBytes), strings.Compare(a.Repo, b.Repo))
	})
	return out
}

// sizeOfModel returns the space on disk of the files of a model, and
// whether it is a lower bound. A GGUF model counts its file and the files
// that the library ties to it, and a checkpoint counts its folder. A pack
// gives the size that the scan read from its header: reading its parts
// again would open the pack file.
func sizeOfModel(ctx context.Context, meter *models.SizeMeter, e fleet.ModelEntry) (int64, bool) {
	switch e.Ref.Format {
	case engine.FormatSafetensors:
		return meter.Folder(ctx, e.Ref.Path)
	case engine.FormatGGUF:
		paths := []string{e.Ref.Path}
		for _, f := range e.Ref.Extra {
			paths = append(paths, f.Path)
		}
		return meter.Files(ctx, paths)
	}
	return e.SizeBytes, false
}

// downloadRepo returns the folder of the download that holds a model of the
// main folder, and the repo that its record names, or "" when the folder
// has no record that counts; see hub.ReadFolderRecord. records keeps the
// repo of each folder, so one measure reads a record once.
func downloadRepo(main string, e fleet.ModelEntry, records map[string]string) (dir, repo string) {
	dir = e.Ref.Path
	if e.Ref.Format != engine.FormatSafetensors {
		dir = filepath.Dir(dir)
	}
	repo, ok := records[dir]
	if !ok {
		if rec, err := hubclient.ReadFolderRecord(main, dir); err == nil {
			repo = rec.Repo
		}
		records[dir] = repo
	}
	return dir, repo
}

// folderIndex returns the place in folders of the first folder that holds
// path, or -1. The main folder is first, so a model of a folder inside the
// main folder counts as a model of the main folder, as the delete counts
// it. filepath.Rel ignores case on Windows, as Windows does.
func folderIndex(path string, folders []string) int {
	if !filepath.IsAbs(path) {
		return -1
	}
	for i, dir := range folders {
		rel, err := filepath.Rel(dir, filepath.Clean(path))
		if err == nil && rel != "." && filepath.IsLocal(rel) {
			return i
		}
	}
	return -1
}

// storageKey names what a measure measured: the main folder, the folders,
// and the ID and the size of each model. A new download, a delete or a
// change of the folders gives another key.
func storageKey(main string, folders []string, list []fleet.ModelEntry) string {
	var b strings.Builder
	b.WriteString(main)
	b.WriteByte(0)
	for _, dir := range folders {
		b.WriteString(dir)
		b.WriteByte(0)
	}
	b.WriteByte(1)
	for _, e := range list {
		b.WriteString(e.Ref.ID)
		b.WriteByte(0)
		b.WriteString(strconv.FormatInt(e.SizeBytes, 10))
		b.WriteByte(0)
	}
	return b.String()
}

// lastUses returns the last use of each model: the record, and the
// instances of the fleet, which can be newer than the record.
func (s *modelStorage) lastUses() map[string]time.Time {
	uses := s.deps.Uses.Last()
	for _, in := range s.deps.Fleet.List() {
		if at, ok := lastUseOf(in); ok && at.After(uses[in.Model]) {
			uses[in.Model] = at
		}
	}
	return uses
}

// withLastUse returns a copy of a measure with the last use of each model.
// The cached measure is not changed.
func withLastUse(in apitypes.LibraryStorage, uses map[string]time.Time) apitypes.LibraryStorage {
	out := in
	out.Folders = make([]apitypes.StorageFolder, len(in.Folders))
	for i, f := range in.Folders {
		f.Models = slices.Clone(f.Models)
		for j := range f.Models {
			f.Models[j].LastUsedAt = nil
			if at, ok := uses[f.Models[j].ID]; ok {
				f.Models[j].LastUsedAt = &at
			}
		}
		out.Folders[i] = f
	}
	return out
}

// lastUseOf returns the last time that an instance served its model: the
// latest of when it became ready, its last request and its end. An
// instance that never was ready has no use.
func lastUseOf(in apitypes.Instance) (time.Time, bool) {
	if in.ReadyAt == nil {
		return time.Time{}, false
	}
	at := *in.ReadyAt
	for _, t := range []*time.Time{in.LastUsedAt, in.StoppedAt} {
		if t != nil && t.After(at) {
			at = *t
		}
	}
	return at.UTC(), true
}

// clampSize returns n as an int64, or math.MaxInt64 when it is larger.
func clampSize(n uint64) int64 {
	if n > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n)
}

// noteModelUse records the use of an instance that was ready once. flush
// writes the record at once.
func noteModelUse(uses *models.UseLog, in apitypes.Instance, flush bool, log *slog.Logger) {
	at, ok := lastUseOf(in)
	if !ok {
		return
	}
	noteModelUseAt(uses, in.Model, at, flush, log)
}

// noteModelUseAt records a use of the model at the time at. A failed write is
// logged, not returned.
func noteModelUseAt(uses *models.UseLog, id string, at time.Time, flush bool, log *slog.Logger) {
	if err := uses.Note(id, at, flush); err != nil {
		log.Warn("the record of model use could not be written", "error", err)
	}
}

// watchModelUse records the last use of each model from the events of the
// fleet: when an instance is ready, and when it ends. It returns when the
// subscription is closed.
func watchModelUse(sub *events.Subscription, uses *models.UseLog, log *slog.Logger) {
	for ev := range sub.Events() {
		in, ok := ev.Data.(apitypes.Instance)
		if !ok {
			continue
		}
		switch in.State {
		case apitypes.InstanceReady:
			noteModelUse(uses, in, false, log)
		case apitypes.InstanceStopped, apitypes.InstanceFailed:
			noteModelUse(uses, in, true, log)
		}
	}
}

// startModelUse opens the record of the last use of each model in the state
// folder, notes the instances that the fleet kept, and keeps the record up
// to date from the events of the fleet until the shutdown. The shutdown
// notes the uses of the instances that the fleet still lists, then writes
// the uses that wait in memory.
func startModelUse(w *wiring, instances modelUsers) *models.UseLog {
	uses := models.OpenUseLog(filepath.Join(w.layout.StateDir(), modelUseFile), w.clock.Now, w.log)
	for _, in := range instances.List() {
		noteModelUse(uses, in, false, w.log)
	}
	sub := w.hub.Subscribe([]string{apitypes.TopicFleetInstance}, modelUseBuffer)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchModelUse(sub, uses, w.log)
	}()
	w.onShutdown("record of model use", func(stopCtx context.Context) error {
		sub.Close()
		select {
		case <-done:
		case <-stopCtx.Done():
			return fmt.Errorf("wait for the record of model use: %w", stopCtx.Err())
		}
		// The fleet stops its instances after this shutdown, so the ends of
		// the instances that still run are noted here. A ready instance was
		// in use until now.
		now := w.clock.Now()
		for _, in := range instances.List() {
			if at, ok := lastUseOf(in); ok {
				noteModelUseAt(uses, in.Model, at, false, w.log)
			}
			if in.State == apitypes.InstanceReady {
				noteModelUseAt(uses, in.Model, now, false, w.log)
			}
		}
		return uses.Flush()
	})
	return uses
}

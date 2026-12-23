package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/engine/vllm"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/fleet"
)

// installHost is the daemon side of the engine installs: the record of the
// copies, the engine folders, the default and the instances. It satisfies
// enginemgr.Host. It has no way to stop, start or probe an instance.
type installHost struct {
	installs *foundInstalls
	folders  *engineFolderSettings
	copies   *engineCopyService
	users    copyUsers
	// fleet counts the instances that may run. It can be nil, which reads as
	// no instance.
	fleet instanceCounter
	// machine reads the driver version of the machine profile. It can be
	// nil.
	machine api.Machine
}

// instanceCounter is what the install host asks of the fleet. *fleet.Manager
// has it.
type instanceCounter interface {
	// Occupied counts the instances that may run, plus one while a start is
	// under way.
	Occupied() int
}

var _ enginemgr.Host = (*installHost)(nil)

// Copies returns the records of the copies of the engine in the folders of
// engines.dirs, and the ID of the default copy.
func (h *installHost) Copies(id engine.ID) ([]enginemgr.Record, string) {
	return h.installs.copiesOf(id)
}

// RecordsKnown returns the error of the record file when the file cannot be
// read, and nil when the records are known.
func (h *installHost) RecordsKnown() error {
	return h.installs.records.Known()
}

// Register adds the folder of a new managed copy to engines.dirs and
// records the copy.
func (h *installHost) Register(ctx context.Context, id engine.ID, dir string, inst engine.Installation, m enginemgr.Managed) (enginemgr.Record, error) {
	return h.folders.addManaged(ctx, id, dir, inst, m)
}

// SetDefault makes the copy the default, as POST /api/v1/engines/{engine}/default does.
func (h *installHost) SetDefault(ctx context.Context, id engine.ID, copyID string) error {
	return h.copies.SetDefault(ctx, string(id), copyID)
}

// RunsOn reports whether an instance of the engine runs from root.
func (h *installHost) RunsOn(id engine.ID, root string) bool {
	for _, use := range h.users.InUse() {
		if use.Engine == id && sameFolder(filepath.Clean(use.Root), filepath.Clean(root)) {
			return true
		}
	}
	return false
}

// Busy reports whether an instance runs, loads or is about to start. It asks
// the fleet the question that prep asks. Occupied takes only the lock of the
// fleet and calls nothing of the installs, and the job holds no lock while it
// asks, so the question cannot block the job or form a cycle of locks.
func (h *installHost) Busy(context.Context) bool {
	return h.fleet != nil && h.fleet.Occupied() > 0
}

// DriverVersion returns the NVIDIA driver version of the machine profile,
// which the profile reads with the probe it already has. It returns "" when
// the profile has no GPU or the read fails.
func (h *installHost) DriverVersion(ctx context.Context) string {
	if h.machine == nil {
		return ""
	}
	p, err := h.machine.Read(ctx)
	if err != nil || p.GPU == nil {
		return ""
	}
	return p.GPU.DriverVersion
}

// copiesOf returns the records of the copies of the engine in the folders
// of engines.dirs, in the order of the folders, and the copy that a start
// uses (see startCopyID).
func (f *foundInstalls) copiesOf(id engine.ID) ([]enginemgr.Record, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.recordsLocked(id)
	return out, startCopyID(out, f.records.Default(id))
}

// recordsLocked returns the records of the copies of the engine in the
// folders of engines.dirs, in the order of the folders. The caller holds
// f.mu.
func (f *foundInstalls) recordsLocked(id engine.ID) []enginemgr.Record {
	var out []enginemgr.Record
	for _, dir := range f.dirs {
		if r, ok := f.records.Get(enginemgr.RecordID(id, dir)); ok {
			out = append(out, r)
		}
	}
	return out
}

// usesCopy reports whether a start of the engine uses the copy with the ID:
// the copy is the one startCopyID picks, and it can run.
func (f *foundInstalls) usesCopy(id engine.ID, copyID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	records := f.recordsLocked(id)
	if startCopyID(records, f.records.Default(id)) != copyID {
		return false
	}
	r, ok := recordByIDOf(records, copyID)
	return ok && canRun(r.Installation())
}

// recordByIDOf returns the record with the ID among records.
func recordByIDOf(records []enginemgr.Record, id string) (enginemgr.Record, bool) {
	for _, r := range records {
		if r.ID == id {
			return r, true
		}
	}
	return enginemgr.Record{}, false
}

// startCopyID returns the ID of the copy of the engine that a start uses,
// by the rule that a start follows: the saved default when it can run, else
// the first copy that can run, else the first copy. It returns "" when
// records is empty. The ID is the ID of one of records. The health comes
// from the last check of each copy, and a start probes the copy again. The
// rule lives only here; the engine list and the removal guard call it.
func startCopyID(records []enginemgr.Record, savedID string) string {
	if r, ok := recordByIDOf(records, savedID); ok && savedID != "" && canRun(r.Installation()) {
		return savedID
	}
	for _, r := range records {
		if canRun(r.Installation()) {
			return r.ID
		}
	}
	if len(records) > 0 {
		return records[0].ID
	}
	return ""
}

// recordManaged takes the new folders and records the managed copy in dir.
// It keeps the copy that a start kept: the default did not change.
func (f *foundInstalls) recordManaged(id engine.ID, dirs []string, dir string, inst engine.Installation, m enginemgr.Managed) (enginemgr.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirs = cleanFolders(dirs)
	f.forgetEmpty(filepath.Clean(dir))
	return f.records.NoteManaged(id, dir, inst, m)
}

// holdsRecord reports whether the record holds a copy in dir.
func (f *foundInstalls) holdsRecord(dir string) bool {
	return len(f.records.InFolder(dir)) > 0
}

// addManaged adds dir to engines.dirs of the config file when it is not
// there, and records the managed copy in it. It holds the lock of the
// engine folder settings, so it never races a change of the records. The
// lock of the config file guards the save.
func (f *engineFolderSettings) addManaged(ctx context.Context, id engine.ID, dir string, inst engine.Installation, m enginemgr.Managed) (enginemgr.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// The folder is added to engines.dirs before the record is written. The
	// add waits for a record that can be read, so nothing changes first.
	if err := f.installs.records.Known(); err != nil {
		return enginemgr.Record{}, err
	}
	clean := filepath.Clean(dir)
	saved, err := config.Update(ctx, f.layout.ConfigFile(), func(c *config.Config) error {
		if slices.ContainsFunc(cleanFolders(c.Engines.Dirs), func(d string) bool { return sameFolder(d, clean) }) {
			return config.ErrNoChange
		}
		c.Engines.Dirs = append(slices.Clone(c.Engines.Dirs), clean)
		return nil
	})
	if err != nil {
		return enginemgr.Record{}, fmt.Errorf("save the engine folders: %w", err)
	}
	r, err := f.installs.recordManaged(id, saved.Engines.Dirs, clean, inst, m)
	if err != nil {
		return enginemgr.Record{}, fmt.Errorf("record the new copy: %w", err)
	}
	f.log.Info("Spork installed an engine copy", "engine", id, "folder", clean, "version", inst.Version)
	return r, nil
}

// folderRefusal is a refusal of deleteManagedFolder: the folder is not one
// that Spork may delete. Nothing was deleted.
type folderRefusal struct {
	msg string
}

func (e *folderRefusal) Error() string { return e.msg }

// deleteManagedFolder deletes the folder of a copy that Spork installed. It
// deletes only a plain folder engines\<engine>\<version> directly inside
// the engines folder of the home, also after links are resolved. Any other
// path is refused with a *folderRefusal and nothing is deleted: the record
// file can be edited. A folder that is already gone counts as deleted.
func deleteManagedFolder(enginesDir string, r enginemgr.Record) error {
	base := filepath.Base(r.Dir)
	want := filepath.Join(filepath.Clean(enginesDir), string(r.Engine), base)
	if !enginemgr.ValidVersion(base) || !sameFolder(filepath.Clean(r.Dir), want) {
		return &folderRefusal{msg: fmt.Sprintf("the folder %s is not a version folder inside %s", r.Dir, enginesDir)}
	}
	info, err := os.Lstat(r.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look at the folder of the copy: %w", err)
	}
	if !info.IsDir() {
		return &folderRefusal{msg: fmt.Sprintf("%s is not a plain folder", r.Dir)}
	}
	realBase, err := filepath.EvalSymlinks(enginesDir)
	if err != nil {
		return fmt.Errorf("resolve the engines folder: %w", err)
	}
	realDir, err := filepath.EvalSymlinks(r.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolve the folder of the copy: %w", err)
	}
	if !sameFolder(filepath.Clean(realDir), filepath.Join(filepath.Clean(realBase), string(r.Engine), base)) {
		return &folderRefusal{msg: fmt.Sprintf("the folder %s leads outside %s", r.Dir, enginesDir)}
	}
	// A process that was just ended can hold its files for a moment on
	// Windows (FN-16).
	for i := range 5 {
		if err = os.RemoveAll(r.Dir); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 200 * time.Millisecond)
	}
	return err
}

// buildInstaller builds the engine installs over the engine copies, and
// removes what an install that did not end left. The release feeds are
// read through a cache in cache\releases; a read without the request of
// the user answers from it and sends nothing.
func buildInstaller(w *wiring, fleetMgr *fleet.Manager) (*enginemgr.Installer, error) {
	folders, ok := w.services.EngineFolders.(*engineFolderSettings)
	copies, ok2 := w.services.EngineCopies.(*engineCopyService)
	if !ok || !ok2 || w.installs == nil {
		return nil, errors.New("the engine copies are not available")
	}
	fopts := fetch.Options{
		UserAgent:   "spork/" + w.version.Version,
		Logger:      w.log,
		CacheDir:    filepath.Join(w.layout.CacheDir(), "releases"),
		ReadTimeout: 30 * time.Second,
	}
	online := fetch.New(fopts)
	fopts.Offline = true
	cached := fetch.New(fopts)
	installer, err := enginemgr.NewInstaller(enginemgr.InstallOptions{
		Layout: w.layout,
		Channels: []enginemgr.Channel{
			enginemgr.NewBasaltChannel(basalt.DefaultInstallSpec(), basalt.New(basalt.Options{Logger: w.log, CublasDir: w.cfg.Engines.CublasDir})),
			enginemgr.NewLlamaCppChannel(llamacpp.New(llamacpp.Deps{Logger: w.log})),
			enginemgr.NewVLLMChannel(vllm.New(vllm.Options{Logger: w.log})),
		},
		Host: &installHost{
			installs: w.installs, folders: folders, copies: copies, users: fleetMgr, fleet: fleetMgr, machine: w.services.Machine,
		},
		Fetch:  online,
		Cached: cached,
		Procs:  w.procs,
		Events: w.hub,
		Now:    w.clock.Now,
		Logger: w.log,
	})
	if err != nil {
		return nil, err
	}
	// A remove refuses a copy into whose folder an install still runs.
	copies.jobs = installer
	if err := installer.Cleanup(w.installs.holdsRecord); err != nil {
		w.log.Warn("some files of an engine install that did not end stay", "error", err)
	}
	return installer, nil
}

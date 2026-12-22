package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fleet"
)

// keyEnginesDirs is the key of the engine folders in the config file.
const keyEnginesDirs = "engines.dirs"

// engineFolderSettings reads and changes engines.dirs of the config file
// while the daemon runs, and gives the new folders to the install source.
// It satisfies api.EngineFolders.
type engineFolderSettings struct {
	layout   config.Layout
	installs *foundInstalls
	log      *slog.Logger
	// deleteFolder deletes the folder of a managed copy. The constructor
	// sets deleteManagedFolder; a test replaces it to make a delete fail.
	deleteFolder func(enginesDir string, r enginemgr.Record) error
	// mu lets one change of the engine folders run at a time: the probe of
	// new folders, the records of the copies and the delete of a folder. The
	// lock of the config file guards the file, not mu.
	mu sync.Mutex
	// beforeWrite is a test hook: nil in production. It runs after the read
	// of ApplyEngineFolders and before its write takes the lock.
	beforeWrite func()
}

var _ api.EngineFolders = (*engineFolderSettings)(nil)

// newEngineFolderSettings returns the engine folders of the config file of
// layout. A change goes to installs.
func newEngineFolderSettings(layout config.Layout, installs *foundInstalls, log *slog.Logger) *engineFolderSettings {
	return &engineFolderSettings{layout: layout, installs: installs, log: log, deleteFolder: deleteManagedFolder}
}

// EngineFolders returns engines.dirs of the config file.
func (f *engineFolderSettings) EngineFolders(context.Context) (apitypes.EngineFolders, error) {
	cfg, err := config.Load(f.layout.ConfigFile())
	if err != nil {
		return apitypes.EngineFolders{}, fmt.Errorf("read the config file: %w", err)
	}
	return engineFoldersOf(cfg.Engines), nil
}

// ApplyEngineFolders checks the folders, probes each new folder with every
// engine and records the copies found, saves the folders, and gives them to
// the install source. A new folder in which no engine finds a copy is
// refused, and nothing changes. The order matters: the install source
// changes only after a save that worked, so the daemon never probes at a
// start a folder that the config file does not hold. The refusals run on a
// read taken before the lock, because the probe must come before the write.
func (f *engineFolderSettings) ApplyEngineFolders(ctx context.Context, req apitypes.EngineFoldersRequest) (apitypes.EngineFolders, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cfg, err := config.Load(f.layout.ConfigFile())
	if err != nil {
		return apitypes.EngineFolders{}, fmt.Errorf("read the config file: %w", err)
	}
	want := cfg
	want.Engines.Dirs = trimmed(req.Dirs)
	if err := engineFolderProblems(want, cfg.Engines.Dirs); err != nil {
		return apitypes.EngineFolders{}, err
	}
	if err := f.installs.adopt(ctx, newFolders(want.Engines.Dirs, cfg.Engines.Dirs)); err != nil {
		return apitypes.EngineFolders{}, err
	}
	if f.beforeWrite != nil {
		f.beforeWrite()
	}
	saved, err := config.Update(ctx, f.layout.ConfigFile(), func(c *config.Config) error {
		c.Engines.Dirs = want.Engines.Dirs
		return nil
	})
	if err != nil {
		return apitypes.EngineFolders{}, fmt.Errorf("save the engine folders: %w", err)
	}
	f.installs.setDirs(saved.Engines.Dirs)
	f.log.InfoContext(ctx, "the engine folders changed", "folders", len(saved.Engines.Dirs))
	return engineFoldersOf(saved.Engines), nil
}

// removeCopy takes the copy with the ID out of Spork. The order matters. The
// guards come first: the in-use guard, the guard of the default copy, and the
// guard of an install into the folder that still runs. Then a copy that Spork
// installed has its folder deleted. Only after that does the record leave: the
// folder leaves engines.dirs, with the record of every copy in it. So a failed
// delete keeps the record, and the owner can remove the copy again.
//
// An adopted copy deletes nothing on the disk. A managed copy's folder is
// deleted under the rules of deleteManagedFolder. A refusal of those rules is
// returned as it is, and nothing changes. Any other failure of the delete
// gives the code engine_copy_in_use: a program may hold a file in the folder.
//
// uses names the copies that the instances run. installing reports whether an
// install into the folder of the engine still runs; nil means none does. The
// removal is refused with the code engine_copy_in_use while an instance of any
// engine runs from that folder or from a folder under it. A start that begins
// right after the check can still run from the folder; the engine then runs
// until it is unloaded.
func (f *engineFolderSettings) removeCopy(ctx context.Context, id engine.ID, copyID string, uses func() []fleet.Use, installing func(engine.ID, string) bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	// A removal without the facts of the record would leave the folder of a
	// managed copy behind, so it waits for a record that can be read.
	if err := f.installs.records.Known(); err != nil {
		return err
	}
	r, inFolder, ok := f.installs.copyFolder(id, copyID)
	if !ok {
		return copyNotFound(id, copyID)
	}
	if use, busy := usedBy(uses(), r.Dir, inFolder); busy {
		return &enginemgr.Error{Code: apitypes.CodeEngineCopyInUse, Message: fmt.Sprintf(
			"The instance %s runs a copy in the folder %s. Stop the instance, then remove the copy.", use.InstanceID, r.Dir)}
	}
	if r.Managed != nil && f.installs.usesCopy(id, r.ID) {
		return &enginemgr.Error{Code: apitypes.CodeEngineCopyDefault, Message: "Spork installed this copy and it is the default, " +
			"so a removal would delete the copy that a start uses. Make another copy the default first."}
	}
	if installing != nil && installing(id, r.Dir) {
		return &enginemgr.Error{Code: apitypes.CodeEngineInstallRunning, Message: fmt.Sprintf(
			"An install into the folder %s still runs. Wait for it, or cancel it, then remove the copy.", r.Dir)}
	}
	if r.Managed != nil {
		if err := f.deleteFolder(f.layout.EnginesDir(), r); err != nil {
			var refused *folderRefusal
			if errors.As(err, &refused) {
				return err
			}
			f.log.WarnContext(ctx, "the folder of a managed copy could not be deleted, so the copy stays", "engine", id, "folder", r.Dir, "error", err)
			return &enginemgr.Error{Code: apitypes.CodeEngineCopyInUse, Message: fmt.Sprintf(
				"Spork could not delete the folder %s of the copy: %v. A program may hold a file in it. Close that program, then remove the copy again.", r.Dir, err)}
		}
	}
	// The folder is gone, so its record must leave too. The write therefore
	// ignores a request that ends now. The lock wait is bounded.
	saved, err := config.Update(context.WithoutCancel(ctx), f.layout.ConfigFile(), func(c *config.Config) error {
		c.Engines.Dirs = withoutFolder(c.Engines.Dirs, r.Dir)
		return nil
	})
	if err != nil {
		return fmt.Errorf("save the engine folders: %w", err)
	}
	f.installs.setDirs(saved.Engines.Dirs)
	if r.Managed == nil {
		f.log.InfoContext(ctx, "an engine copy left Spork; its folder stays on the disk", "engine", id, "folder", r.Dir)
		return nil
	}
	f.log.InfoContext(ctx, "an engine copy that Spork installed left Spork, and its folder was deleted", "engine", id, "folder", r.Dir)
	return nil
}

// newFolders returns the folders of want, cleaned, that saved does not
// hold.
func newFolders(want, saved []string) []string {
	known := cleanFolders(saved)
	var out []string
	for _, dir := range cleanFolders(want) {
		if !slices.ContainsFunc(known, func(k string) bool { return sameFolder(k, dir) }) {
			out = append(out, dir)
		}
	}
	return out
}

// withoutFolder returns the folders without the entries that name dir. The
// other entries keep their text. The result is never nil.
func withoutFolder(dirs []string, dir string) []string {
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		clean := strings.TrimSpace(d)
		if clean != "" && filepath.IsAbs(clean) && sameFolder(filepath.Clean(clean), dir) {
			continue
		}
		out = append(out, d)
	}
	return out
}

// usedBy returns the use of an instance that runs from the folder dir or
// from a folder under it, whatever the engine of the instance. It also
// returns the use of an instance of the same engine that runs one of the
// copies, by its root or its folder.
func usedBy(uses []fleet.Use, dir string, copies []enginemgr.Record) (fleet.Use, bool) {
	for _, use := range uses {
		if underFolder(dir, use.Root) {
			return use, true
		}
	}
	for _, use := range uses {
		root := filepath.Clean(use.Root)
		for _, r := range copies {
			if use.Engine == r.Engine && (sameFolder(root, filepath.Clean(r.Root)) || sameFolder(root, r.Dir)) {
				return use, true
			}
		}
	}
	return fleet.Use{}, false
}

// underFolder reports whether path is dir or lies under it. It compares by path components, with the case rule of the system.
func underFolder(dir, path string) bool {
	if dir == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// engineFolderProblems checks engines.dirs of want. saved holds the folders
// of the config file before the change. It returns nil, or the problems
// joined, each a config.Problem with the key engines.dirs.
//
// Validate runs first, and only its problems of engines.dirs count: a
// problem of another setting was in the file before. Then a folder that is
// given twice is refused, and so is a new folder that is not a folder on
// the disk. A folder that was saved before is not looked up again, so a
// folder on a drive that is gone can still be removed. The check calls
// os.Stat on the path and reads nothing inside the folder.
func engineFolderProblems(want config.Config, saved []string) error {
	var errs []error
	for _, p := range want.Validate() {
		if p.Key == keyEnginesDirs {
			errs = append(errs, p)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	known := cleanFolders(saved)
	var seen []string
	for _, dir := range want.Engines.Dirs {
		clean := filepath.Clean(dir)
		same := func(other string) bool { return sameFolder(other, clean) }
		if slices.ContainsFunc(seen, same) {
			errs = append(errs, config.Problem{
				Code:    apitypes.CodeFolderRepeated,
				Key:     keyEnginesDirs,
				Message: fmt.Sprintf("The folder %s is in the list twice. Give each folder once.", dir),
			})
			continue
		}
		seen = append(seen, clean)
		if slices.ContainsFunc(known, same) {
			continue
		}
		if info, err := os.Stat(clean); err != nil || !info.IsDir() {
			errs = append(errs, config.Problem{
				Code:    apitypes.CodeFolderNotFound,
				Key:     keyEnginesDirs,
				Message: fmt.Sprintf("Spork finds no folder at %s. Give the full path of a folder that exists on this machine.", dir),
			})
		}
	}
	return errors.Join(errs...)
}

// engineFoldersOf is the answer of the routes for the saved folders. Its
// list is never nil.
func engineFoldersOf(e config.Engines) apitypes.EngineFolders {
	return apitypes.EngineFolders{Dirs: append([]string{}, e.Dirs...)}
}

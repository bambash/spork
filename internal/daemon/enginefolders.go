package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"spork/internal/api"
	"spork/internal/api/apitypes"
	"spork/internal/config"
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
	// mu lets one change run at a time, so two saves that read the same
	// file do not undo each other.
	mu sync.Mutex
}

var _ api.EngineFolders = (*engineFolderSettings)(nil)

// newEngineFolderSettings returns the engine folders of the config file of
// layout. A change goes to installs.
func newEngineFolderSettings(layout config.Layout, installs *foundInstalls, log *slog.Logger) *engineFolderSettings {
	return &engineFolderSettings{layout: layout, installs: installs, log: log}
}

// EngineFolders returns engines.dirs of the config file.
func (f *engineFolderSettings) EngineFolders(context.Context) (apitypes.EngineFolders, error) {
	cfg, err := config.Load(f.layout.ConfigFile())
	if err != nil {
		return apitypes.EngineFolders{}, fmt.Errorf("read the config file: %w", err)
	}
	return engineFoldersOf(cfg.Engines), nil
}

// ApplyEngineFolders checks the folders, saves them, and gives them to the
// install source. The order matters: the install source changes only after
// a save that worked, so the daemon never probes a folder that the config
// file does not hold.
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
	if err := config.Save(f.layout.ConfigFile(), want); err != nil {
		return apitypes.EngineFolders{}, fmt.Errorf("save the engine folders: %w", err)
	}
	f.installs.setDirs(want.Engines.Dirs)
	f.log.InfoContext(ctx, "the engine folders changed", "folders", len(want.Engines.Dirs))
	return engineFoldersOf(want.Engines), nil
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

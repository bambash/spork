package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// The keys of the model folders in the config file.
const (
	keyModelsDir       = "models.dir"
	keyModelsExtraDirs = "models.extra_dirs"
)

// folderSettings reads and changes the model folders of the config file
// while the daemon runs, and gives the new folders to the model library. It
// satisfies api.ModelFolders.
type folderSettings struct {
	layout  config.Layout
	library *modelLibrary
	log     *slog.Logger
	// beforeWrite is a test hook: nil in production. It runs after the read
	// of ApplyModelFolders and before its write takes the lock.
	beforeWrite func()
}

var _ api.ModelFolders = (*folderSettings)(nil)

// newFolderSettings returns the model folders of the config file of
// layout. A change goes to library.
func newFolderSettings(layout config.Layout, library *modelLibrary, log *slog.Logger) *folderSettings {
	return &folderSettings{layout: layout, library: library, log: log}
}

// ModelFolders returns models.dir and models.extra_dirs of the config file.
func (f *folderSettings) ModelFolders(context.Context) (apitypes.ModelFolders, error) {
	cfg, err := config.Load(f.layout.ConfigFile())
	if err != nil {
		return apitypes.ModelFolders{}, fmt.Errorf("read the config file: %w", err)
	}
	return foldersOf(cfg.Models), nil
}

// ApplyModelFolders checks the folders, saves them, and gives them to the
// model library, which scans them at the next list. The order matters: the
// library changes only after a save that worked, so the daemon never scans
// a folder that the config file does not hold. The save runs under the lock
// of the config file and sets only the model folders.
func (f *folderSettings) ApplyModelFolders(ctx context.Context, req apitypes.ModelFoldersRequest) (apitypes.ModelFolders, error) {
	models := config.Models{Dir: strings.TrimSpace(req.Dir), ExtraDirs: trimmed(req.ExtraDirs)}
	// The checks stat the folders on the disk, so they run before the lock.
	// They read the saved folders before the lock too. A folder that another
	// writer saved in the meantime is then checked as a new folder. The stat
	// decides it, so a folder that is gone is refused as it would be anyway.
	cfg, err := config.Load(f.layout.ConfigFile())
	if err != nil {
		return apitypes.ModelFolders{}, fmt.Errorf("read the config file: %w", err)
	}
	want := cfg
	want.Models = models
	if err := modelFolderProblems(want, cfg.Models); err != nil {
		return apitypes.ModelFolders{}, err
	}
	if f.beforeWrite != nil {
		f.beforeWrite()
	}
	saved, err := config.Update(ctx, f.layout.ConfigFile(), func(c *config.Config) error {
		if c.Models.Dir == models.Dir && slices.Equal(c.Models.ExtraDirs, models.ExtraDirs) {
			return config.ErrNoChange
		}
		c.Models = models
		return nil
	})
	if err != nil {
		return apitypes.ModelFolders{}, fmt.Errorf("save the model folders: %w", err)
	}
	dirs := modelFolders(saved.Models)
	f.library.setDirs(dirs)
	f.log.InfoContext(ctx, "the model folders changed", "folders", len(dirs))
	return foldersOf(saved.Models), nil
}

// modelFolderProblems checks the model folders of want. saved holds the
// folders of the config file before the change. It returns nil, or the
// problems joined, each a config.Problem with the key models.dir or
// models.extra_dirs.
//
// Validate runs first, and only its problems of the model folders count: a
// problem of another setting was in the file before. Then a folder that is
// given twice is refused, and so is a new folder that is not a folder on
// the disk. A folder that was saved before is not looked up again, so a
// folder on a drive that is gone can still be removed. The check calls
// os.Stat on the path and reads nothing inside the folder.
func modelFolderProblems(want config.Config, saved config.Models) error {
	var errs []error
	for _, p := range want.Validate() {
		if p.Key == keyModelsDir || p.Key == keyModelsExtraDirs {
			errs = append(errs, p)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	known := modelFolders(saved)
	var seen []string
	check := func(key, dir string) {
		clean := filepath.Clean(dir)
		same := func(other string) bool { return sameFolder(other, clean) }
		if slices.ContainsFunc(seen, same) {
			errs = append(errs, config.Problem{
				Code:    apitypes.CodeFolderRepeated,
				Key:     key,
				Message: fmt.Sprintf("The folder %s is in the list twice. Give each folder once.", dir),
			})
			return
		}
		seen = append(seen, clean)
		if slices.ContainsFunc(known, same) {
			return
		}
		if info, err := os.Stat(clean); err != nil || !info.IsDir() {
			errs = append(errs, config.Problem{
				Code:    apitypes.CodeFolderNotFound,
				Key:     key,
				Message: fmt.Sprintf("Spork finds no folder at %s. Give the full path of a folder that exists on this machine.", dir),
			})
		}
	}
	if want.Models.Dir != "" {
		check(keyModelsDir, want.Models.Dir)
	}
	for _, dir := range want.Models.ExtraDirs {
		check(keyModelsExtraDirs, dir)
	}
	return errors.Join(errs...)
}

// sameFolder reports whether two cleaned paths name the same folder.
// Windows does not tell upper and lower case apart in a path.
func sameFolder(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// trimmed returns the folders without blanks at their ends. The result is
// never nil, so the config file and the answer hold a list.
func trimmed(dirs []string) []string {
	out := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		out = append(out, strings.TrimSpace(dir))
	}
	return out
}

// foldersOf is the answer of the routes for the saved folders. Its list is
// never nil.
func foldersOf(m config.Models) apitypes.ModelFolders {
	return apitypes.ModelFolders{Dir: m.Dir, ExtraDirs: append([]string{}, m.ExtraDirs...)}
}

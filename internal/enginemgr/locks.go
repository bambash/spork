package enginemgr

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bambash/spork/internal/winsys"
)

const (
	// downloadLockSuffix ends the name of the lock file that package fetch
	// keeps beside a download while it runs.
	downloadLockSuffix = ".part.lock"
	// unpackLockSuffix ends the name of the lock file that package fetch keeps
	// beside an unpack folder while it runs.
	unpackLockSuffix = ".unpack.lock"
)

// errLockNotTaken is in the chain of an error from holdLocks, findLockFiles
// or removeIfFree when a lock file is held by another holder, or when it
// cannot be taken: a link or a folder at a lock name, or a failure of the
// lock itself. The clean-up leaves the files that the lock guards.
var errLockNotTaken = errors.New("a lock file of a download is held or could not be taken")

// isLockName reports whether name is the name of a lock file of package
// fetch.
func isLockName(name string) bool {
	return strings.HasSuffix(name, downloadLockSuffix) || strings.HasSuffix(name, unpackLockSuffix)
}

// holdLocks takes the lock of each lock file in paths, in order, with
// winsys.LockTransientFile. It creates a lock file that is missing. A lock
// file that a process left when it ended has no holder, so holdLocks takes
// it.
//
// It returns the function that releases every lock it took. Each release
// removes its lock file. When another holder has one of the locks, holdLocks
// releases the locks it took and returns an error that wraps errLockNotTaken
// and winsys.ErrLockHeld. It never opens a path that is a link or a folder:
// the lock follows a link, and its release would remove the target.
func holdLocks(paths []string) (release func() error, err error) {
	var unlocks []func() error
	releaseAll := func() error {
		var errs []error
		for i := len(unlocks) - 1; i >= 0; i-- {
			if err := unlocks[i](); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}
	for _, path := range paths {
		info, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			_ = releaseAll()
			return nil, fmt.Errorf("%w: look at the lock file %s: %w", errLockNotTaken, filepath.Base(path), err)
		case !info.Mode().IsRegular():
			_ = releaseAll()
			return nil, fmt.Errorf("%w: the lock file %s is not a plain file", errLockNotTaken, filepath.Base(path))
		}
		unlock, err := winsys.LockTransientFile(path)
		if err != nil {
			_ = releaseAll()
			return nil, fmt.Errorf("%w: take the lock of %s: %w", errLockNotTaken, filepath.Base(path), err)
		}
		unlocks = append(unlocks, unlock)
	}
	return releaseAll, nil
}

// findLockFiles returns the lock files below dir: the regular files whose
// name isLockName accepts. It does not follow a link. A link or a folder at
// a lock name is an error that wraps errLockNotTaken, so that the clean-up
// leaves it and reports it.
func findLockFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !isLockName(d.Name()) {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%w: %s is not a plain file", errLockNotTaken, filepath.Base(path))
		}
		out = append(out, path)
		return nil
	})
	if err != nil {
		if errors.Is(err, errLockNotTaken) {
			return nil, err
		}
		return nil, fmt.Errorf("look for lock files: %w", err)
	}
	return out, nil
}

// removeIfFree removes the file or folder at path. A path with a lock name is
// a lock file: holdLocks takes its lock, and the release removes it, so the
// file goes only when no holder has it. Any other path is removed as it is.
func removeIfFree(path string) error {
	if !isLockName(filepath.Base(path)) {
		return removeAllRetry(path)
	}
	release, err := holdLocks([]string{path})
	if err != nil {
		return err
	}
	return release()
}

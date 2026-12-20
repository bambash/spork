package bench

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// idPattern is the form of a run ID. Only an ID of this form becomes a
// file name.
var idPattern = regexp.MustCompile(`^b-[0-9]{8}-[0-9]{6}-[0-9a-f]{8}$`)

// validID reports whether id has the form of a run ID.
func validID(id string) bool { return idPattern.MatchString(id) }

// fileOf returns the path of the file of a run. The ID must pass validID.
func (s *Service) fileOf(id string) string { return filepath.Join(s.dir, id+".json") }

// save writes the file of an ended run, then removes the oldest files
// beyond the limit.
func (s *Service) save(run apitypes.BenchRun) error {
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return fmt.Errorf("create the bench folder: %w", err)
	}
	if err := store.WriteJSON(s.fileOf(run.ID), run, 0o644); err != nil {
		return fmt.Errorf("save the benchmark %s: %w", run.ID, err)
	}
	return s.prune()
}

// prune removes the oldest files beyond the limit. The names begin with the
// start time, so their order is the order of time.
func (s *Service) prune() error {
	ids, err := s.ids()
	if err != nil {
		return err
	}
	for len(ids) > s.keep {
		if err := os.Remove(s.fileOf(ids[0])); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove an old benchmark: %w", err)
		}
		ids = ids[1:]
	}
	return nil
}

// ids returns the IDs of the saved runs, oldest first. A file whose name is
// no run ID, such as a temporary file of an atomic write, is left alone.
func (s *Service) ids() ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("list the benchmarks: %w", err)
	}
	var ids []string
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if ok && !e.IsDir() && validID(id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// read returns the saved run with the ID.
func (s *Service) read(id string) (apitypes.BenchRun, error) {
	if !validID(id) {
		return apitypes.BenchRun{}, errNotFound()
	}
	var run apitypes.BenchRun
	if err := store.ReadJSON(s.fileOf(id), &run); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return apitypes.BenchRun{}, errNotFound()
		}
		return apitypes.BenchRun{}, fmt.Errorf("read the benchmark %s: %w", id, err)
	}
	return run, nil
}

// readAll returns the saved runs, newest first. A file that cannot be read
// is left out and logged.
func (s *Service) readAll() ([]apitypes.BenchRun, error) {
	ids, err := s.ids()
	if err != nil {
		return nil, err
	}
	out := make([]apitypes.BenchRun, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		run, err := s.read(ids[i])
		if err != nil {
			s.log.Warn("a benchmark result could not be read", "run", ids[i], "error", err)
			continue
		}
		out = append(out, run)
	}
	return out, nil
}

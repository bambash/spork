package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
)

// EngineRef names one engine that Spork knows.
type EngineRef struct {
	ID   engine.ID
	Name string
}

// EngineSource gives the engine checks what Spork recorded. It runs no
// program and sends no request.
type EngineSource struct {
	// Engines are the engines, the primary engine first. The primary engine
	// carries the finding for "no engine is installed".
	Engines []EngineRef
	// Copies returns the recorded copies of the engine, in the order of the
	// engine folders, and the ID of the saved default copy, or an empty
	// text. An error means that the record cannot be read.
	Copies func(ctx context.Context, id engine.ID) ([]enginemgr.Record, string, error)
	// Releases reads the cached release list of the engine. Nil means that
	// no release list is known.
	Releases func(ctx context.Context, id engine.ID) (apitypes.EngineReleases, error)
	// ReleaseLimit bounds one Releases call, so a slow read never makes a
	// run wait longer. Zero means 2 seconds.
	ReleaseLimit time.Duration
}

// RecordedEngines returns a source that reads the record file at path and
// keeps the copies in the folders dirs, in the order that a start uses. It
// has no Releases. The command line uses it, because it sends no request and
// builds no installer.
//
// The file is read once for each source, so the checks of one run see the
// same record. A missing file means no copies. An empty file or a file that
// is not JSON is an error, so the checks say that the record cannot be read
// instead of that no engine is installed.
func RecordedEngines(adapters []engine.Engine, path string, dirs []string) *EngineSource {
	refs := make([]EngineRef, 0, len(adapters))
	known := make(map[engine.ID]bool, len(adapters))
	for _, a := range adapters {
		refs = append(refs, EngineRef{ID: a.ID(), Name: a.Name()})
		known[a.ID()] = true
	}
	folders := cleanFolders(dirs)
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	accept := func(e engine.ID) bool { return known[e] }

	var (
		once    sync.Once
		store   *enginemgr.Store
		readErr error
	)
	return &EngineSource{
		Engines: refs,
		Copies: func(_ context.Context, id engine.ID) ([]enginemgr.Record, string, error) {
			once.Do(func() { store, readErr = readRecordFile(path, accept, discard) })
			if readErr != nil {
				return nil, "", readErr
			}
			var out []enginemgr.Record
			for _, dir := range folders {
				for _, r := range store.InFolder(dir) {
					if r.Engine == id {
						out = append(out, r)
					}
				}
			}
			return out, store.Default(id), nil
		},
	}
}

// readRecordFile opens the record file at path. A missing file gives an empty
// store. Open never writes, so no file or folder is made.
func readRecordFile(path string, accept func(engine.ID) bool, log *slog.Logger) (*enginemgr.Store, error) {
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return enginemgr.Open("", accept, nil, log), nil
	case err != nil:
		return nil, fmt.Errorf("read the record of the engine copies: %w", err)
	case len(bytes.TrimSpace(data)) == 0:
		return nil, errors.New("read the record of the engine copies: the file is empty")
	case !json.Valid(data):
		return nil, errors.New("read the record of the engine copies: the file is not valid JSON")
	}
	st := enginemgr.Open(path, accept, nil, log)
	// The file can change between the read above and the open. A store that
	// still holds the file unread gives no copies, so the check says so.
	if err := st.Known(); err != nil {
		return nil, fmt.Errorf("read the record of the engine copies: %w", err)
	}
	return st, nil
}

// cleanFolders returns the folders cleaned, without empty entries and without
// a folder twice. Windows folder names do not depend on case, so two names
// that differ only in case are one folder.
func cleanFolders(dirs []string) []string {
	var out []string
	seen := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		c := filepath.Clean(d)
		key := strings.ToLower(c)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out
}

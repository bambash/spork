package doctor

import (
	"context"
	"io"
	"log/slog"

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
	// Copies returns the recorded copies of the engine in the engine
	// folders, and the ID of the saved default copy, or an empty text.
	Copies func(ctx context.Context, id engine.ID) ([]enginemgr.Record, string, error)
	// Releases reads the release list of the engine from the cache of the
	// release feed. Nil means that the checks do not tell about updates.
	Releases func(ctx context.Context, id engine.ID) (apitypes.EngineReleases, error)
}

// RecordedEngines returns a source that reads the record file at path and
// keeps the copies in the folders dirs. It has no Releases, so the checks
// do not tell about updates. The command line uses it, because it sends no
// request and builds no installer. Each call reads the file again, and a
// missing file means no copies.
func RecordedEngines(adapters []engine.Engine, path string, dirs []string) *EngineSource {
	refs := make([]EngineRef, 0, len(adapters))
	known := make(map[engine.ID]bool, len(adapters))
	for _, a := range adapters {
		refs = append(refs, EngineRef{ID: a.ID(), Name: a.Name()})
		known[a.ID()] = true
	}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &EngineSource{
		Engines: refs,
		Copies: func(_ context.Context, id engine.ID) ([]enginemgr.Record, string, error) {
			store := enginemgr.Open(path, func(e engine.ID) bool { return known[e] }, nil, discard)
			var out []enginemgr.Record
			for _, dir := range dirs {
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

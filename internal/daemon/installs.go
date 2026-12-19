package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"spork/internal/engine"
	"spork/internal/fleet"
)

// candidateLister is an adapter that names folders that may hold a copy of
// its engine. The adapters of Basalt, llama.cpp and vLLM are such adapters:
// they read the search path.
type candidateLister interface {
	Candidates(env func(string) string) []string
}

// foundInstalls finds the copy of an engine on the machine. It satisfies
// fleet.Installs.
//
// It probes at the first start of an engine, not when the daemon starts:
// reading what a copy can do runs its help texts, which can take a minute.
// A copy that it finds is kept, with its capabilities, until the engine
// folders change (setDirs). A search that finds no copy is not kept, so a
// copy that the user adds is found at the next start.
//
// The engine list of the workbench asks it too (listCopy). That probe runs
// a program at most with --version, and only in the folders of
// engines.dirs.
type foundInstalls struct {
	engines []engine.Engine
	getenv  func(string) string
	log     *slog.Logger

	// mu is held during a search, a list and a change of the folders, so
	// two of them never probe at once and a search reads one list of
	// folders from its start to its end. It guards dirs and found.
	mu sync.Mutex
	// dirs are the folders of engines.dirs, cleaned.
	dirs  []string
	found map[engine.ID]fleet.Install
}

var _ fleet.Installs = (*foundInstalls)(nil)

// newFoundInstalls returns a finder for the engines. The folders of dirs are
// searched first, in order, then the folders that each adapter names.
func newFoundInstalls(engines []engine.Engine, dirs []string, getenv func(string) string, log *slog.Logger) *foundInstalls {
	return &foundInstalls{
		engines: slices.Clone(engines),
		dirs:    cleanFolders(dirs),
		getenv:  getenv,
		log:     log,
		found:   make(map[engine.ID]fleet.Install),
	}
}

// Installation returns the copy of the engine to start, and what that copy
// can do. It searches the first time, and keeps a copy that it finds.
func (f *foundInstalls) Installation(ctx context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if in, ok := f.found[id]; ok {
		return in.Installation, in.Capabilities, nil
	}
	var adapter engine.Engine
	for _, e := range f.engines {
		if e.ID() == id {
			adapter = e
			break
		}
	}
	if adapter == nil {
		return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("find a copy of the engine %q: %w", id, fleet.ErrNotInstalled)
	}
	in, ok, err := f.search(ctx, adapter)
	if err != nil {
		return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("find a copy of the engine %q: %w", id, err)
	}
	if !ok {
		return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("find a copy of the engine %q: no folder holds a copy that can run: %w", id, fleet.ErrNotInstalled)
	}
	f.found[id] = in
	return in.Installation, in.Capabilities, nil
}

// setDirs makes the next start and the next list look in the given
// folders. It waits for a search or a list that runs. It forgets the copies
// that it found, so the next start searches again. An instance that runs
// keeps its copy: the fleet holds the copy of a start in the instance, and
// this change does not touch it.
func (f *foundInstalls) setDirs(dirs []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirs = cleanFolders(dirs)
	f.found = make(map[engine.ID]fleet.Install)
}

// known returns the copy of the engine that a start or a search kept, and
// false when none is kept. It never searches and never runs a program: a
// copy that is not kept is not found here. It takes the same lock as the
// other methods, so it waits for a search or a list that runs.
func (f *foundInstalls) known(id engine.ID) (engine.Installation, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	in, ok := f.found[id]
	return in.Installation, ok
}

// listCopy returns the copy of the engine that the engine list shows, and
// false when there is none. It satisfies copyLister.
//
// A copy that a start found comes first: it is the copy that the fleet
// starts, and nothing runs to show it. Otherwise listCopy probes the
// folders of engines.dirs in order, and only those, never a folder of the
// search path: a probe runs a program of the folder with --version, and the
// user named these folders. It never reads the capabilities. The first copy
// that can run wins. When no copy can run, the first copy found comes back
// with its problems. A folder whose probe ends with an error counts as a
// copy that cannot run, with the error as its problem. Nothing is kept: the
// next list probes again. The error is only a context error.
func (f *foundInstalls) listCopy(ctx context.Context, adapter engine.Engine) (engine.Installation, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if in, ok := f.found[adapter.ID()]; ok {
		return in.Installation, true, nil
	}
	var first engine.Installation
	seen := false
	for _, dir := range f.dirs {
		inst, err := adapter.Probe(ctx, dir)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return engine.Installation{}, false, ctxErr
		}
		if engine.HasCode(err, engine.CodeNotAnInstall) {
			continue
		}
		if err != nil {
			inst = engine.Installation{
				Engine: adapter.ID(),
				Root:   dir,
				Health: engine.HealthBroken,
				Problems: []engine.Problem{{
					Code:    problemProbeFailed,
					Message: "Spork could not probe the copy in this folder: " + err.Error(),
				}},
			}
		}
		if canRun(inst) {
			return inst, true, nil
		}
		if !seen {
			first, seen = inst, true
		}
	}
	return first, seen, nil
}

// folders returns the folders to probe for the adapter: the folders of the
// config first, so the user's choice wins over the search path, then the
// folders that the adapter names.
func (f *foundInstalls) folders(adapter engine.Engine) []string {
	out := slices.Clone(f.dirs)
	if c, ok := adapter.(candidateLister); ok && f.getenv != nil {
		out = append(out, c.Candidates(f.getenv)...)
	}
	return cleanFolders(out)
}

// search probes the folders in order and returns the first copy that can run,
// with what it can do. A folder with no copy, or with a copy that cannot run,
// is skipped. The error is only a context error.
func (f *foundInstalls) search(ctx context.Context, adapter engine.Engine) (fleet.Install, bool, error) {
	id := adapter.ID()
	dirs := f.folders(adapter)
	for _, dir := range dirs {
		inst, err := adapter.Probe(ctx, dir)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fleet.Install{}, false, ctxErr
		}
		switch {
		case engine.HasCode(err, engine.CodeNotAnInstall):
			f.log.DebugContext(ctx, "the folder holds no copy of the engine", "engine", id, "folder", dir)
			continue
		case err != nil:
			f.log.WarnContext(ctx, "a folder could not be probed for a copy of the engine", "engine", id, "folder", dir, "error", err)
			continue
		case inst.Health != engine.HealthOK && inst.Health != engine.HealthDegraded:
			f.log.WarnContext(ctx, "a copy of the engine cannot run and is skipped",
				"engine", id, "folder", inst.Root, "version", inst.Version, "health", inst.Health, "problems", problemCodes(inst.Problems))
			continue
		}
		caps, err := adapter.Capabilities(ctx, inst)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fleet.Install{}, false, ctxErr
		}
		if err != nil {
			f.log.WarnContext(ctx, "what a copy of the engine can do could not be read, so the copy is skipped",
				"engine", id, "folder", inst.Root, "version", inst.Version, "error", err)
			continue
		}
		f.log.InfoContext(ctx, "found a copy of the engine",
			"engine", id, "folder", inst.Root, "version", inst.Version, "health", inst.Health,
			"problems", problemCodes(inst.Problems), "options", len(caps.Options))
		return fleet.Install{Installation: inst, Capabilities: caps}, true, nil
	}
	f.log.InfoContext(ctx, "no folder holds a copy of the engine that can run", "engine", id, "folders", len(dirs))
	return fleet.Install{}, false, nil
}

// problemCodes returns the code of each problem, in order. It returns an
// empty slice, not nil, for no problem.
func problemCodes(problems []engine.Problem) []string {
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		out = append(out, p.Code)
	}
	return out
}

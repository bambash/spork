package daemon

import (
	"context"
	"fmt"
	"slices"

	"spork/internal/api"
	"spork/internal/api/apitypes"
	"spork/internal/engine"
)

// problemProbeFailed is the code of the problem that the engine list shows
// for a folder whose probe ended with an error.
const problemProbeFailed = "probe_failed"

// copyLister finds the copy of one engine that the engine list shows.
type copyLister interface {
	// listCopy returns the copy of the engine, and false when there is
	// none. Its error is only a context error.
	listCopy(ctx context.Context, adapter engine.Engine) (engine.Installation, bool, error)
}

// builtInCopies are the copies of demo mode, by engine: the built-in copy of
// the fake engine. Nothing runs to list them.
type builtInCopies map[engine.ID]engine.Installation

func (b builtInCopies) listCopy(_ context.Context, adapter engine.Engine) (engine.Installation, bool, error) {
	inst, ok := b[adapter.ID()]
	return inst, ok, nil
}

// engineList lists the engines of the daemon, each with the copy that
// Spork found. It satisfies api.Engines.
type engineList struct {
	engines []engine.Engine
	copies  copyLister
}

var _ api.Engines = (*engineList)(nil)

// newEngineList returns the list of the engines, in the order given. copies
// finds the copy of each.
func newEngineList(engines []engine.Engine, copies copyLister) *engineList {
	return &engineList{engines: slices.Clone(engines), copies: copies}
}

// Engines returns the engines in the order of the daemon, each with its
// copy. Each call looks for the copies again.
func (l *engineList) Engines(ctx context.Context) (apitypes.EnginesResponse, error) {
	out := make([]apitypes.Engine, 0, len(l.engines))
	for _, adapter := range l.engines {
		inst, found, err := l.copies.listCopy(ctx, adapter)
		if err != nil {
			return apitypes.EnginesResponse{}, fmt.Errorf("look for a copy of the engine %q: %w", adapter.ID(), err)
		}
		out = append(out, engineEntry(adapter, inst, found))
	}
	return apitypes.EnginesResponse{Engines: out}, nil
}

// engineEntry is the wire form of an engine and its copy. The problem is
// the first one of the copy: the adapters put the problems that stop a
// copy first.
func engineEntry(adapter engine.Engine, inst engine.Installation, found bool) apitypes.Engine {
	formats := make([]string, 0, len(adapter.Formats()))
	for _, f := range adapter.Formats() {
		formats = append(formats, string(f))
	}
	out := apitypes.Engine{
		ID:      string(adapter.ID()),
		Name:    adapter.Name(),
		Formats: formats,
		State:   apitypes.EngineStateNotFound,
	}
	if !found {
		return out
	}
	out.Folder, out.Program, out.Version = inst.Root, inst.Executable, inst.Version
	out.State = apitypes.EngineStateFailed
	if canRun(inst) {
		out.State = apitypes.EngineStateWorking
	}
	if len(inst.Problems) > 0 {
		out.Problem = inst.Problems[0].Message
	}
	return out
}

// canRun reports whether a probe says that the copy can run. A degraded
// copy runs with a problem worth showing.
func canRun(inst engine.Installation) bool {
	return inst.Health == engine.HealthOK || inst.Health == engine.HealthDegraded
}

package daemon

import (
	"context"
	"fmt"
	"slices"
	"time"

	"spork/internal/api"
	"spork/internal/api/apitypes"
	"spork/internal/engine"
	"spork/internal/enginemgr"
)

// problemProbeFailed is the code of the problem of a folder whose probe
// ended with an error.
const problemProbeFailed = "probe_failed"

// builtInCopyID is the ID of the built-in copy of the fake engine in demo
// mode.
const builtInCopyID = "builtin"

// engineCopies is what the engine list shows of one engine.
type engineCopies struct {
	// shown is the copy that the card of the engine shows, when found is
	// true.
	shown engine.Installation
	found bool
	// records are the copies that Spork knows, in the order of the engine
	// folders.
	records []enginemgr.Record
	// defaultID is the ID of the default copy, or an empty text.
	defaultID string
}

// copyLister finds the copies of one engine that the engine list shows.
type copyLister interface {
	// listCopies returns the copies of the engine. Its error is only a
	// context error.
	listCopies(ctx context.Context, adapter engine.Engine) (engineCopies, error)
}

// builtInCopies are the copies of demo mode, by engine: the built-in copy of
// the fake engine. Nothing runs to list them, and nothing is recorded.
type builtInCopies map[engine.ID]engine.Installation

// listCopies returns the built-in copy as the one copy of the engine, and
// as its default.
func (b builtInCopies) listCopies(_ context.Context, adapter engine.Engine) (engineCopies, error) {
	inst, ok := b[adapter.ID()]
	if !ok {
		return engineCopies{}, nil
	}
	r := enginemgr.Record{
		ID: builtInCopyID, Engine: inst.Engine, Dir: inst.Root, Root: inst.Root, Executable: inst.Executable,
		Version: inst.Version, Health: inst.Health, Problems: inst.Problems,
	}
	return engineCopies{shown: inst, found: true, records: []enginemgr.Record{r}, defaultID: builtInCopyID}, nil
}

// engineList lists the engines of the daemon, each with its copies. It
// satisfies api.Engines.
type engineList struct {
	engines []engine.Engine
	copies  copyLister
}

var _ api.Engines = (*engineList)(nil)

// newEngineList returns the list of the engines, in the order given. copies
// finds the copies of each.
func newEngineList(engines []engine.Engine, copies copyLister) *engineList {
	return &engineList{engines: slices.Clone(engines), copies: copies}
}

// Engines returns the engines in the order of the daemon, each with its
// copies.
func (l *engineList) Engines(ctx context.Context) (apitypes.EnginesResponse, error) {
	out := make([]apitypes.Engine, 0, len(l.engines))
	for _, adapter := range l.engines {
		copies, err := l.copies.listCopies(ctx, adapter)
		if err != nil {
			return apitypes.EnginesResponse{}, fmt.Errorf("look for the copies of the engine %q: %w", adapter.ID(), err)
		}
		out = append(out, engineEntry(adapter, copies))
	}
	return apitypes.EnginesResponse{Engines: out}, nil
}

// engineEntry is the wire form of an engine and its copies. The card fields
// describe the shown copy; its problem is the first one: the adapters put
// the problems that stop a copy first.
func engineEntry(adapter engine.Engine, c engineCopies) apitypes.Engine {
	formats := make([]string, 0, len(adapter.Formats()))
	for _, f := range adapter.Formats() {
		formats = append(formats, string(f))
	}
	out := apitypes.Engine{
		ID:            string(adapter.ID()),
		Name:          adapter.Name(),
		Formats:       formats,
		State:         apitypes.EngineStateNotFound,
		Installations: make([]apitypes.EngineInstallation, 0, len(c.records)),
	}
	for _, r := range c.records {
		out.Installations = append(out.Installations, installationEntry(r, r.ID == c.defaultID))
	}
	if !c.found {
		return out
	}
	inst := c.shown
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

// installationEntry is the wire form of a recorded copy. Its lists are
// never nil.
func installationEntry(r enginemgr.Record, isDefault bool) apitypes.EngineInstallation {
	problems := make([]apitypes.EngineProblem, 0, len(r.Problems))
	for _, p := range r.Problems {
		problems = append(problems, apitypes.EngineProblem{Code: p.Code, Message: p.Message})
	}
	return apitypes.EngineInstallation{
		ID: r.ID, Folder: r.Dir, Program: r.Executable, Version: r.Version, Adopted: r.Adopted,
		Health: string(r.Health), Problems: problems, Default: isDefault,
		AddedAt: timeOrNil(r.Added), CheckedAt: timeOrNil(r.Checked),
	}
}

// shownCopy returns the copy that the card of an engine shows when no
// start has kept a copy: the default copy when it can run, else the first
// copy that can run, else the first copy. That is the order of a search.
// found is false when the engine has no record.
func shownCopy(records []enginemgr.Record, defaultID string) (engine.Installation, bool) {
	for _, r := range records {
		if r.ID == defaultID && canRun(r.Installation()) {
			return r.Installation(), true
		}
	}
	for _, r := range records {
		if canRun(r.Installation()) {
			return r.Installation(), true
		}
	}
	if len(records) > 0 {
		return records[0].Installation(), true
	}
	return engine.Installation{}, false
}

// timeOrNil returns nil for the zero time.
func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// canRun reports whether a probe says that the copy can run. A degraded
// copy runs with a problem worth showing.
func canRun(inst engine.Installation) bool {
	return inst.Health == engine.HealthOK || inst.Health == engine.HealthDegraded
}

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fleet"
)

// The codes of the problems that the daemon gives a copy itself, besides
// problemProbeFailed.
const (
	// problemCopyGone: a check found no copy of the engine in the folder.
	problemCopyGone = "copy_gone"
	// problemCheckTimedOut: a check did not end within its time limit.
	problemCheckTimedOut = "check_timed_out"
)

// defaultCheckTimeout bounds one check on demand. Each adapter bounds the
// programs that its probe runs with a shorter limit of its own: Basalt 5 s,
// llama.cpp 10 s, and vLLM runs none.
const defaultCheckTimeout = 30 * time.Second

// candidateLister is an adapter that names folders that may hold a copy of
// its engine. The adapters of Basalt, llama.cpp and vLLM are such adapters:
// they read the search path.
type candidateLister interface {
	Candidates(env func(string) string) []string
}

// foundInstalls finds the copy of an engine on the machine, and keeps the
// record of the copies in the folders of engines.dirs. It satisfies
// fleet.Installs.
//
// It probes at the first start of an engine, not when the daemon starts:
// reading what a copy can do runs its help texts, which can take a minute.
// A copy that it finds is kept, with its capabilities, until the engine
// folders change (setDirs) or the default copy moves to another folder. A
// search that finds no copy is not kept, so a copy that the user adds is
// found at the next start. A search tries the folder of the default copy
// first. A search runs under the life of the finder, not under the context of
// the caller that waits for it, so a caller that leaves ends only its own wait
// (D1678-3).
//
// The engine list of the workbench reads the record (listCopies). A folder
// of engines.dirs without a record of an engine is probed once for it, and
// a check on demand probes one copy again. Those probes run a program at
// most with --version, and only in the folders of engines.dirs. The record
// never names a program to run.
type foundInstalls struct {
	engines []engine.Engine
	getenv  func(string) string
	log     *slog.Logger
	// records is the record of the copies in the folders of engines.dirs,
	// and the default copy of each engine.
	records *enginemgr.Store
	// checkTimeout bounds a check on demand. Tests lower it.
	checkTimeout time.Duration

	// optionsFile is the file of the saved options (savedOptionsName). An
	// empty name keeps them in memory only. program names this Spork program
	// (programID); an empty text loads and saves nothing.
	optionsFile string
	program     string

	// mu is held during a search, a list, a probe on demand and a change of
	// the folders, so two of them never probe at once and a search reads
	// one list of folders from its start to its end. It guards dirs, found,
	// empty, and the saved options: saved and optionsLoaded.
	mu sync.Mutex
	// dirs are the folders of engines.dirs, cleaned.
	dirs  []string
	found map[engine.ID]fleet.Install
	// empty holds the (engine, folder) pairs that a probe found without a copy. A list does not probe such a pair again. It is cleared when the folders change, and a pair is removed when its folder is adopted or checked. mu guards it.
	empty map[emptyKey]bool
	// saved are the options of the copies that the file holds, valid ones
	// only. optionsLoaded is true once the file was read. mu guards both.
	saved         []savedCopy
	optionsLoaded bool
	// keptMu guards keptCopies, a copy of found that Kept reads without mu, so
	// Kept never waits behind a search.
	keptMu     sync.Mutex
	keptCopies map[engine.ID]fleet.Install

	// The searches run under life, not under the context of a caller, so a
	// caller that leaves ends its own wait only (D1678-3). The lock order is
	// mu, then searchMu; keptMu is taken alone or inside mu, never before mu.
	// Installation takes searchMu alone and never waits for a search while it
	// holds it. searches and running are guarded by searchMu.
	searchMu sync.Mutex
	// searches is the running search of each engine. A search leaves it
	// before it gives mu back.
	searches map[engine.ID]*engineSearch
	// running counts the searches that run, so close can wait for them.
	running sync.WaitGroup
	// life is the context of the searches. end ends it at close.
	life context.Context
	end  context.CancelFunc
}

// emptyKey names one engine and one folder of engines.dirs.
type emptyKey struct {
	engine engine.ID
	dir    string
}

var _ fleet.Installs = (*foundInstalls)(nil)

// newFoundInstalls returns a finder for the engines with a record in memory
// only. The folders of dirs are searched first, in order, then the folders
// that each adapter names.
func newFoundInstalls(engines []engine.Engine, dirs []string, getenv func(string) string, log *slog.Logger) *foundInstalls {
	return newFoundInstallsWith(engines, dirs, getenv, log, "")
}

// newFoundInstallsWith is newFoundInstalls with the record file at
// recordsFile. An empty path keeps the record in memory only. It drops the
// records of the folders that are not in dirs; it probes nothing.
func newFoundInstallsWith(engines []engine.Engine, dirs []string, getenv func(string) string, log *slog.Logger, recordsFile string) *foundInstalls {
	adapters := slices.Clone(engines)
	known := func(id engine.ID) bool {
		return slices.ContainsFunc(adapters, func(e engine.Engine) bool { return e.ID() == id })
	}
	life, end := context.WithCancel(context.Background())
	f := &foundInstalls{
		engines:      adapters,
		dirs:         cleanFolders(dirs),
		getenv:       getenv,
		log:          log,
		records:      enginemgr.Open(recordsFile, known, time.Now, log),
		checkTimeout: defaultCheckTimeout,
		found:        make(map[engine.ID]fleet.Install),
		empty:        make(map[emptyKey]bool),
		searches:     make(map[engine.ID]*engineSearch),
		life:         life,
		end:          end,
	}
	if err := f.records.Keep(f.dirs); err != nil {
		log.Warn("the record of the engine copies could not be saved", "error", err)
	}
	return f
}

// Installation returns the copy of the engine to start, and what that copy
// can do. A kept copy is given at once. Otherwise the caller waits for the
// search of the engine, which it joins or starts. The search goes on when ctx
// ends: the caller returns at once and the next caller gets what the search
// finds (D1678-3). The search keeps a copy that it finds.
func (f *foundInstalls) Installation(ctx context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error) {
	if err := ctx.Err(); err != nil {
		return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("find a copy of the engine %q: %w", id, err)
	}
	if in, ok := f.Kept(id); ok {
		return in.Installation, in.Capabilities, nil
	}
	s, err := f.joinSearch(id)
	if err != nil {
		return engine.Installation{}, engine.Capabilities{}, err
	}
	select {
	case <-s.done:
		if s.err != nil {
			return engine.Installation{}, engine.Capabilities{}, s.err
		}
		return s.in.Installation, s.in.Capabilities, nil
	case <-ctx.Done():
		return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("find a copy of the engine %q: %w", id, ctx.Err())
	}
}

// findLocked is the search of the engine for a copy that a start can use. It
// returns the kept copy when there is one, and otherwise it probes the folders
// in turn and keeps the copy that it finds. The caller holds mu.
func (f *foundInstalls) findLocked(ctx context.Context, id engine.ID) (fleet.Install, error) {
	if in, ok := f.found[id]; ok {
		return in, nil
	}
	var adapter engine.Engine
	for _, e := range f.engines {
		if e.ID() == id {
			adapter = e
			break
		}
	}
	if adapter == nil {
		return fleet.Install{}, fmt.Errorf("find a copy of the engine %q: %w", id, fleet.ErrNotInstalled)
	}
	// The search reads the default copy from the records. When the records were
	// unknown before the search, the copy was found without the default and is
	// not kept, also when the records are read during the search or after it.
	recordsKnown := f.records.Known() == nil
	in, err := f.searchCopy(ctx, adapter)
	if err != nil {
		return fleet.Install{}, err
	}
	if recordsKnown {
		f.found[id] = in
		f.keep(id, in)
	}
	return in, nil
}

// searchCopy returns the first copy of the engine that can run, from a search
// of the folders. Its error wraps the search error, or fleet.ErrNotInstalled
// when no folder holds a copy that can run.
func (f *foundInstalls) searchCopy(ctx context.Context, adapter engine.Engine) (fleet.Install, error) {
	in, ok, err := f.search(ctx, adapter)
	if err != nil {
		return fleet.Install{}, fmt.Errorf("find a copy of the engine %q: %w", adapter.ID(), err)
	}
	if !ok {
		return fleet.Install{}, fmt.Errorf("find a copy of the engine %q: no folder holds a copy that can run: %w", adapter.ID(), fleet.ErrNotInstalled)
	}
	return in, nil
}

// Likely returns the copy that the next start of the engine takes when no
// copy is kept. It searches nothing and runs nothing. It reports false when
// it cannot be sure: a search or a list runs, no record can run, or a folder
// that nobody has probed could hold the copy that a start takes.
func (f *foundInstalls) Likely(id engine.ID) (engine.Installation, bool) {
	// A page never waits for a search or a list.
	if !f.mu.TryLock() {
		return engine.Installation{}, false
	}
	defer f.mu.Unlock()
	records := f.recordsLocked(id)
	saved := f.records.Default(id)
	chosen, ok := recordByIDOf(records, startCopyID(records, saved))
	if !ok || !canRun(chosen.Installation()) {
		return engine.Installation{}, false
	}
	if saved == chosen.ID {
		return chosen.Installation(), true
	}
	for _, dir := range f.dirs {
		if _, probed := f.records.Get(enginemgr.RecordID(id, dir)); probed {
			continue
		}
		if f.empty[emptyKey{engine: id, dir: dir}] {
			continue
		}
		return engine.Installation{}, false
	}
	return chosen.Installation(), true
}

// setDirs makes the next start and the next list look in the given
// folders, and drops the records of the folders that leave the list. It
// waits for a search or a list that runs. It forgets the copies that it
// found, so the next start searches again. An instance that runs keeps its
// copy: the fleet holds the copy of a start in the instance, and this
// change does not touch it.
func (f *foundInstalls) setDirs(dirs []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirs = cleanFolders(dirs)
	f.found = make(map[engine.ID]fleet.Install)
	f.forgetAll()
	f.empty = make(map[emptyKey]bool)
	if err := f.records.Keep(f.dirs); err != nil {
		f.log.Warn("the record of the engine copies could not be saved", "error", err)
	}
}

// known returns the copy of the engine that a start or a search kept, and
// false when none is kept. It never searches and never runs a program: a
// copy that is not kept is not found here. It reads the kept copy only, so
// it never waits for a search or a list that runs.
func (f *foundInstalls) known(id engine.ID) (engine.Installation, bool) {
	in, ok := f.Kept(id)
	return in.Installation, ok
}

// listCopies returns what the engine list shows of the engine: the copies
// that the record holds for the folders of engines.dirs, in the order of
// the folders, the default copy, and the copy that the card shows. It
// satisfies copyLister.
//
// A folder of engines.dirs that has no record of the engine is probed for
// it, and a copy found there is recorded, so the next list does not probe
// it again: a check on demand does. It never probes a folder of the search
// path and never reads the capabilities. A folder whose probe ends with an
// error is recorded as a copy that cannot run, with the error as its
// problem.
//
// The card shows the copy that a start kept, when there is one: it is the
// copy that the fleet starts, and nothing runs to show it. Otherwise it
// shows the copy that a start would try first (shownCopy). The error is
// only a context error.
func (f *foundInstalls) listCopies(ctx context.Context, adapter engine.Engine) (engineCopies, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := adapter.ID()
	for _, dir := range f.dirs {
		if _, ok := f.records.Get(enginemgr.RecordID(id, dir)); ok {
			continue
		}
		key := emptyKey{engine: id, dir: dir}
		if f.empty[key] {
			continue
		}
		inst, found, err := probeDir(ctx, adapter, dir)
		if err != nil {
			return engineCopies{}, err
		}
		if !found {
			f.empty[key] = true
			continue
		}
		if _, err := f.records.Note(id, dir, inst); err != nil {
			f.log.WarnContext(ctx, "the record of an engine copy could not be saved", "engine", id, "folder", dir, "error", err)
		}
	}
	out := engineCopies{records: f.recordsLocked(id)}
	out.defaultID = startCopyID(out.records, f.records.Default(id))
	if in, ok := f.found[id]; ok {
		out.shown, out.found = in.Installation, true
		return out, nil
	}
	out.shown, out.found = shownCopy(out.records, out.defaultID)
	return out, nil
}

// folders returns the folders to probe for the adapter: the folder of the
// default copy first, then the other folders of the config, so the user's
// choice wins over the search path, then the folders that the adapter
// names. A default whose folder is not in engines.dirs changes nothing.
//
// The second value is the folder of the default copy, or an empty text when
// the engine has no default in engines.dirs.
func (f *foundInstalls) folders(adapter engine.Engine) ([]string, string) {
	out := slices.Clone(f.dirs)
	defaultDir := ""
	if r, ok := f.records.Get(f.records.Default(adapter.ID())); ok {
		if i := slices.IndexFunc(out, func(d string) bool { return sameFolder(d, r.Dir) }); i >= 0 {
			defaultDir = out[i]
			if i > 0 {
				out = slices.Concat([]string{out[i]}, out[:i], out[i+1:])
			}
		}
	}
	if c, ok := adapter.(candidateLister); ok && f.getenv != nil {
		out = append(out, c.Candidates(f.getenv)...)
	}
	return cleanFolders(out), defaultDir
}

// search probes the folders in order and returns the first copy that can run,
// with what it can do. A folder with no copy, or with a copy that cannot run,
// is skipped. The error is only a context error.
func (f *foundInstalls) search(ctx context.Context, adapter engine.Engine) (fleet.Install, bool, error) {
	id := adapter.ID()
	dirs, defaultDir := f.folders(adapter)
	for _, dir := range dirs {
		// log marks the warnings of the default copy's folder, which is tried first.
		log := f.log
		if defaultDir != "" && sameFolder(dir, defaultDir) {
			log = f.log.With("default", true)
		}
		probeStart := time.Now()
		inst, err := adapter.Probe(ctx, dir)
		probe := time.Since(probeStart)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fleet.Install{}, false, ctxErr
		}
		switch {
		case engine.HasCode(err, engine.CodeNotAnInstall):
			f.log.DebugContext(ctx, "the folder holds no copy of the engine", "engine", id, "folder", dir)
			continue
		case err != nil:
			log.WarnContext(ctx, "a folder could not be probed for a copy of the engine", "engine", id, "folder", dir, "error", err)
			continue
		case inst.Health != engine.HealthOK && inst.Health != engine.HealthDegraded:
			log.WarnContext(ctx, "a copy of the engine cannot run and is skipped",
				"engine", id, "folder", inst.Root, "version", inst.Version, "health", inst.Health, "problems", problemCodes(inst.Problems))
			continue
		}
		capsStart := time.Now()
		caps, optionsSaved, err := f.capabilities(ctx, adapter, inst)
		capabilities := time.Since(capsStart)
		if ctxErr := ctx.Err(); ctxErr != nil {
			// The read of the options of a copy can take half a minute, so
			// the time of a read that the client ended is kept.
			f.log.InfoContext(ctx, "the read of what a copy of the engine can do was ended",
				"engine", id, "capabilities", capabilities)
			return fleet.Install{}, false, ctxErr
		}
		if err != nil {
			log.WarnContext(ctx, "what a copy of the engine can do could not be read, so the copy is skipped",
				"engine", id, "folder", inst.Root, "version", inst.Version, "error", err)
			continue
		}
		f.log.InfoContext(ctx, "found a copy of the engine",
			"engine", id, "folder", inst.Root, "version", inst.Version, "health", inst.Health,
			"problems", problemCodes(inst.Problems), "options", len(caps.Options), "options_saved", optionsSaved,
			"probe", probe, "capabilities", capabilities)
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

// adopt probes each new folder with every adapter and records the copies
// that it finds, also a copy that cannot run: the list shows its problems.
// A folder in which no adapter finds a copy is a config.Problem with the
// code not_an_engine and the key engines.dirs, which gives the reason of
// each adapter; then nothing is recorded. A probe runs a program of the
// folder at most with --version. The error is the joined problems or a
// context error.
func (f *foundInstalls) adopt(ctx context.Context, dirs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	type foundCopy struct {
		id   engine.ID
		dir  string
		inst engine.Installation
	}
	var copies []foundCopy
	var errs []error
	for _, dir := range dirs {
		f.forgetEmpty(dir)
		var reasons []string
		before := len(copies)
		for _, adapter := range f.engines {
			inst, err := adapter.Probe(ctx, dir)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return fmt.Errorf("probe the folder %s: %w", dir, ctxErr)
			}
			if engine.HasCode(err, engine.CodeNotAnInstall) {
				reasons = append(reasons, adapter.Name()+": "+err.Error())
				continue
			}
			if err != nil {
				inst = probeFailed(adapter.ID(), dir, err)
			}
			copies = append(copies, foundCopy{id: adapter.ID(), dir: dir, inst: inst})
		}
		if len(copies) == before {
			message := fmt.Sprintf("Spork finds no engine in the folder %s.", dir)
			if len(reasons) > 0 {
				message += " " + strings.Join(reasons, "; ") + "."
			}
			errs = append(errs, config.Problem{Code: apitypes.CodeNotAnEngine, Key: keyEnginesDirs, Message: message})
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	for _, c := range copies {
		if _, err := f.records.Note(c.id, c.dir, c.inst); err != nil {
			f.log.WarnContext(ctx, "the record of an engine copy could not be saved", "engine", c.id, "folder", c.dir, "error", err)
		}
	}
	return nil
}

// check probes the copy with the ID again, within f.checkTimeout, and
// records the result. It returns the new record and whether it is the
// default copy of its engine. A folder that no longer holds a copy gives a
// copy that cannot run with the problem copy_gone, and a probe that runs
// out of time one with the problem check_timed_out. The kept copy of a
// start stays: a check reads no capabilities. The error is a refusal with a
// code, the end of ctx, or a failed save.
func (f *foundInstalls) check(ctx context.Context, id engine.ID, copyID string) (enginemgr.Record, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// A copy that no probe holds yet is not known while the records are unread.
	if err := f.records.Known(); err != nil {
		return enginemgr.Record{}, false, err
	}
	r, ok := f.recordLocked(id, copyID)
	adapter := f.adapterOf(id)
	if !ok || adapter == nil {
		return enginemgr.Record{}, false, copyNotFound(id, copyID)
	}
	f.forgetEmpty(r.Dir)
	// A check reads the copy again, so its saved options go too (D1678-5). The
	// copy that a start keeps goes too when it is this copy, so the next use of
	// the engine searches and reads the options again without a restart.
	f.dropOptions(id, r.Root)
	if in, kept := f.found[id]; kept && sameFolder(in.Installation.Root, r.Root) && in.Installation.Executable == r.Installation().Executable {
		delete(f.found, id)
		f.forget(id)
	}
	probeCtx, cancel := context.WithTimeout(ctx, f.checkTimeout)
	defer cancel()
	inst, found, err := probeDir(probeCtx, adapter, r.Dir)
	switch {
	case err != nil && ctx.Err() != nil:
		return enginemgr.Record{}, false, fmt.Errorf("check the copy %s of the engine %q: %w", copyID, id, ctx.Err())
	case err != nil:
		inst = brokenCopy(id, r.Root, problemCheckTimedOut, fmt.Sprintf(
			"The check did not end in %d seconds. Run the program of this copy by hand to see why it does not answer.",
			int(f.checkTimeout.Seconds())))
	case !found:
		inst = brokenCopy(id, r.Root, problemCopyGone,
			"The folder no longer holds a copy of this engine. Put the copy back and check again, or remove it from Spork.")
	}
	saved, err := f.records.Note(id, r.Dir, inst)
	if err != nil {
		return enginemgr.Record{}, false, fmt.Errorf("save the check of the copy %s of the engine %q: %w", copyID, id, err)
	}
	// The default is the copy that a start uses after this save, so it
	// agrees with the engine list, which reads the same rule.
	isDefault := startCopyID(f.recordsLocked(id), f.records.Default(id)) == saved.ID
	return saved, isDefault, nil
}

// setDefault makes the copy with the ID the default copy of the engine. A
// copy that cannot run at its last check is refused with the code
// engine_copy_broken. The kept copy of a start is forgotten when it is in
// another folder, so the next start searches with the default first.
func (f *foundInstalls) setDefault(id engine.ID, copyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	// A copy that no probe holds yet is not known while the records are unread.
	if err := f.records.Known(); err != nil {
		return err
	}
	r, ok := f.recordLocked(id, copyID)
	if !ok {
		return copyNotFound(id, copyID)
	}
	if !canRun(r.Installation()) {
		return &enginemgr.Error{Code: apitypes.CodeEngineCopyBroken,
			Message: "This copy cannot run, so it cannot be the default. Fix the problem that it shows, then check it again."}
	}
	if err := f.records.SetDefault(id, copyID); err != nil {
		return fmt.Errorf("save the default copy of the engine %q: %w", id, err)
	}
	if in, kept := f.found[id]; kept && !sameFolder(in.Installation.Root, r.Root) {
		delete(f.found, id)
		f.forget(id)
	}
	return nil
}

// copyFolder returns the record of the copy with the ID and the records of
// every copy in its folder, and false when the engine has no such copy in
// a folder of engines.dirs.
func (f *foundInstalls) copyFolder(id engine.ID, copyID string) (enginemgr.Record, []enginemgr.Record, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.recordLocked(id, copyID)
	if !ok {
		return enginemgr.Record{}, nil, false
	}
	return r, f.records.InFolder(r.Dir), true
}

// forgetEmpty removes the empty pairs of the folder dir, for every engine,
// so the next list probes the folder again. The caller holds f.mu.
func (f *foundInstalls) forgetEmpty(dir string) {
	for key := range f.empty {
		if sameFolder(key.dir, dir) {
			delete(f.empty, key)
		}
	}
}

// recordLocked returns the record of the copy with the ID when it is a
// copy of the engine in a folder of engines.dirs. The caller holds f.mu.
func (f *foundInstalls) recordLocked(id engine.ID, copyID string) (enginemgr.Record, bool) {
	r, ok := f.records.Get(copyID)
	if !ok || r.Engine != id || !slices.ContainsFunc(f.dirs, func(d string) bool { return sameFolder(d, r.Dir) }) {
		return enginemgr.Record{}, false
	}
	return r, true
}

// adapterOf returns the adapter of the engine, or nil.
func (f *foundInstalls) adapterOf(id engine.ID) engine.Engine {
	for _, e := range f.engines {
		if e.ID() == id {
			return e
		}
	}
	return nil
}

// probeDir probes one folder for a copy of the engine. found is false when
// the folder holds no copy. A probe that ends with an error gives a copy
// that cannot run, with the error as its problem. The error is only a
// context error.
func probeDir(ctx context.Context, adapter engine.Engine, dir string) (inst engine.Installation, found bool, err error) {
	inst, err = adapter.Probe(ctx, dir)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return engine.Installation{}, false, ctxErr
	}
	if engine.HasCode(err, engine.CodeNotAnInstall) {
		return engine.Installation{}, false, nil
	}
	if err != nil {
		inst = probeFailed(adapter.ID(), dir, err)
	}
	return inst, true, nil
}

// probeFailed is the copy in dir of a probe that ended with err.
func probeFailed(id engine.ID, dir string, err error) engine.Installation {
	return brokenCopy(id, dir, problemProbeFailed, "Spork could not probe the copy in this folder: "+err.Error())
}

// brokenCopy is a copy that cannot run, with one problem.
func brokenCopy(id engine.ID, root, code, message string) engine.Installation {
	return engine.Installation{
		Engine: id, Root: root, Health: engine.HealthBroken,
		Problems: []engine.Problem{{Code: code, Message: message}},
	}
}

// copyNotFound is the refusal for a copy that the engine does not have.
func copyNotFound(id engine.ID, copyID string) error {
	return &enginemgr.Error{Code: apitypes.CodeEngineCopyNotFound,
		Message: fmt.Sprintf("Spork knows no copy %s of the engine %s. Read the engine list again.", copyID, id)}
}

// Kept returns the copy of the engine that a start or a search kept in this run
// of the daemon, with what it can do. It never searches and never probes. It
// reads a copy of the kept results that has its own lock, so it never waits for
// a search or a list that runs. The copy is the last one kept, and it is the
// copy that the next start takes. It satisfies fleet.KeptInstalls.
func (f *foundInstalls) Kept(id engine.ID) (fleet.Install, bool) {
	f.keptMu.Lock()
	defer f.keptMu.Unlock()
	in, ok := f.keptCopies[id]
	return in, ok
}

// keep records a copy that the search or the start kept. The caller holds mu.
func (f *foundInstalls) keep(id engine.ID, in fleet.Install) {
	f.keptMu.Lock()
	defer f.keptMu.Unlock()
	if f.keptCopies == nil {
		f.keptCopies = make(map[engine.ID]fleet.Install)
	}
	f.keptCopies[id] = in
}

// forget drops the kept copy of one engine. The caller holds mu.
func (f *foundInstalls) forget(id engine.ID) {
	f.keptMu.Lock()
	defer f.keptMu.Unlock()
	delete(f.keptCopies, id)
}

// forgetAll drops every kept copy, when the folders change. The caller holds mu.
func (f *foundInstalls) forgetAll() {
	f.keptMu.Lock()
	defer f.keptMu.Unlock()
	f.keptCopies = nil
}

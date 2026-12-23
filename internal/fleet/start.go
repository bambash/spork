package fleet

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/recipe"
)

const (
	// idPrefix starts every instance ID.
	idPrefix = "i-"
	// idBytes random bytes make the eight characters of an instance ID.
	idBytes = 5
	// idTries is how often Start makes a new ID when one is taken.
	idTries = 8
	// keyBytes is the number of random bytes in an engine key.
	keyBytes = 32
	// failedStartStopTime bounds the stop of the process of a start that
	// failed.
	failedStartStopTime = time.Minute
)

// idEncoding writes five random bytes as eight lower-case letters and
// digits, so an ID is safe as a folder name and easy to read out.
var idEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// Start starts an engine process for a model and returns the new instance
// in the state starting. It does not wait for the load: the watcher of the
// instance follows it, and every change arrives as an event.
//
// The settings of the start follow launchOptions: the options of the
// request; or the saved settings of the model when the request names none;
// or, when nothing is saved either, the values that Spork proposes for the
// machine and the model, unless the owner ignores them; and on an engine
// whose cache grows with the conversation the full context of the model
// when they hold no context length.
//
// The fleet runs one instance at a time. While another instance has not
// ended, Start fails with the code busy. A draft model fails with the code
// model_is_draft, before anything else happens.
//
// A step that fails undoes the steps before it. A failed Start leaves no
// process, no key file and no instance.
func (m *Manager) Start(ctx context.Context, req StartRequest) (apitypes.Instance, error) {
	if req.Replace != "" {
		return m.startReplacing(ctx, req)
	}
	snap, _, err := m.start(ctx, req, startNote{})
	return snap, err
}

// start is Start with what the fleet knows about the start beyond its
// request. It also returns the number of the start among the starts that
// took the place, or 0 when it failed before it took the place, or when the
// stop of the instance that it replaces failed.
func (m *Manager) start(ctx context.Context, req StartRequest, note startNote) (apitypes.Instance, uint64, error) {
	found, err := m.resolve(ctx, req.Model)
	if err != nil {
		return apitypes.Instance{}, 0, err
	}
	// A draft is refused before the place is reserved, so a swap to a draft
	// stops no running model.
	if found.model.Kind.IsDraft() {
		return apitypes.Instance{}, 0, errModelIsDraft(req.Model)
	}
	// A start reads the saved settings of the model. While the file cannot be
	// read, the start is refused before the place is reserved, so nothing
	// stops. Explicit settings do not skip the check: the saved ones would be
	// merged with them or replaced.
	if err := m.saved.known(); err != nil {
		return apitypes.Instance{}, 0, err
	}
	// A recipe that the model does not have is refused here, before the place
	// is reserved, so nothing stops. The settings are read once for the start.
	named, err := m.recipeOptions(found.model.Ref.ID, req.Recipe)
	if err != nil {
		return apitypes.Instance{}, 0, err
	}
	// A copy that does not know the architecture refuses the start before the
	// place is reserved, so nothing stops. The request may skip the check.
	if !req.IgnoreUnsupported {
		if u := m.checkSupport(ctx, found); u != nil {
			return apitypes.Instance{}, 0, errModelNotSupported(req.Model, u)
		}
	}
	model, adapter, installation, capabilities := found.model, found.adapter, found.installation, found.capabilities

	seq, err := m.reserve(note.expectSeq, note.evict, note.queued)
	if err != nil {
		return apitypes.Instance{}, 0, err
	}
	defer m.work.Done()
	// The machine reading of this moment is kept for the fit route, before
	// the replaced instance stops and before the new one starts.
	m.keepFitReading(note.evict)
	// undo holds what a failed step must take back, in the order of the
	// steps.
	var undo []func()
	committed := false
	// kept is set when the process of a failed start may still run. Its
	// record and its folder then stay.
	kept := false
	defer func() {
		if committed {
			return
		}
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		// The place is given back here. The kept reading goes with it, unless an
		// instance may still run. It also stays for fitHoldAfterEnd after the
		// last end, so a start in that time can use it.
		m.mu.Lock()
		m.reserved = false
		m.fitStateLocked()
		m.mu.Unlock()
	}()

	// A swap stops the instance that it replaces only now, with the place
	// reserved, so no prep job can start between the stop and this start.
	// The stop returns only when the end of that instance is confirmed.
	// The gateway may have admitted a request after the first check of the
	// swap. The count is read here without m.mu, as that check reads it, and
	// a request in flight refuses the swap with the same error.
	// A queued load stops the instance later, in unloadReplaced, after its
	// replies have ended.
	if note.evict != "" && note.queued == nil {
		if m.inFlight(note.evict) > 0 {
			return apitypes.Instance{}, 0, errBusy(note.evict)
		}
		if err := m.stopFor(ctx, note.evict, apitypes.StopReasonSwap); err != nil {
			if m.stuck(note.evict) {
				return apitypes.Instance{}, 0, errUnconfirmed(note.evict)
			}
			return apitypes.Instance{}, 0, err
		}
	}

	// A queued load keeps the ID that the request got: the instance is the
	// same one from the request to its end.
	id := ""
	if note.queued != nil {
		id = note.queued.id
	} else {
		id, err = m.newID()
		if err != nil {
			return apitypes.Instance{}, seq, err
		}
	}
	port, err := m.pickPort()
	if err != nil {
		return apitypes.Instance{}, seq, err
	}
	// The key goes into a Secret at once, so nothing prints it by accident.
	key, err := newKey(m.random)
	if err != nil {
		return apitypes.Instance{}, seq, err
	}

	// The instance folder is in the run folder: it holds the key file.
	dir := filepath.Join(m.layout.InstancesDir(), id)
	if err := os.MkdirAll(m.layout.InstancesDir(), 0o700); err != nil {
		return apitypes.Instance{}, seq, fmt.Errorf("create the folder of the instances: %w", err)
	}
	// Mkdir fails for a folder that exists, so the folder is new and all of
	// it belongs to this start.
	if err := os.Mkdir(dir, 0o700); err != nil {
		return apitypes.Instance{}, seq, fmt.Errorf("create the instance folder: %w", err)
	}
	undo = append(undo, func() {
		if kept {
			return
		}
		if err := os.RemoveAll(dir); err != nil {
			m.log.Warn("the fleet could not remove the folder of a start that failed", "instance", id, "error", err.Error())
		}
	})

	requested, err := engine.OptionsFrom(req.Options)
	if err != nil {
		return apitypes.Instance{}, seq, refusedOr(err, key, "read the launch settings")
	}
	// Every start follows one rule for its settings: see launchOptions.
	schema := adapter.Schema(capabilities)
	saved := m.saved.get(model.Ref.ID)
	if note.exact {
		// The model comes back with the settings that its instance ran with,
		// and with nothing of the saved settings of now.
		saved = nil
	}
	// The comeback of a swap repeats what its instance ran with, so it
	// gets no proposal. Neither does a start with options or with a recipe.
	var proposed []recipe.Proposal
	if len(requested) == 0 && len(named) == 0 && !note.exact {
		proposed = m.startProposals(ctx, found, schema, saved)
	}
	resolved := launchChoice(requested, named, saved, proposed, schema, model.Ref.ContextLength)
	options := resolved.Options
	if len(resolved.LeftOut) > 0 {
		m.log.InfoContext(ctx, "the start leaves out saved launch settings that the engine does not take",
			"model", model.Ref.ID, "keys", problemKeys(resolved.LeftOut))
	}
	// The folders are read from the source here, outside m.mu: the
	// reservation keeps other starts out. A start with no path value reads
	// nothing. A path value is resolved and checked, and the plan gets the
	// resolved text.
	folders := m.folderFor(ctx, schema, options)
	if len(pathOptionKeys(schema, options)) > 0 {
		checked, err := resolvePathOptions(schema, options, folders, filepath.EvalSymlinks)
		if err != nil {
			if errLaunchRefused(err, key) != nil {
				m.markRefusedStart(note, found, options, req.Recipe)
			}
			return apitypes.Instance{}, seq, refusedOr(err, key, "check the path settings")
		}
		options = checked
	}
	launch := engine.LaunchRequest{
		Installation: installation,
		Capabilities: capabilities,
		Model:        model.Ref,
		ModelFolders: folders,
		Options:      options,
		BaseEnv:      m.environ(),
		Host:         engineHost,
		Port:         port,
		Key:          key,
		InstanceDir:  dir,
	}
	plan, err := adapter.Plan(ctx, launch)
	if err != nil {
		if errLaunchRefused(err, key) != nil {
			m.markRefusedStart(note, found, options, req.Recipe)
		}
		return apitypes.Instance{}, seq, refusedOr(err, key, "plan the start of the engine")
	}
	if err := engine.CheckPlan(launch, plan); err != nil {
		if errLaunchRefused(err, key) != nil {
			m.markRefusedStart(note, found, options, req.Recipe)
		}
		return apitypes.Instance{}, seq, refusedOr(err, key, "check the plan of the engine")
	}
	// WriteFiles runs also for a plan with no files. It and CheckPlan refuse
	// a plan that was masked or read back from a file, and an engine that
	// started from such a plan would have the mask as its key.
	if err := plan.WriteFiles(dir); err != nil {
		return apitypes.Instance{}, seq, refusedOr(err, key, "write the files of the plan")
	}
	// The fleet keeps its own copy of the key, for the owner only, so a
	// daemon that starts again can reach the engine once it is ready.
	fleetKey, err := writeFleetKey(dir, key)
	if err != nil {
		return apitypes.Instance{}, seq, maskedError{doing: "keep the engine key", err: err, key: key}
	}

	// The old model is unloaded here, after every check of the plan and
	// before the new process starts. Its time is not part of the ready
	// timeout, so it stands before started.
	var replaces *apitypes.InstanceReplaces
	if note.queued != nil {
		if err := m.unloadReplaced(ctx, note.queued, note.evict); err != nil {
			return apitypes.Instance{}, seq, err
		}
		m.mu.Lock()
		replaces = clonePtr(note.queued.snap.Replaces)
		m.mu.Unlock()
	}

	started := m.clock.Now()
	in := &instance{
		id:           id,
		started:      started,
		engineID:     model.Engine,
		adapter:      adapter,
		root:         installation.Root,
		program:      filepath.Base(plan.Executable),
		boot:         m.boot,
		Key:          key,
		Endpoint:     engine.NewEndpoint(engineHost, port, key),
		fromStart:    true,
		stopRule:     plan.Stop,
		readyTimeout: plan.ReadyTimeout,
		options:      options.Clone(),
		basis:        basisOf(found, options),
		onDemand:     note.onDemand,
		comeback:     note.comeback,
		seq:          seq,
		// The log is named for the model, so the logs of one model can be
		// told from the logs of another when old logs are removed.
		logFile: filepath.Join(m.layout.LogsDir(), proc.LogName(model.Ref.ID, started)),
		dir:     dir,
		done:    make(chan struct{}),
		nudge:   make(chan struct{}, 1),
	}
	for _, f := range plan.Files {
		in.files = append(in.files, f.Path)
	}
	in.files = append(in.files, fleetKey)
	in.wakeCtx, in.wake = context.WithCancel(m.ctx)
	undo = append(undo, in.wake)

	// The group lets a stop end the processes that the engine starts, also
	// after its first process has ended (D81). A start that cannot make a
	// group runs without one, and proc logs a warning.
	in.identity, err = m.procs.Start(ctx, proc.Spec{
		Program: plan.Executable,
		Args:    plan.Args,
		Env:     plan.Env,
		Dir:     plan.Dir,
		LogFile: in.logFile,
		Group:   true,
	})
	if err != nil {
		return apitypes.Instance{}, seq, maskedError{doing: "start the engine process", err: err, key: key}
	}

	in.snap = apitypes.Instance{
		ID:                  id,
		Engine:              string(model.Engine),
		EngineName:          adapter.Name(),
		EngineVersion:       installation.Version,
		Model:               model.Ref.ID,
		ModelName:           model.Title,
		ServedName:          model.Ref.Name,
		State:               apitypes.InstanceStarting,
		Port:                port,
		PID:                 in.identity.PID,
		StartedAt:           started.UTC(),
		ReadyTimeoutSeconds: plan.ReadyTimeout.Seconds(),
		ContextLength:       model.Ref.ContextLength,
		Settings:            changedSettings(schema, options),
		SettingSources:      resolved.Sources,
		LeftOut:             resolved.LeftOut,
		CommandLine:         shownCommand(plan, key),
		StartReason:         note.reason,
		Replaces:            replaces,
		Recipe:              cmp.Or(req.Recipe, note.recipe),
	}
	in.snap.ReportsPromptProgress = capabilities.HasFeature(engine.FeaturePromptProgress)

	// The state file names the process before anything shows the instance.
	// A daemon that ends after this save finds the engine at its next start.
	// A daemon that ends between the start of the process and this save
	// leaves an engine that no state file names, and its instance folder:
	// the window is the time of one write of the state file, and no order of
	// the steps closes it. The next daemon removes the folder, with the key
	// file in it, when it starts.
	m.mu.Lock()
	m.pending = in
	m.mu.Unlock()
	// The process ends first, and only then leaves the state file: a daemon
	// that ends in the middle still finds it at its next start. When the
	// end cannot be confirmed, the record and the folder stay.
	undo = append(undo, func() {
		if err := m.endFailedStart(ctx, in); err != nil {
			kept = true
			m.keepFailedStart(in, err)
			return
		}
		m.mu.Lock()
		m.pending = nil
		m.mu.Unlock()
		if err := m.save(); err != nil {
			m.log.Warn("the fleet could not take a failed start out of its state file", "instance", id, "error", err.Error())
		}
	})
	if err := m.save(); err != nil {
		return apitypes.Instance{}, seq, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return apitypes.Instance{}, seq, ErrClosed
	}
	// A cancel after the unload ends the new process: nothing is loaded then.
	if note.queued != nil && note.queued.stopAsked {
		m.mu.Unlock()
		return apitypes.Instance{}, seq, errLoadCanceled
	}
	committed = true
	m.pending = nil
	m.reserved = false
	if note.queued != nil {
		// The queued record gives its place to the instance that now loads.
		m.list = slices.DeleteFunc(m.list, func(x *instance) bool { return x == note.queued })
	}
	m.list = append([]*instance{in}, m.list...)
	m.trimLocked()
	m.queueLocked(in, started, true)
	snap := cloneSnapshot(in.snap)
	m.work.Add(1)
	m.mu.Unlock()

	m.log.InfoContext(ctx, "started an engine", "instance", id, "engine", string(model.Engine),
		"model", model.Ref.ID, "port", port, "pid", in.identity.PID)
	go m.watch(in)
	m.commit()
	return snap, seq, nil
}

// reserve takes the one place for a start and returns the number of the
// start: one more than the start that took the place before. It fails as
// busy while an instance has not ended or another start is under way, and
// when expectSeq is not 0 and another start took the place after the start
// with that number. When evict is not empty, the instance with that ID does
// not make the start busy. The caller calls m.work.Done when its start is
// over.
//
// Lock order: reserve holds m.mu while it asks the prep check. The check takes
// no lock that is held while the fleet is called, so no cycle forms.
//
// queued is the queued instance that this start continues, or nil. While a
// queued load waits, every other start is busy, and the answer names that load.
func (m *Manager) reserve(expectSeq uint64, evict string, queued *instance) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.closed:
		return 0, ErrClosed
	case m.reserved:
		// A queued load that has the place names itself, so a second load can
		// say which load is under way.
		if w := m.queuedLoadLocked(); w != nil && w != queued {
			return 0, errBusy(w.id)
		}
		return 0, errBusy("")
	case expectSeq != 0 && m.startSeq != expectSeq:
		// Another start took the place after the start that this one
		// follows.
		return 0, errBusy("")
	}
	// A conversion needs most of the free memory for as long as it runs, so no
	// engine starts while a prep job is reserved or runs.
	if job, busy := m.prepRunningLocked(); busy {
		return 0, errPrepRunning(job)
	}
	if w := m.queuedLoadLocked(); w != nil && w != queued {
		return 0, errBusy(w.id)
	}
	if active := m.activeLocked(); active != nil && active.id != evict {
		return 0, errBusy(active.id)
	}
	// A second model must not load beside an engine that may still hold
	// its share of the memory.
	for _, in := range m.list {
		if in.stopErr != nil {
			return 0, errUnconfirmed(in.id)
		}
	}
	m.reserved = true
	m.startSeq++
	// Close waits for the starts that are under way. The count goes up
	// under the mutex and before Close sets closed, so Close sees it.
	m.work.Add(1)
	return m.startSeq, nil
}

// newID returns an instance ID that no instance of the list and no instance
// folder has: "i-" and eight random characters.
func (m *Manager) newID() (string, error) {
	raw := make([]byte, idBytes)
	for range idTries {
		if _, err := io.ReadFull(m.random, raw); err != nil {
			return "", fmt.Errorf("make the instance ID: %w", err)
		}
		id := idPrefix + idEncoding.EncodeToString(raw)
		m.mu.Lock()
		taken := m.findLocked(id) != nil
		m.mu.Unlock()
		if taken {
			continue
		}
		if _, err := os.Lstat(filepath.Join(m.layout.InstancesDir(), id)); err == nil {
			continue
		}
		return id, nil
	}
	return "", errors.New("make the instance ID: the random source gives IDs that are taken")
}

// pickPort returns the first port of the range that is free.
func (m *Manager) pickPort() (int, error) {
	for port := m.ports.PortMin; port <= m.ports.PortMax; port++ {
		if m.portFree(port) {
			return port, nil
		}
	}
	return 0, errNoFreePort(m.ports.PortMin, m.ports.PortMax)
}

// newKey makes an engine key: 32 random bytes as base64url text.
func newKey(random io.Reader) (engine.Secret, error) {
	raw := make([]byte, keyBytes)
	if _, err := io.ReadFull(random, raw); err != nil {
		return engine.Secret{}, fmt.Errorf("make the engine key: %w", err)
	}
	return engine.NewSecret(base64.RawURLEncoding.EncodeToString(raw)), nil
}

// refusedOr returns the error of a step that an engine adapter can refuse.
// A refusal with a code of the engine contract is an error for the caller
// to act on. Anything else is a failure of Spork.
func refusedOr(err error, key engine.Secret, doing string) error {
	if refused := errLaunchRefused(err, key); refused != nil {
		return refused
	}
	return maskedError{doing: doing, err: err, key: key}
}

// maskedError is a failure of a step that had the engine key at hand. Its
// text, which reaches the request log, holds the mask in the place of the
// key.
type maskedError struct {
	doing string
	err   error
	key   engine.Secret
}

// Error returns the text of the cause with the key masked.
func (e maskedError) Error() string { return e.doing + ": " + maskText(e.key, e.err.Error()) }

// Unwrap returns the cause.
func (e maskedError) Unwrap() error { return e.err }

// endFailedStart ends the engine process of a start that failed after the
// process came up. The start is not an instance yet, so no watcher ends it.
// It returns why the end of the process cannot be confirmed, or nil.
func (m *Manager) endFailedStart(ctx context.Context, in *instance) error {
	// The caller may have gone away, and that is one reason for a start to
	// fail. The process must end all the same.
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failedStartStopTime)
	defer cancel()
	// No grace time: the engine has done no work that it could lose.
	err := m.procs.Stop(stopCtx, in.identity, proc.StopOptions{Helper: m.helper, FromStart: true})
	if err == nil || errors.Is(err, proc.ErrIdentityMismatch) || m.groupNotChecked(in, err) {
		return nil
	}
	m.log.WarnContext(ctx, "the fleet could not end the engine process of a start that failed; the process may still run",
		"instance", in.id, "pid", in.identity.PID, "error", err.Error())
	return err
}

// keepFailedStart puts the instance of a failed start into the list as
// stopped with the code stop_failed, because its process may still run. The
// record keeps the identity of the process for a later stop, and it blocks
// a new start until a stop confirms the end.
func (m *Manager) keepFailedStart(in *instance, stopErr error) {
	now := m.clock.Now()
	// The texts read the process table, so they are built with no lock held.
	note, text := m.stopFailure(in, in.identity.PID, stopErr)
	failure := m.failure(in, apitypes.FailureStopFailed, nil, note)
	stoppedAt := now.UTC()

	m.mu.Lock()
	m.pending = nil
	in.stopAsked = true
	in.setUnconfirmed(stopErr, text)
	in.snap.State = apitypes.InstanceStopped
	in.snap.StoppedAt = &stoppedAt
	in.snap.Failure = failure
	// No watcher runs for this instance.
	close(in.done)
	m.list = append([]*instance{in}, m.list...)
	m.trimLocked()
	m.queueLocked(in, now, true)
	m.mu.Unlock()
	m.commit()
}

// maxModelFolders is the most folders that one launch request holds. The
// folders are sorted before the cut, so the kept folders do not depend on
// the order of the listing.
const maxModelFolders = 4096

// ModelFolders returns the folders that a path option of a launch request
// may name. A folder is listed when it holds a model, which is when the model
// has a path that resolves to a folder: the model is that folder. A model
// that is a file gives nothing, because its parent may be shared with other
// files. A model with no path, a path that does not resolve, a folder that
// is a root of a file system, and a folder on a UNC share give nothing. A
// mapped network drive is not told apart from a local drive.
// Links are resolved first. The result is absolute and clean, has no
// duplicates, is sorted by its key, and holds at most maxModelFolders
// folders; the cut comes after the sort. It is nil when the listing fails.
//
// The listing reads the disk, so the caller must hold no lock of the fleet.
// The failure is logged with a fixed text and no error: an error of another
// model source could hold a path.
func (m *Manager) ModelFolders(ctx context.Context) []string {
	entries, err := m.models.List(ctx)
	if err != nil {
		m.log.WarnContext(ctx, "the fleet could not list the models, so no path option can match a folder")
		return nil
	}
	folders, cut := modelFoldersOf(entries, maxModelFolders)
	if cut > 0 {
		m.log.WarnContext(ctx, "the fleet cut the model folders to the limit", "limit", maxModelFolders, "cut", cut)
	}
	return folders
}

// modelFoldersOf returns the folder of each model that has one, without
// duplicates, sorted by key. It keeps at most limit of them and returns the
// number that it cut.
func modelFoldersOf(entries []ModelEntry, limit int) ([]string, int) {
	seen := make(map[string]bool, len(entries))
	var folders []string
	for _, e := range entries {
		dir, ok := folderOf(e.Ref.Path)
		if !ok {
			continue
		}
		key := engine.FoldPath(dir)
		if seen[key] {
			continue
		}
		seen[key] = true
		folders = append(folders, dir)
	}
	slices.SortFunc(folders, func(a, b string) int {
		return strings.Compare(engine.FoldPath(a), engine.FoldPath(b))
	})
	cut := 0
	if len(folders) > limit {
		cut = len(folders) - limit
		folders = folders[:limit]
	}
	return folders, cut
}

// folderOf returns the folder of a model at p, when p is a folder. Links are
// resolved first. It reports false for an empty path, a path that cannot be
// resolved, a path that is not a folder, a root of a file system, and a
// folder that engine.CheckPath refuses.
func folderOf(p string) (string, bool) {
	if p == "" {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", false
	}
	dir := filepath.Clean(abs)
	if filepath.Dir(dir) == dir || engine.CheckPath(dir) != nil {
		return "", false
	}
	return dir, true
}

// pathOptionKeys returns the keys of the options that hold a path: a path
// setting, and a JSON setting with a path field. The keys are sorted.
func pathOptionKeys(schema engine.Schema, options engine.Options) []string {
	var keys []string
	for _, key := range options.Keys() {
		st, ok := schema.Lookup(key)
		if !ok {
			continue
		}
		if st.Type == engine.TypePath || (st.Type == engine.TypeJSON && st.JSON != nil && hasPathField(*st.JSON)) {
			keys = append(keys, key)
		}
	}
	return keys
}

// hasPathField reports whether a JSON spec has a field that holds a path.
func hasPathField(spec engine.JSONSpec) bool {
	for _, f := range spec.Fields {
		if f.Type == engine.JSONPath {
			return true
		}
	}
	return false
}

// resolvePathOptions checks each path value of the options against the
// folders. It returns the options with each path written as the resolved
// text, so the plan reads the folder that was checked. A path that does not
// resolve, or that resolves outside the folders, is refused with the code
// option_path_refused and its key. The message names neither the value nor
// a folder, and the file-system error is left out.
func resolvePathOptions(schema engine.Schema, options engine.Options, folders []string, resolve resolveFunc) (engine.Options, error) {
	out := options.Clone()
	for _, key := range pathOptionKeys(schema, options) {
		st, _ := schema.Lookup(key)
		text, ok := options[key].AsString()
		if !ok {
			continue
		}
		if st.Type == engine.TypePath {
			resolved, inside := resolveInside(text, folders, resolve)
			if !inside {
				return nil, errPathOutside(key)
			}
			out[key] = engine.String(resolved)
			continue
		}
		written, err := resolveJSONPaths(*st.JSON, text, folders, resolve)
		switch {
		case errors.Is(err, errUnparsedJSON):
			continue
		case errors.Is(err, errNotInFolders):
			return nil, errPathOutside(key)
		case err != nil:
			return nil, fmt.Errorf("resolve the path fields of %q: %w", key, err)
		}
		if written != "" {
			out[key] = engine.String(written)
		}
	}
	return out, nil
}

// errUnparsedJSON says that a JSON value does not parse. The plan refuses such
// a value with its own code, so the path check leaves it to the plan.
var errUnparsedJSON = errors.New("the JSON value does not parse")

// errNotInFolders says that a path is not one of the model folders. The caller
// turns it into the refusal of its setting.
var errNotInFolders = errors.New("the path is not in a model folder")

// resolveJSONPaths checks the path fields of one JSON value and returns the
// value with each path resolved. It returns "" when the value holds no path
// field to change. It returns errUnparsedJSON for a value that does not parse,
// and errNotInFolders for a path that is not in a folder.
func resolveJSONPaths(spec engine.JSONSpec, text string, folders []string, resolve resolveFunc) (string, error) {
	canonical, err := spec.Canonical(text)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errUnparsedJSON, err)
	}
	dec := json.NewDecoder(strings.NewReader(canonical))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return "", fmt.Errorf("%w: %w", errUnparsedJSON, err)
	}
	changed := false
	for _, f := range spec.Fields {
		if f.Type != engine.JSONPath {
			continue
		}
		value, ok := obj[f.Key].(string)
		if !ok {
			continue
		}
		resolved, inside := resolveInside(value, folders, resolve)
		if !inside {
			return "", errNotInFolders
		}
		obj[f.Key] = resolved
		changed = true
	}
	if !changed {
		return "", nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return "", fmt.Errorf("write the resolved JSON: %w", err)
	}
	return strings.TrimSpace(buf.String()), nil
}

// resolveFunc resolves the links of a path. The fleet passes
// filepath.EvalSymlinks, and a test passes a function that fails when it is
// called, to show that a path was refused before the file system was asked.
type resolveFunc func(string) (string, error)

// resolveInside reports whether a path is one of the folders or lies inside
// one. The text is checked first with engine.CheckPath, so a network share, a
// device, a relative path or a path with a .. part is refused from its text
// alone, and the file system is not asked about it. The resolve step runs
// only for a path that passes that check.
func resolveInside(text string, folders []string, resolve resolveFunc) (string, bool) {
	if engine.CheckPath(text) != nil {
		return "", false
	}
	resolved, err := resolve(text)
	if err != nil {
		return "", false
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", false
	}
	abs = filepath.Clean(abs)
	if !engine.PathWithin(abs, folders) {
		return "", false
	}
	return abs, true
}

// errPathOutside is the refusal of a path that is not a model folder. Every
// path refusal has this one text, so a refusal reveals nothing about the
// disk.
func errPathOutside(key string) error {
	return engine.NewError(engine.CodeOptionPathRefused, key,
		"the folder is not a model folder of the library")
}

// folderFor returns the folder list of the start: the folders when one of the
// options holds a path, and nil otherwise. A start with no path value does
// not read the library a second time.
func (m *Manager) folderFor(ctx context.Context, schema engine.Schema, options engine.Options) []string {
	if len(pathOptionKeys(schema, options)) == 0 {
		return nil
	}
	return m.ModelFolders(ctx)
}

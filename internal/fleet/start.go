package fleet

import (
	"context"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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
// ended, Start fails with the code busy.
//
// A step that fails undoes the steps before it. A failed Start leaves no
// process, no key file and no instance.
func (m *Manager) Start(ctx context.Context, req StartRequest) (apitypes.Instance, error) {
	snap, _, err := m.start(ctx, req, startNote{})
	return snap, err
}

// start is Start with what the fleet knows about the start beyond its
// request. It also returns the number of the start among the starts that
// took the place, or 0 when it failed before it took the place.
func (m *Manager) start(ctx context.Context, req StartRequest, note startNote) (apitypes.Instance, uint64, error) {
	found, err := m.resolve(ctx, req.Model)
	if err != nil {
		return apitypes.Instance{}, 0, err
	}
	model, adapter, installation, capabilities := found.model, found.adapter, found.installation, found.capabilities

	seq, err := m.reserve(note.expectSeq)
	if err != nil {
		return apitypes.Instance{}, 0, err
	}
	defer m.work.Done()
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
		m.mu.Lock()
		m.reserved = false
		m.mu.Unlock()
	}()

	id, err := m.newID()
	if err != nil {
		return apitypes.Instance{}, seq, err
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
	// gets no proposal.
	var proposed []recipe.Proposal
	if len(requested) == 0 && !note.exact {
		proposed = m.startProposals(ctx, found, schema, saved)
	}
	resolved := launchOptions(requested, saved, proposed, schema, model.Ref.ContextLength)
	options := resolved.Options
	if len(resolved.LeftOut) > 0 {
		m.log.InfoContext(ctx, "the start leaves out saved launch settings that the engine does not take",
			"model", model.Ref.ID, "keys", problemKeys(resolved.LeftOut))
	}
	// The folders come from the source at the start, and no lock is held
	// here: the reservation keeps other starts out.
	folders := m.ModelFolders(ctx)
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
			m.markRefusedStart(note, found, options)
		}
		return apitypes.Instance{}, seq, refusedOr(err, key, "plan the start of the engine")
	}
	if err := engine.CheckPlan(launch, plan); err != nil {
		if errLaunchRefused(err, key) != nil {
			m.markRefusedStart(note, found, options)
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

	started := m.clock.Now()
	in := &instance{
		id:           id,
		started:      started,
		engineID:     model.Engine,
		adapter:      adapter,
		root:         installation.Root,
		program:      filepath.Base(plan.Executable),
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
	}
	for _, f := range plan.Files {
		in.files = append(in.files, f.Path)
	}
	in.files = append(in.files, fleetKey)
	in.wakeCtx, in.wake = context.WithCancel(m.ctx)
	undo = append(undo, in.wake)

	in.identity, err = m.procs.Start(ctx, proc.Spec{
		Program: plan.Executable,
		Args:    plan.Args,
		Env:     plan.Env,
		Dir:     plan.Dir,
		LogFile: in.logFile,
	})
	if err != nil {
		return apitypes.Instance{}, seq, fmt.Errorf("start the engine process: %w", err)
	}

	in.snap = apitypes.Instance{
		ID:                  id,
		Engine:              string(model.Engine),
		EngineName:          adapter.Name(),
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
	}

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
	committed = true
	m.pending = nil
	m.reserved = false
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
// with that number. The caller calls m.work.Done when its start is over.
func (m *Manager) reserve(expectSeq uint64) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.closed:
		return 0, ErrClosed
	case m.reserved:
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
	if active := m.activeLocked(); active != nil {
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
	if err == nil || errors.Is(err, proc.ErrIdentityMismatch) {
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
	failure := m.failure(in, apitypes.FailureStopFailed, nil, maskText(in.Key, stopFailedMessage(in.identity.PID, stopErr)))
	stoppedAt := now.UTC()

	m.mu.Lock()
	m.pending = nil
	in.stopAsked = true
	in.stopErr = stopErr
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

// maxModelFolders is the most folders that one launch request holds. A
// library with more folders keeps the first ones in its order and cuts the
// rest.
const maxModelFolders = 4096

// ModelFolders returns the folders that the path options of a launch request
// may name: the folder of each model that the source lists, with its links
// resolved. A model that is a file gives its parent folder; a model that is
// a folder gives that folder. A model with no path, a path that does not
// resolve, and a root of a file system give nothing. The list has no
// duplicates, is in a stable order, and holds at most 4,096 folders. It is
// empty when the listing fails, and the failure is logged. It reads the disk,
// so the caller holds no lock of the fleet. A path option is
// checked against this list, both when a start is planned and in any caller
// that asks for the rule.
func (m *Manager) ModelFolders(ctx context.Context) []string {
	entries, err := m.models.List(ctx)
	if err != nil {
		m.log.WarnContext(ctx, "the fleet could not list the models for a start; its path options are refused",
			"error", err.Error())
		return nil
	}
	folders, cut := modelFoldersOf(entries, maxModelFolders)
	if cut > 0 {
		m.log.WarnContext(ctx, "the fleet cut the model folders of a start to the limit",
			"limit", maxModelFolders, "cut", cut)
	}
	return folders
}

// modelFoldersOf returns the folder of each model that has one. It drops a
// folder that another model already gave, and it keeps at most limit folders
// in the order of the entries. It returns the number of folders that it cut,
// and sorts the folders it keeps by their key.
func modelFoldersOf(entries []ModelEntry, limit int) ([]string, int) {
	seen := make(map[string]bool, len(entries))
	var folders []string
	for _, e := range entries {
		dir, ok := folderOf(e.Ref.Path)
		if !ok {
			continue
		}
		key := folderKey(dir)
		if seen[key] {
			continue
		}
		seen[key] = true
		folders = append(folders, dir)
	}
	cut := 0
	if len(folders) > limit {
		cut = len(folders) - limit
		folders = folders[:limit]
	}
	slices.SortFunc(folders, func(a, b string) int {
		return strings.Compare(folderKey(a), folderKey(b))
	})
	return folders, cut
}

// folderOf returns the folder that holds the model at p: p itself when p is a
// folder, and the folder of p when p is a file. Links are resolved first, so
// a link to a file in another folder names that folder. It reports false for
// an empty path, a path that cannot be resolved, and a folder that is a root
// of a file system or that engine.CheckPath refuses. A path option could
// never match such a folder, and a root would match the whole disk.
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
	if err != nil {
		return "", false
	}
	dir := abs
	if !info.IsDir() {
		dir = filepath.Dir(abs)
	}
	dir = filepath.Clean(dir)
	if filepath.Dir(dir) == dir || engine.CheckPath(dir) != nil {
		return "", false
	}
	return dir, true
}

// folderKey returns the text by which two folders are compared. On Windows
// the ASCII letters fold to lower case, as engine.PathWithin folds them. On
// other systems a folder is its own key.
func folderKey(dir string) string {
	if runtime.GOOS != "windows" {
		return dir
	}
	b := []byte(dir)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

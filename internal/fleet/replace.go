package fleet

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

const (
	// replacePoll is how often a queued load reads the requests in flight of
	// the replaced model.
	replacePoll = 250 * time.Millisecond
	// replaceWaitMax is how long a queued load waits for the replies of the
	// model that it replaces.
	replaceWaitMax = apitypes.ReplaceWaitMaxSeconds * time.Second
)

// errLoadCanceled ends a queued load that somebody canceled, or that the
// Manager stopped on purpose. Nothing was unloaded for it, or the unload had
// ended already.
var errLoadCanceled = errors.New("the load was canceled")

// startReplacing is Start for a request that names the loaded instance in
// Replace. It runs every check of the request before anything waits, and it
// answers with an instance in the state queued. The load then runs in the
// background: see runQueued.
//
// The steps are, in this order. Nothing is touched before step 5.
//
//  1. Resolve the model, refuse a draft, and run the architecture check.
//  2. Check the options and the path options.
//  3. Check the place: nothing else may load, and the active instance must
//     be the one that is named and ready. Without an active instance the
//     request is a plain start.
//  4. Check the fit.
//  5. Under m.mu, repeat step 3 and queue the instance. Then hold the old
//     instance in the gateway, and answer.
//
// Lock order: startReplacing takes m.mu only in step 3 and step 5. It calls
// the fleet's own checks and the gateway hold with no lock held.
func (m *Manager) startReplacing(ctx context.Context, req StartRequest) (apitypes.Instance, error) {
	found, err := m.resolve(ctx, req.Model)
	if err != nil {
		return apitypes.Instance{}, err
	}
	if found.model.Kind.IsDraft() {
		return apitypes.Instance{}, errModelIsDraft(req.Model)
	}
	// The saved settings are checked before the running model is held or
	// drained: a replacement that cannot read them stops nothing.
	if err := m.saved.known(); err != nil {
		return apitypes.Instance{}, err
	}
	// A recipe that the model does not have stops nothing, as for a plain start.
	if _, err := m.recipeOptions(found.model.Ref.ID, req.Recipe); err != nil {
		return apitypes.Instance{}, err
	}
	if !req.IgnoreUnsupported {
		if u := m.checkSupport(ctx, found); u != nil {
			return apitypes.Instance{}, errModelNotSupported(req.Model, u)
		}
	}
	if err := m.checkReplaceOptions(ctx, found, req); err != nil {
		return apitypes.Instance{}, err
	}
	m.mu.Lock()
	active, err := m.replaceableLocked(req)
	m.mu.Unlock()
	switch {
	case err != nil:
		return apitypes.Instance{}, err
	case active == nil:
		return m.plainReplacement(ctx, req)
	}
	if err := m.checkReplaceFit(ctx, req); err != nil {
		return apitypes.Instance{}, err
	}

	// The ID is made before the lock: newID takes m.mu itself.
	id, err := m.newID()
	if err != nil {
		return apitypes.Instance{}, err
	}
	now := m.clock.Now()

	m.mu.Lock()
	active, err = m.replaceableLocked(req)
	if err != nil {
		m.mu.Unlock()
		return apitypes.Instance{}, err
	}
	if active == nil {
		m.mu.Unlock()
		return m.plainReplacement(ctx, req)
	}
	w := &instance{
		id:       id,
		started:  now,
		engineID: found.model.Engine,
		adapter:  found.adapter,
		root:     found.installation.Root,
		queued:   true,
		done:     make(chan struct{}),
	}
	w.wakeCtx, w.wake = context.WithCancel(m.ctx)
	w.snap = apitypes.Instance{
		ID:             id,
		Engine:         string(found.model.Engine),
		EngineName:     found.adapter.Name(),
		EngineVersion:  found.installation.Version,
		Model:          found.model.Ref.ID,
		ModelName:      found.model.Title,
		ServedName:     found.model.Ref.Name,
		State:          apitypes.InstanceQueued,
		StartedAt:      now.UTC(),
		ContextLength:  found.model.Ref.ContextLength,
		Settings:       map[string]any{},
		SettingSources: map[string]string{},
		LeftOut:        []apitypes.LaunchProblem{},
		Replaces: &apitypes.InstanceReplaces{
			Instance:  active.id,
			Model:     active.snap.Model,
			ModelName: active.snap.ModelName,
			Unload:    apitypes.ReplaceUnloadNotStarted,
		},
		Recipe: req.Recipe,
	}
	m.list = append([]*instance{w}, m.list...)
	m.queueLocked(w, now, true)
	m.work.Add(1)
	snap := cloneSnapshot(w.snap)
	m.mu.Unlock()

	// The gateway holds the old instance before the load counts its requests,
	// and it takes no request for it from now on. The hold is taken with no
	// lock of the fleet held.
	release := m.hold(req.Replace)
	m.commit()
	go m.runQueued(w, req, release)
	return snap, nil
}

// plainReplacement starts the model as a plain start, when no instance is
// loaded to replace. The request keeps no replacement flags.
func (m *Manager) plainReplacement(ctx context.Context, req StartRequest) (apitypes.Instance, error) {
	req.Replace = ""
	req.ReplacePinned = false
	snap, _, err := m.start(ctx, req, startNote{})
	return snap, err
}

// checkReplaceOptions checks the options of a replacement before it waits:
// the values against the settings of the engine, and the path values against
// the model folders. The errors are those of SaveSettings and of the start.
// The launch settings of a replacement are the ones of a plain start, so the
// plan of the engine runs later, after the wait.
func (m *Manager) checkReplaceOptions(ctx context.Context, found launchTarget, req StartRequest) error {
	schema := found.adapter.Schema(found.capabilities)
	parsed, err := engine.OptionsFrom(req.Options)
	if err != nil {
		return refusedOr(err, engine.Secret{}, "read the launch settings")
	}
	if err := schema.Validate(parsed); err != nil {
		return errSettingsInvalid(err)
	}
	if len(pathOptionKeys(schema, parsed)) > 0 {
		folders := m.folderFor(ctx, schema, parsed)
		if _, err := resolvePathOptions(schema, parsed, folders, filepath.EvalSymlinks); err != nil {
			return refusedOr(err, engine.Secret{}, "check the path settings")
		}
	}
	return nil
}

// replaceableLocked checks the place for a replacement, and returns the
// loaded instance that the request replaces. It returns nil and no error when
// no instance is loaded: the request is then a plain start. The caller holds
// m.mu.
//
// The order of the checks is the order of the answers. A queued load that
// waits is busy for every other request, and it has the place first.
func (m *Manager) replaceableLocked(req StartRequest) (*instance, error) {
	// A stop has begun: no replacement starts after it, so the stop ends with
	// the loaded model still in place.
	if m.closed || m.refusingReplace {
		return nil, ErrClosed
	}
	// A queued load under way names itself: the reservation it holds is that
	// load's, so the answer carries its ID.
	if w := m.queuedLoadLocked(); w != nil {
		return nil, errBusy(w.id)
	}
	if m.reserved {
		return nil, errBusy("")
	}
	if job, busy := m.prepRunningLocked(); busy {
		return nil, errPrepRunning(job)
	}
	for _, in := range m.list {
		if in.stopErr != nil {
			return nil, errUnconfirmed(in.id)
		}
	}
	active := m.activeLocked()
	if active == nil {
		return nil, nil
	}
	switch {
	case active.id != req.Replace, active.snap.State != apitypes.InstanceReady, active.stopAsked:
		return nil, errBusy(active.id)
	case m.pinnedLocked(active.snap.Model) && !req.ReplacePinned:
		return nil, errReplacePinned(active.id, active.snap.Model)
	}
	return active, nil
}

// checkReplaceFit refuses a replacement whose model does not fit with the
// launch settings. The verdict must say will_not_fit for the refusal. A
// verdict that is tight, and the absence of one, pass. A fit check that
// fails for another reason is logged, and the load goes on without it, as a
// plain start does. The caller holds no lock.
func (m *Manager) checkReplaceFit(ctx context.Context, req StartRequest) error {
	if m.fitCoef == nil {
		return nil
	}
	answer, err := m.fitLoad(ctx, req.Model, req.Recipe, req.Options)
	if err != nil {
		switch CodeOf(err) {
		case apitypes.CodeOptionValueInvalid, apitypes.CodeModelNotFound, apitypes.CodeRecipeNotFound:
			return err
		}
		m.log.WarnContext(ctx, "the fleet could not check the fit of a replacement; the load goes on without the check",
			"model", req.Model, "error", err.Error())
		return nil
	}
	if v := answer.Verdict; v != nil && v.Label == apitypes.FitLabelWillNotFit {
		return errWontFit(req.Model, *v, answer.Shown)
	}
	return nil
}

// runQueued runs a queued load in the background. It waits for the replies of
// the replaced instance, then starts the model under the ID of the queued
// instance. release ends the hold of the gateway. It is called once, in a
// goroutine that the Manager counts in m.work.
//
// The hold ends in every case: when the load fails, the replaced model takes
// requests again before the failure is published.
func (m *Manager) runQueued(w *instance, req StartRequest, release func()) {
	defer m.work.Done()
	defer close(w.done)
	defer release()
	evict, err := m.waitForReplies(w)
	if err == nil {
		plain := StartRequest{Model: req.Model, Options: req.Options, IgnoreUnsupported: req.IgnoreUnsupported, Recipe: req.Recipe}
		_, _, err = m.start(m.ctx, plain, startNote{evict: evict, queued: w})
	}
	if err != nil {
		release()
		m.endQueued(w, err)
	}
}

// waitForReplies waits until the replaced instance answers no request, or has
// ended, or is stopping. It returns the ID of the instance that the unload has
// to stop, or "" when there is none. It returns errLoadCanceled when the load
// is canceled, and errRepliesRunning when the bound passes first.
//
// Every read of the state is made under m.mu. The count of the requests is
// read with m.mu released, as the fleet calls the gateway for it.
func (m *Manager) waitForReplies(w *instance) (string, error) {
	for {
		m.mu.Lock()
		if w.stopAsked || m.closed {
			m.mu.Unlock()
			return "", errLoadCanceled
		}
		old := m.findLocked(w.snap.Replaces.Instance)
		if old == nil || !isActive(old.snap.State) {
			m.mu.Unlock()
			return "", nil
		}
		if old.stopAsked {
			// A person or Close is stopping the old instance. Wait for its end,
			// or for a cancel, then look again.
			done := old.done
			m.mu.Unlock()
			select {
			case <-done:
			case <-w.wakeCtx.Done():
			}
			continue
		}
		id := old.id
		m.mu.Unlock()

		n := m.inFlight(id)
		if n == 0 {
			return id, nil
		}
		if m.clock.Now().Sub(w.started) >= replaceWaitMax {
			return "", errRepliesRunning(n)
		}
		// The sleep ends early on a cancel. The loop reads the cancel next.
		_ = m.clock.Sleep(w.wakeCtx, replacePoll)
	}
}

// unloadReplaced unloads the replaced instance for a queued load, and it is
// the point of no return of the load. A cancel before it unloads nothing. After
// the mark, CancelLoad changes nothing, and the new model loads. A stop through
// requestStop after the mark still ends the load, and then no model is loaded.
// The caller holds no lock.
//
// One critical section holds the check of the cancel and the mark that the
// unload starts. So a cancel either comes first, and nothing is unloaded, or
// it comes after the mark, and the unload finishes.
func (m *Manager) unloadReplaced(ctx context.Context, w *instance, evict string) error {
	m.mu.Lock()
	if w.stopAsked || m.closed {
		m.mu.Unlock()
		return errLoadCanceled
	}
	unloading := false
	if old := m.findLocked(evict); evict != "" && old != nil && isActive(old.snap.State) && !old.stopAsked {
		unloading = true
		w.snap.Replaces.Unload = apitypes.ReplaceUnloadStarted
		m.queueLocked(w, m.clock.Now(), false)
	}
	m.mu.Unlock()
	m.flush()

	if evict != "" {
		if err := m.stopFor(ctx, evict, ""); err != nil {
			if m.stuck(evict) {
				return errUnconfirmed(evict)
			}
			return err
		}
	}

	m.mu.Lock()
	if unloading {
		w.snap.Replaces.Unload = apitypes.ReplaceUnloadDone
		m.queueLocked(w, m.clock.Now(), false)
	}
	canceled := w.stopAsked || m.closed
	m.mu.Unlock()
	m.flush()
	if canceled {
		return errLoadCanceled
	}
	return nil
}

// endQueued ends a queued load that did not start. A cancel and the close of
// the Manager end it without a failure. Any other error ends it as failed,
// with the code of the error and its message. It publishes the end as a
// durable event, after the state file has been saved.
//
// A start that failed after its process came up may have kept a record with
// the same ID: see keepFailedStart. Then the queued record goes away, and
// nothing is published.
func (m *Manager) endQueued(w *instance, cause error) {
	now := m.clock.Now()
	stoppedAt := now.UTC()

	m.mu.Lock()
	for _, other := range m.list {
		if other != w && other.snap.ID == w.id {
			m.list = slices.DeleteFunc(m.list, func(x *instance) bool { return x == w })
			m.mu.Unlock()
			return
		}
	}
	w.snap.StoppedAt = &stoppedAt
	w.snap.State = apitypes.InstanceStopped
	failed := !endedByCancel(cause, w)
	var unload apitypes.ReplaceUnload
	if w.snap.Replaces != nil {
		unload = w.snap.Replaces.Unload
	}
	if failed {
		w.snap.State = apitypes.InstanceFailed
		w.snap.Failure = queuedFailure(cause)
	}
	m.queueLocked(w, now, true)
	m.trimLocked()
	m.mu.Unlock()
	// The cause goes to the log, because the answer of the failure names it
	// only in words for people. The cause holds no key: the errors of a start
	// are masked where they are made.
	if failed {
		m.log.Warn("a queued load failed; the answer of the instance names the cause",
			"instance", w.id, "model", w.snap.Model, "unload", string(unload), "error", cause.Error())
	}
	m.commit()
}

// endedByCancel reports whether a queued load ended by a cancel or by the
// close of the Manager, so that no failure is due.
func endedByCancel(cause error, w *instance) bool {
	switch {
	case w.stopAsked:
		return true
	case errors.Is(cause, errLoadCanceled), errors.Is(cause, ErrClosed):
		return true
	case errors.Is(cause, context.Canceled), errors.Is(cause, context.DeadlineExceeded):
		return true
	}
	return false
}

// queuedFailure is the failure of a queued load that could not start. Its
// code is the code of the refused start, such as launch_refused or
// no_free_port. The message holds no log line and no key.
func queuedFailure(cause error) *apitypes.InstanceFailure {
	failure := &apitypes.InstanceFailure{
		Code:    apitypes.FailureLoadFailed,
		Message: "Spork could not start the engine.",
		LogTail: []string{},
	}
	var e *Error
	if errors.As(cause, &e) {
		if code := CodeOf(cause); code != "" {
			failure.Code = code
		}
		if e.Message != "" {
			failure.Message = e.Message
		}
		if advice, ok := e.Detail["advice"].(*apitypes.FailureAdvice); ok {
			failure.Advice = advice
		}
	}
	return failure
}

// CancelLoad cancels a load that is still queued and whose unload of the
// replaced model has not started. It returns the instance in the state
// stopping. It changes nothing for any other instance, and returns it as it
// is. The check and the mark are one critical section, and unloadReplaced marks
// the unload under the same mutex. So a cancel either comes before the unload,
// or stops nothing.
func (m *Manager) CancelLoad(id string) (apitypes.Instance, error) {
	now := m.clock.Now()
	m.mu.Lock()
	in := m.findLocked(id)
	if in == nil {
		m.mu.Unlock()
		return apitypes.Instance{}, errInstanceNotFound(id)
	}
	if !in.queued || !isActive(in.snap.State) || in.stopAsked {
		snap := cloneSnapshot(in.snap)
		m.mu.Unlock()
		return snap, nil
	}
	if m.closed {
		m.mu.Unlock()
		return apitypes.Instance{}, ErrClosed
	}
	if r := in.snap.Replaces; r != nil && r.Unload != apitypes.ReplaceUnloadNotStarted {
		// The unload cannot be taken back. A cancel now would leave no model
		// loaded, so the load goes on.
		snap := cloneSnapshot(in.snap)
		m.mu.Unlock()
		return snap, nil
	}
	m.markStopLocked(in, now)
	snap := cloneSnapshot(in.snap)
	// Close must not return before the save below, as in requestStop.
	m.work.Add(1)
	m.mu.Unlock()
	defer m.work.Done()

	m.log.Info("a stop of an instance was asked for", "instance", id)
	m.commit()
	in.wake()
	return snap, nil
}

// CancelQueued asks for the stop of the queued load, if one waits. It does not
// wait for the stop. The daemon calls it first when it stops, so the end of
// the last reply does not start a load while the daemon ends.
func (m *Manager) CancelQueued() {
	m.mu.Lock()
	// Every replacement after this point is refused: see replaceableLocked.
	m.refusingReplace = true
	w := m.queuedLoadLocked()
	m.mu.Unlock()
	if w == nil {
		return
	}
	// A queued load that has ended in the meantime is not an error here.
	_, _, _, _ = m.requestStop(w.id, "")
}

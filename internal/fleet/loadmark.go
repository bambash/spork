package fleet

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

const (
	// markLimit is the largest number of failed loads that the fleet
	// remembers. The oldest one leaves first.
	markLimit = 256
	// markAge is how long the fleet remembers a failed load on demand of every
	// class except out_of_memory. After it, a load on demand of the model tries
	// again.
	markAge = 15 * time.Minute
	// memoryMarkAge is markAge for a load that ran out of memory. Another
	// program can hold that memory, and its end changes nothing in the basis
	// of the load, so the fleet tries again sooner (D1697).
	memoryMarkAge = 5 * time.Minute
)

// LoadError is the error of a load on demand whose engine failed before the
// model was ready, or that the fleet did not try because the same load
// failed a short time before. Ready, Swap and CheckLoad return it. Every
// field is safe to show to a client of the gateway: none holds a path, a
// host name or a line of the engine log.
type LoadError struct {
	// Model is the ID of the model.
	Model string
	// Class is why the engine ended, as InstanceFailure.Class gives it.
	Class string
	// Code is the failure code, as InstanceFailure.Code gives it.
	Code string
	// Reason is one sentence for people. loadReason builds it from Class
	// and Code alone.
	Reason string
	// FailedAt is when the load failed, in UTC.
	FailedAt time.Time
	// Marked says that the fleet started and stopped nothing: the last load
	// on demand of the model failed at FailedAt, and nothing that the load
	// depends on has changed since. A refusal for an unconfirmed stop is
	// marked too: it stands until an unload works.
	Marked bool
	// RetryAfter is the time until the fleet tries the load again. It is set
	// only on a marked load that ran out of memory, and it is 0 otherwise.
	RetryAfter time.Duration
}

// Error says what failed, for the log.
func (e *LoadError) Error() string {
	if e.Class == unconfirmedLoadClass {
		return fmt.Sprintf("the load of the model %s was refused: the end of an earlier engine is not confirmed", e.Model)
	}
	if e.Marked {
		return fmt.Sprintf("the last load of the model %s failed at %s with the code %s and the class %s, and nothing has changed since",
			e.Model, e.FailedAt.Format(time.RFC3339), e.Code, e.Class)
	}
	return fmt.Sprintf("the load of the model %s failed with the code %s and the class %s", e.Model, e.Code, e.Class)
}

// unconfirmedLoadClass is the failure class of a load on demand that is refused
// while the end of an earlier engine is not confirmed.
const unconfirmedLoadClass = "stop_unconfirmed"

// unconfirmedLoadError is the error of that load. It is marked: the same load is
// refused until a stop works. It has no time, because no load ran.
func unconfirmedLoadError(modelID string) *LoadError {
	return &LoadError{
		Model:  modelID,
		Class:  unconfirmedLoadClass,
		Code:   apitypes.FailureStopFailed,
		Reason: "Spork could not confirm that the engine of an earlier model has ended.",
		Marked: true,
	}
}

// prepLoadClass is the failure class of a load on demand that a prep job stops.
const prepLoadClass = "prep_running"

// prepLoadError is the error of a load on demand while a prep job is reserved
// or runs. It is not marked: the fleet remembers nothing, so the next request
// asks again once the job has ended.
func prepLoadError(modelID string, now time.Time) *LoadError {
	return &LoadError{
		Model:    modelID,
		Class:    prepLoadClass,
		Code:     apitypes.CodePrepJobRunning,
		Reason:   prepRunningMessage,
		FailedAt: now.UTC(),
	}
}

// loadErrorOf returns the LoadError of an instance that has ended with a
// failure. snap.Failure must not be nil.
func loadErrorOf(snap apitypes.Instance) *LoadError {
	var at time.Time
	if snap.StoppedAt != nil {
		at = snap.StoppedAt.UTC()
	}
	return &LoadError{
		Model:    snap.Model,
		Class:    snap.Failure.Class,
		Code:     snap.Failure.Code,
		Reason:   loadReason(snap.Failure.Code, snap.Failure.Class),
		FailedAt: at,
	}
}

// loadReason returns one sentence about a failed load. It is built from the
// class and the code alone, so it names no path, no host and no line of the
// engine log, and a client of the gateway may read it.
func loadReason(code, class string) string {
	switch engine.ExitClass(class) {
	case engine.ExitRefusedSetting:
		return "The engine refused the model or its launch settings, so the same load fails again."
	case engine.ExitOutOfMemory:
		return "The engine ran out of memory while it loaded the model."
	case engine.ExitMissingLibrary:
		return "The engine could not load a library that it needs."
	case engine.ExitPortInUse:
		return "The port of the engine was in use."
	case engine.ExitCrash:
		return "The engine crashed while it loaded the model."
	}
	switch code {
	case apitypes.FailureLoadFailed:
		return "The engine reported that the load failed."
	case apitypes.FailureReadyTimeout:
		return "The model was not ready within the time that the engine gets for a load."
	}
	return "The engine ended before the model was ready."
}

// marksLoad reports whether a failed load fails again when nothing changes,
// so that the fleet remembers it. That is a load whose engine ended, or
// reported that the load failed, before the model was ready. The caller
// checks that the model was never ready. A readiness timeout can pass on the
// next try, and Spork picks another port after a port that was in use. A
// stop never marks: an instance that somebody stopped ends as stopped.
func marksLoad(failure *apitypes.InstanceFailure) bool {
	if failure == nil || failure.Class == string(engine.ExitPortInUse) {
		return false
	}
	return failure.Code == apitypes.FailureEngineExited || failure.Code == apitypes.FailureLoadFailed
}

// loadBasis is what a load depends on: the model files as the model source
// last saw them, the copy of the engine, and the launch settings that the
// start sends. Two loads with the same basis fail in the same way.
type loadBasis struct {
	stamp      string
	size       int64
	engineID   engine.ID
	executable string
	version    string
	options    engine.Options
}

// basisOf returns the basis of a load of the model that resolve found, with
// the launch settings that the start sends.
func basisOf(found launchTarget, options engine.Options) loadBasis {
	return loadBasis{
		stamp:      found.model.Stamp,
		size:       found.model.SizeBytes,
		engineID:   found.model.Engine,
		executable: found.installation.Executable,
		version:    found.installation.Version,
		options:    options.Clone(),
	}
}

// same reports whether two loads have the same basis.
func (b loadBasis) same(o loadBasis) bool {
	return b.stamp == o.stamp && b.size == o.size && b.engineID == o.engineID &&
		b.executable == o.executable && b.version == o.version && maps.Equal(b.options, o.options)
}

// loadMark is one failed load on demand that the fleet remembers.
type loadMark struct {
	// basis is what the failed load depended on.
	basis loadBasis
	// failure is the failure of the load. Its Marked field is false.
	failure LoadError
}

// markLocked remembers the failed load of a model with a recipe. The key
// holds the recipe, so two recipes of one model have two marks. When the fleet
// holds markLimit marks already, the one that failed first leaves. The caller
// holds the mutex.
func (m *Manager) markLocked(key Want, mark loadMark) {
	if _, ok := m.marks[key]; !ok && len(m.marks) >= markLimit {
		var oldest Want
		found := false
		for id, other := range m.marks {
			if !found || other.failure.FailedAt.Before(m.marks[oldest].failure.FailedAt) {
				oldest, found = id, true
			}
		}
		delete(m.marks, oldest)
	}
	m.marks[key] = mark
}

// markAgeOf returns how long the fleet remembers a failed load of the class.
func markAgeOf(class string) time.Duration {
	if class == string(engine.ExitOutOfMemory) {
		return memoryMarkAge
	}
	return markAge
}

// retryLeft returns the time until the fleet tries a load of the class again.
// It is never more than the age of the class: a clock that moved back after
// the failure must not hold the load longer than the rule says.
func retryLeft(class string, failedAt, now time.Time) time.Duration {
	age := markAgeOf(class)
	left := age - now.Sub(failedAt)
	if left > age {
		left = age
	}
	return left
}

// CheckLoad reports whether a load on demand of the model is tried now. It
// returns a *LoadError with Marked set when the last load on demand of the
// model failed less than markAgeOf its class ago, and the model files, the
// engine copy and the launch settings are the same as then. It returns nil
// when an instance of the model runs and is not stopping, and when the fleet
// remembers no failed load of the model. While a prep job runs it returns the
// *LoadError of class prep_running, unmarked. While the end of an earlier
// engine is not confirmed, it returns the marked *LoadError of class
// stop_unconfirmed, for any model. It starts and stops nothing.
//
// Every call that finds no running instance resolves the model in the model
// source, and reads the program file of the kept engine copy once through the
// architecture reader. It returns the unsupported *LoadError, marked, when that
// copy does not know the model's architecture. It reads no copy that is not
// kept, so it never waits for a search. A model with a mark costs a look at
// the model source and at the engine copy, as a start does.
func (m *Manager) CheckLoad(ctx context.Context, want Want) error {
	m.mu.Lock()
	in := m.activeLocked()
	running := in != nil && want.servedBy(in.snap) && in.snap.State != apitypes.InstanceStopping
	// A queued load for the model counts as running: the model is on its way.
	if w := m.queuedLoadLocked(); w != nil && want.servedBy(w.snap) {
		running = true
	}
	_, prepBusy := m.prepRunningLocked()
	stuck := m.stuckLocked()
	m.mu.Unlock()
	if running {
		return nil
	}
	// The end of an earlier engine that is not confirmed refuses every load,
	// before the saved settings or a prep job are read. Nothing has changed
	// that a person could not see, so the answer needs no look at the files.
	if stuck {
		return unconfirmedLoadError(want.Model)
	}
	// A load on demand reads the saved settings of the model. It is refused
	// before the gateway drains the model that runs.
	if err := m.saved.known(); err != nil {
		return err
	}
	if _, err := m.recipeOptions(want.Model, want.Recipe); err != nil {
		return err
	}
	if prepBusy {
		return prepLoadError(want.Model, m.clock.Now())
	}
	if err := m.checkKeptSupport(ctx, want.Model); err != nil {
		return err
	}
	return m.checkMark(ctx, want)
}

// checkMark returns the marked LoadError of the model, or nil. A mark that is
// too old, or whose load depended on something that has changed, goes. An
// error of resolve passes through: a start of the model would fail with it
// too.
func (m *Manager) checkMark(ctx context.Context, want Want) error {
	m.mu.Lock()
	_, marked := m.marks[want]
	m.mu.Unlock()
	if !marked {
		return nil
	}
	found, err := m.resolve(ctx, want.Model)
	if err != nil {
		return err
	}
	schema := found.adapter.Schema(found.capabilities)
	// The options are those that a load on demand sends, the proposal
	// included, so a mark compares what the failed load sent.
	resolved, err := m.launchFor(ctx, found, schema, want.Recipe)
	if err != nil {
		return err
	}
	current := basisOf(found, resolved.Options)
	now := m.clock.Now()

	m.mu.Lock()
	defer m.mu.Unlock()
	mark, ok := m.marks[want]
	if !ok {
		return nil
	}
	left := retryLeft(mark.failure.Class, mark.failure.FailedAt, now)
	if left <= 0 || !mark.basis.same(current) {
		delete(m.marks, want)
		return nil
	}
	refused := mark.failure
	refused.Marked = true
	if refused.Class == string(engine.ExitOutOfMemory) {
		refused.RetryAfter = left
	}
	return &refused
}

// markRefusedStart remembers a load on demand whose start the engine adapter
// refused before a process started. The same model files, engine copy and
// launch settings are refused again, so the model gets a mark as for a load
// that failed. A start that is not a load on demand marks nothing.
func (m *Manager) markRefusedStart(note startNote, found launchTarget, options engine.Options, recipe string) {
	if !note.onDemand {
		return
	}
	class := string(engine.ExitRefusedSetting)
	failure := LoadError{
		Model:    found.model.Ref.ID,
		Class:    class,
		Code:     apitypes.FailureLoadFailed,
		Reason:   loadReason(apitypes.FailureLoadFailed, class),
		FailedAt: m.clock.Now().UTC(),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := Want{Model: found.model.Ref.ID, Recipe: recipe}
	m.markLocked(key, loadMark{basis: basisOf(found, options), failure: failure})
}

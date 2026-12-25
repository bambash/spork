package fleet

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/recipe"
)

const (
	// fitListLimit is the most models that FitList answers.
	fitListLimit = 512
	// fitWindow is how far back the reading of an idle machine looks.
	fitWindow = 60 * time.Second
	// fitStaleAfter is how old the newest sample may be before the reading
	// is taken as settling.
	fitStaleAfter = 10 * time.Second
	// fitSettle is how long the samples after the end of an instance are left
	// out of the reading. Windows gives the memory of an engine back some
	// seconds after its process has ended (FN-21).
	fitSettle = 6 * time.Second
	// fitHoldAfterEnd is how long the reading of an instance stays kept after
	// its end. A start in this time can find no usable sample yet.
	fitHoldAfterEnd = fitSettle + fitStaleAfter
)

// errFitOff is the error of a fit route on a fleet without the table of the
// fit model. The API does not offer the routes then, so a caller sees it only
// through a fleet that a test builds.
var errFitOff = errors.New("the fit model has no coefficients")

// errFitFault is the outcome of a fit model that failed. The answer names it
// with the code check_failed. The log holds the model ID and the fault type.
var errFitFault = errors.New("the fit model failed")

// FitList returns one label for each model of the library, in the order of
// Models. At most fitListLimit models are answered, and Truncated says when
// the library holds more.
//
// The route starts no engine, runs no program, reads no model file, searches
// no folder and probes no copy. It reads the library record, the copies that
// are already kept, the vitals samples and the table of the fit model.
//
// Lock rule: m.mu is held only to copy the state that the labels need
// (fitStateLocked). The labels are computed after it is released, so a
// start is never held up by the fit model.
func (m *Manager) FitList(ctx context.Context) (apitypes.FitListResponse, error) {
	if m.fitCoef == nil {
		return apitypes.FitListResponse{}, errFitOff
	}
	entries, err := m.models.List(ctx)
	if err != nil {
		return apitypes.FitListResponse{}, fmt.Errorf("list the models for the fit: %w", err)
	}
	out := apitypes.FitListResponse{Models: []apitypes.FitListEntry{}}
	if len(entries) > fitListLimit {
		entries = entries[:fitListLimit]
		out.Truncated = true
	}
	m.mu.Lock()
	st := m.fitStateLocked()
	m.mu.Unlock()
	rd := m.fitReadingOf(st)
	copies := newCopyCache(m.installs)
	for _, entry := range entries {
		label, reason, unavailable := m.listLabel(entry, st, rd, copies)
		out.Models = append(out.Models, apitypes.FitListEntry{
			Model:       entry.Ref.ID,
			Label:       label,
			Unavailable: unavailable,
			Reason:      reason,
		})
	}
	out.Basis = basisPtr(rd.basis)
	return out, nil
}

// listLabel returns the label of one model in the list, or the code of why
// there is none. The reason is set only for a pack that is larger than the
// memory (D1517-3).
func (m *Manager) listLabel(entry ModelEntry, st fitState, rd fitReading, copies *copyCache) (*apitypes.FitLabel, *apitypes.FitReason, *apitypes.FitUnavailable) {
	if st.prepBusy {
		return nil, nil, unavailable(apitypes.FitUnavailablePrepRunning)
	}
	fe, ok := fitEngineOf(entry.Engine)
	if !ok {
		return nil, nil, unavailable(apitypes.FitUnavailableEngineNotModeled)
	}
	copyOf, ok := copies.kept(entry.Engine)
	if !ok {
		return nil, nil, unavailable(apitypes.FitUnavailableEngineNotChecked)
	}
	if rd.unavailable != "" {
		return nil, nil, unavailable(rd.unavailable)
	}
	adapter, ok := m.adapterOf(entry.Engine)
	if !ok {
		return nil, nil, unavailable(apitypes.FitUnavailableEngineNotChecked)
	}
	schema := adapter.Schema(copyOf.Capabilities)
	saved := m.saved.get(entry.Ref.ID)
	proposed := m.keptProposals(entry, schema, saved)
	resolved := launchOptions(nil, saved, proposed, schema, entry.Ref.ContextLength).Options
	res, ok := m.fitCheck(entry, fe, resolved, rd.machine, schema, false)
	if !ok {
		return nil, nil, unavailable(apitypes.FitUnavailableCheckFailed)
	}
	label := res.label
	return &label, res.reason, nil
}

// Fit returns the verdict of one load of a model with the launch settings
// that the request gives. Options that are null or empty mean the settings of
// a start with no settings. The route loads nothing. For an engine with no kept
// copy it finds the copy as FitCatalogModel does, so the first call can take as
// long as that search (D1517).
//
// The options pass the schema of the kept copy, as a start checks them. A
// value that does not fit its setting is an error with the code
// option_value_invalid and the key.
func (m *Manager) Fit(ctx context.Context, modelID string, options map[string]any) (apitypes.FitAnswer, error) {
	return m.fitLoad(ctx, modelID, "", options)
}

// fitLoad is Fit for a load that may name a recipe of the model. With a recipe
// the verdict uses the settings of that recipe, as a start with it sends them.
// An unknown recipe fails with the code recipe_not_found, and an unread
// settings file with its own error.
func (m *Manager) fitLoad(ctx context.Context, modelID, recipeName string, options map[string]any) (apitypes.FitAnswer, error) {
	if m.fitCoef == nil {
		return apitypes.FitAnswer{}, errFitOff
	}
	entry, err := m.models.Resolve(ctx, modelID)
	switch {
	case errors.Is(err, ErrModelNotFound):
		return apitypes.FitAnswer{}, errModelNotFound(modelID, err)
	case err != nil:
		return apitypes.FitAnswer{}, fmt.Errorf("resolve the model for the fit: %w", err)
	}
	named, err := m.recipeOptions(entry.Ref.ID, recipeName)
	if err != nil {
		return apitypes.FitAnswer{}, err
	}
	requested, err := engine.OptionsFrom(options)
	if err != nil {
		return apitypes.FitAnswer{}, errSettingsInvalid(err)
	}
	copies := newCopyCache(m.installs)
	if err := m.findCopy(ctx, copies, entry.Engine); err != nil {
		return apitypes.FitAnswer{}, err
	}
	return m.fitAnswerOf(entry, requested, named, copies)
}

// fitAnswerOf returns the verdict of one load of the entry. Requested settings
// that are empty mean the settings of a start with no settings. The named
// settings are those of a recipe that the load names; they come before the
// saved settings and the proposal, as a start applies them.
func (m *Manager) fitAnswerOf(entry ModelEntry, requested, named engine.Options, copies *copyCache) (apitypes.FitAnswer, error) {
	out := apitypes.FitAnswer{Model: entry.Ref.ID, Engine: string(entry.Engine)}
	fe, ok := fitEngineOf(entry.Engine)
	if !ok {
		out.Unavailable = unavailable(apitypes.FitUnavailableEngineNotModeled)
		return out, nil
	}
	copyOf, ok := copies.kept(entry.Engine)
	if !ok {
		out.Unavailable = unavailable(apitypes.FitUnavailableEngineNotChecked)
		return out, nil
	}
	adapter, ok := m.adapterOf(entry.Engine)
	if !ok {
		out.Unavailable = unavailable(apitypes.FitUnavailableEngineNotChecked)
		return out, nil
	}
	schema := adapter.Schema(copyOf.Capabilities)
	if err := schema.Validate(requested); err != nil {
		return apitypes.FitAnswer{}, errSettingsInvalid(err)
	}
	m.mu.Lock()
	st := m.fitStateLocked()
	m.mu.Unlock()
	if st.prepBusy {
		out.Unavailable = unavailable(apitypes.FitUnavailablePrepRunning)
		return out, nil
	}
	rd := m.fitReadingOf(st)
	out.Basis = basisPtr(rd.basis)
	if rd.unavailable != "" {
		out.Unavailable = unavailable(rd.unavailable)
		return out, nil
	}
	var saved engine.Options
	var proposed []recipe.Proposal
	if len(requested) == 0 && len(named) == 0 {
		saved = m.saved.get(entry.Ref.ID)
		proposed = m.keptProposals(entry, schema, saved)
	}
	resolved := launchChoice(requested, named, saved, proposed, schema, entry.Ref.ContextLength).Options
	res, ok := m.fitCheck(entry, fe, resolved, rd.machine, schema, true)
	if !ok {
		out.Unavailable = unavailable(apitypes.FitUnavailableCheckFailed)
		return out, nil
	}
	verdict := res.verdict
	shown := res.shown
	out.Verdict = &verdict
	out.Shown = &shown
	return out, nil
}

// fitResult is what the fit model gave for one load. label is always set when
// the check is ok. verdict and shown are set only when the check asked for them,
// which is the single-model route.
type fitResult struct {
	label   apitypes.FitLabel
	verdict apitypes.FitVerdict
	shown   apitypes.FitShown
	// reason is the reason that the list shows beside the label, or nil.
	reason *apitypes.FitReason
}

// fitCheck runs the whole fit check of one load of a model: the settings, the
// fit model, and when withContexts is true the largest contexts, the launch
// values, the wire form and the shown answer. Everything runs inside one guard,
// so a panic in any of it gives ok false for this model only.
//
// A launch value that did not parse makes the verdict tight with the reason
// input_invalid, so a value that was read as unset is never a fits. The fit
// model is given no plan, and a start gives it none either.
func (m *Manager) fitCheck(entry ModelEntry, fe fit.Engine, resolved engine.Options,
	mach fit.Machine, schema engine.Schema, withContexts bool) (fitResult, bool) {
	model := entry.Ref.ID
	var out fitResult
	err := m.safely(model, func() {
		m.fitStageAt(model, "settings")
		settings, bad := fitSettings(entry.Engine, resolved, mach.GPUShareBytes, schema)
		in := fit.Input{Engine: fe, Model: entry.Fit, Settings: settings, Machine: mach}
		// The catalog and the library both reach the rule here, so a label
		// before a download and after it agree (D1459).
		if m.fitGPUOnly != nil {
			in.Model.GPUOnlyBytes = m.fitGPUOnly(in.Model)
		}
		if m.fitLoadBytes != nil {
			in.Model.LoadBytes = m.fitLoadBytes(in.Model)
		}
		if m.fitCacheReads != nil {
			in.CacheReads = m.fitCacheReads(in.Model)
		}
		if m.fitMachineKept != nil {
			profile, ok := m.fitMachineKept()
			in.Machine.DedicatedGPU = ok && profile.MemoryKind == apitypes.MachineMemoryDiscrete
			in.Machine.SharedGPU = ok && profile.MemoryKind == apitypes.MachineMemoryUnified
		}
		coef := *m.fitCoef
		m.fitStageAt(model, "evaluate")
		verdict := m.fitEvaluate(in, coef)
		if len(bad) > 0 {
			forceInvalid(&verdict)
		}
		out.label = apitypes.FitLabel(verdict.Label)
		out.reason = exceedReason(verdict)
		if !withContexts {
			return
		}
		m.fitStageAt(model, "contexts")
		ctxs := fit.LargestContext(in, coef)
		m.fitStageAt(model, "launch")
		launch := fitLaunch{}
		launch.ContextTokens, launch.ContextKnown = fit.LaunchContext(in, coef)
		launch.KType, launch.VType = fit.LaunchCacheTypes(in, coef)
		if tokens, ok := fit.SoftCacheContext(in, coef); ok {
			launch.softTokens = tokens
		}
		if tokens, ok := fit.ConversationRoom(in, coef); ok {
			launch.roomTokens = tokens
		}
		if fe == fit.EngineBasalt {
			if _, ok := resolved["kv"]; !ok {
				// Basalt's default cache type is an assumption of the fit model,
				// not a fact of the model, so the page does not match it.
				launch.KType, launch.VType = "", ""
			}
		}
		m.fitStageAt(model, "wire")
		out.verdict = verdict.Wire(ctxs)
		m.fitStageAt(model, "shown")
		out.shown = shownOf(verdict, ctxs, fe, launch, mach.System)
	})
	return out, err == nil
}

// fitStageAt runs the test hook of a stage of the fit check, when a test set one.
func (m *Manager) fitStageAt(model, stage string) {
	if m.fitStage != nil {
		m.fitStage(model, stage)
	}
}

// safely runs f and turns a panic of f into errFitFault. The log holds the model
// ID and the type of the fault, never a value.
func (m *Manager) safely(model string, f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			m.log.Error("the fit model failed", "model", model, "fault", fmt.Sprintf("%T", r))
			err = errFitFault
		}
	}()
	f()
	return nil
}

// forceInvalid marks a verdict whose launch values did not parse. The fit model
// read those values as unset, so the label is at most tight.
func forceInvalid(v *fit.Verdict) {
	if !hasFitReason(v.Reasons, fit.ReasonInputInvalid) {
		v.Reasons = append([]fit.Reason{fit.ReasonInputInvalid}, v.Reasons...)
	}
	if v.Label == fit.LabelFits || v.Label == fit.LabelStreams {
		v.Label = fit.LabelTight
	}
}

// keptProposals returns the proposed launch settings that a start with no
// settings sends. It reads the kept machine profile and never the machine.
// Without a kept profile the proposal has no value, which the rules call
// machine_unknown.
func (m *Manager) keptProposals(entry ModelEntry, schema engine.Schema, saved engine.Options) []recipe.Proposal {
	if len(saved) > 0 || m.saved.proposalIgnored(entry.Ref.ID) {
		return nil
	}
	in := recipe.Input{
		Engine:    entry.Engine,
		Model:     entry.Ref,
		SizeBytes: entry.SizeBytes,
		Schema:    schema,
		Saved:     saved,
	}
	if m.fitMachineKept != nil && m.recipes.Covers(entry.Engine) {
		if profile, ok := m.fitMachineKept(); ok {
			in.Machine = &profile
		}
	}
	result := m.recipes.Propose(in)
	if result.Status != apitypes.ProposalProposed {
		return nil
	}
	return result.Proposals
}

// fitState is what the fit route copies from the fleet under m.mu. It holds no
// pointer into the fleet.
type fitState struct {
	prepBusy bool
	// busy says a start is under way, or an instance may still run.
	busy bool
	// kept is the reading of the start of the instance, or nil.
	kept *fit.Machine
	// lastEnd is the newest stop time of the instances. It is the zero time
	// when none has stopped.
	lastEnd time.Time
}

// readingHolds reports whether the reading of the instance that ended at
// lastEnd may still serve the next start. The stop time is wall-clock time, and
// the system clock may step back past it. A negative age then gives false, so a
// reading is never reused for longer than fitHoldAfterEnd. The zero time gives
// false.
func (m *Manager) readingHolds(lastEnd time.Time) bool {
	age := m.clock.Now().Sub(lastEnd)
	return age >= 0 && age < fitHoldAfterEnd
}

// fitStateLocked returns the state of the fit route. The caller holds m.mu. It
// drops the kept reading when no start is under way, no instance may still
// run, and the last end is older than fitHoldAfterEnd.
func (m *Manager) fitStateLocked() fitState {
	var st fitState
	_, st.prepBusy = m.prepRunningLocked()
	st.busy = m.reserved
	for _, in := range m.list {
		if mayRun(in) {
			st.busy = true
		}
		if in.snap.StoppedAt != nil && in.snap.StoppedAt.After(st.lastEnd) {
			st.lastEnd = *in.snap.StoppedAt
		}
	}
	if !st.busy && !m.readingHolds(st.lastEnd) {
		m.fitKept = nil
	}
	if m.fitKept != nil {
		kept := *m.fitKept
		st.kept = &kept
	}
	return st
}

// fitReading is the machine reading that the labels use, or the code of why
// there is none.
type fitReading struct {
	// basis is "" when no reading is used.
	basis       apitypes.FitBasis
	machine     fit.Machine
	unavailable apitypes.FitUnavailable
}

// fitReadingOf returns the reading of the state. While a prep job runs no
// reading is used. While an instance may run, the reading is the kept one
// (before_load), or there is none (no_idle_reading). With no instance it is the
// window of samples since the last instance ended (current).
func (m *Manager) fitReadingOf(st fitState) fitReading {
	if st.prepBusy {
		return fitReading{}
	}
	if st.busy {
		if st.kept == nil {
			return fitReading{unavailable: apitypes.FitUnavailableNoIdleReading}
		}
		return fitReading{basis: apitypes.FitBasisBeforeLoad, machine: *st.kept}
	}
	machine, ok := m.idleReading(st.lastEnd)
	if !ok {
		return fitReading{basis: apitypes.FitBasisCurrent, unavailable: apitypes.FitUnavailableMachineSettling}
	}
	return fitReading{basis: apitypes.FitBasisCurrent, machine: machine}
}

// fitDiskFree returns the least free space of the models disk and the home disk
// in the samples since the given time. A disk with no reading is left out, and
// the result is nil when neither disk has one. The place of an engine's cache is
// not recorded, so the fit check counts the disk with less space: a cache can sit
// on either disk.
func fitDiskFree(samples []apitypes.Vitals, since time.Time) *int64 {
	var least *int64
	for _, s := range samples {
		if s.At.Before(since) {
			continue
		}
		for _, d := range s.Disks {
			if d.Role != apitypes.MachineFolderModels && d.Role != apitypes.MachineFolderHome {
				continue
			}
			if d.FreeBytes == nil {
				continue
			}
			if least == nil || *d.FreeBytes < *least {
				v := *d.FreeBytes
				least = &v
			}
		}
	}
	return least
}

// idleReading returns the worst reading of the window that starts at the later
// of one minute ago and fitSettle after the end of the last instance. It reports
// false when the window holds no sample, or when the newest sample is older than
// fitStaleAfter. The samples come from the sampler, so the call holds no lock of
// the fleet.
func (m *Manager) idleReading(lastEnd time.Time) (fit.Machine, bool) {
	if m.fitSamples == nil {
		return fit.Machine{}, false
	}
	now := m.clock.Now()
	since := now.Add(-fitWindow)
	if settled := lastEnd.Add(fitSettle); settled.After(since) {
		since = settled
	}
	samples := m.fitSamples()
	machine, ok := fit.MachineFromSamples(samples, since, apitypes.MachineFolderHome)
	if !ok {
		return fit.Machine{}, false
	}
	// The disk of the reading is the least free space of both disks, not the disk
	// of one folder: MachineFromSamples reads the home disk only to fill the field.
	machine.DiskFreeBytes = fitDiskFree(samples, since)
	var newest time.Time
	for _, s := range samples {
		if !s.At.Before(since) && s.At.After(newest) {
			newest = s.At
		}
	}
	if now.Sub(newest) > fitStaleAfter {
		return fit.Machine{}, false
	}
	return machine, true
}

// keepFitReading keeps the machine reading of a start that has taken the place.
// It runs after reserve, so no other start runs while it works. Without a
// reading the labels say no_idle_reading.
//
// The reading that the start replaces is cleared in the first locked section,
// before the new reading is worked out with the lock released. In that gap the
// routes answer with no label, and never with the reading of an earlier
// instance. When the last instance ended moments ago and no sample is usable
// yet, the start keeps the reading from before the load of that instance. The
// replaced instance is looked up by evict, the ID of the instance a swap stops.
func (m *Manager) keepFitReading(evict string) {
	m.mu.Lock()
	if evict != "" {
		if in := m.findLocked(evict); in != nil && mayRun(in) {
			// The replaced model is still loaded, so its reading holds.
			m.mu.Unlock()
			return
		}
	}
	previous := m.fitKept
	m.fitKept = nil
	st := m.fitStateLocked()
	m.mu.Unlock()
	if m.fitGap != nil {
		m.fitGap()
	}
	machine, ok := m.idleReading(st.lastEnd)
	if !ok && previous != nil && m.readingHolds(st.lastEnd) {
		// No sample is free of the ended instance yet. The reading from before
		// its load is.
		machine, ok = *previous, true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if ok {
		m.fitKept = &machine
	}
}

// copyCache holds the kept copies of the engines for one request. It asks the
// installs once for each engine, and never searches.
type copyCache struct {
	installs Installs
	got      map[engine.ID]cachedCopy
}

type cachedCopy struct {
	Install
	ok bool
}

func newCopyCache(installs Installs) *copyCache {
	return &copyCache{installs: installs, got: map[engine.ID]cachedCopy{}}
}

// kept returns the copy of the engine when it is kept. An Installs that cannot
// say what it keeps gives no copy.
func (c *copyCache) kept(id engine.ID) (Install, bool) {
	if got, ok := c.got[id]; ok {
		return got.Install, got.ok
	}
	var got cachedCopy
	if k, ok := c.installs.(KeptInstalls); ok {
		in, found := k.Kept(id)
		got = cachedCopy{Install: in, ok: found}
	}
	c.got[id] = got
	return got.Install, got.ok
}

// unavailable returns a pointer to the code, for an answer that has none.
func unavailable(code apitypes.FitUnavailable) *apitypes.FitUnavailable {
	return &code
}

// basisPtr returns a pointer to the basis, or nil when no reading is used.
func basisPtr(b apitypes.FitBasis) *apitypes.FitBasis {
	if b == "" {
		return nil
	}
	return &b
}

// adapterOf returns the adapter of the engine, and false when none is
// registered.
func (m *Manager) adapterOf(id engine.ID) (engine.Engine, bool) {
	adapter, err := m.engines.Get(id)
	return adapter, err == nil
}

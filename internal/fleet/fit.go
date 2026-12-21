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
		label, unavailable := m.listLabel(entry, st, rd, copies)
		out.Models = append(out.Models, apitypes.FitListEntry{
			Model:       entry.Ref.ID,
			Label:       label,
			Unavailable: unavailable,
		})
	}
	out.Basis = basisPtr(rd.basis)
	return out, nil
}

// listLabel returns the label of one model in the list, or the code of why
// there is none.
func (m *Manager) listLabel(entry ModelEntry, st fitState, rd fitReading, copies *copyCache) (*apitypes.FitLabel, *apitypes.FitUnavailable) {
	if st.prepBusy {
		return nil, unavailable(apitypes.FitUnavailablePrepRunning)
	}
	fe, ok := fitEngineOf(entry.Engine)
	if !ok {
		return nil, unavailable(apitypes.FitUnavailableEngineNotModeled)
	}
	copyOf, ok := copies.kept(entry.Engine)
	if !ok {
		return nil, unavailable(apitypes.FitUnavailableEngineNotChecked)
	}
	if rd.unavailable != "" {
		return nil, unavailable(rd.unavailable)
	}
	adapter, ok := m.adapterOf(entry.Engine)
	if !ok {
		return nil, unavailable(apitypes.FitUnavailableEngineNotChecked)
	}
	schema := adapter.Schema(copyOf.Capabilities)
	saved := m.saved.get(entry.Ref.ID)
	proposed := m.keptProposals(entry, schema, saved)
	resolved := launchOptions(nil, saved, proposed, schema, entry.Ref.ContextLength).Options
	res, _, ok := m.fitCheck(entry, fe, resolved, rd.machine, schema, false)
	if !ok {
		return nil, unavailable(apitypes.FitUnavailableCheckFailed)
	}
	label := apitypes.FitLabel(res.verdict.Label)
	return &label, nil
}

// Fit returns the verdict of one load of a model with the launch settings
// that the request gives. Options that are null or empty mean the settings of
// a start with no settings. The route starts nothing, and it changes nothing
// on the daemon.
//
// The options pass the schema of the kept copy, as a start checks them. A
// value that does not fit its setting is an error with the code
// option_value_invalid and the key.
func (m *Manager) Fit(ctx context.Context, modelID string, options map[string]any) (apitypes.FitAnswer, error) {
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
	requested, err := engine.OptionsFrom(options)
	if err != nil {
		return apitypes.FitAnswer{}, errSettingsInvalid(err)
	}
	out := apitypes.FitAnswer{Model: entry.Ref.ID, Engine: string(entry.Engine)}
	fe, ok := fitEngineOf(entry.Engine)
	if !ok {
		out.Unavailable = unavailable(apitypes.FitUnavailableEngineNotModeled)
		return out, nil
	}
	copyOf, ok := newCopyCache(m.installs).kept(entry.Engine)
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
	var resolved engine.Options
	if len(requested) > 0 {
		resolved = launchOptions(requested, nil, nil, schema, entry.Ref.ContextLength).Options
	} else {
		saved := m.saved.get(entry.Ref.ID)
		proposed := m.keptProposals(entry, schema, saved)
		resolved = launchOptions(nil, saved, proposed, schema, entry.Ref.ContextLength).Options
	}
	res, ctxs, ok := m.fitCheck(entry, fe, resolved, rd.machine, schema, true)
	if !ok {
		out.Unavailable = unavailable(apitypes.FitUnavailableCheckFailed)
		return out, nil
	}
	verdict := res.verdict.Wire(ctxs)
	shown := shownOf(res.verdict, ctxs, fe, res.launch)
	out.Verdict = &verdict
	out.Shown = &shown
	return out, nil
}

// fitResult is what the fit model gave for one load, with the launch values
// that the page shows.
type fitResult struct {
	verdict fit.Verdict
	launch  fitLaunch
}

// fitCheck runs the fit model for one load of a model. resolved holds the
// launch options as a start would send them. The function calls only the fit
// model. A panic in the fit model is contained: the result is then not ok, and
// the log has the fault type.
//
// A launch value that did not parse makes the verdict tight with the reason
// input_invalid, so a value that was read as unset is never a fits.
func (m *Manager) fitCheck(entry ModelEntry, fe fit.Engine, resolved engine.Options,
	mach fit.Machine, schema engine.Schema, withContexts bool) (fitResult, []fit.ContextFit, bool) {
	settings, bad := fitSettings(entry.Engine, resolved, mach.GPUShareBytes, schema)
	in := fit.Input{Engine: fe, Model: entry.Fit, Settings: settings, Machine: mach}
	coef := *m.fitCoef
	var (
		verdict fit.Verdict
		ctxs    []fit.ContextFit
	)
	if m.safely(entry.Ref.ID, func() {
		verdict = m.fitEvaluate(in, coef)
		if withContexts {
			ctxs = fit.LargestContext(in, coef)
		}
	}) != nil {
		return fitResult{}, nil, false
	}
	if len(bad) > 0 {
		forceInvalid(&verdict)
	}
	launch := fitLaunch{}
	launch.ContextTokens, launch.ContextKnown = fit.LaunchContext(in, coef)
	launch.KType, launch.VType = fit.LaunchCacheTypes(in, coef)
	if fe == fit.EngineBasalt {
		if _, ok := resolved["kv"]; !ok {
			// Basalt's default cache type is an assumption of the fit model,
			// not a fact of the model, so the page does not match it.
			launch.KType, launch.VType = "", ""
		}
	}
	return fitResult{verdict: verdict, launch: launch}, ctxs, true
}

// adapterOf returns the adapter of the engine, and false when none is
// registered.
func (m *Manager) adapterOf(id engine.ID) (engine.Engine, bool) {
	adapter, err := m.engines.Get(id)
	return adapter, err == nil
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

// fitStateLocked returns the state of the fit route. The caller holds m.mu. It
// drops the kept reading when no start is under way and no instance may still
// run, so a reading lives only while an instance runs.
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
	if !st.busy {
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

// idleReading returns the worst reading of the window that starts at the later
// of one minute ago and the end of the last instance. It reports false when the
// window holds no sample, or when the newest sample is older than
// fitStaleAfter. The samples come from the sampler, so the call holds no lock of
// the fleet.
func (m *Manager) idleReading(lastEnd time.Time) (fit.Machine, bool) {
	if m.fitSamples == nil {
		return fit.Machine{}, false
	}
	now := m.clock.Now()
	since := now.Add(-fitWindow)
	if lastEnd.After(since) {
		since = lastEnd
	}
	samples := m.fitSamples()
	machine, ok := fit.MachineFromSamples(samples, since, apitypes.MachineFolderHome)
	if !ok {
		return fit.Machine{}, false
	}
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

// keepFitReading keeps the machine reading of a start that takes the place. It
// runs after reserve, so no other start runs while it works. A start that
// replaces an instance keeps the reading that the replaced start kept: the old
// model is still loaded at this moment, so a new reading would hold its memory.
// Without a reading the labels say no_idle_reading.
func (m *Manager) keepFitReading(replacing bool) {
	if replacing {
		return
	}
	m.mu.Lock()
	st := m.fitStateLocked()
	m.mu.Unlock()
	machine, ok := m.idleReading(st.lastEnd)
	m.mu.Lock()
	defer m.mu.Unlock()
	if ok {
		m.fitKept = &machine
	} else {
		m.fitKept = nil
	}
}

// dropFitReading drops the kept reading of a start that failed. A start that
// replaces an instance keeps the reading, because the replaced instance may
// still run.
func (m *Manager) dropFitReading() {
	m.mu.Lock()
	m.fitKept = nil
	m.mu.Unlock()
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

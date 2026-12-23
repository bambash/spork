package fleet

import (
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fit"
)

// fitLaunch is what the fit route checked for one load: the launch context
// and the cache types. A type name is "" when it is not known, or when it is
// the fit model's assumed default and not a fact of the model.
type fitLaunch struct {
	ContextTokens int64
	ContextKnown  bool
	KType, VType  string
	// softTokens is the largest context below the launch context at which a cache
	// that grows with the conversations fits beside the rest of each limit
	// (fit.SoftCacheContext). It is 0 when there is none.
	softTokens int64
	// roomTokens is the longest conversation that fits, or 0 when the whole
	// context fits (fit.ConversationRoom).
	roomTokens int64
}

// reasonSteps gives the next step of each reason that a verdict can show when no
// limit explains it. The steps follow the order of the reasons: the first
// reason of a verdict in this order is shown.
var reasonSteps = []struct {
	reason fit.Reason
	step   apitypes.FitNextStep
}{
	{fit.ReasonInputInvalid, apitypes.FitNextStepCheckSettings},
	{fit.ReasonSettingNotModeled, apitypes.FitNextStepRemoveSetting},
	{fit.ReasonExpertShareUnknown, apitypes.FitNextStepSetExpertCache},
	{fit.ReasonRAMTierEngineDecides, apitypes.FitNextStepSetRAMTier},
	{fit.ReasonContextUnknown, apitypes.FitNextStepSetContext},
	{fit.ReasonKVTypeUnknown, apitypes.FitNextStepCheckSettings},
	{fit.ReasonKVGeometryUnknown, apitypes.FitNextStepWatchFirstLoad},
	{fit.ReasonKVInsideReserve, apitypes.FitNextStepKeepDefaultContext},
	{fit.ReasonKVCacheTooSmall, apitypes.FitNextStepLargerKVCache},
	{fit.ReasonCoefficientMissing, apitypes.FitNextStepWatchFirstLoad},
	{fit.ReasonSplitUntested, apitypes.FitNextStepWatchFirstLoad},
	{fit.ReasonPageFileBelowShare, apitypes.FitNextStepLargerPageFile},
	{fit.ReasonReadingMissing, apitypes.FitNextStepOpenDoctor},
	{fit.ReasonPlanGPUBusy, apitypes.FitNextStepWatchFirstLoad},
}

// limitSteps gives the step of a limit that binds with no rule and no context
// that explains it.
var limitSteps = map[fit.LimitCode]apitypes.FitNextStep{
	fit.LimitGPUMemory:  apitypes.FitNextStepSmallerModel,
	fit.LimitWindowsRAM: apitypes.FitNextStepFreeRAM,
	fit.LimitLockedRAM:  apitypes.FitNextStepLowerRAMTier,
	fit.LimitCommit:     apitypes.FitNextStepLargerPageFile,
	fit.LimitDisk:       apitypes.FitNextStepFreeDisk,
}

// shownOf returns what the page shows for one verdict. It follows the order of
// the rules of the fit route: a fits verdict shows only the context; a
// streaming verdict shows its slower step; a tight or refused verdict shows its
// binding limit when that limit is over or tight; and any other verdict shows
// the first reason that the verdict holds. The result holds codes and numbers
// only. The page writes the words.
//
// A limit that is tight by a rule and not by its sum shows the rule as its
// reason. A limit that is tight only by a cache that grows with the
// conversations shows the context at which that cache fits, or no step when no
// context does. A context that fits the same cache types shows a shorter
// context. Otherwise the step of the limit applies. On Linux a binding commit
// limit shows the free RAM step, never the page file step.
func shownOf(v fit.Verdict, ctxs []fit.ContextFit, eng fit.Engine, launch fitLaunch, sys fit.System) apitypes.FitShown {
	var out apitypes.FitShown
	if launch.ContextKnown {
		tokens := launch.ContextTokens
		out.ContextTokens = &tokens
	}
	switch v.Label {
	case fit.LabelFits:
		setRoom(&out, launch)
		return out
	case fit.LabelStreams:
		step := apitypes.FitNextStepExpectSlower
		out.NextStep = &step
		setRoom(&out, launch)
		return out
	}
	if hasFitReason(v.Reasons, fit.ReasonWeightsGPUOnly) {
		// The weights alone do not fit the GPU memory, at any context. No other
		// limit or step applies, so the page names the one that helps.
		limit := apitypes.FitLimitCode(fit.LimitGPUMemory)
		reason := apitypes.FitReason(fit.ReasonWeightsGPUOnly)
		step := apitypes.FitNextStepChooseModel
		out.Limit = &limit
		out.Reason = &reason
		out.NextStep = &step
		return out
	}
	if reason := exceedReason(v); reason != nil {
		// No setting makes this pack fit in the memory, so the page says what to
		// expect and names no limit.
		step := apitypes.FitNextStepExpectSlowReplies
		out.Reason = reason
		out.NextStep = &step
		return out
	}
	if l, ok := bindingLimit(v); ok {
		code := apitypes.FitLimitCode(l.Code)
		out.Limit = &code
		if reason, step, ok := ruleShown(v, l); ok {
			out.Reason = &reason
			out.NextStep = &step
			return out
		}
		if cacheOnlyTight(l) {
			if launch.softTokens > 0 {
				step := apitypes.FitNextStepShorterContext
				tokens := launch.softTokens
				out.NextStep = &step
				out.Tokens = &tokens
			} else if streamedStep(v, l, eng, sys) {
				// No shorter context fits, so the streamed weights are the step.
				step := apitypes.FitNextStepSmallerModel
				out.NextStep = &step
			}
			return out
		}
		if tokens, ok := shorterContext(l, ctxs, launch); ok {
			step := apitypes.FitNextStepShorterContext
			out.NextStep = &step
			out.Tokens = &tokens
			return out
		}
		if streamedStep(v, l, eng, sys) {
			step := apitypes.FitNextStepSmallerModel
			out.NextStep = &step
			return out
		}
		if step, ok := limitSteps[l.Code]; ok {
			if sys == fit.SystemLinux && l.Code == fit.LimitCommit {
				// The page file is a Windows setting, so Linux gets the general step.
				step = apitypes.FitNextStepFreeRAM
			}
			out.NextStep = &step
			return out
		}
	}
	for _, rs := range reasonSteps {
		if !hasFitReason(v.Reasons, rs.reason) {
			continue
		}
		reason := apitypes.FitReason(rs.reason)
		step := rs.step
		if rs.reason == fit.ReasonKVCacheTooSmall && eng == fit.EngineLlamaCpp {
			step = apitypes.FitNextStepKeepDefaultContext
		}
		out.Reason = &reason
		out.NextStep = &step
		return out
	}
	return out
}

// setRoom sets the longest conversation that fits on a verdict that fits or
// streams. It leaves the field null when the whole context fits.
func setRoom(out *apitypes.FitShown, launch fitLaunch) {
	if launch.roomTokens > 0 {
		tokens := launch.roomTokens
		out.Tokens = &tokens
	}
}

// streamedStep reports whether a streaming Basalt pack whose commit limit binds
// shows the smaller model. The weights fill the GPU share, so a smaller model
// helps. A larger page file raises the commit limit, so it stays the step when
// the page file is below the share (D1294). The rule covers Windows only.
func streamedStep(v fit.Verdict, l fit.Limit, eng fit.Engine, sys fit.System) bool {
	return l.Code == fit.LimitCommit && eng == fit.EngineBasalt && v.StreamedBytes > 0 &&
		sys != fit.SystemLinux && !l.PageFileBelowShare
}

// exceedReason returns the reason of a pack that is larger than the memory and
// may still load, or nil. A refused load has a stronger reason, and settings
// that did not parse come first.
func exceedReason(v fit.Verdict) *apitypes.FitReason {
	if v.Label == fit.LabelWillNotFit || hasFitReason(v.Reasons, fit.ReasonInputInvalid) ||
		!hasFitReason(v.Reasons, fit.ReasonWeightsExceedMemory) {
		return nil
	}
	reason := apitypes.FitReasonWeightsExceedMemory
	return &reason
}

// bindingLimit returns the limit that binds the verdict, when it is over or
// tight. A limit that is unknown does not count.
func bindingLimit(v fit.Verdict) (fit.Limit, bool) {
	for _, l := range v.Limits {
		if l.Code == v.Binding && (l.Status == fit.StatusOver || l.Status == fit.StatusTight) {
			return l, true
		}
	}
	return fit.Limit{}, false
}

// ruleShown returns the reason and the step of a limit that is tight by a rule
// of the fit model, not by its sum. A rule that makes the limit tight needs
// every term known and a sum at or below the tight threshold.
func ruleShown(v fit.Verdict, l fit.Limit) (apitypes.FitReason, apitypes.FitNextStep, bool) {
	if l.Status != fit.StatusTight || l.SumBytes > l.TightAboveBytes || !allTermsKnown(l) {
		return "", "", false
	}
	switch {
	case l.Code == fit.LimitCommit && l.PageFileBelowShare:
		return apitypes.FitReason(fit.ReasonPageFileBelowShare), apitypes.FitNextStepLargerPageFile, true
	case l.Code == fit.LimitGPUMemory && l.ReserveTight:
		return apitypes.FitReason(fit.ReasonKVInsideReserve), apitypes.FitNextStepKeepDefaultContext, true
	case l.Code == fit.LimitLockedRAM && hasFitReason(v.Reasons, fit.ReasonSplitUntested):
		return apitypes.FitReason(fit.ReasonSplitUntested), apitypes.FitNextStepWatchFirstLoad, true
	}
	return "", "", false
}

// shorterContext returns the largest context of the launch cache types that
// fits the limit, when the limit has a cache term, and that context is below
// the launch context. The cache types must be facts of the model: a type that
// is "" is never matched.
func shorterContext(l fit.Limit, ctxs []fit.ContextFit, launch fitLaunch) (int64, bool) {
	if !launch.ContextKnown || launch.KType == "" || launch.VType == "" || !hasKVTerm(l) {
		return 0, false
	}
	for _, c := range ctxs {
		if c.Reason != "" || c.Tokens <= 0 || c.KType != launch.KType || c.VType != launch.VType {
			continue
		}
		if c.Tokens < launch.ContextTokens {
			return c.Tokens, true
		}
	}
	return 0, false
}

// cacheOnlyTight reports whether a limit is tight only by a cache that grows
// with the conversations: its sum passes the tight threshold, and without the
// soft cache term the sum is below it. A shorter context is then the step that
// helps, and the step of the limit would mislead. A sum that only reaches the
// threshold without the cache belongs to weights that fill the GPU, and keeps
// the step of the limit.
func cacheOnlyTight(l fit.Limit) bool {
	if l.Status != fit.StatusTight || !l.CapacityKnown || l.SumBytes <= l.TightAboveBytes {
		return false
	}
	for _, t := range l.Terms {
		if t.Code == fit.TermKVCache && t.Known && t.Soft {
			return l.SumBytes-t.Bytes < l.TightAboveBytes
		}
	}
	return false
}

// hasKVTerm reports whether a limit has a part of the cache in its sum.
func hasKVTerm(l fit.Limit) bool {
	for _, t := range l.Terms {
		switch t.Code {
		case fit.TermKVCache, fit.TermKVLocked, fit.TermKVRAM, fit.TermKVCacheShortfall:
			return true
		}
	}
	return false
}

// allTermsKnown reports whether every part of a limit's sum is known.
func allTermsKnown(l fit.Limit) bool {
	for _, t := range l.Terms {
		if !t.Known {
			return false
		}
	}
	return true
}

// hasFitReason reports whether the reasons hold the reason.
func hasFitReason(rs []fit.Reason, r fit.Reason) bool {
	for _, x := range rs {
		if x == r {
			return true
		}
	}
	return false
}

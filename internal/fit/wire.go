package fit

import "github.com/bambash/spork/internal/api/apitypes"

// Wire returns the wire form of the verdict, with the largest contexts that
// the caller computed with LargestContext. It keeps every number and every
// code of the verdict, and it changes no value. A number that is unknown is
// null, never 0. A list is never null, so an empty list is [].
func (v Verdict) Wire(ctx []ContextFit) apitypes.FitVerdict {
	out := apitypes.FitVerdict{
		Label:          apitypes.FitLabel(v.Label),
		Binding:        optional[apitypes.FitLimitCode](v.Binding),
		Limits:         make([]apitypes.FitLimit, 0, len(v.Limits)),
		StreamedBytes:  v.StreamedBytes,
		EnginePlan:     apitypes.FitPlanUse(v.Plan),
		Reasons:        make([]apitypes.FitReason, 0, len(v.Reasons)),
		LargestContext: make([]apitypes.FitContext, 0, len(ctx)),
	}
	for _, l := range v.Limits {
		out.Limits = append(out.Limits, wireLimit(l))
	}
	for _, r := range v.Reasons {
		out.Reasons = append(out.Reasons, apitypes.FitReason(r))
	}
	for _, c := range ctx {
		out.LargestContext = append(out.LargestContext, wireContext(c))
	}
	return out
}

// wireLimit maps one limit. The capacity, the threshold and the margin are
// null when the capacity is not known, because the fit model sets none of
// them then.
func wireLimit(l Limit) apitypes.FitLimit {
	out := apitypes.FitLimit{
		Code:               apitypes.FitLimitCode(l.Code),
		Status:             apitypes.FitStatus(l.Status),
		CapacitySource:     optional[apitypes.FitSource](l.CapacitySource),
		SumBytes:           l.SumBytes,
		PageFileBelowShare: l.PageFileBelowShare,
		Terms:              make([]apitypes.FitTerm, 0, len(l.Terms)),
	}
	if l.CapacityKnown {
		capacity := l.CapacityBytes
		tight := l.TightAboveBytes
		margin := l.CapacityBytes - l.SumBytes
		out.CapacityBytes = &capacity
		out.TightAboveBytes = &tight
		out.MarginBytes = &margin
	}
	for _, t := range l.Terms {
		out.Terms = append(out.Terms, wireTerm(t))
	}
	return out
}

// wireTerm maps one part of a sum. A part that is not known has a null size.
func wireTerm(t Term) apitypes.FitTerm {
	out := apitypes.FitTerm{
		Code:      apitypes.FitTermCode(t.Code),
		Source:    apitypes.FitSource(t.Source),
		Refuses:   t.Refuses,
		FieldNote: t.Note,
	}
	if t.Known {
		bytes := t.Bytes
		out.Bytes = &bytes
	}
	return out
}

// wireContext maps one largest context. An answer has a number of tokens, and
// a context with no answer has none: its tokens are null, not 0.
func wireContext(c ContextFit) apitypes.FitContext {
	out := apitypes.FitContext{
		KType:   c.KType,
		VType:   c.VType,
		Label:   optional[apitypes.FitLabel](c.Label),
		Reason:  optional[apitypes.FitReason](c.Reason),
		BoundBy: optional[apitypes.FitLimitCode](c.BoundBy),
	}
	if c.Reason == "" {
		tokens := c.Tokens
		out.Tokens = &tokens
	}
	return out
}

// optional returns a pointer to the wire value of v, or nil when v is "". A
// code that is empty means the fit model gave no value for it.
func optional[U ~string, T ~string](v T) *U {
	if v == "" {
		return nil
	}
	u := U(v)
	return &u
}

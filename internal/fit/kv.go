package fit

import (
	"math"
	"math/big"
)

// contextStep is the unit of the context search. Basalt takes max-context in
// multiples of 256 tokens, so the search answers in the same unit.
const contextStep = 256

// kvBytes returns the bytes of a cache of the given tokens. A standard cache
// holds the keys and the values of each KV layer and head. An MLA cache holds
// one latent vector per layer, and the value type does not apply to it.
//
// The result is ceil(tokens * bytes per token). The arithmetic uses big
// integers, so no intermediate product can overflow. A result above
// math.MaxInt64 saturates. It reports false when the geometry lacks a field.
func kvBytes(tokens int64, g Geometry, kt, vt cacheType) (int64, bool) {
	if tokens < 0 || kt.num <= 0 || kt.den <= 0 || vt.num <= 0 || vt.den <= 0 {
		return 0, false
	}
	var num, den big.Int
	t := big.NewInt(tokens)
	if g.LatentDim > 0 {
		if g.KVLayers <= 0 {
			return 0, false
		}
		// tokens * KVLayers * LatentDim * kt.num / kt.den
		num.SetInt64(kt.num)
		num.Mul(&num, big.NewInt(g.KVLayers))
		num.Mul(&num, big.NewInt(g.LatentDim))
		num.Mul(&num, t)
		den.SetInt64(kt.den)
	} else {
		if g.KVLayers <= 0 || g.KVHeads <= 0 || g.KeyDim <= 0 || g.ValueDim <= 0 {
			return 0, false
		}
		// tokens * KVLayers * KVHeads * (KeyDim*kt.num/kt.den + ValueDim*vt.num/vt.den),
		// with the sum over the common denominator kt.den*vt.den.
		var k, v big.Int
		k.Mul(big.NewInt(g.KeyDim), big.NewInt(kt.num))
		k.Mul(&k, big.NewInt(vt.den))
		v.Mul(big.NewInt(g.ValueDim), big.NewInt(vt.num))
		v.Mul(&v, big.NewInt(kt.den))
		k.Add(&k, &v)
		num.Mul(big.NewInt(g.KVLayers), big.NewInt(g.KVHeads))
		num.Mul(&num, &k)
		num.Mul(&num, t)
		den.Mul(big.NewInt(kt.den), big.NewInt(vt.den))
	}
	// ceil(num / den) for non-negative values.
	num.Add(&num, &den)
	num.Sub(&num, big.NewInt(1))
	num.Quo(&num, &den)
	if !num.IsInt64() {
		return math.MaxInt64, true
	}
	return num.Int64(), true
}

// LargestContext returns, for each cache type of the engine, the largest
// context whose label is not will_not_fit, with the other settings as given.
// The answer carries its label. The search is a binary search on the context,
// with Evaluate as the test. The label is monotonic in the context, so the
// search is exact.
//
// An answer has Tokens of at least 256 and a Reason of "". Without an answer,
// Tokens is 0 and Reason says why: the context is unknown, the geometry is
// unknown, the expert cache keeps the cache in its reserve, or even 256 tokens
// are will_not_fit.
func LargestContext(in Input, c Coefficients) []ContextFit {
	out := []ContextFit{}
	ec, ok := c.engine(in.Engine)
	if !ok {
		return out
	}
	for _, kt := range ec.KVTypes {
		out = append(out, largestFor(in, c, kt.Name))
	}
	return out
}

// largestFor runs the search for one cache type, for both the keys and the values.
func largestFor(in Input, c Coefficients, name string) ContextFit {
	cf := ContextFit{KType: name, VType: name}
	in.Settings.KType, in.Settings.VType = name, name

	// The search stops at the model's stated context. A model that states none
	// stops it at the settings context.
	hi, stop := in.Model.ContextTokens, LimitModelContext
	if hi <= 0 {
		hi, stop = in.Settings.ContextTokens, LimitSettingsContext
	}
	if hi <= 0 {
		cf.Reason = ReasonContextUnknown
		return cf
	}
	maxN := hi / contextStep
	at := func(n int64) Verdict {
		probe := in
		probe.Settings.ContextTokens = n * contextStep
		return Evaluate(probe, c)
	}
	notWillNotFit := func(v Verdict) bool { return v.Label != LabelWillNotFit }

	first := at(1)
	switch {
	case hasReason(first.Reasons, ReasonKVGeometryUnknown):
		cf.Reason = ReasonKVGeometryUnknown
		return cf
	case hasReason(first.Reasons, ReasonKVInsideReserve):
		cf.Reason = ReasonKVInsideReserve
		return cf
	}
	if maxN < 1 || !notWillNotFit(first) {
		cf.Label = LabelWillNotFit
		cf.BoundBy = first.Binding
		cf.Reason = noFitReason(first)
		return cf
	}
	if top := at(maxN); notWillNotFit(top) {
		cf.Tokens = maxN * contextStep
		cf.Label = top.Label
		cf.BoundBy = stop
		return cf
	}
	// Invariant: not will_not_fit at lo, will_not_fit at high.
	lo, high := int64(1), maxN
	for high-lo > 1 {
		mid := lo + (high-lo)/2
		if notWillNotFit(at(mid)) {
			lo = mid
		} else {
			high = mid
		}
	}
	cf.Tokens = lo * contextStep
	cf.Label = at(lo).Label
	cf.BoundBy = at(lo + 1).Binding
	return cf
}

// SoftCacheContext returns the largest context below the launch context at which
// each limit that holds a soft cache term has its sum at or below its tight
// threshold. It is a multiple of 256. The second value is false when the launch
// context is unknown or below 512 tokens, when no limit holds a soft cache term,
// or when even 256 tokens are too many. The cache types are those of the input,
// so for Basalt with no kv setting they are the assumed default. Only the cache
// grows with the context, so the search is exact.
// Where the catalog holds a measured cache, the search uses it up to the measured
// length (D1749).
func SoftCacheContext(in Input, c Coefficients) (int64, bool) {
	launch, ok := LaunchContext(in, c)
	if !ok {
		return 0, false
	}
	maxN := (launch - 1) / contextStep
	if maxN < 1 {
		return 0, false
	}
	// fitsAt reports whether, at n steps, a limit holds a soft cache term and
	// every such limit has its sum at or below its tight threshold.
	fitsAt := func(n int64) bool {
		return wholeCacheFits(in, c, n*contextStep)
	}
	if !fitsAt(1) {
		return 0, false
	}
	// Invariant: the sums fit at lo, and they do not fit at high or high is past maxN.
	lo, high := int64(1), maxN+1
	for high-lo > 1 {
		mid := lo + (high-lo)/2
		if fitsAt(mid) {
			lo = mid
		} else {
			high = mid
		}
	}
	return lo * contextStep, true
}

// ConversationRoom returns the longest conversation whose cache fits beside the
// weights, when that is shorter than the launch context. The second value is
// false when a conversation of the whole launch context fits, and when
// SoftCacheContext has no answer. Where the catalog holds a measured cache, the
// search uses it up to the measured length (D1749).
func ConversationRoom(in Input, c Coefficients) (int64, bool) {
	launch, ok := LaunchContext(in, c)
	if !ok || wholeCacheFits(in, c, launch) {
		return 0, false
	}
	return SoftCacheContext(in, c)
}

// wholeCacheFits reports whether, at the context, a limit holds a soft cache
// term and every such limit has its sum at or below its tight threshold. It
// counts the cache of one full conversation.
func wholeCacheFits(in Input, c Coefficients, tokens int64) bool {
	in.Settings.ContextTokens = tokens
	soft := false
	for _, l := range evaluate(in, c, true).Limits {
		if !hasSoftCache(l) {
			continue
		}
		if !l.CapacityKnown || l.SumBytes > l.TightAboveBytes {
			return false
		}
		soft = true
	}
	return soft
}

// hasSoftCache reports whether a limit holds a known cache term that is soft.
func hasSoftCache(l Limit) bool {
	for _, t := range l.Terms {
		if t.Code == TermKVCache && t.Known && t.Soft {
			return true
		}
	}
	return false
}

// noFitReason says why even the smallest context does not fit. The reason is
// ReasonNoContextFits when the context moves the binding limit, and
// ReasonLimitIgnoresContext when it does not.
func noFitReason(v Verdict) Reason {
	for _, l := range v.Limits {
		if l.Code != v.Binding {
			continue
		}
		for _, t := range l.Terms {
			switch t.Code {
			case TermKVCache, TermKVLocked, TermKVRAM, TermKVCacheShortfall, TermWeightsGPU, TermWeightsRAM:
				return ReasonNoContextFits
			}
		}
		return ReasonLimitIgnoresContext
	}
	return ReasonNoContextFits
}

func hasReason(rs []Reason, r Reason) bool {
	for _, x := range rs {
		if x == r {
			return true
		}
	}
	return false
}

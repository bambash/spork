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
// context that fits with the other settings as given. The answer is a multiple
// of 256 tokens, and it is found by a binary search that uses Evaluate as the
// test. The label is monotonic in the context, so the search is exact.
//
// The search answers no context when the geometry is unknown, when the
// expert cache mode keeps the cache inside its reserve, or when the model
// states no context and the settings give none either.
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

	hi := in.Model.ContextTokens
	if hi <= 0 {
		hi = in.Settings.ContextTokens
	}
	if hi <= 0 {
		return cf
	}
	// The search bound is the model's context, or the settings context when
	// the model states none.
	maxN := hi / contextStep
	at := func(n int64) Verdict {
		probe := in
		probe.Settings.ContextTokens = n * contextStep
		return Evaluate(probe, c)
	}
	fits := func(v Verdict) bool {
		return v.Label == LabelFits || v.Label == LabelStreams
	}

	first := at(1)
	if hasReason(first.Reasons, ReasonKVGeometryUnknown) || hasReason(first.Reasons, ReasonKVInsideReserve) {
		return cf
	}
	if maxN < 1 || !fits(first) {
		cf.BoundBy = bindingAt(maxN, at)
		return cf
	}
	if last := at(maxN); fits(last) {
		cf.Tokens = maxN * contextStep
		cf.BoundBy = LimitModelContext
		return cf
	}
	// Invariant: fits at lo, not at hi.
	lo, high := int64(1), maxN
	for high-lo > 1 {
		mid := lo + (high-lo)/2
		if fits(at(mid)) {
			lo = mid
		} else {
			high = mid
		}
	}
	cf.Tokens = lo * contextStep
	cf.BoundBy = at(lo + 1).Binding
	return cf
}

// bindingAt returns the binding limit at the first step of the search. It is
// "" when the search has no step.
func bindingAt(maxN int64, at func(int64) Verdict) LimitCode {
	if maxN < 1 {
		return ""
	}
	return at(1).Binding
}

func hasReason(rs []Reason, r Reason) bool {
	for _, x := range rs {
		if x == r {
			return true
		}
	}
	return false
}

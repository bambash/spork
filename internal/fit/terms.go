package fit

import (
	"math"
	"math/bits"
)

// mib is one mebibyte in bytes.
const mib = 1 << 20

// Term is one known or unknown part of a limit's sum.
type Term struct {
	Code   TermCode
	Bytes  int64
	Known  bool
	Source Source
	// Note is a field note ID such as "FN-46", or "".
	Note string
}

func known(code TermCode, bytes int64, src Source, note string) Term {
	return Term{Code: code, Bytes: bytes, Known: true, Source: src, Note: note}
}

func unknown(code TermCode, src Source) Term {
	return Term{Code: code, Source: src}
}

// sumKnown adds the known terms, saturating at math.MaxInt64.
func sumKnown(ts []Term) int64 {
	var s int64
	for _, t := range ts {
		if t.Known {
			s = satAdd(s, t.Bytes)
		}
	}
	return s
}

func anyUnknown(ts []Term) bool {
	for _, t := range ts {
		if !t.Known {
			return true
		}
	}
	return false
}

// anyEstimate reports whether a known term is an estimate. A limit with such
// a term gets a tight threshold below its capacity.
func anyEstimate(ts []Term) bool {
	for _, t := range ts {
		if t.Known && t.Source == SourceEstimate {
			return true
		}
	}
	return false
}

// combine makes one term from several. Its bytes are the sum of the known
// parts, and it is unknown when any part is unknown. Its source is the least
// certain source of the parts.
func combine(code TermCode, parts []Term) Term {
	t := Term{Code: code, Known: true, Source: SourceMeasured}
	for _, p := range parts {
		if p.Known {
			t.Bytes = satAdd(t.Bytes, p.Bytes)
		} else {
			t.Known = false
		}
		if sourceRank(p.Source) > sourceRank(t.Source) {
			t.Source = p.Source
		}
	}
	return t
}

// sourceRank orders sources from the most certain to the least certain.
func sourceRank(s Source) int {
	switch s {
	case SourceEstimate:
		return 3
	case SourceSetting:
		return 2
	case SourceEngine:
		return 1
	default:
		return 0
	}
}

// satAdd adds two sizes that are not negative. The result saturates at
// math.MaxInt64.
func satAdd(a, b int64) int64 {
	if b > math.MaxInt64-a {
		return math.MaxInt64
	}
	return a + b
}

// satMul multiplies two sizes that are not negative. The result saturates at
// math.MaxInt64.
func satMul(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi != 0 || lo > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(lo)
}

// mibBytes converts a count of mebibytes to bytes. A value that is not
// positive gives 0.
func mibBytes(v int64) int64 {
	return satMul(v, mib)
}

// mulDiv returns a*b/d and its remainder, using a 128-bit product. ok is false
// when the quotient does not fit in 64 bits.
func mulDiv(a, b, d uint64) (q, r uint64, ok bool) {
	hi, lo := bits.Mul64(a, b)
	if hi >= d {
		return 0, 0, false
	}
	q, r = bits.Div64(hi, lo, d)
	return q, r, true
}

func clampU(q uint64, ok bool) int64 {
	if !ok || q > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(q)
}

// floorMulDiv returns floor(a*b/d) for sizes and counts that are not negative,
// with d positive.
func floorMulDiv(a, b, d int64) int64 {
	q, _, ok := mulDiv(uint64(a), uint64(b), uint64(d))
	return clampU(q, ok)
}

// ceilMulDiv returns ceil(a*b/d) for values that are not negative, with d
// positive.
func ceilMulDiv(a, b, d int64) int64 {
	q, r, ok := mulDiv(uint64(a), uint64(b), uint64(d))
	if ok && r > 0 {
		if q >= math.MaxInt64 {
			return math.MaxInt64
		}
		q++
	}
	return clampU(q, ok)
}

// threshold returns the tight threshold of a capacity. When the sum holds an
// estimate, the threshold sits below the capacity by the margin, rounded up.
// A margin of 0 gives the capacity.
func threshold(capacity, perMille int64, estimate bool) int64 {
	if !estimate || perMille <= 0 || capacity <= 0 {
		return capacity
	}
	t := capacity - ceilMulDiv(capacity, perMille, 1000)
	if t < 0 {
		return 0
	}
	return t
}

// cmp128 compares two 128-bit values given as high and low words.
func cmp128(ahi, alo, bhi, blo uint64) int {
	switch {
	case ahi < bhi:
		return -1
	case ahi > bhi:
		return 1
	case alo < blo:
		return -1
	case alo > blo:
		return 1
	}
	return 0
}

// cmpFrac compares an/ad with bn/bd. The denominators must be positive. The
// numerators may be negative. The products are 128-bit, so no rounding enters.
func cmpFrac(an, ad, bn, bd int64) int {
	sa, sb := sign(an), sign(bn)
	if sa != sb {
		if sa < sb {
			return -1
		}
		return 1
	}
	if sa == 0 {
		return 0
	}
	ma, mb := absU(an), absU(bn)
	ahi, alo := bits.Mul64(ma, uint64(bd))
	bhi, blo := bits.Mul64(mb, uint64(ad))
	c := cmp128(ahi, alo, bhi, blo)
	if sa < 0 {
		return -c
	}
	return c
}

func sign(v int64) int {
	switch {
	case v < 0:
		return -1
	case v > 0:
		return 1
	}
	return 0
}

// absU returns the magnitude of v. v must not be math.MinInt64.
func absU(v int64) uint64 {
	if v < 0 {
		return uint64(-v)
	}
	return uint64(v)
}

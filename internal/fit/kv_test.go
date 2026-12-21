package fit

import (
	"math"
	"testing"
)

// kt returns a cache type with the given size.
func kt(num, den int64) cacheType {
	return cacheType{num: num, den: den}
}

func TestBytesPerToken(t *testing.T) {
	moe := moeGeometry()
	mla := mlaGeometry()
	tiny := Geometry{Layers: 1, KVLayers: 1, KVHeads: 1, KeyDim: 1, ValueDim: 1}
	tests := []struct {
		name   string
		tokens int64
		g      Geometry
		k, v   cacheType
		want   int64
	}{
		{"standard fp16, one token", 1, moe, kt(2, 1), kt(2, 1), 20480},
		{"standard int8, one token", 1, moe, kt(1, 1), kt(1, 1), 10240},
		{"standard nvfp4, 16 tokens", 16, moe, kt(9, 16), kt(9, 16), 92160},
		{"standard q8_0 keys, q4_0 values", 1, moe, kt(34, 32), kt(18, 32), 8320},
		{"standard, zero tokens", 0, moe, kt(2, 1), kt(2, 1), 0},
		{"fraction rounds up", 1, tiny, kt(9, 16), kt(9, 16), 2},
		{"fraction exact at 16 tokens", 16, tiny, kt(9, 16), kt(9, 16), 18},
		{"mla fp16, 8192 tokens", 8192, mla, kt(2, 1), kt(2, 1), 575668224},
		{"mla ignores the value type", 1, mla, kt(2, 1), kt(9, 1), 70272},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := kvBytes(tc.tokens, tc.g, tc.k, tc.v)
			if !ok {
				t.Fatalf("kvBytes not ok")
			}
			if got != tc.want {
				t.Errorf("kvBytes = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestKVBytesRefusesMissingGeometry(t *testing.T) {
	cases := map[string]Geometry{
		"no layers":     {KVHeads: 2, KeyDim: 256, ValueDim: 256},
		"no heads":      {KVLayers: 10, KeyDim: 256, ValueDim: 256},
		"no key dim":    {KVLayers: 10, KVHeads: 2, ValueDim: 256},
		"mla no layers": {LatentDim: 576},
	}
	for name, g := range cases {
		t.Run(name, func(t *testing.T) {
			if _, ok := kvBytes(1, g, kt(2, 1), kt(2, 1)); ok {
				t.Errorf("kvBytes ok with %+v, want refused", g)
			}
		})
	}
	if _, ok := kvBytes(-1, moeGeometry(), kt(2, 1), kt(2, 1)); ok {
		t.Errorf("kvBytes ok with negative tokens")
	}
	if _, ok := kvBytes(1, moeGeometry(), kt(0, 1), kt(2, 1)); ok {
		t.Errorf("kvBytes ok with a zero element size")
	}
}

// TestKVBytesSaturates checks the arithmetic at the bounds: the largest context
// and a geometry at the bound of the geometry readers, and a context of 2^62.
func TestKVBytesSaturates(t *testing.T) {
	huge := Geometry{Layers: 1 << 40, KVLayers: 1 << 40, KVHeads: 1 << 40, KeyDim: 1 << 40, ValueDim: 1 << 40}
	got, ok := kvBytes(1<<62, huge, kt(64, 1), kt(64, 1))
	if !ok || got != math.MaxInt64 {
		t.Errorf("kvBytes = %d, ok %v, want saturation", got, ok)
	}
	// The largest context of the search on the largest real geometry stays exact.
	got, ok = kvBytes(1<<21, mlaGeometry(), kt(2, 1), kt(2, 1))
	if !ok || got != 70272*(1<<21) {
		t.Errorf("kvBytes at 2^21 tokens = %d, ok %v", got, ok)
	}
}

// TestLargestContextIsTheEdge checks that the answer of the search is the edge:
// the label is fits or streams at the answer, and one step above is not. The
// step above has the binding limit that the answer names.
func TestLargestContextIsTheEdge(t *testing.T) {
	c := testCoefficients()
	ins := []Input{
		{Engine: EngineBasalt, Model: fp4Pack(), Settings: basaltCap(8), Machine: split96()},
		{Engine: EngineBasalt, Model: bigPack(), Settings: basaltCap(8), Machine: split96()},
		{Engine: EngineBasalt, Model: fp8Pack(), Settings: basaltCap(0), Machine: split96()},
	}
	for _, in := range ins {
		for _, cf := range LargestContext(in, c) {
			name := string(in.Engine) + "/" + cf.KType
			if cf.Tokens == 0 {
				if cf.Reason == "" {
					t.Errorf("%s: no answer and no reason", name)
				}
				continue
			}
			probe := func(n int64) Verdict {
				p := in
				p.Settings.KType, p.Settings.VType = cf.KType, cf.KType
				p.Settings.ContextTokens = n
				return evalChecked(t, p, c)
			}
			at := probe(cf.Tokens)
			if at.Label == LabelWillNotFit {
				t.Errorf("%s: will_not_fit at the answer %d", name, cf.Tokens)
			}
			if at.Label != cf.Label {
				t.Errorf("%s: label %q at the answer, want %q", name, at.Label, cf.Label)
			}
			if cf.BoundBy == LimitModelContext || cf.BoundBy == LimitSettingsContext {
				if cf.Tokens+contextStep <= in.Model.ContextTokens {
					t.Errorf("%s: stopped at a context but %d tokens fit below it", name, cf.Tokens)
				}
				continue
			}
			above := probe(cf.Tokens + contextStep)
			if above.Label != LabelWillNotFit {
				t.Errorf("%s: label %q one step above the answer, want will_not_fit", name, above.Label)
			}
			if above.Binding != cf.BoundBy {
				t.Errorf("%s: binding one step above %q, want %q", name, above.Binding, cf.BoundBy)
			}
		}
	}
}

// TestLargestContextRoundsTo256 checks that the answer is a multiple of 256 and
// that it does not pass the model's stated context. The stated context here is
// not a multiple of 256.
func TestLargestContextRoundsTo256(t *testing.T) {
	c := testCoefficients()
	m := bigPack()
	m.ContextTokens = 1000000
	in := Input{Engine: EngineBasalt, Model: m, Settings: basaltCap(8), Machine: split96()}
	for _, cf := range LargestContext(in, c) {
		if cf.Tokens%contextStep != 0 {
			t.Errorf("%s: %d tokens is not a multiple of 256", cf.KType, cf.Tokens)
		}
		if cf.Tokens > m.ContextTokens {
			t.Errorf("%s: %d tokens passes the model context", cf.KType, cf.Tokens)
		}
	}
}

// TestLargestContextCapsAtModel checks that a machine with room for the whole
// stated context answers the model's context, rounded down to 256 tokens.
func TestLargestContextCapsAtModel(t *testing.T) {
	c := testCoefficients()
	huge := Machine{
		GPUShareBytes:     int64(1) << 40,
		WindowsRAMBytes:   int64(1) << 40,
		AvailableRAMBytes: ptr(int64(1) << 40),
		CommitChargeBytes: ptr(int64(0)),
		CommitLimitBytes:  ptr(int64(1) << 42),
		DiskFreeBytes:     ptr(int64(1) << 42),
	}
	m := fp4Pack()
	m.ContextTokens = 1000000
	in := Input{Engine: EngineBasalt, Model: m, Settings: basaltCap(8), Machine: huge}
	cfs := LargestContext(in, c)
	if len(cfs) == 0 {
		t.Fatal("no cache types")
	}
	for _, cf := range cfs {
		if cf.BoundBy != LimitModelContext {
			t.Errorf("%s: bound by %q, want model_context", cf.KType, cf.BoundBy)
		}
		if want := int64(1000000 / contextStep * contextStep); cf.Tokens != want {
			t.Errorf("%s: tokens %d, want %d", cf.KType, cf.Tokens, want)
		}
	}
}

// TestLargestContextNoAnswer checks the cases where no answer is possible: no
// context at all, unknown geometry, and the expert cache mode.
func TestLargestContextNoAnswer(t *testing.T) {
	c := testCoefficients()
	m := split96()
	cases := map[string]Input{
		"no context anywhere": {Engine: EngineVLLM, Model: Model{SizeBytes: 36864 * mib, OnDisk: true, Geometry: moeGeometry()}, Machine: m},
		"unknown geometry": {Engine: EngineBasalt, Model: func() Model {
			mm := fp4Pack()
			mm.Geometry = Geometry{}
			return mm
		}(), Settings: basaltCap(8), Machine: m},
		"expert cache mode": {Engine: EngineLlamaCpp, Model: bigGGUF(),
			Settings: Settings{CPUMoE: true, ExpertCacheBytes: ptr(int64(83304 * mib)), ContextTokens: 8192}, Machine: m},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			for _, cf := range LargestContext(in, c) {
				if cf.Tokens != 0 || cf.BoundBy != "" {
					t.Errorf("%s: answer %d by %q, want no answer", cf.KType, cf.Tokens, cf.BoundBy)
				}
			}
		})
	}
}

// TestSmallerCacheTypeLongerContext checks that a cache type with fewer bytes
// per element never gives a shorter answer.
func TestSmallerCacheTypeLongerContext(t *testing.T) {
	c := testCoefficients()
	in := Input{Engine: EngineBasalt, Model: bigPack(), Settings: basaltCap(8), Machine: split96()}
	cfs := LargestContext(in, c)
	ec, _ := c.engine(EngineBasalt)
	bytesOf := map[string]int64{}
	for _, ty := range ec.KVTypes {
		b, ok := kvBytes(1, in.Model.Geometry, kt(ty.Num, ty.Den), kt(ty.Num, ty.Den))
		if !ok {
			t.Fatalf("no bytes for %s", ty.Name)
		}
		bytesOf[ty.Name] = b
	}
	for _, a := range cfs {
		for _, b := range cfs {
			if bytesOf[a.KType] <= bytesOf[b.KType] && a.Tokens < b.Tokens {
				t.Errorf("%s (%d bytes) gives %d tokens, less than %s (%d bytes) with %d",
					a.KType, bytesOf[a.KType], a.Tokens, b.KType, bytesOf[b.KType], b.Tokens)
			}
		}
	}
}

// TestLargestContextUnknownEngine checks that an engine without a table gives an
// empty answer, not a nil one.
func TestLargestContextUnknownEngine(t *testing.T) {
	got := LargestContext(Input{Engine: "nope"}, testCoefficients())
	if got == nil || len(got) != 0 {
		t.Errorf("got %v, want an empty non-nil slice", got)
	}
}

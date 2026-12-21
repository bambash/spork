package catalog_test

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/catalog"
	"github.com/bambash/spork/internal/fit"
)

const mib = int64(1) << 20

// rawFit returns the coefficient file as it ships.
func rawFit(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("fit.json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// fitMap decodes the coefficient file into generic maps, so a test can change
// one field and encode it again.
func fitMap(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rawFit(t), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func encodeMap(t *testing.T, m map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// engineMap returns the object of an engine in the generic map.
func engineMap(t *testing.T, m map[string]any, engine string) map[string]any {
	t.Helper()
	for _, e := range m["engines"].([]any) {
		if obj := e.(map[string]any); obj["engine"] == engine {
			return obj
		}
	}
	t.Fatalf("no engine %q in the file", engine)
	return nil
}

func TestEmbeddedFitCoefficientsPassValidation(t *testing.T) {
	c, err := catalog.FitCoefficients()
	if err != nil {
		t.Fatalf("the embedded coefficients: %v", err)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("the embedded coefficients fail Validate: %v", err)
	}
	if len(c.Engines) != 3 {
		t.Errorf("the embedded coefficients hold %d engines, want 3", len(c.Engines))
	}
}

// The field notes of the page-lock rule, the reserves of the expert cache and
// the disk cache of vLLM are asserted as numbers. A change of the file must
// change these, on purpose.
func TestFitCoefficientsHoldTheFieldNotes(t *testing.T) {
	c, err := catalog.FitCoefficients()
	if err != nil {
		t.Fatal(err)
	}
	want := []fit.LockedPoint{
		{WindowsRAMMiB: 31222, LockedMiB: 8192, Loaded: true, FieldNote: "FN-46"},
		{WindowsRAMMiB: 31222, LockedMiB: 12288, Loaded: false, FieldNote: "FN-46"},
		{WindowsRAMMiB: 31222, LockedMiB: 16384, Loaded: false, FieldNote: "FN-46"},
		{WindowsRAMMiB: 47606, LockedMiB: 10240, Loaded: true, FieldNote: "FN-46"},
		{WindowsRAMMiB: 47606, LockedMiB: 16384, Loaded: true, FieldNote: "FN-46"},
		{WindowsRAMMiB: 47606, LockedMiB: 20480, Loaded: false, FieldNote: "FN-46"},
		{WindowsRAMMiB: 31232, LockedMiB: 8499, Loaded: true, FieldNote: "FN-08"},
		{WindowsRAMMiB: 31232, LockedMiB: 13004, Loaded: false, FieldNote: "FN-08"},
	}
	if len(c.LockedRAMPoints) != len(want) {
		t.Fatalf("%d locked points, want %d", len(c.LockedRAMPoints), len(want))
	}
	for i, p := range want {
		if got := c.LockedRAMPoints[i]; got != p {
			t.Errorf("locked point %d is %+v, want %+v", i, got, p)
		}
	}

	var llama, vllm *fit.EngineCoefficients
	for i := range c.Engines {
		switch c.Engines[i].Engine {
		case fit.EngineLlamaCpp:
			llama = &c.Engines[i]
		case fit.EngineVLLM:
			vllm = &c.Engines[i]
		}
	}
	if llama == nil || vllm == nil {
		t.Fatal("the file lacks the llama.cpp or the vLLM engine")
	}
	reserves := map[string]int64{}
	for _, r := range llama.ExpertCacheReserves {
		if r.FieldNote != "FN-51" {
			t.Errorf("expert reserve %v cites %q, want FN-51", r.QuantPrefixes, r.FieldNote)
		}
		for _, p := range r.QuantPrefixes {
			reserves[p] = r.ReserveMiB
		}
	}
	if got := reserves["IQ1"]; got != 15000 {
		t.Errorf("1-bit expert reserve is %d MiB, want 15000", got)
	}
	if got := reserves["IQ2"]; got != 18000 {
		t.Errorf("2-bit expert reserve is %d MiB, want 18000", got)
	}
	if got := vllm.EngineCacheMiB.Value; got != 29696 {
		t.Errorf("vLLM disk cache is %d MiB, want 29696", got)
	}
	if got := vllm.EngineCacheMiB.Provenance.FieldNote; got != "FN-64" {
		t.Errorf("vLLM disk cache cites %q, want FN-64", got)
	}
}

// The file holds the same number that the tests of the fit package hold. The
// fit package cannot share its test helper, so this test copies the helper
// field by field, and it checks the verdicts that both tables give.
func TestEmbeddedFitMatchesTheTestedNumbers(t *testing.T) {
	embedded, err := catalog.FitCoefficients()
	if err != nil {
		t.Fatal(err)
	}
	tested := testedFitCoefficients()
	if embedded.SchemaVersion != tested.SchemaVersion || embedded.Version != tested.Version {
		t.Errorf("schema or version differs: %d/%d, tested %d/%d",
			embedded.SchemaVersion, embedded.Version, tested.SchemaVersion, tested.Version)
	}
	if embedded.TightMargin != tested.TightMargin {
		t.Errorf("tight margin is %+v, tested %+v", embedded.TightMargin, tested.TightMargin)
	}
	if !reflect.DeepEqual(embedded.LockedRAMPoints, tested.LockedRAMPoints) {
		t.Errorf("locked points differ: %+v, tested %+v", embedded.LockedRAMPoints, tested.LockedRAMPoints)
	}
	for _, want := range tested.Engines {
		got, ok := engineOf(embedded, want.Engine)
		if !ok {
			t.Errorf("engine %q is missing", want.Engine)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("engine %q differs from the tested numbers:\n got %+v\nwant %+v", want.Engine, got, want)
		}
	}

	inputs := []fit.Input{
		{Engine: fit.EngineBasalt, Model: fitPack("MXFP8", 63386*mib), Settings: fit.Settings{
			ContextTokens: 1048576, KType: "int8", VType: "int8", ResidentBudgetBytes: ptr(8192 * mib),
		}, Machine: fitSplit96()},
		{Engine: fit.EngineBasalt, Model: fitPack("NVFP4", 20070*mib), Machine: fitSplit80()},
		{Engine: fit.EngineLlamaCpp, Model: fitGGUF("IQ1_M", 112640*mib), Settings: fit.Settings{
			ContextTokens: 8192, KType: "q8_0", VType: "q8_0",
		}, Machine: fitSplit96()},
		{Engine: fit.EngineVLLM, Model: fitCheckpoint(36864 * mib), Settings: fit.Settings{
			ContextTokens: 65536, KType: "fp8", VType: "fp8",
		}, Machine: fitSplit96()},
	}
	for i, in := range inputs {
		a := fit.Evaluate(in, embedded)
		b := fit.Evaluate(in, tested)
		if len(a.Limits) != 5 {
			t.Fatalf("input %d: verdict has %d limits, want 5", i, len(a.Limits))
		}
		if !reflect.DeepEqual(a, b) {
			t.Errorf("input %d: the embedded table gives %s, the tested table %s", i, a.Label, b.Label)
		}
	}
}

// TestFitCoefficientsRefuseUnknownField checks the strict decode at the top,
// inside an engine and inside a scalar.
func TestFitCoefficientsRefuseUnknownField(t *testing.T) {
	raw := rawFit(t)
	cases := map[string][]byte{
		"top level": []byte(strings.Replace(string(raw), "{", `{"bogus": 1,`, 1)),
		"in an engine": func() []byte {
			m := fitMap(t)
			engineMap(t, m, "basalt")["bogus"] = 1
			return encodeMap(t, m)
		}(),
		"in a scalar": func() []byte {
			m := fitMap(t)
			engineMap(t, m, "vllm")["default_kv_type"].(map[string]any)["bogus"] = 1
			return encodeMap(t, m)
		}(),
	}
	for name, data := range cases {
		if _, err := catalog.ParseFitCoefficients(data); err == nil {
			t.Errorf("an unknown field %s is accepted", name)
		}
	}
}

// TestFitCoefficientsRefuseMissingEngine removes each engine in turn.
func TestFitCoefficientsRefuseMissingEngine(t *testing.T) {
	for _, name := range []string{"basalt", "llamacpp", "vllm"} {
		m := fitMap(t)
		var kept []any
		for _, e := range m["engines"].([]any) {
			if e.(map[string]any)["engine"] != name {
				kept = append(kept, e)
			}
		}
		m["engines"] = kept
		if _, err := catalog.ParseFitCoefficients(encodeMap(t, m)); err == nil {
			t.Errorf("a file without %s is accepted", name)
		}
	}
}

func TestFitCoefficientsRefuseASecondValue(t *testing.T) {
	data := append(append([]byte{}, rawFit(t)...), []byte("\n{}")...)
	if _, err := catalog.ParseFitCoefficients(data); err == nil {
		t.Error("a file with a second JSON value is accepted")
	}
}

func TestFitCoefficientsRefuseAFileOverTheLimit(t *testing.T) {
	data := make([]byte, catalog.MaxFileBytes+1)
	if _, err := catalog.ParseFitCoefficients(data); err == nil {
		t.Error("a file over the limit is accepted")
	}
}

// TestFitCoefficientsEveryValueHasProvenance checks that each number of the
// file names its source, through the file and not through the Go types.
func TestFitCoefficientsEveryValueHasProvenance(t *testing.T) {
	m := fitMap(t)
	hasProvenance := func(path string, obj map[string]any) {
		p, ok := obj["provenance"].(map[string]any)
		if !ok || (p["field_note"] == nil && p["source"] == nil && p["estimate"] != true) {
			t.Errorf("%s has no provenance", path)
		}
	}
	hasProvenance("tight_margin", m["tight_margin"].(map[string]any))
	for _, e := range m["engines"].([]any) {
		obj := e.(map[string]any)
		name := obj["engine"].(string)
		for _, k := range []string{"gpu_overhead_mib", "engine_process_mib", "ram_floor_mib", "engine_cache_mib",
			"default_context_tokens", "default_max_running", "default_kv_type", "gpu_memory_utilization_per_mille"} {
			hasProvenance(name+"."+k, obj[k].(map[string]any))
		}
		for _, kv := range obj["kv_types"].([]any) {
			hasProvenance(name+".kv_types "+kv.(map[string]any)["name"].(string), kv.(map[string]any))
		}
	}
}

// TestFitCoefficientsRefuseWhatIsNotSourced removes the provenance of a scalar,
// which the fit package would not see.
func TestFitCoefficientsRefuseWhatIsNotSourced(t *testing.T) {
	m := fitMap(t)
	engineMap(t, m, "vllm")["default_kv_type"].(map[string]any)["provenance"] = map[string]any{}
	if _, err := catalog.ParseFitCoefficients(encodeMap(t, m)); err == nil {
		t.Error("a scalar without provenance is accepted")
	}
}

// TestFitCoefficientsNameNoPrivatePathOrHost applies the same patterns as the
// test of the catalog file.
func TestFitCoefficientsNameNoPrivatePathOrHost(t *testing.T) {
	raw := rawFit(t)
	refused := []struct {
		name string
		re   *regexp.Regexp
	}{
		{"a backslash", regexp.MustCompile(`\\`)},
		{"a drive letter", regexp.MustCompile(`(?i)\b[a-z]:[\\/]`)},
		{"a folder of users", regexp.MustCompile(`(?i)(^|[^a-z])(users|home|documents)/`)},
		{"an address", regexp.MustCompile(`://`)},
		{"a local host", regexp.MustCompile(`(?i)localhost|\.local\b|\.lan\b|\.internal\b|\b127\.0\.0\.1\b|\b192\.168\.|\b10\.\d+\.\d+\.\d+\b`)},
	}
	for _, r := range refused {
		if loc := r.re.FindIndex(raw); loc != nil {
			t.Errorf("the coefficient file holds %s: %q", r.name, raw[loc[0]:loc[1]])
		}
	}
}

func engineOf(c fit.Coefficients, e fit.Engine) (fit.EngineCoefficients, bool) {
	for _, ec := range c.Engines {
		if ec.Engine == e {
			return ec, true
		}
	}
	return fit.EngineCoefficients{}, false
}

// testedFitCoefficients is the table of the fit package's test helper, copied
// field by field. Each value keeps the note of the helper.
func testedFitCoefficients() fit.Coefficients {
	return fit.Coefficients{
		SchemaVersion: 1,
		Version:       1,
		TightMargin:   fit.TightMargin{PerMille: 50, Provenance: fit.Provenance{Estimate: true}},
		LockedRAMPoints: []fit.LockedPoint{
			{WindowsRAMMiB: 31222, LockedMiB: 8192, Loaded: true, FieldNote: "FN-46"},
			{WindowsRAMMiB: 31222, LockedMiB: 12288, Loaded: false, FieldNote: "FN-46"},
			{WindowsRAMMiB: 31222, LockedMiB: 16384, Loaded: false, FieldNote: "FN-46"},
			{WindowsRAMMiB: 47606, LockedMiB: 10240, Loaded: true, FieldNote: "FN-46"},
			{WindowsRAMMiB: 47606, LockedMiB: 16384, Loaded: true, FieldNote: "FN-46"},
			{WindowsRAMMiB: 47606, LockedMiB: 20480, Loaded: false, FieldNote: "FN-46"},
			{WindowsRAMMiB: 31232, LockedMiB: 8499, Loaded: true, FieldNote: "FN-08"},
			{WindowsRAMMiB: 31232, LockedMiB: 13004, Loaded: false, FieldNote: "FN-08"},
		},
		Engines: []fit.EngineCoefficients{
			{
				Engine:           fit.EngineBasalt,
				GPUOverheadMiB:   fit.Coefficient{Value: 2048, Provenance: fit.Provenance{FieldNote: "FN-39", Estimate: true}},
				EngineProcessMiB: fit.Coefficient{Value: 2048, Provenance: fit.Provenance{Estimate: true}},
				RAMFloorMiB:      fit.Coefficient{Value: 2048, Provenance: fit.Provenance{Source: "Basalt schema default of ram-reserve-mib"}},
				EngineCacheMiB:   fit.Coefficient{Value: 0, Provenance: fit.Provenance{Source: "No cache known"}},
				// The Basalt schema default of max-context.
				DefaultContextTokens: 8192,
				DefaultMaxRunning:    1,
				DefaultKVType:        "fp16",
				KVTypes: []fit.CacheType{
					{Name: "fp16", Num: 2, Den: 1, Provenance: fit.Provenance{Source: "Basalt schema help of kv"}},
					{Name: "int8", Num: 1, Den: 1, Provenance: fit.Provenance{Source: "Basalt schema help of kv"}},
					{Name: "fp8", Num: 1, Den: 1, Provenance: fit.Provenance{Estimate: true}},
					{Name: "nvfp4", Num: 9, Den: 16, Provenance: fit.Provenance{Estimate: true}},
					{Name: "f32", Num: 4, Den: 1, Provenance: fit.Provenance{Estimate: true}},
				},
			},
			{
				Engine:           fit.EngineLlamaCpp,
				GPUOverheadMiB:   fit.Coefficient{Value: 2048, Provenance: fit.Provenance{Estimate: true}},
				EngineProcessMiB: fit.Coefficient{Value: 512, Provenance: fit.Provenance{Estimate: true}},
				RAMFloorMiB:      fit.Coefficient{Value: 0, Provenance: fit.Provenance{Source: "llama.cpp keeps no floor"}},
				EngineCacheMiB:   fit.Coefficient{Value: 0, Provenance: fit.Provenance{Source: "No cache known"}},
				DefaultKVType:    "f16",
				KVTypes: []fit.CacheType{
					{Name: "f16", Num: 2, Den: 1, Provenance: fit.Provenance{Source: "GGML block size"}},
					{Name: "bf16", Num: 2, Den: 1, Provenance: fit.Provenance{Source: "GGML block size"}},
					{Name: "f32", Num: 4, Den: 1, Provenance: fit.Provenance{Source: "GGML block size"}},
					{Name: "q8_0", Num: 34, Den: 32, Provenance: fit.Provenance{Source: "GGML block size"}},
					{Name: "q4_0", Num: 18, Den: 32, Provenance: fit.Provenance{Source: "GGML block size"}},
				},
				ExpertCacheReserves: []fit.ExpertReserve{
					{QuantPrefixes: []string{"IQ1", "TQ1"}, ReserveMiB: 15000, FieldNote: "FN-51"},
					{QuantPrefixes: []string{"IQ2", "Q2"}, ReserveMiB: 18000, FieldNote: "FN-51"},
				},
			},
			{
				Engine:                       fit.EngineVLLM,
				GPUOverheadMiB:               fit.Coefficient{Value: 4096, Provenance: fit.Provenance{Estimate: true}},
				EngineProcessMiB:             fit.Coefficient{Value: 4096, Provenance: fit.Provenance{Estimate: true}},
				RAMFloorMiB:                  fit.Coefficient{Value: 0, Provenance: fit.Provenance{Source: "vLLM keeps no floor"}},
				EngineCacheMiB:               fit.Coefficient{Value: 29696, Provenance: fit.Provenance{FieldNote: "FN-64"}},
				DefaultKVType:                "auto",
				GPUMemoryUtilizationPerMille: 920,
				KVTypes: []fit.CacheType{
					{Name: "bfloat16", Num: 2, Den: 1, Provenance: fit.Provenance{Source: "vLLM cache dtype"}},
					{Name: "fp8", Num: 1, Den: 1, Provenance: fit.Provenance{Source: "vLLM cache dtype"}},
					{Name: "auto", Num: 2, Den: 1, Provenance: fit.Provenance{Estimate: true}},
				},
			},
		},
	}
}

// The fixtures of the tests of the fit package. The names are invented, and
// the sizes are the ones that the field notes record or that are invented.

func fitSplit96() fit.Machine {
	return fit.Machine{
		GPUShareBytes:     98304 * mib,
		WindowsRAMBytes:   31222 * mib,
		AvailableRAMBytes: ptr(20480 * mib),
		CommitChargeBytes: ptr(10240 * mib),
		CommitLimitBytes:  ptr(129526 * mib),
		DiskFreeBytes:     ptr(512000 * mib),
	}
}

func fitSplit80() fit.Machine {
	return fit.Machine{
		GPUShareBytes:     81920 * mib,
		WindowsRAMBytes:   47606 * mib,
		AvailableRAMBytes: ptr(34816 * mib),
		CommitChargeBytes: ptr(10240 * mib),
		CommitLimitBytes:  ptr(145910 * mib),
		DiskFreeBytes:     ptr(512000 * mib),
	}
}

func fitPack(quant string, size int64) fit.Model {
	return fit.Model{Format: "pack", SizeBytes: size, OnDisk: true, Quant: quant, Geometry: fitMoE()}
}

func fitGGUF(quant string, size int64) fit.Model {
	return fit.Model{Format: "gguf", SizeBytes: size, OnDisk: true, Quant: quant, Geometry: fitMLA()}
}

func fitCheckpoint(size int64) fit.Model {
	return fit.Model{Format: "safetensors", SizeBytes: size, OnDisk: true, Quant: "FP8", Geometry: fitMoE()}
}

func fitMoE() fit.Geometry {
	return fit.Geometry{Layers: 10, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256}
}

func fitMLA() fit.Geometry {
	return fit.Geometry{Layers: 61, KVLayers: 61, LatentDim: 576}
}

// ptr returns a pointer to a copy of v.
func ptr[T any](v T) *T {
	return &v
}

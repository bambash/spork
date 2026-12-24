package advisor

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

const exitWrongProcessor = 0xC000007B

// marker is a text that the privacy tests put in a log line. No advice may
// hold it.
const marker = "spork-marker-7f3a-probe"

// excerpt returns the lines of the built log excerpt of a rule.
func excerpt(t *testing.T, code Code) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", string(code)+".txt"))
	if err != nil {
		t.Fatalf("read the excerpt of %s: %v", code, err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// allCodes lists the rules in the order of Rules. A test checks it.
var allCodes = []Code{
	"library_wrong_processor", "model_not_supported", "ready_timeout", "engine_fault", "model_file",
	"architecture_unknown", "expert_cache_memory", "gpu_memory", "weights_over_gpu_memory", "vllm_host_memory", "locked_ram", "commit_limit",
	"ram_tier_too_large", "ram_ran_out", "windows_ram", "python_module_missing", "cublas_missing", "driver_too_old",
	"basalt_ram_tier", "out_of_memory", "cuda_runtime_missing", "library_missing",
	"setting_refused", "port_in_use", "crash", "unknown",
}

// ruleCase is an input that must get the code, and whether its advice is certain.
type ruleCase struct {
	code    Code
	in      Input
	certain bool
}

// ruleCases returns one input for each rule. The inputs name no system, so the
// Windows texts apply to them. TestAdviseEveryRule runs them on every system.
func ruleCases() []ruleCase {
	return []ruleCase{
		{"library_wrong_processor", Input{Engine: engine.LlamaCpp, Class: engine.ExitMissingLibrary, ExitCode: exitWrongProcessor, ExitKnown: true}, true},
		{"model_not_supported", Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 2, ExitKnown: true}, false},
		{"ready_timeout", Input{Engine: engine.Basalt, Failure: apitypes.FailureReadyTimeout, Class: engine.ExitUnknown}, true},
		{"engine_fault", Input{Engine: engine.Basalt, Failure: FailureEngineFault, Class: engine.ExitUnknown}, false},
		{"model_file", Input{Engine: engine.LlamaCpp, Class: engine.ExitRefusedSetting, ExitCode: 1, ExitKnown: true}, true},
		{"architecture_unknown", Input{Engine: engine.LlamaCpp, Class: engine.ExitRefusedSetting, ExitCode: 1, ExitKnown: true}, true},
		{"expert_cache_memory", Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true, Settings: []string{"moe-cache-mib"}}, false},
		{"gpu_memory", Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, false},
		{"weights_over_gpu_memory", Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 78, ExitKnown: true}, true},
		{"vllm_host_memory", Input{Engine: engine.VLLM, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, false},
		{"locked_ram", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, true},
		{"commit_limit", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, true},
		{"ram_tier_too_large", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, true},
		{"ram_ran_out", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, true},
		{"windows_ram", Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, false},
		{"python_module_missing", Input{Engine: engine.VLLM, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true}, false},
		{"cublas_missing", Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true}, true},
		{"driver_too_old", Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true}, true},
		{"basalt_ram_tier", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, false},
		{"out_of_memory", Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, false},
		{"cuda_runtime_missing", Input{Engine: engine.LlamaCpp, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true}, false},
		{"library_missing", Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true}, false},
		{"setting_refused", Input{Engine: engine.LlamaCpp, Class: engine.ExitRefusedSetting, ExitCode: 1, ExitKnown: true, Settings: []string{"ctx-size-limit"}}, true},
		{"port_in_use", Input{Engine: engine.LlamaCpp, Class: engine.ExitPortInUse, ExitCode: 1, ExitKnown: true}, true},
		{"crash", Input{Engine: engine.LlamaCpp, Class: engine.ExitCrash, ExitCode: -1, ExitKnown: true}, true},
		{"unknown", Input{Engine: engine.Basalt, Class: engine.ExitUnknown, ExitCode: 1, ExitKnown: true}, false},
	}
}

// TestAdviseEveryRule holds the code and the certainty of each rule on every
// system. The system changes the texts, never the cause.
func TestAdviseEveryRule(t *testing.T) {
	for _, goos := range []string{"", "windows", "linux"} {
		label := goos
		if label == "" {
			label = "unset"
		}
		for _, tc := range ruleCases() {
			t.Run(label+"/"+string(tc.code), func(t *testing.T) {
				in := tc.in
				in.GOOS = goos
				in.LogTail = excerpt(t, tc.code)
				got := Advise(in)
				if got.Code != tc.code {
					t.Fatalf("code = %q, want %q", got.Code, tc.code)
				}
				if got.Certain != tc.certain {
					t.Errorf("certain = %v, want %v", got.Certain, tc.certain)
				}
				if got.Cause == "" || got.NextStep == "" || got.Action == ActionNone {
					t.Errorf("advice is incomplete: %+v", got)
				}
			})
		}
	}
}

// nearMiss is an input that is close to a rule. It must get the code want.
type nearMiss struct {
	name string
	in   Input
	log  []string
	want Code
}

func TestNearMissDoesNotMatch(t *testing.T) {
	driverOld := Facts{DriverVersion: "612.40"}
	driverNew := Facts{DriverVersion: "617.02"}
	tests := []nearMiss{
		{"exit 0xC0000135 is not the wrong processor", Input{Engine: engine.LlamaCpp, Class: engine.ExitMissingLibrary, ExitCode: 0xC0000135, ExitKnown: true}, excerpt(t, "library_wrong_processor"), "cuda_runtime_missing"},
		{"a pack line keeps exit 2 out of model_not_supported", Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 2, ExitKnown: true}, []string{"basalt: not a basalt model"}, "model_file"},
		{"a named option keeps exit 2 out of model_not_supported", Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 2, ExitKnown: true}, []string{"error: unrecognized option --ctx-size-limit"}, "setting_refused"},
		{"an unreadable command line is a refused setting, not a model", Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 2, ExitKnown: true}, []string{"error: unrecognized option"}, "setting_refused"},
		{"a timeout code is needed for ready_timeout", Input{Engine: engine.Basalt, Failure: "engine_exited", Class: engine.ExitUnknown}, excerpt(t, "ready_timeout"), "unknown"},
		{"a refused setting is not a bad model file", Input{Engine: engine.LlamaCpp, Class: engine.ExitRefusedSetting, ExitCode: 1, ExitKnown: true, Settings: []string{"ctx-size-limit"}}, excerpt(t, "setting_refused"), "setting_refused"},
		{"expert cache needs the setting", Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, excerpt(t, "expert_cache_memory"), "gpu_memory"},
		{"a GPU line under a crash is a crash", Input{Engine: engine.LlamaCpp, Class: engine.ExitCrash, ExitCode: 1, ExitKnown: true}, excerpt(t, "gpu_memory"), "crash"},
		{"a host allocation line is not the GPU rule on Basalt", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, excerpt(t, "vllm_host_memory"), "basalt_ram_tier"},
		{"generic memory line is not locked RAM", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, []string{"basalt: out of memory while it loaded the weights"}, "basalt_ram_tier"},
		{"a healthy status line with a locking phrase is not locked RAM", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, []string{"basalt: page-lock limit 12288 MiB"}, "unknown"},
		{"a healthy status line with a commit phrase is not a commit limit", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, []string{"basalt: commit limit 98304 MiB", "basalt: ready"}, "unknown"},
		{"generic memory line is not a commit limit", Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, []string{"llama_model_load: out of memory"}, "out_of_memory"},
		{"an unable-to-allocate line is the generic out of memory", Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, excerpt(t, "out_of_memory"), "out_of_memory"},
		{"a vLLM library error is not a module", Input{Engine: engine.VLLM, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true}, []string{"error while loading shared libraries: libexample.so"}, "library_missing"},
		{"a cuBLAS line without a failure is not cuBLAS missing", Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true}, []string{"basalt: loading cublas64_13.dll"}, "library_missing"},
		{"a new driver is not too old", Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true, Facts: driverNew}, []string{"basalt: starting"}, "library_missing"},
		{"a RAM tier that is sent is not the cause", Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true, Settings: []string{"resident-budget-gib"}}, excerpt(t, "basalt_ram_tier"), "out_of_memory"},
		{"noise alone is not out of memory", Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true}, []string{"llama_params_fit: trying a 2048 MiB context: out of memory"}, "unknown"},
		{"a CUDA runtime is not needed for Basalt", Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true}, excerpt(t, "cuda_runtime_missing"), "library_missing"},
		{"a missing library is not a wrong processor", Input{Engine: engine.LlamaCpp, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true}, excerpt(t, "library_missing"), "cuda_runtime_missing"},
		{"a pack line is a model file, not a setting", Input{Engine: engine.LlamaCpp, Class: engine.ExitRefusedSetting, ExitCode: 1, ExitKnown: true}, excerpt(t, "model_file"), "model_file"},
		{"a port line under a crash is a crash", Input{Engine: engine.LlamaCpp, Class: engine.ExitCrash, ExitCode: 1, ExitKnown: true}, excerpt(t, "port_in_use"), "crash"},
		{"a crash line under unknown is unknown", Input{Engine: engine.LlamaCpp, Class: engine.ExitUnknown, ExitCode: 1, ExitKnown: true}, excerpt(t, "crash"), "unknown"},
		{"unknown is not a crash", Input{Engine: engine.Basalt, Class: engine.ExitCrash, ExitCode: 1, ExitKnown: true}, excerpt(t, "unknown"), "crash"},
		{"an old driver with a new branch is not too old", Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true, Facts: driverNew}, []string{"basalt: starting"}, "library_missing"},
		{"an old driver below R616 is probably too old", Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true, Facts: driverOld}, []string{"basalt: starting"}, "driver_too_old"},
		{"10 MiB free is not zero free", Input{Engine: engine.Basalt, ExitCode: 1, ExitKnown: true}, []string{"basalt museglimmer: --max-context 1048576 needs 9216 MiB, 10 MiB available; lower --max-context"}, "unknown"},
		{"100 MiB free is not zero free", Input{Engine: engine.Basalt, ExitCode: 1, ExitKnown: true}, []string{"basalt museglimmer: --max-context 1048576 needs 9216 MiB, 100 MiB available; lower --max-context"}, "unknown"},
		{"1000 MiB free is not zero free", Input{Engine: engine.Basalt, ExitCode: 1, ExitKnown: true}, []string{"basalt museglimmer: --max-context 1048576 needs 9216 MiB, 1000 MiB available; lower --max-context"}, "unknown"},
		{"512 MiB free is not zero free", Input{Engine: engine.Basalt, ExitCode: 1, ExitKnown: true}, []string{"basalt museglimmer: --max-context 1048576 needs 9216 MiB, 512 MiB available; lower --max-context"}, "unknown"},
		{"a KV line is a shorter context, not no room", Input{Engine: engine.Basalt, ExitCode: 1, ExitKnown: true}, []string{"basalt museglimmer: needs 9216 MiB of KV, 0 MiB available; lower --max-context or --max-running"}, "unknown"},
		{"the right line from llama.cpp is not the Basalt rule", Input{Engine: engine.LlamaCpp, ExitCode: 1, ExitKnown: true}, excerpt(t, "weights_over_gpu_memory"), "unknown"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			in.LogTail = tc.log
			if got := Advise(in); got.Code != tc.want {
				t.Errorf("code = %q, want %q", got.Code, tc.want)
			}
		})
	}
}

func TestEveryRuleHasACase(t *testing.T) {
	seen := map[Code]bool{}
	for _, r := range Rules() {
		seen[r.Code] = true
		if _, err := os.Stat(filepath.Join("testdata", string(r.Code)+".txt")); err != nil {
			t.Errorf("rule %s has no excerpt: %v", r.Code, err)
		}
	}
	for _, code := range allCodes {
		if !seen[code] {
			t.Errorf("code %s is not a rule", code)
		}
	}
}

func TestCodesAreUniqueAndStable(t *testing.T) {
	var got []Code
	for _, r := range Rules() {
		got = append(got, r.Code)
	}
	if !slices.Equal(got, allCodes) {
		t.Errorf("codes = %v\nwant    %v", got, allCodes)
	}
	seen := map[Code]bool{}
	for _, c := range got {
		if seen[c] {
			t.Errorf("code %s is not unique", c)
		}
		seen[c] = true
	}
}

func TestEveryRuleCitesASource(t *testing.T) {
	for _, r := range Rules() {
		if r.FieldNote == "" && r.Source == "" {
			t.Errorf("rule %s cites no field note and no source", r.Code)
		}
		if r.Cause == "" || r.NextStep == "" || r.Action == ActionNone {
			t.Errorf("rule %s is incomplete", r.Code)
		}
	}
}

// TestNotCertainSaysProbably holds for every rule: a cause that is not
// certain says "probably", except the rule unknown, which says that Spork
// does not know.
func TestNotCertainSaysProbably(t *testing.T) {
	for _, r := range Rules() {
		if r.Certain {
			continue
		}
		texts := []string{r.Cause, r.CauseProbably}
		said := false
		for _, text := range texts {
			if strings.Contains(text, "probably") || strings.Contains(text, "does not know") {
				said = true
			}
		}
		if !said {
			t.Errorf("rule %s is not certain, so its cause must say probably or that Spork does not know", r.Code)
		}
	}
}

func TestCrashIsTheFact(t *testing.T) {
	var crash Rule
	for _, r := range Rules() {
		if r.Code == "crash" {
			crash = r
		}
	}
	if !crash.Certain || strings.Contains(crash.Cause, "probably") {
		t.Errorf("crash = %+v, want a certain cause with no probably", crash)
	}
	if strings.Contains(crash.Cause, "log") {
		t.Errorf("crash cause %q claims something about the log", crash.Cause)
	}
}

func TestRulesReturnCopies(t *testing.T) {
	first := Rules()
	for i := range first {
		for j := range first[i].Patterns {
			first[i].Patterns[j] = "changed"
		}
		for j := range first[i].WordPatterns {
			first[i].WordPatterns[j] = "changed"
		}
	}
	for _, r := range Rules() {
		for _, p := range append(r.Patterns, r.WordPatterns...) {
			if p == "changed" {
				t.Fatalf("rule %s shares a pattern slice with the caller", r.Code)
			}
		}
	}
}

func TestNoiseIsNeverTheCause(t *testing.T) {
	in := Input{
		Engine:    engine.LlamaCpp,
		Class:     engine.ExitOutOfMemory,
		ExitCode:  1,
		ExitKnown: true,
		LogTail: []string{
			"llama_params_fit: trying 40960 MiB: out of memory",
			"llama_params_fit: trial did not fit",
		},
	}
	got := Advise(in)
	if got.Code != "unknown" {
		t.Errorf("code = %q, want unknown", got.Code)
	}
	if want := []int{0, 1}; !slices.Equal(got.Harmless, want) {
		t.Errorf("harmless = %v, want %v", got.Harmless, want)
	}
}

func TestNoiseLinesAreSetAsideWithARealCause(t *testing.T) {
	in := Input{
		Engine:    engine.LlamaCpp,
		Class:     engine.ExitOutOfMemory,
		ExitCode:  1,
		ExitKnown: true,
		LogTail: []string{
			"llama_params_fit: trying 40960 MiB: out of memory",
			"llama_model_load: error loading model: unable to allocate CUDA0 buffer",
		},
	}
	got := Advise(in)
	if got.Code != "out_of_memory" {
		t.Errorf("code = %q, want out_of_memory", got.Code)
	}
	if want := []int{0}; !slices.Equal(got.Harmless, want) {
		t.Errorf("harmless = %v, want %v", got.Harmless, want)
	}
}

func TestNoiseOnlyForLlamaCpp(t *testing.T) {
	in := Input{
		Engine:    engine.Basalt,
		Class:     engine.ExitOutOfMemory,
		ExitCode:  1,
		ExitKnown: true,
		LogTail:   []string{"llama_params_fit: trying a context"},
	}
	if got := Advise(in); len(got.Harmless) != 0 {
		t.Errorf("harmless = %v, want none for Basalt", got.Harmless)
	}
}

func TestHarmlessIsNeverNil(t *testing.T) {
	if got := Advise(Input{Engine: engine.Basalt}); got.Harmless == nil {
		t.Error("harmless is nil, want an empty slice")
	}
}

func TestUnknownIsHonest(t *testing.T) {
	got := Advise(Input{Engine: engine.Basalt, Class: engine.ExitUnknown})
	if got.Code != "unknown" || got.Certain {
		t.Errorf("advice = %+v, want uncertain unknown", got)
	}
	if !strings.Contains(got.Cause, "does not know") {
		t.Errorf("cause = %q, want the honest cause", got.Cause)
	}
	if got.Action != ActionReport {
		t.Errorf("action = %q, want report", got.Action)
	}
}

func TestFallbackForNothingMatches(t *testing.T) {
	got := Advise(Input{Engine: engine.Fake})
	if got.Code != "unknown" || got.Cause == "" || got.NextStep == "" {
		t.Errorf("advice = %+v, want the fallback", got)
	}
}

func TestLastCauseWins(t *testing.T) {
	gpuFirst := []string{"cudaMalloc failed: out of memory", "error: not enough memory"}
	gpuLast := []string{"error: not enough memory", "cudaMalloc failed: out of memory"}
	tests := []struct {
		name string
		log  []string
		want Code
	}{
		{"the RAM line comes last", gpuFirst, "windows_ram"},
		{"the GPU line comes last", gpuLast, "gpu_memory"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true, LogTail: tc.log}
			if got := Advise(in); got.Code != tc.want {
				t.Errorf("code = %q, want %q", got.Code, tc.want)
			}
		})
	}
}

// TestHostAllocationOutranksGPU holds in both line orders.
func TestHostAllocationOutranksGPU(t *testing.T) {
	host := "RuntimeError: cumemHostAlloc failed"
	gpu := "cuda out of memory"
	for _, log := range [][]string{{host, gpu}, {gpu, host}} {
		in := Input{Engine: engine.VLLM, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true, LogTail: log}
		if got := Advise(in); got.Code != "vllm_host_memory" {
			t.Errorf("log %q: code = %q, want vllm_host_memory", log, got.Code)
		}
	}
}

// TestPortThenMemoryFollowsTheClass holds in both line orders: the class decides
// which rules may match.
func TestPortThenMemoryFollowsTheClass(t *testing.T) {
	port := "couldn't bind HTTP server socket, port: 9"
	gpu := "cudaMalloc failed: out of memory"
	tests := []struct {
		name  string
		class engine.ExitClass
		want  Code
	}{
		{"a port class with a memory line", engine.ExitPortInUse, "port_in_use"},
		{"a memory class with a port line", engine.ExitOutOfMemory, "gpu_memory"},
	}
	for _, tc := range tests {
		for _, log := range [][]string{{port, gpu}, {gpu, port}} {
			in := Input{Engine: engine.LlamaCpp, Class: tc.class, ExitCode: 1, ExitKnown: true, LogTail: log}
			if got := Advise(in); got.Code != tc.want {
				t.Errorf("%s, log %q: code = %q, want %q", tc.name, log, got.Code, tc.want)
			}
		}
	}
}

// TestExplicitCauseSurvivesTheMemoryGuard holds for a timeout and an exit code
// when the class says out of memory and the log has only noise.
func TestExplicitCauseSurvivesTheMemoryGuard(t *testing.T) {
	noise := []string{"llama_params_fit: trying 40960 MiB: out of memory"}
	timeout := Input{Engine: engine.LlamaCpp, Failure: apitypes.FailureReadyTimeout, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true, LogTail: noise}
	if got := Advise(timeout); got.Code != "ready_timeout" {
		t.Errorf("timeout: code = %q, want ready_timeout", got.Code)
	}
	wrong := Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: exitWrongProcessor, ExitKnown: true, LogTail: noise}
	if got := Advise(wrong); got.Code != "library_wrong_processor" {
		t.Errorf("wrong processor: code = %q, want library_wrong_processor", got.Code)
	}
}

func TestRuleOrder(t *testing.T) {
	tests := []struct {
		name string
		in   Input
		log  []string
		want Code
	}{
		{
			name: "a pack line beats Basalt exit 2",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 2, ExitKnown: true},
			log:  []string{"basalt: not a basalt model"},
			want: "model_file",
		},
		{
			name: "the wrong processor code beats a cuBLAS line",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: exitWrongProcessor, ExitKnown: true},
			log:  []string{"basalt: cublas64_13.dll not found"},
			want: "library_wrong_processor",
		},
		{
			name: "the expert cache wins a tie with the GPU",
			in:   Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true, Settings: []string{"moe-cache-mib"}},
			log:  []string{"cudaMalloc failed: out of memory"},
			want: "expert_cache_memory",
		},
		{
			name: "a timeout beats an out of memory line",
			in:   Input{Engine: engine.LlamaCpp, Failure: apitypes.FailureReadyTimeout, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true},
			log:  []string{"cudaMalloc failed: out of memory"},
			want: "ready_timeout",
		},
		{
			name: "no room for the context, exit 78",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 78, ExitKnown: true},
			log:  excerpt(t, "weights_over_gpu_memory"),
			want: "weights_over_gpu_memory",
		},
		{
			name: "no room for the context, exit 2",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 2, ExitKnown: true},
			log:  excerpt(t, "weights_over_gpu_memory"),
			want: "weights_over_gpu_memory",
		},
		{
			name: "no room, the KV line of another model with fp8",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 78, ExitKnown: true},
			log:  []string{"basalt gemma4: --max-context 262144 needs 9216 MiB, 0 MiB available; lower --max-context or use --kv fp8"},
			want: "weights_over_gpu_memory",
		},
		{
			name: "no room, the KV line of another model with int8",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 78, ExitKnown: true},
			log:  []string{"basalt mistral5: --max-context 262144 needs 9216 MiB, 0 MiB available; lower --max-context or use --kv int8"},
			want: "weights_over_gpu_memory",
		},
		{
			name: "no room, no exit code",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitUnknown},
			log:  excerpt(t, "weights_over_gpu_memory"),
			want: "weights_over_gpu_memory",
		},
		{
			name: "no room, a line with 10 MiB free first",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 78, ExitKnown: true},
			log:  []string{"basalt museglimmer: --max-context 1048576 needs 9216 MiB, 10 MiB available; lower --max-context", excerpt(t, "weights_over_gpu_memory")[2]},
			want: "weights_over_gpu_memory",
		},
		{
			name: "no room, a line with 10 MiB free last",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 78, ExitKnown: true},
			log:  []string{excerpt(t, "weights_over_gpu_memory")[2], "basalt museglimmer: --max-context 1048576 needs 9216 MiB, 10 MiB available; lower --max-context"},
			want: "weights_over_gpu_memory",
		},
		{
			name: "an image encoder line alone is not a memory failure",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true},
			log:  []string{"basalt museglimmer: image encoder: 1.2 GiB staged in page-locked RAM"},
			want: "unknown",
		},
		{
			name: "no room after an image encoder line in page-locked RAM",
			in:   Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true},
			log:  []string{"basalt museglimmer: image encoder: 1.2 GiB staged in page-locked RAM", excerpt(t, "weights_over_gpu_memory")[2]},
			want: "weights_over_gpu_memory",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			in.LogTail = tc.log
			if got := Advise(in); got.Code != tc.want {
				t.Errorf("code = %q, want %q", got.Code, tc.want)
			}
		})
	}
}

// TestBarePhraseAfterARealErrorIsNotTheCause: a healthy status line that holds
// a bare phrase does not change the cause that a real error line names.
func TestBarePhraseAfterARealErrorIsNotTheCause(t *testing.T) {
	in := Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true,
		LogTail: []string{"basalt: cannot pin 6144 MiB of host memory", "basalt: free commit 4096 MiB"}}
	if got := Advise(in); got.Code != "locked_ram" {
		t.Errorf("code = %q, want locked_ram", got.Code)
	}
}

func TestNoBlameFallsToSettingWhenNoOptionIsNamed(t *testing.T) {
	in := Input{Engine: engine.Basalt, Class: engine.ExitRefusedSetting, ExitCode: 2, ExitKnown: true, LogTail: []string{"error: unrecognized option"}}
	got := Advise(in)
	if got.Code != "setting_refused" {
		t.Errorf("code = %q, want setting_refused", got.Code)
	}
	if got.Setting != "" {
		t.Errorf("setting = %q, want none: the start sent no key", got.Setting)
	}
}

func TestSettingNamedOnlyWhenSent(t *testing.T) {
	log := []string{"error: invalid argument: --ctx-size-limit"}
	base := Input{Engine: engine.LlamaCpp, Class: engine.ExitRefusedSetting, ExitCode: 1, ExitKnown: true, LogTail: log}

	sent := base
	sent.Settings = []string{"ctx-size-limit"}
	got := Advise(sent)
	if got.Setting != "ctx-size-limit" || !strings.Contains(got.Cause, "ctx-size-limit") {
		t.Errorf("sent: setting = %q, cause = %q; want the name", got.Setting, got.Cause)
	}

	got = Advise(base)
	if got.Setting != "" || strings.Contains(got.Cause, "ctx-size-limit") || strings.Contains(got.NextStep, "ctx-size-limit") {
		t.Errorf("not sent: setting = %q; the name must not appear", got.Setting)
	}
}

func TestSystemAdviceLinksDoctor(t *testing.T) {
	for _, r := range Rules() {
		if r.Code != "commit_limit" && r.Code != "driver_too_old" {
			continue
		}
		if r.Action != ActionDoctor {
			t.Errorf("rule %s action = %q, want doctor", r.Code, r.Action)
		}
		for _, text := range []string{r.NextStep, r.NextStepProbably, r.NextStepNamed} {
			if strings.Contains(text, "Spork changes") || strings.Contains(text, "Spork will change") {
				t.Errorf("rule %s says that Spork changes a system setting: %q", r.Code, text)
			}
		}
	}
}

func TestDriverByVersionIsProbableAndConditional(t *testing.T) {
	in := Input{Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true, Facts: Facts{DriverVersion: "612.40"}, LogTail: []string{"basalt: starting"}}
	got := Advise(in)
	if got.Code != "driver_too_old" || got.Certain {
		t.Fatalf("advice = %+v, want an uncertain driver_too_old", got)
	}
	if !strings.Contains(got.Cause, "probably") {
		t.Errorf("cause = %q, want the word probably", got.Cause)
	}
	if !strings.Contains(got.NextStep, "If Doctor also marks the driver") {
		t.Errorf("next step = %q, want the condition", got.NextStep)
	}
}

func TestDriverBranch(t *testing.T) {
	tests := []struct {
		version string
		branch  int
		ok      bool
	}{
		{"621.12", 621, true},
		{"616.02", 616, true},
		{"612.40", 612, true},
		{"", 0, false},
		{"abc", 0, false},
		{".12", 0, false},
		{"0.1", 0, false},
	}
	for _, tc := range tests {
		got, ok := driverBranch(tc.version)
		if got != tc.branch || ok != tc.ok {
			t.Errorf("driverBranch(%q) = %d, %v; want %d, %v", tc.version, got, ok, tc.branch, tc.ok)
		}
	}
	tooOld := []struct {
		goos    string
		version string
		want    bool
	}{
		{"windows", "616.02", false},
		{"windows", "621.12", false},
		{"windows", "612.40", true},
		{"windows", "", false},
		{"windows", "abc", false},
		{"linux", "579.99", true},
		{"linux", "580.65.06", false},
		{"linux", "612.40", false},
		{"linux", "", false},
	}
	for _, tc := range tooOld {
		if got := driverTooOld(tc.goos, Facts{DriverVersion: tc.version}); got != tc.want {
			t.Errorf("driverTooOld(%q, %q) = %v, want %v", tc.goos, tc.version, got, tc.want)
		}
	}
}

// textCase holds the texts and the action of one rule on one system.
type textCase struct {
	code             Code
	cause            string
	causeProbably    string
	nextStep         string
	nextStepProbably string
	action           Action
	fieldNote        string
}

// textOf returns the texts of the rule.
func textOf(r Rule) textCase {
	return textCase{
		code:             r.Code,
		cause:            r.Cause,
		causeProbably:    r.CauseProbably,
		nextStep:         r.NextStep,
		nextStepProbably: r.NextStepProbably,
		action:           r.Action,
		fieldNote:        r.FieldNote,
	}
}

// windowsTexts holds the texts of the rules that have a Linux text, as they are
// on Windows. A change here is a change for people on Windows.
var windowsTexts = []textCase{
	{code: "library_wrong_processor", cause: "A library of the engine is built for another processor.", nextStep: "Install the engine again, from a build for Windows on Arm.", action: ActionEngines},
	{code: "gpu_memory", cause: "The model and its context probably did not fit in the GPU memory. Or Windows could not promise the GPU memory, because the page file is too small.", nextStep: "Load it again with a shorter context.", action: ActionLaunchSettings, fieldNote: "FN-07"},
	{code: "locked_ram", cause: "The driver refused to lock the RAM that the engine asked for. It locks only part of the RAM that Windows sees.", nextStep: "Lower the RAM tier (resident-budget-gib) in the launch settings, and load again.", action: ActionLaunchSettings, fieldNote: "FN-08"},
	{code: "commit_limit", cause: "Windows reached its commit limit. The RAM and the page file together are too small for this load.", nextStep: "Read the page file finding. Spork does not change the page file for you.", action: ActionDoctor, fieldNote: "FN-07"},
	{code: "windows_ram", cause: "Windows probably ran out of free RAM while the engine loaded the model.", nextStep: "Close programs that use much RAM, and load the model again.", action: ActionLoadAgain},
	{code: "cublas_missing", cause: "Basalt cannot load its cuBLAS libraries.", nextStep: "Install Basalt again. The install puts the two libraries beside the program.", action: ActionEngines, fieldNote: "FN-32"},
	{code: "driver_too_old", cause: "The NVIDIA driver is too old for this engine. Windows on Arm needs driver branch R616 or newer.", causeProbably: "The NVIDIA driver is probably too old for this engine. Windows on Arm needs driver branch R616 or newer.", nextStep: "Update the NVIDIA driver, then load again.", nextStepProbably: "If Doctor also marks the driver, update the NVIDIA driver, then load again.", action: ActionDoctor, fieldNote: "FN-32"},
	{code: "library_missing", cause: "The engine probably could not load a library that it needs.", nextStep: "Install the engine again.", action: ActionEngines},
}

// linuxTexts holds the texts of the same rules on Linux.
var linuxTexts = []textCase{
	{code: "library_wrong_processor", cause: "A library of the engine is built for another processor.", nextStep: "Install the engine again, from a build for the processor of this machine.", action: ActionEngines},
	{code: "gpu_memory", cause: "The model and its context probably did not fit in the GPU memory.", nextStep: "Load it again with a shorter context.", action: ActionLaunchSettings},
	{code: "locked_ram", cause: "The driver refused to lock the RAM that the engine asked for. Under WSL2, the driver limits the RAM that it locks.", nextStep: "Lower the RAM tier (resident-budget-gib) in the launch settings, and load again.", action: ActionLaunchSettings, fieldNote: "FN-78"},
	{code: "commit_limit", cause: "The system reached its commit limit, so the engine did not get the memory that it asked for.", nextStep: "Close programs that use much memory, and read the memory finding in Doctor. Then load the model again.", action: ActionDoctor, fieldNote: "FN-78"},
	{code: "windows_ram", cause: "Linux probably ran out of free RAM while the engine loaded the model.", nextStep: "Close programs that use much RAM, and load the model again.", action: ActionLoadAgain},
	{code: "cublas_missing", cause: "Basalt cannot load its cuBLAS libraries.", nextStep: "Remove this copy of Basalt and install it again. The install downloads the libraries when the system has none.", action: ActionEngines, fieldNote: "FN-49"},
	{code: "driver_too_old", cause: "The NVIDIA driver is too old for this engine. Linux needs driver branch R580 or newer.", causeProbably: "The NVIDIA driver is probably too old for this engine. Linux needs driver branch R580 or newer.", nextStep: "Update the NVIDIA driver, restart the system, then load again. Under WSL2, update it on the host system.", nextStepProbably: "If nvidia-smi shows a driver older than R580, update the NVIDIA driver, then load again. Under WSL2, update it on the host system.", action: ActionLoadAgain, fieldNote: "FN-49"},
	{code: "library_missing", cause: "The engine probably could not load a library that it needs.", nextStep: "Install the engine again. If the load fails again, install the library that the engine log names on your system.", action: ActionEngines},
}

// TestWindowsTextsStay pins the texts of Windows. A rule with a Linux text gives
// the same words on Windows and when no system is named.
func TestWindowsTextsStay(t *testing.T) {
	for _, want := range windowsTexts {
		base := ruleOf(Rules(), want.code)
		for _, r := range []Rule{base, base.on("windows"), base.on("")} {
			if got := textOf(r); got != want {
				t.Errorf("%s:\n got  %+v\n want %+v", want.code, got, want)
			}
		}
	}
}

// TestLinuxTexts pins the texts of Linux, and the codes that have one.
func TestLinuxTexts(t *testing.T) {
	var want, got []Code
	for _, w := range linuxTexts {
		want = append(want, w.code)
		if text := textOf(ruleOf(Rules(), w.code).on("linux")); text != w {
			t.Errorf("%s on Linux:\n got  %+v\n want %+v", w.code, text, w)
		}
	}
	for _, r := range Rules() {
		if r.Linux != nil {
			got = append(got, r.Code)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("codes with a Linux text = %v, want %v", got, want)
	}
}

// TestTheTextOfWeightsThatFillTheGPUMemory pins the advice for weights that
// leave no room for the context. It is the same on both systems.
func TestTheTextOfWeightsThatFillTheGPUMemory(t *testing.T) {
	want := textCase{
		code:     "weights_over_gpu_memory",
		cause:    "The weights of the model fill the GPU memory, so no memory is left for the context. A shorter context does not help.",
		nextStep: "Choose another model. If another program uses the GPU, close it and load the model again.",
		action:   ActionModels,
	}
	for _, goos := range []string{"windows", "linux"} {
		if got := textOf(ruleOf(Rules(), want.code).on(goos)); got != want {
			t.Errorf("%s:\n got  %+v\n want %+v", goos, got, want)
		}
	}
}

// TestTheTextsOfRAMThatRanOut pins the advice for RAM that ran out. It is the
// same on both systems, and it promises no value that Spork may not propose.
func TestTheTextsOfRAMThatRanOut(t *testing.T) {
	want := []textCase{
		{
			code:      "ram_tier_too_large",
			cause:     "Basalt kept so much of the model in RAM that the RAM ran out, so it stopped the load.",
			nextStep:  "Set the RAM tier (resident-budget-gib) in the launch settings to the value that the engine log names, and load again.",
			action:    ActionLaunchSettings,
			fieldNote: "FN-97",
		},
		{
			code:      "ram_ran_out",
			cause:     "The free RAM ran out while the engine loaded the model, so the engine stopped the load.",
			nextStep:  "Close programs that use much RAM, and load the model again. If the RAM runs out again, choose a smaller model.",
			action:    ActionLoadAgain,
			fieldNote: "FN-97",
		},
		{
			code:      "basalt_ram_tier",
			cause:     "Basalt probably kept too much of the model in RAM. A large pack needs a cap on the RAM that Basalt keeps.",
			nextStep:  "Set the RAM tier (resident-budget-gib) in the launch settings, and load again. If Spork proposes a value there, use it.",
			action:    ActionLaunchSettings,
			fieldNote: "FN-39",
		},
	}
	for _, w := range want {
		for _, goos := range []string{"windows", "linux"} {
			if got := textOf(ruleOf(Rules(), w.code).on(goos)); got != w {
				t.Errorf("%s on %s:\n got  %+v\n want %+v", w.code, goos, got, w)
			}
		}
	}
}

// TestEachFormOfTheRAMLine gives the advisor each line that Basalt prints when
// memory runs out during a load.
func TestEachFormOfTheRAMLine(t *testing.T) {
	const (
		options = "basalt: error: RAM ran out loading (412 MiB free); use --resident-experts or --mmap-experts"
		budget  = "basalt: error: RAM ran out loading (730 MiB free); use --resident-budget-gib 11"
		other   = "basalt: error: RAM ran out loading (655 MiB free); the resident copy is only 96 MiB, so something else is holding the memory (other programs, or file pages read while loading)"
		commit  = "basalt: error: commit charge used up while loading; 0.0 GiB of commit charge free out of 40.0 GiB (RAM plus page file), 24.0 GiB of RAM; make the page file larger"
	)
	tests := []struct {
		name     string
		log      []string
		settings []string
		want     Code
	}{
		{"the expert options", []string{options}, nil, "ram_ran_out"},
		{"the expert options with a RAM tier that was sent", []string{options}, []string{"resident-budget-gib"}, "ram_ran_out"},
		{"a budget", []string{budget}, nil, "ram_tier_too_large"},
		{"something else holds the memory", []string{other}, nil, "ram_ran_out"},
		{"the commit charge", []string{commit}, nil, "commit_limit"},
		{"a later GPU line wins", []string{options, "cudaMalloc failed: out of memory"}, nil, "gpu_memory"},
		{"the check line alone is no proof", []string{"basalt: RAM load check: 940 MiB available, 1024 MiB required"}, nil, "unknown"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Advise(Input{Engine: engine.Basalt, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true, LogTail: tc.log, Settings: tc.settings})
			if got.Code != tc.want {
				t.Fatalf("code = %q, want %q", got.Code, tc.want)
			}
			for _, leak := range []string{"412", "730", "655", "mmap-experts", "resident-experts"} {
				if strings.Contains(got.Cause+got.NextStep, leak) {
					t.Errorf("the advice holds %q of the log: %q %q", leak, got.Cause, got.NextStep)
				}
			}
		})
	}
}

// TestLinuxTextsAreComplete holds for each Linux text: the cause, the next step
// and the action are set, an uncertain cause says probably, and a probable
// variant is set on Linux when it is set on Windows.
func TestLinuxTextsAreComplete(t *testing.T) {
	for _, r := range Rules() {
		if r.Linux == nil {
			continue
		}
		l := r.on("linux")
		if l.Cause == "" || l.NextStep == "" || l.Action == ActionNone {
			t.Errorf("rule %s: the Linux text is incomplete: %+v", r.Code, *r.Linux)
		}
		if !r.Certain && !strings.Contains(l.Cause, "probably") && !strings.Contains(l.Cause, "does not know") {
			t.Errorf("rule %s is not certain, so its Linux cause must say probably: %q", r.Code, l.Cause)
		}
		if r.CauseProbably != "" && l.CauseProbably == "" {
			t.Errorf("rule %s has a probable cause on Windows and none on Linux", r.Code)
		}
		if r.NextStepProbably != "" && l.NextStepProbably == "" {
			t.Errorf("rule %s has a probable next step on Windows and none on Linux", r.Code)
		}
	}
}

// TestNoAdviceNamesWindowsOnLinux holds on Linux: no rule text, no advice of a
// rule case and no refusal names Windows, a page file, a DLL, an EXE, a laptop
// or R616.
func TestNoAdviceNamesWindowsOnLinux(t *testing.T) {
	check := func(name string, texts ...string) {
		t.Helper()
		for _, s := range texts {
			if windowsWords.MatchString(s) {
				t.Errorf("%s names Windows on Linux: %q", name, s)
			}
		}
	}
	for _, r := range Rules() {
		l := r.on("linux")
		check(string(r.Code), l.Cause, l.CauseProbably, l.CauseNamed, l.NextStep, l.NextStepProbably, l.NextStepNamed)
	}
	for _, tc := range ruleCases() {
		in := tc.in
		in.GOOS = "linux"
		in.LogTail = excerpt(t, tc.code)
		got := Advise(in)
		check("advice of "+string(tc.code), got.Cause, got.NextStep)
	}
	for _, code := range []string{apitypes.CodeNoFreePort, apitypes.CodeLaunchRefused} {
		a, ok := AdviseRefusal(code, "ctx-size-limit")
		if !ok {
			t.Fatalf("no refusal advice for %s", code)
		}
		check("refusal "+code, a.Cause, a.NextStep)
	}
}

// windowsWords names Windows or a part of it. A text for Linux holds none.
var windowsWords = regexp.MustCompile(`(?i)windows|page ?file|paging file|\.dll|\.exe|laptop|r616`)

// TestLinuxCublasLine holds for a cuBLAS line on Linux. A log line names the
// cause, so a driver version does not change it.
func TestLinuxCublasLine(t *testing.T) {
	line := "error while loading shared libraries: libcublas.so.13: cannot open shared object file: No such file or directory"
	for _, version := range []string{"", "570.10"} {
		in := Input{GOOS: "linux", Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true,
			Facts: Facts{DriverVersion: version}, LogTail: []string{line}}
		got := Advise(in)
		if got.Code != "cublas_missing" || !got.Certain || got.Action != ActionEngines {
			t.Errorf("driver %q: advice = %+v, want certain cublas_missing with the engines", version, got)
		}
	}
}

// TestDriverFloorFollowsTheSystem: the floor is R580 on Linux and R616 on
// Windows, so a driver of R590 is not too old on Linux.
func TestDriverFloorFollowsTheSystem(t *testing.T) {
	tests := []struct {
		goos    string
		version string
		want    Code
	}{
		{"linux", "570.10", "driver_too_old"},
		{"linux", "580.00", "library_missing"},
		{"linux", "590.10", "library_missing"},
		{"linux", "610.88", "library_missing"},
		{"linux", "", "library_missing"},
		{"windows", "610.88", "driver_too_old"},
		{"windows", "615.99", "driver_too_old"},
	}
	for _, tc := range tests {
		t.Run(tc.goos+"-"+tc.version, func(t *testing.T) {
			in := Input{GOOS: tc.goos, Engine: engine.Basalt, Class: engine.ExitMissingLibrary, ExitCode: 1, ExitKnown: true,
				Facts: Facts{DriverVersion: tc.version}, LogTail: []string{"basalt: starting"}}
			got := Advise(in)
			if got.Code != tc.want {
				t.Fatalf("code = %q, want %q", got.Code, tc.want)
			}
			if tc.want != "driver_too_old" {
				return
			}
			if got.Certain {
				t.Errorf("driver_too_old is certain from a version alone, want not certain")
			}
			if tc.goos == systemLinux {
				if !strings.Contains(got.NextStep, "nvidia-smi") || strings.Contains(got.NextStep, "Doctor") {
					t.Errorf("next step = %q, want nvidia-smi and not Doctor", got.NextStep)
				}
			}
		})
	}
}

// TestAdviceHoldsNoLogText puts the marker on the line that the rule matches.
func TestAdviceHoldsNoLogText(t *testing.T) {
	for _, r := range Rules() {
		in := Input{Engine: engine.LlamaCpp, Class: engine.ExitUnknown, ExitCode: 1, ExitKnown: true,
			Settings: []string{"moe-cache-mib", "resident-budget-gib"}}
		if len(r.Engines) > 0 {
			in.Engine = r.Engines[0]
		}
		if len(r.Classes) > 0 {
			in.Class = r.Classes[0]
		}
		if len(r.ExitCodes) > 0 {
			in.ExitCode = r.ExitCodes[0]
		}
		if len(r.Failures) > 0 {
			in.Failure = r.Failures[0]
		}
		lines := excerpt(t, r.Code)
		lines[0] += " " + marker
		lines = append(lines, "error: invalid argument: --"+marker)
		in.LogTail = lines
		got := Advise(in)
		fields := []string{string(got.Code), got.Cause, got.NextStep, string(got.Action), got.FieldNote, got.Setting}
		for _, f := range fields {
			if strings.Contains(f, marker) {
				t.Errorf("rule %s: advice holds log text: %q", r.Code, f)
			}
		}
	}
}

func TestBoundsKeepTheLastLinesAndOffsetHarmless(t *testing.T) {
	tail := make([]string, 250)
	for i := range tail {
		tail[i] = "basalt: starting"
	}
	tail[10] = "llama_params_fit: dropped by the bound"
	tail[100] = "llama_params_fit: kept by the bound"
	in := Input{Engine: engine.LlamaCpp, Class: engine.ExitCrash, ExitCode: 1, ExitKnown: true, LogTail: tail}
	got := Advise(in)
	if want := []int{100}; !slices.Equal(got.Harmless, want) {
		t.Errorf("harmless = %v, want %v: the index must point into the caller's slice", got.Harmless, want)
	}
}

func TestManyNoiseLinesAndOneHugeLine(t *testing.T) {
	tail := make([]string, 0, 1001)
	for range 1000 {
		tail = append(tail, "llama_params_fit: trial")
	}
	huge := "cudaMalloc failed: out of memory " + strings.Repeat("x", 1<<20)
	tail = append(tail, huge)
	in := Input{Engine: engine.LlamaCpp, Class: engine.ExitOutOfMemory, ExitCode: 1, ExitKnown: true, LogTail: tail}
	got := Advise(in)
	if got.Code != "gpu_memory" {
		t.Errorf("code = %q, want gpu_memory", got.Code)
	}
	for _, i := range got.Harmless {
		if i < 0 || i >= len(tail) {
			t.Fatalf("harmless index %d is out of range", i)
		}
	}
	if len(got.Harmless) > maxLogLines {
		t.Errorf("harmless holds %d lines, want at most %d", len(got.Harmless), maxLogLines)
	}
}

func TestLongLinesAreCutOnARuneBoundary(t *testing.T) {
	line := strings.Repeat("é", maxLineBytes) // two bytes each
	cut := cutLine(line)
	if len(cut) > maxLineBytes {
		t.Errorf("cut length = %d, want at most %d", len(cut), maxLineBytes)
	}
	if !utf8.ValidString(cut) {
		t.Error("the cut line is not valid UTF-8")
	}
}

func TestAdviseAcceptsOddLogs(t *testing.T) {
	for _, tail := range [][]string{nil, {""}, {"\x00", "--", "-- --"}} {
		Advise(Input{Engine: engine.Basalt, Class: engine.ExitCrash, LogTail: tail})
	}
}

func FuzzAdvise(f *testing.F) {
	f.Add("cudaMalloc failed: out of memory", 1, "out_of_memory", uint8(1), "", true, false)
	f.Add("basalt: not a basalt model", 2, "refused_setting", uint8(0), "", false, true)
	f.Add("", 0, "unknown", uint8(3), "ready_timeout", false, false)
	f.Add("error: invalid argument: --ctx-size", -1073741819, "crash", uint8(2), "", true, true)
	engines := []engine.ID{engine.Basalt, engine.LlamaCpp, engine.VLLM, engine.Fake}
	f.Fuzz(func(t *testing.T, tail string, code int, class string, eng uint8, failure string, sentRAM, sentMoe bool) {
		var sent []string
		if sentRAM {
			sent = append(sent, "resident-budget-gib")
		}
		if sentMoe {
			sent = append(sent, "moe-cache-mib")
		}
		lines := append(strings.Split(tail, "\n"), marker)
		in := Input{
			Engine:    engines[int(eng)%len(engines)],
			Failure:   failure,
			Class:     engine.ExitClass(class),
			ExitCode:  code,
			ExitKnown: true,
			LogTail:   lines,
			Settings:  sent,
		}
		got := Advise(in)
		if got.Code == "" || got.Cause == "" || got.NextStep == "" || got.Action == ActionNone {
			t.Fatalf("advice is incomplete: %+v", got)
		}
		for _, i := range got.Harmless {
			if i < 0 || i >= len(in.LogTail) {
				t.Fatalf("harmless index %d is outside the %d lines", i, len(in.LogTail))
			}
		}
		fields := []string{string(got.Code), got.Cause, got.NextStep, string(got.Action), got.FieldNote, got.Setting}
		for _, f := range fields {
			if strings.Contains(f, marker) {
				t.Fatalf("advice field holds log text: %q", f)
			}
		}
	})
}

// The texts of crash and out_of_memory tell a new owner what to do: load again
// first, and report only when the load fails again.
func TestCrashAndOutOfMemoryTellANewOwnerWhatToDo(t *testing.T) {
	tests := []struct {
		code       Code
		wantStep   string
		wantAction Action
	}{
		{"crash", "Load the model again. If it stops again, report it on GitHub.", ActionLoadAgain},
		{"out_of_memory", "Load it again with a shorter context.", ActionLaunchSettings},
	}
	for _, tt := range tests {
		t.Run(string(tt.code), func(t *testing.T) {
			r := ruleOf(Rules(), tt.code)
			if r.NextStep != tt.wantStep {
				t.Errorf("next step = %q, want %q", r.NextStep, tt.wantStep)
			}
			if r.Action != tt.wantAction {
				t.Errorf("action = %q, want %q", r.Action, tt.wantAction)
			}
		})
	}
}

// TestAnEmptyFailureGivesNoEngineFault checks that the rule of an engine that
// failed inside a request needs its failure code. A log that holds the same
// lines is no proof by itself.
func TestAnEmptyFailureGivesNoEngineFault(t *testing.T) {
	in := Input{GOOS: "linux", Engine: engine.Basalt, Class: engine.ExitUnknown, LogTail: excerpt(t, "engine_fault")}
	if got := Advise(in); got.Code == "engine_fault" {
		t.Errorf("code = %q for an empty failure, want no engine_fault", got.Code)
	}
}

package advisor

import (
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// Rule is one cause. A rule matches an input when each of its conditions
// holds. A rule with an exit code or a failure code is explicit. A rule with a
// log pattern is a pattern rule. Any other rule matches on its class alone.
type Rule struct {
	// Code is the cause that the rule gives.
	Code Code
	// Engines limits the rule to these engines. Empty means every engine.
	Engines []engine.ID
	// Failures limits the rule to these failure codes. Empty means any.
	Failures []string
	// Classes limits the rule to these exit classes. Empty means any.
	Classes []engine.ExitClass
	// ExitCodes limits the rule to these exit codes. The codes compare as
	// unsigned 32-bit values, as Windows reports them.
	ExitCodes []int
	// Patterns are log patterns in lower case. A line of the log holds one.
	Patterns []string
	// FailureLine is a text that a line must hold together with one failure
	// word, such as "cublas" with "not found".
	FailureLine string
	// Unless stops the rule when a line holds one of these patterns.
	Unless []string
	// NeedsSetting is a key that the start must have sent.
	NeedsSetting string
	// LacksSetting is a key that the start must not have sent.
	LacksSetting string
	// ByDriver lets the rule match without a pattern when the driver version
	// in the facts is too old. Such a match is never certain.
	ByDriver bool
	// Certain is true when the log or the exit code names the cause.
	Certain bool
	// Cause is the cause text.
	Cause string
	// CauseProbably replaces Cause when the match is not certain.
	CauseProbably string
	// CauseNamed replaces Cause when the log names a setting that the start
	// sent. It holds {setting} for the name.
	CauseNamed string
	// NextStep is the next step text.
	NextStep string
	// NextStepNamed replaces NextStep when a setting is named.
	NextStepNamed string
	// Action is the one action of the rule.
	Action Action
	// FieldNote names the field note that supports the rule.
	FieldNote string
	// Source names the file and line of the code that the rule follows, when
	// no field note covers it.
	Source string
}

// Shared pattern lists. They are in lower case.
var (
	gpuMemoryPatterns = []string{
		"cudamalloc failed", "cuda error: out of memory", "cuda out of memory", "outofmemoryerror",
		"cudaerrormemoryallocation", "no available memory for the cache blocks",
		"less than desired gpu memory utilization",
	}
	basaltPackPatterns = []string{
		"not a basalt model", "bad magic", "basaltmf", "cannot read the pack", "cannot read the model file",
		"could not read the model file", "cannot open the model file", "cannot open model", "model file not found",
		"no such model file", "truncated model file",
	}
	llamaModelFilePatterns = []string{
		"invalid magic characters", "failed to read magic", "failed to open gguf file",
		"illegal split file", "invalid split file", "missing split file",
		"is not within the file bounds", "corrupted or incomplete",
	}
	driverPatterns = []string{
		"driver version is insufficient", "driver is too old", "driver too old", "cuda driver version is insufficient",
		"requires a newer driver", "update the nvidia driver",
	}
)

// Rules returns the rules in the order that they are applied. The order
// breaks a tie, so a rule that is more specific comes first.
func Rules() []Rule {
	return []Rule{
		// Explicit: an exit code or a failure code.
		{
			Code:      "library_wrong_processor",
			ExitCodes: []int{0xC000007B},
			Certain:   true,
			Cause:     "A library of the engine is built for another processor.",
			NextStep:  "Install the engine again on the Engines page, from a build for Windows on Arm.",
			Action:    ActionEngines,
			Source:    "internal/engine/status.go:179",
		},
		{
			Code:      "model_not_supported",
			Engines:   []engine.ID{engine.Basalt},
			ExitCodes: []int{2},
			Unless:    basaltPackPatterns,
			Certain:   false,
			Cause:     "No model passed the checks of Basalt. This copy of Basalt probably does not run the architecture of this model.",
			NextStep:  "Update Basalt on the Engines page, or choose another model.",
			Action:    ActionEngines,
			Source:    "internal/engine/basalt/exit.go:69",
		},
		{
			Code:      "ready_timeout",
			Failures:  []string{apitypes.FailureReadyTimeout},
			Certain:   true,
			Cause:     "The model was not ready in the time that this engine gets for a load, so Spork ended the engine.",
			NextStep:  "Load it again. A large model can take long to load. If it times out again, read the engine log under Details.",
			Action:    ActionLoadAgain,
			FieldNote: "FN-65",
		},

		// Pattern: the last pattern that the log names wins.
		{
			Code:      "model_file",
			Classes:   []engine.ExitClass{engine.ExitRefusedSetting},
			Patterns:  slices.Concat(llamaModelFilePatterns, basaltPackPatterns),
			Certain:   true,
			Cause:     "The engine cannot read the model file. The file is incomplete or damaged, or this engine does not read its format.",
			NextStep:  "Download the model again, then load it.",
			Action:    ActionModels,
			FieldNote: "FN-73",
			Source:    "internal/engine/llamacpp/exit.go:46; internal/engine/basalt/exit.go:142",
		},
		{
			Code:         "expert_cache_memory",
			Engines:      []engine.ID{engine.LlamaCpp},
			Classes:      []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:     gpuMemoryPatterns,
			NeedsSetting: "moe-cache-mib",
			Certain:      false,
			Cause:        "The expert cache probably did not fit in the GPU memory that was free.",
			NextStep:     "Lower the expert cache size (moe-cache-mib) in the launch settings, and load again.",
			Action:       ActionLaunchSettings,
			FieldNote:    "FN-51",
			Source:       "internal/engine/llamacpp/exit.go:17-18",
		},
		{
			Code:      "gpu_memory",
			Classes:   []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:  gpuMemoryPatterns,
			Certain:   true,
			Cause:     "The model and its context did not fit in the GPU memory.",
			NextStep:  "Load it with a shorter context, or choose a smaller variant of the model.",
			Action:    ActionLaunchSettings,
			FieldNote: "FN-06",
			Source:    "internal/engine/llamacpp/exit.go:39; internal/engine/vllm/exit.go:46",
		},
		{
			Code:      "locked_ram",
			Classes:   []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:  []string{"cannot pin", "failed to pin", "page-lock", "cumemhostalloc"},
			Certain:   true,
			Cause:     "The driver refused to lock the RAM that the engine asked for. It locks only part of the RAM that Windows sees.",
			NextStep:  "Lower the RAM that the engine keeps (the RAM tier) in the launch settings, and load again.",
			Action:    ActionLaunchSettings,
			FieldNote: "FN-08",
			Source:    "internal/engine/basalt/exit.go:123; internal/engine/vllm/exit.go:46",
		},
		{
			Code:      "commit_limit",
			Classes:   []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:  []string{"paging file is too small", "free commit", "commit limit"},
			Certain:   true,
			Cause:     "Windows reached its commit limit. The RAM and the page file together are too small for this load.",
			NextStep:  "Open Doctor and read the page file finding. Spork does not change the page file for you.",
			Action:    ActionDoctor,
			FieldNote: "FN-07",
			Source:    "internal/engine/status.go:218; internal/engine/basalt/exit.go:123",
		},
		{
			Code:      "windows_ram",
			Classes:   []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:  []string{"bad_alloc", "cannot allocate memory", "not enough memory", "insufficient memory"},
			Certain:   false,
			Cause:     "Windows probably ran out of free RAM while the engine loaded the model.",
			NextStep:  "Close programs that use much RAM, and load the model again.",
			Action:    ActionLoadAgain,
			FieldNote: "FN-09",
			Source:    "internal/engine/status.go:218",
		},
		{
			Code:      "python_module_missing",
			Engines:   []engine.ID{engine.VLLM},
			Classes:   []engine.ExitClass{engine.ExitMissingLibrary},
			Patterns:  []string{"modulenotfounderror", "no module named", "importerror: cannot import name"},
			Certain:   false,
			Cause:     "The vLLM install probably lacks a Python module that this model needs.",
			NextStep:  "Install vLLM again on the Engines page. If the load fails again, report it on GitHub.",
			Action:    ActionEngines,
			FieldNote: "FN-62",
			Source:    "internal/engine/vllm/exit.go:52",
		},
		{
			Code:        "cublas_missing",
			Engines:     []engine.ID{engine.Basalt},
			Classes:     []engine.ExitClass{engine.ExitMissingLibrary},
			FailureLine: "cublas",
			Certain:     true,
			Cause:       "Basalt cannot load its cuBLAS libraries.",
			NextStep:    "Install Basalt again on the Engines page. The install puts the two libraries beside the program.",
			Action:      ActionEngines,
			FieldNote:   "FN-32",
			Source:      "internal/engine/basalt/exit.go:184; D55",
		},
		{
			Code:          "driver_too_old",
			Engines:       []engine.ID{engine.Basalt},
			Classes:       []engine.ExitClass{engine.ExitMissingLibrary},
			Patterns:      driverPatterns,
			ByDriver:      true,
			Certain:       true,
			Cause:         "The NVIDIA driver is too old for this engine. Windows on Arm needs driver branch R616 or newer.",
			CauseProbably: "The NVIDIA driver is probably too old for this engine. Windows on Arm needs driver branch R616 or newer.",
			NextStep:      "Update the NVIDIA driver, then load again. Doctor shows the driver that you have.",
			Action:        ActionDoctor,
			FieldNote:     "FN-32",
			Source:        "internal/engine/basalt/exit.go:133; internal/doctor/checks_driver.go:14",
		},

		// Class: the rules that need only the class of the exit.
		{
			Code:         "basalt_ram_tier",
			Engines:      []engine.ID{engine.Basalt},
			Classes:      []engine.ExitClass{engine.ExitOutOfMemory},
			LacksSetting: "resident-budget-gib",
			Certain:      false,
			Cause:        "Basalt probably kept too much of the model in RAM. A large pack needs a cap on the RAM that Basalt keeps.",
			NextStep:     "Open the launch settings, set the RAM tier (resident-budget-gib) to the proposed value, and load again.",
			Action:       ActionLaunchSettings,
			FieldNote:    "FN-39",
			Source:       "FN-46; D56",
		},
		{
			Code:      "out_of_memory",
			Classes:   []engine.ExitClass{engine.ExitOutOfMemory},
			Certain:   false,
			Cause:     "The engine probably ran out of memory while it loaded the model. The log does not say which memory.",
			NextStep:  "Load it with a shorter context or a smaller variant, and close programs that use much RAM.",
			Action:    ActionLaunchSettings,
			FieldNote: "FN-06",
			Source:    "FN-07; FN-08; FN-09",
		},
		{
			Code:      "cuda_runtime_missing",
			Engines:   []engine.ID{engine.LlamaCpp},
			Classes:   []engine.ExitClass{engine.ExitMissingLibrary},
			Certain:   false,
			Cause:     "A CUDA runtime library is probably missing beside the llama.cpp program.",
			NextStep:  "Install llama.cpp again on the Engines page. The install puts the runtime files beside the program.",
			Action:    ActionEngines,
			FieldNote: "FN-50",
			Source:    "internal/engine/llamacpp/exit.go:52; D72",
		},
		{
			Code:     "library_missing",
			Classes:  []engine.ExitClass{engine.ExitMissingLibrary},
			Certain:  false,
			Cause:    "The engine probably could not load a library that it needs.",
			NextStep: "Install the engine again on the Engines page.",
			Action:   ActionEngines,
			Source:   "internal/engine/status.go:201; internal/engine/status.go:227",
		},
		{
			Code:          "setting_refused",
			Classes:       []engine.ExitClass{engine.ExitRefusedSetting},
			Certain:       true,
			Cause:         "The engine refused a launch setting.",
			CauseNamed:    "The engine refused the launch setting {setting}.",
			NextStep:      "Open the launch settings, remove the settings that you added, and load again.",
			NextStepNamed: "Open the launch settings, set {setting} back to its default, and load again.",
			Action:        ActionLaunchSettings,
			FieldNote:     "FN-37",
			Source:        "internal/engine/basalt/exit.go:66; internal/engine/llamacpp/exit.go:46; internal/engine/vllm/exit.go:42",
		},
		{
			Code:     "port_in_use",
			Classes:  []engine.ExitClass{engine.ExitPortInUse},
			Certain:  true,
			Cause:    "Another program took the port of the engine while it started.",
			NextStep: "Load the model again. Spork picks a free port for each load.",
			Action:   ActionLoadAgain,
			Source:   "internal/engine/status.go:223; internal/engine/llamacpp/exit.go:43; internal/engine/basalt/exit.go:129",
		},
		{
			Code:     "crash",
			Classes:  []engine.ExitClass{engine.ExitCrash},
			Certain:  false,
			Cause:    "The engine crashed, and its log does not say why.",
			NextStep: "Load the model again. If it crashes again, report it on GitHub with the last lines of the log.",
			Action:   ActionReport,
			Source:   "internal/engine/status.go:206; internal/engine/vllm/exit.go:54",
		},
		{
			Code:     "unknown",
			Certain:  false,
			Cause:    "Spork cannot tell why the load failed. The last lines of the engine log are under Details.",
			NextStep: "Load the model again. If it fails again, report it on GitHub with the last lines of the log.",
			Action:   ActionReport,
			Source:   "advisor fallback",
		},
	}
}

// explicit reports whether the rule matches on an exit code or a failure code.
func (r Rule) explicit() bool {
	return len(r.ExitCodes) > 0 || len(r.Failures) > 0
}

// patterned reports whether the rule matches on a log pattern.
func (r Rule) patterned() bool {
	return len(r.Patterns) > 0 || r.FailureLine != ""
}

// match reports whether the rule applies to the input. It returns the
// position of the last pattern in the log, or -1 when no pattern decides, and
// whether the match is certain.
func (r Rule) match(in Input, text string) (pos int, certain, ok bool) {
	if !r.inScope(in, text) {
		return -1, false, false
	}
	switch {
	case r.explicit():
		return -1, r.Certain, true
	case r.patterned():
		if at, found := r.logPos(text); found {
			return at, r.Certain, true
		}
		if r.ByDriver && driverTooOld(in.Facts) {
			return -1, false, true
		}
		return -1, false, false
	default:
		return -1, r.Certain, true
	}
}

// inScope checks the conditions of the input that every rule has.
func (r Rule) inScope(in Input, text string) bool {
	if len(r.Engines) > 0 && !slices.Contains(r.Engines, in.Engine) {
		return false
	}
	if len(r.Failures) > 0 && !slices.Contains(r.Failures, in.Failure) {
		return false
	}
	if len(r.Classes) > 0 && !slices.Contains(r.Classes, in.Class) {
		return false
	}
	if len(r.ExitCodes) > 0 && !r.exitMatches(in) {
		return false
	}
	if r.NeedsSetting != "" && !slices.Contains(in.Settings, r.NeedsSetting) {
		return false
	}
	if r.LacksSetting != "" && slices.Contains(in.Settings, r.LacksSetting) {
		return false
	}
	return !anyIn(text, r.Unless)
}

// exitMatches reports whether the exit code of the input is one of the rule's.
func (r Rule) exitMatches(in Input) bool {
	if !in.ExitKnown {
		return false
	}
	for _, c := range r.ExitCodes {
		if uint32(in.ExitCode) == uint32(c) {
			return true
		}
	}
	return false
}

// logPos returns the position of the last pattern in the text, and false when
// no pattern is in it.
func (r Rule) logPos(text string) (int, bool) {
	at := -1
	for _, p := range r.Patterns {
		if i := strings.LastIndex(text, p); i > at {
			at = i
		}
	}
	if r.FailureLine != "" {
		if i := lastFailureLine(text, r.FailureLine); i > at {
			at = i
		}
	}
	return at, at >= 0
}

// failureWords say that a line reports a failure, as the Basalt adapter reads a
// cuBLAS line.
var failureWords = []string{"not found", "could not", "cannot", "can't", "failed", "missing", "unable", "error"}

// lastFailureLine returns the position of the last line that holds the word and
// a failure word, or -1.
func lastFailureLine(text, word string) int {
	at, offset := -1, 0
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, word) && anyIn(line, failureWords) {
			at = offset
		}
		offset += len(line) + 1
	}
	return at
}

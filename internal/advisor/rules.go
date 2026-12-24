package advisor

import (
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// FailureEngineFault is the failure that the fleet gives an engine which failed
// more than once inside a request. It is no code of an InstanceFailure.
const FailureEngineFault = "engine_fault"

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
	// WordPatterns are log patterns in lower case that count only on a line
	// that also holds a failure word, such as "cannot" or "failed". A healthy
	// status line can hold the same phrase.
	WordPatterns []string
	// FailureLine is a text that a line must hold together with one failure
	// word, such as "cublas" with "not found".
	FailureLine string
	// Unless stops the rule when a line holds one of these patterns.
	Unless []string
	// NoBlame stops the rule when the log names a command-line option on an
	// error line. The option finder is the same as the Basalt adapter's.
	NoBlame bool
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
	// NextStepProbably replaces NextStep when the match is not certain.
	NextStepProbably string
	// NextStepNamed replaces NextStep when a setting is named.
	NextStepNamed string
	// Action is the one action of the rule.
	Action Action
	// FieldNote names a field note that says what the rule says. It is empty
	// when no note says it.
	FieldNote string
	// Source names the file and line of the code that the rule follows.
	Source string
	// Linux replaces the texts, the action and the field note on Linux. It is
	// nil when the rule says the same on both systems.
	Linux *LinuxText
}

// LinuxText holds what a rule says on Linux. It replaces every one of these
// fields of the rule, so an empty field is empty on Linux too.
type LinuxText struct {
	// Cause is the cause text.
	Cause string
	// CauseProbably replaces Cause when the match is not certain.
	CauseProbably string
	// NextStep is the next step text.
	NextStep string
	// NextStepProbably replaces NextStep when the match is not certain.
	NextStepProbably string
	// Action is the one action.
	Action Action
	// FieldNote names a field note that says the same about Linux. It is
	// empty when no note says it.
	FieldNote string
}

// on returns the rule with the texts of the system.
func (r Rule) on(goos string) Rule {
	if goos != systemLinux || r.Linux == nil {
		return r
	}
	l := *r.Linux
	r.Cause, r.CauseProbably = l.Cause, l.CauseProbably
	r.NextStep, r.NextStepProbably = l.NextStep, l.NextStepProbably
	r.Action, r.FieldNote = l.Action, l.FieldNote
	return r
}

// The pattern lists. Each call returns a new slice, so a caller cannot change
// a rule by changing a list that it got.

func gpuMemoryPatterns() []string {
	return []string{
		"cudamalloc failed", "cuda error: out of memory", "cuda out of memory", "outofmemoryerror",
		"cudaerrormemoryallocation", "no available memory for the cache blocks",
		"less than desired gpu memory utilization",
	}
}

// noRoomForContextPatterns are the Basalt lines that say the weights took all
// the GPU memory that was free. The phrase starts with "mib, 0", so it does not
// match another count of memory, such as 10 MiB or 100 MiB. Other Basalt models
// print the same phrase, and their lines end with a KV note: the pattern holds
// for them too.
func noRoomForContextPatterns() []string {
	return []string{"mib, 0 mib available; lower --max-context"}
}

func basaltPackPatterns() []string {
	return []string{
		"not a basalt model", "bad magic", "basaltmf", "cannot read the pack", "cannot read the model file",
		"could not read the model file", "cannot open the model file", "cannot open model", "model file not found",
		"no such model file", "truncated model file",
	}
}

func llamaModelFilePatterns() []string {
	return []string{
		"invalid magic characters", "failed to read magic", "failed to open gguf file",
		"illegal split file", "invalid split file", "missing split file",
		"is not within the file bounds", "corrupted or incomplete",
	}
}

// commandLinePatterns are the messages that Basalt prints when it cannot read
// the command line. Such an exit 2 is a refused setting, not a model problem.
func commandLinePatterns() []string {
	return []string{"unrecognized", "unknown option", "invalid option", "unknown argument", "expected one argument"}
}

func driverPatterns() []string {
	return []string{
		"driver version is insufficient", "driver is too old", "driver too old", "cuda driver version is insufficient",
		"requires a newer driver", "update the nvidia driver",
	}
}

// Rules returns the rules in the order that they are applied. The order
// breaks a tie, so a rule that is more specific comes first. Each call returns
// new slices.
func Rules() []Rule {
	return []Rule{
		// Explicit: an exit code or a failure code.
		{
			Code:      "library_wrong_processor",
			ExitCodes: []int{0xC000007B},
			Certain:   true,
			Cause:     "A library of the engine is built for another processor.",
			NextStep:  "Install the engine again, from a build for Windows on Arm.",
			Action:    ActionEngines,
			Linux: &LinuxText{
				Cause:    "A library of the engine is built for another processor.",
				NextStep: "Install the engine again, from a build for the processor of this machine.",
				Action:   ActionEngines,
			},
			Source: "internal/engine/status.go:179",
		},
		{
			Code:      "model_not_supported",
			Engines:   []engine.ID{engine.Basalt},
			ExitCodes: []int{2},
			Unless:    slices.Concat(basaltPackPatterns(), commandLinePatterns(), noRoomForContextPatterns()),
			NoBlame:   true,
			Certain:   false,
			Cause:     "No model passed the checks of Basalt. Basalt probably does not run the architecture of this model.",
			NextStep:  "Update Basalt, or choose another model.",
			Action:    ActionEngines,
			Source:    "internal/engine/basalt/exit.go:69",
		},
		{
			Code:      "ready_timeout",
			Failures:  []string{apitypes.FailureReadyTimeout},
			Certain:   true,
			Cause:     "The model was not ready in the time that this engine gets for a load, so Spork ended the engine.",
			NextStep:  "Load the model again, because a large model can take a long time to load.",
			Action:    ActionLoadAgain,
			FieldNote: "FN-65",
			Source:    "internal/fleet/watch.go:365",
		},
		{
			Code:      "engine_fault",
			Failures:  []string{FailureEngineFault},
			Cause:     "The engine probably cannot run this model with prompts like these. It failed more than once since the load.",
			NextStep:  "Try a shorter prompt. If it fails again, update the engine or choose another model.",
			Action:    ActionEngines,
			FieldNote: "FN-86",
		},

		// Pattern: the last pattern that the log names wins.
		{
			Code:      "model_file",
			Classes:   []engine.ExitClass{engine.ExitRefusedSetting},
			Patterns:  append(llamaModelFilePatterns(), basaltPackPatterns()...),
			Certain:   true,
			Cause:     "The engine cannot read the model file. The file is incomplete or damaged, or this engine does not read its format.",
			NextStep:  "Download the model again, then load it.",
			Action:    ActionModels,
			FieldNote: "FN-73",
			Source:    "internal/engine/llamacpp/exit.go:46; internal/engine/basalt/exit.go:142",
		},
		{
			Code:     "architecture_unknown",
			Engines:  []engine.ID{engine.LlamaCpp},
			Classes:  []engine.ExitClass{engine.ExitRefusedSetting},
			Patterns: []string{"unknown model architecture", "unsupported model architecture"},
			Certain:  true,
			Cause:    "This llama.cpp does not know the architecture of the model.",
			NextStep: "Update llama.cpp, or choose another model.",
			Action:   ActionEngines,
			Source:   "internal/engine/llamacpp/exit.go:80",
		},
		{
			Code:         "expert_cache_memory",
			Engines:      []engine.ID{engine.LlamaCpp},
			Classes:      []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:     gpuMemoryPatterns(),
			NeedsSetting: "moe-cache-mib",
			Certain:      false,
			Cause:        "The expert cache probably did not fit in the GPU memory that was free.",
			NextStep:     "Lower the expert cache size (moe-cache-mib) in the launch settings, and load again.",
			Action:       ActionLaunchSettings,
			Source:       "internal/engine/llamacpp/exit.go:17-18",
		},
		{
			// A page-locked host allocation outranks the GPU pattern, so the
			// order of the two lines does not matter.
			Code:      "gpu_memory",
			Classes:   []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:  gpuMemoryPatterns(),
			Unless:    []string{"cumemhostalloc"},
			Certain:   false,
			Cause:     "The model and its context probably did not fit in the GPU memory. Or Windows could not promise the GPU memory, because the page file is too small.",
			NextStep:  "Load it again with a shorter context.",
			Action:    ActionLaunchSettings,
			FieldNote: "FN-07",
			Linux: &LinuxText{
				Cause:    "The model and its context probably did not fit in the GPU memory.",
				NextStep: "Load it again with a shorter context.",
				Action:   ActionLaunchSettings,
			},
			Source: "internal/engine/llamacpp/exit.go:39; internal/engine/vllm/exit.go:46",
		},
		{
			Code:     "weights_over_gpu_memory",
			Engines:  []engine.ID{engine.Basalt},
			Patterns: noRoomForContextPatterns(),
			Certain:  true,
			Cause:    "The weights of the model fill the GPU memory, so no memory is left for the context. A shorter context does not help.",
			NextStep: "Choose another model. If another program uses the GPU, close it and load the model again.",
			Action:   ActionModels,
			Source:   "Basalt v0.10.0 src/models/museglimmer/model.cpp:384",
		},
		{
			Code:      "vllm_host_memory",
			Engines:   []engine.ID{engine.VLLM},
			Classes:   []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:  []string{"cumemhostalloc"},
			Certain:   false,
			Cause:     "The engine probably tried to page-lock host memory for a table that must stay on the GPU, and the start failed.",
			NextStep:  "Report it on GitHub with the vLLM version.",
			Action:    ActionReport,
			FieldNote: "FN-63",
			Source:    "internal/engine/vllm/exit.go:46",
		},
		{
			Code:         "locked_ram",
			Engines:      []engine.ID{engine.Basalt},
			Classes:      []engine.ExitClass{engine.ExitOutOfMemory},
			WordPatterns: []string{"cannot pin", "failed to pin", "page-lock"},
			Certain:      true,
			Cause:        "The driver refused to lock the RAM that the engine asked for. It locks only part of the RAM that Windows sees.",
			NextStep:     "Lower the RAM tier (resident-budget-gib) in the launch settings, and load again.",
			Action:       ActionLaunchSettings,
			FieldNote:    "FN-08",
			Linux: &LinuxText{
				Cause:     "The driver refused to lock the RAM that the engine asked for. Under WSL2, the driver limits the RAM that it locks.",
				NextStep:  "Lower the RAM tier (resident-budget-gib) in the launch settings, and load again.",
				Action:    ActionLaunchSettings,
				FieldNote: "FN-78",
			},
			Source: "internal/engine/basalt/exit.go:123",
		},
		{
			Code:         "commit_limit",
			Classes:      []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:     []string{"paging file is too small", "commit charge used up while loading"},
			WordPatterns: []string{"free commit", "commit limit"},
			Certain:      true,
			Cause:        "Windows reached its commit limit. The RAM and the page file together are too small for this load.",
			NextStep:     "Read the page file finding. Spork does not change the page file for you.",
			Action:       ActionDoctor,
			FieldNote:    "FN-07",
			Linux: &LinuxText{
				Cause:     "The system reached its commit limit, so the engine did not get the memory that it asked for.",
				NextStep:  "Close programs that use much memory, and read the memory finding in Doctor. Then load the model again.",
				Action:    ActionDoctor,
				FieldNote: "FN-78",
			},
			Source: "internal/engine/status.go:218; internal/engine/basalt/exit.go:123",
		},
		{
			// The engine names a budget. This text comes after the words that the
			// next rule matches, so on such a line this rule wins.
			Code:      "ram_tier_too_large",
			Engines:   []engine.ID{engine.Basalt},
			Classes:   []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:  []string{"mib free); use --resident-budget-gib"},
			Certain:   true,
			Cause:     "Basalt kept so much of the model in RAM that the RAM ran out, so it stopped the load.",
			NextStep:  "Set the RAM tier (resident-budget-gib) in the launch settings to the value that the engine log names, and load again.",
			Action:    ActionLaunchSettings,
			FieldNote: "FN-97",
			Source:    "Basalt v0.10.0 and v0.11.0 src/platform/memory_available.cpp, ram_exhausted_message",
		},
		{
			// The engine can also name options here. Only some models take them,
			// so the advice does not.
			Code:      "ram_ran_out",
			Classes:   []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns:  []string{"ram ran out loading"},
			Certain:   true,
			Cause:     "The free RAM ran out while the engine loaded the model, so the engine stopped the load.",
			NextStep:  "Close programs that use much RAM, and load the model again. If the RAM runs out again, choose a smaller model.",
			Action:    ActionLoadAgain,
			FieldNote: "FN-97",
			Source:    "Basalt v0.10.0 and v0.11.0 src/platform/memory_available.cpp, ram_exhausted_message",
		},
		{
			Code:     "windows_ram",
			Classes:  []engine.ExitClass{engine.ExitOutOfMemory},
			Patterns: []string{"bad_alloc", "cannot allocate memory", "not enough memory", "insufficient memory"},
			Certain:  false,
			Cause:    "Windows probably ran out of free RAM while the engine loaded the model.",
			NextStep: "Close programs that use much RAM, and load the model again.",
			Action:   ActionLoadAgain,
			Linux: &LinuxText{
				Cause:    "Linux probably ran out of free RAM while the engine loaded the model.",
				NextStep: "Close programs that use much RAM, and load the model again.",
				Action:   ActionLoadAgain,
			},
			Source: "internal/engine/status.go:218",
		},
		{
			Code:      "python_module_missing",
			Engines:   []engine.ID{engine.VLLM},
			Classes:   []engine.ExitClass{engine.ExitMissingLibrary},
			Patterns:  []string{"modulenotfounderror", "no module named", "importerror: cannot import name"},
			Certain:   false,
			Cause:     "The vLLM install probably lacks a Python module that this model needs.",
			NextStep:  "Report it on GitHub with the vLLM version and the module that the log names.",
			Action:    ActionReport,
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
			NextStep:    "Install Basalt again. The install puts the two libraries beside the program.",
			Action:      ActionEngines,
			FieldNote:   "FN-32",
			Linux: &LinuxText{
				Cause:     "Basalt cannot load its cuBLAS libraries.",
				NextStep:  "Remove this copy of Basalt and install it again. The install downloads the libraries when the system has none.",
				Action:    ActionEngines,
				FieldNote: "FN-49",
			},
			Source: "internal/engine/basalt/exit.go:137",
		},
		{
			Code:             "driver_too_old",
			Engines:          []engine.ID{engine.Basalt},
			Classes:          []engine.ExitClass{engine.ExitMissingLibrary},
			Patterns:         driverPatterns(),
			ByDriver:         true,
			Certain:          true,
			Cause:            "The NVIDIA driver is too old for this engine. Windows on Arm needs driver branch R616 or newer.",
			CauseProbably:    "The NVIDIA driver is probably too old for this engine. Windows on Arm needs driver branch R616 or newer.",
			NextStep:         "Update the NVIDIA driver, then load again.",
			NextStepProbably: "If Doctor also marks the driver, update the NVIDIA driver, then load again.",
			Action:           ActionDoctor,
			FieldNote:        "FN-32",
			Linux: &LinuxText{
				Cause:            "The NVIDIA driver is too old for this engine. Linux needs driver branch R580 or newer.",
				CauseProbably:    "The NVIDIA driver is probably too old for this engine. Linux needs driver branch R580 or newer.",
				NextStep:         "Update the NVIDIA driver, restart the system, then load again. Under WSL2, update it on the host system.",
				NextStepProbably: "If nvidia-smi shows a driver older than R580, update the NVIDIA driver, then load again. Under WSL2, update it on the host system.",
				Action:           ActionLoadAgain,
				FieldNote:        "FN-49",
			},
			Source: "internal/engine/basalt/exit.go:133; internal/doctor/checks_driver.go:14",
		},

		// Class: the rules that need only the class of the exit.
		{
			Code:         "basalt_ram_tier",
			Engines:      []engine.ID{engine.Basalt},
			Classes:      []engine.ExitClass{engine.ExitOutOfMemory},
			LacksSetting: "resident-budget-gib",
			Certain:      false,
			Cause:        "Basalt probably kept too much of the model in RAM. A large pack needs a cap on the RAM that Basalt keeps.",
			NextStep:     "Set the RAM tier (resident-budget-gib) in the launch settings, and load again. If Spork proposes a value there, use it.",
			Action:       ActionLaunchSettings,
			FieldNote:    "FN-39",
			Source:       "internal/engine/basalt/exit.go:123; FN-46",
		},
		{
			Code:     "out_of_memory",
			Classes:  []engine.ExitClass{engine.ExitOutOfMemory},
			Certain:  false,
			Cause:    "The engine probably ran out of memory while it loaded the model. The log does not say which memory.",
			NextStep: "Load it again with a shorter context.",
			Action:   ActionLaunchSettings,
			Source:   "internal/engine/status.go:218; internal/engine/llamacpp/exit.go:39",
		},
		{
			Code:      "cuda_runtime_missing",
			Engines:   []engine.ID{engine.LlamaCpp},
			Classes:   []engine.ExitClass{engine.ExitMissingLibrary},
			Certain:   false,
			Cause:     "A CUDA runtime library is probably missing beside the llama.cpp program.",
			NextStep:  "Install llama.cpp again. The install puts the runtime files beside the program.",
			Action:    ActionEngines,
			FieldNote: "FN-50",
			Source:    "internal/engine/llamacpp/exit.go:52",
		},
		{
			Code:     "library_missing",
			Classes:  []engine.ExitClass{engine.ExitMissingLibrary},
			Certain:  false,
			Cause:    "The engine probably could not load a library that it needs.",
			NextStep: "Install the engine again.",
			Action:   ActionEngines,
			Linux: &LinuxText{
				Cause:    "The engine probably could not load a library that it needs.",
				NextStep: "Install the engine again. If the load fails again, install the library that the engine log names on your system.",
				Action:   ActionEngines,
			},
			Source: "internal/engine/status.go:201; internal/engine/status.go:227",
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
			Certain:  true,
			Cause:    "The engine stopped suddenly.",
			NextStep: "Load the model again. If it stops again, report it on GitHub.",
			Action:   ActionLoadAgain,
			Source:   "internal/engine/status.go:206; internal/engine/vllm/exit.go:54",
		},
		{
			Code:     "unknown",
			Certain:  false,
			Cause:    "Spork does not know why the load failed.",
			NextStep: "Report it on GitHub, after you remove folder names from the log lines.",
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
	return len(r.Patterns) > 0 || len(r.WordPatterns) > 0 || r.FailureLine != ""
}

// view is the part of the log that the rules read: the lines that are not
// noise, and the same lines in lower case, joined.
type view struct {
	lines []string
	text  string
}

// match reports whether the rule applies to the input. It returns the
// position of the last pattern in the log, or -1 when no pattern decides, and
// whether the match is certain.
func (r Rule) match(in Input, v view) (pos int, certain, ok bool) {
	if !r.inScope(in, v) {
		return -1, false, false
	}
	switch {
	case r.explicit():
		return -1, r.Certain, true
	case r.patterned():
		if at, found := r.logPos(v.text); found {
			return at, r.Certain, true
		}
		if r.ByDriver && driverTooOld(in.GOOS, in.Facts) {
			return -1, false, true
		}
		return -1, false, false
	default:
		return -1, r.Certain, true
	}
}

// inScope checks the conditions of the input that every rule has.
func (r Rule) inScope(in Input, v view) bool {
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
	if r.NoBlame && namesOption(v.lines) {
		return false
	}
	return !anyIn(v.text, r.Unless)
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
	for _, p := range r.WordPatterns {
		if i := lastOnFailureLine(text, p); i > at {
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

// lastOnFailureLine returns the position of the last phrase that sits on a
// line with a failure word, or -1.
func lastOnFailureLine(text, phrase string) int {
	at, offset := -1, 0
	for _, line := range strings.Split(text, "\n") {
		if i := strings.LastIndex(line, phrase); i >= 0 && anyIn(line, failureWords) {
			at = offset + i
		}
		offset += len(line) + 1
	}
	return at
}

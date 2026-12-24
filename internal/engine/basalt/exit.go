package basalt

import (
	"regexp"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// The exit codes of Basalt.
const (
	// ExitRefused is the code of a start that the server or the engine
	// refused for its settings. The same start fails again, so it is never
	// retried.
	ExitRefused = 78
	// ExitNoModel is the code of a server that has no model that passed its
	// checks. The parser of the server uses it for a command line that it
	// cannot read as well.
	ExitNoModel = 2
)

// The codes of the causes that Explain names.
const (
	CauseRefusedSetting = "setting_refused"
	CauseNoModel        = "no_model_passed"
	CauseOutOfMemory    = "out_of_memory"
	CauseRAMRanOut      = "ram_ran_out"
	CauseCublasMissing  = "cublas_missing"
	CauseDriverTooOld   = "driver_too_old"
	CausePortInUse      = "port_in_use"
	CausePackUnreadable = "pack_unreadable"
)

// Exit says why a Basalt process ended.
type Exit struct {
	// Class is the class of the contract.
	Class engine.ExitClass
	// Cause is a stable code for the cause, or empty when the cause is not
	// known. A class holds several causes: a driver that is too old is a
	// missing library to the contract, because the contract has no class of
	// its own for it.
	Cause string
	// Setting names the option that the log blames, without the dashes. It is
	// empty when the log names none. It is a plain option name, never a value.
	Setting string
	// Message says what happened and what to do. It holds no path, no model
	// name and no text of the log.
	Message string
}

// ClassifyExit says why the launcher ended, from its exit code and the end of
// its log. Explain gives the same class with the cause and a message.
func (a *Adapter) ClassifyExit(code int, logTail string) engine.ExitClass {
	return a.Explain(code, logTail).Class
}

// Explain classifies an exit and says what it means. The exit codes of
// Basalt come first: the server decides them, and its log lines cannot
// change them. For every other code the log names the cause, and the last
// cause that it names wins, as in the shared rules. What the log does not
// name is left to the shared rules and is "unknown" at last.
func (a *Adapter) Explain(code int, logTail string) Exit {
	if class := engine.ClassifyExit(code, ""); class == engine.ExitClean {
		return Exit{Class: engine.ExitClean}
	}
	switch code {
	case ExitRefused:
		return refused(CauseRefusedSetting, logTail,
			"Basalt refused a setting of the recipe, so the same start would fail again.")
	case ExitNoModel:
		return refused(CauseNoModel, logTail,
			"No model passed the checks of the Basalt server, or the server could not read its options, so the same start would fail again.")
	}
	if cause, ok := causeOf(logTail); ok {
		return cause
	}
	class := engine.ClassifyExit(code, logTail)
	return Exit{Class: class, Message: unknownMessage(class)}
}

func unknownMessage(class engine.ExitClass) string {
	switch class {
	case engine.ExitCrash:
		return "Basalt crashed. The log holds the details."
	case engine.ExitMissingLibrary:
		return "Basalt could not load a library. Check the cuBLAS libraries and the driver."
	case engine.ExitOutOfMemory:
		return "Basalt ran out of memory."
	case engine.ExitPortInUse:
		return "The port of Basalt is already in use."
	default:
		return "Basalt ended and nothing in its log says why."
	}
}

// refused builds the answer for a refusal that the exit code gives. The log
// can name the option that was refused.
func refused(cause, logTail, message string) Exit {
	e := Exit{Class: engine.ExitRefusedSetting, Cause: cause, Message: message}
	// A pack that cannot be read fails the checks of the server as well.
	if lastIndex(strings.ToLower(logTail), packPatterns()) >= 0 {
		e.Cause = CausePackUnreadable
		e.Message = "Basalt cannot read the pack, or the file is not a Basalt pack, so the same start would fail again. Check the model."
		return e
	}
	if name := blamedOption(logTail); name != "" {
		e.Setting = name
		e.Message += " The log names the option " + name + "."
	}
	return e
}

// A cause that the log names: its patterns, class and text. Every pattern
// is in lower case.
type logCause struct {
	cause    string
	class    engine.ExitClass
	patterns []string
	message  string
}

func causes() []logCause {
	return []logCause{
		// The engine watches the free RAM during a load and ends itself before
		// the system starts to swap. Every form of its line starts with these words.
		{CauseRAMRanOut, engine.ExitOutOfMemory, []string{"ram ran out loading"},
			"The free RAM ran out while Basalt loaded the model, so Basalt stopped the load. Close programs that use much RAM. " +
				"If the RAM runs out again, lower the RAM tier (resident-budget-gib) or choose a smaller model."},
		{CauseOutOfMemory, engine.ExitOutOfMemory, []string{
			"out of memory", "out_of_memory", "outofmemory", "bad_alloc", "failed to allocate", "cannot allocate memory",
			"not enough memory", "insufficient memory", "paging file is too small", "free commit", "commit limit",
			"commit charge used up while loading", "cannot pin", "failed to pin", "page-lock",
		}, "Basalt ran out of memory while it loaded the model. Lower the RAM tier (resident-budget-gib), the context (max-context) or the cache sizes, " +
			"close other programs, or reduce the memory that the engine reserves. On Windows, enlarging the page file can also help."},
		{CausePortInUse, engine.ExitPortInUse, []string{
			"address already in use", "only one usage of each socket address", "eaddrinuse", "port is already in use",
			"winerror 10048", "errno 10048", "errno 98",
		}, "The port of Basalt is already in use by another program. Spork picks another port for the next start."},
		{CauseDriverTooOld, engine.ExitMissingLibrary, []string{
			"driver version is insufficient", "driver is too old", "driver too old", "cuda driver version is insufficient",
			"requires a newer driver", "update the nvidia driver",
		}, "The NVIDIA driver is too old for this build of Basalt. Use R616 or newer on Windows on Arm, or R580 or newer on Linux."},
		{CauseCublasMissing, engine.ExitMissingLibrary, nil, cublasMissingMessage},
	}
}

// cublasMissingMessage says how to fix a cuBLAS library that Basalt cannot
// load. The doctor of Linux gives the same cause, so both paths share it.
const cublasMissingMessage = "Basalt cannot load a cuBLAS library. On Windows on Arm, put cublas64_13.dll and cublasLt64_13.dll next to basalt.exe. " +
	"On Linux, remove this copy of Basalt and install it again: the install downloads the libraries when the system has none. " +
	"Or set engines.cublas_dir to a folder that holds libcublas.so.13 and libcublasLt.so.13. " +
	"Or install the cuBLAS package of CUDA 13 and run \"sudo ldconfig\"."

func packPatterns() []string {
	return []string{
		"not a basalt model", "bad magic", "basaltmf", "cannot read the pack", "cannot read the model file",
		"could not read the model file", "cannot open the model file", "cannot open model", "model file not found",
		"no such model file", "truncated model file",
	}
}

// causeOf finds the cause that the log names last.
func causeOf(logTail string) (Exit, bool) {
	text := strings.ToLower(logTail)
	best, at := Exit{}, -1
	for _, c := range causes() {
		i := lastIndex(text, c.patterns)
		if c.cause == CauseCublasMissing {
			i = lastCublasFailure(text)
		}
		if i > at {
			best, at = Exit{Class: c.class, Cause: c.cause, Message: c.message}, i
		}
	}
	if i := lastIndex(text, packPatterns()); i > at {
		best, at = Exit{Class: engine.ExitRefusedSetting, Cause: CausePackUnreadable,
			Message: "Basalt cannot read the pack, or the file is not a Basalt pack, so the same start would fail again. Check the model."}, i
	}
	return best, at >= 0
}

// lastIndex returns the largest position of any pattern in text, or -1.
func lastIndex(text string, patterns []string) int {
	at := -1
	for _, p := range patterns {
		if i := strings.LastIndex(text, p); i > at {
			at = i
		}
	}
	return at
}

// lastCublasFailure returns the position of the last line that names a cuBLAS
// library and says that it failed to load. A line that only mentions cuBLAS,
// as the start line of a healthy engine does, does not count.
func lastCublasFailure(text string) int {
	at, offset := -1, 0
	for line := range strings.Lines(text) {
		if strings.Contains(line, "cublas") {
			for _, word := range []string{"not found", "could not", "cannot", "can't", "failed", "missing", "unable", "error"} {
				if strings.Contains(line, word) {
					at = offset
					break
				}
			}
		}
		offset += len(line)
	}
	return at
}

// optionInLog finds an option name after a blank, a quote, a colon or an equal
// sign, and before something that cannot be part of a name. A path with
// dashes in it does not match.
var optionInLog = regexp.MustCompile(`(?:^|[\s'"` + "`" + `(:=])--([a-z][a-z0-9]*(?:-[a-z0-9]+)*)(?:$|[^A-Za-z0-9_-])`)

// blamedOption returns the first option that the log names, without the
// dashes. It returns an empty text when the log names none or the name is not
// a plain option name.
func blamedOption(logTail string) string {
	for line := range strings.Lines(logTail) {
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "refus") && !strings.Contains(lower, "error") && !strings.Contains(lower, "invalid") &&
			!strings.Contains(lower, "unknown") && !strings.Contains(lower, "unrecognized") && !strings.Contains(lower, "expected") &&
			!strings.Contains(lower, "not allowed") && !strings.Contains(lower, "cannot") {
			continue
		}
		if m := optionInLog.FindStringSubmatch(line); m != nil && engine.CheckKey(m[1]) == nil {
			return m[1]
		}
	}
	return ""
}

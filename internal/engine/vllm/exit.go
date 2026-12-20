package vllm

import (
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// argparseExit is the exit code of Python's argparse for a command line that
// it refuses.
const argparseExit = 2

// ClassifyExit says why a vLLM process ended, from its exit code and the end
// of its log.
//
// A line of the log decides before the code does, and when several causes
// show, the last one in the log wins, as in engine.ClassifyExit. The classes
// hold no path and no model name: they are fixed names.
//
// The contract has no class for a load that ran into the engine's own
// timeout, so that case is "crash". A Python module that is missing is
// "missing_library": its advice is a setting of the environment (field note
// FN-62), and the log tail still names the module for the advisor.
func (a *Adapter) ClassifyExit(code int, logTail string) engine.ExitClass {
	if code == 0 {
		return engine.ExitClean
	}
	if class, ok := classifyLog(code, logTail); ok {
		return class
	}
	return engine.ClassifyExit(code, logTail)
}

// logCause is a class and the log lines that show it.
type logCause struct {
	class    engine.ExitClass
	patterns []string
}

func logCauses() []logCause {
	return []logCause{
		{engine.ExitRefusedSetting, []string{
			"unrecognized arguments", "error: argument ", "invalid choice:", "expected one argument",
			"validationerror", "value error,",
		}},
		{engine.ExitOutOfMemory, []string{
			// A page-locked allocation that failed reports as a CUDA
			// out-of-memory error from cuMemHostAlloc (field note FN-63).
			"cumemhostalloc", "cudaerrormemoryallocation", "no available memory for the cache blocks",
			"less than desired gpu memory utilization", "cuda out of memory", "outofmemoryerror",
		}},
		{engine.ExitMissingLibrary, []string{"modulenotfounderror", "no module named", "importerror: cannot import name"}},
		{engine.ExitPortInUse, []string{"[errno 10048]", "[winerror 10048]", "[errno 98]"}},
		{engine.ExitCrash, []string{
			"timed out waiting for engine core processes to start", "enginedeaderror",
		}},
	}
}

// classifyLog returns the class that the last matching line shows.
func classifyLog(code int, logTail string) (engine.ExitClass, bool) {
	text := strings.ToLower(logTail)
	best, at := engine.ExitUnknown, -1
	for _, cause := range logCauses() {
		for _, p := range cause.patterns {
			i := strings.LastIndex(text, p)
			if i < 0 {
				continue
			}
			// The words "error" and "value error" also occur in a plain
			// crash. Only the exit code of argparse and a validation error
			// of the config make them a refused setting.
			if cause.class == engine.ExitRefusedSetting && code != argparseExit && !strings.Contains(p, "validation") && !strings.Contains(p, "value error") {
				continue
			}
			if i > at {
				best, at = cause.class, i
			}
		}
	}
	if at < 0 && code == argparseExit && strings.Contains(text, "usage: vllm") {
		return engine.ExitRefusedSetting, true
	}
	return best, at >= 0
}

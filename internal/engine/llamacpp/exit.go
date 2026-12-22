package llamacpp

import (
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// ClassifyExit says why a llama-server process ended. The log lines that the
// server prints name the cause better than its exit code, which is 1 for
// every failure. The class never holds a path or a model name from the log.
//
// A model file that cannot be read, a split set that is not whole, an
// option that the build refuses, and a model whose architecture the build does
// not know are all ExitRefusedSetting: the same start fails again, so it is not
// retried. The contract has no class of its own for a bad model file.
//
// An out of memory error at the load of a model with a large expert cache
// means that the cache is too large for the memory that is free now (FN-51).
//
// The lines that ExpectedNoise describes are set aside first. They are
// printed at a healthy start, so a failure must not be classed by them.
func (a *Adapter) ClassifyExit(code int, logTail string) engine.ExitClass {
	logTail = withoutExpectedNoise(logTail)
	if code != 0 {
		if class, ok := classifyLog(logTail); ok {
			return class
		}
	}
	return engine.ClassifyExit(code, logTail)
}

// withoutExpectedNoise returns the log tail without the lines that hold an
// expected pattern. A line is set aside only when it holds a pattern of
// ExpectedNoise, as a plain substring. Every other line stays, in its order.
func withoutExpectedNoise(logTail string) string {
	noise := ExpectedNoise()
	lines := strings.Split(logTail, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if !isExpectedNoise(line, noise) {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// isExpectedNoise reports whether a line holds one of the patterns.
func isExpectedNoise(line string, noise []Noise) bool {
	for _, n := range noise {
		if strings.Contains(line, n.Pattern) {
			return true
		}
	}
	return false
}

// causes returns the log patterns of each cause, in lower case. They are the
// messages of llama-server and of ggml.
func causes() []struct {
	class    engine.ExitClass
	patterns []string
} {
	return []struct {
		class    engine.ExitClass
		patterns []string
	}{
		{engine.ExitOutOfMemory, []string{
			"cudamalloc failed", "unable to allocate", "failed to allocate", "std::bad_alloc",
			"cuda error: out of memory", "out of memory",
		}},
		{engine.ExitPortInUse, []string{
			"couldn't bind http server socket", "address already in use", "only one usage of each socket address",
		}},
		{engine.ExitRefusedSetting, []string{
			"error: invalid argument", "error while handling argument",
			"invalid magic characters", "failed to read magic", "failed to open gguf file",
			"illegal split file", "invalid split file", "missing split file",
			"is not within the file bounds", "corrupted or incomplete",
			"unknown model architecture", "unsupported model architecture",
		}},
		{engine.ExitMissingLibrary, []string{"the specified module could not be found"}},
	}
}

// exitPatterns returns every log pattern of causes.
func exitPatterns() []string {
	var out []string
	for _, c := range causes() {
		out = append(out, c.patterns...)
	}
	return out
}

// classifyLog finds the cause that the log names last.
func classifyLog(logTail string) (engine.ExitClass, bool) {
	text := strings.ToLower(logTail)
	best, at := engine.ExitUnknown, -1
	for _, cause := range causes() {
		for _, p := range cause.patterns {
			if i := strings.LastIndex(text, p); i > at {
				best, at = cause.class, i
			}
		}
	}
	return best, at >= 0
}

// Noise is a log pattern that a running llama-server prints at its start and
// that must not alarm a user.
type Noise struct {
	// Pattern is a text that a log line holds.
	Pattern string
	// Why says in one sentence why the line is expected.
	Why string
}

// ExpectedNoise returns the log patterns that are expected at the start of a
// server (FN-55), for the error advisor. A pattern is as narrow as it can be,
// because a line that matches is not shown as a problem: a pattern that
// matched a real failure would hide it.
func ExpectedNoise() []Noise {
	return []Noise{
		{
			Pattern: "llama_params_fit",
			Why:     "The server tries trial sizes before the real load, to fit the model into the free memory, and it logs each trial, including the ones that do not fit.",
		},
	}
}

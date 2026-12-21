package advisor

import (
	"strings"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/llamacpp"
)

// harmless returns the indexes of the log lines that the engine prints at its
// start and that are not a problem (FN-55). Only llama.cpp has such lines. The
// result is never nil.
func harmless(engineID engine.ID, tail []string) []int {
	out := []int{}
	if engineID != engine.LlamaCpp {
		return out
	}
	var patterns []string
	for _, n := range llamacpp.ExpectedNoise() {
		patterns = append(patterns, strings.ToLower(n.Pattern))
	}
	for i, line := range tail {
		if anyIn(strings.ToLower(line), patterns) {
			out = append(out, i)
		}
	}
	return out
}

package advisor

import (
	"strings"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/llamacpp"
)

// harmless returns the indexes of the log lines that the engine prints at its
// start and that are not a problem (FN-55). Only llama.cpp has such lines.
func harmless(engineID engine.ID, tail []string) []int {
	if engineID != engine.LlamaCpp {
		return nil
	}
	var patterns []string
	for _, n := range llamacpp.ExpectedNoise() {
		patterns = append(patterns, strings.ToLower(n.Pattern))
	}
	var out []int
	for i, line := range tail {
		if anyIn(strings.ToLower(line), patterns) {
			out = append(out, i)
		}
	}
	return out
}

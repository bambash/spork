package engine

import "strings"

// refusalStarts are the starts of the texts that Basalt sends when it refuses
// a request: a prompt that is too long, a grammar or a sampling setting that
// it cannot use, and a request for a feature the engine lacks. The texts are
// Basalt's. A refusal is no fault of the engine, and it can quote the request.
// The reader of the signs of a fault and the gateway both use this list, so it
// is kept in one place.
var refusalStarts = []string{
	"prompt (", "bad request:", "sampling ", "logit_bias:", "grammar:", "ppl:",
	"a token id is outside the vocabulary", "this engine was started without --vision",
	"the prompt cannot end in an image",
	"request exceeds the context window", "prompt is too long:",
	"input length and `max_tokens`",
}

// RefusalStarts returns a copy of the starts that RefusesRequest looks for.
func RefusalStarts() []string {
	return append([]string(nil), refusalStarts...)
}

// RefusesRequest reports whether text starts like a refusal of the request.
func RefusesRequest(text string) bool {
	for _, start := range refusalStarts {
		if strings.HasPrefix(text, start) {
			return true
		}
	}
	return false
}

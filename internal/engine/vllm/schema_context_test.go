package vllm

import (
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func TestSchemaNamesTheContextKeyOfVLLM(t *testing.T) {
	a := New(Options{})
	got := a.Schema(engine.NewCapabilities([]string{"max-model-len", "max-num-seqs"}, nil, nil))
	if got.ContextKey != "max-model-len" || got.ContextGrows {
		t.Errorf("ContextKey = %q, ContextGrows = %v; want max-model-len and false", got.ContextKey, got.ContextGrows)
	}
	none := a.Schema(engine.NewCapabilities([]string{"max-num-seqs"}, nil, nil))
	if none.ContextKey != "" || none.ContextGrows {
		t.Errorf("a build without max-model-len: ContextKey = %q, ContextGrows = %v; want neither", none.ContextKey, none.ContextGrows)
	}
}

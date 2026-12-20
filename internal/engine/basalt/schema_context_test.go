package basalt

import (
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func TestSchemaMarksTheContextOfBasaltAsGrowing(t *testing.T) {
	a := New(Options{})
	got := a.Schema(engine.NewCapabilities([]string{"max-context", "kv"}, nil, nil))
	if got.ContextKey != "max-context" || !got.ContextGrows {
		t.Errorf("ContextKey = %q, ContextGrows = %v; want max-context and true", got.ContextKey, got.ContextGrows)
	}
	none := a.Schema(engine.NewCapabilities([]string{"kv"}, nil, nil))
	if none.ContextKey != "" || none.ContextGrows {
		t.Errorf("a build without max-context: ContextKey = %q, ContextGrows = %v; want neither", none.ContextKey, none.ContextGrows)
	}
}

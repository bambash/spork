package llamacpp

import (
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func TestSchemaNamesTheContextKeyOfLlamaCpp(t *testing.T) {
	a := New(Deps{})
	got := a.Schema(engine.NewCapabilities([]string{"ctx-size", "parallel"}, nil, nil))
	if got.ContextKey != "ctx-size" || got.ContextGrows {
		t.Errorf("ContextKey = %q, ContextGrows = %v; want ctx-size and false", got.ContextKey, got.ContextGrows)
	}
	none := a.Schema(engine.NewCapabilities([]string{"parallel"}, nil, nil))
	if none.ContextKey != "" || none.ContextGrows {
		t.Errorf("a build without ctx-size: ContextKey = %q, ContextGrows = %v; want neither", none.ContextKey, none.ContextGrows)
	}
}

package fake

import "testing"

func TestSchemaNamesTheContextKeyOfTheFakeEngine(t *testing.T) {
	adapter, _ := testAdapter(t)
	got := adapter.Schema(wantCapabilities())
	if got.ContextKey != optContext || got.ContextGrows {
		t.Errorf("ContextKey = %q, ContextGrows = %v; want %q and false", got.ContextKey, got.ContextGrows, optContext)
	}
}

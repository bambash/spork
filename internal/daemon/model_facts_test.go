package daemon

import (
	"reflect"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/gateway"
)

func TestGatewayModelOfCarriesTheFacts(t *testing.T) {
	yes := true
	a := fleet.Advertised{
		Entry: fleet.ModelEntry{Engine: engine.Fake, Ref: engine.ModelRef{
			ID: "demo-tern-3b", Name: "tern-3b", Format: engine.FormatFake, ContextLength: 65536, Vision: true,
		}},
		Facts: fleet.ModelFacts{ContextLength: 16384, MaxOutputTokens: 4096, Vision: false, Reasoning: &yes, ReasoningLevels: []string{"low"}},
	}
	got := gatewayModelOf(a)
	want := gateway.Model{
		ID: "demo-tern-3b", Name: "tern-3b", Engine: string(engine.Fake), Format: string(engine.FormatFake),
		ContextLength: 16384, MaxOutputTokens: 4096, Vision: false, Reasoning: &yes, ReasoningLevels: []string{"low"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("gatewayModelOf = %+v, want %+v: the facts, not the model files, decide", got, want)
	}
	a.Facts.ReasoningLevels[0] = "max"
	*a.Facts.Reasoning = false
	if got.ReasoningLevels[0] != "low" || !*got.Reasoning {
		t.Error("the gateway model shares memory with the facts of the fleet")
	}
}

// TestGatewayModelOfCarriesTheMark checks that the engine copy's mark reaches
// the model list of the gateway, and that a model without a mark has none.
func TestGatewayModelOfCarriesTheMark(t *testing.T) {
	marked := gatewayModelOf(fleet.Advertised{
		Entry:       fleet.ModelEntry{Engine: engine.LlamaCpp, Ref: engine.ModelRef{ID: "gguf-osprey-1a2b3c4d", Name: "osprey"}},
		Unsupported: true,
	})
	if !marked.Unsupported {
		t.Error("the gateway model has no mark for an unsupported model")
	}
	plain := gatewayModelOf(fleet.Advertised{Entry: fleet.ModelEntry{Engine: engine.LlamaCpp, Ref: engine.ModelRef{ID: "gguf-osprey-1a2b3c4d"}}})
	if plain.Unsupported {
		t.Error("the gateway model has a mark without an unsupported model")
	}
}

func TestGatewayModelOfCarriesTheKind(t *testing.T) {
	base := fleet.Advertised{Entry: fleet.ModelEntry{Engine: engine.Fake, Ref: engine.ModelRef{ID: "demo-tern-3b", Name: "tern-3b"}}}
	if got := gatewayModelOf(base); got.Draft {
		t.Errorf("a model with the zero kind: Draft = true, want false")
	}
	base.Entry.Kind = fleet.KindModel
	if got := gatewayModelOf(base); got.Draft {
		t.Errorf("a model of kind %q: Draft = true, want false", fleet.KindModel)
	}
	base.Entry.Kind = fleet.KindDraft
	if got := gatewayModelOf(base); !got.Draft {
		t.Errorf("a draft: Draft = false, want true")
	}
}

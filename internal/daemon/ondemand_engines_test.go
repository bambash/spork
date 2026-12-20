package daemon

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
)

func TestOnDemandChoicesAreTheEnginesOfSpork(t *testing.T) {
	want := []string{string(engine.Basalt), string(engine.LlamaCpp), string(engine.VLLM)}
	if got := config.OnDemandEngineChoices(); !slices.Equal(got, want) {
		t.Errorf("config.OnDemandEngineChoices() = %q, want the engine IDs %q", got, want)
	}
	if got := config.Default().Gateway.OnDemandEngines; !slices.Equal(got, []string{string(engine.Basalt)}) {
		t.Errorf("the default of gateway.on_demand_engines = %q, want basalt alone", got)
	}
}

func TestOnDemandForAddsTheFakeEngineInDemoModeOnly(t *testing.T) {
	tests := []struct {
		ids  []string
		demo bool
		want []string
	}{
		{[]string{"basalt"}, false, []string{"basalt"}},
		{[]string{"basalt"}, true, []string{"basalt", "fake"}},
		{nil, true, []string{"fake"}},
		{[]string{}, false, []string{}},
	}
	for _, tt := range tests {
		if got := onDemandFor(tt.ids, tt.demo); !slices.Equal(got, tt.want) {
			t.Errorf("onDemandFor(%q, %v) = %q, want %q", tt.ids, tt.demo, got, tt.want)
		}
	}
}

func TestApplyGatewaySavesTheEnginesOfTheLoadOnDemandWithoutABind(t *testing.T) {
	s := &scriptedListen{}
	h := newTestHost(t, s)
	h.engineNames = map[string]string{"basalt": "Basalt", "llamacpp": "llama.cpp", "vllm": "vLLM", "fake": "Fake engine"}
	var given [][]string
	h.setOnDemand = func(ids []string) { given = append(given, slices.Clone(ids)) }
	cur := h.cur.Load()
	ctx := context.Background()
	load := func() config.Config {
		t.Helper()
		cfg, err := config.Load(h.layout.ConfigFile())
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	first, err := h.GatewaySettings(ctx)
	if err != nil {
		t.Fatalf("GatewaySettings: %v", err)
	}
	wantChoices := []apitypes.GatewayEngine{{ID: "basalt", Name: "Basalt"}, {ID: "llamacpp", Name: "llama.cpp"}, {ID: "vllm", Name: "vLLM"}}
	if !slices.Equal(first.OnDemandEngines, []string{"basalt"}) || !reflect.DeepEqual(first.OnDemandChoices, wantChoices) {
		t.Errorf("settings = %q and %+v, want basalt and the three real engines", first.OnDemandEngines, first.OnDemandChoices)
	}

	list := []string{"llamacpp", "basalt"}
	got, err := h.ApplyGateway(ctx, apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: cur.port, OnDemandEngines: &list})
	if err != nil {
		t.Fatalf("ApplyGateway: %v", err)
	}
	if !slices.Equal(got.OnDemandEngines, list) {
		t.Errorf("answer = %q, want %q", got.OnDemandEngines, list)
	}
	if calls := s.called(); len(calls) != 1 || h.cur.Load() != cur {
		t.Errorf("binds = %v, want only the first: a new list binds nothing", calls)
	}
	if saved := load().Gateway.OnDemandEngines; !slices.Equal(saved, list) {
		t.Errorf("saved = %q, want %q", saved, list)
	}
	if !reflect.DeepEqual(given, [][]string{list}) {
		t.Errorf("the running gateway got %q, want %q once", given, list)
	}

	// A request without a list keeps the saved one and changes nothing.
	if got, err = h.ApplyGateway(ctx, apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: cur.port}); err != nil || !slices.Equal(got.OnDemandEngines, list) {
		t.Errorf("ApplyGateway without a list = %q, %v; want %q", got.OnDemandEngines, err, list)
	}
	if len(given) != 1 {
		t.Errorf("the running gateway got %d lists, want 1", len(given))
	}

	// The empty list turns the load on demand off, and is saved.
	empty := []string{}
	if got, err = h.ApplyGateway(ctx, apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: cur.port, OnDemandEngines: &empty}); err != nil || got.OnDemandEngines == nil || len(got.OnDemandEngines) != 0 {
		t.Fatalf("ApplyGateway with the empty list = %#v, %v", got.OnDemandEngines, err)
	}
	if saved := load().Gateway.OnDemandEngines; len(saved) != 0 {
		t.Errorf("saved = %q, want the empty list", saved)
	}
	if len(given) != 2 || len(given[1]) != 0 {
		t.Errorf("the running gateway got %q, want the empty list last", given)
	}

	// A list that the rules refuse changes nothing.
	for _, tt := range []struct {
		list []string
		code string
	}{
		{[]string{"fake"}, config.CodeInvalidChoice},
		{[]string{"basalt", "basalt"}, config.CodeRepeatedEntry},
		{[]string{"engine-of-tomorrow"}, config.CodeInvalidChoice},
	} {
		bad := tt.list
		_, err := h.ApplyGateway(ctx, apitypes.GatewaySettingsRequest{Host: "127.0.0.1", Port: cur.port, OnDemandEngines: &bad})
		if codes := codesOf(err); !slices.Equal(codes, []string{tt.code}) {
			t.Errorf("list %q: codes %v, want [%s]", tt.list, codes, tt.code)
		}
	}
	if saved := load().Gateway.OnDemandEngines; len(saved) != 0 {
		t.Errorf("saved after the refused lists = %q, want the empty list", saved)
	}
	if len(given) != 2 {
		t.Errorf("the running gateway got %d lists, want 2", len(given))
	}
}

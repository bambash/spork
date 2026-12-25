package gateway_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/bambash/spork/internal/gateway"
)

// entriesByID returns the raw entries of a model list by their id.
func entriesByID(raw []map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, e := range raw {
		id, _ := e["id"].(string)
		out[id] = e
	}
	return out
}

// wantKey checks that the entry holds the key with the JSON value want, or
// that it holds no such key when want is empty.
func wantKey(t *testing.T, entry map[string]any, key, want string) {
	t.Helper()
	value, ok := entry[key]
	if want == "" {
		if ok {
			t.Errorf("entry %v holds %s = %v, want no such key", entry["id"], key, value)
		}
		return
	}
	if !ok {
		t.Errorf("entry %v holds no %s, want %s", entry["id"], key, want)
		return
	}
	got, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("entry %v: %s = %s, want %s", entry["id"], key, got, want)
	}
}

// jsonKind names the JSON type of a decoded value.
func jsonKind(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case nil:
		return "missing"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func TestTheModelListStatesTheFactsThatAHarnessReads(t *testing.T) {
	yes, no := true, false
	seeing := gateway.Model{
		ID: "lib/vista-4b", Name: "vista-4b", Engine: "fake", Format: "gguf", ContextLength: 65536,
		MaxOutputTokens: 16384, Vision: true, Reasoning: &yes, ReasoningLevels: []string{"low", "high"},
	}
	plain := gateway.Model{
		ID: "lib/plain-2b", Name: "plain-2b", Engine: "fake", Format: "gguf", ContextLength: 8192,
		MaxOutputTokens: 2048, Reasoning: &no, ReasoningLevels: []string{"low"},
	}
	bare := gateway.Model{ID: "lib/bare-1b", Name: "bare-1b", Engine: "fake", Format: "gguf"}
	f := newFakeFleet(t, seeing, plain, bare)
	r, _ := demandRig(t, f)
	_, _, raw := listModels(t, r)
	byID := entriesByID(raw)

	e := byID["vista-4b"]
	wantKey(t, e, "context_length", "65536")
	wantKey(t, e, "context_window", "65536")
	wantKey(t, e, "max_output_tokens", "16384")
	wantKey(t, e, "max_completion_tokens", "16384")
	wantKey(t, e, "architecture", `{"input_modalities":["text","image"],"output_modalities":["text"]}`)
	wantKey(t, e, "top_provider", `{"context_length":65536,"max_completion_tokens":16384}`)
	wantKey(t, e, "reasoning", "true")
	wantKey(t, e, "supported_parameters", `["reasoning"]`)
	wantKey(t, e, "reasoning_levels", `["low","high"]`)

	e = byID["plain-2b"]
	wantKey(t, e, "context_window", "8192")
	wantKey(t, e, "architecture", `{"input_modalities":["text"],"output_modalities":["text"]}`)
	wantKey(t, e, "reasoning", "false")
	wantKey(t, e, "supported_parameters", "")
	wantKey(t, e, "reasoning_levels", "")

	e = byID["bare-1b"]
	for _, key := range []string{
		"context_length", "context_window", "max_output_tokens", "max_completion_tokens",
		"top_provider", "reasoning", "supported_parameters", "reasoning_levels", "known_failures",
	} {
		wantKey(t, e, key, "")
	}
	wantKey(t, e, "architecture", `{"input_modalities":["text"],"output_modalities":["text"]}`)
}

// TestTheModelListNamesTheKnownFailures checks that the codes of the known
// failures of a model are listed, loaded or not, and that a model without one
// has no key.
func TestTheModelListNamesTheKnownFailures(t *testing.T) {
	pack := gateway.Model{
		ID: "lib/pack-5b", Name: "pack-5b", Engine: "fake", Format: "gguf",
		KnownFailures: []string{"long_prompt"},
	}
	f := newFakeFleet(t, pack, modelAlpha)
	r, _ := demandRig(t, f)
	_, _, raw := listModels(t, r)
	byID := entriesByID(raw)
	wantKey(t, byID["pack-5b"], "known_failures", `["long_prompt"]`)
	wantKey(t, byID["alpha-7b"], "known_failures", "")

	loaded := newFakeFleet(t, pack, modelAlpha)
	loaded.run(pack.ID, "inst-pack")
	r, _ = demandRig(t, loaded)
	_, _, raw = listModels(t, r)
	wantKey(t, entriesByID(raw)["pack-5b"], "known_failures", `["long_prompt"]`)
}

func TestAnEntryKeepsEveryKeyOfItsOldShape(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelTwinA, modelTwinB)
	f.run(modelAlpha.ID, "inst-alpha")
	r, _ := demandRig(t, f)
	_, _, raw := listModels(t, r)
	if len(raw) != 3 {
		t.Fatalf("the list holds %d entries, want 3", len(raw))
	}
	kinds := map[string]string{
		"id": "string", "object": "string", "created": "number", "owned_by": "string",
		"state": "string", "engine": "string", "format": "string",
	}
	for _, entry := range raw {
		for key, kind := range kinds {
			if got := jsonKind(entry[key]); got != kind {
				t.Errorf("entry %v: %s is %s, want %s", entry["id"], key, got, kind)
			}
		}
		if entry["object"] != "model" || entry["owned_by"] != "spork" {
			t.Errorf("entry %v: object %v, owned_by %v", entry["id"], entry["object"], entry["owned_by"])
		}
	}
	byID := entriesByID(raw)
	wantKey(t, byID["alpha-7b"], "state", `"loaded"`)
	wantKey(t, byID["alpha-7b"], "context_length", "4096")
	wantKey(t, byID["lib/same-a"], "state", `"not_loaded"`)
	wantKey(t, byID["lib/same-a"], "context_length", "")
}

func TestTheModelListFollowsTheFleetAtEachRequest(t *testing.T) {
	f := newFakeFleet(t, modelAlpha)
	r, _ := demandRig(t, f)
	_, _, raw := listModels(t, r)
	wantKey(t, entriesByID(raw)["alpha-7b"], "context_window", "4096")
	wantKey(t, entriesByID(raw)["alpha-7b"], "reasoning", "")

	yes := true
	f.change(func(f *fakeFleet) {
		f.models[0].ContextLength = 2048
		f.models[0].MaxOutputTokens = 512
		f.models[0].Vision = true
		f.models[0].Reasoning = &yes
	})
	_, _, raw = listModels(t, r)
	e := entriesByID(raw)["alpha-7b"]
	wantKey(t, e, "context_length", "2048")
	wantKey(t, e, "context_window", "2048")
	wantKey(t, e, "max_output_tokens", "512")
	wantKey(t, e, "architecture", `{"input_modalities":["text","image"],"output_modalities":["text"]}`)
	wantKey(t, e, "reasoning", "true")
}

// TestAStatedReplyLimitIsNotShownForTinyContexts checks the list for models
// whose stated reply limit is 0 because the rule of the fleet states none
// for a context of 1 to 3 tokens: such an entry holds no reply key.
func TestAStatedReplyLimitIsNotShownForTinyContexts(t *testing.T) {
	for _, length := range []int{1, 2, 3} {
		m := gateway.Model{ID: "lib/tiny-1b", Name: "tiny-1b", Engine: "fake", Format: "gguf", ContextLength: length}
		f := newFakeFleet(t, m)
		r, _ := demandRig(t, f)
		_, _, raw := listModels(t, r)
		e := entriesByID(raw)["tiny-1b"]
		wantKey(t, e, "context_window", fmt.Sprint(length))
		for _, key := range []string{"max_output_tokens", "max_completion_tokens"} {
			wantKey(t, e, key, "")
		}
		wantKey(t, e, "top_provider", fmt.Sprintf(`{"context_length":%d}`, length))
	}
}

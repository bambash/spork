package apitypes

import (
	"encoding/json"
	"testing"
)

func TestModelFactsSendsUnsetFactsAsNull(t *testing.T) {
	facts := ModelFacts{
		Model: "demo-tern-3b", ContextLength: 8192, ContextSource: ContextSourceModel,
		MaxOutputTokens: 2048, MaxOutputSource: FactSourceDefault, MaxOutputDefault: 2048,
		VisionSource: FactSourceDetected, ReasoningSource: FactSourceNone, ReasoningLevels: []string{},
		Owner: ModelFactsRequest{ReasoningLevels: []string{}},
	}
	data, err := json.Marshal(facts)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"model":"demo-tern-3b","context_length":8192,"context_source":"model","max_output_tokens":2048,` +
		`"max_output_source":"default","max_output_default":2048,"vision":false,"vision_source":"detected",` +
		`"vision_detected":false,"reasoning":null,"reasoning_source":"none","reasoning_levels":[],` +
		`"owner":{"max_output_tokens":null,"vision":null,"reasoning":null,"reasoning_levels":[]}}`
	if string(data) != want {
		t.Errorf("JSON =\n%s\nwant\n%s", data, want)
	}
}

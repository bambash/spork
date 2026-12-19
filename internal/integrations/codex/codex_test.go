package codex

import (
	"reflect"
	"testing"
)

func TestTop(t *testing.T) {
	tests := []struct {
		name          string
		contextLength int
		want          []Setting
	}{
		{
			name: "without a context length",
			want: []Setting{{Key: "model", Value: "example-model-7b"}, {Key: "model_provider", Value: "spork"}},
		},
		{
			name:          "with a context length",
			contextLength: 32768,
			want: []Setting{
				{Key: "model", Value: "example-model-7b"},
				{Key: "model_provider", Value: "spork"},
				{Key: "model_context_window", Value: "32768", Number: true},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Top("example-model-7b", tt.contextLength); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Top = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestProviderEntry(t *testing.T) {
	got := ProviderEntry("http://127.0.0.1:7775/v1")
	want := []Setting{
		{Key: "name", Value: "Spork"},
		{Key: "base_url", Value: "http://127.0.0.1:7775/v1"},
		{Key: "env_key", Value: "SPORK_API_KEY"},
		{Key: "wire_api", Value: "responses"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ProviderEntry = %+v, want %+v", got, want)
	}
	if ProviderTable != "model_providers.spork" {
		t.Errorf("ProviderTable = %q", ProviderTable)
	}
}

func TestManual(t *testing.T) {
	none := func(string) string { return "" }
	if got := Manual("", none); got != "" {
		t.Errorf("Manual without CODEX_HOME = %q, want empty", got)
	}
	withHome := func(name string) string {
		if name == HomeVar {
			return "example-folder"
		}
		return ""
	}
	if got := Manual("", withHome); got == "" {
		t.Error("Manual with CODEX_HOME = empty, want the reason")
	}
}

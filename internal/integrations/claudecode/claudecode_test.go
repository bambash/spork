package claudecode

import (
	"reflect"
	"testing"
)

func TestEnv(t *testing.T) {
	got := Env(Values{Origin: "http://127.0.0.1:7775", Key: "example-value-not-a-key", Model: "example-model-7b", ContextLength: 32768})
	want := [][2]string{
		{"ANTHROPIC_BASE_URL", "http://127.0.0.1:7775"},
		{"ANTHROPIC_AUTH_TOKEN", "example-value-not-a-key"},
		{"ANTHROPIC_MODEL", "example-model-7b"},
		{"ANTHROPIC_DEFAULT_OPUS_MODEL", "example-model-7b"},
		{"ANTHROPIC_DEFAULT_SONNET_MODEL", "example-model-7b"},
		{"ANTHROPIC_DEFAULT_HAIKU_MODEL", "example-model-7b"},
		{"CLAUDE_CODE_MAX_CONTEXT_TOKENS", "32768"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v\nwant %v", got, want)
	}
	if n := len(Env(Values{Origin: "o", Model: "m"})); n != 6 {
		t.Errorf("without a context length: %d variables, want 6", n)
	}
}

func TestManual(t *testing.T) {
	none := func(string) string { return "" }
	if got := Manual("", none); got != "" {
		t.Errorf("without CLAUDE_CONFIG_DIR: %q, want none", got)
	}
	set := func(name string) string {
		if name == ConfigDirVar {
			return "/example/config"
		}
		return ""
	}
	if got := Manual("", set); got == "" {
		t.Error("with CLAUDE_CONFIG_DIR: no reason")
	}
}

func TestFile(t *testing.T) {
	if got := File(); !reflect.DeepEqual(got, []string{".claude", "settings.json"}) {
		t.Errorf("File() = %v", got)
	}
}

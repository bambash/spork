package integrations

import (
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/integrations/claudecode"
)

func TestEveryToolCitesItsDocs(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range Registry() {
		if tool.ID == "" || tool.Title == "" {
			t.Errorf("tool %+v has no ID or title", tool)
		}
		if seen[tool.ID] {
			t.Errorf("two tools have the ID %q", tool.ID)
		}
		seen[tool.ID] = true
		if !strings.HasPrefix(tool.DocsURL, "https://") {
			t.Errorf("%s: docs URL %q is not https", tool.ID, tool.DocsURL)
		}
		if _, err := time.Parse("2006-01-02", tool.Checked); err != nil {
			t.Errorf("%s: checked date %q: %v", tool.ID, tool.Checked, err)
		}
		if len(tool.File) == 0 || tool.Edits == nil || tool.TestTarget == nil {
			t.Errorf("%s: a file, edits and a test target are needed", tool.ID)
		}
	}
}

func TestClaudeCodeSampleFile(t *testing.T) {
	tool := claudeCode()
	set := Settings{Origin: "http://127.0.0.1:7775", Key: "example-value-not-a-key-k1", Model: "example-model-7b", ContextLength: 32768}
	got, err := applyEdits(FormatJSON, []byte(sampleSettings), tool.Edits(set))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != sampleApplied {
		t.Fatalf("got:\n%s\nwant:\n%s", got, sampleApplied)
	}
	target, err := tool.TestTarget(got)
	if err != nil {
		t.Fatal(err)
	}
	if target.Origin != set.Origin || target.Key != set.Key || target.Model != set.Model {
		t.Errorf("target = %+v, want the values that were written", target)
	}
}

func TestClaudeCodeWithoutContextLengthHasNoContextLine(t *testing.T) {
	tool := claudeCode()
	got, err := applyEdits(FormatJSON, []byte(sampleSettings), tool.Edits(Settings{
		Origin: "http://127.0.0.1:7775", Key: "example-value-not-a-key-k1", Model: "example-model-7b",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "CLAUDE_CODE_MAX_CONTEXT_TOKENS") {
		t.Errorf("the file holds a context line without a context length:\n%s", got)
	}
}

func TestSnippetHasThePlaceholderKey(t *testing.T) {
	e := newTestEnv(t)
	for _, tool := range e.svc.tools {
		if !tool.KeyInFile {
			continue
		}
		snip := e.svc.snippet(tool, Settings{Origin: "http://127.0.0.1:7775", Model: "example-model-7b"})
		if !strings.Contains(snip, SnippetKey) {
			t.Errorf("%s: the snippet lacks the placeholder key:\n%s", tool.ID, snip)
		}
	}
	if claudecode.ID != "claude-code" {
		t.Errorf("the Claude Code ID changed to %q", claudecode.ID)
	}
}

const codexSample = `# my settings
model = "example-remote-model" # mine
approval_policy = "on-request"

[model_providers.example]
name = "Example"
base_url = "https://llm.example.invalid/v1"
`

const codexApplied = `# my settings
model = "example-model-7b" # mine
approval_policy = "on-request"
model_provider = "spork"
model_context_window = 32768

[model_providers.example]
name = "Example"
base_url = "https://llm.example.invalid/v1"

[model_providers.spork]
name = "Spork"
base_url = "http://127.0.0.1:7775/v1"
env_key = "SPORK_API_KEY"
wire_api = "responses"
`

func TestCodexSampleFile(t *testing.T) {
	tool := codexTool()
	set := Settings{Origin: "http://127.0.0.1:7775", Key: "example-value-not-a-key-k2", Model: "example-model-7b", ContextLength: 32768}
	got, err := applyEdits(FormatTOML, []byte(codexSample), tool.Edits(set))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != codexApplied {
		t.Fatalf("got:\n%s\nwant:\n%s", got, codexApplied)
	}
	target, err := tool.TestTarget(got)
	if err != nil {
		t.Fatal(err)
	}
	if target.Origin != set.Origin || target.Model != set.Model {
		t.Errorf("target = %+v, want origin %q and model %q", target, set.Origin, set.Model)
	}
}

const openCodeSample = `{
  // my settings
  "$schema": "https://opencode.ai/config.json",
  "theme": "dark"
}
`

func TestOpenCodeSampleFile(t *testing.T) {
	tool := openCode()
	set := Settings{Origin: "http://127.0.0.1:7775", Key: "example-value-not-a-key-k3", Model: "example-model-7b", ContextLength: 32768}
	got, err := applyEdits(FormatJSONC, []byte(openCodeSample), tool.Edits(set))
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	for _, want := range []string{
		"// my settings",
		`"$schema": "https://opencode.ai/config.json"`,
		`"theme": "dark"`,
		`"model": "spork/example-model-7b"`,
		`"baseURL": "http://127.0.0.1:7775/v1"`,
		`"apiKey": "{env:SPORK_API_KEY}"`,
		`"limit"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the file lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, `"$schema"`) > strings.Index(text, `"theme"`) {
		t.Errorf("the order of the members changed:\n%s", text)
	}
	target, err := tool.TestTarget(got)
	if err != nil {
		t.Fatal(err)
	}
	if target.Origin != set.Origin || target.Model != set.Model {
		t.Errorf("target = %+v, want origin %q and model %q", target, set.Origin, set.Model)
	}
}

func TestKeyStaysOutOfFilesOfEnvTools(t *testing.T) {
	const secret = "spork_secretexample"
	for _, tool := range []Tool{codexTool(), openCode()} {
		if tool.KeyInFile {
			t.Errorf("%s: the key must not be written into the file", tool.ID)
		}
		if tool.KeyVar == "" || tool.LaunchEnv == nil || !tool.LaunchNeedsFile {
			t.Errorf("%s: it needs a key variable, a launch and a file for the launch", tool.ID)
		}
		doc := []byte(codexSample)
		if tool.ID == "opencode" {
			doc = []byte(openCodeSample)
		}
		got, err := applyEdits(tool.Format, doc, tool.Edits(Settings{Origin: "http://127.0.0.1:7775", Key: secret, Model: "example-model-7b"}))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(got), secret) {
			t.Errorf("%s: the file holds the key:\n%s", tool.ID, got)
		}
	}
}

func TestEnvToolsLaunchSetsOnlyTheirKeyVariable(t *testing.T) {
	set := Settings{Origin: "http://127.0.0.1:7775", Key: "example-value-not-a-key-k4", Model: "example-model-7b"}
	got := codexTool().LaunchEnv(set)
	if len(got) != 1 || got[0] != [2]string{"SPORK_API_KEY", set.Key} {
		t.Errorf("codex launch env = %v", got)
	}
	got = openCode().LaunchEnv(set)
	if len(got) != 1 || got[0] != [2]string{"SPORK_API_KEY", set.Key} {
		t.Errorf("opencode launch env = %v", got)
	}
}

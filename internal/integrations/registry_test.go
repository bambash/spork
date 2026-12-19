package integrations

import (
	"strings"
	"testing"
	"time"

	"spork/internal/integrations/claudecode"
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

package integrations

import (
	"strings"

	"spork/internal/integrations/claudecode"
)

// Registry returns every integration, in the order of the page. Add a new
// tool here; its facts live in its own package.
func Registry() []Tool {
	return []Tool{claudeCode()}
}

func claudeCode() Tool {
	return Tool{
		ID: claudecode.ID, Title: claudecode.Title, DocsURL: claudecode.DocsURL, Checked: claudecode.Checked,
		Program: claudecode.Program, Dir: claudecode.Dir(), File: claudecode.File(), Format: FormatJSON,
		Manual:    claudecode.Manual,
		KeyInFile: true,
		Note:      "Every Claude Code session on this machine then uses the model on Spork, until you undo the change.",
		Edits: func(s Settings) []Edit {
			var out []Edit
			for _, kv := range claudecode.Env(claudecode.Values{Origin: s.Origin, Key: s.Key, Model: s.Model, ContextLength: s.ContextLength}) {
				out = append(out, Edit{Path: []string{"env", kv[0]}, Value: JSONString(kv[1])})
			}
			return out
		},
		TestAPI: APIAnthropicMessages,
		TestTarget: func(doc []byte) (Target, error) {
			origin, _ := getJSON(doc, []string{"env", "ANTHROPIC_BASE_URL"})
			key, _ := getJSON(doc, []string{"env", "ANTHROPIC_AUTH_TOKEN"})
			model, _ := getJSON(doc, []string{"env", "ANTHROPIC_MODEL"})
			return Target{Origin: strings.TrimSuffix(origin, "/"), Key: key, Model: model}, nil
		},
	}
}

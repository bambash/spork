package integrations

import (
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/integrations/claudecode"
	"github.com/bambash/spork/internal/integrations/codex"
	"github.com/bambash/spork/internal/integrations/opencode"
)

// Registry returns every integration, in the order of the page. Add a new
// tool here; its facts live in its own package.
func Registry() []Tool {
	return []Tool{claudeCode(), codexTool(), openCode()}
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
		LaunchEnv: func(s Settings) [][2]string {
			return claudecode.Env(claudecode.Values{Origin: s.Origin, Key: s.Key, Model: s.Model, ContextLength: s.ContextLength})
		},
	}
}

func codexTool() Tool {
	return Tool{
		ID: codex.ID, Title: codex.Title, DocsURL: codex.DocsURL, Checked: codex.Checked,
		Program: codex.Program, Dir: codex.Dir(), File: codex.File(), Format: FormatTOML,
		Manual: codex.Manual, KeyVar: codex.KeyVar,
		Note: "Every Codex session then uses the model on Spork, until you undo the change. Codex reads the API key from the variable SPORK_API_KEY; spork launch codex sets it.",
		Edits: func(s Settings) []Edit {
			var out []Edit
			for _, kv := range codex.Top(s.Model, s.ContextLength) {
				out = append(out, Edit{Path: []string{kv.Key}, Value: tomlValue(kv)})
			}
			for _, kv := range codex.ProviderEntry(s.Origin + "/v1") {
				out = append(out, Edit{Table: codex.ProviderTable, Path: []string{kv.Key}, Value: tomlValue(kv)})
			}
			return out
		},
		TestAPI: APIOpenAIResponses,
		TestTarget: func(doc []byte) (Target, error) {
			base, _ := getTOML(doc, codex.ProviderTable, "base_url")
			model, _ := getTOML(doc, "", codex.ModelKey)
			return Target{Origin: strings.TrimSuffix(base, "/v1"), Model: model}, nil
		},
		LaunchEnv:       func(s Settings) [][2]string { return [][2]string{{codex.KeyVar, s.Key}} },
		LaunchNeedsFile: true,
	}
}

func tomlValue(s codex.Setting) string {
	if s.Number {
		return s.Value
	}
	return TOMLString(s.Value)
}

func openCode() Tool {
	return Tool{
		ID: opencode.ID, Title: opencode.Title, DocsURL: opencode.DocsURL, Checked: opencode.Checked,
		Program: opencode.Program, Dir: opencode.Dir(), File: opencode.File(), Format: FormatJSONC,
		Manual: opencode.Manual, KeyVar: opencode.KeyVar,
		Note: "OpenCode then uses the model on Spork by default, until you undo the change. OpenCode reads the API key from the variable SPORK_API_KEY; spork launch opencode sets it.",
		Edits: func(s Settings) []Edit {
			p := []string{opencode.KeyProviders, opencode.Provider}
			m := append(append([]string{}, p...), opencode.KeyModels, s.Model)
			out := []Edit{
				{Path: []string{opencode.KeyModel}, Value: JSONString(opencode.ModelRef(s.Model))},
				{Path: append(append([]string{}, p...), opencode.KeyName), Value: JSONString("Spork")},
				{Path: append(append([]string{}, p...), opencode.KeyEnv), Value: "[" + JSONString(opencode.KeyVar) + "]"},
				{Path: append(append([]string{}, p...), opencode.KeyPackage), Value: JSONString(opencode.Package)},
				{Path: append(append([]string{}, p...), opencode.KeySettings, opencode.KeyBaseURL), Value: JSONString(s.Origin + "/v1")},
				{Path: append(append([]string{}, p...), opencode.KeySettings, opencode.KeyAPIKey), Value: JSONString("{env:" + opencode.KeyVar + "}")},
				{Path: append(append([]string{}, m...), opencode.KeyName), Value: JSONString(s.Model)},
			}
			if s.ContextLength > 0 {
				out = append(out, Edit{Path: append(append([]string{}, m...), opencode.KeyLimit, opencode.KeyContext), Value: strconv.Itoa(s.ContextLength)})
			}
			return out
		},
		TestAPI: APIOpenAIChat,
		TestTarget: func(doc []byte) (Target, error) {
			base, _ := getJSON(doc, []string{opencode.KeyProviders, opencode.Provider, opencode.KeySettings, opencode.KeyBaseURL})
			ref, _ := getJSON(doc, []string{opencode.KeyModel})
			return Target{Origin: strings.TrimSuffix(base, "/v1"), Model: strings.TrimPrefix(ref, opencode.Provider+"/")}, nil
		},
		LaunchEnv:       func(s Settings) [][2]string { return [][2]string{{opencode.KeyVar, s.Key}} },
		LaunchNeedsFile: true,
	}
}

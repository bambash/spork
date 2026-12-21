package integrations

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/integrations/claudecode"
	"github.com/bambash/spork/internal/integrations/codex"
	"github.com/bambash/spork/internal/integrations/hermes"
	"github.com/bambash/spork/internal/integrations/openclaw"
	"github.com/bambash/spork/internal/integrations/opencode"
	"github.com/bambash/spork/internal/integrations/pi"
)

// Registry returns every integration, in the order of the page. Add a new
// tool here; its facts live in its own package.
func Registry() []Tool {
	return []Tool{claudeCode(), codexTool(), openCode(), piTool(), openClaw(), hermesTool()}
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

// modelList returns the models array of Pi and OpenClaw: one model, with
// its context length when it is known.
func modelList(model string, contextLength int) string {
	m := `[{"id": ` + JSONString(model) + `, "name": ` + JSONString(model)
	if contextLength > 0 {
		m += `, "contextWindow": ` + strconv.Itoa(contextLength)
	}
	return m + "}]"
}

func piTool() Tool {
	p := []string{"providers", pi.Provider}
	at := func(key string) []string { return append(append([]string{}, p...), key) }
	return Tool{
		ID: pi.ID, Title: pi.Title, DocsURL: pi.DocsURL, Checked: pi.Checked,
		Program: pi.Program, Dir: pi.Dir(), File: pi.File(), Format: FormatJSON,
		Manual: pi.Manual, KeyVar: pi.KeyVar,
		Note: "Pi then lists the model under the provider spork. Start it with spork launch pi, or choose the model with /model in Pi. Pi reads the API key from the variable SPORK_API_KEY; spork launch pi sets it.",
		Edits: func(s Settings) []Edit {
			return []Edit{
				{Path: at("baseUrl"), Value: JSONString(s.Origin + "/v1")},
				{Path: at("api"), Value: JSONString(pi.API)},
				{Path: at("apiKey"), Value: JSONString(pi.KeyRef)},
				{Path: at("models"), Value: modelList(s.Model, s.ContextLength)},
			}
		},
		TestAPI: APIOpenAIChat,
		TestTarget: func(doc []byte) (Target, error) {
			if len(bytes.TrimSpace(doc)) == 0 {
				return Target{}, nil
			}
			var f struct {
				Providers map[string]struct {
					BaseURL string `json:"baseUrl"`
					Models  []struct {
						ID string `json:"id"`
					} `json:"models"`
				} `json:"providers"`
			}
			if err := json.Unmarshal(doc, &f); err != nil {
				return Target{}, fmt.Errorf("read models.json: %w", err)
			}
			entry := f.Providers[pi.Provider]
			model := ""
			if len(entry.Models) > 0 {
				model = entry.Models[0].ID
			}
			return Target{Origin: strings.TrimSuffix(entry.BaseURL, "/v1"), Model: model}, nil
		},
		LaunchEnv:       func(s Settings) [][2]string { return [][2]string{{pi.KeyVar, s.Key}} },
		LaunchNeedsFile: true,
		LaunchArgs:      func(s Settings) []string { return pi.Args(s.Model) },
	}
}

func openClaw() Tool {
	p := []string{"models", "providers", openclaw.Provider}
	at := func(key string) []string { return append(append([]string{}, p...), key) }
	primary := []string{"agents", "defaults", "model", "primary"}
	return Tool{
		ID: openclaw.ID, Title: openclaw.Title, DocsURL: openclaw.DocsURL, Checked: openclaw.Checked,
		Program: openclaw.Program, Dir: openclaw.Dir(), File: openclaw.File(), Format: FormatJSONC,
		Manual: openclaw.Manual, KeyVar: openclaw.KeyVar,
		Note: "OpenClaw then uses the model on Spork by default, its Gateway service too, until you undo the change. OpenClaw reads the API key from the variable SPORK_API_KEY; spork launch openclaw sets it, and the Gateway service needs it in its own environment.",
		Edits: func(s Settings) []Edit {
			return []Edit{
				{Path: primary, Value: JSONString(openclaw.ModelRef(s.Model))},
				{Path: at("baseUrl"), Value: JSONString(s.Origin + "/v1")},
				{Path: at("api"), Value: JSONString(openclaw.API)},
				{Path: at("apiKey"), Value: JSONString(openclaw.KeyRef)},
				{Path: at("models"), Value: modelList(s.Model, s.ContextLength)},
			}
		},
		TestAPI: APIOpenAIChat,
		TestTarget: func(doc []byte) (Target, error) {
			base, _ := getJSON(doc, at("baseUrl"))
			ref, _ := getJSON(doc, primary)
			return Target{Origin: strings.TrimSuffix(base, "/v1"), Model: strings.TrimPrefix(ref, openclaw.Provider+"/")}, nil
		},
		LaunchEnv:       func(s Settings) [][2]string { return [][2]string{{openclaw.KeyVar, s.Key}} },
		LaunchNeedsFile: true,
		LaunchArgs:      func(Settings) []string { return []string{openclaw.Command} },
	}
}

// hermesTool sets the model block of config.yaml. Hermes Agent reads the
// provider and the model from the file, so the launch passes no arguments.
func hermesTool() Tool {
	at := func(key string) []string { return []string{hermes.Block, key} }
	return Tool{
		ID: hermes.ID, Title: hermes.Title, DocsURL: hermes.DocsURL, Checked: hermes.Checked,
		Program: hermes.Program, Dir: hermes.Dir(), File: hermes.File(), Format: FormatYAML,
		Manual: hermes.Manual, KeyVar: hermes.KeyVar,
		Note: "Spork sets the model block of config.yaml to the model on Spork, until you undo the change. Spork writes key_env with the value SPORK_API_KEY, and spork launch hermes sets that variable for the run.",
		Edits: func(s Settings) []Edit {
			out := []Edit{
				{Path: at(hermes.KeyProvider), Value: JSONString(hermes.Provider)},
				{Path: at(hermes.KeyBaseURL), Value: JSONString(s.Origin + "/v1")},
				{Path: at(hermes.KeyModel), Value: JSONString(s.Model)},
				{Path: at(hermes.KeyKeyEnv), Value: JSONString(hermes.KeyVar)},
			}
			if s.ContextLength > 0 {
				out = append(out, Edit{Path: at(hermes.KeyContext), Value: strconv.Itoa(s.ContextLength)})
			}
			return out
		},
		TestAPI: APIOpenAIChat,
		TestTarget: func(doc []byte) (Target, error) {
			base, _ := getYAML(doc, at(hermes.KeyBaseURL))
			model, _ := getYAML(doc, at(hermes.KeyModel))
			return Target{Origin: strings.TrimSuffix(base, "/v1"), Model: model}, nil
		},
		LaunchEnv:       func(s Settings) [][2]string { return [][2]string{{hermes.KeyVar, s.Key}} },
		LaunchNeedsFile: true,
	}
}

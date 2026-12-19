// Package codex holds the facts of the Codex integration: its user config
// file and the model provider entry that points it at the OpenAI Responses
// API of the gateway. It imports nothing from Spork.
//
// Checked on 2026-12-19 against
// https://learn.chatgpt.com/docs/config-file/config-reference: the user
// config is ~/.codex/config.toml; model, model_provider,
// model_context_window; model_providers.<id> with name, base_url, env_key
// and wire_api, whose only value is "responses". To check: the meaning of
// CODEX_HOME, which the page uses but does not define; whether Codex starts
// without the variable of env_key.
package codex

import "strconv"

// The facts of the tool.
const (
	ID       = "codex"
	Title    = "Codex"
	Program  = "codex"
	DocsURL  = "https://learn.chatgpt.com/docs/config-file/config-reference"
	Checked  = "2026-12-19"
	HomeVar  = "CODEX_HOME"
	KeyVar   = "SPORK_API_KEY"
	Provider = "spork"
	// ProviderTable is the TOML table of the provider entry.
	ProviderTable = "model_providers." + Provider
	// ModelKey is the top-level key of the model name.
	ModelKey = "model"
)

// Dir is the folder of Codex under the home folder.
func Dir() []string { return []string{".codex"} }

// File is the user config file under the home folder.
func File() []string { return []string{".codex", "config.toml"} }

// Setting is one key of the config file. Number marks a value that is
// written as a number.
type Setting struct {
	Key    string
	Value  string
	Number bool
}

// Top returns the keys of the top level.
func Top(model string, contextLength int) []Setting {
	out := []Setting{{Key: ModelKey, Value: model}, {Key: "model_provider", Value: Provider}}
	if contextLength > 0 {
		out = append(out, Setting{Key: "model_context_window", Value: strconv.Itoa(contextLength), Number: true})
	}
	return out
}

// ProviderEntry returns the keys of the provider table. baseURL ends with
// /v1.
func ProviderEntry(baseURL string) []Setting {
	return []Setting{
		{Key: "name", Value: "Spork"},
		{Key: "base_url", Value: baseURL},
		{Key: "env_key", Value: KeyVar},
		{Key: "wire_api", Value: "responses"},
	}
}

// Manual returns why Spork leaves the config to the user, or "".
func Manual(_ string, getenv func(string) string) string {
	if getenv(HomeVar) != "" {
		return "Codex reads its config from the folder that CODEX_HOME names, so Spork does not change the default file. Copy the settings below into config.toml in that folder."
	}
	return ""
}

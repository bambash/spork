// Package opencode holds the facts of the OpenCode integration: its global
// config file and the provider entry that points it at the OpenAI API of
// the gateway. It imports nothing from Spork.
//
// Checked on 2026-12-19 against https://opencode.ai/docs/config/ (the
// global config is ~/.config/opencode/opencode.json or .jsonc; JSON and
// JSONC; model is provider/model; {env:NAME}) and
// https://opencode.ai/docs/providers/ (providers.<id> with name, env,
// package "@opencode/ai/providers/openai-compatible", settings.baseURL,
// settings.apiKey, models.<id>.limit.context). To check: the location of
// the global file on Windows; whether limit.output is required.
package opencode

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// The facts of the tool.
const (
	ID       = "opencode"
	Title    = "OpenCode"
	Program  = "opencode"
	DocsURL  = "https://opencode.ai/docs/providers/"
	Checked  = "2026-12-19"
	KeyVar   = "SPORK_API_KEY"
	Provider = "spork"
	Package  = "@opencode/ai/providers/openai-compatible"
)

// The names of the settings in the config file. Each is taken from the docs
// checked on 2026-12-19. Assumption: the current docs use these names, with
// providers in the plural and settings.baseURL and settings.apiKey. An older
// OpenCode used provider, npm and options. If a name changes, change it here
// and nowhere else.
const (
	// KeyModel is the top-level model, as provider/model.
	KeyModel = "model"
	// KeyProviders holds the provider entries.
	KeyProviders = "providers"
	// KeyModels holds the model entries of a provider.
	KeyModels = "models"
	// KeyName is the display name of a provider or a model.
	KeyName = "name"
	// KeyEnv lists the variables that a provider reads.
	KeyEnv = "env"
	// KeyPackage names the SDK package of a provider. Assumption: the
	// openai-compatible package is the one that takes a base URL.
	KeyPackage = "package"
	// KeySettings holds the connection settings of a provider.
	KeySettings = "settings"
	// KeyBaseURL is the gateway address, with /v1. Assumption: the key is
	// under settings.
	KeyBaseURL = "baseURL"
	// KeyAPIKey is the key of a provider. The value is {env:NAME}, so the
	// file holds no key. Assumption: the key is under settings.
	KeyAPIKey = "apiKey"
	// KeyLimit holds the limits of a model.
	KeyLimit = "limit"
	// KeyContext is the context length of a model. Assumption: limit.output
	// is not required when this is set; Spork does not write it.
	KeyContext = "context"
)

// Dir is the config folder under the home folder.
func Dir() []string { return []string{".config", "opencode"} }

// File is the global config file under the home folder.
func File() []string { return []string{".config", "opencode", "opencode.json"} }

// Manual returns why Spork leaves the config to the user, or "": OpenCode
// also reads opencode.jsonc in the same folder, and Spork changes one file.
func Manual(home string, _ func(string) string) string {
	_, err := os.Lstat(filepath.Join(append([]string{home}, append(Dir(), "opencode.jsonc")...)...))
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	return "OpenCode reads opencode.jsonc in its config folder, so Spork does not add a second file. Copy the settings below into opencode.jsonc."
}

// ModelRef returns the model as OpenCode names it: provider/model.
func ModelRef(model string) string { return Provider + "/" + model }

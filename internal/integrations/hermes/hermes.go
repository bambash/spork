// Package hermes holds the facts of the Hermes Agent integration: its
// config.yaml file and the keys of its model block that point it at the
// OpenAI chat completions API of the gateway. It imports nothing from
// Spork.
//
// Checked on 2026-12-20 against Hermes Agent 1.0.6:
// https://hermesagent.com/docs/integrations/providers (config.yaml is the
// one source of the model and the endpoint; provider "custom" with
// base_url), cli-config.yaml.example (model.default, model.provider,
// model.base_url, model.context_length), hermes_constants.py (the home is
// HERMES_HOME, else %LOCALAPPDATA%\hermes on Windows, else ~/.hermes, with
// HERMES_DATA_DIR_SUFFIX added) and hermes_cli/runtime_provider_custom.py
// (model.key_env names the variable of the key for provider custom). The
// model.key_env fact is not verified by an official page; the hand check
// of the maintainer confirms it.
package hermes

import (
	"path/filepath"
	"runtime"
	"strings"
)

// The facts of the tool.
const (
	ID        = "hermes"
	Title     = "Hermes Agent"
	Program   = "hermes"
	DocsURL   = "https://hermesagent.com/docs/integrations/providers"
	Checked   = "2026-12-20"
	HomeVar   = "HERMES_HOME"
	SuffixVar = "HERMES_DATA_DIR_SUFFIX"
	KeyVar    = "SPORK_API_KEY"
	// Block is the top-level key that the setup changes.
	Block = "model"
	// Provider is the provider for an OpenAI-compatible endpoint.
	Provider = "custom"
)

// The keys inside Block.
const (
	KeyProvider = "provider"
	KeyBaseURL  = "base_url"
	KeyModel    = "default"
	KeyKeyEnv   = "key_env"
	KeyContext  = "context_length"
)

// DirFor is the Hermes home under the home folder on the system goos.
func DirFor(goos string) []string {
	if goos == "windows" {
		return []string{"AppData", "Local", "hermes"}
	}
	return []string{".hermes"}
}

// FileFor is config.yaml under the home folder on the system goos.
func FileFor(goos string) []string { return append(DirFor(goos), "config.yaml") }

// Dir is the Hermes home on this system.
func Dir() []string { return DirFor(runtime.GOOS) }

// File is config.yaml on this system.
func File() []string { return FileFor(runtime.GOOS) }

// ManualFor returns why Spork leaves the file to the user on the system
// goos, or "".
func ManualFor(goos, home string, getenv func(string) string) string {
	if getenv(HomeVar) != "" {
		return "Hermes Agent reads its settings from the folder that HERMES_HOME names, so Spork does not change the default file. Copy the settings below into config.yaml in that folder."
	}
	if getenv(SuffixVar) != "" {
		return "Hermes Agent reads its settings from a folder that HERMES_DATA_DIR_SUFFIX changes, so Spork does not change the default file. Copy the settings below into config.yaml in that folder."
	}
	if goos == "windows" {
		if l := getenv("LOCALAPPDATA"); l != "" && !strings.EqualFold(filepath.Clean(l), filepath.Join(home, "AppData", "Local")) {
			return "Hermes Agent reads its settings from the folder that LOCALAPPDATA names, so Spork does not change the default file. Copy the settings below into hermes\\config.yaml in that folder."
		}
	}
	return ""
}

// Manual returns why Spork leaves the file to the user on this system, or
// "".
func Manual(home string, getenv func(string) string) string {
	return ManualFor(runtime.GOOS, home, getenv)
}

// Package claudecode holds the facts of the Claude Code integration: its
// user settings file, and the variables of the env block of that file that
// point it at the Anthropic API of the gateway. It imports nothing from
// Spork.
//
// Checked on 2026-12-19 against https://code.claude.com/docs/en/settings
// (the user settings file is ~/.claude/settings.json, which is
// %USERPROFILE%\.claude\settings.json on Windows; CLAUDE_CONFIG_DIR moves
// it; the file is strict JSON) and https://code.claude.com/docs/en/env-vars
// (the env block; ANTHROPIC_BASE_URL, ANTHROPIC_AUTH_TOKEN, ANTHROPIC_MODEL,
// the ANTHROPIC_DEFAULT_*_MODEL aliases, CLAUDE_CODE_MAX_CONTEXT_TOKENS).
package claudecode

import "strconv"

// The facts of the tool.
const (
	ID      = "claude-code"
	Title   = "Claude Code"
	Program = "claude"
	DocsURL = "https://code.claude.com/docs/en/env-vars"
	Checked = "2026-12-19"
	// ConfigDirVar moves the folder of the settings.
	ConfigDirVar = "CLAUDE_CONFIG_DIR"
)

// Dir is the folder of Claude Code under the home folder.
func Dir() []string { return []string{".claude"} }

// File is the user settings file under the home folder.
func File() []string { return []string{".claude", "settings.json"} }

// Values are the values that the env block gets.
type Values struct {
	// Origin is the gateway address without a path. Claude Code adds
	// /v1/messages.
	Origin string
	// Key goes in the Authorization header as a bearer token.
	Key string
	// Model is the served name of the model.
	Model string
	// ContextLength is the context length in tokens, or 0.
	ContextLength int
}

// Env returns the variables of the env block, in the order they are
// written. Every model alias names the one model, because the gateway
// serves no other name.
func Env(v Values) [][2]string {
	out := [][2]string{
		{"ANTHROPIC_BASE_URL", v.Origin},
		{"ANTHROPIC_AUTH_TOKEN", v.Key},
		{"ANTHROPIC_MODEL", v.Model},
		{"ANTHROPIC_DEFAULT_OPUS_MODEL", v.Model},
		{"ANTHROPIC_DEFAULT_SONNET_MODEL", v.Model},
		{"ANTHROPIC_DEFAULT_HAIKU_MODEL", v.Model},
	}
	if v.ContextLength > 0 {
		out = append(out, [2]string{"CLAUDE_CODE_MAX_CONTEXT_TOKENS", strconv.Itoa(v.ContextLength)})
	}
	return out
}

// Manual returns why Spork leaves the settings to the user, or "".
func Manual(_ string, getenv func(string) string) string {
	if getenv(ConfigDirVar) != "" {
		return "Claude Code reads its settings from the folder that CLAUDE_CONFIG_DIR names, so Spork does not change the default file. Copy the settings below into settings.json in that folder."
	}
	return ""
}

// Package openclaw holds the facts of the OpenClaw integration: its
// openclaw.json file, the custom provider entry that points it at the
// OpenAI chat completions API of the gateway, and the default model. It
// imports nothing from Spork.
//
// Checked on 2026-12-20 against OpenClaw 2026.12.16:
// https://docs.openclaw.ai/gateway/config-tools/custom-providers
// (models.providers.<id> with baseUrl, apiKey, api and models[] of id, name
// and contextWindow; api "openai-completions"),
// https://docs.openclaw.ai/concepts/models (agents.defaults.model.primary as
// provider/model), https://docs.openclaw.ai/help/environment (${NAME} in
// strings; OPENCLAW_CONFIG_PATH, OPENCLAW_STATE_DIR and OPENCLAW_HOME move
// the file; the home is OPENCLAW_HOME, then HOME, then USERPROFILE) and
// https://docs.openclaw.ai/web/tui (openclaw chat runs the embedded agent
// in the terminal and needs no Gateway). The file is JSON5; Spork edits it
// as JSON with comments and leaves a file in another JSON5 form to the user.
package openclaw

import (
	"path/filepath"
	"strings"
)

// The facts of the tool.
const (
	ID       = "openclaw"
	Title    = "OpenClaw"
	Program  = "openclaw"
	DocsURL  = "https://docs.openclaw.ai/gateway/config-tools/custom-providers"
	Checked  = "2026-12-20"
	KeyVar   = "SPORK_API_KEY"
	Provider = "spork"
	// API is the value of api for the OpenAI chat completions form.
	API = "openai-completions"
	// KeyRef is the value of apiKey: OpenClaw reads the variable, so the
	// file holds no key.
	KeyRef = "${" + KeyVar + "}"
	// Command is the subcommand of a launch: the local terminal mode,
	// which starts no Gateway.
	Command = "chat"
)

// moveVars returns the variables that move the file.
func moveVars() []string {
	return []string{"OPENCLAW_CONFIG_PATH", "OPENCLAW_STATE_DIR", "OPENCLAW_HOME"}
}

// Dir is the folder of OpenClaw under the home folder.
func Dir() []string { return []string{".openclaw"} }

// File is the config file under the home folder.
func File() []string { return []string{".openclaw", "openclaw.json"} }

// ModelRef returns the model as OpenClaw names it: provider/model.
func ModelRef(model string) string { return Provider + "/" + model }

// Manual returns why Spork leaves the file to the user, or "". OpenClaw
// takes HOME before the home folder of the system, so a HOME that names
// another folder moves the file too.
func Manual(home string, getenv func(string) string) string {
	for _, name := range moveVars() {
		if getenv(name) != "" {
			return "OpenClaw reads its config from the place that " + name + " names, so Spork does not change the default file. Copy the settings below into that file."
		}
	}
	if h := getenv("HOME"); h != "" && !strings.EqualFold(filepath.Clean(h), filepath.Clean(home)) {
		return "OpenClaw reads its config from the folder that HOME names, so Spork does not change the default file. Copy the settings below into .openclaw/openclaw.json in that folder."
	}
	return ""
}

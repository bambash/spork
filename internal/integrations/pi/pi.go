// Package pi holds the facts of the Pi coding agent integration: its
// models.json file and the provider entry that points it at the OpenAI
// chat completions API of the gateway. It imports nothing from Spork.
//
// Checked on 2026-12-20 against Pi 1.10.0:
// https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/docs/models.md
// (models.json in ~/.pi/agent; providers.<id> with baseUrl, api, apiKey and
// models[] of id, name and contextWindow; api "openai-completions"; apiKey
// reads a variable as $NAME) and docs/cli.md (--provider and --model; no
// flag or variable for a base URL; PI_CODING_AGENT_DIR moves the folder).
// The default model lives in settings.json, a second file, so Spork does
// not set it: spork launch pi passes the model as flags.
package pi

// The facts of the tool.
const (
	ID       = "pi"
	Title    = "Pi"
	Program  = "pi"
	DocsURL  = "https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/docs/models.md"
	Checked  = "2026-12-20"
	DirVar   = "PI_CODING_AGENT_DIR"
	KeyVar   = "SPORK_API_KEY"
	Provider = "spork"
	// API is the value of api for the OpenAI chat completions form.
	API = "openai-completions"
	// KeyRef is the value of apiKey: Pi reads the variable, so the file
	// holds no key.
	KeyRef = "$" + KeyVar
)

// Dir is the folder of Pi under the home folder.
func Dir() []string { return []string{".pi", "agent"} }

// File is the models file under the home folder.
func File() []string { return []string{".pi", "agent", "models.json"} }

// Args returns the flags that select the model of the provider.
func Args(model string) []string { return []string{"--provider", Provider, "--model", model} }

// Manual returns why Spork leaves the file to the user, or "".
func Manual(_ string, getenv func(string) string) string {
	if getenv(DirVar) != "" {
		return "Pi reads its settings from the folder that PI_CODING_AGENT_DIR names, so Spork does not change the default file. Copy the settings below into models.json in that folder."
	}
	return ""
}

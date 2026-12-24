package apitypes

import "time"

// IntegrationState says where the setup of one tool stands.
type IntegrationState string

// The states of an integration.
const (
	// IntegrationReady: Spork found the tool and can change its settings
	// file after a preview.
	IntegrationReady IntegrationState = "ready"
	// IntegrationApplied: the settings file holds what Spork wrote. Test and
	// Undo work.
	IntegrationApplied IntegrationState = "applied"
	// IntegrationChanged: Spork changed the file, and the file changed after
	// that. Undo refuses; a new preview and apply work.
	IntegrationChanged IntegrationState = "changed"
	// IntegrationNotFound: Spork did not find the tool. The snippet works.
	IntegrationNotFound IntegrationState = "not_found"
	// IntegrationManual: Spork does not change the file. Reason says why.
	// The snippet works.
	IntegrationManual IntegrationState = "manual"
)

// IntegrationList is the answer of GET /api/v1/integrations.
type IntegrationList struct {
	// Integrations are the tools, in the order of the page.
	Integrations []Integration `json:"integrations"`
	// GatewayURL is the gateway address that the integrations write, such
	// as http://127.0.0.1:7775. It is empty while the gateway does not
	// listen.
	GatewayURL string `json:"gateway_url"`
	// ReadOnly says that this daemon changes no file of another program and
	// sends no test: demo mode.
	ReadOnly bool `json:"read_only"`
}

// Integration is one tool that Spork can point at the gateway.
type Integration struct {
	// ID names the integration in the routes, such as "claude-code".
	ID string `json:"id"`
	// Title names the tool for people.
	Title string `json:"title"`
	// State is one of the IntegrationState values.
	State IntegrationState `json:"state"`
	// Reason says in one sentence why the state is not_found, manual or
	// changed. It is empty otherwise.
	Reason string `json:"reason"`
	// File is the settings file that Spork changes.
	File IntegrationFile `json:"file"`
	// DocsURL is the documentation page that the integration follows.
	DocsURL string `json:"docs_url"`
	// DocsChecked is the date on which the integration was checked against
	// that page, as YYYY-MM-DD.
	DocsChecked string `json:"docs_checked"`
	// Snippet is the text that a user copies into the file by hand. It holds
	// a placeholder in place of a key.
	Snippet string `json:"snippet"`
	// KeyInFile says that the settings file holds the API key.
	KeyInFile bool `json:"key_in_file"`
	// KeyVariable names the environment variable from which the tool reads
	// its key, or is empty when the key is in the file.
	KeyVariable string `json:"key_variable"`
	// LaunchCommand is the command that starts the tool with Spork, or empty.
	LaunchCommand string `json:"launch_command"`
	// KeyName is the name of the API key that the last apply created, or
	// empty.
	KeyName string `json:"key_name"`
	// Backup is the copy of the file from before the last apply, or empty.
	Backup string `json:"backup"`
	// AppliedAt is the time of the last apply, or null.
	AppliedAt *time.Time `json:"applied_at" tstype:"string /* RFC 3339 */ | null,required"`
}

// IntegrationFile is a settings file of a tool.
type IntegrationFile struct {
	// Path is the full path.
	Path string `json:"path"`
	// Exists says that the file is there now.
	Exists bool `json:"exists"`
	// Format is "json", "jsonc", "toml" or "yaml".
	Format string `json:"format"`
}

// IntegrationPreview is the answer of a preview. Nothing has changed yet.
type IntegrationPreview struct {
	// Integration is the integration as it is now.
	Integration Integration `json:"integration"`
	// Diff is the change as a unified diff. It holds only the settings that
	// Spork writes, so its line numbers are not those of the file. The new API
	// key shows masked, and a value that the apply replaces shows as ********.
	// It holds no other text of the file.
	Diff string `json:"diff"`
	// Notes are sentences that the user reads before the apply.
	Notes []string `json:"notes"`
	// Token confirms the apply. It works once, until ExpiresAt.
	Token string `json:"token"`
	// ExpiresAt is the end of the token.
	ExpiresAt time.Time `json:"expires_at"`
}

// IntegrationApplyRequest is the body of POST
// /api/v1/integrations/{id}/apply.
type IntegrationApplyRequest struct {
	// Token is the token of the last preview of the integration.
	Token string `json:"token"`
}

// IntegrationResult is the answer of an apply or an undo.
type IntegrationResult struct {
	// Integration is the integration after the change.
	Integration Integration `json:"integration"`
	// Notes are sentences about the change, such as a key that could not be
	// revoked.
	Notes []string `json:"notes"`
}

// IntegrationTestResult is the answer of a test. A test that ran and
// failed is an answer with OK false, not an error.
type IntegrationTestResult struct {
	// OK says that the gateway answered the request with 200.
	OK bool `json:"ok"`
	// Model is the model that the request named.
	Model string `json:"model"`
	// Status is the HTTP status of the answer, or 0 when none came.
	Status int `json:"status"`
	// Seconds is the time of the request.
	Seconds float64 `json:"seconds"`
	// Message says what happened, for people. It never holds a key.
	Message string `json:"message"`
}

// The codes of the integration routes.
const (
	// CodeIntegrationNotFound: Spork has no integration with this ID. The
	// status is 404.
	CodeIntegrationNotFound = "integration_not_found"
	// CodeIntegrationTokenInvalid: the token is missing, wrong, used or too
	// old, or the file, the gateway address or the loaded model changed
	// after the preview. The status is 400.
	CodeIntegrationTokenInvalid = "integration_token_invalid"
	// CodeIntegrationNotApplied: Spork has not set up the tool, so there is
	// nothing to undo or to test. The status is 409.
	CodeIntegrationNotApplied = "integration_not_applied"
	// CodeIntegrationFileChanged: the file changed after Spork wrote it, so
	// undo does not put the old file back. The status is 409.
	CodeIntegrationFileChanged = "integration_file_changed"
	// CodeIntegrationApplied: the tool is set up already. Undo first. The
	// status is 409.
	CodeIntegrationApplied = "integration_applied"
	// CodeIntegrationCannotApply: Spork does not change this file; the
	// message says why. The status is 409.
	CodeIntegrationCannotApply = "integration_cannot_apply"
	// CodeIntegrationNoModel: no model is loaded, so Spork has no model name
	// to write. The status is 409.
	CodeIntegrationNoModel = "integration_no_model"
	// CodeIntegrationReadOnly: this daemon changes no file of another
	// program (demo mode). The status is 409.
	CodeIntegrationReadOnly = "integration_read_only"
)

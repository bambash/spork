package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// localSessionRule is the rule of the local-only routes of the description.
// It follows requireLocal: the admin token, a session of this machine and a
// session over HTTPS may call the route.
const localSessionRule = "A session that uses plain HTTP from another machine cannot call this route. " +
	"The admin token, a session of this machine, and a session over HTTPS can."

// integrationOperations describes the routes that set up the coding tools of
// other programs to use the gateway. The change routes write a settings file
// of another program, so they are local only.
var integrationOperations = map[string]operation{
	"GET /api/v1/integrations": {
		id: "integrations", summary: "List the coding tools that Spork can set up, with their state.",
		note:    "The read changes nothing. The answer holds the gateway address that the tools write, and no key.",
		needs:   []string{integrationsFeature},
		answers: map[int]any{http.StatusOK: apitypes.IntegrationList{}},
	},
	"POST /api/v1/integrations/{id}/preview": {
		id: "integrationPreview", summary: "Preview the change to the settings file of a coding tool.",
		note: "The preview changes no file. It shows the change as a diff with the API key masked, and a token " +
			"for the apply. The token works once, until expires_at. " + localSessionRule,
		needs:     []string{integrationsFeature},
		localOnly: true,
		answers:   map[int]any{http.StatusOK: apitypes.IntegrationPreview{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeIntegrationNotFound},
			http.StatusConflict: {
				apitypes.CodeIntegrationApplied, apitypes.CodeIntegrationCannotApply, apitypes.CodeIntegrationNoModel,
			},
		},
	},
	"POST /api/v1/integrations/{id}/apply": {
		id: "integrationApply", summary: "Write the change of the last preview to the settings file of a coding tool.",
		note: "The apply copies the settings file beside itself, then writes the new file in one step. " +
			"For a tool that keeps its key in the file, the apply also creates an API key in the gateway and " +
			"writes that key into the file. The answer holds no key. The token must be the one of the last " +
			"preview, and the file and the inputs must not have changed since it. Otherwise the answer is " +
			"400 integration_token_invalid, and nothing is written. In demo mode the answer is 409 " +
			"integration_read_only, and nothing is written. " + localSessionRule,
		needs:     []string{integrationsFeature},
		localOnly: true,
		body:      apitypes.IntegrationApplyRequest{},
		answers:   map[int]any{http.StatusOK: apitypes.IntegrationResult{}},
		errors: map[int][]string{
			http.StatusBadRequest: {apitypes.CodeIntegrationTokenInvalid},
			http.StatusNotFound:   {apitypes.CodeIntegrationNotFound},
			http.StatusConflict: {
				apitypes.CodeIntegrationReadOnly, apitypes.CodeIntegrationCannotApply, apitypes.CodeIntegrationNoModel,
			},
		},
	},
	"POST /api/v1/integrations/{id}/undo": {
		id: "integrationUndo", summary: "Undo the change to the settings file of a coding tool.",
		note: "The undo puts back the copy of the file from before the apply. When the apply created the file, " +
			"the undo removes it. The undo revokes the API key that the apply created. When the file changed " +
			"after the apply, the answer is 409 integration_file_changed, and the file stays as it is. " +
			localSessionRule,
		needs:     []string{integrationsFeature},
		localOnly: true,
		answers:   map[int]any{http.StatusOK: apitypes.IntegrationResult{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeIntegrationNotFound},
			http.StatusConflict: {
				apitypes.CodeIntegrationReadOnly, apitypes.CodeIntegrationNotApplied, apitypes.CodeIntegrationFileChanged,
			},
		},
	},
	"POST /api/v1/integrations/{id}/test": {
		id: "integrationTest", summary: "Send one short request through the gateway, as the coding tool would.",
		note: "The test sends one request to the gateway with the settings in the file, and changes no file. " +
			"A tool that reads its key from the environment gets a key for that one request when the gateway " +
			"holds keys, and Spork revokes the key after the request. A request that fails is an answer with " +
			"ok set to false, not an error. The answer holds no key. " + localSessionRule,
		needs:     []string{integrationsFeature},
		localOnly: true,
		answers:   map[int]any{http.StatusOK: apitypes.IntegrationTestResult{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeIntegrationNotFound},
			http.StatusConflict: {apitypes.CodeIntegrationReadOnly, apitypes.CodeIntegrationNotApplied},
		},
	},
}

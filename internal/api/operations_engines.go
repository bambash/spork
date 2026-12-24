package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// engineOperations describes the routes of the engines: their list, their
// copies, the installs of their releases and the repository that each one
// follows.
var engineOperations = map[string]operation{
	"GET /api/v1/engines": {
		id: "engines", summary: "List the engines and their copies.",
		note: "A folder that has no record yet is probed once, and the probe writes the record. " +
			"The answer can take some seconds for that.",
		needs:   []string{enginesFeature},
		answers: map[int]any{http.StatusOK: apitypes.EnginesResponse{}},
	},
	"POST /api/v1/engines/{engine}/default": {
		id: "engineDefault", summary: "Make a copy the default copy of its engine.",
		note: "The next start of a model of the engine tries this copy first. Nothing starts or stops. " +
			"A copy that cannot run cannot be the default.",
		needs:   []string{engineCopiesFeature},
		body:    apitypes.EngineDefaultRequest{},
		answers: map[int]any{http.StatusNoContent: nil},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeEngineCopyNotFound},
			http.StatusConflict: {apitypes.CodeEngineCopyBroken},
		},
	},
	"POST /api/v1/engines/{engine}/installations/{id}/check": {
		id: "engineCheck", summary: "Check a copy of an engine again.",
		note: "The check runs within its time limit. The answer holds the new result, and the next read " +
			"of the engine list shows it.",
		needs:   []string{engineCopiesFeature},
		answers: map[int]any{http.StatusOK: apitypes.EngineInstallation{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeEngineCopyNotFound}},
	},
	"DELETE /api/v1/engines/{engine}/installations/{id}": {
		id: "engineCopyRemove", summary: "Take a copy out of Spork.",
		note: "The folder of the copy leaves the engine folders of Spork, with the record of each copy in it. " +
			"Spork deletes the folder only for a copy that Spork installed. " +
			"An instance that runs the copy refuses the removal with 409 engine_copy_in_use. " +
			"So does a folder that cannot be deleted. " +
			"The default copy that Spork installed gets 409 engine_copy_default while it can run. " +
			"A copy that cannot run can be removed, also when it is the only one. " +
			"A copy that an install still writes into gets 409 engine_install_running. " +
			"An install into another folder does not block the removal.",
		needs:     []string{engineCopiesFeature},
		localOnly: true,
		answers:   map[int]any{http.StatusNoContent: nil},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeEngineCopyNotFound},
			http.StatusConflict: {
				apitypes.CodeEngineCopyInUse, apitypes.CodeEngineCopyDefault, apitypes.CodeEngineInstallRunning,
			},
		},
	},
	"GET /api/v1/engines/{engine}/releases": {
		id: "engineReleases", summary: "List the releases of the channel of an engine.",
		note: "Without refresh, the answer comes from the cache and sends no request. With refresh set to " +
			"true, the admin token, a session of this machine, and a session over HTTPS ask the publisher. " +
			"A session that uses plain HTTP from another machine gets the cached answer. " +
			"A failed check keeps the last good list, and the answer says that the check failed.",
		needs: []string{engineInstallFeature},
		query: []Parameter{
			{Name: "refresh", Description: "Set it to true to ask the publisher for the list.", Type: "boolean"},
		},
		answers: map[int]any{http.StatusOK: apitypes.EngineReleases{}},
		errors: map[int][]string{
			http.StatusNotFound:   {apitypes.CodeEngineChannelNotFound},
			http.StatusConflict:   {apitypes.CodeEngineRepoInvalid},
			http.StatusBadGateway: {apitypes.CodeEngineFeedFailed},
		},
	},
	"GET /api/v1/engines/{engine}/installs": {
		id: "engineInstalls", summary: "List the installs of an engine since the daemon started.",
		note:    "A restart of the daemon empties the list.",
		needs:   []string{engineInstallFeature},
		answers: map[int]any{http.StatusOK: apitypes.EngineInstallList{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeEngineChannelNotFound}},
	},
	"POST /api/v1/engines/{engine}/installs": {
		id: "engineInstallStart", summary: "Start an install of an engine release.",
		note: "The job downloads the release and runs the commands of its steps, which can take minutes. " +
			"The steps set up the Python environment of the engine when it needs one, and run the doctor of the engine. " +
			"A request without repository skips the repository_changed check. " +
			"The needs_confirm field of the install facts in the releases answer says whether the install needs confirm. " +
			"The answer comes with the job in the state running, and each change arrives as an event. " +
			"Without version, the job installs the newest release that is not a pre-release. " +
			"With make_default, the new copy becomes the default as the last step of a job that ends well. " +
			"An instance that runs the older copy keeps running. " +
			"An engine that needs a confirmation gets 409 engine_install_unconfirmed until the request " +
			"sends confirm set to true. A repository that changed since the page read it gets 409 " +
			"repository_changed, and nothing is downloaded. " +
			"A version that the engine has in a folder already gets 409 engine_version_installed.",
		needs:     []string{engineInstallFeature},
		localOnly: true,
		body:      apitypes.EngineInstallRequest{},
		answers:   map[int]any{http.StatusAccepted: apitypes.EngineInstall{}},
		errors: map[int][]string{
			http.StatusBadRequest: {apitypes.CodeEngineVersionInvalid},
			http.StatusNotFound: {
				apitypes.CodeEngineChannelNotFound, apitypes.CodeEngineReleaseNotFound,
			},
			http.StatusConflict: {
				apitypes.CodeEngineVersionInstalled, apitypes.CodeEngineInstallRunning,
				apitypes.CodeEngineRepoInvalid, apitypes.CodeEngineInstallUnconfirmed,
				apitypes.CodeEngineRepositoryChanged,
			},
			http.StatusBadGateway: {apitypes.CodeEngineFeedFailed},
		},
	},
	"DELETE /api/v1/engines/{engine}/installs/{job}": {
		id: "engineInstallCancel", summary: "Cancel a running install.",
		note: "The job removes what it wrote before it ends. The answer is the job as it ended. " +
			"An install that has ended gets 409 engine_install_ended.",
		needs:     []string{engineInstallFeature},
		localOnly: true,
		answers:   map[int]any{http.StatusOK: apitypes.EngineInstall{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeEngineInstallNotFound},
			http.StatusConflict: {apitypes.CodeEngineInstallEnded},
		},
	},
	"GET /api/v1/engines/{engine}/repository": {
		id: "engineRepository", summary: "Read the repository that an engine follows.",
		note: "The answer holds the saved repository only when Spork can follow it. " +
			"A saved text that Spork cannot follow is left out of the answer.",
		needs:   []string{engineInstallFeature},
		answers: map[int]any{http.StatusOK: apitypes.EngineRepository{}},
		errors: map[int][]string{
			http.StatusNotFound:            {apitypes.CodeEngineChannelNotFound},
			http.StatusInternalServerError: {config.CodeInvalidFile, config.CodeFileUnreadable},
		},
	},
	"PUT /api/v1/engines/{engine}/repository": {
		id: "engineRepositoryPut", summary: "Save the repository that an engine follows.",
		note: "The next check uses the saved repository. Nothing starts. " +
			"A field that is left out clears the saved repository and the acceptance, so the engine " +
			"follows its default repository again. With accept set to true, the installs from this " +
			"repository go on even when Spork cannot verify them. " +
			"A text that is not a repository gets 400 with the field repo in the detail: " +
			"repo_invalid for a text that Spork cannot follow, and repo_not_https for a plain HTTP address.",
		needs:     []string{engineInstallFeature},
		localOnly: true,
		body:      apitypes.EngineRepositoryRequest{},
		answers:   map[int]any{http.StatusOK: apitypes.EngineRepository{}},
		errors: map[int][]string{
			http.StatusBadRequest: {config.CodeRepoInvalid, config.CodeRepoNotHTTPS},
			http.StatusNotFound:   {apitypes.CodeEngineChannelNotFound},
			http.StatusInternalServerError: {
				config.CodeFileBusy, config.CodeInvalidFile, config.CodeFileUnreadable, config.CodeFileUnwritable,
			},
		},
	},
}

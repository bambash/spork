package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/gateway"
)

// settingsOperations describes the routes that read and save the settings of
// the config file, and the API keys of the gateway.
//
// A read of the config file answers 500 with invalid_file or file_unreadable.
// A save answers 500 with file_unwritable too, and a save that waits too long
// for the lock answers file_busy. The control, update and chat routes answer
// that busy lock with 503 instead.
var settingsOperations = map[string]operation{
	"GET /api/v1/settings/gateway": {
		id: "gatewaySettings", summary: "Read the gateway settings.",
		note:    "The answer also says where the gateway listens now.",
		needs:   []string{gatewaySettingsFeature},
		answers: map[int]any{http.StatusOK: apitypes.GatewaySettings{}},
		errors:  map[int][]string{http.StatusInternalServerError: {config.CodeInvalidFile, config.CodeFileUnreadable}},
	},
	"PUT /api/v1/settings/gateway": {
		id: "gatewaySettingsPut", summary: "Move the gateway to another address or port.",
		note: "The answer comes after the gateway listens on the new address. " +
			"A port that another program holds answers 409 with the programs in the detail.",
		localOnly: true,
		needs:     []string{gatewaySettingsFeature},
		body:      apitypes.GatewaySettingsRequest{},
		answers:   map[int]any{http.StatusOK: apitypes.GatewaySettings{}},
		errors: map[int][]string{
			http.StatusBadRequest: {
				string(gateway.CodeHostRefused), string(gateway.CodePortInvalid), string(gateway.CodeKeyRequired),
				config.CodeInvalidHost, config.CodeLANRequiredForHost, config.CodePortOutOfRange,
				config.CodePortHTTPDefault, config.CodePortsEqual, config.CodePortRangeInvalid,
				config.CodeInvalidChoice, config.CodeRepeatedEntry,
			},
			http.StatusConflict:            {string(gateway.CodePortInUse)},
			http.StatusInternalServerError: configSave(config.CodeFileBusy),
		},
	},
	"GET /api/v1/gateway/keys": {
		id: "gatewayKeys", summary: "List the API keys of the gateway, oldest first.",
		note:    "The list never holds the value of a key.",
		needs:   []string{gatewayKeysFeature},
		answers: map[int]any{http.StatusOK: apitypes.GatewayKeyList{}},
	},
	"POST /api/v1/gateway/keys": {
		id: "gatewayKeyCreate", summary: "Make an API key for the gateway.",
		note:      "The answer is the only one that holds the value of the key. A missing scope gives inference.",
		localOnly: true,
		needs:     []string{gatewayKeysFeature},
		body:      apitypes.GatewayKeyCreateRequest{},
		answers:   map[int]any{http.StatusCreated: apitypes.GatewayKeyCreated{}},
		errors: map[int][]string{
			http.StatusBadRequest: {string(gateway.CodeKeyNameInvalid), string(gateway.CodeKeyScopeInvalid)},
		},
	},
	"DELETE /api/v1/gateway/keys/{id}": {
		id: "gatewayKeyRevoke", summary: "Revoke an API key of the gateway.",
		localOnly: true,
		needs:     []string{gatewayKeysFeature},
		answers:   map[int]any{http.StatusOK: apitypes.GatewayKey{}},
		errors: map[int][]string{
			http.StatusNotFound: {string(gateway.CodeKeyNotFound)},
			http.StatusConflict: {string(gateway.CodeKeyLastOnLAN)},
		},
	},
	"GET /api/v1/settings/models": {
		id: "modelFolders", summary: "Read the model folders.",
		needs:   []string{modelFoldersFeature},
		answers: map[int]any{http.StatusOK: apitypes.ModelFolders{}},
		errors:  map[int][]string{http.StatusInternalServerError: configRead()},
	},
	"PUT /api/v1/settings/models": {
		id: "modelFoldersPut", summary: "Save the model folders.",
		note:    "The next list of the models scans the new folders. The request holds the whole list. A field that is left out is off or empty. It does not keep the saved value.",
		needs:   []string{modelFoldersFeature},
		body:    apitypes.ModelFoldersRequest{},
		answers: map[int]any{http.StatusOK: apitypes.ModelFolders{}},
		errors: map[int][]string{
			http.StatusBadRequest: {
				config.CodePathNotAbsolute, config.CodeInvalidPath,
				apitypes.CodeFolderNotFound, apitypes.CodeFolderRepeated,
			},
			http.StatusInternalServerError: configSave(config.CodeFileBusy),
		},
	},
	"GET /api/v1/settings/engines": {
		id: "engineFolders", summary: "Read the engine folders.",
		needs:   []string{engineFoldersFeature},
		answers: map[int]any{http.StatusOK: apitypes.EngineFolders{}},
		errors:  map[int][]string{http.StatusInternalServerError: configRead()},
	},
	"PUT /api/v1/settings/engines": {
		id: "engineFoldersPut", summary: "Save the engine folders.",
		note: "Spork looks for an engine in each new folder before it saves the list. " +
			"The request holds the whole list. A field that is left out is off or empty. It does not keep the saved value.",
		localOnly: true,
		needs:     []string{engineFoldersFeature},
		body:      apitypes.EngineFoldersRequest{},
		answers:   map[int]any{http.StatusOK: apitypes.EngineFolders{}},
		errors: map[int][]string{
			http.StatusBadRequest: {
				config.CodePathNotAbsolute, config.CodeInvalidPath,
				apitypes.CodeFolderNotFound, apitypes.CodeFolderRepeated, apitypes.CodeNotAnEngine,
			},
			http.StatusInternalServerError: configSave(config.CodeFileBusy),
		},
	},
	"GET /api/v1/settings/control": {
		id: "controlSettings", summary: "Read the workbench address.",
		answers: map[int]any{http.StatusOK: apitypes.ControlSettings{}},
		errors:  map[int][]string{http.StatusInternalServerError: configRead()},
	},
	"PUT /api/v1/settings/control": {
		id: "controlSettingsPut", summary: "Save the workbench address for the next start.",
		note:      "The listener does not move now. The next start of the daemon uses the new address.",
		localOnly: true,
		body:      apitypes.ControlSettingsRequest{},
		answers:   map[int]any{http.StatusOK: apitypes.ControlSettings{}},
		errors: map[int][]string{
			http.StatusBadRequest: {
				config.CodeInvalidHost, config.CodeLANRequiredForHost, config.CodePortOutOfRange,
				config.CodePortHTTPDefault, config.CodePortHTTPSDefault, config.CodePortsEqual,
				config.CodePortRangeInvalid, config.CodeInvalidAddress, config.CodeTooManyEntries,
				config.CodeRepeatedEntry,
			},
			http.StatusInternalServerError: configSave(),
			http.StatusServiceUnavailable:  {config.CodeFileBusy},
		},
	},
	"GET /api/v1/settings/updates": {
		id: "updateSettings", summary: "Read the daily check of the engine releases.",
		needs:   []string{updateCheckFeature},
		answers: map[int]any{http.StatusOK: apitypes.UpdateSettings{}},
		errors:  map[int][]string{http.StatusInternalServerError: configRead()},
	},
	"PUT /api/v1/settings/updates": {
		id: "updateSettingsPut", summary: "Turn the daily check of the engine releases on or off.",
		note:    "The next check reads the new value. A switch that turns on runs a check at once. A field that is left out is off or empty. It does not keep the saved value.",
		needs:   []string{updateCheckFeature},
		body:    apitypes.UpdateSettingsRequest{},
		answers: map[int]any{http.StatusOK: apitypes.UpdateSettings{}},
		errors: map[int][]string{
			http.StatusInternalServerError: configSave(),
			http.StatusServiceUnavailable:  {config.CodeFileBusy},
		},
	},
	"GET /api/v1/settings/chat": {
		id: "chatSettings", summary: "Read the keeping of conversations.",
		needs:   []string{chatsFeature},
		answers: map[int]any{http.StatusOK: apitypes.ChatSettings{}},
		errors:  map[int][]string{http.StatusInternalServerError: configRead()},
	},
	"PUT /api/v1/settings/chat": {
		id: "chatSettingsPut", summary: "Turn the keeping of conversations on or off.",
		note:    "A field that is left out is off or empty. It does not keep the saved value.",
		needs:   []string{chatsFeature},
		body:    apitypes.ChatSettingsRequest{},
		answers: map[int]any{http.StatusOK: apitypes.ChatSettings{}},
		errors: map[int][]string{
			http.StatusInternalServerError: configSave(),
			http.StatusServiceUnavailable:  {config.CodeFileBusy},
		},
	},
}

// configRead returns the codes of a read of the config file. The codes
// follow the status 500, beside any more codes.
func configRead(more ...string) []string {
	return append([]string{config.CodeInvalidFile, config.CodeFileUnreadable}, more...)
}

// configSave returns the codes of a save of the config file: the codes of a
// read, the code of a write, and any more codes.
func configSave(more ...string) []string {
	return configRead(append([]string{config.CodeFileUnwritable}, more...)...)
}

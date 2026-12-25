package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// machineOperations describes the routes that report on this machine, its
// usage and the setup of the workbench.
var machineOperations = map[string]operation{
	"GET /api/v1/machine": {
		id: "machine", summary: "Read the profile of this machine.",
		note:    "A part of the profile that cannot be read has its reason in the profile.",
		needs:   []string{"machine"},
		answers: map[int]any{http.StatusOK: apitypes.MachineProfile{}},
	},
	"GET /api/v1/vitals": {
		id: "vitals", summary: "Read the last sample of the vitals.",
		note:    "The sample is null until the first sample is taken.",
		needs:   []string{vitalsFeature},
		answers: map[int]any{http.StatusOK: apitypes.VitalsResponse{}},
	},
	"GET /api/v1/vitals/history": {
		id: "vitalsHistory", summary: "Read the samples of the last ten minutes.",
		note:    "The samples are in order, the oldest first.",
		needs:   []string{vitalsFeature},
		answers: map[int]any{http.StatusOK: apitypes.VitalsHistoryResponse{}},
	},
	"GET /api/v1/usage/requests": {
		id: "usageRequests", summary: "Read the request log, newest first.",
		needs:   []string{usageFeature},
		answers: map[int]any{http.StatusOK: apitypes.UsageRequestsResponse{}},
	},
	"GET /api/v1/usage/history": {
		id: "usageHistory", summary: "Read the hourly usage totals of a span.",
		note: "The field keys holds the totals of each API key over the whole span, by the ID of the key.",
		query: []Parameter{
			{Name: apitypes.UsageFromParameter, Description: "The start of the span, in RFC 3339. Leave it out to start 30 days before the end.", Type: "string"},
			{Name: apitypes.UsageToParameter, Description: "The end of the span, in RFC 3339. Leave it out for now.", Type: "string"},
		},
		needs:   []string{usageFeature},
		answers: map[int]any{http.StatusOK: apitypes.UsageHistoryResponse{}},
		errors:  map[int][]string{http.StatusBadRequest: {apitypes.CodeInvalidRequest}},
	},
	"POST /api/v1/usage/clear": {
		id: "usageClear", summary: "Clear the request log and the usage history.",
		note:    "A usage_not_cleared answer names the files that could not be deleted, in the detail.",
		needs:   []string{usageFeature},
		answers: map[int]any{http.StatusNoContent: nil},
		errors:  map[int][]string{http.StatusServiceUnavailable: {apitypes.CodeUsageNotCleared}},
	},
	"GET /api/v1/setup": {
		id: "setup", summary: "Read the choices that the person made in setup.",
		answers: map[int]any{http.StatusOK: apitypes.SetupState{}},
	},
	"PUT /api/v1/setup": {
		id: "setupPut", summary: "Save the choices that the person made in setup.",
		note:    "The request replaces the whole state. A field that is left out is off or empty. It does not keep the saved value.",
		body:    apitypes.SetupRequest{},
		answers: map[int]any{http.StatusOK: apitypes.SetupState{}},
		errors:  map[int][]string{http.StatusBadRequest: {apitypes.CodeInvalidRequest}},
	},
}

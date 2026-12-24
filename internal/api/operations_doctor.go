package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// doctorOperations describes the routes of the doctor: its report and the
// preview, the apply and the undo of a fix. A fix changes a setting of this
// machine, so the fix routes are local only.
var doctorOperations = map[string]operation{
	"GET /api/v1/doctor": {
		id: "doctor", summary: "Read the last report of the doctor.",
		note: "Without fresh, the answer is the last report, and the checks run when there is no report yet. " +
			"With fresh set to true, the checks run again first. The checks change nothing on the machine.",
		needs: []string{doctorFeature},
		query: []Parameter{
			{Name: "fresh", Description: "Set it to true to run the checks again. Without it, the last report is read.", Type: "boolean"},
		},
		answers: map[int]any{http.StatusOK: apitypes.DoctorReport{}},
		errors:  map[int][]string{http.StatusBadRequest: {apitypes.CodeInvalidRequest}},
	},
	"POST /api/v1/doctor/fixes/{id}/preview": {
		id: "doctorFixPreview", summary: "Preview a fix of the doctor.",
		note: "The preview changes nothing on the machine. It shows the current value and the proposed one, " +
			"and a token for the apply. The token works once, until expires_at. " + localSessionRule,
		needs:     []string{doctorFeature},
		localOnly: true,
		answers:   map[int]any{http.StatusOK: apitypes.DoctorFixPreview{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeFixNotFound},
			http.StatusConflict: {apitypes.CodeFixRefused},
		},
	},
	"POST /api/v1/doctor/fixes/{id}/apply": {
		id: "doctorFixApply", summary: "Apply a fix of the doctor to this machine.",
		note: "The apply changes a setting of this machine, such as a setting of Windows. It needs the token of " +
			"the last preview of the fix, and the answer holds the value before and after the change. " +
			"Spork keeps the value from before the change, so the undo can put it back. " + localSessionRule,
		needs:     []string{doctorFeature},
		localOnly: true,
		body:      apitypes.DoctorFixApplyRequest{},
		answers:   map[int]any{http.StatusOK: apitypes.DoctorFixResult{}},
		errors: map[int][]string{
			http.StatusBadRequest: {apitypes.CodeFixTokenInvalid},
			http.StatusNotFound:   {apitypes.CodeFixNotFound},
			http.StatusConflict:   {apitypes.CodeFixRefused},
		},
	},
	"POST /api/v1/doctor/fixes/{id}/undo": {
		id: "doctorFixUndo", summary: "Undo an applied fix of the doctor.",
		note: "The undo changes a setting of this machine back to the value that Spork kept before the fix. " +
			localSessionRule,
		needs:     []string{doctorFeature},
		localOnly: true,
		answers:   map[int]any{http.StatusOK: apitypes.DoctorFixResult{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeFixNotFound},
			http.StatusConflict: {apitypes.CodeFixNotApplied, apitypes.CodeFixRefused},
		},
	},
}

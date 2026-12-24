package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// authOperations describes the routes that start a session with the login
// code or the workbench password, and the route that sets the password. The
// two sign-in routes are open: their secret is the body.
var authOperations = map[string]operation{
	"POST /api/v1/auth/session": {
		id: "session", summary: "Trade a login code for a session.",
		note:    "A login code works once, and for 60 seconds.",
		body:    apitypes.SessionRequest{},
		answers: map[int]any{http.StatusOK: apitypes.SessionResponse{}},
		errors: map[int][]string{
			http.StatusUnauthorized:       {apitypes.CodeInvalidLoginCode},
			http.StatusServiceUnavailable: {apitypes.CodeStateUnreadable},
		},
	},
	"POST /api/v1/auth/password": {
		id: "passwordSignIn", summary: "Sign in with the workbench password.",
		note: "After five wrong passwords in a minute, the route takes no password until the minute is over. " +
			"A 429 answer has the header Retry-After, which holds the seconds to wait.",
		body:    apitypes.PasswordRequest{},
		answers: map[int]any{http.StatusOK: apitypes.SessionResponse{}},
		errors: map[int][]string{
			http.StatusBadRequest:         {apitypes.CodeInvalidRequest},
			http.StatusUnauthorized:       {apitypes.CodePasswordRefused},
			http.StatusTooManyRequests:    {apitypes.CodeTooManyTries},
			http.StatusServiceUnavailable: {apitypes.CodeBusy, apitypes.CodeStateUnreadable},
		},
	},
	"PUT /api/v1/auth/password": {
		id: "passwordSet", summary: "Set the workbench password.",
		note:      "Setting the password ends every session of the network.",
		localOnly: true,
		body:      apitypes.PasswordRequest{},
		answers:   map[int]any{http.StatusNoContent: nil},
		errors: map[int][]string{
			http.StatusBadRequest:         {apitypes.CodePasswordInvalid},
			http.StatusServiceUnavailable: {apitypes.CodeBusy},
		},
	},
}

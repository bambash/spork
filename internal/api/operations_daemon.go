package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// daemonOperations describes the routes that say who Spork is, that start a
// sign-in, that end a session and that stop the daemon.
var daemonOperations = map[string]operation{
	"GET /api/v1/ping": {
		id: "ping", summary: "Say that this is Spork.",
		note: "A call that sends a challenge also gets a proof of the admin token. " +
			"A call that also sends a session gets a proof of that session.",
		query: []Parameter{
			{Name: "challenge", Description: "A challenge of 32 random bytes in base64url without padding.", Type: "string"},
			{Name: "session", Description: "The ID of a session, to prove with the challenge.", Type: "string"},
		},
		answers: map[int]any{http.StatusOK: apitypes.Ping{}},
		errors:  map[int][]string{http.StatusBadRequest: {apitypes.CodeInvalidRequest}},
	},
	"GET /api/v1/meta": {
		id: "meta", summary: "Describe the daemon: its version, its features and its addresses.",
		answers: map[int]any{http.StatusOK: apitypes.Meta{}},
	},
	"GET /api/v1/events": {
		id: "events", summary: "Read the event stream.",
		note: "The stream sends a hello event first. A reader that falls behind gets a lagged event. " +
			"Read the state again from the routes that hold it.",
		needs: []string{eventsFeature},
		query: []Parameter{
			{Name: "topics", Description: "A comma-separated list of topics. Leave it out to read every topic.", Type: "string"},
		},
		answers: map[int]any{http.StatusOK: nil},
		stream:  &Stream{},
		errors:  map[int][]string{http.StatusBadRequest: {apitypes.CodeInvalidRequest}},
	},
	"POST /api/v1/auth/nonce": {
		id: "nonce", summary: "Make a login code for the holder of the admin token.",
		note:    "A code works once, and for 60 seconds.",
		answers: map[int]any{http.StatusOK: apitypes.NonceResponse{}},
	},
	"POST /api/v1/auth/logout": {
		id: "logout", summary: "End the session of the caller.",
		note: "With the admin token and \"all\" set to true, the call ends every session.",
		body: apitypes.LogoutRequest{}, bodyOptional: true,
		answers: map[int]any{http.StatusNoContent: nil},
		errors:  map[int][]string{http.StatusBadRequest: {apitypes.CodeInvalidRequest}},
	},
	"DELETE /api/v1/auth/password": {
		id: "passwordClear", summary: "Clear the workbench password.",
		note:      "Sign-in with a password is then off, and every session of the network ends.",
		localOnly: true,
		answers:   map[int]any{http.StatusNoContent: nil},
	},
	"POST /api/v1/daemon/stop": {
		id: "daemonStop", summary: "Stop the daemon.",
		body: apitypes.DaemonStopRequest{}, bodyOptional: true,
		answers: map[int]any{http.StatusAccepted: apitypes.DaemonStopAnswer{}},
		needs:   []string{"daemon"},
		errors:  map[int][]string{http.StatusBadRequest: {apitypes.CodeInvalidRequest}},
	},
}

package apitypes

import "time"

// LoginCodeParameter is the name of the login code in the fragment of the
// login address, as in http://127.0.0.1:8765/#code=abc. A browser sends the
// fragment of an address to no server, so the code is in no request line, no
// Referer header and no log.
const LoginCodeParameter = "code"

// NonceResponse is the answer of POST /api/v1/auth/nonce: a login code that
// signs one workbench in, once.
type NonceResponse struct {
	// Nonce is the login code. It works once, and only until ExpiresAt.
	Nonce string `json:"nonce"`
	// LoginURL is the address to open in the browser. It holds the nonce in
	// its fragment, under the name LoginCodeParameter.
	LoginURL string `json:"login_url"`
	// ExpiresAt is the time at which the nonce stops working.
	ExpiresAt time.Time `json:"expires_at"`
}

// SessionRequest is the body of POST /api/v1/auth/session. The workbench
// trades the login code of its address for a session.
type SessionRequest struct {
	// Code is the login code.
	Code string `json:"code"`
}

// SessionResponse is the answer of POST /api/v1/auth/session.
type SessionResponse struct {
	// Token is the session token. The workbench turns it into two keys at
	// once and keeps no token: a credential is made from the keys for each
	// run of the daemon. The daemon shows the token this one time and keeps
	// only a digest.
	Token string `json:"token"`
	// ExpiresAt is the time at which the session ends at the latest: 90
	// days after the sign-in. The session ends earlier when nothing uses it
	// for 30 days, and when it is signed out.
	ExpiresAt time.Time `json:"expires_at"`
}

// LogoutRequest is the body of POST /api/v1/auth/logout. The body can be
// left out: the route then ends the session whose token made the call.
type LogoutRequest struct {
	// All ends every session. Only a call with the admin token may ask for
	// it.
	All bool `json:"all" openapi:"optional"`
}

// PasswordRequest is the body of POST /api/v1/auth/password, which signs a
// workbench in with the workbench password, and of PUT
// /api/v1/auth/password, which sets the password.
type PasswordRequest struct {
	// Password is the workbench password, at most 256 bytes. A new password
	// has at least 12 characters and no control character.
	Password string `json:"password"`
}

// PasswordField is the value of the detail "field" of an error about the
// password of a request.
const PasswordField = "password"

// RetryAfterDetail is the name of the detail of CodeTooManyTries: the whole
// number of seconds until the route takes a try again.
const RetryAfterDetail = "retry_after"

// The codes of the password routes and of the routes that only a workbench
// of this machine may call.
const (
	// CodePasswordRefused: the password is wrong, or no workbench password
	// is set. The answer does not say which. The status is 401.
	CodePasswordRefused = "password_refused"
	// CodeTooManyTries: the wrong passwords of the last minute are spent, for
	// every caller together. The detail retry_after and the Retry-After
	// header hold the seconds until a try is taken again. The status is 429.
	CodeTooManyTries = "too_many_tries"
	// CodePasswordInvalid: a new password breaks a rule. The message names
	// the rule. The status is 400.
	CodePasswordInvalid = "password_invalid"
	// CodeLocalSessionRequired: a session that signed in over plain HTTP from
	// another machine, or whose request comes so, asked for something that
	// needs the machine or HTTPS. The status is 403.
	CodeLocalSessionRequired = "local_session_required"
	// CodeHTTPSRequired: a request over plain HTTP from another machine. The
	// workbench on the network serves HTTPS only. A page load is sent to the
	// https address; any other request gets this code. The status is 403.
	CodeHTTPSRequired = "https_required"
)

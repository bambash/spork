package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Code is the stable, machine-readable part of an error of this package.
type Code string

// The codes of the errors that Listen returns.
const (
	// CodeHostRefused means that the gateway host is not an IP address that
	// the gateway holds: 127.0.0.1 or ::1 on loopback, or an address that
	// gateway.lan allows.
	CodeHostRefused Code = "gateway_host_refused"
	// CodePortInvalid means that the port is not a number from 0 to 65535.
	CodePortInvalid Code = "gateway_port_invalid"
	// CodePortInUse means that another program holds an address of the
	// gateway with its port.
	CodePortInUse Code = "port_in_use"
)

// The codes of the errors of the API keys, and of the LAN rule.
const (
	// CodeKeyRequired means that the gateway host is an address that other
	// machines can reach, and no API key exists. Create a key first.
	CodeKeyRequired Code = "key_required"
	// CodeKeyNameInvalid means that the name of a new key is empty, longer
	// than 64 characters, or holds a control character.
	CodeKeyNameInvalid Code = "key_name_invalid"
	// CodeKeyScopeInvalid means that the scope of a new key is not
	// inference or inference+models.
	CodeKeyScopeInvalid Code = "key_scope_invalid"
	// CodeKeyNotFound means that no key has the ID.
	CodeKeyNotFound Code = "key_not_found"
	// CodeKeyLastOnLAN means that the revoke would remove the last key while
	// the gateway host is an address that other machines can reach.
	CodeKeyLastOnLAN Code = "key_last_on_lan"
)

// Error is an error of this package with a stable code. The message is for
// people and says what to do next.
type Error struct {
	Code    Code
	Message string
	// Err is the cause, when there is one.
	Err error
}

// Error returns the message for people.
func (e *Error) Error() string { return e.Message }

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// The codes of the answers that the gateway makes itself. An answer of an
// engine passes through unchanged and has no such code.
const (
	codeNoModelRunning     = "no_model_running"
	codeModelNotFound      = "model_not_found"
	codeRecipeNotFound     = "recipe_not_found"
	codeModelAmbiguous     = "model_ambiguous"
	codeUpstreamUnreach    = "upstream_unreachable"
	codeEngineError        = "engine_error"
	codeBodyTooLarge       = "body_too_large"
	codeRequestTimeout     = "request_timeout"
	codeGatewayBusy        = "gateway_busy"
	codeInvalidRequest     = "invalid_request"
	codeForbiddenOrigin    = "forbidden_origin"
	codeForbiddenHost      = "forbidden_host"
	codeNotFound           = "not_found"
	codeMethodNotAllowed   = "method_not_allowed"
	codeUnsupportedContent = "unsupported_media_type"
	codeModelLoading       = "model_loading"
	codeModelBusy          = "model_busy"
	codeLoadFailed         = "model_load_failed"
	codeStateUnreadable    = "state_unreadable"
	codeModelNotOnDemand   = "model_not_on_demand"
	codeInvalidKey         = "invalid_api_key"
	codeKeyScope           = "key_scope"
	codeKeysUnreadable     = "keys_unreadable"
	codeHeadersTooMany     = "headers_too_many"
	codeGatewayStopping    = "gateway_stopping"
	// codeReplyAborted is for the log and the observer only. The head of
	// the reply had gone out, so the client never gets this code.
	codeReplyAborted = "reply_aborted"
)

// problem is an answer that the gateway makes itself.
type problem struct {
	status  int
	code    string
	message string
}

// anthropicPrefix is the path tree whose errors have the shape of the
// Anthropic API.
const anthropicPrefix = "/v1/messages"

func isAnthropic(path string) bool {
	return path == anthropicPrefix || strings.HasPrefix(path, anthropicPrefix+"/")
}

// failureFields are the fields of an error body that name a failed load on
// demand. They are empty, and left out, in every other answer.
type failureFields struct {
	FailureClass string `json:"failure_class,omitempty"`
	FailureCode  string `json:"failure_code,omitempty"`
	FailedAt     string `json:"failed_at,omitempty"`
}

// openAIError is the body of an error in the shape of the OpenAI API.
type openAIError struct {
	Error struct {
		Message string  `json:"message"`
		Type    string  `json:"type"`
		Param   *string `json:"param"`
		Code    string  `json:"code"`
		failureFields
	} `json:"error"`
}

// anthropicError is the body of an error in the shape of the Anthropic API.
type anthropicError struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		// Code is the code of the gateway's own answer. The Anthropic API
		// has no such field, and a client that does not know it skips it.
		Code string `json:"code,omitempty"`
		failureFields
	} `json:"error"`
}

// fieldsOf returns the fields of a failed load, or none when f is nil.
func fieldsOf(f *LoadFailure) failureFields {
	var extra failureFields
	if f != nil {
		extra.FailureClass, extra.FailureCode = f.Class, f.Code
		if !f.At.IsZero() {
			extra.FailedAt = f.At.UTC().Format(time.RFC3339)
		}
	}
	return extra
}

// problemBody returns the body of a problem in the shape of the API that the
// path belongs to, with the fields of a failed load when f is not nil. The
// message never holds a secret, a prompt or a part of the request.
func problemBody(r *http.Request, p problem, f *LoadFailure) ([]byte, error) {
	extra := fieldsOf(f)
	var body any
	if isAnthropic(r.URL.Path) {
		var e anthropicError
		e.Type = "error"
		e.Error.Type = anthropicType(p.status)
		e.Error.Message = p.message
		e.Error.Code = p.code
		e.Error.failureFields = extra
		body = e
	} else {
		var e openAIError
		e.Error.Message = p.message
		e.Error.Type = openAIType(p.status)
		e.Error.Code = p.code
		e.Error.failureFields = extra
		body = e
	}
	return json.Marshal(body)
}

// writeProblem answers with a problem in the shape of the API that the path
// belongs to.
func writeProblem(w http.ResponseWriter, r *http.Request, p problem) {
	writeProblemWith(w, r, p, nil)
}

// writeProblemWith is writeProblem with the fields of a failed load when f
// is not nil. A load that the fleet did not try gets no Retry-After: it
// fails the same way until something changes. The exception is a failure
// that states its RetryAfter.
func writeProblemWith(w http.ResponseWriter, r *http.Request, p problem, f *LoadFailure) {
	data, err := problemBody(r, p, f)
	if err != nil {
		// Both bodies are made of strings, so this does not happen.
		http.Error(w, p.message, p.status)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if p.status == http.StatusRequestEntityTooLarge || p.status == http.StatusRequestTimeout || p.code == codeGatewayBusy {
		// The rest of the body is not read, so the connection cannot serve
		// another request.
		h.Set("Connection", "close")
	}
	if retryable(p.code) && (f == nil || !f.Marked || f.RetryAfter > 0) {
		h.Set("Retry-After", retryAfterOf(f))
	}
	w.WriteHeader(p.status)
	_, _ = w.Write(append(data, '\n'))
}

// retryAfterOf returns the Retry-After value of a retry answer: the time that
// the failure states, a longer one for a load that a model conversion refuses,
// or the usual one.
func retryAfterOf(f *LoadFailure) string {
	switch {
	case f != nil && f.RetryAfter > 0:
		return retrySeconds(f.RetryAfter)
	case f != nil && f.Class == prepRunningClass:
		return prepRetryAfterSeconds
	}
	return retryAfterSeconds
}

// retrySeconds returns the time in whole seconds, rounded up, so a client that
// waits that long does not come too early.
func retrySeconds(d time.Duration) string {
	return strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10)
}

// eventPrefix returns what stands before the JSON of an error event in the
// stream of the API that the path belongs to.
func eventPrefix(path string) string {
	if isAnthropic(path) {
		return "event: error\ndata: "
	}
	return "data: "
}

// writeStreamProblem ends a stream whose head is sent with the problem: a
// data line in the OpenAI API, an event named error in the Anthropic API, and
// the events error and response.failed on the route of the Responses API
// (D1696).
func writeStreamProblem(w http.ResponseWriter, r *http.Request, p problem) {
	writeStreamProblemWith(w, r, p, nil)
}

// writeStreamProblemWith is writeStreamProblem with the fields of a failed
// load when f is not nil. The stream holds no event yet.
func writeStreamProblemWith(w http.ResponseWriter, r *http.Request, p problem, f *LoadFailure) {
	writeStreamProblemAt(w, r, p, f, 0)
}

// writeStreamProblemAt is writeStreamProblemWith for a stream that may hold
// events already. sequence is the number of the next event on the Responses
// API. The other APIs have no such number.
func writeStreamProblemAt(w http.ResponseWriter, r *http.Request, p problem, f *LoadFailure, sequence int64) {
	var end string
	if r.URL.Path == responsesRoute {
		end = responsesProblem(p, fieldsOf(f)).events(sequence)
	} else {
		data, err := problemBody(r, p, f)
		if err != nil {
			return
		}
		end = eventPrefix(r.URL.Path) + string(data) + "\n\n"
	}
	_, _ = io.WriteString(w, end)
	_ = http.NewResponseController(w).Flush()
}

// retryable reports whether a problem goes away once a load, a swap or a
// stop is over, so the client may send the request again.
func retryable(code string) bool {
	return code == codeModelLoading || code == codeModelBusy || code == codeLoadFailed || code == codeGatewayStopping ||
		code == codeGatewayBusy || code == codeStateUnreadable
}

// gatewayBusy answers a request that the budget for request bodies cannot
// take now. The request does not wait for the budget.
var gatewayBusy = problem{http.StatusServiceUnavailable, codeGatewayBusy,
	"Spork holds too many large requests at this moment. Send the request again in a moment."}

func openAIType(status int) string {
	if status >= 500 {
		return "server_error"
	}
	return "invalid_request_error"
}

func anthropicType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusServiceUnavailable:
		return "overloaded_error"
	}
	if status >= 500 {
		return "api_error"
	}
	return "invalid_request_error"
}

// recipeNotFound is the answer for a recipe name that the model has no recipe
// for. It is the same for a key of every scope: it names no recipe and no
// model beyond what the model list shows that key. Nothing loads or stops, and
// it has no Retry-After.
var recipeNotFound = problem{http.StatusNotFound, codeRecipeNotFound,
	"The model has no recipe with the name after the last colon of the model field. " +
		"GET /v1/models lists the recipes of each model. " +
		"To use the model as it is loaded, send its name without the colon and the recipe."}

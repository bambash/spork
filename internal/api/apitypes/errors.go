package apitypes

// ErrorBody is the body of every answer that reports an error.
type ErrorBody struct {
	// Error says what went wrong.
	Error ErrorInfo `json:"error"`
}

// ErrorInfo is the content of an ErrorBody.
type ErrorInfo struct {
	// Code is stable and for programs. It is one of the Code constants, or
	// a code that one service defines.
	Code string `json:"code"`
	// Message is for people. Its words can change from version to version.
	Message string `json:"message"`
	// Detail holds values that belong to the code, such as the name of a
	// field. It is an empty object when there are none.
	Detail map[string]any `json:"detail"`
}

// The codes that any route can answer. A service adds its own codes beside
// its own wire types.
const (
	// CodeInvalidRequest: a query parameter or a part of the path is not
	// valid, or the request asks for something that the route cannot do for
	// this caller. The status is 400.
	CodeInvalidRequest = "invalid_request"
	// CodeInvalidJSON: the body is not the JSON that the route takes. When
	// one field is at fault, the detail names it as "field". The status is
	// 400.
	CodeInvalidJSON = "invalid_json"
	// CodeUnauthorized: the request has no valid admin token and no valid
	// session token, or the route takes the admin token only. The status is
	// 401.
	CodeUnauthorized = "unauthorized"
	// CodeInvalidLoginCode: the login code is wrong, was used before or is
	// too old. The answer does not say which of the three. The status is
	// 401.
	CodeInvalidLoginCode = "invalid_login_code"
	// CodeForbiddenHost: the Host header is not an address of the control
	// listener. The status is 403.
	CodeForbiddenHost = "forbidden_host"
	// CodeForbiddenOrigin: the request comes from a page of another origin.
	// The status is 403.
	CodeForbiddenOrigin = "forbidden_origin"
	// CodeNotFound: the API has no such route, or the route has no such
	// thing. The status is 404.
	CodeNotFound = "not_found"
	// CodeMethodNotAllowed: the route does not take this method. The status
	// is 405.
	CodeMethodNotAllowed = "method_not_allowed"
	// CodeBodyTooLarge: the body is larger than the API reads. The status is
	// 413.
	CodeBodyTooLarge = "body_too_large"
	// CodeRequestTimeout: the body did not arrive in time. The status is 408.
	CodeRequestTimeout = "request_timeout"
	// CodeUnsupportedMediaType: the content type is not application/json.
	// The status is 415.
	CodeUnsupportedMediaType = "unsupported_media_type"
	// CodeInternalError: the daemon failed while it worked on the request.
	// The daemon log has the cause. The status is 500.
	CodeInternalError = "internal_error"
	// CodeNotAvailable: this daemon does not have the service that the route
	// needs. Meta.Features lists the services that it has. The status is
	// 503.
	CodeNotAvailable = "not_available"
	// CodeStateUnreadable: a file of the home folder exists and cannot be
	// read. Nothing was changed. Detail holds "file", the name of the file
	// in the home folder, such as state\prep.json. The status is 503.
	CodeStateUnreadable = "state_unreadable"
	// CodeUsageNotCleared: a clear of the usage history did not delete
	// every day. The request log is empty. Detail holds "files", the names
	// in the home folder of the files that stay, and every other day is
	// gone. The list is empty when the folder of the history could not be
	// listed: then no day is gone. The status is 503.
	CodeUsageNotCleared = "usage_not_cleared"
)

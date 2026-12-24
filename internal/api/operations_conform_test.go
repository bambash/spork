package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// outsideDescription holds the codes that a request outside the description
// gets, on any route: a method or a path with no route, or a body that is too
// large, too slow or of another type. The description does not list them.
var outsideDescription = map[string]bool{
	apitypes.CodeMethodNotAllowed:     true,
	apitypes.CodeNotFound:             true,
	apitypes.CodeBodyTooLarge:         true,
	apitypes.CodeUnsupportedMediaType: true,
	apitypes.CodeRequestTimeout:       true,
}

// describedProblem returns what is wrong with an answer of a route, or "" when
// the record of the route names it. op is the joined record of the route. An
// error answer must carry a code that the record names for its status. A
// success answer must be the type of its status, with no unknown field.
func describedProblem(pattern string, op Operation, status int, body []byte) string {
	if status >= http.StatusBadRequest {
		var errBody apitypes.ErrorBody
		err := json.Unmarshal(body, &errBody)
		code := errBody.Error.Code
		if err == nil && (slices.Contains(op.Errors[status], code) || outsideDescription[code]) {
			return ""
		}
		// A route that the gateway answers takes the gateway's shape too. Any
		// other body is still a problem.
		if op.GatewayErrors && isGatewayFault(body) {
			return ""
		}
		if err != nil {
			return fmt.Sprintf("%s: the error body does not decode: %v", pattern, err)
		}
		return fmt.Sprintf("%s answered %d %s, which its record does not name", pattern, status, code)
	}
	want, ok := op.Answers[status]
	switch {
	case !ok:
		return fmt.Sprintf("%s answered %d, which its record does not name", pattern, status)
	case op.Stream != nil:
		return ""
	case want == nil:
		if len(body) != 0 {
			return fmt.Sprintf("%s answered %d with a body", pattern, status)
		}
		return ""
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(reflect.New(reflect.TypeOf(want)).Interface()); err != nil {
		return fmt.Sprintf("%s: the answer is not a %T: %v", pattern, want, err)
	}
	return ""
}

// isGatewayFault reports whether the body is an error in the shape of the
// OpenAI API, as the gateway and the engines send it: an object with an error
// object that has a message. The gateway also sends param, and for a failed
// load failure_class, failure_code and failed_at. An engine can send a code
// that is a number, or no code at all, so no other field is checked.
func isGatewayFault(body []byte) bool {
	var fault struct {
		Error *struct {
			Message *string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &fault); err != nil {
		return false
	}
	return fault.Error != nil && fault.Error.Message != nil
}

// wantDescribed fails the test when an answer does not fit the record of its
// route. A route without a record is skipped. The harness calls it for each
// answer that a test gets, so the existing tests check the records too.
func wantDescribed(t *testing.T, s *Server, req *http.Request, rec *httptest.ResponseRecorder) {
	t.Helper()
	_, pattern := s.mux.Handler(req)
	method, _, _ := strings.Cut(pattern, " ")
	record, ok := records[pattern]
	if !ok || method != req.Method || rec.Code/100 == 3 {
		return
	}
	op := join(pattern, s.access[pattern], record)
	if problem := describedProblem(pattern, op, rec.Code, rec.Body.Bytes()); problem != "" {
		t.Error(problem)
	}
}

// TestGatewayErrorsTakeTheGatewayShape proves that the check takes an error in
// the shape of the gateway only on a route that the gateway answers, and that
// it still refuses a body with no error message.
func TestGatewayErrorsTakeTheGatewayShape(t *testing.T) {
	const pattern = "POST /api/v1/chat/completions"
	op := join(pattern, session, records[pattern])
	tests := []struct {
		name        string
		status      int
		body        string
		wantProblem bool
	}{
		{"a failed load of the gateway, with the fields of the gateway", http.StatusServiceUnavailable,
			`{"error":{"message":"An invented message.","type":"server_error","param":null,` +
				`"code":"model_load_failed","failure_class":"model_pinned","failure_code":"invented","failed_at":"2026-12-23T10:00:00Z"}}`, false},
		{"no model loaded, from the gateway", http.StatusServiceUnavailable,
			`{"error":{"message":"An invented message.","type":"invalid_request_error","param":null,"code":"no_model_running"}}`, false},
		{"an engine refusal with no code", http.StatusBadRequest,
			`{"error":{"message":"An invented refusal.","type":"invalid_request_error"}}`, false},
		{"an engine refusal with a number as code", http.StatusBadRequest,
			`{"error":{"message":"An invented refusal.","type":"invalid_request_error","code":401}}`, false},
		{"an empty object", http.StatusServiceUnavailable, `{}`, true},
		{"null", http.StatusServiceUnavailable, `null`, true},
		{"an error object with no message", http.StatusBadGateway, `{"error":{"type":"server_error"}}`, true},
		{"a control error that the route names", http.StatusServiceUnavailable,
			`{"error":{"code":"not_available","message":"x","detail":{}}}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := describedProblem(pattern, op, tc.status, []byte(tc.body))
			if (got != "") != tc.wantProblem {
				t.Errorf("describedProblem = %q, want a problem: %t", got, tc.wantProblem)
			}
		})
	}
}

// A route that the gateway does not answer keeps the strict check: the body of
// the gateway is a problem there.
func TestGatewayShapeIsRefusedOnARouteOfTheControlAPI(t *testing.T) {
	const pattern = "GET /api/v1/ping"
	op := join(pattern, open, records[pattern])
	body := `{"error":{"message":"An invented message.","type":"server_error","code":"x"}}`
	if describedProblem(pattern, op, http.StatusServiceUnavailable, []byte(body)) == "" {
		t.Error("the gateway shape passed on a route that the gateway does not answer")
	}
}

// TestWantDescribedFindsAWrongAnswer proves the check itself. Each case is an
// answer that the record of the ping route should accept or refuse.
func TestWantDescribedFindsAWrongAnswer(t *testing.T) {
	const pattern = "GET /api/v1/ping"
	op := join(pattern, open, records[pattern])
	tests := []struct {
		name        string
		status      int
		body        string
		wantProblem bool
	}{
		{"a declared error code", http.StatusBadRequest,
			`{"error":{"code":"invalid_request","message":"x","detail":{}}}`, false},
		{"an undeclared error code", http.StatusBadRequest,
			`{"error":{"code":"busy","message":"x","detail":{}}}`, true},
		{"an undeclared status", http.StatusTeapot,
			`{"error":{"code":"invalid_request","message":"x","detail":{}}}`, true},
		{"a declared answer", http.StatusOK, `{}`, false},
		{"an answer with an extra field", http.StatusOK, `{"no_such_field":true}`, true},
		{"an undeclared success status", http.StatusNoContent, ``, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := describedProblem(pattern, op, tc.status, []byte(tc.body))
			if (got != "") != tc.wantProblem {
				t.Errorf("describedProblem = %q, want a problem: %t", got, tc.wantProblem)
			}
		})
	}
}

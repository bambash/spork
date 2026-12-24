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
		// A route whose gateway answers in another shape, such as chat, names
		// that shape in its record. Any other body is still a problem.
		if op.OtherErrors != nil && decodesAs(body, op.OtherErrors) {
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

// decodesAs reports whether the body is the JSON of the type of want, with no
// unknown field.
func decodesAs(body []byte, want any) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	return dec.Decode(reflect.New(reflect.TypeOf(want)).Interface()) == nil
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

// TestOtherErrorsAcceptOnlyTheirShape proves that the check takes an error in
// the shape of a record's OtherErrors only on the route that declares it.
func TestOtherErrorsAcceptOnlyTheirShape(t *testing.T) {
	const pattern = "POST /api/v1/chat/completions"
	op := join(pattern, session, records[pattern])
	tests := []struct {
		name        string
		status      int
		body        string
		wantProblem bool
	}{
		{"an error of the gateway", http.StatusBadGateway,
			`{"error":{"message":"x","type":"server_error","code":null}}`, false},
		{"a control error that the route names", http.StatusServiceUnavailable,
			`{"error":{"code":"not_available","message":"x","detail":{}}}`, false},
		{"a control error that the route does not name", http.StatusBadRequest,
			`{"error":{"code":"busy","message":"x","detail":{}}}`, true},
		{"an error body with an unknown field", http.StatusBadGateway,
			`{"error":{"message":"x","type":"server_error","code":null,"extra":1}}`, true},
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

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
		if err := json.Unmarshal(body, &errBody); err != nil {
			return fmt.Sprintf("%s: the error body does not decode: %v", pattern, err)
		}
		code := errBody.Error.Code
		if !slices.Contains(op.Errors[status], code) && !outsideDescription[code] {
			return fmt.Sprintf("%s answered %d %s, which its record does not name", pattern, status, code)
		}
		return ""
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

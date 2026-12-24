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

// codeWithoutBody is the code that a route without a body gives for a body
// that is too slow, too large or of another type. The description states
// these codes once for all such routes. A route with a body lists its own.
var codeWithoutBody = map[int]string{
	http.StatusRequestTimeout:        apitypes.CodeRequestTimeout,
	http.StatusRequestEntityTooLarge: apitypes.CodeBodyTooLarge,
	http.StatusUnsupportedMediaType:  apitypes.CodeUnsupportedMediaType,
}

// describedProblem returns what is wrong with an answer of a route, or "" when
// the record of the route names it. op is the joined record of the route. An
// error answer must carry a code that the record names for its status, except
// the codes of a body on a route without one. A success answer must be the
// type of its status, with no unknown field and with each field that the type
// does not leave out when empty.
func describedProblem(pattern string, op Operation, status int, body []byte) string {
	if status >= http.StatusBadRequest {
		var errBody apitypes.ErrorBody
		err := json.Unmarshal(body, &errBody)
		code := errBody.Error.Code
		if err == nil && slices.Contains(op.Errors[status], code) {
			return ""
		}
		if err == nil && op.Body == nil && code != "" && code == codeWithoutBody[status] {
			return ""
		}
		// A route that the gateway answers takes the gateway's shape too. An
		// error of this API must still have a code of the record.
		if op.GatewayErrors && isGatewayFault(body) && !isControlFault(body) {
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
	if missing := missingFields(reflect.TypeOf(want), body); len(missing) > 0 {
		return fmt.Sprintf("%s: the answer is a %T without %s", pattern, want, strings.Join(missing, ", "))
	}
	return ""
}

// missingFields returns the fields that an answer of the struct type t must
// have and the body does not. An answer holds each field without omitempty.
// The tag openapi:"optional" is about a request, so it does not count here.
// The body null has no field, and it is not an object.
func missingFields(t reflect.Type, body []byte) []string {
	var got map[string]json.RawMessage
	if err := json.Unmarshal(body, &got); err != nil || got == nil {
		return []string{"a JSON object"}
	}
	var missing []string
	for i := range t.NumField() {
		name, opts, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		// omitzero leaves a field out too, when it is zero.
		optOut := slices.Contains(strings.Split(opts, ","), "omitempty") || slices.Contains(strings.Split(opts, ","), "omitzero")
		if name == "" || name == "-" || optOut {
			continue
		}
		if _, ok := got[name]; !ok {
			missing = append(missing, name)
		}
	}
	return missing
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

// isControlFault reports whether the body is an error in the shape of this
// API: it has a detail and no type. An error of the gateway or of an engine
// has a type, or has no detail.
func isControlFault(body []byte) bool {
	var fault struct {
		Error map[string]json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &fault); err != nil {
		return false
	}
	_, hasDetail := fault.Error["detail"]
	_, hasType := fault.Error["type"]
	return hasDetail && !hasType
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
		{"a control error that the route does not name", http.StatusServiceUnavailable,
			`{"error":{"code":"busy","message":"x","detail":{}}}`, true},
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

// TestARouteWithABodyListsItsOwnCodes proves that a route with a body does not
// take the codes of a body that is too large. It must list them itself.
func TestARouteWithABodyListsItsOwnCodes(t *testing.T) {
	op := Operation{
		Method: http.MethodPost, Path: "/api/v1/example", Body: apitypes.Ping{},
		Answers: map[int]any{http.StatusOK: apitypes.Ping{}},
	}
	body := `{"error":{"code":"body_too_large","message":"x","detail":{}}}`
	if describedProblem("POST /api/v1/example", op, http.StatusRequestEntityTooLarge, []byte(body)) == "" {
		t.Error("the code body_too_large passed on a route with a body and no record of it")
	}
}

// TestAnAnswerNeedsTheFieldsOfARequestToo proves that the fields of a type with
// the tag openapi:"optional" are still fields of an answer. The tag is about a
// request, so an empty answer is a problem.
func TestAnAnswerNeedsTheFieldsOfARequestToo(t *testing.T) {
	const pattern = "GET /api/v1/fleet/policy"
	op := join(pattern, session, records[pattern])
	if describedProblem(pattern, op, http.StatusOK, []byte(`{}`)) == "" {
		t.Error("an empty answer of the fleet policy passed")
	}
}

// TestWantDescribedFindsAWrongAnswer proves the check itself. Each case is an
// answer that the record of the ping route should accept or refuse.
func TestWantDescribedFindsAWrongAnswer(t *testing.T) {
	const pattern = "GET /api/v1/ping"
	op := join(pattern, open, records[pattern])
	// The answer of the type, so that the test holds the fields of the type.
	pingAnswer, err := json.Marshal(apitypes.Ping{})
	if err != nil {
		t.Fatal(err)
	}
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
		{"a declared answer", http.StatusOK, string(pingAnswer), false},
		{"an empty answer that lacks the fields of the type", http.StatusOK, `{}`, true},
		{"a null answer", http.StatusOK, `null`, true},
		{"an answer with an extra field", http.StatusOK, `{"no_such_field":true}`, true},
		{"an undeclared success status", http.StatusNoContent, ``, true},
		{"an unsupported media type, which a route without a body gives", http.StatusUnsupportedMediaType,
			`{"error":{"code":"unsupported_media_type","message":"x","detail":{}}}`, false},
		{"an unsupported media type with the status of a bad request", http.StatusBadRequest,
			`{"error":{"code":"unsupported_media_type","message":"x","detail":{}}}`, true},
		{"a not found that the route does not name", http.StatusNotFound,
			`{"error":{"code":"not_found","message":"x","detail":{}}}`, true},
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

// TestMissingFieldsTakesOmitzeroAsOmitempty checks that a field which the JSON
// options omitempty or omitzero can leave out is not missing from an answer.
func TestMissingFieldsTakesOmitzeroAsOmitempty(t *testing.T) {
	type answer struct {
		Plain string `json:"plain"`
		Empty int    `json:"empty,omitempty"`
		Zero  *int   `json:"zero,omitzero"`
	}
	if got := missingFields(reflect.TypeOf(answer{}), []byte(`{"plain":"a"}`)); len(got) != 0 {
		t.Errorf("missingFields = %v, want none: omitempty and omitzero fields can be left out", got)
	}
	if got := missingFields(reflect.TypeOf(answer{}), []byte(`{}`)); !slices.Equal(got, []string{"plain"}) {
		t.Errorf("missingFields = %v, want [plain]", got)
	}
}

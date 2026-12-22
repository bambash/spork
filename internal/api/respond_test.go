package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

func TestDecodeJSONReadsTheBody(t *testing.T) {
	h := newHarness(t)
	echoRoute(h)
	bodies := map[string]string{
		"an object":                   `{"name":"spatula","count":2,"tags":["a","b"],"inner":{"flag":true}}`,
		"an object with fewer fields": `{"name":"spatula"}`,
		"an empty object":             `{}`,
		"white space around":          "\n\t {\"name\":\"spatula\"} \r\n",
		"a null field":                `{"name":null,"tags":null}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			rec := h.serve(request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withJSON(body)))
			wantStatus(t, rec, http.StatusOK)
			var got echoInput
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("read the answer: %v", err)
			}
			var want echoInput
			if err := json.Unmarshal([]byte(body), &want); err != nil {
				t.Fatal(err)
			}
			if got.Name != want.Name || got.Count != want.Count || got.Inner != want.Inner || len(got.Tags) != len(want.Tags) {
				t.Errorf("the route read %+v, want %+v", got, want)
			}
		})
	}
}

func TestDecodeJSONRefusesABadBody(t *testing.T) {
	tests := []struct {
		name string
		body string
		// wantField is the field in the detail of the error, when one field
		// is at fault.
		wantField string
		// wantWords must all be in the message.
		wantWords []string
	}{
		{"an unknown field", `{"name":"spatula","colour":"red"}`, "colour", []string{`"colour"`, "does not know"}},
		{"an unknown field in an inner object", `{"inner":{"flag":true,"other":1}}`, "other", []string{`"other"`}},
		{"a field with one letter too many", `{"names":"spatula"}`, "names", []string{`"names"`}},
		{"a string for a number", `{"count":"two"}`, "count", []string{`"count"`, "a whole number", "a string"}},
		{"a number for a string", `{"name":7}`, "name", []string{`"name"`, "a string", "a number"}},
		{"an object for a list", `{"tags":{"a":1}}`, "tags", []string{`"tags"`, "a list", "an object"}},
		{"a string for true or false", `{"inner":{"flag":"yes"}}`, "inner.flag", []string{`"inner.flag"`, "true or false", "a string"}},
		{"a number with a fraction for a whole number", `{"count":1.5}`, "count", []string{`"count"`, "a whole number", "does not fit"}},
		{"a number that is too large", `{"count":123456789012345678901234567890}`, "count", []string{"does not fit"}},
		{"a list for the body", `["spatula"]`, "", []string{"must be an object", "a list"}},
		{"a string for the body", `"spatula"`, "", []string{"must be an object", "a string"}},
		{"an empty body", ``, "", []string{"empty"}},
		{"only white space", " \n ", "", []string{"empty"}},
		{"a body that ends early", `{"name":"spat`, "", []string{"not valid JSON"}},
		{"a body with a syntax error", `{name:"spatula"}`, "", []string{"not valid JSON"}},
		{"a body that is not JSON at all", `name=spatula&count=2`, "", []string{"not valid JSON"}},
		{"two values", `{"name":"a"} {"name":"b"}`, "", []string{"after its JSON value"}},
		{"text after the value", `{"name":"a"} trailing`, "", []string{"after its JSON value"}},
		{"a second value on the next line", "{\"name\":\"a\"}\n[]", "", []string{"after its JSON value"}},
	}

	h := newHarness(t)
	echoRoute(h)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withJSON(tt.body))
			if tt.body == "" {
				// An empty body has no length. The content type alone says
				// that the caller meant to send JSON.
				req.Body = http.NoBody
			}
			rec := h.serve(req)
			info := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidJSON)
			for _, word := range tt.wantWords {
				if !strings.Contains(info.Message, word) {
					t.Errorf("message = %q, want it to hold %q", info.Message, word)
				}
			}
			if tt.wantField == "" {
				if len(info.Detail) != 0 {
					t.Errorf("detail = %v, want an empty one", info.Detail)
				}
				return
			}
			if got := info.Detail["field"]; got != tt.wantField {
				t.Errorf("detail field = %v, want %q", got, tt.wantField)
			}
		})
	}
}

// A body can hold a prompt or a key. An error answer names a field and
// never quotes a value.
func TestDecodeJSONNeverQuotesAValue(t *testing.T) {
	h := newHarness(t)
	echoRoute(h)
	bodies := []string{
		`{"count":"VALUEMARK"}`,
		`{"name":"VALUEMARK","count":"x"}`,
		`{"name":"VALUEMARK"`,
		`{"name":"VALUEMARK"} VALUEMARK`,
		`{"name":"VALUEMARK","colour":"VALUEMARK"}`,
		`{"count":99999999999999999999999}`,
		`VALUEMARK`,
	}
	for _, body := range bodies {
		h.logs.Reset()
		rec := h.serve(request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withJSON(body)))
		wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidJSON)
		for _, mark := range []string{"VALUEMARK", "99999999999999999999999"} {
			if strings.Contains(rec.Body.String(), mark) {
				t.Errorf("the answer to %s quotes the value: %s", body, rec.Body.String())
			}
			if strings.Contains(h.logs.String(), mark) {
				t.Errorf("the log of %s quotes the value: %s", body, h.logs.String())
			}
		}
	}
}

// DecodeJSON holds the limit by itself, also for a handler that is not
// behind the body check.
func TestDecodeJSONHoldsTheLimitAlone(t *testing.T) {
	body := jsonOfSize(maxBodyBytes + 1)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	rec := httptest.NewRecorder()
	var in echoInput
	if DecodeJSON(rec, req, &in) {
		t.Fatal("DecodeJSON read a body over the limit")
	}
	wantError(t, rec, http.StatusRequestEntityTooLarge, apitypes.CodeBodyTooLarge)
}

// deadlineReader is a body whose sender stopped. Its read fails at the read
// deadline, as the connection does.
type deadlineReader struct{}

func (deadlineReader) Read([]byte) (int, error) { return 0, os.ErrDeadlineExceeded }

// A body that stops after a part gets 408, and so does a body that stops
// after a whole JSON value. The second case is the trailing check of
// decodeJSON, which reads past the value.
func TestASlowBodyOfTheControlAPIIs408(t *testing.T) {
	parts := map[string]string{
		"a part of a value":  `{"name":"spa`,
		"a whole value":      `{"name":"spatula"}`,
		"a value and spaces": "{\"name\":\"spatula\"}\n ",
	}
	for name, part := range parts {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			echoRoute(h)
			req := request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withHeader("Content-Type", "application/json"))
			req.Body = io.NopCloser(io.MultiReader(strings.NewReader(part), deadlineReader{}))
			req.ContentLength = 100

			rec := h.serve(req)
			wantError(t, rec, http.StatusRequestTimeout, apitypes.CodeRequestTimeout)
			if got := rec.Header().Get("Connection"); got != "close" {
				t.Errorf("Connection = %q, want close", got)
			}
		})
	}
}

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusCreated, map[string]any{"name": "spatula", "size_bytes": 1234})

	wantStatus(t, rec, http.StatusCreated)
	if got, want := rec.Body.String(), "{\"name\":\"spatula\",\"size_bytes\":1234}\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	want := map[string]string{
		"Content-Type":           "application/json; charset=utf-8",
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	}
	for name, value := range want {
		if got := rec.Header().Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

// A browser must never read an answer as HTML. Besides the content type,
// the JSON holds no angle bracket.
func TestWriteJSONEscapesHTML(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, http.StatusBadRequest, apitypes.CodeInvalidRequest, "<script>alert(1)</script> & more")
	if strings.ContainsAny(rec.Body.String(), "<>&") {
		t.Errorf("body = %s, want no angle bracket and no ampersand", rec.Body.String())
	}
	info := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
	if info.Message != "<script>alert(1)</script> & more" {
		t.Errorf("message = %q, want the text back after decoding", info.Message)
	}
}

func TestWriteJSONOfAValueThatHasNoJSON(t *testing.T) {
	h := newHarness(t)
	h.srv.route("GET /api/v1/test/unwritable", session, func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]any{"channel": make(chan int)})
	})
	h.logs.Reset()

	rec := h.serve(request(http.MethodGet, "/api/v1/test/unwritable", withBearer(h.token)))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)

	log := h.logs.String()
	for _, want := range []string{"level=ERROR", "status=500", "code=internal_error", "encode the answer as JSON"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q: %s", want, log)
		}
	}
}

func TestWriteErrorDetail(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteErrorDetail(rec, http.StatusConflict, "model_in_use", "The model is loaded. Unload it first.", map[string]any{"model": "tiny-model"})

	wantStatus(t, rec, http.StatusConflict)
	want := `{"error":{"code":"model_in_use","message":"The model is loaded. Unload it first.","detail":{"model":"tiny-model"}}}` + "\n"
	if got := rec.Body.String(); got != want {
		t.Errorf("body = %s, want %s", got, want)
	}

	// Without a detail the field is an empty object, so every error has the
	// same shape.
	rec = httptest.NewRecorder()
	WriteError(rec, http.StatusNotFound, apitypes.CodeNotFound, "There is no such model.")
	want = `{"error":{"code":"not_found","message":"There is no such model.","detail":{}}}` + "\n"
	if got := rec.Body.String(); got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestPathValue(t *testing.T) {
	h := newHarness(t)
	answer := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			value, ok := PathValue(w, r, name)
			if !ok {
				return
			}
			WriteJSON(w, http.StatusOK, map[string]string{"value": value})
		}
	}
	h.srv.route("GET /api/v1/test/items/{id}", session, answer("id"))
	h.srv.route("GET /api/v1/test/files/{path...}", session, answer("path"))
	h.srv.route("GET /api/v1/test/wrong/{id}", session, answer("another-name"))

	tests := []struct {
		name string
		// path is the path as the client sends it, with its escapes.
		path string
		// want is the value that the route gets. Empty means refused.
		want     string
		wantPart string
	}{
		{"a plain name", "/api/v1/test/items/tiny-model", "tiny-model", ""},
		{"a name with dots", "/api/v1/test/items/tiny-model.Q4_K_M.gguf", "tiny-model.Q4_K_M.gguf", ""},
		{"a name that starts with a dot", "/api/v1/test/items/.hidden", ".hidden", ""},
		{"a name of dots only, three of them", "/api/v1/test/items/...", "...", ""},
		{"a name with a space", "/api/v1/test/items/tiny%20model", "tiny model", ""},
		{"a name that is not ASCII", "/api/v1/test/items/mod%C3%A8le", "modèle", ""},
		{"a name with an escaped slash", "/api/v1/test/items/maker%2Ftiny-model", "maker/tiny-model", ""},
		{"a name of the longest size", "/api/v1/test/items/" + strings.Repeat("a", maxPathValue), strings.Repeat("a", maxPathValue), ""},
		{"a rest of the path", "/api/v1/test/files/maker/tiny-model/file.gguf", "maker/tiny-model/file.gguf", ""},

		{"path traversal: two dots, escaped", "/api/v1/test/items/%2e%2e", "", "id"},
		{"path traversal: one dot, escaped", "/api/v1/test/items/%2e", "", "id"},
		{"path traversal: two dots behind an escaped slash", "/api/v1/test/items/..%2F..%2Fsecrets", "", "id"},
		{"path traversal: two dots in the rest of the path", "/api/v1/test/files/maker/%2e%2e/%2e%2e/secrets", "", "path"},
		{"path traversal: a backslash", "/api/v1/test/items/..%5C..%5Csecrets", "", "id"},
		{"a zero byte", "/api/v1/test/items/tiny%00model", "", "id"},
		{"a line break", "/api/v1/test/items/tiny%0Amodel", "", "id"},
		{"an escape character", "/api/v1/test/items/tiny%1Bmodel", "", "id"},
		{"bytes that are not UTF-8", "/api/v1/test/items/tiny%FFmodel", "", "id"},
		{"a name that is too long", "/api/v1/test/items/" + strings.Repeat("a", maxPathValue+1), "", "id"},
		{"an empty rest of the path", "/api/v1/test/files/", "", "path"},
		{"a name that the pattern does not have", "/api/v1/test/wrong/tiny-model", "", "another-name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := h.serve(request(http.MethodGet, tt.path, withBearer(h.token)))
			if tt.want == "" {
				info := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
				if got := info.Detail["part"]; got != tt.wantPart {
					t.Errorf("detail part = %v, want %q", got, tt.wantPart)
				}
				return
			}
			wantStatus(t, rec, http.StatusOK)
			var got map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got["value"] != tt.want {
				t.Errorf("value = %q, want %q", got["value"], tt.want)
			}
		})
	}
}

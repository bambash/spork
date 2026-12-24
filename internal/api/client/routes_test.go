package client_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// notARoute names the methods with a context that send no fixed route, and
// the reason for each. A method in this list is not checked.
var notARoute = map[string]string{
	"Do":   "it sends the path that its caller gives",
	"Dial": "it opens a connection for the transport, and sends no request",
}

// description is the control API as the description holds it: the record of
// each route, by pattern, and a mux that finds the route of a request.
type description struct {
	ops map[string]api.Operation
	mux *http.ServeMux
}

// reply is the answer that the stub gives for a route, and the value that
// the client must return for it.
type reply struct {
	status int
	stream bool
	// value is the answer as the client reads it. It is nil for an answer
	// with no body.
	value any
	// data is the JSON of the value.
	data []byte
}

// describedRoutes returns the routes of the description. The patterns are the
// method and the path, as the mux of the daemon reads them.
func describedRoutes(t *testing.T) description {
	t.Helper()
	d := description{ops: map[string]api.Operation{}, mux: http.NewServeMux()}
	for _, op := range api.Operations() {
		pattern := op.Method + " " + op.Path
		d.ops[pattern] = op
		d.mux.HandleFunc(pattern, func(http.ResponseWriter, *http.Request) {})
	}
	if len(d.ops) == 0 {
		t.Fatal("the description has no route")
	}
	return d
}

// route returns the pattern and the record of the route that a request of
// the method and the target reaches. The flag is false when no route has
// them.
func (d description) route(method, target string) (string, api.Operation, bool) {
	_, pattern := d.mux.Handler(httptest.NewRequest(method, target, nil))
	op, ok := d.ops[pattern]
	return pattern, op, ok
}

// replies returns the answer of each route, by pattern.
func replies(t *testing.T, d description) map[string]reply {
	t.Helper()
	out := make(map[string]reply, len(d.ops))
	for pattern, op := range d.ops {
		out[pattern] = replyOf(t, op)
	}
	return out
}

// replyOf returns the answer of a route: its lowest success status, and a
// filled value of its type with the JSON that the stub sends.
func replyOf(t *testing.T, op api.Operation) reply {
	t.Helper()
	if len(op.Answers) == 0 {
		t.Fatalf("%s %s has no answer in its record", op.Method, op.Path)
	}
	status := slices.Min(slices.Collect(maps.Keys(op.Answers)))
	out := reply{status: status, stream: op.Stream != nil}
	want := op.Answers[status]
	if want == nil {
		return out
	}
	v := reflect.New(reflect.TypeOf(want))
	fill(v.Elem(), true, 0)
	if ping, ok := v.Interface().(*apitypes.Ping); ok {
		ping.App = apitypes.AppName // The client refuses another program.
	}
	data, err := json.Marshal(v.Interface())
	if err != nil {
		t.Fatalf("encode the answer of %s %s: %v", op.Method, op.Path, err)
	}
	read := reflect.New(reflect.TypeOf(want))
	if err := json.Unmarshal(data, read.Interface()); err != nil {
		t.Fatalf("read the answer of %s %s: %v", op.Method, op.Path, err)
	}
	out.value = read.Elem().Interface()
	out.data = data
	return out
}

func TestEveryCallMatchesTheDescription(t *testing.T) {
	d := describedRoutes(t)
	answers := replies(t, d)
	typ := reflect.TypeFor[*client.Client]()
	checked := 0
	for i := range typ.NumMethod() {
		m := typ.Method(i)
		if m.Type.NumIn() < 2 || m.Type.In(1) != reflect.TypeFor[context.Context]() {
			continue
		}
		if notARoute[m.Name] != "" {
			continue
		}
		checked++
		for _, arg := range []struct {
			name string
			set  bool
		}{{"set", true}, {"unset", false}} {
			t.Run(m.Name+"/"+arg.name, func(t *testing.T) {
				checkMethod(t, d, answers, m, arg.set)
			})
		}
	}
	if checked == 0 {
		t.Fatal("no method was found, so the check proves nothing")
	}
}

// checkMethod calls one method of the client with values that fill makes. It
// then checks each request that the method sent and the values it returned.
// The values are set when set is true, and false and 0 otherwise.
func checkMethod(t *testing.T, d description, answers map[string]reply, m reflect.Method, set bool) {
	t.Helper()
	if m.Type.IsVariadic() {
		t.Fatalf("%s is variadic, and the check does not make its arguments", m.Name)
	}
	daemon := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has(apitypes.PingChallengeParameter) && answerPing(w, r) {
			return // The proof of a new connection.
		}
		_, pattern := d.mux.Handler(r)
		ans, ok := answers[pattern]
		if !ok {
			http.Error(w, "no such route", http.StatusNotFound)
			return
		}
		if ans.stream {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		w.WriteHeader(ans.status)
		_, _ = w.Write(ans.data)
	})
	c := newClient(t, stubLayout(t, daemon.addr))
	args := []reflect.Value{reflect.ValueOf(c), reflect.ValueOf(testContext(t))}
	for i := 2; i < m.Type.NumIn(); i++ {
		v := reflect.New(m.Type.In(i)).Elem()
		fill(v, set, 0)
		args = append(args, v)
	}
	results := m.Func.Call(args)

	var last api.Operation
	var lastPattern string
	sent := false
	for _, req := range daemon.seen() {
		if req.isPing() {
			continue
		}
		pattern, op, ok := d.route(req.method, req.path)
		if !ok {
			t.Errorf("%s sent %s %s, which the description does not have", m.Name, req.method, req.path)
			continue
		}
		if problem := requestProblem(op, req.query, req.body); problem != "" {
			t.Errorf("%s: %s", m.Name, problem)
		}
		last, lastPattern, sent = op, pattern, true
	}
	if !sent {
		t.Fatalf("%s sent no request to a route of the description. The results are %v. "+
			"If an argument needs another value, set it in fill.", m.Name, results)
	}

	errorType := reflect.TypeFor[error]()
	answer := answers[lastPattern]
	for _, v := range results {
		switch {
		case v.Type() == errorType:
			if !v.IsNil() {
				t.Errorf("%s: %v", m.Name, v.Interface())
			}
		case last.Stream != nil:
			// The result of a stream is not compared. Close it, so that
			// the connection ends.
			if c, ok := v.Interface().(io.Closer); ok {
				_ = c.Close()
			}
		case !holds(answer.value, v.Interface()):
			t.Errorf("%s returned a %s that is not the answer of %s %s, nor a field of it",
				m.Name, v.Type(), last.Method, last.Path)
		}
	}
}

// requestProblem returns what is wrong with the query and the body of a
// request to the route, or "".
func requestProblem(op api.Operation, rawQuery, body string) string {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "the query does not parse: " + err.Error()
	}
	known := map[string]api.Parameter{}
	for _, p := range op.Query {
		known[p.Name] = p
		if p.Required && !query.Has(p.Name) {
			return "the query has no " + p.Name
		}
	}
	for name := range query {
		p, ok := known[name]
		if !ok {
			return "the route has no query parameter " + name
		}
		var err error
		switch p.Type {
		case "boolean":
			_, err = strconv.ParseBool(query.Get(name))
		case "integer":
			_, err = strconv.Atoi(query.Get(name))
		}
		if err != nil {
			return fmt.Sprintf("the query parameter %s is not of the type %s", name, p.Type)
		}
	}
	switch {
	case op.Body == nil && body != "":
		return "the route takes no body"
	case op.Body == nil:
		return ""
	case body == "" && op.BodyOptional:
		return ""
	case body == "":
		return "the route needs a body"
	}
	// The body must read into the type of the route and give the same JSON
	// again. An unknown field and a field that is not there both show.
	want := reflect.New(reflect.TypeOf(op.Body))
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(want.Interface()); err != nil {
		return fmt.Sprintf("the body is not a %T: %v", op.Body, err)
	}
	again, err := json.Marshal(want.Interface())
	if err != nil {
		return err.Error()
	}
	var got, back any
	if json.Unmarshal([]byte(body), &got) != nil || json.Unmarshal(again, &back) != nil || !reflect.DeepEqual(got, back) {
		return fmt.Sprintf("the body is %s, and a %T gives %s", body, op.Body, again)
	}
	return ""
}

// holds reports whether got is the answer or one of its exported fields.
// A nil answer holds nothing.
func holds(answer, got any) bool {
	if reflect.DeepEqual(answer, got) {
		return true
	}
	v := reflect.ValueOf(answer)
	if v.Kind() != reflect.Struct {
		return false
	}
	for i := range v.NumField() {
		if v.Type().Field(i).IsExported() && reflect.DeepEqual(v.Field(i).Interface(), got) {
			return true
		}
	}
	return false
}

// fill sets a value from its type. Without set, a boolean is false and a
// number is 0. A text is never empty, because the client refuses an empty ID.
func fill(v reflect.Value, set bool, depth int) {
	if depth > 8 {
		return // A type can hold itself.
	}
	if v.Type() == reflect.TypeFor[time.Time]() {
		v.Set(reflect.ValueOf(time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)))
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString("x1")
	case reflect.Bool:
		v.SetBool(set)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if set {
			v.SetInt(1)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if set {
			v.SetUint(1)
		}
	case reflect.Float32, reflect.Float64:
		if set {
			v.SetFloat(1.5)
		}
	case reflect.Interface:
		if v.NumMethod() == 0 {
			v.Set(reflect.ValueOf("x1"))
		}
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), set, depth+1)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), set, depth+1)
	case reflect.Map:
		key, elem := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(key, set, depth+1)
		fill(elem, set, depth+1)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, elem)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fill(v.Field(i), set, depth+1)
			}
		}
	case reflect.Func:
		v.Set(reflect.MakeFunc(v.Type(), func([]reflect.Value) []reflect.Value {
			out := make([]reflect.Value, v.Type().NumOut())
			for i := range out {
				out[i] = reflect.Zero(v.Type().Out(i))
			}
			return out
		}))
	}
}

func TestTheChecksOfACallRefuseAWrongOne(t *testing.T) {
	d := describedRoutes(t)
	cases := []struct {
		name    string
		route   string // The method and the path, as a pattern.
		query   string
		body    string
		problem string // A text that the problem must hold. Empty means none.
	}{
		{name: "a route that does not exist", route: "GET /api/v1/nope", problem: "no route"},
		{name: "a path with another method", route: "DELETE /api/v1/meta", problem: "no route"},
		{name: "a query parameter that the route does not have", route: "GET /api/v1/meta", query: "x=1", problem: "the route has no query parameter x"},
		{name: "a required query parameter that is missing", route: "GET /api/v1/hub/repo", problem: "the query has no repo"},
		{name: "a whole number that is a text", route: "GET /api/v1/fleet/instances/x1/log", query: "lines=many", problem: "the query parameter lines is not of the type integer"},
		{name: "a boolean that is a word", route: "GET /api/v1/doctor", query: "fresh=yes", problem: "the query parameter fresh is not of the type boolean"},
		{name: "a body on a route without one", route: "GET /api/v1/meta", body: "{}", problem: "the route takes no body"},
		{name: "no body on a route that needs one", route: "POST /api/v1/hub/downloads", problem: "the route needs a body"},
		{name: "a body with a field that the route does not know", route: "POST /api/v1/hub/downloads", body: `{"repo":"x1","choice":"x1","extra":"x1"}`, problem: "unknown field"},
		{name: "a body without a required field", route: "POST /api/v1/hub/downloads", body: "{}", problem: "the body is"},
		{name: "a body of the right fields", route: "POST /api/v1/hub/downloads", body: `{"repo":"x1","revision":"x1","choice":"x1"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			method, path, _ := strings.Cut(tc.route, " ")
			target := path
			if tc.query != "" {
				target += "?" + tc.query
			}
			_, op, ok := d.route(method, target)
			if !ok {
				if tc.problem != "no route" {
					t.Fatalf("the description has no route %s %s", method, path)
				}
				return
			}
			problem := requestProblem(op, tc.query, tc.body)
			if tc.problem == "" {
				if problem != "" {
					t.Errorf("a right request gives the problem %q", problem)
				}
				return
			}
			if !strings.Contains(problem, tc.problem) {
				t.Errorf("the problem is %q, and it must hold %q", problem, tc.problem)
			}
		})
	}
	t.Run("holds refuses a value of another type", func(t *testing.T) {
		answer := struct{ Name string }{Name: "x1"}
		if holds(answer, 0) {
			t.Error("holds takes 0 as a field of a text")
		}
		if !holds(answer, "x1") {
			t.Error("holds does not find a field that is equal")
		}
		if holds(nil, "x1") {
			t.Error("holds takes a value for a nil answer")
		}
	})
}

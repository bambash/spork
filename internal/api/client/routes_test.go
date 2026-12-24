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
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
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

// sameWhenUnset names the methods that may send the same request with the
// set values and with false and 0, and the reason. Such a method drops its
// argument, so the check fails for it unless it is listed here.
var sameWhenUnset = map[string]string{}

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

// sentRequest is one request that a stub got. The target is the escaped path,
// as it was sent, so a path that is not clean stays visible.
type sentRequest struct {
	method string
	target string
	query  string
	body   string
	auth   string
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

// routeOf returns the pattern and the record of the route that a request
// reaches. The flag is false when no route has the request, or when its path
// is not clean: the mux redirects such a path, and the client does not follow
// a redirect.
func (d description) routeOf(r *http.Request) (string, api.Operation, bool) {
	if !cleanPath(r.URL.EscapedPath()) {
		return "", api.Operation{}, false
	}
	_, pattern := d.mux.Handler(r)
	op, ok := d.ops[pattern]
	return pattern, op, ok
}

// route is routeOf for a method and an escaped target.
func (d description) route(method, target string) (string, api.Operation, bool) {
	return d.routeOf(httptest.NewRequest(method, target, nil))
}

// cleanPath reports whether a path is the one that path.Clean gives, with its
// slash at the end kept.
func cleanPath(p string) bool {
	return p == path.Clean(p) || (strings.HasSuffix(p, "/") && p == path.Clean(p)+"/")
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

// routeStub is a program on a port that is not a real daemon. It keeps each
// request as it was sent.
type routeStub struct {
	addr string
	mu   sync.Mutex
	sent []sentRequest
}

// startRouteStub serves the handler on a port that the system chooses.
func startRouteStub(t *testing.T, handler http.HandlerFunc) *routeStub {
	t.Helper()
	s := &routeStub{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.sent = append(s.sent, sentRequest{
			method: r.Method,
			target: r.URL.EscapedPath(),
			query:  r.URL.RawQuery,
			body:   string(body),
			auth:   r.Header.Get("Authorization"),
		})
		s.mu.Unlock()
		handler(w, r)
	}))
	srv.Start()
	t.Cleanup(srv.Close)
	s.addr = srv.Listener.Addr().String()
	return s
}

// requests returns the requests that the stub got, in order.
func (s *routeStub) requests() []sentRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sentRequest(nil), s.sent...)
}

// isProof reports whether a request is the ping that asks for a proof.
func isProof(req sentRequest) bool {
	query, err := url.ParseQuery(req.query)
	return err == nil && req.method == http.MethodGet && req.target == "/api/v1/ping" &&
		query.Has(apitypes.PingChallengeParameter)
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
		t.Run(m.Name, func(t *testing.T) {
			// A method with an argument that fill cannot make is not called:
			// a channel can block the test, and a nil writer can panic.
			if problem := argumentProblem(m); problem != "" {
				t.Fatal(problem)
			}
			var sets, unsets []sentRequest
			t.Run("set", func(t *testing.T) { sets = checkMethod(t, d, answers, m, true) })
			t.Run("unset", func(t *testing.T) { unsets = checkMethod(t, d, answers, m, false) })
			// A method with a boolean or a number must send something else
			// when the value is set. Otherwise an optional query or body is
			// dropped, or the argument is not used.
			if len(sets) > 0 && len(unsets) > 0 && sameWhenUnset[m.Name] == "" &&
				anyScalar(m.Type) && slices.Equal(sets, unsets) {
				t.Errorf("%s sends the same requests with the set values and with false and 0. "+
					"An optional query or body is dropped, or an argument is not used.", m.Name)
			}
		})
	}
	if checked == 0 {
		t.Fatal("no method was found, so the check proves nothing")
	}
}

// checkMethod calls one method of the client with values that fill makes. It
// then checks each request that the method sent and the values it returned.
// The values are set when set is true, and false and 0 otherwise. It returns
// the requests that the method sent to a route of the description.
func checkMethod(t *testing.T, d description, answers map[string]reply, m reflect.Method, set bool) []sentRequest {
	t.Helper()
	daemon := startRouteStub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has(apitypes.PingChallengeParameter) && answerPing(w, r) {
			return // The proof of a new connection.
		}
		pattern, _, ok := d.routeOf(r)
		ans, found := answers[pattern]
		if !ok || !found {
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

	var sent []sentRequest
	var last api.Operation
	var lastPattern string
	for _, req := range daemon.requests() {
		if isProof(req) {
			continue
		}
		pattern, op, ok := d.route(req.method, req.target)
		if !ok {
			t.Errorf("%s sent %s %s, which the description does not have", m.Name, req.method, req.target)
			continue
		}
		if problem := requestProblem(op, req.query, req.body); problem != "" {
			t.Errorf("%s: %s", m.Name, problem)
		}
		if problem := tokenProblem(op, req.auth); problem != "" {
			t.Errorf("%s %s %s: %s", m.Name, req.method, req.target, problem)
		}
		sent = append(sent, req)
		last, lastPattern = op, pattern
	}
	if len(sent) == 0 {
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
	return sent
}

// argumentProblem returns what stops the test from calling a method, or "".
// A variadic method is not made, and neither is an argument that fill cannot
// make at any depth.
func argumentProblem(m reflect.Method) string {
	if m.Type.IsVariadic() {
		return fmt.Sprintf("%s is variadic, and the test does not make its arguments: "+
			"add a rule to fill for its type and a case to checkMethod", m.Name)
	}
	for i := 2; i < m.Type.NumIn(); i++ {
		if bad := unmakeable(m.Type.In(i), 0); bad != nil {
			return fmt.Sprintf("%s has an argument of type %s, which fill cannot make: "+
				"add a rule to fill for that type", m.Name, bad)
		}
	}
	return ""
}

// unmakeable returns the first type inside typ that fill cannot make, or nil.
// fill makes the kinds that it names. It leaves every other kind zero, and a
// non-empty interface is zero too.
func unmakeable(typ reflect.Type, depth int) reflect.Type {
	if depth > 8 || typ == reflect.TypeFor[time.Time]() {
		return nil
	}
	switch typ.Kind() {
	case reflect.String, reflect.Bool, reflect.Func,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return nil
	case reflect.Interface:
		if typ.NumMethod() == 0 {
			return nil
		}
		return typ
	case reflect.Pointer, reflect.Slice:
		return unmakeable(typ.Elem(), depth+1)
	case reflect.Map:
		if bad := unmakeable(typ.Key(), depth+1); bad != nil {
			return bad
		}
		return unmakeable(typ.Elem(), depth+1)
	case reflect.Struct:
		for i := range typ.NumField() {
			if f := typ.Field(i); f.IsExported() {
				if bad := unmakeable(f.Type, depth+1); bad != nil {
					return bad
				}
			}
		}
		return nil
	default:
		return typ // A channel, an array, a complex number or a pointer of no kind fill makes.
	}
}

// anyScalar reports whether an argument of the method holds a boolean or a
// number, at any depth.
func anyScalar(m reflect.Type) bool {
	for i := 2; i < m.NumIn(); i++ {
		if hasScalar(m.In(i), 0) {
			return true
		}
	}
	return false
}

// hasScalar reports whether a type holds a boolean or a number, at any depth.
func hasScalar(typ reflect.Type, depth int) bool {
	if depth > 8 || typ == reflect.TypeFor[time.Time]() {
		return false
	}
	switch typ.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	case reflect.Pointer, reflect.Slice:
		return hasScalar(typ.Elem(), depth+1)
	case reflect.Map:
		return hasScalar(typ.Key(), depth+1) || hasScalar(typ.Elem(), depth+1)
	case reflect.Struct:
		for i := range typ.NumField() {
			if f := typ.Field(i); f.IsExported() && hasScalar(f.Type, depth+1) {
				return true
			}
		}
	}
	return false
}

// tokenProblem returns what is wrong with the Authorization header of a
// request to the route, or "". An open route takes no token: Ping calls the
// client without one. Any other route takes the admin token. The message does
// not name the header.
func tokenProblem(op api.Operation, header string) string {
	if op.Access == "open" {
		if header != "" {
			return "the route is open, and the request carries an Authorization header"
		}
		return ""
	}
	if header != "Bearer "+fixtureToken {
		return "the request has no admin token in its Authorization header"
	}
	return ""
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
		auth    string // The Authorization header. Empty means the admin token.
		noAuth  bool   // The request sends no Authorization header.
		problem string // A text that the problem must hold. Empty means none.
	}{
		{name: "a route that does not exist", route: "GET /api/v1/nope", problem: "no route"},
		{name: "a path with another method", route: "DELETE /api/v1/meta", problem: "no route"},
		{name: "a path that is not clean", route: "GET /api/v1//meta", problem: "no route"},
		{name: "a query parameter that the route does not have", route: "GET /api/v1/meta", query: "x=1", problem: "the route has no query parameter x"},
		{name: "a required query parameter that is missing", route: "GET /api/v1/hub/repo", problem: "the query has no repo"},
		{name: "a whole number that is a text", route: "GET /api/v1/fleet/instances/x1/log", query: "lines=many", problem: "the query parameter lines is not of the type integer"},
		{name: "a boolean that is a word", route: "GET /api/v1/doctor", query: "fresh=yes", problem: "the query parameter fresh is not of the type boolean"},
		{name: "a body on a route without one", route: "GET /api/v1/meta", body: "{}", problem: "the route takes no body"},
		{name: "no body on a route that needs one", route: "POST /api/v1/hub/downloads", problem: "the route needs a body"},
		{name: "a body with a field that the route does not know", route: "POST /api/v1/hub/downloads", body: `{"repo":"x1","choice":"x1","extra":"x1"}`, problem: "unknown field"},
		{name: "a body without a required field", route: "POST /api/v1/hub/downloads", body: "{}", problem: "the body is"},
		{name: "a body of the right fields", route: "POST /api/v1/hub/downloads", body: `{"repo":"x1","revision":"x1","choice":"x1"}`},
		{name: "a route that needs the token and sends none", route: "GET /api/v1/meta", noAuth: true, problem: "no admin token"},
		{name: "a route that needs the token and sends another", route: "GET /api/v1/meta", auth: "Bearer x1", problem: "no admin token"},
		{name: "an open route that sends the token", route: "GET /api/v1/ping", auth: "Bearer " + fixtureToken, problem: "the route is open"},
		{name: "an open route that sends no token", route: "GET /api/v1/ping", noAuth: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			method, pattern, _ := strings.Cut(tc.route, " ")
			target := pattern
			if tc.query != "" {
				target += "?" + tc.query
			}
			_, op, ok := d.route(method, target)
			if !ok {
				if tc.problem != "no route" {
					t.Fatalf("the description has no route %s %s", method, pattern)
				}
				return
			}
			header := tc.auth
			if header == "" && !tc.noAuth {
				header = "Bearer " + fixtureToken
			}
			problem := requestProblem(op, tc.query, tc.body)
			if problem == "" {
				problem = tokenProblem(op, header)
			}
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

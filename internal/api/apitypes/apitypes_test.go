package apitypes

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The JSON of each type, as a client that is not written in Go sees it.
func TestWireForm(t *testing.T) {
	at := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{
			"an error",
			ErrorBody{Error: ErrorInfo{Code: CodeNotFound, Message: "There is no such model.", Detail: map[string]any{}}},
			`{"error":{"code":"not_found","message":"There is no such model.","detail":{}}}`,
		},
		{
			"an error with a detail",
			ErrorBody{Error: ErrorInfo{Code: CodeInvalidJSON, Message: "The field is wrong.", Detail: map[string]any{"field": "name"}}},
			`{"error":{"code":"invalid_json","message":"The field is wrong.","detail":{"field":"name"}}}`,
		},
		{
			"an error for a value of the query",
			ErrorBody{Error: ErrorInfo{Code: CodeInvalidRequest, Message: "The challenge is wrong.", Detail: map[string]any{"parameter": PingChallengeParameter}}},
			`{"error":{"code":"invalid_request","message":"The challenge is wrong.","detail":{"parameter":"challenge"}}}`,
		},
		{
			"the ping",
			Ping{App: AppName},
			`{"app":"spork"}`,
		},
		{
			"the ping with the proof of the daemon",
			Ping{App: AppName, Proof: "oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8"},
			`{"app":"spork","proof":"oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8"}`,
		},
		{
			"the ping with the proof of a session",
			Ping{App: AppName, Proof: "oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8", SessionProof: "qA2IeCV_mU1k42vi5Edf7lCIOLbLWQYHOfEroXAZ_Bo"},
			`{"app":"spork","proof":"oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8","session_proof":"qA2IeCV_mU1k42vi5Edf7lCIOLbLWQYHOfEroXAZ_Bo"}`,
		},
		{
			"the meta",
			Meta{Version: "1.2.3", Commit: "0123456789abcdef", Demo: true, ControlPort: 7776, GatewayPort: 7775, Home: "/home/of/spork", Features: []string{"daemon"}},
			`{"version":"1.2.3","commit":"0123456789abcdef","demo":true,"control_port":7776,"gateway_port":7775,"home":"/home/of/spork","features":["daemon"]}`,
		},
		{
			"a nonce",
			NonceResponse{Nonce: "abc", LoginURL: "http://127.0.0.1:7776/#" + LoginCodeParameter + "=abc", ExpiresAt: at},
			`{"nonce":"abc","login_url":"http://127.0.0.1:7776/#code=abc","expires_at":"2031-03-04T05:06:07Z"}`,
		},
		{
			"the trade of a login code",
			SessionRequest{Code: "abc"},
			`{"code":"abc"}`,
		},
		{
			"a session",
			SessionResponse{Token: "def", ExpiresAt: at},
			`{"token":"def","expires_at":"2031-03-04T05:06:07Z"}`,
		},
		{
			"a sign-out of one session",
			LogoutRequest{},
			`{"all":false}`,
		},
		{
			"a sign-out of every session",
			LogoutRequest{All: true},
			`{"all":true}`,
		},
		{
			"the hello event",
			EventEnvelope{Topic: TopicHello, Time: at, Data: EventHello{Version: "1.2.3"}},
			`{"topic":"hello","time":"2031-03-04T05:06:07Z","data":{"version":"1.2.3"}}`,
		},
		{
			"the lagged event",
			EventEnvelope{Topic: TopicLagged, Time: at, Data: EventLagged{Dropped: 6}},
			`{"topic":"lagged","time":"2031-03-04T05:06:07Z","data":{"dropped":6}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.value)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("JSON = %s\nwant   %s", got, tt.want)
			}

			// The JSON reads back into the same value.
			back := reflect.New(reflect.TypeOf(tt.value))
			if err := json.Unmarshal(got, back.Interface()); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			again, err := json.Marshal(back.Elem().Interface())
			if err != nil || string(again) != tt.want {
				t.Errorf("the JSON after a round trip = %s (error %v), want %s", again, err, tt.want)
			}
		})
	}
}

// The names that a client writes into an address. The workbench and the Go
// client use them, so a change here is a change of the API.
func TestParameterNames(t *testing.T) {
	names := map[string][2]string{
		"the challenge of the ping":       {PingChallengeParameter, "challenge"},
		"the session of the ping":         {PingSessionParameter, "session"},
		"the login code in the fragment":  {LoginCodeParameter, "code"},
		"the name of the app in the ping": {AppName, "spork"},
	}
	for what, pair := range names {
		if pair[0] != pair[1] {
			t.Errorf("%s is %q, want %q", what, pair[0], pair[1])
		}
	}
}

// sources parses the Go files of this package, without the tests.
func sources(t *testing.T) []*ast.File {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("list the package folder: %v", err)
	}
	var files []*ast.File
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		t.Fatal("the package folder holds no Go file")
	}
	return files
}

// The rules of the package comment hold for every type, also for the types
// that a later change adds: each field is exported and has a JSON name in
// snake_case.
func TestEveryFieldHasASnakeCaseName(t *testing.T) {
	snakeCase := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	structs, fields := 0, 0
	for _, file := range sources(t) {
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			structs++
			for _, field := range st.Fields.List {
				if len(field.Names) == 0 {
					t.Errorf("%s embeds a type: write the fields out, so the wire form is plain to see", spec.Name.Name)
					continue
				}
				for _, name := range field.Names {
					fields++
					where := spec.Name.Name + "." + name.Name
					if !name.IsExported() {
						t.Errorf("%s is not exported, so it is not on the wire", where)
						continue
					}
					if field.Tag == nil {
						t.Errorf("%s has no json tag", where)
						continue
					}
					tag, err := strconv.Unquote(field.Tag.Value)
					if err != nil {
						t.Errorf("%s has a tag that Go cannot read: %v", where, err)
						continue
					}
					jsonName, _, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ",")
					if !snakeCase.MatchString(jsonName) {
						t.Errorf("%s has the JSON name %q, want a name in snake_case", where, jsonName)
					}
				}
			}
			return true
		})
	}
	// The walk itself can break. It must find at least the first types.
	if structs < 5 || fields < 10 {
		t.Errorf("the test found %d types with %d fields, want the types of the package", structs, fields)
	}
}

// Every Code constant is a code in snake_case, and no two constants share a
// code.
func TestCodesAreSnakeCaseAndUnique(t *testing.T) {
	snakeCase := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	seen := map[string]string{}
	for _, file := range sources(t) {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				value := spec.(*ast.ValueSpec)
				for i, name := range value.Names {
					if !strings.HasPrefix(name.Name, "Code") {
						continue
					}
					if i >= len(value.Values) {
						t.Errorf("%s has no value of its own", name.Name)
						continue
					}
					lit, ok := value.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						t.Errorf("%s is not a string", name.Name)
						continue
					}
					code, err := strconv.Unquote(lit.Value)
					if err != nil || !snakeCase.MatchString(code) {
						t.Errorf("%s = %s, want a code in snake_case", name.Name, lit.Value)
					}
					if other, taken := seen[code]; taken {
						t.Errorf("%s and %s are the same code %q", name.Name, other, code)
					}
					seen[code] = name.Name
				}
			}
		}
	}
	// The walk itself can break. It must find at least the first codes.
	if len(seen) < 5 {
		t.Errorf("the test found %d codes, want the codes of the package", len(seen))
	}
}

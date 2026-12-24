package main

import (
	"bytes"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
)

// routesPath is the routes file of the workbench, relative to this package.
const routesPath = "../../../web/src/api/routes.gen.ts"

// inventedBody is a request type outside the wire types.
type inventedBody struct {
	Name string `json:"name"`
}

// routesOf returns the routes file for the operations, or stops the test.
func routesOf(t *testing.T, ops ...api.Operation) string {
	t.Helper()
	data, err := buildRoutes(ops)
	if err != nil {
		t.Fatalf("build the routes: %v", err)
	}
	return string(data)
}

// TestTheRoutesFileIsFresh holds web/src/api/routes.gen.ts to the routes.
func TestTheRoutesFileIsFresh(t *testing.T) {
	want, err := buildRoutes(api.Operations())
	if err != nil {
		t.Fatalf("build the routes: %v", err)
	}
	got, err := os.ReadFile(routesPath)
	if err != nil {
		t.Fatalf("read the routes file: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Error("web/src/api/routes.gen.ts is stale: run go generate ./internal/api/... and commit the file")
	}
}

// TestTheRoutesFileIsStable checks that two builds give the same bytes.
func TestTheRoutesFileIsStable(t *testing.T) {
	first, err := buildRoutes(api.Operations())
	if err != nil {
		t.Fatalf("build the routes: %v", err)
	}
	second, err := buildRoutes(api.Operations())
	if err != nil {
		t.Fatalf("build the routes again: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Error("two builds of the routes give other bytes")
	}
}

// TestTheRoutesFileLeavesOutTheAdminRoute checks that the admin route is not
// in the file, and that every other route has one row.
func TestTheRoutesFileLeavesOutTheAdminRoute(t *testing.T) {
	ops := api.Operations()
	text := routesOf(t, ops...)
	if strings.Contains(text, "nonce:") {
		t.Error("the admin route nonce is in the routes file")
	}
	rows := 0
	for _, op := range ops {
		if op.Access == "admin" {
			continue
		}
		rows++
		path := strings.TrimPrefix(op.Path, apiPrefix)
		row := "  " + op.ID + ": \"" + op.Method + " " + path + "\","
		if !strings.Contains(text, row) {
			t.Errorf("the routes file has no row %s", row)
		}
	}
	if got := strings.Count(text, "\",\n"); got != rows {
		t.Errorf("the routes file has %d rows, and the description has %d routes", got, rows)
	}
}

// TestRoutesOfInventedOperations checks the entry of each kind of route.
func TestRoutesOfInventedOperations(t *testing.T) {
	tests := []struct {
		name string
		op   api.Operation
		want string
	}{
		{
			name: "an optional body",
			op: api.Operation{
				Method: "POST", Path: "/api/v1/things", ID: "thingMake", Summary: "Make a thing.",
				Access: "session", Body: apitypes.StartInstanceRequest{}, BodyOptional: true,
				Answers: map[int]any{http.StatusOK: apitypes.Instance{}},
			},
			want: `  thingMake: { body?: Omissible<StartInstanceRequest, "options">; answer: Instance };`,
		},
		{
			name: "a required query",
			op: api.Operation{
				Method: "GET", Path: "/api/v1/things", ID: "thingFind", Summary: "Find things.",
				Access: "session", Query: []api.Parameter{{Name: "q", Type: "string", Required: true}},
				Answers: map[int]any{http.StatusOK: apitypes.Instance{}},
			},
			want: `  thingFind: { query: { q: string }; answer: Instance };`,
		},
		{
			name: "an open route",
			op: api.Operation{
				Method: "GET", Path: "/api/v1/open", ID: "thingOpen", Summary: "Read a thing.",
				Access: "open", Answers: map[int]any{http.StatusOK: apitypes.Instance{}},
			},
			want: `  thingOpen: { auth: false; answer: Instance };`,
		},
		{
			name: "a 204 answer",
			op: api.Operation{
				Method: "DELETE", Path: "/api/v1/things/{id}", ID: "thingDrop", Summary: "Drop a thing.",
				Access: "session", Answers: map[int]any{http.StatusNoContent: nil},
			},
			want: `  thingDrop: { params: { id: string }; answer: void };`,
		},
		{
			name: "a stream",
			op: api.Operation{
				Method: "GET", Path: "/api/v1/things/events", ID: "thingEvents", Summary: "Follow things.",
				Access: "session", Stream: &api.Stream{},
				Answers: map[int]any{http.StatusOK: nil},
			},
			want: `  thingEvents: { stream: true };`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := routesOf(t, tt.op); !strings.Contains(got, tt.want+"\n") {
				t.Errorf("the routes file has no line\n%s\nin\n%s", tt.want, got)
			}
		})
	}
}

// TestARouteWithNoRuleIsAnError checks that a route with no rule stops the
// build, and does not get a guessed type.
func TestARouteWithNoRuleIsAnError(t *testing.T) {
	tests := []struct {
		name string
		op   api.Operation
	}{
		{
			name: "a wildcard",
			op: api.Operation{
				Method: "GET", Path: "/api/v1/files/{rest...}", ID: "fileGet", Access: "session",
				Answers: map[int]any{http.StatusOK: apitypes.Instance{}},
			},
		},
		{
			name: "an unknown query type",
			op: api.Operation{
				Method: "GET", Path: "/api/v1/things", ID: "thingFind", Access: "session",
				Query:   []api.Parameter{{Name: "n", Type: "number"}},
				Answers: map[int]any{http.StatusOK: apitypes.Instance{}},
			},
		},
		{
			name: "a type outside the wire types",
			op: api.Operation{
				Method: "POST", Path: "/api/v1/things", ID: "thingMake", Access: "session",
				Body:    inventedBody{},
				Answers: map[int]any{http.StatusOK: apitypes.Instance{}},
			},
		},
		{
			name: "two answer types",
			op: api.Operation{
				Method: "GET", Path: "/api/v1/things", ID: "thingGet", Access: "session",
				Answers: map[int]any{http.StatusOK: apitypes.Instance{}, http.StatusAccepted: apitypes.Ping{}},
			},
		},
		{
			name: "a stream with another method",
			op: api.Operation{
				Method: "PUT", Path: "/api/v1/things/events", ID: "thingEvents", Access: "session",
				Stream: &api.Stream{}, Answers: map[int]any{http.StatusOK: nil},
			},
		},
		{
			name: "a path without the prefix",
			op: api.Operation{
				Method: "GET", Path: "/things", ID: "thingGet", Access: "session",
				Answers: map[int]any{http.StatusOK: apitypes.Instance{}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := buildRoutes([]api.Operation{tt.op}); err == nil {
				t.Error("the build gave no error for a route with no rule")
			}
		})
	}
}

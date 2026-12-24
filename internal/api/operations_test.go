package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// notDescribedYet lists the routes of routes.go that have no record yet. A
// record removes its route from this list, so the list only shrinks.
var notDescribedYet = []string{
	"POST /api/v1/auth/session",
	"POST /api/v1/auth/password",
	"PUT /api/v1/auth/password",
	"GET /api/v1/machine",
	"GET /api/v1/vitals",
	"GET /api/v1/vitals/history",
	"GET /api/v1/models",
	"GET /api/v1/models/fit",
	"POST /api/v1/models/{id}/fit",
	"GET /api/v1/models/{id}/settings",
	"PUT /api/v1/models/{id}/settings",
	"DELETE /api/v1/models/{id}/settings",
	"PUT /api/v1/models/{id}/settings/proposal",
	"PUT /api/v1/models/{id}/recipes/{name}",
	"DELETE /api/v1/models/{id}/recipes/{name}",
	"GET /api/v1/models/{id}/facts",
	"PUT /api/v1/models/{id}/facts",
	"DELETE /api/v1/models/{id}/facts",
	"GET /api/v1/engines",
	"POST /api/v1/engines/{engine}/default",
	"POST /api/v1/engines/{engine}/installations/{id}/check",
	"DELETE /api/v1/engines/{engine}/installations/{id}",
	"GET /api/v1/engines/{engine}/releases",
	"GET /api/v1/engines/{engine}/installs",
	"POST /api/v1/engines/{engine}/installs",
	"DELETE /api/v1/engines/{engine}/installs/{job}",
	"GET /api/v1/engines/{engine}/repository",
	"PUT /api/v1/engines/{engine}/repository",
	"GET /api/v1/fleet",
	"POST /api/v1/fleet/instances",
	"DELETE /api/v1/fleet/instances/{id}",
	"GET /api/v1/fleet/instances/{id}/log",
	"GET /api/v1/fleet/policy",
	"PUT /api/v1/fleet/policy",
	"POST /api/v1/chat/completions",
	"GET /api/v1/settings/gateway",
	"PUT /api/v1/settings/gateway",
	"GET /api/v1/gateway/keys",
	"POST /api/v1/gateway/keys",
	"DELETE /api/v1/gateway/keys/{id}",
	"GET /api/v1/settings/models",
	"PUT /api/v1/settings/models",
	"GET /api/v1/settings/engines",
	"PUT /api/v1/settings/engines",
	"GET /api/v1/settings/control",
	"PUT /api/v1/settings/control",
	"GET /api/v1/doctor",
	"POST /api/v1/doctor/fixes/{id}/preview",
	"POST /api/v1/doctor/fixes/{id}/apply",
	"POST /api/v1/doctor/fixes/{id}/undo",
	"GET /api/v1/usage/requests",
	"GET /api/v1/usage/history",
	"POST /api/v1/usage/clear",
	"GET /api/v1/bench",
	"POST /api/v1/bench",
	"GET /api/v1/bench/{id}",
	"POST /api/v1/bench/{id}/cancel",
	"POST /api/v1/bench/report",
	"GET /api/v1/hub/search",
	"GET /api/v1/hub/repo",
	"GET /api/v1/hub/card",
	"GET /api/v1/hub/downloads",
	"POST /api/v1/hub/downloads",
	"POST /api/v1/hub/downloads/{id}/pause",
	"POST /api/v1/hub/downloads/{id}/resume",
	"POST /api/v1/hub/downloads/{id}/retry",
	"POST /api/v1/hub/downloads/{id}/cancel",
	"GET /api/v1/prep",
	"POST /api/v1/prep/plan",
	"GET /api/v1/prep/jobs",
	"POST /api/v1/prep/jobs",
	"POST /api/v1/prep/jobs/{id}/cancel",
	"GET /api/v1/integrations",
	"POST /api/v1/integrations/{id}/preview",
	"POST /api/v1/integrations/{id}/apply",
	"POST /api/v1/integrations/{id}/undo",
	"POST /api/v1/integrations/{id}/test",
	"POST /api/v1/library/{id}/delete/preview",
	"POST /api/v1/library/{id}/delete",
	"GET /api/v1/library/storage",
	"GET /api/v1/library/notes",
	"GET /api/v1/catalog",
	"GET /api/v1/catalog/fit",
	"GET /api/v1/catalog/fit/{id}",
	"GET /api/v1/notifications",
	"POST /api/v1/notifications/read",
	"POST /api/v1/notifications/{id}/read",
	"DELETE /api/v1/notifications",
	"DELETE /api/v1/notifications/{id}",
	"GET /api/v1/chats",
	"POST /api/v1/chats",
	"DELETE /api/v1/chats",
	"GET /api/v1/chats/{id}",
	"PUT /api/v1/chats/{id}",
	"DELETE /api/v1/chats/{id}",
	"GET /api/v1/settings/chat",
	"PUT /api/v1/settings/chat",
	"GET /api/v1/settings/updates",
	"PUT /api/v1/settings/updates",
	"GET /api/v1/setup",
	"PUT /api/v1/setup",
}

// TestEveryRouteIsDescribedOrListed holds each route of routes.go to one of
// two states: it has a record, or it is listed in notDescribedYet.
func TestEveryRouteIsDescribedOrListed(t *testing.T) {
	registered := registeredRoutes()
	listed := map[string]bool{}
	for _, pattern := range notDescribedYet {
		if listed[pattern] {
			t.Errorf("notDescribedYet lists %s twice", pattern)
		}
		listed[pattern] = true
	}
	for pattern := range registered {
		_, described := records[pattern]
		switch {
		case described && listed[pattern]:
			t.Errorf("the route %s has a record and is also in notDescribedYet: remove it from the list", pattern)
		case !described && !listed[pattern]:
			t.Errorf("the route %s has no record: add one to an operations_*.go file, "+
				"then run go generate ./internal/api/... and commit openapi.json", pattern)
		}
	}
	for pattern := range records {
		if _, ok := registered[pattern]; !ok {
			t.Errorf("the record of %s names no route of routes.go", pattern)
		}
	}
	for pattern := range listed {
		if _, ok := registered[pattern]; !ok {
			t.Errorf("notDescribedYet lists %s, which is no route of routes.go", pattern)
		}
	}
}

// TestTheDocumentHoldsTheDescribedRoutes holds openapi.json to the routes with
// a record, in both directions. It fails when a record changes and the file is
// not generated again.
func TestTheDocumentHoldsTheDescribedRoutes(t *testing.T) {
	data, err := os.ReadFile("openapi.json")
	if err != nil {
		t.Fatalf("read openapi.json: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("openapi.json is not JSON: %v", err)
	}
	inFile := map[string]bool{}
	for path, methods := range doc.Paths {
		for method := range methods {
			inFile[strings.ToUpper(method)+" "+path] = true
		}
	}
	described := map[string]bool{}
	for _, op := range Operations() {
		described[op.Method+" "+op.Path] = true
	}
	for key := range described {
		if !inFile[key] {
			t.Errorf("%s has a record but no entry in openapi.json: run go generate ./internal/api/... and commit the file", key)
		}
	}
	for key := range inFile {
		if !described[key] {
			t.Errorf("openapi.json describes %s, which has no record: run go generate ./internal/api/...", key)
		}
	}
}

// TestOperationsAreComplete checks that each described route has an operation
// ID, a summary and at least one answer, and that no two routes share an ID.
func TestOperationsAreComplete(t *testing.T) {
	ops := Operations()
	if len(ops) == 0 {
		t.Fatal("no route is described")
	}
	owner := map[string]string{}
	for _, op := range ops {
		key := op.Method + " " + op.Path
		if op.ID == "" {
			t.Errorf("%s has no operation ID", key)
		}
		if op.Summary == "" {
			t.Errorf("%s has no summary", key)
		}
		if other, dup := owner[op.ID]; dup {
			t.Errorf("the operation ID %s belongs to %s and to %s", op.ID, other, key)
		}
		owner[op.ID] = key
		if len(op.Answers) == 0 {
			t.Errorf("%s has no answer", key)
		}
	}
}

// TestEveryTopicHasAType holds EventTypes to the topics that apitypes declares.
// Each topic needs a data type, and no type may stand for a topic that does not
// exist.
func TestEveryTopicHasAType(t *testing.T) {
	topics := topicConstants(t, "apitypes")
	typed := EventTypes()
	for topic := range topics {
		if _, ok := typed[topic]; !ok {
			t.Errorf("the topic %s has no data type in EventTypes", topic)
		}
	}
	for topic := range typed {
		if !topics[topic] {
			t.Errorf("EventTypes names the topic %s, which apitypes does not declare", topic)
		}
	}
}

// topicConstants returns the values of the Topic constants of the package in
// dir. It reads the source, so that a new topic is seen without a list here.
func topicConstants(t *testing.T, dir string) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read the package %s: %v", dir, err)
	}
	out := map[string]bool{}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, ident := range vs.Names {
					if !strings.HasPrefix(ident.Name, "Topic") || i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						t.Fatalf("the topic constant %s in %s is not a string literal", ident.Name, name)
					}
					value, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatalf("unquote the topic constant %s: %v", ident.Name, err)
					}
					out[value] = true
				}
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("no topic constant was found, so the check proves nothing")
	}
	return out
}

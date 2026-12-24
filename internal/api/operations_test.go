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

// TestEveryRecordNamesARoute holds each record to a route of routes.go. It does
// not look for a route without a record: registeredRoutes calls routes, and
// routes panics at the first such route. That panic is the check. It is proved
// by TestARouteWithoutARecordPanics and pinned by TestRoutesEndByRequiringRecords.
func TestEveryRecordNamesARoute(t *testing.T) {
	registered := registeredRoutes()
	for pattern := range records {
		if _, ok := registered[pattern]; !ok {
			t.Errorf("the record of %s names no route of routes.go", pattern)
		}
	}
}

// TestARouteWithoutARecordPanics proves the check at start: requireRecords
// panics with the pattern of a route that has no record.
func TestARouteWithoutARecordPanics(t *testing.T) {
	const pattern = "GET /api/v1/test/without-a-record"
	var got any
	func() {
		defer func() { got = recover() }()
		requireRecords(map[string]access{pattern: open})
	}()
	msg, _ := got.(string)
	if !strings.Contains(msg, pattern) {
		t.Fatalf("requireRecords panicked with %v, want a panic that names %s", got, pattern)
	}
}

// TestRoutesEndByRequiringRecords pins the check at start: the last statement
// of routes() is the call of requireRecords. Without that call, a route with no
// record would start the server.
func TestRoutesEndByRequiringRecords(t *testing.T) {
	_, files := productFiles(t)
	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Name.Name != "routes" {
				continue
			}
			stmts := fn.Body.List
			if len(stmts) == 0 {
				t.Fatal("routes() is empty")
			}
			last, ok := stmts[len(stmts)-1].(*ast.ExprStmt)
			if !ok {
				t.Fatal("the last statement of routes() is not a call")
			}
			call, ok := last.X.(*ast.CallExpr)
			if !ok {
				t.Fatal("the last statement of routes() is not a call")
			}
			if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "requireRecords" {
				t.Fatal("the last statement of routes() must call requireRecords, so that a route without a record stops the server at start")
			}
			return
		}
	}
	t.Fatal("routes() was not found in the package, so the check proves nothing")
}

// TestOnlyRouteRegistersOnTheMux allows a call of Handle or HandleFunc on the
// mux only inside route(). A route that reaches the mux any other way has no
// record and no test. The workbench files are served by serveStatic, outside
// the mux, so no call here is needed for them.
func TestOnlyRouteRegistersOnTheMux(t *testing.T) {
	fset, files := productFiles(t)
	calls := 0
	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") {
					return true
				}
				recv, ok := sel.X.(*ast.SelectorExpr)
				if !ok || recv.Sel.Name != "mux" {
					return true
				}
				calls++
				if fn.Name.Name != "route" {
					t.Errorf("%s: %s registers a route on the mux outside route(); "+
						"register it with route() so that it needs a record",
						fset.Position(call.Pos()), fn.Name.Name)
				}
				return true
			})
		}
	}
	if calls == 0 {
		t.Fatal("no call on the mux was found, so the check proves nothing")
	}
}

// productFiles parses the non-test Go files of the package.
func productFiles(t *testing.T) (*token.FileSet, []*ast.File) {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read the package: %v", err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, file)
	}
	return fset, files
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

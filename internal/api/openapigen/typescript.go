package main

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
)

// apiPrefix is the start of every path. The client of the workbench adds it.
const apiPrefix = "/api/v1"

const routesHeader = `// The routes of the control API, by operation ID. The source is the Go package
// internal/api: routes.go and the records in operations_*.go. To change a
// route, change it there and run "go generate ./internal/api/...".
// A route that takes the admin token only is not here: a workbench has none.
`

// scriptTypes maps the type of a query parameter to its TypeScript type.
var scriptTypes = map[string]string{"string": "string", "boolean": "boolean", "integer": "number"}

// routesFile collects the parts of routes.gen.ts.
type routesFile struct {
	typesPath string
	names     map[string]bool
}

// buildRoutes returns web/src/api/routes.gen.ts for the routes.
func buildRoutes(ops []api.Operation) ([]byte, error) {
	f := &routesFile{typesPath: reflect.TypeFor[apitypes.ErrorBody]().PkgPath(), names: map[string]bool{}}
	sorted := slices.Clone(ops)
	slices.SortFunc(sorted, func(a, b api.Operation) int { return cmp.Compare(a.ID, b.ID) })
	var types, table strings.Builder
	for _, op := range sorted {
		if op.Access == "admin" {
			continue
		}
		path, ok := strings.CutPrefix(op.Path, apiPrefix)
		if !ok {
			return nil, fmt.Errorf("the path %s does not start with %s", op.Path, apiPrefix)
		}
		parts, err := f.parts(op)
		if err != nil {
			return nil, fmt.Errorf("type %s %s: %w", op.Method, op.Path, err)
		}
		fmt.Fprintf(&types, "  /** %s */\n  %s: { %s };\n", op.Summary, op.ID, strings.Join(parts, "; "))
		fmt.Fprintf(&table, "  %s: %s,\n", op.ID, strconv.Quote(op.Method+" "+path))
	}
	var out strings.Builder
	out.WriteString(routesHeader)
	out.WriteString("import type {\n")
	for _, name := range slices.Sorted(maps.Keys(f.names)) {
		fmt.Fprintf(&out, "  %s,\n", name)
	}
	out.WriteString("} from \"./types.gen\";\n\n")
	out.WriteString("/** A body whose named fields can be left out. */\n")
	out.WriteString("type Omissible<T, K extends keyof T> = Omit<T, K> & Partial<Pick<T, K>>;\n\n")
	out.WriteString("/** What each route takes and answers. */\nexport interface Operations {\n")
	out.WriteString(types.String())
	out.WriteString("}\n\n/** The method and the path under /api/v1 of each route. */\n")
	out.WriteString("export const routes: Readonly<Record<keyof Operations, string>> = {\n")
	out.WriteString(table.String())
	out.WriteString("};\n")
	return []byte(out.String()), nil
}

// parts returns the members of the entry of one route.
func (f *routesFile) parts(op api.Operation) ([]string, error) {
	var out []string
	if names := pathParam.FindAllStringSubmatch(op.Path, -1); len(names) > 0 {
		var fields []string
		for _, m := range names {
			if strings.HasSuffix(m[1], "...") {
				return nil, fmt.Errorf("the wildcard {%s} has no rule", m[1])
			}
			fields = append(fields, m[1]+": string")
		}
		out = append(out, "params: { "+strings.Join(fields, "; ")+" }")
	}
	if len(op.Query) > 0 {
		var fields []string
		mark := "?"
		for _, q := range op.Query {
			typ, ok := scriptTypes[q.Type]
			if !ok {
				return nil, fmt.Errorf("the query parameter %s has the type %q, which has no rule", q.Name, q.Type)
			}
			opt := "?"
			if q.Required {
				opt, mark = "", ""
			}
			fields = append(fields, q.Name+opt+": "+typ)
		}
		out = append(out, "query"+mark+": { "+strings.Join(fields, "; ")+" }")
	}
	if op.Body != nil {
		t := reflect.TypeOf(op.Body)
		name, err := f.wireName(t)
		if err != nil {
			return nil, err
		}
		omit, err := omissible(t)
		if err != nil {
			return nil, err
		}
		if len(omit) > 0 {
			name = "Omissible<" + name + ", " + strings.Join(omit, " | ") + ">"
		}
		opt := ""
		if op.BodyOptional {
			opt = "?"
		}
		out = append(out, "body"+opt+": "+name)
	}
	if op.Access == "open" {
		out = append(out, "auth: false")
	}
	answer, err := f.answer(op)
	if err != nil {
		return nil, err
	}
	return append(out, answer), nil
}

// answer returns the member that names the answer. A route whose success
// statuses have other types has no rule.
func (f *routesFile) answer(op api.Operation) (string, error) {
	if op.Stream != nil {
		// The workbench sends a stream by GET or by POST, and no other method has a rule.
		if op.Method != http.MethodGet && op.Method != http.MethodPost {
			return "", fmt.Errorf("the stream has the method %s, which has no rule", op.Method)
		}
		return "stream: true", nil
	}
	name := ""
	for _, status := range slices.Sorted(maps.Keys(op.Answers)) {
		got := "void"
		if want := op.Answers[status]; want != nil {
			n, err := f.wireName(reflect.TypeOf(want))
			if err != nil {
				return "", err
			}
			got = n
		}
		if name != "" && got != name {
			return "", fmt.Errorf("the answers have the types %s and %s", name, got)
		}
		name = got
	}
	if name == "" {
		return "", fmt.Errorf("the route has no answer")
	}
	return "answer: " + name, nil
}

// wireName returns the name of a wire type and adds it to the import.
func (f *routesFile) wireName(t reflect.Type) (string, error) {
	if t.Kind() != reflect.Struct || t.Name() == "" || t.PkgPath() != f.typesPath {
		return "", fmt.Errorf("the type %s is not a struct of the wire types", t)
	}
	f.names[t.Name()] = true
	return t.Name(), nil
}

// omissible returns the fields of a body that a request can leave out and
// that types.gen.ts requires. A field with omitempty is optional there.
func omissible(t reflect.Type) ([]string, error) {
	var out []string
	for i := range t.NumField() {
		field := t.Field(i)
		optional, err := markedOptional(field)
		if err != nil {
			return nil, err
		}
		if optional && !leftOut(field) {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			out = append(out, strconv.Quote(name))
		}
	}
	return out, nil
}

package apitypes

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// fitCodeTypes names the string types of the fit answers whose codes the web
// reads. Each one has its codes in the Go files of this package, and its
// generated constants in web/src/api/types.gen.ts.
var fitCodeTypes = []string{
	"FitLabel", "FitStatus", "FitLimitCode", "FitSource", "FitTermCode",
	"FitReason", "FitPlanUse", "FitBasis", "FitUnavailable", "FitNextStep",
}

// TestFitCodeSetsMatchTheGeneratedTypes checks that the codes of each fit type
// in the Go files are the codes of the same type in the generated TypeScript,
// both ways. A code that one side lacks fails the test.
func TestFitCodeSetsMatchTheGeneratedTypes(t *testing.T) {
	goCodes := goConstCodes(t, []string{"fit.go", "fit_route.go"})
	tsCodes := tsConstCodes(t, filepath.Join("..", "..", "..", "web", "src", "api", "types.gen.ts"))
	for _, name := range fitCodeTypes {
		want := goCodes[name]
		got := tsCodes[name]
		if len(want) == 0 {
			t.Errorf("the Go files have no codes of %s", name)
		}
		for code := range want {
			if !got[code] {
				t.Errorf("code %q of %s is missing from types.gen.ts", code, name)
			}
		}
		for code := range got {
			if !want[code] {
				t.Errorf("code %q of %s in types.gen.ts is missing from the Go files", code, name)
			}
		}
	}
}

// goConstCodes returns the string values of the typed constants of each type,
// read from the named files of this package. A duplicate value of one type fails
// the test.
func goConstCodes(t *testing.T, files []string) map[string]map[string]bool {
	t.Helper()
	out := map[string]map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				typ, ok := vs.Type.(*ast.Ident)
				if !ok || len(vs.Values) != 1 {
					continue
				}
				lit, ok := vs.Values[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				code, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("unquote %s: %v", lit.Value, err)
				}
				if out[typ.Name] == nil {
					out[typ.Name] = map[string]bool{}
				}
				if out[typ.Name][code] {
					t.Errorf("%s has the code %q twice", typ.Name, code)
				}
				out[typ.Name][code] = true
			}
		}
	}
	return out
}

// tsConstLine matches a generated constant: export const Name: Type = "value";
var tsConstLine = regexp.MustCompile(`^export const \w+: (\w+) = "([^"]*)";$`)

// tsConstCodes returns the values of the generated constants of each type.
func tsConstCodes(t *testing.T, path string) map[string]map[string]bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the generated types: %v", err)
	}
	out := map[string]map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		m := tsConstLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		if out[m[1]] == nil {
			out[m[1]] = map[string]bool{}
		}
		out[m[1]][m[2]] = true
	}
	return out
}

package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// controlPathText is in every path of the control API, and in no import path.
const controlPathText = "/api/v"

// controlPathsIn returns the place of each text of a Go file that holds a path
// of the control API. A comment is not a text. With a nil src the file is read
// from the disk.
func controlPathsIn(t *testing.T, name string, src any) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Errorf("%s: read a text: %v", fset.Position(lit.Pos()), err)
			return true
		}
		if strings.Contains(text, controlPathText) {
			found = append(found, fset.Position(lit.Pos()).String())
		}
		return true
	})
	return found
}

// TestNoCommandHoldsAPathOfTheControlAPI: a command calls a route through a
// method of the client. Only then does the test of the client compare the call
// with the API description.
func TestNoCommandHoldsAPathOfTheControlAPI(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		for _, place := range controlPathsIn(t, name, nil) {
			t.Errorf("%s holds a path of the control API. Call the route through a method of internal/api/client.", place)
		}
	}
	if checked == 0 {
		t.Fatal("no file was found, so the check proves nothing")
	}
}

func TestControlPathsInFindsATextAndNoComment(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"an argument", `package p; var _ = f("/api/v1/fleet")`, 1},
		{"a constant", `package p; const route = "/api/v1/models"`, 1},
		{"a raw text", "package p; var _ = `/api/v1/models`", 1},
		{"a path with an ID", `package p; var _ = "/api/v1/gateway/keys/" + id`, 1},
		{"a comment", "package p\n\n// The answer of GET /api/v1/fleet.\nvar _ = 1", 0},
		{"an import", `package p; import _ "example.com/internal/api/client"`, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := controlPathsIn(t, "example.go", tc.src); len(got) != tc.want {
				t.Errorf("places = %q, want %d", got, tc.want)
			}
		})
	}
}

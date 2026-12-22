package store

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// modulePrefix is the import path prefix of the packages of this module.
const modulePrefix = "github.com/bambash/spork/"

// typeDecl is one declaration of a named type, with the imports of its file
// and the file set that holds its position.
type typeDecl struct {
	spec    *ast.TypeSpec
	imports map[string]string // package name to import path
	fset    *token.FileSet
}

// goTypes holds the type declarations of the product code. The key is the
// folder and the name, as folder.Type. A name can have more than one
// declaration, because a _windows.go file and a _other.go file can repeat it.
type goTypes map[string][]typeDecl

// readTypes parses the non-test Go files of cmd and internal, all of them,
// including the files for another system, and collects the type declarations.
func readTypes(root string) (goTypes, error) {
	g := goTypes{}
	fset := token.NewFileSet()
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			file, err := parser.ParseFile(fset, p, src, parser.SkipObjectResolution)
			if err != nil {
				return fmt.Errorf("%s: %w", filepath.ToSlash(mustRel(root, p)), err)
			}
			folder := path.Dir(filepath.ToSlash(mustRel(root, p)))
			imports := importTable(file)
			for _, decl := range file.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok || gd.Tok != token.TYPE {
					continue
				}
				for _, spec := range gd.Specs {
					ts := spec.(*ast.TypeSpec)
					key := folder + "." + ts.Name.Name
					g[key] = append(g[key], typeDecl{spec: ts, imports: imports, fset: fset})
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return g, nil
}

// importTable maps the name of each import of file to its path. An import
// without an alias has the last part of its path as its name. A blank or dot
// import has no name.
func importTable(file *ast.File) map[string]string {
	names := map[string]string{}
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if name == "_" || name == "." {
			continue
		}
		names[name] = p
	}
	return names
}

// builtinTypes are the predeclared type names. A type of this list is a leaf.
var builtinTypes = map[string]bool{
	"any": true, "error": true, "bool": true, "string": true, "byte": true, "rune": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true, "uintptr": true,
	"float32": true, "float64": true, "complex64": true, "complex128": true,
}

// fieldWalk collects the fields that a type reaches. A type is visited once.
type fieldWalk struct {
	g     goTypes
	seen  map[string]bool
	lines map[string]bool
}

// fieldsOf returns one line for each field that the named type reaches, as
// folder.Type.Field and its type text. root is the key of the type. An
// embedded struct adds no line of its own: its fields are walked. A field
// that is unexported, or that has the tag json:"-", is skipped.
func (g goTypes) fieldsOf(root string) ([]string, error) {
	if _, ok := g[root]; !ok {
		return nil, fmt.Errorf("type %s is not declared in the product code", root)
	}
	w := &fieldWalk{g: g, seen: map[string]bool{}, lines: map[string]bool{}}
	if err := w.named(root); err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(w.lines)), nil
}

// scope is the folder and the imports of the file that holds a type.
type scope struct {
	folder  string
	imports map[string]string
	fset    *token.FileSet
	// params are the type parameters of the declaration that is walked. A
	// name of a parameter is not a type of the product code.
	params map[string]bool
}

// outsideTypes lists the types of packages outside this module that hold no
// field that can hold text. A key is the import path and the name, as
// path.Name. A type of another package that is not listed fails the guard.
var outsideTypes = map[string]bool{"time.Time": true, "time.Duration": true}

// named walks a declared type once. Every declaration of the name is walked.
// A name without a declaration is an error: the guard cannot list its fields.
func (w *fieldWalk) named(key string) error {
	if w.seen[key] {
		return nil
	}
	w.seen[key] = true
	if len(w.g[key]) == 0 {
		return fmt.Errorf("type %s cannot be resolved: the guard cannot list its fields", key)
	}
	for _, d := range w.g[key] {
		params := map[string]bool{}
		if d.spec.TypeParams != nil {
			for _, field := range d.spec.TypeParams.List {
				for _, name := range field.Names {
					params[name.Name] = true
				}
			}
		}
		sc := scope{folder: key[:strings.LastIndex(key, ".")], imports: d.imports, fset: d.fset, params: params}
		if err := w.expr(sc, key, d.spec.Type); err != nil {
			return err
		}
	}
	return nil
}

// expr walks a type expression. prefix names the struct that holds the
// fields of an anonymous struct: a named type of the product code is walked
// under its own key.
func (w *fieldWalk) expr(sc scope, prefix string, e ast.Expr) error {
	switch t := e.(type) {
	case *ast.ParenExpr:
		return w.expr(sc, prefix, t.X)
	case *ast.StarExpr:
		return w.expr(sc, prefix, t.X)
	case *ast.ArrayType:
		return w.expr(sc, prefix, t.Elt)
	case *ast.MapType:
		if err := w.expr(sc, prefix, t.Key); err != nil {
			return err
		}
		return w.expr(sc, prefix, t.Value)
	case *ast.Ident:
		if sc.params[t.Name] || builtinTypes[t.Name] {
			return nil
		}
		return w.named(sc.folder + "." + t.Name)
	case *ast.IndexExpr:
		// A generic type with one argument. The argument is walked too.
		if err := w.expr(sc, prefix, t.X); err != nil {
			return err
		}
		return w.expr(sc, prefix, t.Index)
	case *ast.IndexListExpr:
		// A generic type with several arguments.
		if err := w.expr(sc, prefix, t.X); err != nil {
			return err
		}
		for _, index := range t.Indices {
			if err := w.expr(sc, prefix, index); err != nil {
				return err
			}
		}
		return nil
	case *ast.InterfaceType:
		// An interface, such as any, holds no field that the guard can list.
		return nil
	case *ast.SelectorExpr:
		x, ok := t.X.(*ast.Ident)
		if !ok {
			return fmt.Errorf("the type %s cannot be listed: the guard cannot list its fields", callText(sc.fset, t))
		}
		p, ok := sc.imports[x.Name]
		if !ok {
			return fmt.Errorf("the type %s has an import that no import of its file gives: the guard cannot list its fields", callText(sc.fset, t))
		}
		if strings.HasPrefix(p, modulePrefix) {
			return w.named(strings.TrimPrefix(p, modulePrefix) + "." + t.Sel.Name)
		}
		if outsideTypes[p+"."+t.Sel.Name] {
			return nil
		}
		return fmt.Errorf("the type %s of another package is not listed in outsideTypes: the guard cannot list its fields", callText(sc.fset, t))
	default:
		return fmt.Errorf("the type %s cannot be listed: the guard cannot list its fields", callText(sc.fset, e))
	case *ast.StructType:
		for _, f := range t.Fields.List {
			if jsonHidden(f.Tag) {
				continue
			}
			if len(f.Names) == 0 {
				if err := w.expr(sc, prefix, f.Type); err != nil {
					return err
				}
				continue
			}
			for _, name := range f.Names {
				if !ast.IsExported(name.Name) {
					continue
				}
				field := prefix + "." + name.Name
				w.lines[field+" "+callText(sc.fset, f.Type)] = true
				if err := w.expr(sc, field, f.Type); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// jsonHidden reports whether a struct tag hides the field from JSON.
func jsonHidden(tag *ast.BasicLit) bool {
	if tag == nil {
		return false
	}
	s, err := strconv.Unquote(tag.Value)
	if err != nil {
		return false
	}
	return reflect.StructTag(s).Get("json") == "-"
}

// readPlainFields returns the lines of testdata/plain_fields.txt: each field
// that a plain file holds, without the blank lines and the comments.
func readPlainFields(file string) ([]string, error) {
	src, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, l := range strings.Split(string(src), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		lines = append(lines, l)
	}
	return lines, nil
}

// checkPlainFields compares the fields that the plain writers reach with the
// listed lines. missing holds each field without a line. stale holds each
// line that names no field. A writer with dataLocal, or with callers, reaches
// no type.
func checkPlainFields(root string, writers []plainWriter, listed []string) (missing, stale []string, err error) {
	g, err := readTypes(root)
	if err != nil {
		return nil, nil, err
	}
	computed := map[string]bool{}
	for _, w := range writers {
		if w.data == "" || w.data == dataLocal {
			continue
		}
		lines, err := g.fieldsOf(w.data)
		if err != nil {
			return nil, nil, fmt.Errorf("%s %s: %w", w.file, w.fn, err)
		}
		for _, l := range lines {
			computed[l] = true
		}
	}
	have := map[string]bool{}
	for _, l := range listed {
		have[l] = true
	}
	for _, l := range slices.Sorted(maps.Keys(computed)) {
		if !have[l] {
			missing = append(missing, l)
		}
	}
	for _, l := range listed {
		if !computed[l] {
			stale = append(stale, l)
		}
	}
	return missing, stale, nil
}

// callersOf returns each use of the plain function fn in the non-test files of
// the folder of file, in the order of the walk. A call gives its text, and a
// use as a value gives the bare name. Each use has the form `<file>
// <owner>: <text>`. The owner is the function that holds the use, or `var
// <name>` for a use in the value of a package variable. The function has to
// be a plain function; a method is not supported. The declaration of fn does
// not count.
func callersOf(root, file, fn string) ([]string, error) {
	dir := filepath.Join(root, filepath.FromSlash(path.Dir(file)))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		rel := path.Join(path.Dir(file), name)
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		// scan finds the calls of fn in n, and the uses of fn as a value. owner
		// names the declaration that holds n.
		scan := func(owner string, n ast.Node) {
			called := map[*ast.Ident]bool{}
			selected := map[*ast.Ident]bool{}
			ast.Inspect(n, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					selected[n.Sel] = true
				case *ast.CallExpr:
					if id, ok := n.Fun.(*ast.Ident); ok && id.Name == fn {
						called[id] = true
						out = append(out, fmt.Sprintf("%s %s: %s", rel, owner, callText(fset, n)))
					}
				}
				return true
			})
			ast.Inspect(n, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				if ok && id.Name == fn && !called[id] && !selected[id] {
					out = append(out, fmt.Sprintf("%s %s: %s", rel, owner, fn))
				}
				return true
			})
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Body != nil {
					scan(funcName(d), d.Body)
				}
			case *ast.GenDecl:
				// A package variable runs its value when the package starts, so
				// a value that calls fn is a caller too.
				if d.Tok != token.VAR {
					continue
				}
				for _, spec := range d.Specs {
					vs := spec.(*ast.ValueSpec)
					for i, value := range vs.Values {
						name := vs.Names[0].Name
						if i < len(vs.Names) {
							name = vs.Names[i].Name
						}
						scan("var "+name, value)
					}
				}
			}
		}
	}
	return out, nil
}

// callersAcross returns each use of the exported function name in the product
// files of the other packages that import importPath, as "file owner", in the
// order of the walk. A method is not searched: the guard looks for a call
// through the package name only.
func callersAcross(root, importPath, name string) ([]string, error) {
	var out []string
	err := walkProduct(root, func(rel string, fset *token.FileSet, file *ast.File) error {
		names, imported, err := importNames(fset, file, importPath, path.Base(importPath), "calls")
		if err != nil {
			return err
		}
		if !imported {
			return nil
		}
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			owner := funcName(fd)
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if x, ok := sel.X.(*ast.Ident); ok && names[x.Name] && sel.Sel.Name == name {
					out = append(out, rel+" "+owner)
				}
				return true
			})
		}
		return nil
	})
	return out, err
}

// checkPlainEntries checks the entries of the plain writers that take opaque
// bytes. An entry has exactly one of data and callers. A writer with callers
// must have exactly the listed callers in the product code.
func checkPlainEntries(root string, writers []plainWriter) []string {
	var msgs []string
	for _, w := range writers {
		hasData := w.data != ""
		hasCallers := len(w.callers) > 0
		switch {
		case hasData && hasCallers:
			msgs = append(msgs, fmt.Sprintf("plain writer has both a data type and callers: %s %s. Keep one.", w.file, w.fn))
		case !hasData && !hasCallers:
			msgs = append(msgs, fmt.Sprintf("plain writer has neither a data type nor callers: %s %s. Name the Go type that the file encodes, or its callers.", w.file, w.fn))
		case hasCallers:
			found, err := callersOf(root, w.file, w.fn)
			if err != nil {
				msgs = append(msgs, fmt.Sprintf("read the callers of %s %s: %v", w.file, w.fn, err))
				continue
			}
			if !slices.Equal(found, w.callers) {
				msgs = append(msgs, fmt.Sprintf("callers of %s %s differ from the list.\n\tfound: %q\n\tlist:  %q\nReview each caller, then change the entry in plainStoreWriters.", w.file, w.fn, found, w.callers))
			}
		}
	}
	return msgs
}

// TestEveryPlainFieldIsListed checks that the fields of the plain files in the
// product code agree with testdata/plain_fields.txt. A field without a line
// fails, and a line without a field fails.
func TestEveryPlainFieldIsListed(t *testing.T) {
	root := repoRoot(t)
	listed, err := readPlainFields(filepath.Join("testdata", "plain_fields.txt"))
	if err != nil {
		t.Fatalf("read the list of plain fields: %v", err)
	}
	g, err := readTypes(root)
	if err != nil {
		t.Fatalf("read the types of the product code: %v", err)
	}
	if lines, err := g.fieldsOf("internal/config.Config"); err != nil || len(lines) == 0 {
		t.Fatalf("the scan found no field of a known type: %v", err)
	}
	missing, stale, err := checkPlainFields(root, plainStoreWriters, listed)
	if err != nil {
		t.Fatalf("check the plain fields: %v", err)
	}
	for _, l := range missing {
		t.Errorf("plain field without a line: %s. A file that is not a secret file holds it. If it can hold a secret, write the file with store.WriteSecretJSON. Otherwise add the line to testdata/plain_fields.txt.", l)
	}
	for _, l := range stale {
		t.Errorf("plain_fields.txt has a line with no field: %s. Remove it.", l)
	}
}

// fieldCase is one planted type with the field lines that it must give.
type fieldCase struct {
	name   string
	src    string
	listed []string
	want   int // missing lines
}

// TestGuardSeesAFieldAddedToPlainData plants a data type in several shapes.
// Each new field gives one missing line. An unexported field, a field with
// json:"-" and an embedded struct with no field of its own give none.
func TestGuardSeesAFieldAddedToPlainData(t *testing.T) {
	hidden := "`json:\"-\"`"
	tests := []fieldCase{
		{"a field on the root", "package x\n\ntype Root struct{ A string }\n", nil, 1},
		{"a nested type", "package x\n\ntype Root struct{ N Nested }\n\ntype Nested struct{ B int }\n", nil, 2},
		{"a type of another package", "package x\n\nimport y \"github.com/bambash/spork/internal/y\"\n\ntype Root struct{ O y.Other }\n", nil, 2},
		{"a map value", "package x\n\ntype Root struct{ M map[string]Item }\n\ntype Item struct{ V int }\n", nil, 2},
		{"an embedded struct", "package x\n\ntype Root struct{ Base }\n\ntype Base struct{ X int }\n", nil, 1},
		{"a json hidden field", "package x\n\ntype Root struct{ A string " + hidden + " }\n", nil, 0},
		{"an unexported field", "package x\n\ntype Root struct{ a string }\n", nil, 0},
		{"a changed field type", "package x\n\ntype Root struct{ A string }\n", []string{"internal/x.Root.A int"}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := plantRepo(t, map[string]string{
				"internal/x/types.go": tt.src,
				"internal/y/other.go": "package y\n\ntype Other struct{ C int }\n",
			})
			writers := []plainWriter{{allowedWriter{"internal/x/save.go", "save", nil, "test fixture"}, "internal/x.Root", nil}}
			missing, stale, err := checkPlainFields(root, writers, tt.listed)
			if err != nil {
				t.Fatalf("check the plain fields: %v", err)
			}
			if len(missing) != tt.want {
				t.Errorf("missing lines = %d, want %d: %q", len(missing), tt.want, missing)
			}
			if tt.name == "a changed field type" && len(stale) != 1 {
				t.Errorf("stale lines = %d, want 1: %q", len(stale), stale)
			}
		})
	}
}

// TestPlainFieldsWalkEveryDeclaration checks that a type with a declaration
// for each system is walked in full: the fields of both declarations count.
func TestPlainFieldsWalkEveryDeclaration(t *testing.T) {
	root := plantRepo(t, map[string]string{
		"internal/x/a_windows.go": "package x\n\ntype Root struct{ A string }\n",
		"internal/x/a_other.go":   "package x\n\ntype Root struct{ B string }\n",
	})
	writers := []plainWriter{{allowedWriter{"internal/x/save.go", "save", nil, "test fixture"}, "internal/x.Root", nil}}
	missing, _, err := checkPlainFields(root, writers, nil)
	if err != nil {
		t.Fatalf("check the plain fields: %v", err)
	}
	if len(missing) != 2 {
		t.Errorf("missing lines = %d, want 2: %q", len(missing), missing)
	}
}

// TestCallersOfFindsAValueUse checks the callers scan on planted sources: a
// call, a use as a value, a call in a method, and a use in another folder that
// is not walked.
func TestCallersOfFindsAValueUse(t *testing.T) {
	src := "package x\n\nfunc write(data []byte) error { return nil }\n\nfunc (m *M) use(d []byte) {\n\t_ = write(d)\n}\n\nfunc (m *M) keep() {\n\tf := write\n\t_ = f\n}\n"
	root := plantRepo(t, map[string]string{
		"internal/x/x.go":     src,
		"internal/other/o.go": "package other\n\nfunc use() { _ = write() }\n",
	})
	got, err := callersOf(root, "internal/x/x.go", "write")
	if err != nil {
		t.Fatalf("callersOf: %v", err)
	}
	want := []string{"internal/x/x.go M.use: write(d)", "internal/x/x.go M.keep: write"}
	if !slices.Equal(got, want) {
		t.Errorf("callers = %q, want %q", got, want)
	}
}

// TestGuardWalksAGenericType checks that a generic type is walked with its
// arguments. The fields of the type and the fields of each argument count.
func TestGuardWalksAGenericType(t *testing.T) {
	const opt = "package x\n\ntype Opt[T any] struct{ V T }\n\ntype Item struct{ X int }\n"
	tests := []struct {
		name string
		src  string
		want int // missing lines
	}{
		{"one argument", opt + "\ntype Root struct{ O Opt[Item] }\n", 3},
		{"two arguments", "package x\n\ntype Pair[A any, B any] struct {\n\tFirst A\n\tSecond B\n}\n\n" +
			"type Item struct{ X int }\n\ntype Other struct{ Y int }\n\ntype Root struct{ P Pair[Item, Other] }\n", 5},
		{"a generic in a slice and in a map", opt + "\ntype Root struct {\n\tS []Opt[Item]\n\tM map[string]Opt[Item]\n}\n", 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := plantRepo(t, map[string]string{"internal/x/types.go": tt.src})
			writers := []plainWriter{{allowedWriter{"internal/x/save.go", "save", nil, "test fixture"}, "internal/x.Root", nil}}
			missing, _, err := checkPlainFields(root, writers, nil)
			if err != nil {
				t.Fatalf("check the plain fields: %v", err)
			}
			if len(missing) != tt.want {
				t.Errorf("missing lines = %d, want %d", len(missing), tt.want)
			}
		})
	}
}

// TestGuardFailsForATypeItCannotResolve checks that a field type which the
// guard cannot resolve is an error, and that a listed type of another package
// passes.
func TestGuardFailsForATypeItCannotResolve(t *testing.T) {
	tests := []struct {
		name    string
		field   string
		wantErr bool
	}{
		{"a name with no declaration", "M Missing", true},
		{"a type of a missing package of the module", "O y.Other", true},
		{"an import name that no import gives", "Z z.Other", true},
		{"a type of another module that is not in outsideTypes", "E ext.Thing", true},
		{"a function type", "F func()", true},
		{"a time type, which is in outsideTypes", "T time.Time", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "package x\n\nimport (\n\t\"time\"\n\ty \"github.com/bambash/spork/internal/y\"\n\text \"example.com/ext\"\n)\n\n" +
				"type Root struct{ " + tt.field + " }\n"
			root := plantRepo(t, map[string]string{"internal/x/types.go": src})
			writers := []plainWriter{{allowedWriter{"internal/x/save.go", "save", nil, "test fixture"}, "internal/x.Root", nil}}
			_, _, err := checkPlainFields(root, writers, nil)
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, want an error: %t", err, tt.wantErr)
			}
		})
	}
}

// TestCallersOfFindsAPackageVariable checks that a use in the value of a
// package variable counts as a caller. A variable that holds a function literal
// that calls the writer counts too. A list that does not name the caller fails.
func TestCallersOfFindsAPackageVariable(t *testing.T) {
	src := "package x\n\nfunc write(data []byte) error { return nil }\n\n" +
		"var keep = write\n\nvar run = func(d []byte) error {\n\treturn write(d)\n}\n"
	root := plantRepo(t, map[string]string{"internal/x/x.go": src})
	got, err := callersOf(root, "internal/x/x.go", "write")
	if err != nil {
		t.Fatalf("callersOf: %v", err)
	}
	want := []string{"internal/x/x.go var keep: write", "internal/x/x.go var run: write(d)"}
	if !slices.Equal(got, want) {
		t.Errorf("callers = %q, want %q", got, want)
	}
	writers := []plainWriter{{allowedWriter{"internal/x/x.go", "write", nil, "test fixture"}, "", []string{"internal/x/x.go var other: write"}}}
	if msgs := checkPlainEntries(root, writers); len(msgs) != 1 {
		t.Errorf("messages = %d, want 1: %q", len(msgs), msgs)
	}
}

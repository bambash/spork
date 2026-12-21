package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// rawWriter is a function of product code that calls an os function which
// creates or writes a file, with the call that it makes.
type rawWriter struct {
	pkg  string // the folder of the file, relative to the repository, with slashes
	fn   string // the function or method that holds the call; "" at package level
	call string // os.WriteFile, os.Create, os.CreateTemp or os.OpenFile
	line int
}

// rawWriteAllowed lists the functions that may write a file with an os call.
// Each entry has the reason that its file holds no secret. A new secret is
// written with WriteSecretFile or WriteSecretJSON, and a function that is not
// on this list fails the guard. Remove an entry when its function no longer
// writes with an os call.
var rawWriteAllowed = []allowedWriter{
	{"internal/cli", "newDemoHome", "the marker file of the demo holds a fixed text"},
	{"internal/daemon", "rotatingWriter.open", "the log file of the daemon holds log lines, and the daemon logs no secret"},
	{"internal/doctor", "homeWritable", "the write probe of Doctor holds a fixed text and is removed at once"},
	{"internal/engine/fake", "WriteInstall", "the marker file of the fake engine holds a version marker"},
	{"internal/enginemgr", "work.place", "the marker file of an engine install holds the id of its job"},
	{"internal/enginemgr", "copyFile", "the copy step of an engine install copies a program, not a secret"},
	{"internal/fetch", "transfer.open", "the part file of a download holds bytes from the hub, not a secret"},
	{"internal/fetch", "transfer.startOver", "the part file of a download holds bytes from the hub, not a secret"},
	{"internal/prep", "Service.checkLinks", "the empty marker file of prep has no content"},
	{"internal/proc", "openStdio", "opens the null device, and the output log of a started process holds what the program prints"},
	{"internal/proc", "openLog", "the output log of a started process holds what the program prints"},
	{"internal/proc", "openFresh", "the output file of a started process holds what the program prints"},
}

// allowedWriter is one entry of rawWriteAllowed.
type allowedWriter struct {
	pkg, fn, reason string
}

// TestNoFileIsCreatedOutsideStore fails when product code under cmd and
// internal writes a file with an os call that is not on rawWriteAllowed. A
// secret that is written by a raw call has no private access list on
// Windows, and no owner-only mode on other systems.
//
// The guard reads the source. It cannot tell a secret by its content, so the
// review checks that a new secret uses WriteSecretFile or WriteSecretJSON.
func TestNoFileIsCreatedOutsideStore(t *testing.T) {
	root := repoRoot(t)
	writers, err := productWriters(root)
	if err != nil {
		t.Fatalf("scan the product code: %v", err)
	}
	if len(writers) == 0 {
		t.Fatal("the scan found no writer at all: the guard looks at the wrong folder")
	}
	for _, msg := range checkRawWriters(writers, rawWriteAllowed) {
		t.Error(msg)
	}
}

// repoRoot returns the root of the repository: the folder that holds go.mod,
// two levels above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("find the repository: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("find the repository: no go.mod in %s", root)
	}
	return root
}

// productWriters scans the Go files of cmd and internal, except tests, the
// store package itself and the winsys package, and returns each raw write.
// store and winsys hold the one write that may create a secret file.
func productWriters(root string) ([]rawWriter, error) {
	var writers []rawWriter
	fset := token.NewFileSet()
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				rel := filepath.ToSlash(mustRel(root, path))
				if rel == "internal/store" || rel == "internal/winsys" || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			pkg := filepath.ToSlash(filepath.Dir(mustRel(root, path)))
			for _, w := range rawWritesIn(fset, file) {
				w.pkg = pkg
				writers = append(writers, w)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return writers, nil
}

func mustRel(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}

// rawWritesIn returns the calls in file that create or write a file with an
// os function. The import name of os counts, also when the file renames it.
func rawWritesIn(fset *token.FileSet, file *ast.File) []rawWriter {
	osName := ""
	for _, imp := range file.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err != nil || p != "os" {
			continue
		}
		osName = "os"
		if imp.Name != nil {
			osName = imp.Name.Name
		}
	}
	if osName == "" {
		return nil
	}
	var out []rawWriter
	for _, decl := range file.Decls {
		fn := ""
		if f, ok := decl.(*ast.FuncDecl); ok {
			fn = funcName(f)
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			x, ok := sel.X.(*ast.Ident)
			if !ok || x.Name != osName {
				return true
			}
			name := sel.Sel.Name
			writes := false
			switch name {
			case "WriteFile", "Create", "CreateTemp":
				writes = true
			case "OpenFile":
				writes = len(call.Args) >= 2 && flagWrites(call.Args[1], osName)
			}
			if writes {
				out = append(out, rawWriter{
					fn:   fn,
					call: osName + "." + name,
					line: fset.Position(call.Pos()).Line,
				})
			}
			return true
		})
	}
	return out
}

// funcName names a function, or a method as Type.method.
func funcName(f *ast.FuncDecl) string {
	if f.Recv == nil || len(f.Recv.List) == 0 {
		return f.Name.Name
	}
	t := f.Recv.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name + "." + f.Name.Name
	}
	return f.Name.Name
}

// flagWrites reports whether an os.OpenFile flag expression can write. Only a
// flag made of os.O_RDONLY alone reads. Any other form counts as a write.
func flagWrites(flag ast.Expr, osName string) bool {
	switch e := flag.(type) {
	case *ast.BinaryExpr:
		return flagWrites(e.X, osName) || flagWrites(e.Y, osName)
	case *ast.ParenExpr:
		return flagWrites(e.X, osName)
	case *ast.SelectorExpr:
		x, ok := e.X.(*ast.Ident)
		reads := ok && x.Name == osName && e.Sel.Name == "O_RDONLY"
		return !reads
	case *ast.BasicLit:
		return e.Value != "0"
	default:
		return true
	}
}

// checkRawWriters returns a message for each raw write that no entry of
// allowed covers, and for each entry that covers no raw write.
func checkRawWriters(writers []rawWriter, allowed []allowedWriter) []string {
	var msgs []string
	used := make([]bool, len(allowed))
	for _, w := range writers {
		i := slices.IndexFunc(allowed, func(a allowedWriter) bool {
			return a.pkg == w.pkg && a.fn == w.fn
		})
		if i >= 0 {
			used[i] = true
			continue
		}
		msgs = append(msgs, "raw file write outside the store: "+w.pkg+" "+w.fn+" calls "+w.call+
			". Write a secret with store.WriteSecretFile or store.WriteSecretJSON. Any other file needs an entry in rawWriteAllowed, with its reason.")
	}
	for i, a := range allowed {
		if !used[i] {
			msgs = append(msgs, "rawWriteAllowed entry has no raw write: "+a.pkg+" "+a.fn+". Remove the entry.")
		}
	}
	return msgs
}

// TestRawWriteDetection checks the scanner with planted sources. A planted
// write in a function that is not on the list must fail the guard.
func TestRawWriteDetection(t *testing.T) {
	const header = "package p\n\nimport \"os\"\n\n"
	tests := []struct {
		name string
		src  string
		want []string // the calls the scanner must find, as pkg:func:call
	}{
		{"WriteFile", header + "func key() { _ = os.WriteFile(\"k\", nil, 0o600) }\n", []string{"key:os.WriteFile"}},
		{"Create", header + "func key() { f, _ := os.Create(\"k\"); _ = f }\n", []string{"key:os.Create"}},
		{"CreateTemp", header + "func key() { f, _ := os.CreateTemp(\"d\", \"x\"); _ = f }\n", []string{"key:os.CreateTemp"}},
		{"OpenFile write", header + "func key() { f, _ := os.OpenFile(\"k\", os.O_WRONLY|os.O_CREATE, 0o600); _ = f }\n", []string{"key:os.OpenFile"}},
		{"OpenFile with a variable flag", header + "func key(fl int) { f, _ := os.OpenFile(\"k\", fl, 0o600); _ = f }\n", []string{"key:os.OpenFile"}},
		{"OpenFile read only", header + "func key() { f, _ := os.OpenFile(\"k\", os.O_RDONLY, 0); _ = f }\n", nil},
		{"ReadFile", header + "func key() { _, _ = os.ReadFile(\"k\") }\n", nil},
		{"method", header + "type s struct{}\n\nfunc (s *s) key() { _ = os.WriteFile(\"k\", nil, 0o600) }\n", []string{"s.key:os.WriteFile"}},
		{"renamed import", "package p\n\nimport o \"os\"\n\nfunc key() { _ = o.WriteFile(\"k\", nil, 0o600) }\n", []string{"key:o.WriteFile"}},
		{"not os", "package p\n\ntype fake struct{}\n\nfunc (fake) WriteFile(string, []byte, int) error { return nil }\n\nfunc key() { _ = fake{}.WriteFile(\"k\", nil, 0) }\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, err := parser.ParseFile(token.NewFileSet(), "p.go", tt.src, 0)
			if err != nil {
				t.Fatalf("parse the fixture: %v", err)
			}
			got := rawWritesIn(token.NewFileSet(), file)
			var keys []string
			for _, w := range got {
				keys = append(keys, w.fn+":"+w.call)
			}
			if !slices.Equal(keys, tt.want) {
				t.Errorf("writes = %q, want %q", keys, tt.want)
			}
		})
	}
}

// TestRawWriteGuardFailsOnAPlantedWrite runs the guard's check on a planted
// write in a package that has no entry. It must report the write, and it
// must accept the same write when its function is on the list.
func TestRawWriteGuardFailsOnAPlantedWrite(t *testing.T) {
	planted := rawWriter{pkg: "internal/newfeature", fn: "saveToken", call: "os.WriteFile"}
	if msgs := checkRawWriters([]rawWriter{planted}, rawWriteAllowed); len(msgs) == 0 {
		t.Fatal("a planted raw write outside the list passed the guard")
	} else if !strings.Contains(msgs[0], "internal/newfeature saveToken") {
		t.Errorf("the message does not name the function: %q", msgs[0])
	}
	allowed := []allowedWriter{{"internal/newfeature", "saveToken", "test fixture"}}
	if msgs := checkRawWriters([]rawWriter{planted}, allowed); len(msgs) != 0 {
		t.Errorf("a listed write was reported: %q", msgs)
	}
	if msgs := checkRawWriters(nil, allowed); len(msgs) != 1 {
		t.Errorf("an entry with no raw write was not reported: %q", msgs)
	}
}

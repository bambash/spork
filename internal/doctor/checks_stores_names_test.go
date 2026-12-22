package doctor

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// stateDirUseReasons names each use of StateDir that is not a join with a file
// name. The key is the file and the function, as the scan names them. A use
// that is not in this map is a problem, so a new use needs a reason here.
var stateDirUseReasons = map[string]string{
	"internal/daemon/daemon.go removeStaleTemp":   "removes the temporary files that a crash left, so it names no store",
	"internal/fleet/state.go Manager.hasSetAside": "lists the folder to see whether a file was set aside, so it names no store",
}

// skippedStateDirs are the folders that the scan does not read. internal/config
// defines the folder, and internal/doctor holds the copy that the test checks.
var skippedStateDirs = []string{"internal/config", "internal/doctor"}

// scanFile is one file of a product package, with its imports of Spork
// packages. The import names are the alias, or the last part of the path.
type scanFile struct {
	rel     string
	ast     *ast.File
	imports map[string]string
}

// scanPkg is one product package: its constants with a string value, and its
// files.
type scanPkg struct {
	rel    string
	files  []*scanFile
	consts map[string]string
}

// fieldUse is a composite literal of a Spork type that sets a field to the state
// folder, such as gateway.KeysOptions{Dir: layout.StateDir()}.
type fieldUse struct {
	typeRel string
	field   string
	loc     string
}

// scanner reads the product source with go/parser. It needs no type information
// and imports no package of Spork, so it breaks no layer rule.
type scanner struct {
	root    string
	module  string
	pkgs    map[string]*scanPkg
	names   map[string][]string
	used    map[string]bool
	problem []string
}

// scanStateFiles returns the file names that the product joins to the state
// folder, with the location of each join. It returns the problems of the scan
// and the reasons that were used.
func scanStateFiles(root string) (*scanner, error) {
	mod, err := modulePath(root)
	if err != nil {
		return nil, err
	}
	s := &scanner{root: root, module: mod, pkgs: map[string]*scanPkg{}, names: map[string][]string{}, used: map[string]bool{}}
	rels, err := productFolders(root)
	if err != nil {
		return nil, err
	}
	for _, rel := range rels {
		p, err := s.load(rel)
		if err != nil {
			return nil, err
		}
		s.scanPackage(p)
	}
	sort.Strings(s.problem)
	return s, nil
}

// stateFileNames returns the names of the state folder that the product joins,
// each with the locations of its joins, and the problems of the scan.
func stateFileNames(root string) (map[string][]string, []string, error) {
	s, err := scanStateFiles(root)
	if err != nil {
		return nil, nil, err
	}
	return s.names, s.problem, nil
}

// modulePath returns the module path of the repository in root.
func modulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if mod, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(mod), nil
		}
	}
	return "", errors.New("go.mod has no module line")
}

// productFolders returns the folders under cmd and internal that hold a Go file
// of the product, in order, without the skipped folders.
func productFolders(root string) ([]string, error) {
	var rels []string
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			for _, skip := range skippedStateDirs {
				if rel == skip {
					return filepath.SkipDir
				}
			}
			if hasProductGo(p) {
				rels = append(rels, rel)
			}
			return nil
		})
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(rels)
	return rels, nil
}

// hasProductGo reports whether a folder holds a Go file that is not a test.
func hasProductGo(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if isProductGo(e) {
			return true
		}
	}
	return false
}

// isProductGo reports whether a folder entry is a Go file that is not a test.
func isProductGo(e fs.DirEntry) bool {
	name := e.Name()
	return !e.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
}

// load parses a product package, once.
func (s *scanner) load(rel string) (*scanPkg, error) {
	if p, ok := s.pkgs[rel]; ok {
		return p, nil
	}
	dir := filepath.Join(s.root, filepath.FromSlash(rel))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", rel, err)
	}
	p := &scanPkg{rel: rel, consts: map[string]string{}}
	fset := token.NewFileSet()
	for _, e := range entries {
		if !isProductGo(e) {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			return nil, fmt.Errorf("parse %s/%s: %w", rel, e.Name(), err)
		}
		p.files = append(p.files, &scanFile{rel: rel + "/" + e.Name(), ast: f, imports: s.imports(f)})
		collectConsts(f, p.consts)
	}
	s.pkgs[rel] = p
	return p, nil
}

// imports returns the Spork packages of a file, by the name that the file uses.
func (s *scanner) imports(f *ast.File) map[string]string {
	out := map[string]string{}
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || !strings.HasPrefix(path, s.module+"/") {
			continue
		}
		rel := strings.TrimPrefix(path, s.module+"/")
		name := rel[strings.LastIndex(rel, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		out[name] = rel
	}
	return out
}

// collectConsts adds the constants of a file that have a string literal value.
func collectConsts(f *ast.File, consts map[string]string) {
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, id := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if v, err := strconv.Unquote(lit.Value); err == nil {
						consts[id.Name] = v
					}
				}
			}
		}
	}
}

// resolve returns the value of a file name: a string literal, a constant of the
// package, or a constant of a Spork package that the file imports.
func (s *scanner) resolve(p *scanPkg, f *scanFile, e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(x.Value)
		return v, err == nil
	case *ast.Ident:
		v, ok := p.consts[x.Name]
		return v, ok
	case *ast.SelectorExpr:
		alias, ok := x.X.(*ast.Ident)
		if !ok {
			return "", false
		}
		rel, ok := f.imports[alias.Name]
		if !ok {
			return "", false
		}
		other, err := s.load(rel)
		if err != nil {
			return "", false
		}
		v, ok := other.consts[x.Sel.Name]
		return v, ok
	}
	return "", false
}

// walk calls visit for each node of the file, with the location of its
// declaration: the file and the function, such as "internal/x/y.go Type.Method".
func (f *scanFile) walk(visit func(loc string, n ast.Node) bool) {
	for _, decl := range f.ast.Decls {
		fn := "package level"
		if fd, ok := decl.(*ast.FuncDecl); ok {
			fn = funcName(fd)
		}
		loc := f.rel + " " + fn
		ast.Inspect(decl, func(n ast.Node) bool { return visit(loc, n) })
	}
}

// funcName returns the name of a function, with its receiver type for a method.
func funcName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	return recvName(fd.Recv.List[0].Type) + "." + fd.Name.Name
}

// recvName returns the name of a receiver type, without its pointer or type
// arguments.
func recvName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return recvName(x.X)
	case *ast.IndexExpr:
		return recvName(x.X)
	case *ast.IndexListExpr:
		return recvName(x.X)
	case *ast.Ident:
		return x.Name
	}
	return ""
}

// stateDirCall returns the call when e is x.StateDir().
func stateDirCall(e ast.Expr) (*ast.CallExpr, bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return call, ok && sel.Sel.Name == "StateDir"
}

// filepathJoin reports whether the call is filepath.Join with at least two
// arguments.
func filepathJoin(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || len(call.Args) < 2 {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "filepath" && sel.Sel.Name == "Join"
}

// scanPackage records the joins of one package. A join of StateDir with a name
// adds the name. Every other call of StateDir must be in stateDirUseReasons.
func (s *scanner) scanPackage(p *scanPkg) {
	for _, f := range p.files {
		all := map[*ast.CallExpr]string{}
		handled := map[*ast.CallExpr]bool{}
		var fields []fieldUse
		f.walk(func(loc string, n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if call, ok := stateDirCall(x); ok {
					all[call] = loc
				}
				if !filepathJoin(x) {
					return true
				}
				call, ok := stateDirCall(x.Args[0])
				if !ok {
					return true
				}
				handled[call] = true
				if name, ok := s.resolve(p, f, x.Args[1]); ok && name != "" {
					s.names[name] = append(s.names[name], loc)
				} else {
					s.problem = append(s.problem, loc+": the name of the state file is not a literal or a constant")
				}
			case *ast.CompositeLit:
				sel, ok := x.Type.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				alias, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				typeRel, ok := f.imports[alias.Name]
				if !ok {
					return true
				}
				for _, elt := range x.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					if call, ok := stateDirCall(kv.Value); ok {
						handled[call] = true
						fields = append(fields, fieldUse{typeRel: typeRel, field: key.Name, loc: loc})
					}
				}
			}
			return true
		})
		for call, loc := range all {
			if handled[call] {
				continue
			}
			if _, ok := stateDirUseReasons[loc]; ok {
				s.used[loc] = true
				continue
			}
			s.problem = append(s.problem, loc+": it calls StateDir, and the call is not a join with a file name")
		}
		for _, fu := range fields {
			s.fieldNames(fu)
		}
	}
}

// fieldNames finds the joins of a field in the package of its type. Each join
// of the field with a name adds the name. A field with no join is a problem.
func (s *scanner) fieldNames(fu fieldUse) {
	q, err := s.load(fu.typeRel)
	if err != nil {
		s.problem = append(s.problem, fu.loc+": "+err.Error())
		return
	}
	found := false
	for _, f := range q.files {
		f.walk(func(loc string, n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !filepathJoin(call) {
				return true
			}
			sel, ok := call.Args[0].(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != fu.field {
				return true
			}
			found = true
			if name, ok := s.resolve(q, f, call.Args[1]); ok && name != "" {
				s.names[name] = append(s.names[name], loc)
			} else {
				s.problem = append(s.problem, loc+": the name of the state file is not a literal or a constant")
			}
			return true
		})
	}
	if !found {
		s.problem = append(s.problem, fmt.Sprintf("%s: no join of the field %s in %s finds a state file", fu.loc, fu.field, fu.typeRel))
	}
}

// TestTheDoctorReadsEveryStateFile proves that storeStateNames holds the names
// that the product joins to the state folder, in both directions. The names of
// the source are found by the scan; the list is not read from the packages.
func TestTheDoctorReadsEveryStateFile(t *testing.T) {
	s, err := scanStateFiles(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range s.problem {
		t.Error(p)
	}
	for loc := range stateDirUseReasons {
		if !s.used[loc] {
			t.Errorf("stateDirUseReasons holds %s, and no call of StateDir is in it. Remove the entry.", loc)
		}
	}

	expect := map[string]bool{fleetStateName: true}
	for _, n := range storeStateNames {
		expect[n] = true
	}
	got := map[string]bool{journalName: true}
	for n := range s.names {
		got[n] = true
	}
	for n := range got {
		if !expect[n] {
			t.Errorf("the state file %s of %s is not in storeStateNames. Add it, so that the check reads it.", n, s.names[n][0])
		}
	}
	for n := range expect {
		if !got[n] {
			t.Errorf("storeStateNames holds %s, and no package joins that name to the state folder. Follow the new name.", n)
		}
	}
}

// TestTheDoctorKnowsTheNamesOfTheUsageDays proves that the usage history names
// its days as the check reads them.
func TestTheDoctorKnowsTheNamesOfTheUsageDays(t *testing.T) {
	s, err := scanStateFiles(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.load("internal/usage")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, got, want string }{
		{"filePrefix", p.consts["filePrefix"], usageDayPrefix},
		{"fileSuffix", p.consts["fileSuffix"], usageDaySuffix},
		{"dayLayout", p.consts["dayLayout"], usageDayLayout},
	} {
		if c.got != c.want {
			t.Errorf("internal/usage %s = %q, the check reads %q", c.name, c.got, c.want)
		}
	}
}

// TestTheScanSeesARenamedStateFile plants a small repository and checks each
// kind of join that the scan follows, and the two uses that it refuses.
func TestTheScanSeesARenamedStateFile(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.test/repo\n\ngo 1.26\n",
		"internal/alpha/alpha.go": `package alpha

import (
	"path/filepath"

	bt "example.test/repo/internal/beta"
)

const kept = "kept.json"

const renamedFile = "renamed.json"

type stateDirer interface{ StateDir() string }

func literal(l stateDirer) { _ = filepath.Join(l.StateDir(), "literal.json") }

func constant(l stateDirer) { _ = filepath.Join(l.StateDir(), kept) }

func renamed(l stateDirer) { _ = filepath.Join(l.StateDir(), renamedFile) }

func aliased(l stateDirer) { _ = filepath.Join(l.StateDir(), bt.Name) }

func options(l stateDirer) bt.Store { return bt.Store{Dir: l.StateDir()} }

func variable(l stateDirer) {
	name := "variable.json"
	_ = filepath.Join(l.StateDir(), name)
}

func held(l stateDirer) {
	dir := l.StateDir()
	_ = dir
}
`,
		"internal/beta/beta.go": `package beta

import "path/filepath"

const Name = "beta.json"

type Store struct{ Dir string }

func (s Store) open() string { return filepath.Join(s.Dir, "store-file.json") }
`,
	}
	for rel, text := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	names, problems, err := stateFileNames(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for n := range names {
		got = append(got, n)
	}
	sort.Strings(got)
	want := []string{"beta.json", "kept.json", "literal.json", "renamed.json", "store-file.json"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("names = %v, want %v", got, want)
	}
	if len(problems) != 2 {
		t.Errorf("problems = %q, want the variable name and the held folder", problems)
	}
	for _, p := range problems {
		if !strings.Contains(p, "alpha.go variable") && !strings.Contains(p, "alpha.go held") {
			t.Errorf("unexpected problem %q", p)
		}
	}
}

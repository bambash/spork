package store

import (
	"fmt"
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

// TestNoFileIsCreatedOutsideStore fails when product code under cmd and
// internal creates or writes a file outside the list rawWriteAllowed. It
// looks at the source of every non-test Go file: a call or a function value
// of os.WriteFile, os.Create, os.CreateTemp and os.OpenFile with a write
// flag, and a method of any receiver with the names OpenFile (write flag),
// Create, WriteFile, Mkdir and MkdirAll in a file that imports os (so the
// methods of *os.Root are found). The folders internal/store and
// internal/winsys are exempt: they are the write layer.
//
// It does not cover calls of syscall or golang.org/x/sys, writes through a
// package that is not os, or a write that a function reaches through a
// value of another package. It does not cover os.Rename or os.Link: they
// move or link an entry and create no content, so the create that made the
// file is the call that the guard sees. The guard reads the source, so it
// cannot tell a secret by its content. TestEverySecretFileUsesTheNamedWrite
// checks the writes that go through store.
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

// rawWriter is one call or function value in product code that creates or
// writes a file. file is relative to the repository, with slashes.
type rawWriter struct {
	file string
	fn   string // the function or method that holds the call; "" at package level
	call string // for example os.Create, or method Create
	line int
}

// allowedWriter is one entry of rawWriteAllowed. Count is the number of raw
// writes in the function: a write that is added to it fails the guard until
// the entry is changed.
type allowedWriter struct {
	file, fn string
	count    int
	reason   string
}

// rawWriteAllowed lists the functions that write a file outside store. Each
// entry has the reason that its file holds no secret. A secret is written
// with WriteSecretFile or WriteSecretJSON.
var rawWriteAllowed = []allowedWriter{
	{"internal/cli/demo.go", "newDemoHome", 1, "the marker file of the demo holds a fixed text"},
	{"internal/daemon/logging.go", "rotatingWriter.open", 1, "the log file of the daemon holds log lines, and the daemon logs no secret"},
	{"internal/doctor/checks.go", "homeWritable", 1, "the write probe of Doctor holds a fixed text and is removed at once"},
	{"internal/engine/fake/install.go", "WriteInstall", 1, "the marker file of the fake engine holds a version marker"},
	{"internal/enginemgr/install_steps.go", "work.place", 1, "the marker file of an engine install holds the id of its job"},
	{"internal/enginemgr/install_steps.go", "copyFile", 1, "the copy step of an engine install copies a program, not a secret"},
	{"internal/fetch/download.go", "transfer.open", 1, "the part file of a download holds bytes from the hub, not a secret"},
	{"internal/fetch/download.go", "transfer.startOver", 1, "the part file of a download holds bytes from the hub, not a secret"},
	{"internal/fetch/zip.go", "writeEntries", 1, "the archive extractor makes the folders of an archive through an os.Root under the download folder, and a folder holds no secret"},
	{"internal/fetch/zip.go", "writeEntry", 1, "the archive extractor writes a file of an archive through an os.Root under the download folder, and an archive holds no secret that Spork writes"},
	{"internal/daemon/gatewayhost.go", "gatewayHost.CreateKey", 1, "calls Create of the gateway key store, which writes through store with the named secret write; the name matches the method rule, and the call is not an os.Root write"},
	{"internal/prep/service.go", "Service.checkLinks", 1, "the empty marker file of prep has no content"},
	{"internal/proc/start.go", "openStdio", 1, "opens the null device, and the output log of a started process holds what the program prints"},
	{"internal/proc/start.go", "openLog", 1, "the output log of a started process holds what the program prints"},
	{"internal/proc/start.go", "openFresh", 1, "the output file of a started process holds what the program prints"},
}

// secretWriters lists the functions that write a secret or private text. Each
// must use WriteSecretFile or WriteSecretJSON.
var secretWriters = []allowedWriter{
	{"internal/api/auth.go", "createToken", 1, "the admin token"},
	{"internal/api/password/password.go", "Write", 1, "the salted hash of the workbench password"},
	{"internal/api/sessions.go", "sessionList.save", 1, "the digests of the session tokens"},
	{"internal/chats/chats.go", "Store.writeLocked", 1, "the text of a conversation"},
	{"internal/doctor/journal.go", "journal.save", 1, "the undo journal holds the record of an access list, which holds SIDs"},
	{"internal/engine/launch.go", "writeFile", 1, "the key file of an engine start"},
	{"internal/fleet/reattach.go", "writeFleetKey", 1, "the engine key that the fleet keeps"},
	{"internal/gateway/keys.go", "Keys.save", 1, "the salted hashes of the gateway keys"},
	{"internal/integrations/service.go", "Service.Apply", 1, "the settings of another program, with a gateway key"},
	{"internal/integrations/service.go", "Service.Undo", 1, "the settings of another program, which can hold a key"},
	{"internal/integrations/service.go", "Service.putBack", 1, "the settings of another program, which can hold a key"},
	{"internal/integrations/service.go", "Service.writeBackup", 1, "a copy of the settings of another program, which can hold a key"},
	{"internal/tlscert/tlscert.go", "Authority.issueLeaf", 1, "the private key of the workbench certificate"},
	{"internal/tlscert/tlscert.go", "authorityOf", 1, "the private key of the certificate authority"},
}

// plainStoreWriters lists the functions that write a file through store
// without the named secret write. Each entry has the reason that its file
// holds no secret.
var plainStoreWriters = []allowedWriter{
	{"internal/api/client/runinfo.go", "WriteRunInfo", 1, "the run file holds the process ID, the addresses and the version of the daemon"},
	{"internal/api/client/stoprecord.go", "WriteStopRecord", 1, "the stop record says how a stop went"},
	{"internal/api/setup.go", "setupStore.save", 1, "the setup file holds the choices of the setup page"},
	{"internal/bench/store.go", "Service.save", 1, "a benchmark holds numbers and names, and no prompt or reply"},
	{"internal/cli/cert.go", "runCertExport", 1, "the exported certificate is public"},
	{"internal/config/file.go", "write", 1, "the config file holds settings and no secret"},
	{"internal/engine/launch.go", "writeFile", 1, "a plain file of a plan holds no secret: WriteFiles sends a secret to the named write"},
	{"internal/enginemgr/store.go", "Store.writeLocked", 1, "the engine records hold folders, versions and checksums"},
	{"internal/enginemgr/uv.go", "Installer.ensureUV", 1, "the record of uv holds a version and checksums"},
	{"internal/fetch/download.go", "transfer.saveState", 1, "the state of a download holds the address without its query, and a digest of the full address"},
	{"internal/fetch/feed.go", "Client.writeFeedCache", 1, "the feed cache holds public release data"},
	{"internal/fleet/factsfile.go", "openSavedFacts", 1, "the facts of a model hold no secret"},
	{"internal/fleet/saved.go", "openSavedSettings", 1, "the saved launch settings hold option values, and an adapter manages its key option itself"},
	{"internal/fleet/state.go", "Manager.save", 1, "the state of the fleet holds paths of key files and masked command lines, and no key"},
	{"internal/gateway/keys.go", "Keys.touch", 1, "the last uses hold key IDs and times"},
	{"internal/hub/download.go", "Downloads.downloadFile", 1, "an empty file of a model has no content"},
	{"internal/hub/download.go", "Downloads.saveLocked", 1, "the download jobs hold repositories and progress, and no token"},
	{"internal/hub/download_folder.go", "writeRecord", 1, "the record of a download holds file names and checksums"},
	{"internal/integrations/journal.go", "journal.save", 1, "the integrations journal holds the ID and the name of a key, and never its value"},
	{"internal/models/storage_use.go", "UseLog.writeLocked", 1, "the use log holds model IDs and times"},
	{"internal/notify/notify.go", "Center.saveLocked", 1, "a notification holds no path, secret or prompt"},
	{"internal/prep/state.go", "saveState", 1, "the state of prep holds jobs and file names"},
	{"internal/tlscert/manager.go", "writeCert", 1, "a certificate is public"},
	{"internal/usage/history.go", "writeDay", 1, "the usage history holds numbers for each model and hour"},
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

// walkProduct parses each non-test Go file of cmd and internal, except the
// folders internal/store and internal/winsys, and calls visit with it. rel is
// relative to root, with slashes.
func walkProduct(root string, visit func(rel string, fset *token.FileSet, file *ast.File) error) error {
	fset := token.NewFileSet()
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(mustRel(root, path))
			if d.IsDir() {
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
			return visit(rel, fset, file)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// productWriters scans the non-test Go files of cmd and internal, except the
// folders internal/store and internal/winsys, and returns each raw write.
func productWriters(root string) ([]rawWriter, error) {
	var writers []rawWriter
	err := walkProduct(root, func(rel string, fset *token.FileSet, file *ast.File) error {
		found, err := rawWritesIn(fset, file)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		for _, w := range found {
			w.file = rel
			writers = append(writers, w)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return writers, nil
}

// productStoreWriters returns the uses of the plain writes and of the named
// secret writes of store in the product code.
func productStoreWriters(root string) (plain, secret []rawWriter, err error) {
	err = walkProduct(root, func(rel string, fset *token.FileSet, file *ast.File) error {
		p, s, err := storeWritesIn(fset, file)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		for _, w := range p {
			w.file = rel
			plain = append(plain, w)
		}
		for _, w := range s {
			w.file = rel
			secret = append(secret, w)
		}
		return nil
	})
	return plain, secret, err
}

func mustRel(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}

// osWrites are the package functions of os that create or write a file.
var osWrites = map[string]bool{"WriteFile": true, "Create": true, "CreateTemp": true, "OpenFile": true}

// rootWrites are the methods of *os.Root that create or write an entry.
var rootWrites = map[string]bool{"OpenFile": true, "Create": true, "WriteFile": true, "Mkdir": true, "MkdirAll": true}

// rawWritesIn returns the selectors in file that create or write a file: a
// use of an os write function, whether it is called or stored as a value,
// and a use of a write method by name in a file that imports os. An
// OpenFile counts only when its flag can write. A dot import of os is an
// error, because it hides the names that the guard looks for. An os import
// may have any name, and a file may import os more than once.
func rawWritesIn(fset *token.FileSet, file *ast.File) ([]rawWriter, error) {
	osNames, importsOS, err := importNames(fset, file, "os", "os", "file calls")
	if err != nil {
		return nil, err
	}
	if !importsOS {
		return nil, nil
	}

	// calls maps the function of each call to the call, so that an
	// OpenFile can read its flag. A selector that is not a call is a value.
	calls := map[*ast.SelectorExpr]*ast.CallExpr{}
	ast.Inspect(file, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if s, ok := c.Fun.(*ast.SelectorExpr); ok {
				calls[s] = c
			}
		}
		return true
	})

	var out []rawWriter
	for _, decl := range file.Decls {
		fn := ""
		if f, ok := decl.(*ast.FuncDecl); ok {
			fn = funcName(f)
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			name := sel.Sel.Name
			x, isIdent := sel.X.(*ast.Ident)
			var call string
			switch {
			case isIdent && osNames[x.Name] && osWrites[name]:
				call = x.Name + "." + name
			case !isOSName(isIdent, x, osNames) && rootWrites[name]:
				call = "method " + name
			default:
				return true
			}
			if name == "OpenFile" {
				c, isCall := calls[sel]
				if isCall && len(c.Args) >= 2 && !flagWrites(c.Args[1], osNames) {
					return true
				}
			}
			out = append(out, rawWriter{fn: fn, call: call, line: fset.Position(sel.Pos()).Line})
			return true
		})
	}
	return out, nil
}

// importNames returns the names under which file imports the package at path,
// with base as the name of an import that has no alias. imported reports
// whether file imports the package with any name, including _. A dot import
// is an error: it hides the names that the guard checks, and hides says which
// ones.
func importNames(fset *token.FileSet, file *ast.File, path, base, hides string) (names map[string]bool, imported bool, err error) {
	names = map[string]bool{}
	for _, imp := range file.Imports {
		p, perr := strconv.Unquote(imp.Path.Value)
		if perr != nil || p != path {
			continue
		}
		imported = true
		name := base
		if imp.Name != nil {
			switch imp.Name.Name {
			case ".":
				return nil, true, fmt.Errorf("line %d: a dot import of %s hides the %s that the guard checks", fset.Position(imp.Pos()).Line, base, hides)
			case "_":
				continue
			}
			name = imp.Name.Name
		}
		names[name] = true
	}
	return names, imported, nil
}

// storeImport is the import path of the store package.
const storeImport = "github.com/bambash/spork/internal/store"

// plainStoreWrites are the functions of store that write a file without the
// named secret write.
var plainStoreWrites = map[string]bool{"WriteFileAtomic": true, "WriteJSON": true}

// secretStoreWrites are the functions of store that write a secret file.
var secretStoreWrites = map[string]bool{"WriteSecretFile": true, "WriteSecretJSON": true}

// storeWritesIn returns the uses in file of the plain writes and of the named
// secret writes of store. A use counts as a value too. A file without the
// store import has no use. A dot import of store is an error.
func storeWritesIn(fset *token.FileSet, file *ast.File) (plain, secret []rawWriter, err error) {
	names, imported, err := importNames(fset, file, storeImport, "store", "writes")
	if err != nil {
		return nil, nil, err
	}
	if !imported {
		return nil, nil, nil
	}
	for _, decl := range file.Decls {
		fn := ""
		if f, ok := decl.(*ast.FuncDecl); ok {
			fn = funcName(f)
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			x, ok := sel.X.(*ast.Ident)
			if !ok || !names[x.Name] {
				return true
			}
			w := rawWriter{fn: fn, call: x.Name + "." + sel.Sel.Name, line: fset.Position(sel.Pos()).Line}
			switch {
			case plainStoreWrites[sel.Sel.Name]:
				plain = append(plain, w)
			case secretStoreWrites[sel.Sel.Name]:
				secret = append(secret, w)
			}
			return true
		})
	}
	return plain, secret, nil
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

// flagWrites reports whether an OpenFile flag expression can write. Only a
// flag made of os.O_RDONLY alone reads. Any other form counts as a write.
func flagWrites(flag ast.Expr, osNames map[string]bool) bool {
	switch e := flag.(type) {
	case *ast.BinaryExpr:
		return flagWrites(e.X, osNames) || flagWrites(e.Y, osNames)
	case *ast.ParenExpr:
		return flagWrites(e.X, osNames)
	case *ast.SelectorExpr:
		x, ok := e.X.(*ast.Ident)
		reads := ok && osNames[x.Name] && e.Sel.Name == "O_RDONLY"
		return !reads
	case *ast.BasicLit:
		return e.Value != "0"
	default:
		return true
	}
}

// checkRawWriters compares the raw writes with the list. A function with
// writes that the list does not give, or gives another count for, fails. An
// entry with no write in its function fails too, so the list stays current.
func checkRawWriters(writers []rawWriter, allowed []allowedWriter) []string {
	return checkWriters(writers, allowed, writerTexts{
		unlisted: func(w rawWriter, count int) string {
			return fmt.Sprintf("raw file write outside the store: %s %s has %d (first: %s at line %d). Write a secret with store.WriteSecretFile or store.WriteSecretJSON. Any other file needs an entry in rawWriteAllowed, with its reason.", w.file, w.fn, count, w.call, w.line)
		},
		count: func(w rawWriter, count, want int) string {
			return fmt.Sprintf("raw file writes in %s %s: %d, the list says %d (first: %s at line %d). Change the count in rawWriteAllowed after review.", w.file, w.fn, count, want, w.call, w.line)
		},
		stale: func(a allowedWriter) string {
			return fmt.Sprintf("rawWriteAllowed entry has no raw write: %s %s. Remove the entry.", a.file, a.fn)
		},
	})
}

// writerTexts are the three messages of checkWriters.
type writerTexts struct {
	unlisted func(w rawWriter, count int) string
	count    func(w rawWriter, count, want int) string
	stale    func(a allowedWriter) string
}

// checkWriters compares the writes with a list. A function with writes that
// the list does not give, or gives another count for, fails. An entry with no
// write in its function fails too, so the list stays current. w in each
// message is the first write of its function.
func checkWriters(writers []rawWriter, allowed []allowedWriter, texts writerTexts) []string {
	type key struct{ file, fn string }
	counts := map[key]int{}
	first := map[key]rawWriter{}
	var order []key
	for _, w := range writers {
		k := key{w.file, w.fn}
		if counts[k] == 0 {
			first[k] = w
			order = append(order, k)
		}
		counts[k]++
	}
	var msgs []string
	for _, k := range order {
		w := first[k]
		i := slices.IndexFunc(allowed, func(a allowedWriter) bool { return a.file == k.file && a.fn == k.fn })
		if i < 0 {
			msgs = append(msgs, texts.unlisted(w, counts[k]))
			continue
		}
		if want := allowed[i].count; counts[k] != want {
			msgs = append(msgs, texts.count(w, counts[k], want))
		}
	}
	for _, a := range allowed {
		if _, ok := counts[key{a.file, a.fn}]; !ok {
			msgs = append(msgs, texts.stale(a))
		}
	}
	return msgs
}

// checkStoreWriters compares the uses of store with the two lists. A plain
// write needs an entry in plainAllowed. A named secret write needs an entry in
// secretWanted, and each entry in secretWanted needs one.
func checkStoreWriters(plain, secret []rawWriter, plainAllowed, secretWanted []allowedWriter) []string {
	msgs := checkWriters(plain, plainAllowed, writerTexts{
		unlisted: func(w rawWriter, count int) string {
			return fmt.Sprintf("plain store write: %s %s has %d (first: %s at line %d). Write a secret with store.WriteSecretFile or store.WriteSecretJSON. Any other file needs an entry in plainStoreWriters, with its reason.", w.file, w.fn, count, w.call, w.line)
		},
		count: func(w rawWriter, count, want int) string {
			return fmt.Sprintf("plain store writes in %s %s: %d, the list says %d (first: %s at line %d). Change the count in plainStoreWriters after review.", w.file, w.fn, count, want, w.call, w.line)
		},
		stale: func(a allowedWriter) string {
			return fmt.Sprintf("plainStoreWriters entry has no plain store write: %s %s. Remove the entry.", a.file, a.fn)
		},
	})
	msgs = append(msgs, checkWriters(secret, secretWanted, writerTexts{
		unlisted: func(w rawWriter, count int) string {
			return fmt.Sprintf("named secret write outside the list: %s %s has %d (first: %s at line %d). Add an entry to secretWriters.", w.file, w.fn, count, w.call, w.line)
		},
		count: func(w rawWriter, count, want int) string {
			return fmt.Sprintf("named secret writes in %s %s: %d, the list says %d (first: %s at line %d). A secret file is written with the named write only.", w.file, w.fn, count, want, w.call, w.line)
		},
		stale: func(a allowedWriter) string {
			return fmt.Sprintf("the secret file of %s %s is not written with store.WriteSecretFile or store.WriteSecretJSON. Use the named write. Remove the entry from secretWriters only when the file is gone.", a.file, a.fn)
		},
	})...)
	return msgs
}

// TestRawWriteDetection checks the scanner with planted sources. Each case
// names the writes that the scanner must find, as function:call.
func TestRawWriteDetection(t *testing.T) {
	const header = "package p\n\nimport \"os\"\n\n"
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"WriteFile", header + "func key() { _ = os.WriteFile(\"k\", nil, 0o600) }\n", []string{"key:os.WriteFile"}},
		{"Create", header + "func key() { f, _ := os.Create(\"k\"); _ = f }\n", []string{"key:os.Create"}},
		{"CreateTemp", header + "func key() { f, _ := os.CreateTemp(\"d\", \"x\"); _ = f }\n", []string{"key:os.CreateTemp"}},
		{"OpenFile write", header + "func key() { f, _ := os.OpenFile(\"k\", os.O_WRONLY|os.O_CREATE, 0o600); _ = f }\n", []string{"key:os.OpenFile"}},
		{"OpenFile with a variable flag", header + "func key(fl int) { f, _ := os.OpenFile(\"k\", fl, 0o600); _ = f }\n", []string{"key:os.OpenFile"}},
		{"OpenFile read only", header + "func key() { f, _ := os.OpenFile(\"k\", os.O_RDONLY, 0); _ = f }\n", nil},
		{"ReadFile and OpenRoot", header + "func key() { _, _ = os.ReadFile(\"k\"); _, _ = os.OpenRoot(\"d\") }\n", nil},
		{"os.Mkdir is not a root write", header + "func key() { _ = os.Mkdir(\"d\", 0o700) }\n", nil},
		{"function value", header + "func key() { w := os.WriteFile; _ = w }\n", []string{"key:os.WriteFile"}},
		{"struct field value", header + "type s struct{ make func(string) (*os.File, error) }\n\nfunc key() s { return s{make: os.Create} }\n", []string{"key:os.Create"}},
		{"OpenFile value", header + "func key() { f := os.OpenFile; _ = f }\n", []string{"key:os.OpenFile"}},
		{"method", header + "type s struct{}\n\nfunc (s *s) key() { _ = os.WriteFile(\"k\", nil, 0o600) }\n", []string{"s.key:os.WriteFile"}},
		{"alias", "package p\n\nimport o \"os\"\n\nfunc key() { _ = o.WriteFile(\"k\", nil, 0o600) }\n", []string{"key:o.WriteFile"}},
		{"second import", "package p\n\nimport (\n\t\"os\"\n\tfs2 \"os\"\n)\n\nfunc key() { _ = fs2.WriteFile(\"k\", nil, 0o600); _ = os.Create(\"k\") }\n", []string{"key:fs2.WriteFile", "key:os.Create"}},
		{"alias then plain", "package p\n\nimport (\n\tdisk \"os\"\n\t\"os\"\n)\n\nfunc key() { _ = disk.Create(\"k\") }\n", []string{"key:disk.Create"}},
		{"root method Create", header + "func key(r *os.Root) { _, _ = r.Create(\"k\") }\n", []string{"key:method Create"}},
		{"root method OpenFile write", header + "func key(r *os.Root) { _, _ = r.OpenFile(\"k\", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) }\n", []string{"key:method OpenFile"}},
		{"root method OpenFile read", header + "func key(r *os.Root) { _, _ = r.OpenFile(\"k\", os.O_RDONLY, 0) }\n", nil},
		{"root method Mkdir", header + "func key(r *os.Root) { _ = r.Mkdir(\"d\", 0o700); _ = r.MkdirAll(\"d\", 0o700) }\n", []string{"key:method Mkdir", "key:method MkdirAll"}},
		{"root method in a file without os", "package p\n\ntype r struct{}\n\nfunc (r) Create(string) {}\n\nfunc key(x r) { x.Create(\"k\") }\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, err := parser.ParseFile(token.NewFileSet(), "p.go", tt.src, 0)
			if err != nil {
				t.Fatalf("parse the fixture: %v", err)
			}
			got, err := rawWritesIn(token.NewFileSet(), file)
			if err != nil {
				t.Fatalf("rawWritesIn: %v", err)
			}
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

// TestRawWriteGuardCounts plants writes in a function of a package and runs
// the guard's check on them. A planted write in a new function fails. A
// second write in a listed function fails. The list's own count passes.
func TestRawWriteGuardCounts(t *testing.T) {
	const file = "internal/newfeature/save.go"
	planted := rawWriter{file: file, fn: "saveToken", call: "os.WriteFile", line: 9}
	if msgs := checkRawWriters([]rawWriter{planted}, rawWriteAllowed); len(msgs) == 0 {
		t.Fatal("a planted raw write outside the list passed the guard")
	} else if !strings.Contains(msgs[0], file+" saveToken") {
		t.Errorf("the message does not name the function: %q", msgs[0])
	}

	one := []allowedWriter{{file, "saveToken", 1, "test fixture"}}
	if msgs := checkRawWriters([]rawWriter{planted}, one); len(msgs) != 0 {
		t.Errorf("a listed write with its count was reported: %q", msgs)
	}
	second := rawWriter{file: file, fn: "saveToken", call: "method Create", line: 12}
	if msgs := checkRawWriters([]rawWriter{planted, second}, one); len(msgs) != 1 {
		t.Errorf("a second write in a listed function was not reported once: %q", msgs)
	}
	if msgs := checkRawWriters(nil, one); len(msgs) != 1 {
		t.Errorf("an entry with no raw write was not reported: %q", msgs)
	}
}

// TestRawWriteGuardFindsAWriteAddedToAnAllowedFunction runs the full scan
// on a copy of the repository layout in a temporary folder. A second raw
// write in an allowed function fails the guard.
func TestRawWriteGuardFindsAWriteAddedToAnAllowedFunction(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "internal", "prep")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "cmd"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := "package prep\n\nimport \"os\"\n\nfunc (s *Service) checkLinks(a string) error {\n\tif err := os.WriteFile(a, nil, 0o600); err != nil {\n\t\treturn err\n\t}\n\treturn os.WriteFile(a+\"2\", nil, 0o600)\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "service.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	writers, err := productWriters(root)
	if err != nil {
		t.Fatalf("productWriters: %v", err)
	}
	allowed := []allowedWriter{{"internal/prep/service.go", "Service.checkLinks", 1, "test fixture"}}
	msgs := checkRawWriters(writers, allowed)
	if len(msgs) != 1 || !strings.Contains(msgs[0], ": 2,") {
		t.Errorf("the grown count was not reported once: %q", msgs)
	}
}

// TestDotImportOfOsFails checks that a file with a dot import of os fails the
// scan: the names of os would be hidden from the guard.
func TestDotImportOfOsFails(t *testing.T) {
	src := "package p\n\nimport . \"os\"\n\nfunc key() { _ = WriteFile(\"k\", nil, 0o600) }\n"
	file, err := parser.ParseFile(token.NewFileSet(), "p.go", src, 0)
	if err != nil {
		t.Fatalf("parse the fixture: %v", err)
	}
	if _, err := rawWritesIn(token.NewFileSet(), file); err == nil {
		t.Fatal("a dot import of os was accepted")
	}
}

// TestEverySecretFileUsesTheNamedWrite checks the writes through store in the
// product code. A secret file is written with WriteSecretFile or
// WriteSecretJSON, and any other write through store has an entry with its
// reason.
func TestEverySecretFileUsesTheNamedWrite(t *testing.T) {
	plain, secret, err := productStoreWriters(repoRoot(t))
	if err != nil {
		t.Fatalf("scan the product code: %v", err)
	}
	if len(plain) == 0 || len(secret) == 0 {
		t.Fatal("the scan found no store write of one kind: the guard looks at the wrong folder")
	}
	for _, msg := range checkStoreWriters(plain, secret, plainStoreWriters, secretWriters) {
		t.Error(msg)
	}
}

// TestStoreWriteDetection checks the store scanner with planted sources. Each
// case names the plain and the secret writes that the scanner must find, as
// function:call.
func TestStoreWriteDetection(t *testing.T) {
	const header = "package p\n\nimport \"github.com/bambash/spork/internal/store\"\n\n"
	tests := []struct {
		name          string
		src           string
		plain, secret []string
	}{
		{"WriteFileAtomic", header + "func key() { _ = store.WriteFileAtomic(\"k\", nil, 0o600) }\n", []string{"key:store.WriteFileAtomic"}, nil},
		{"WriteJSON", header + "func key() { _ = store.WriteJSON(\"k\", nil, 0o600) }\n", []string{"key:store.WriteJSON"}, nil},
		{"WriteSecretFile", header + "func key() { _ = store.WriteSecretFile(\"k\", nil) }\n", nil, []string{"key:store.WriteSecretFile"}},
		{"WriteSecretJSON", header + "func key() { _ = store.WriteSecretJSON(\"k\", nil) }\n", nil, []string{"key:store.WriteSecretJSON"}},
		{"aliased import", "package p\n\nimport st \"github.com/bambash/spork/internal/store\"\n\nfunc key() { _ = st.WriteSecretJSON(\"k\", nil) }\n", nil, []string{"key:st.WriteSecretJSON"}},
		{"function value in a struct field", header + "type s struct{ write func(string, []byte) error }\n\nfunc key() s { return s{write: store.WriteSecretFile} }\n", nil, []string{"key:store.WriteSecretFile"}},
		{"closure", header + "func key() { f := func() { _ = store.WriteJSON(\"k\", nil, 0o600) }; f() }\n", []string{"key:store.WriteJSON"}, nil},
		{"method", header + "type s struct{}\n\nfunc (s *s) key() { _ = store.WriteSecretJSON(\"k\", nil) }\n", nil, []string{"s.key:store.WriteSecretJSON"}},
		{"read is not a write", header + "func key() { _, _ = store.ReadJSON(\"k\", nil) }\n", nil, nil},
		{"same package without the import", "package p\n\nfunc WriteJSON(string, any) error { return nil }\n\nfunc key() { _ = WriteJSON(\"k\", nil) }\n", nil, nil},
		{"other package beside the import", "package p\n\nimport (\n\t\"github.com/bambash/spork/internal/store\"\n\tother \"example.com/other\"\n)\n\nfunc key() { _ = other.WriteJSON(\"k\", nil); _ = store.ReadJSON }\n", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, err := parser.ParseFile(token.NewFileSet(), "p.go", tt.src, 0)
			if err != nil {
				t.Fatalf("parse the fixture: %v", err)
			}
			plain, secret, err := storeWritesIn(token.NewFileSet(), file)
			if err != nil {
				t.Fatalf("storeWritesIn: %v", err)
			}
			keys := func(ws []rawWriter) []string {
				var out []string
				for _, w := range ws {
					out = append(out, w.fn+":"+w.call)
				}
				return out
			}
			if got := keys(plain); !slices.Equal(got, tt.plain) {
				t.Errorf("plain writes = %q, want %q", got, tt.plain)
			}
			if got := keys(secret); !slices.Equal(got, tt.secret) {
				t.Errorf("secret writes = %q, want %q", got, tt.secret)
			}
		})
	}
}

// TestStoreGuardRejectsAnotherWrite runs the store check on planted uses of
// one function that has one entry in secretWriters.
func TestStoreGuardRejectsAnotherWrite(t *testing.T) {
	const file, fn = "internal/newfeature/save.go", "saveToken"
	named := rawWriter{file: file, fn: fn, call: "store.WriteSecretJSON", line: 9}
	plainWrite := rawWriter{file: file, fn: fn, call: "store.WriteJSON", line: 10}
	secretWanted := []allowedWriter{{file, fn, 1, "test fixture"}}
	tests := []struct {
		name         string
		plain        []rawWriter
		secret       []rawWriter
		plainAllowed []allowedWriter
		want         int
	}{
		{"named write", nil, []rawWriter{named}, nil, 0},
		{"plain write instead of the named write", []rawWriter{plainWrite}, nil, nil, 2},
		{"no store write at all", nil, nil, nil, 1},
		{"a named write and a plain write in one function", []rawWriter{plainWrite}, []rawWriter{named}, nil, 1},
		{"a named write in an unlisted function", nil, []rawWriter{{file: file, fn: "other", call: "store.WriteSecretJSON", line: 12}}, nil, 2},
		{"a stale plain entry", nil, []rawWriter{named}, []allowedWriter{{file, fn, 1, "test fixture"}}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := checkStoreWriters(tt.plain, tt.secret, tt.plainAllowed, secretWanted)
			if len(msgs) != tt.want {
				t.Fatalf("messages = %d, want %d: %q", len(msgs), tt.want, msgs)
			}
			if tt.name == "plain write instead of the named write" {
				for _, msg := range msgs {
					if !strings.Contains(msg, file+" "+fn) {
						t.Errorf("the message does not name the function: %q", msg)
					}
				}
			}
		})
	}
}

// TestDotImportOfStoreFails checks that a file with a dot import of store
// fails the scan: the names of store would be hidden from the guard.
func TestDotImportOfStoreFails(t *testing.T) {
	src := "package p\n\nimport . \"github.com/bambash/spork/internal/store\"\n\nfunc key() { _ = WriteSecretJSON(\"k\", nil) }\n"
	file, err := parser.ParseFile(token.NewFileSet(), "p.go", src, 0)
	if err != nil {
		t.Fatalf("parse the fixture: %v", err)
	}
	if _, _, err := storeWritesIn(token.NewFileSet(), file); err == nil {
		t.Fatal("a dot import of store was accepted")
	}
}

// isOSName reports whether x is an identifier that names an os import.
func isOSName(isIdent bool, x *ast.Ident, osNames map[string]bool) bool {
	return isIdent && osNames[x.Name]
}

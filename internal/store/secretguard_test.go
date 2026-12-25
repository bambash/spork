package store

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestNoFileIsCreatedOutsideStore fails when product code under cmd and
// internal creates or writes a file outside the list rawWriteAllowed. It
// looks at the source of every non-test Go file: a call or a function value
// of os.WriteFile, os.Create, os.CreateTemp, os.CopyFS and os.OpenFile with a
// write flag, and a method of any receiver with the names OpenFile (write
// flag), Create, WriteFile, Mkdir and MkdirAll in a file that imports os (so
// the methods of *os.Root are found). The folders internal/store and
// internal/winsys are exempt: they are the write layer.
//
// Each entry holds the source text of each write of its function, in order.
// A write that is added, removed, replaced or moved fails the guard until the
// entry is changed.
//
// It does not cover calls of syscall or golang.org/x/sys, writes through a
// package that is not os, or a write that a function reaches through a
// value of another package. It does not cover os.Rename or os.Link: they
// move or link an entry and create no content, so the create that made the
// file is the call that the guard sees. It does not cover a write to an open
// file, such as io.Copy or f.Write: the open that made the file is the call
// that the guard sees, and the bytes that it writes are not checked. The
// guard reads the source, so it cannot tell a secret by its content.
// TestEverySecretFileUsesTheNamedWrite checks the writes that go through
// store. TestEveryPlainFieldIsListed checks the fields of the plain files.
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
// writes a file. file is relative to the repository, with slashes. text is
// the source of the whole call on one line; a value has the selector as its
// text.
type rawWriter struct {
	file  string
	fn    string
	call  string // for example os.Create, or method Create
	text  string // the source of the call on one line; for a value, the selector
	value bool   // the function is used as a value and not called
	line  int
	// guarded is set for a store write that is a call with the first parameter
	// of a function literal that is an argument of a call of Save of a File.
	// Save calls its write only when the content is settled. A write in Replace
	// is not guarded: Replace runs whatever the state, so its caller needs an
	// unguardedWriters entry with its reason.
	guarded bool
	// pathParam is set when the first argument of the write is a parameter of
	// the function that holds it. The callers of that function then need a list.
	pathParam bool
}

// allowedWriter is one entry of a list of writers. calls holds the text of
// each write of the function, in the order of the source: a write that is
// added, removed or changed fails the guard until the entry is changed.
type allowedWriter struct {
	file, fn string
	calls    []string
	reason   string
}

// plainWriter is an entry of plainStoreWriters. data is the Go type that the
// file encodes, as folder.Type, or dataLocal. callers is set for a writer
// that takes opaque content: the guard then pins the callers instead of the
// type. An entry has exactly one of data and callers.
type plainWriter struct {
	allowedWriter
	data    string
	callers []string
}

// dataLocal marks a writer whose own body shows the whole content, or that
// writes no file of its own.
const dataLocal = "local"

// rawWriteAllowed lists the functions that write a file outside store. Each
// entry has the reason that its file holds no secret. A secret is written
// with WriteSecretFile or WriteSecretJSON.
var rawWriteAllowed = []allowedWriter{
	{"internal/api/openapigen/main.go", "main", []string{"os.WriteFile(*out, data, 0o644)", "os.WriteFile(*routes, ts, 0o644)"}, "the generator writes the description of the API and the routes of the workbench, which are generated source files of the build and hold no secret"},
	{"internal/cli/demo.go", "newDemoHome", []string{"os.WriteFile(marker, []byte(h.mark), 0o600)"}, "the marker file of the demo holds a fixed text"},
	{"internal/daemon/logging.go", "rotatingWriter.open", []string{"os.OpenFile(w.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, logFileMode)"}, "the log file of the daemon holds log lines, and the daemon logs no secret"},
	{"internal/doctor/checks.go", "homeWritable", []string{"os.CreateTemp(layout.Home, \".doctor-*.tmp\")"}, "the write probe of Doctor holds a fixed text and is removed at once"},
	{"internal/engine/fake/install.go", "WriteInstall", []string{"os.WriteFile(filepath.Join(dir, MarkerName), append(data, '\\n'), 0o600)"}, "the marker file of the fake engine holds a version marker"},
	{"internal/enginemgr/install_steps.go", "work.place", []string{"os.WriteFile(filepath.Join(w.root, markerName), []byte(w.j.id), 0o600)"}, "the marker file of an engine install holds the id of its job"},
	{"internal/enginemgr/install_steps.go", "copyFile", []string{"os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)"}, "the copy step of an engine install copies a program, not a secret"},
	{"internal/fetch/download.go", "transfer.open", []string{"os.OpenFile(t.part, os.O_RDWR|os.O_CREATE, 0o644)"}, "the part file of a download holds bytes from the hub, not a secret"},
	{"internal/fetch/download.go", "transfer.startOver", []string{"os.OpenFile(t.part, os.O_RDWR|os.O_CREATE, 0o644)"}, "the part file of a download holds bytes from the hub, not a secret"},
	{"internal/fetch/zip.go", "writeEntries", []string{"root.MkdirAll(folder, 0o755)"}, "the archive extractor makes the folders of an archive through an os.Root under the download folder, and a folder holds no secret"},
	{"internal/fetch/zip.go", "writeEntry", []string{"root.OpenFile(plan.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)"}, "the archive extractor writes a file of an archive through an os.Root under the download folder, and an archive holds no secret that Spork writes"},
	{"internal/daemon/gatewayhost.go", "gatewayHost.CreateKey", []string{"h.keys.Create(req.Name, gateway.Scope(req.Scope))"}, "calls Create of the gateway key store, which writes through store with the named secret write; the name matches the method rule, and the call is not an os.Root write"},
	{"internal/prep/service.go", "Service.checkLinks", []string{"os.WriteFile(a, nil, 0o600)"}, "the empty marker file of prep has no content"},
	{"internal/proc/start.go", "openStdio", []string{"os.OpenFile(os.DevNull, os.O_WRONLY, 0)"}, "opens the null device, and the output log of a started process holds what the program prints"},
	{"internal/proc/start.go", "openLog", []string{"os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)"}, "the output log of a started process holds what the program prints"},
	{"internal/proc/start.go", "openFresh", []string{"os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)"}, "the output file of a started process holds what the program prints"},
}

// secretWriters lists the functions that write a secret or private text. Each
// must use WriteSecretFile or WriteSecretJSON.
var secretWriters = []allowedWriter{
	{"internal/api/auth.go", "createToken", []string{"store.WriteSecretFile(path, []byte(token+\"\\n\"))"}, "the admin token"},
	{"internal/api/password/password.go", "Write", []string{"store.WriteSecretJSON(path, r)"}, "the salted hash of the workbench password"},
	{"internal/api/sessions.go", "sessionList.save", []string{"store.WriteSecretJSON(path, file)", "store.WriteSecretJSON(path, file)"}, "the digests of the session tokens"},
	{"internal/chats/chats.go", "Store.writeLocked", []string{"store.WriteSecretJSON(s.pathOf(f.ID), f)"}, "the text of a conversation"},
	{"internal/doctor/journal.go", "journal.save", []string{"store.WriteSecretJSON(j.path(), f)"}, "the undo journal holds the record of an access list, which holds SIDs"},
	{"internal/engine/launch.go", "writeFile", []string{"store.WriteSecretFile(f.Path, []byte(f.text()))"}, "the key file of an engine start"},
	{"internal/fleet/reattach.go", "writeFleetKey", []string{"store.WriteSecretFile(path, []byte(key.Reveal()))"}, "the engine key that the fleet keeps"},
	{"internal/gateway/keys.go", "Keys.save", []string{"store.WriteSecretJSON(k.path, keysFile{Version: keysVersion, Keys: keys})"}, "the salted hashes of the gateway keys"},
	{"internal/integrations/journal.go", "journal.save", []string{"store.WriteSecretJSON(j.path(), f)"}, "the integrations journal holds the record of an access list, which holds SIDs, and the digest of a settings file that can hold a key"},
	{"internal/integrations/service.go", "Service.Apply", []string{"store.WriteSecretFile(v.path, written)"}, "the settings of another program, with a gateway key"},
	{"internal/integrations/service.go", "Service.Undo", []string{"store.WriteSecretFile(path, old)"}, "the settings of another program, which can hold a key"},
	{"internal/integrations/service.go", "Service.putBack", []string{"store.WriteSecretFile(v.path, v.content)"}, "the settings of another program, which can hold a key"},
	{"internal/integrations/service.go", "Service.writeBackup", []string{"store.WriteSecretFile(name, content)"}, "a copy of the settings of another program, which can hold a key"},
	{"internal/tlscert/tlscert.go", "Authority.issueLeaf", []string{"store.WriteSecretFile(keyPath, data)"}, "the private key of the workbench certificate"},
	{"internal/tlscert/tlscert.go", "authorityOf", []string{"store.WriteSecretFile(path, data)"}, "the private key of the certificate authority"},
}

// plainStoreWriters lists the functions that write a file through store
// without the named secret write. Each entry has the reason that its file
// holds no secret, and the Go type that the file encodes. A writer that takes
// opaque bytes names its callers instead of a type.
var plainStoreWriters = []plainWriter{
	{allowedWriter{"internal/api/client/runinfo.go", "WriteRunInfo", []string{"store.WriteJSON(layout.DaemonFile(), info, runFileMode)"}, "the run file holds the process ID, the addresses and the version of the daemon"}, "internal/api/client.RunInfo", nil},
	{allowedWriter{"internal/api/client/stoprecord.go", "WriteStopRecord", []string{"store.WriteJSON(StopRecordFile(layout), rec, runFileMode)"}, "the stop record says how a stop went"}, "internal/api/apitypes.DaemonStopRecord", nil},
	{allowedWriter{"internal/api/setup.go", "setupStore.save", []string{"store.WriteJSON(path, setupFile{Version: setupFileVersion, SetupState: state}, setupFileMode)"}, "the setup file holds the choices of the setup page"}, "internal/api.setupFile", nil},
	{allowedWriter{"internal/bench/store.go", "Service.save", []string{"store.WriteJSON(s.fileOf(run.ID), run, 0o644)"}, "a benchmark holds numbers and names, and no prompt or reply"}, "internal/api/apitypes.BenchRun", nil},
	{allowedWriter{"internal/cli/cert.go", "runCertExport", []string{"store.WriteFileAtomic(file, info.AuthorityPEM, certFileMode)"}, "the exported certificate is public"}, dataLocal, nil},
	{allowedWriter{"internal/config/file.go", "write", []string{"store.WriteFileAtomic(path, data, fileMode)"}, "the config file holds settings and no secret"}, "internal/config.Config", nil},
	{allowedWriter{"internal/daemon/installs_saved.go", "foundInstalls.writeOptions", []string{"store.WriteJSON(f.optionsFile, savedOptions{Version: savedOptionsVersion, Program: f.program, Copies: f.saved}, 0o600)"}, "the saved options of the engine copies hold option names, paths, sizes and times, and no secret"}, "internal/daemon.savedOptions", nil},
	{allowedWriter{"internal/engine/launch.go", "writeFile", []string{"store.WriteFileAtomic(f.Path, []byte(f.Content), mode)"}, "a plain file of a plan holds no secret: WriteFiles sends a secret to the named write"}, "", []string{"internal/engine/launch.go LaunchPlan.WriteFiles: writeFile(f)"}},
	{allowedWriter{"internal/enginemgr/store.go", "Store.writeLocked", []string{"store.WriteJSON(path, recordFile{Records: records, Defaults: s.defaults}, 0o600)"}, "the engine records hold folders, versions and checksums"}, "internal/enginemgr.recordFile", nil},
	{allowedWriter{"internal/enginemgr/uv.go", "Installer.ensureUV", []string{"store.WriteJSON(filepath.Join(unpack, uvRecordName), uvRecord{Version: pin.Version, ArchiveSHA256: pin.SHA256, ExeSHA256: sum}, 0o600)"}, "the record of uv holds a version and checksums"}, "internal/enginemgr.uvRecord", nil},
	{allowedWriter{"internal/fetch/download.go", "transfer.saveState", []string{"store.WriteJSON(t.side, t.state, 0o600)"}, "the state of a download holds the address without its query, and a digest of the full address"}, "internal/fetch.partState", nil},
	{allowedWriter{"internal/fetch/feed.go", "Client.writeFeedCache", []string{"store.WriteJSON(path, cache, 0o600)"}, "the feed cache holds public release data"}, "internal/fetch.feedCache", nil},
	{allowedWriter{"internal/fleet/factsfile.go", "savedFacts.set", []string{"store.WriteFileAtomic(path, data, 0o600)"}, "the facts of a model hold no secret"}, "internal/fleet.factsFileBody", nil},
	{allowedWriter{"internal/fleet/saved.go", "savedSettings.change", []string{"store.WriteFileAtomic(path, data, 0o600)"}, "the saved launch settings hold option values, and an adapter manages its key option itself"}, "internal/fleet.savedFile", nil},
	{allowedWriter{"internal/fleet/state.go", "Manager.save", []string{"store.WriteJSON(path, state, 0o600)"}, "the state of the fleet holds paths of key files and masked command lines, and no key"}, "internal/fleet.stateFile", nil},
	{allowedWriter{"internal/gateway/keys.go", "Keys.saveUsed", []string{"store.WriteJSON(path, kept, 0o600)"}, "the last uses hold key IDs and times"}, dataLocal, nil},
	{allowedWriter{"internal/hub/download.go", "Downloads.downloadFile", []string{"store.WriteFileAtomic(dest, nil, 0o644)"}, "an empty file of a model has no content"}, dataLocal, nil},
	{allowedWriter{"internal/hub/download.go", "Downloads.save", []string{"store.WriteJSON(path, state, 0o600)"}, "the download jobs hold repositories and progress, and no token"}, "internal/hub.downloadState", nil},
	{allowedWriter{"internal/hub/download_folder.go", "writeRecord", []string{"store.WriteJSON(filepath.Join(job.Folder, recordName), rec, 0o644)"}, "the record of a download holds file names and checksums"}, "internal/hub.sourceRecord", nil},
	{allowedWriter{"internal/models/storage_use.go", "UseLog.writeLocked", []string{"store.WriteJSON(path, useFile{Uses: u.uses}, 0o600)"}, "the use log holds model IDs and times"}, "internal/models.useFile", nil},
	{allowedWriter{"internal/notify/notify.go", "Center.saveLocked", []string{"store.WriteFileAtomic(path, data, 0o600)"}, "a notification holds no path, secret or prompt"}, "internal/notify.fileForm", nil},
	{allowedWriter{"internal/prep/state.go", "saveState", []string{"store.WriteJSON(path, st, 0o600)"}, "the state of prep holds jobs and file names"}, "internal/prep.stateFile", nil},
	{allowedWriter{"internal/tlscert/manager.go", "writeCert", []string{"store.WriteFileAtomic(path, data, fileMode)"}, "a certificate is public"}, "", []string{
		"internal/tlscert/manager.go Manager.loadOrMakeAuthority: writeCert(m.files.CA, certPEM(a.der))",
		"internal/tlscert/manager.go Manager.issue: writeCert(m.files.Cert, certPEM(leaf.Certificate[0]))",
	}},
	{allowedWriter{"internal/usage/history.go", "writeDay", []string{"store.WriteFileAtomic(path, buf.Bytes(), 0o600)"}, "the usage history holds numbers for each model, hour and key ID, and a key ID is random and no part of a key"}, "internal/usage.savedRow", nil},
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

// plantRepo writes a repository layout in a temporary folder: a go.mod, a
// cmd folder and the given files, by their paths relative to the folder. It
// returns the folder.
func plantRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module github.com/bambash/spork\n\ngo 1.26\n")
	if err := os.MkdirAll(filepath.Join(root, "cmd"), 0o700); err != nil {
		t.Fatal(err)
	}
	for rel, src := range files {
		write(rel, src)
	}
	return root
}

// walkProduct parses each non-test Go file of cmd and internal, except the
// folders internal/store and internal/winsys, and calls visit with it. rel is
// relative to root, with slashes. All files share one file set.
func walkProduct(root string, visit func(rel string, fset *token.FileSet, file *ast.File) error) error {
	fset := token.NewFileSet()
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(mustRel(root, p))
			if d.IsDir() {
				if rel == "internal/store" || rel == "internal/winsys" || d.Name() == "testdata" {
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
// secret writes of store in the product code. A use of a field that holds a
// write function of store counts as a use of that write. problems holds each
// store write that is used in a place the guard cannot follow.
func productStoreWriters(root string) (plain, secret []rawWriter, problems []string, err error) {
	// The first pass finds the fields that hold a write, per folder, so that
	// the second pass can find their uses in any file of the folder.
	folderFields := map[string]map[string]string{}
	folderTypes := map[string]fileTypes{}
	err = walkProduct(root, func(rel string, fset *token.FileSet, file *ast.File) error {
		fields, probs, err := storeFieldsIn(fset, file)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		for _, p := range probs {
			problems = append(problems, rel+": "+p)
		}
		folder := path.Dir(rel)
		if folderFields[folder] == nil {
			folderFields[folder] = map[string]string{}
		}
		for name, fn := range fields {
			mergeField(folderFields[folder], name, fn)
		}
		types, err := fileTypesIn(fset, file)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if _, ok := folderTypes[folder]; !ok {
			folderTypes[folder] = newFileTypes()
		}
		folderTypes[folder].merge(types)
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	err = walkProduct(root, func(rel string, fset *token.FileSet, file *ast.File) error {
		p, s, err := storeWritesIn(fset, file, folderTypes[path.Dir(rel)])
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		fp, fsec := fieldWritesIn(fset, file, folderFields[path.Dir(rel)], folderTypes[path.Dir(rel)])
		p = append(p, fp...)
		s = append(s, fsec...)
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
	return plain, secret, problems, err
}

func mustRel(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return rel
}

// osWrites are the package functions of os that create or write a file.
var osWrites = map[string]bool{"WriteFile": true, "Create": true, "CreateTemp": true, "OpenFile": true, "CopyFS": true}

// rootWrites are the methods of *os.Root that create or write an entry.
var rootWrites = map[string]bool{"OpenFile": true, "Create": true, "WriteFile": true, "Mkdir": true, "MkdirAll": true}

// callsOf maps the selector of each call in file to the call.
func callsOf(file *ast.File) map[*ast.SelectorExpr]*ast.CallExpr {
	calls := map[*ast.SelectorExpr]*ast.CallExpr{}
	ast.Inspect(file, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if s, ok := c.Fun.(*ast.SelectorExpr); ok {
				calls[s] = c
			}
		}
		return true
	})
	return calls
}

// useOf returns the write at sel. A selector that is called has the whole
// call as its text. A selector that is only a value has the selector.
func useOf(fset *token.FileSet, calls map[*ast.SelectorExpr]*ast.CallExpr, sel *ast.SelectorExpr, fn, name string) rawWriter {
	c, isCall := calls[sel]
	text := callText(fset, sel)
	if isCall {
		text = callText(fset, c)
	}
	return rawWriter{fn: fn, call: name, text: text, value: !isCall, line: fset.Position(sel.Pos()).Line}
}

// callText prints a node on one line: the source with each run of white space
// as one space.
func callText(fset *token.FileSet, n ast.Node) string {
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, n); err != nil {
		return "?"
	}
	return strings.Join(strings.Fields(buf.String()), " ")
}

// declName names the function of a top-level declaration, or "".
func declName(decl ast.Decl) string {
	if f, ok := decl.(*ast.FuncDecl); ok {
		return funcName(f)
	}
	return ""
}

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
	calls := callsOf(file)

	var out []rawWriter
	for _, decl := range file.Decls {
		fn := declName(decl)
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
			out = append(out, useOf(fset, calls, sel, fn, call))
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

// storeNoWrites are the functions of store that write no file.
var storeNoWrites = map[string]bool{
	"ReadFile": true, "ReadFileContext": true, "ReadJSON": true, "ReadJSONOnce": true,
	"DecodeError.Error": true, "DecodeError.Unwrap": true,
	"RemoveStaleTemp": true,
	"NewFile":         true, "Cause": true, "File.ReadNow": true, "File.Path": true, "File.Name": true, "File.Read": true, "File.Retry": true,
	"File.Unread": true, "File.Save": true, "File.Replace": true,
	"NotReadError.Error": true, "NotReadError.Unwrap": true,
	"DamagedError.Error": true, "DamagedError.Unwrap": true,
}

// fileTypes is what the guard needs from a folder to find a *store.File by its
// syntax. fields maps a struct field name to true when every field of that name
// is a *store.File. funcs maps a function or method name to true when every one
// of them returns a *store.File first. A name with two types is false, which is
// the safe side.
type fileTypes struct {
	fields map[string]bool
	funcs  map[string]bool
}

// newFileTypes returns an empty fileTypes.
func newFileTypes() fileTypes {
	return fileTypes{fields: map[string]bool{}, funcs: map[string]bool{}}
}

// merge adds the names of other to t.
func (t fileTypes) merge(other fileTypes) {
	for n, v := range other.fields {
		addType(t.fields, n, v)
	}
	for n, v := range other.funcs {
		addType(t.funcs, n, v)
	}
}

// addType records one declaration of a name. A name with a type that is not a
// File in any declaration is not a File.
func addType(into map[string]bool, name string, isFile bool) {
	if old, ok := into[name]; ok {
		isFile = isFile && old
	}
	into[name] = isFile
}

// fileTypesIn returns the struct fields and the functions of file that hold or
// return a *store.File.
func fileTypesIn(fset *token.FileSet, file *ast.File) (fileTypes, error) {
	t := newFileTypes()
	names, _, err := importNames(fset, file, storeImport, "store", "writes")
	if err != nil {
		return t, err
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				ts := spec.(*ast.TypeSpec)
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				for _, field := range st.Fields.List {
					isFile := isFileType(field.Type, names)
					for _, id := range field.Names {
						addType(t.fields, id.Name, isFile)
					}
				}
			}
		case *ast.FuncDecl:
			isFile := false
			if res := d.Type.Results; res != nil && len(res.List) > 0 {
				isFile = isFileType(res.List[0].Type, names)
			}
			addType(t.funcs, d.Name.Name, isFile)
		}
	}
	return t, nil
}

// isFileType reports whether expr is *store.File, with the store import under
// one of names.
func isFileType(expr ast.Expr, names map[string]bool) bool {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "File" {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && names[x.Name]
}

// storeNames returns the names under which file imports the store package.
func storeNames(file *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || p != storeImport {
			continue
		}
		name := "store"
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if name != "_" && name != "." {
			names[name] = true
		}
	}
	return names
}

// guardedCalls returns the calls that File.Save guards, keyed by the position of
// the selector of the call. A call is guarded when all of these hold:
//   - it is in a function literal that is an argument of a call X.Save(...);
//   - X is a *store.File by its syntax (receiverIsFile);
//   - its first argument is the first parameter of that literal;
//   - no statement of the literal assigns or declares that name again.
//
// The match is by the method name Save. A Save of another type fails the rule
// for X, so it needs an unguardedWriters entry or a rename. A call of Replace is
// not a guard.
func guardedCalls(file *ast.File, types fileTypes) map[token.Pos]bool {
	names := storeNames(file)
	guarded := map[token.Pos]bool{}
	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := c.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Save" || !receiverIsFile(sel.X, fd, names, types) {
				return true
			}
			for _, arg := range c.Args {
				if lit, ok := arg.(*ast.FuncLit); ok {
					markGuarded(lit, guarded)
				}
			}
			return true
		})
	}
	return guarded
}

// markGuarded marks the calls in lit whose first argument is the first
// parameter of lit, unless a statement of lit assigns or declares that name.
func markGuarded(lit *ast.FuncLit, guarded map[token.Pos]bool) {
	p := firstParam(lit.Type)
	if p == "" || p == "_" || redeclares(lit.Body, p) {
		return
	}
	ast.Inspect(lit.Body, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := c.Fun.(*ast.SelectorExpr)
		if !ok || len(c.Args) == 0 {
			return true
		}
		if id, ok := c.Args[0].(*ast.Ident); ok && id.Name == p {
			guarded[sel.Sel.Pos()] = true
		}
		return true
	})
}

// firstParam returns the name of the first parameter of t, or "".
func firstParam(t *ast.FuncType) string {
	if t.Params == nil || len(t.Params.List) == 0 || len(t.Params.List[0].Names) == 0 {
		return ""
	}
	return t.Params.List[0].Names[0].Name
}

// redeclares reports whether a statement of body assigns name, declares it with
// :=, var, or range, or names it as a parameter or result of a function literal
// in body.
func redeclares(body ast.Node, name string) bool {
	found := false
	is := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == name
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				if is(l) {
					found = true
				}
			}
		case *ast.ValueSpec:
			for _, id := range n.Names {
				if id.Name == name {
					found = true
				}
			}
		case *ast.RangeStmt:
			if (n.Key != nil && is(n.Key)) || (n.Value != nil && is(n.Value)) {
				found = true
			}
		case *ast.FuncLit:
			if fieldListHas(n.Type.Params, name) || fieldListHas(n.Type.Results, name) {
				found = true
			}
		}
		return !found
	})
	return found
}

// fieldListHas reports whether a name is in list.
func fieldListHas(list *ast.FieldList, name string) bool {
	if list == nil {
		return false
	}
	for _, f := range list.List {
		for _, id := range f.Names {
			if id.Name == name {
				return true
			}
		}
	}
	return false
}

// receiverIsFile reports whether x is a *store.File: a parameter of fd of that
// type, a field of that type in the folder, a local that every assignment
// gives from store.NewFile or from a function of the folder that returns one, or
// such a call itself.
func receiverIsFile(x ast.Expr, fd *ast.FuncDecl, names map[string]bool, types fileTypes) bool {
	switch x := x.(type) {
	case *ast.ParenExpr:
		return receiverIsFile(x.X, fd, names, types)
	case *ast.SelectorExpr:
		return types.fields[x.Sel.Name]
	case *ast.CallExpr:
		return producesFile(x, names, types)
	case *ast.Ident:
		return paramIsFile(fd, x.Name, names) || localIsFile(fd, x.Name, names, types)
	}
	return false
}

// paramIsFile reports whether name is a parameter of fd of type *store.File.
func paramIsFile(fd *ast.FuncDecl, name string, names map[string]bool) bool {
	for _, f := range fd.Type.Params.List {
		for _, id := range f.Names {
			if id.Name == name {
				return isFileType(f.Type, names)
			}
		}
	}
	return false
}

// localIsFile reports whether name is assigned in fd, and every assignment to
// it gives a *store.File.
func localIsFile(fd *ast.FuncDecl, name string, names map[string]bool, types fileTypes) bool {
	assigned, all := false, true
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, l := range as.Lhs {
			id, ok := l.(*ast.Ident)
			if !ok || id.Name != name {
				continue
			}
			assigned = true
			if e := rhsOf(as, i); e == nil || !producesFile(e, names, types) {
				all = false
			}
		}
		return true
	})
	return assigned && all
}

// rhsOf returns the expression that gives the i-th left side of as, or nil. In a
// multiple assignment only the first left side has the first result of the call.
func rhsOf(as *ast.AssignStmt, i int) ast.Expr {
	switch {
	case len(as.Rhs) == len(as.Lhs):
		return as.Rhs[i]
	case len(as.Rhs) == 1 && i == 0:
		return as.Rhs[0]
	}
	return nil
}

// producesFile reports whether e is a call of store.NewFile, or of a function or
// method of the folder that returns a *store.File first.
func producesFile(e ast.Expr, names map[string]bool, types fileTypes) bool {
	c, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fn := c.Fun.(type) {
	case *ast.Ident:
		return types.funcs[fn.Name]
	case *ast.SelectorExpr:
		if x, ok := fn.X.(*ast.Ident); ok && names[x.Name] && fn.Sel.Name == "NewFile" {
			return true
		}
		return types.funcs[fn.Sel.Name]
	}
	return false
}

// pathIsParam reports whether the first argument of call is a parameter of the
// plain function fd. A method has no caller search, so it is never one.
func pathIsParam(call *ast.CallExpr, fd *ast.FuncDecl) bool {
	if call == nil || fd == nil || fd.Recv != nil || len(call.Args) == 0 {
		return false
	}
	id, ok := call.Args[0].(*ast.Ident)
	return ok && fieldListHas(fd.Type.Params, id.Name)
}

// unguardedWriters lists the store writes that do not go through File.Save or
// File.Replace yet. The key is the file and the function, with a space
// between them, as the lists above name them. The value is the reason. A
// store that moves to File removes its entries. An entry whose write is
// guarded, or gone, fails the guard.
var unguardedWriters = map[string]unguardedWriter{
	"internal/daemon/installs_saved.go foundInstalls.writeOptions": {reason: "a cache: a missing or damaged file costs one read of the options at the next start"},

	"internal/api/client/runinfo.go WriteRunInfo":          {reason: "written new for one run", callers: []string{"internal/daemon/daemon.go run", "internal/daemon/gatewayhost.go gatewayHost.updateRunFile"}},
	"internal/api/client/stoprecord.go WriteStopRecord":    {reason: "written new for one run", callers: []string{"internal/daemon/drain.go wiring.writeStopRecord"}},
	"internal/api/password/password.go Write":              {reason: "a person sets the password, and the new record replaces the old one on purpose", callers: []string{"internal/api/password_signin.go passwordGate.set", "internal/cli/password.go runPasswordSet"}},
	"internal/api/sessions.go sessionList.save":            {reason: "a request that ends every session replaces the file: File.Replace writes whatever its state"},
	"internal/bench/store.go Service.save":                 {reason: "one file per item"},
	"internal/chats/chats.go Store.writeLocked":            {reason: "reads before each write and refuses when the read fails"},
	"internal/cli/cert.go runCertExport":                   {reason: "written new for one run", callers: []string{"internal/cli/cert.go newCertExportCmd"}},
	"internal/config/file.go write":                        {reason: "reads before each write and refuses when the read fails", callers: []string{"internal/config/update.go fileLock.save", "internal/config/update.go fileLock.update"}},
	"internal/doctor/journal.go journal.save":              {reason: "reads before each write and refuses when the read fails"},
	"internal/engine/launch.go writeFile":                  {reason: "a plan writes its files new, and a key file of a start is made once", callers: []string{"internal/engine/launch.go LaunchPlan.WriteFiles"}},
	"internal/enginemgr/uv.go Installer.ensureUV":          {reason: "a cache"},
	"internal/fetch/download.go transfer.saveState":        {reason: "one file per item; a side file that cannot be read stops the download"},
	"internal/fetch/feed.go Client.writeFeedCache":         {reason: "a cache"},
	"internal/fleet/reattach.go writeFleetKey":             {reason: "a key file that is made once", callers: []string{"internal/fleet/start.go Manager.start"}},
	"internal/gateway/keys.go Keys.save":                   {reason: "reads before each write and refuses when the read fails"},
	"internal/hub/download.go Downloads.downloadFile":      {reason: "one file per item"},
	"internal/hub/download_folder.go writeRecord":          {reason: "one file per item", callers: []string{"internal/hub/download.go Downloads.Add", "internal/hub/download.go Downloads.download", "internal/hub/download_folder.go claimFolder"}},
	"internal/integrations/journal.go journal.save":        {reason: "reads before each write and refuses when the read fails"},
	"internal/integrations/service.go Service.Apply":       {reason: "the settings of another program, with a backup"},
	"internal/integrations/service.go Service.Undo":        {reason: "the settings of another program, with a backup"},
	"internal/integrations/service.go Service.putBack":     {reason: "the settings of another program, with a backup"},
	"internal/integrations/service.go Service.writeBackup": {reason: "the settings of another program, with a backup"},
	"internal/tlscert/manager.go writeCert":                {reason: "reads before each write and refuses when the read fails", callers: []string{"internal/tlscert/manager.go Manager.issue", "internal/tlscert/manager.go Manager.loadOrMakeAuthority"}},
	"internal/tlscert/tlscert.go Authority.issueLeaf":      {reason: "a key file that is made once"},
	"internal/tlscert/tlscert.go authorityOf":              {reason: "a key file that is made once", callers: []string{"internal/tlscert/manager.go loadAuthority", "internal/tlscert/tlscert.go newAuthority"}},
}

// unguardedWriter is one entry of unguardedWriters. callers are the functions
// that call the writer, as "file owner", one for each call. The list is required
// when the path of the write is a parameter of the writer, and it is checked
// whenever it is set. A plain function gets its callers in its folder and, when
// it is exported, in the other packages. A method has no caller search.
type unguardedWriter struct {
	reason  string
	callers []string
}

// TestEveryStoreFileIsGuarded fails when a store write of the product code is
// neither inside File.Save or File.Replace nor listed in unguardedWriters, when
// a listed write is guarded or gone, and when the callers of a listed writer
// differ from its list.
func TestEveryStoreFileIsGuarded(t *testing.T) {
	root := repoRoot(t)
	plain, secret, _, err := productStoreWriters(root)
	if err != nil {
		t.Fatalf("scan the product code: %v", err)
	}
	writes := slices.Concat(plain, secret)
	for _, msg := range checkGuard(writes, unguardedWriters) {
		t.Error(msg)
	}
	for _, msg := range checkCallers(root, writes, unguardedWriters) {
		t.Error(msg)
	}
}

// checkGuard compares the store writes with the unguarded entries. A write
// that is not guarded needs an entry. An entry needs an unguarded write. A
// writer whose path is a parameter needs its callers in its entry.
func checkGuard(writes []rawWriter, unguarded map[string]unguardedWriter) []string {
	var msgs []string
	found := map[string]bool{}
	for _, w := range writes {
		if w.guarded {
			continue
		}
		key := w.file + " " + w.fn
		entry, ok := unguarded[key]
		if !ok {
			msgs = append(msgs, fmt.Sprintf("store write outside File.Save and File.Replace: %s %s has %s at line %d. Move the write into a File, or add an entry to unguardedWriters with its reason.", w.file, w.fn, w.call, w.line))
			continue
		}
		found[key] = true
		if w.pathParam && len(entry.callers) == 0 {
			msgs = append(msgs, fmt.Sprintf("the path of the store write in %s %s is a parameter, so the callers of %s must be listed in unguardedWriters.", w.file, w.fn, w.fn))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(unguarded)) {
		if !found[key] {
			msgs = append(msgs, fmt.Sprintf("unguardedWriters entry has no unguarded store write: %s. Remove the entry.", key))
		}
	}
	return msgs
}

// checkCallers compares the callers of each writer that is found in writes and
// has a list in unguarded. A caller that is new or gone fails.
func checkCallers(root string, writes []rawWriter, unguarded map[string]unguardedWriter) []string {
	present := map[string]bool{}
	for _, w := range writes {
		present[w.file+" "+w.fn] = true
	}
	var msgs []string
	for _, key := range slices.Sorted(maps.Keys(unguarded)) {
		entry := unguarded[key]
		if len(entry.callers) == 0 || !present[key] {
			continue
		}
		file, fn, _ := strings.Cut(key, " ")
		found, err := writerCallers(root, file, fn)
		if err != nil {
			msgs = append(msgs, fmt.Sprintf("callers of %s: %v", key, err))
			continue
		}
		want := slices.Clone(entry.callers)
		slices.Sort(want)
		if !slices.Equal(found, want) {
			msgs = append(msgs, fmt.Sprintf("callers of %s differ from the list.\n\tfound: %q\n\tlist:  %q\nReview each caller, then change the entry in unguardedWriters.", key, found, want))
		}
	}
	return msgs
}

// writerCallers returns the callers of the plain function fn of file, as "file
// owner", sorted. The folder of file is searched, and for an exported function
// the other packages too. A method is not supported.
func writerCallers(root, file, fn string) ([]string, error) {
	if strings.Contains(fn, ".") {
		return nil, fmt.Errorf("the callers of a method are not searched")
	}
	local, err := callersOf(root, file, fn)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, c := range local {
		head, _, _ := strings.Cut(c, ": ")
		out = append(out, head)
	}
	if ast.IsExported(fn) {
		across, err := callersAcross(root, modulePrefix+path.Dir(file), fn)
		if err != nil {
			return nil, err
		}
		out = append(out, across...)
	}
	slices.Sort(out)
	return out, nil
}

// TestGuardPinsTheCallersOfAListedWriter plants an exported writer with a path
// parameter, two callers in its folder and one caller in another package. The
// list must name each caller. A new caller in the folder, a new caller in
// another package and a listed caller that is gone each fail.
func TestGuardPinsTheCallersOfAListedWriter(t *testing.T) {
	const writer = "package tlscert\n\nimport \"github.com/bambash/spork/internal/store\"\n\n" +
		"func WriteCert(path string, data []byte) error { return store.WriteFileAtomic(path, data, 0o600) }\n\n" +
		"func issue(p string) error { return WriteCert(p, nil) }\n\n" +
		"func renew(p string) error { return WriteCert(p, nil) }\n"
	const other = "package cli\n\nimport \"github.com/bambash/spork/internal/tlscert\"\n\n" +
		"func export(p string) error { return tlscert.WriteCert(p, nil) }\n"
	const key = "internal/tlscert/manager.go WriteCert"
	root := plantRepo(t, map[string]string{"internal/tlscert/manager.go": writer, "internal/cli/export.go": other})
	plain, secret, _, err := productStoreWriters(root)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	writes := slices.Concat(plain, secret)
	tests := []struct {
		name    string
		callers []string
		want    int
	}{
		{"the listed callers", []string{"internal/tlscert/manager.go issue", "internal/tlscert/manager.go renew", "internal/cli/export.go export"}, 0},
		{"a new caller in the folder", []string{"internal/tlscert/manager.go issue", "internal/cli/export.go export"}, 1},
		{"a new caller in another package", []string{"internal/tlscert/manager.go issue", "internal/tlscert/manager.go renew"}, 1},
		{"a listed caller that is gone", []string{"internal/tlscert/manager.go issue", "internal/tlscert/manager.go renew", "internal/cli/export.go export", "internal/cli/gone.go gone"}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unguarded := map[string]unguardedWriter{key: {reason: "test fixture", callers: tt.callers}}
			msgs := append(checkGuard(writes, unguarded), checkCallers(root, writes, unguarded)...)
			if len(msgs) != tt.want {
				t.Errorf("messages = %d, want %d: %q", len(msgs), tt.want, msgs)
			}
		})
	}
}

// TestGuardSeesAnUnguardedWrite plants a store write inside a Save closure and
// one outside it. The guard passes the first and fails the second. An entry
// for the guarded write fails too.
func TestGuardSeesAnUnguardedWrite(t *testing.T) {
	const src = `package prep

import "github.com/bambash/spork/internal/store"

func save(file *store.File, v int) error {
	return file.Save(func(path string) error { return store.WriteJSON(path, v, 0o600) })
}

func leak(v int) error {
	return store.WriteJSON("state/prep.json", v, 0o600)
}

func drop(file *store.File) error {
	return file.Replace(func(path string) error { return store.WriteJSON(path, nil, 0o600) })
}
`
	const file = "internal/prep/state.go"
	root := plantRepo(t, map[string]string{file: src})
	plain, secret, _, err := productStoreWriters(root)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	writes := slices.Concat(plain, secret)
	tests := []struct {
		name     string
		unguards map[string]unguardedWriter
		want     int
	}{
		{"no entry", map[string]unguardedWriter{}, 2},
		{"an entry for the unguarded write", map[string]unguardedWriter{file + " leak": {reason: "test fixture"}}, 1},
		{"entries for both unguarded writes", map[string]unguardedWriter{file + " leak": {reason: "test fixture"}, file + " drop": {reason: "test fixture"}}, 0},
		{"an entry for the guarded write", map[string]unguardedWriter{file + " save": {reason: "test fixture"}, file + " leak": {reason: "test fixture"}, file + " drop": {reason: "test fixture"}}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := checkGuard(writes, tt.unguards)
			if len(msgs) != tt.want {
				t.Errorf("messages = %d, want %d: %q", len(msgs), tt.want, msgs)
			}
		})
	}
}

// TestGuardChecksTheReceiverAndThePath plants a Save with a closure that writes
// in each form that the guard must refuse, and in each form that it must
// accept. A refused form gives a message with no entry in unguardedWriters.
func TestGuardChecksTheReceiverAndThePath(t *testing.T) {
	const head = "package prep\n\nimport \"github.com/bambash/spork/internal/store\"\n\n"
	tests := []struct {
		name  string
		body  string
		fails bool
	}{
		{"Save of a type that is not a File", `type notFile struct{}

func (notFile) Save(write func(string) error) error { return nil }

func save(other notFile) error {
	return other.Save(func(path string) error { return store.WriteJSON(path, 1, 0o600) })
}
`, true},
		{"Save closure that writes to another path", `func save(file *store.File, other string) error {
	return file.Save(func(path string) error { return store.WriteJSON(other, 1, 0o600) })
}
`, true},
		{"Save closure that writes to path + .bak", `func save(file *store.File) error {
	return file.Save(func(path string) error { return store.WriteJSON(path+".bak", 1, 0o600) })
}
`, true},
		{"Save closure that assigns path first", `func save(file *store.File) error {
	return file.Save(func(path string) error {
		path = path + "x"
		return store.WriteJSON(path, 1, 0o600)
	})
}
`, true},
		{"Save closure in a closure that shadows path", `func save(file *store.File) error {
	return file.Save(func(path string) error {
		return func(path string) error { return store.WriteJSON(path, 1, 0o600) }("other")
	})
}
`, true},
		{"File as a parameter", `func save(file *store.File) error {
	return file.Save(func(path string) error { return store.WriteJSON(path, 1, 0o600) })
}
`, false},
		{"File as a field", `type holder struct{ file *store.File }

func (h *holder) save() error {
	return h.file.Save(func(path string) error { return store.WriteJSON(path, 1, 0o600) })
}
`, false},
		{"File as a local of NewFile", `func save() error {
	file := store.NewFile("state/prep.json", store.FileOptions{})
	return file.Save(func(path string) error { return store.WriteJSON(path, 1, 0o600) })
}
`, false},
		{"File as the result of a method", `type holder struct{}

func (h *holder) open() (*store.File, error) { return nil, nil }

func save(h *holder) error {
	file, _ := h.open()
	return file.Save(func(path string) error { return store.WriteJSON(path, 1, 0o600) })
}
`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := plantRepo(t, map[string]string{"internal/prep/state.go": head + tt.body})
			plain, secret, _, err := productStoreWriters(root)
			if err != nil {
				t.Fatalf("scan: %v", err)
			}
			msgs := checkGuard(slices.Concat(plain, secret), nil)
			if (len(msgs) > 0) != tt.fails {
				t.Errorf("messages = %q, want a refusal: %v", msgs, tt.fails)
			}
		})
	}
}

// storeSelector returns the selector of a write function of store, with the
// name of the function, when expr is one. names holds the names of the store
// import in the file.
func storeSelector(expr ast.Expr, names map[string]bool) (*ast.SelectorExpr, string, bool) {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return nil, "", false
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok || !names[x.Name] {
		return nil, "", false
	}
	if !plainStoreWrites[sel.Sel.Name] && !secretStoreWrites[sel.Sel.Name] {
		return nil, "", false
	}
	return sel, sel.Sel.Name, true
}

// mergeField records that a field holds the write function fn. A field that
// holds both classes of write is plain, so the plain entry counts it.
func mergeField(fields map[string]string, name, fn string) {
	if old, ok := fields[name]; ok && !secretStoreWrites[old] {
		return
	}
	fields[name] = fn
}

// storeFieldsIn returns the struct fields of file that hold a write function
// of store, by field name, with the function name. A write function is held
// only as the value of an exported-free, unexported struct field: in a
// keyed composite literal of a struct type, or on the right side of an
// assignment to a selector. Any other use of a write function as a value is a
// problem. So is a store write in a map literal or an exported field.
func storeFieldsIn(fset *token.FileSet, file *ast.File) (fields map[string]string, problems []string, err error) {
	names, imported, err := importNames(fset, file, storeImport, "store", "writes")
	if err != nil {
		return nil, nil, err
	}
	fields = map[string]string{}
	if !imported {
		return fields, nil, nil
	}
	calls := callsOf(file)
	accepted := map[*ast.SelectorExpr]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			_, isMap := n.Type.(*ast.MapType)
			for _, el := range n.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok || isMap {
					continue
				}
				key, isIdent := kv.Key.(*ast.Ident)
				sel, fn, ok := storeSelector(kv.Value, names)
				if !ok || !isIdent || ast.IsExported(key.Name) || key.Name == "_" {
					continue
				}
				accepted[sel] = true
				mergeField(fields, key.Name, fn)
			}
		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				if i >= len(n.Rhs) {
					break
				}
				ls, ok := lhs.(*ast.SelectorExpr)
				if !ok || ast.IsExported(ls.Sel.Name) {
					continue
				}
				sel, fn, ok := storeSelector(n.Rhs[i], names)
				if !ok {
					continue
				}
				accepted[sel] = true
				mergeField(fields, ls.Sel.Name, fn)
			}
		}
		return true
	})
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if _, _, isWrite := storeSelector(sel, names); !isWrite {
			return true
		}
		if _, isCall := calls[sel]; !isCall && !accepted[sel] {
			problems = append(problems, fmt.Sprintf("line %d: store write %s is used as a value outside an unexported struct field. Call it directly, or store it in an unexported struct field.", fset.Position(sel.Pos()).Line, callText(fset, sel)))
		}
		return true
	})
	return fields, problems, nil
}

// fieldWritesIn returns each use in file of a field in fields: a selector with
// the field's name, called or not. A use of a field that holds a plain write
// is a plain write, and a use of a secret field is a secret write. The
// function that holds the use names it.
func fieldWritesIn(fset *token.FileSet, file *ast.File, fields map[string]string, types fileTypes) (plain, secret []rawWriter) {
	if len(fields) == 0 {
		return nil, nil
	}
	calls := callsOf(file)
	guarded := guardedCalls(file, types)
	for _, decl := range file.Decls {
		fn := declName(decl)
		fd, _ := decl.(*ast.FuncDecl)
		ast.Inspect(decl, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			holds, ok := fields[sel.Sel.Name]
			if !ok {
				return true
			}
			w := useOf(fset, calls, sel, fn, callText(fset, sel))
			w.guarded = guarded[sel.Sel.Pos()]
			w.pathParam = pathIsParam(calls[sel], fd)
			if secretStoreWrites[holds] {
				secret = append(secret, w)
			} else {
				plain = append(plain, w)
			}
			return true
		})
	}
	return plain, secret
}

// storeWritesIn returns the uses in file of the plain writes and of the named
// secret writes of store. A use counts as a value too. A file without the
// store import has no use. A dot import of store is an error.
func storeWritesIn(fset *token.FileSet, file *ast.File, types fileTypes) (plain, secret []rawWriter, err error) {
	names, imported, err := importNames(fset, file, storeImport, "store", "writes")
	if err != nil {
		return nil, nil, err
	}
	if !imported {
		return nil, nil, nil
	}
	calls := callsOf(file)
	guarded := guardedCalls(file, types)
	for _, decl := range file.Decls {
		fn := declName(decl)
		fd, _ := decl.(*ast.FuncDecl)
		ast.Inspect(decl, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			x, ok := sel.X.(*ast.Ident)
			if !ok || !names[x.Name] {
				return true
			}
			w := useOf(fset, calls, sel, fn, x.Name+"."+sel.Sel.Name)
			w.guarded = guarded[sel.Sel.Pos()]
			w.pathParam = pathIsParam(calls[sel], fd)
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

// checkRawWriters compares the raw writes with the list. A write that is a
// function value fails: it is never allowed. The other writes are compared
// with the entries by their text, in order.
func checkRawWriters(writers []rawWriter, allowed []allowedWriter) []string {
	var msgs []string
	var calls []rawWriter
	for _, w := range writers {
		if w.value {
			msgs = append(msgs, fmt.Sprintf("raw file write as a value: %s %s uses %s at line %d. Call it directly.", w.file, w.fn, w.call, w.line))
			continue
		}
		calls = append(calls, w)
	}
	msgs = append(msgs, checkWriters(calls, allowed, writerTexts{
		unlisted: func(w rawWriter, found []string) string {
			return fmt.Sprintf("raw file write outside the store: %s %s has %d (first: %s at line %d). Write a secret with store.WriteSecretFile or store.WriteSecretJSON. Any other file needs an entry in rawWriteAllowed, with its reason.", w.file, w.fn, len(found), w.call, w.line)
		},
		differ: func(w rawWriter, found, want []string) string {
			return fmt.Sprintf("raw file writes in %s %s differ from the list.\n\tfound: %q\n\tlist:  %q\nChange the calls in rawWriteAllowed after review.", w.file, w.fn, found, want)
		},
		stale: func(a allowedWriter) string {
			return fmt.Sprintf("rawWriteAllowed entry has no raw write: %s %s. Remove the entry.", a.file, a.fn)
		},
	})...)
	return msgs
}

// writerTexts are the three messages of checkWriters.
type writerTexts struct {
	unlisted func(w rawWriter, calls []string) string
	differ   func(w rawWriter, found, want []string) string
	stale    func(a allowedWriter) string
}

// checkWriters compares the writes with a list. The writes of a function are
// its calls, in order, by text. A function with writes that the list does not
// give, or gives other calls for, fails. An entry with no write in its
// function fails too, so the list stays current. w in each message is the
// first write of its function.
func checkWriters(writers []rawWriter, allowed []allowedWriter, texts writerTexts) []string {
	type key struct{ file, fn string }
	calls := map[key][]string{}
	first := map[key]rawWriter{}
	var order []key
	for _, w := range writers {
		k := key{w.file, w.fn}
		if _, ok := first[k]; !ok {
			first[k] = w
			order = append(order, k)
		}
		calls[k] = append(calls[k], w.text)
	}
	var msgs []string
	for _, k := range order {
		w := first[k]
		i := slices.IndexFunc(allowed, func(a allowedWriter) bool { return a.file == k.file && a.fn == k.fn })
		if i < 0 {
			msgs = append(msgs, texts.unlisted(w, calls[k]))
			continue
		}
		if want := allowed[i].calls; !slices.Equal(calls[k], want) {
			msgs = append(msgs, texts.differ(w, calls[k], want))
		}
	}
	for _, a := range allowed {
		if _, ok := calls[key{a.file, a.fn}]; !ok {
			msgs = append(msgs, texts.stale(a))
		}
	}
	return msgs
}

// checkStoreWriters compares the uses of store with the two lists. A plain
// write needs an entry in plainAllowed, with its calls and its data or
// callers. A named secret write needs an entry in secretWanted, and each
// entry in secretWanted needs one.
func checkStoreWriters(plain, secret []rawWriter, plainAllowed []plainWriter, secretWanted []allowedWriter) []string {
	plainList := make([]allowedWriter, len(plainAllowed))
	for i, p := range plainAllowed {
		plainList[i] = p.allowedWriter
	}
	msgs := checkWriters(plain, plainList, writerTexts{
		unlisted: func(w rawWriter, found []string) string {
			return fmt.Sprintf("plain store write: %s %s has %d (first: %s at line %d). Write a secret with store.WriteSecretFile or store.WriteSecretJSON. Any other file needs an entry in plainStoreWriters, with its reason.", w.file, w.fn, len(found), w.call, w.line)
		},
		differ: func(w rawWriter, found, want []string) string {
			return fmt.Sprintf("plain store writes in %s %s differ from the list.\n\tfound: %q\n\tlist:  %q\nChange the calls in plainStoreWriters after review.", w.file, w.fn, found, want)
		},
		stale: func(a allowedWriter) string {
			return fmt.Sprintf("plainStoreWriters entry has no plain store write: %s %s. Remove the entry.", a.file, a.fn)
		},
	})
	msgs = append(msgs, checkWriters(secret, secretWanted, writerTexts{
		unlisted: func(w rawWriter, found []string) string {
			return fmt.Sprintf("named secret write outside the list: %s %s has %d (first: %s at line %d). Add an entry to secretWriters.", w.file, w.fn, len(found), w.call, w.line)
		},
		differ: func(w rawWriter, found, want []string) string {
			return fmt.Sprintf("named secret writes in %s %s differ from the list.\n\tfound: %q\n\tlist:  %q\nA secret file is written with the named write only.", w.file, w.fn, found, want)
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
		{"CopyFS", header + "func key() { _ = os.CopyFS(\"d\", nil) }\n", []string{"key:os.CopyFS"}},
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
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "p.go", tt.src, 0)
			if err != nil {
				t.Fatalf("parse the fixture: %v", err)
			}
			got, err := rawWritesIn(fset, file)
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

// TestRawWriteGuardCalls plants writes in a function of a package and runs
// the guard's check on them. A planted write in a new function fails. A
// second write in a listed function fails. The list's own calls pass.
func TestRawWriteGuardCalls(t *testing.T) {
	const file = "internal/newfeature/save.go"
	planted := rawWriter{file: file, fn: "saveToken", call: "os.WriteFile", text: `os.WriteFile("k", nil, 0o600)`, line: 9}
	if msgs := checkRawWriters([]rawWriter{planted}, rawWriteAllowed); len(msgs) == 0 {
		t.Fatal("a planted raw write outside the list passed the guard")
	} else if !strings.Contains(msgs[0], file+" saveToken") {
		t.Errorf("the message does not name the function: %q", msgs[0])
	}

	one := []allowedWriter{{file, "saveToken", []string{planted.text}, "test fixture"}}
	if msgs := checkRawWriters([]rawWriter{planted}, one); len(msgs) != 0 {
		t.Errorf("a listed write with its calls was reported: %q", msgs)
	}
	second := rawWriter{file: file, fn: "saveToken", call: "method Create", text: `f.Create("k")`, line: 12}
	if msgs := checkRawWriters([]rawWriter{planted, second}, one); len(msgs) != 1 {
		t.Errorf("a second write in a listed function was not reported once: %q", msgs)
	}
	if msgs := checkRawWriters(nil, one); len(msgs) != 1 {
		t.Errorf("an entry with no raw write was not reported: %q", msgs)
	}
}

// TestRawWriteGuardSeesAReplacedWrite checks that a write that keeps the
// count but changes the call fails the guard. The list holds one call of
// os.WriteFile for the function.
func TestRawWriteGuardSeesAReplacedWrite(t *testing.T) {
	const file, fn = "internal/prep/service.go", "Service.checkLinks"
	listed := `os.WriteFile("k", nil, 0o600)`
	allowed := []allowedWriter{{file, fn, []string{listed}, "test fixture"}}
	write := func(text string) rawWriter {
		return rawWriter{file: file, fn: fn, call: "os.WriteFile", text: text, line: 5}
	}
	tests := []struct {
		name  string
		found []rawWriter
		want  int
	}{
		{"the same call", []rawWriter{write(listed)}, 0},
		{"the same count and another call", []rawWriter{{file: file, fn: fn, call: "os.Create", text: `os.Create("k")`, line: 5}}, 1},
		{"the same call and another argument", []rawWriter{write(`os.WriteFile("k", nil, 0o644)`)}, 1},
		{"two calls in another order", []rawWriter{write(`os.WriteFile("k2", nil, 0o600)`), write(listed)}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := checkRawWriters(tt.found, allowed)
			if len(msgs) != tt.want {
				t.Errorf("messages = %d, want %d: %q", len(msgs), tt.want, msgs)
			}
		})
	}
}

// TestRawWriteGuardFindsAWriteAddedToAnAllowedFunction runs the full scan
// on a planted repository layout. A second raw write in an allowed function
// fails the guard.
func TestRawWriteGuardFindsAWriteAddedToAnAllowedFunction(t *testing.T) {
	src := "package prep\n\nimport \"os\"\n\nfunc (s *Service) checkLinks(a string) error {\n\tif err := os.WriteFile(a, nil, 0o600); err != nil {\n\t\treturn err\n\t}\n\treturn os.WriteFile(a+\"2\", nil, 0o600)\n}\n"
	root := plantRepo(t, map[string]string{"internal/prep/service.go": src})
	writers, err := productWriters(root)
	if err != nil {
		t.Fatalf("productWriters: %v", err)
	}
	allowed := []allowedWriter{{"internal/prep/service.go", "Service.checkLinks", []string{"os.WriteFile(a, nil, 0o600)"}, "test fixture"}}
	msgs := checkRawWriters(writers, allowed)
	if len(msgs) != 1 || !strings.Contains(msgs[0], "internal/prep/service.go Service.checkLinks") {
		t.Errorf("the grown function was not reported once: %d messages", len(msgs))
	}
}

// TestRawWriteGuardRefusesAWriteFunctionAsAValue checks that an os write
// function that is stored as a value fails the guard, even in a file that
// stores it in a struct field.
func TestRawWriteGuardRefusesAWriteFunctionAsAValue(t *testing.T) {
	src := "package p\n\nimport \"os\"\n\nfunc key() { w := os.WriteFile; _ = w }\n"
	root := plantRepo(t, map[string]string{"internal/x/x.go": src})
	writers, err := productWriters(root)
	if err != nil {
		t.Fatalf("productWriters: %v", err)
	}
	msgs := checkRawWriters(writers, nil)
	if len(msgs) != 1 || !strings.Contains(msgs[0], "as a value") {
		t.Errorf("the function value was not refused once: %q", msgs)
	}
}

// TestDotImportOfOsFails checks that a file with a dot import of os fails the
// scan: the names of os would be hidden from the guard.
func TestDotImportOfOsFails(t *testing.T) {
	src := "package p\n\nimport . \"os\"\n\nfunc key() { _ = WriteFile(\"k\", nil, 0o600) }\n"
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatalf("parse the fixture: %v", err)
	}
	if _, err := rawWritesIn(fset, file); err == nil {
		t.Fatal("a dot import of os was accepted")
	}
}

// TestEverySecretFileUsesTheNamedWrite checks the writes through store in the
// product code. A secret file is written with WriteSecretFile or
// WriteSecretJSON, and any other write through store has an entry with its
// reason. The entries of the plain writers that take opaque bytes name their
// callers.
func TestEverySecretFileUsesTheNamedWrite(t *testing.T) {
	root := repoRoot(t)
	plain, secret, problems, err := productStoreWriters(root)
	if err != nil {
		t.Fatalf("scan the product code: %v", err)
	}
	if len(plain) == 0 || len(secret) == 0 {
		t.Fatal("the scan found no store write of one kind: the guard looks at the wrong folder")
	}
	for _, msg := range problems {
		t.Error(msg)
	}
	for _, msg := range checkStoreWriters(plain, secret, plainStoreWriters, secretWriters) {
		t.Error(msg)
	}
	for _, msg := range checkPlainEntries(root, plainStoreWriters) {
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
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "p.go", tt.src, 0)
			if err != nil {
				t.Fatalf("parse the fixture: %v", err)
			}
			plain, secret, err := storeWritesIn(fset, file, fileTypes{})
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
	named := rawWriter{file: file, fn: fn, call: "store.WriteSecretJSON", text: `store.WriteSecretJSON("k", nil)`, line: 9}
	plainWrite := rawWriter{file: file, fn: fn, call: "store.WriteJSON", text: `store.WriteJSON("k", nil, 0o600)`, line: 10}
	secretWanted := []allowedWriter{{file, fn, []string{named.text}, "test fixture"}}
	tests := []struct {
		name         string
		plain        []rawWriter
		secret       []rawWriter
		plainAllowed []plainWriter
		want         int
	}{
		{"named write", nil, []rawWriter{named}, nil, 0},
		{"plain write instead of the named write", []rawWriter{plainWrite}, nil, nil, 2},
		{"no store write at all", nil, nil, nil, 1},
		{"a named write and a plain write in one function", []rawWriter{plainWrite}, []rawWriter{named}, nil, 1},
		{"a named write in an unlisted function", nil, []rawWriter{{file: file, fn: "other", call: "store.WriteSecretJSON", text: `store.WriteSecretJSON("k", nil)`, line: 12}}, nil, 2},
		{"a stale plain entry", nil, []rawWriter{named}, []plainWriter{{allowedWriter{file, fn, []string{plainWrite.text}, "test fixture"}, dataLocal, nil}}, 1},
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

// TestGuardSeesASecretPassedToAPlainWriter checks the callers of a plain
// writer that takes opaque bytes. A new call, a changed argument and a use
// as a value each fail. The listed calls pass.
func TestGuardSeesASecretPassedToAPlainWriter(t *testing.T) {
	const writer = "func writeCert(path string, data []byte) error { return nil }\n"
	const owner = "package tlscert\n\n" + writer + "\nfunc (m *Manager) issue(der []byte) {\n\t_ = writeCert(m.file, der)\n}\n"
	entry := func(callers ...string) []plainWriter {
		return []plainWriter{{allowedWriter{"internal/tlscert/manager.go", "writeCert", nil, "a certificate is public"}, "", callers}}
	}
	listed := []string{"internal/tlscert/manager.go Manager.issue: writeCert(m.file, der)"}
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"the listed call", owner, 0},
		{"a new call", owner + "\nfunc (m *Manager) other(key []byte) { _ = writeCert(m.file, key) }\n", 1},
		{"a changed argument", strings.Replace(owner, "writeCert(m.file, der)", "writeCert(m.file, append(der, 1))", 1), 1},
		{"the writer as a value", owner + "\nfunc (m *Manager) keep() { f := writeCert; _ = f }\n", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := plantRepo(t, map[string]string{"internal/tlscert/manager.go": tt.src})
			msgs := checkPlainEntries(root, entry(listed...))
			if len(msgs) != tt.want {
				t.Errorf("messages = %d, want %d: %q", len(msgs), tt.want, msgs)
			}
		})
	}
}

// TestGuardFollowsAWriteField checks a store write that a struct field holds.
// The literal and the assignment both count. A second use of the field fails,
// a changed argument fails, and a field with the named write counts as secret.
func TestGuardFollowsAWriteField(t *testing.T) {
	const facts = "internal/fleet/factsfile.go"
	const body = `package fleet

import "github.com/bambash/spork/internal/store"

type savedFacts struct {
	write func(string, []byte, uint32) error
	path  string
}

func openSavedFacts(p string) *savedFacts {
	return &savedFacts{write: store.WriteFileAtomic, path: p}
}

func (s *savedFacts) set(data []byte) error {
	return s.write(s.path, data, 0o600)
}
`
	plainOK := []plainWriter{
		{allowedWriter{facts, "openSavedFacts", []string{"store.WriteFileAtomic"}, "r"}, dataLocal, nil},
		{allowedWriter{facts, "savedFacts.set", []string{"s.write(s.path, data, 0o600)"}, "r"}, "internal/fleet.savedFacts", nil},
	}
	tests := []struct {
		name   string
		src    string
		plain  []plainWriter
		secret []allowedWriter
		want   int
	}{
		{"the listed field", body, plainOK, nil, 0},
		{"a second use of the field", strings.Replace(body, "return s.write(s.path, data, 0o600)", "if err := s.write(s.path, data, 0o600); err != nil {\n\t\treturn err\n\t}\n\treturn s.write(s.path, data, 0o600)", 1), plainOK, nil, 1},
		{"a changed argument", strings.Replace(body, "0o600)\n}", "0o644)\n}", 1), plainOK, nil, 1},
		{"a field with the named write", strings.ReplaceAll(body, "store.WriteFileAtomic", "store.WriteSecretFile"), nil, []allowedWriter{
			{facts, "openSavedFacts", []string{"store.WriteSecretFile"}, "test fixture"},
			{facts, "savedFacts.set", []string{"s.write(s.path, data, 0o600)"}, "test fixture"},
		}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := plantRepo(t, map[string]string{facts: tt.src})
			plain, secret, problems, err := productStoreWriters(root)
			if err != nil {
				t.Fatalf("scan: %v", err)
			}
			msgs := checkStoreWriters(plain, secret, tt.plain, tt.secret)
			msgs = append(problems, msgs...)
			if len(msgs) != tt.want {
				t.Errorf("messages = %d, want %d: %q", len(msgs), tt.want, msgs)
			}
		})
	}
}

// TestGuardRefusesAWriteFunctionAsAValue checks that a write function of store
// that is used in a place the guard cannot follow fails the scan.
func TestGuardRefusesAWriteFunctionAsAValue(t *testing.T) {
	const header = "package x\n\nimport \"github.com/bambash/spork/internal/store\"\n\nvar _ = store.ReadJSON\n\n"
	tests := []struct {
		name string
		body string
	}{
		{"local variable", "func key() { w := store.WriteJSON; _ = w }\n"},
		{"package variable", "var keep = store.WriteJSON\n"},
		{"argument", "func run(f any) {}\n\nfunc key() { run(store.WriteJSON) }\n"},
		{"return value", "func key() any { return store.WriteJSON }\n"},
		{"positional literal", "type s struct{ f any }\n\nfunc key() s { return s{store.WriteJSON} }\n"},
		{"map literal", "func key() map[string]any { return map[string]any{\"w\": store.WriteJSON} }\n"},
		{"exported field", "type s struct{ Write any }\n\nfunc key() s { return s{Write: store.WriteJSON} }\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := plantRepo(t, map[string]string{"internal/x/x.go": header + tt.body})
			_, _, problems, err := productStoreWriters(root)
			if err != nil {
				t.Fatalf("scan: %v", err)
			}
			if len(problems) == 0 {
				t.Error("the write function used as a value was accepted")
			}
		})
	}
}

// TestEveryStoreFunctionIsClassified checks that each exported function of the
// real store package is in one of the three lists.
func TestEveryStoreFunctionIsClassified(t *testing.T) {
	problems, err := classifyStore(".")
	if err != nil {
		t.Fatalf("scan store: %v", err)
	}
	for _, msg := range problems {
		t.Error(msg)
	}
}

// TestStoreClassificationSeesANewFunction plants a store package with a new
// exported function, method or variable, and lists that do not classify it.
func TestStoreClassificationSeesANewFunction(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		lists []map[string]bool
		want  int
	}{
		{"a function", "package store\n\nfunc Stash() {}\n", []map[string]bool{{}, {}, {}}, 1},
		{"a method", "package store\n\ntype K struct{}\n\nfunc (K) Save() {}\n", []map[string]bool{{}, {}, {}}, 1},
		{"a variable", "package store\n\nvar Default = 1\n", []map[string]bool{{}, {}, {}}, 1},
		{"a name with no declaration", "package store\n", []map[string]bool{{"WriteJSON": true}, {}, {}}, 1},
		{"a name in two lists", "package store\n\nfunc Stash() {}\n", []map[string]bool{{"Stash": true}, {"Stash": true}, {}}, 1},
		{"an unexported function is not classified", "package store\n\nfunc stash() {}\n", []map[string]bool{{}, {}, {}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "store.go"), []byte(tt.src), 0o600); err != nil {
				t.Fatal(err)
			}
			msgs, err := classifyExports(dir, tt.lists...)
			if err != nil {
				t.Fatalf("classify: %v", err)
			}
			if len(msgs) != tt.want {
				t.Errorf("messages = %d, want %d: %q", len(msgs), tt.want, msgs)
			}
		})
	}
}

// classifyStore checks the exported names of the package in dir against the
// three lists of store writes. Each exported function, method and package
// variable is in exactly one list, and each name in a list is declared.
func classifyStore(dir string) ([]string, error) {
	return classifyExports(dir, plainStoreWrites, secretStoreWrites, storeNoWrites)
}

// classifyExports returns a problem for each exported name of the non-test Go
// files in dir that the lists do not classify exactly once, and for each name
// in a list that no file declares.
func classifyExports(dir string, lists ...map[string]bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	exported := map[string]bool{}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if ast.IsExported(d.Name.Name) {
					exported[funcName(d)] = true
				}
			case *ast.GenDecl:
				if d.Tok != token.VAR {
					continue
				}
				for _, spec := range d.Specs {
					for _, id := range spec.(*ast.ValueSpec).Names {
						if ast.IsExported(id.Name) {
							exported[id.Name] = true
						}
					}
				}
			}
		}
	}
	var msgs []string
	for _, name := range slices.Sorted(maps.Keys(exported)) {
		n := 0
		for _, l := range lists {
			if l[name] {
				n++
			}
		}
		switch {
		case n == 0:
			msgs = append(msgs, fmt.Sprintf("exported function of store is not classified: %s. Add it to plainStoreWrites, secretStoreWrites or storeNoWrites.", name))
		case n > 1:
			msgs = append(msgs, fmt.Sprintf("exported function of store is in %d lists: %s. Keep it in one.", n, name))
		}
	}
	for _, l := range lists {
		for _, name := range slices.Sorted(maps.Keys(l)) {
			if !exported[name] {
				msgs = append(msgs, fmt.Sprintf("a list names a function that store does not declare: %s. Remove the name.", name))
			}
		}
	}
	return msgs, nil
}

// isOSName reports whether x is an identifier that names an os import.
func isOSName(isIdent bool, x *ast.Ident, osNames map[string]bool) bool {
	return isIdent && osNames[x.Name]
}

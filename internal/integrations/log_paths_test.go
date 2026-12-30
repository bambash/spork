package integrations

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestLogLinesHoldNoPath reads the code of the package and proves that no log
// line has an attribute for a path, and that each error it logs goes through
// causeOf. The error of the system holds the full path of the file, and the
// path of a settings folder names the person.
func TestLogLinesHoldNoPath(t *testing.T) {
	// The error of the key service names a key and no file.
	keyService := map[string]bool{"an integration could not revoke its API key": true}
	banned := map[string]bool{"path": true, "file": true, "folder": true, "dir": true, "backup": true, "copy": true}
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	set := token.NewFileSet()
	lines := 0
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isLogCall(call) {
				return true
			}
			lines++
			at := set.Position(call.Pos())
			message := ""
			for i, arg := range call.Args {
				text, isText := literal(arg)
				if !isText {
					continue
				}
				if message == "" {
					message = text
					continue
				}
				if banned[text] {
					t.Errorf("%s: the log line %q has the attribute %q, which holds a path", at, message, text)
				}
				if text != "error" || i+1 >= len(call.Args) || keyService[message] {
					continue
				}
				if name, ok := call.Args[i+1].(*ast.Ident); ok && name.Name == "err" {
					t.Errorf("%s: the log line %q logs err itself, want causeOf(err)", at, message)
				}
			}
			return true
		})
	}
	if lines < 10 {
		t.Fatalf("the test found %d log lines in the package, want at least 10", lines)
	}
}

// isLogCall reports whether call is a method of the logger of the service,
// such as s.log.Warn.
func isLogCall(call *ast.CallExpr) bool {
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	field, ok := method.X.(*ast.SelectorExpr)
	return ok && field.Sel.Name == "log"
}

// literal returns the text of a string literal.
func literal(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(lit.Value)
	return text, err == nil
}

// TestApplyAndUndoLogNoPath proves that an apply and an undo write their log
// lines without the folder or the name of the settings file, for a file that
// was there before and for a file that Spork made.
func TestApplyAndUndoLogNoPath(t *testing.T) {
	for _, exists := range []bool{true, false} {
		e := newTestEnv(t)
		e.install(t)
		if exists {
			writeFile(t, e.settingsPath(), sampleSettings)
		}
		e.previewAndApply(t)
		if _, err := e.svc.Undo(context.Background(), "claude-code"); err != nil {
			t.Fatal(err)
		}
		logs := e.logs.String()
		for _, want := range []string{"an integration was applied", "an integration was undone"} {
			if !strings.Contains(logs, want) {
				t.Errorf("exists=%v: the log has no line %q:\n%s", exists, want, logs)
			}
		}
		for _, part := range []string{".claude", "settings.json", "spork-backup"} {
			if strings.Contains(logs, part) {
				t.Errorf("exists=%v: the log holds %q, a part of the path:\n%s", exists, part, logs)
			}
		}
	}
}

// TestUndoSaysWhenTheCopyStays proves that an undo which cannot remove the
// copy of the old file still puts the file back, names the copy in a note,
// and writes a log line without the path.
func TestUndoSaysWhenTheCopyStays(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	backup := e.settingsPath() + ".spork-backup-20260102T030405Z"
	e.svc.remove = func(path string) error {
		return &fs.PathError{Op: "remove", Path: path, Err: syscall.EACCES}
	}

	result, err := e.svc.Undo(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, e.settingsPath()); got != sampleSettings {
		t.Errorf("undo did not restore the file:\n%s", got)
	}
	named := false
	for _, note := range result.Notes {
		if strings.Contains(note, "could not delete its copy") && strings.Contains(note, backup) {
			named = true
		}
	}
	if !named {
		t.Errorf("the notes = %q, want one that names the copy %s", result.Notes, backup)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, "could not remove the copy of its settings file") {
		t.Errorf("the log has no line for the copy that stays:\n%s", logs)
	}
	if strings.Contains(logs, "settings.json") || strings.Contains(logs, ".claude") {
		t.Errorf("the log holds a part of the path:\n%s", logs)
	}
}

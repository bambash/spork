package integrations

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// logMethods are the methods of a logger that write a line.
var logMethods = map[string]bool{
	"Debug": true, "DebugContext": true, "Info": true, "InfoContext": true,
	"Warn": true, "WarnContext": true, "Error": true, "ErrorContext": true,
	"Log": true, "LogAttrs": true,
	// A logger that carries attributes writes them on every line, where the rule cannot see them.
	"With": true, "WithGroup": true,
}

// logKeys are the attributes that a log line of the package can hold. None of
// them holds a path. A new attribute needs a place here, and a reason why it
// names no file.
var logKeys = map[string]bool{"integration": true, "error": true, "key": true, "count": true}

// TestLogLinesHoldNoPath reads the code of the package and of the packages
// under it, and proves the form of each log line: a fixed message, then pairs
// of a known attribute and a value, and each error through causeOf. The error
// of the system holds the full path of the file, and the path of a settings
// folder names the person.
func TestLogLinesHoldNoPath(t *testing.T) {
	set := token.NewFileSet()
	lines := 0
	err := filepath.WalkDir(".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isLogCall(call) {
				return true
			}
			lines++
			for _, fault := range logFaults(call) {
				t.Errorf("%s: %s", set.Position(call.Pos()), fault)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if lines < 10 {
		t.Fatalf("the test found %d log lines in the package, want at least 10", lines)
	}
}

// TestLogFaultsFindsEachForm proves that the rule of the log lines refuses each
// way that a path can reach a line, and accepts the form that the package uses.
func TestLogFaultsFindsEachForm(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{"the form of the package", `s.log.Warn("a file cannot be read", "integration", id, "error", causeOf(err))`, ""},
		{"a cause that is a text already", `s.log.Warn("a file cannot be read", "integration", id, "error", cause)`, ""},
		{"a context first", `s.log.InfoContext(ctx, "an integration was applied", "integration", id, "key", entry.KeyID)`, ""},
		{"a path attribute", `s.log.Warn("a file cannot be read", "integration", id, "path", path)`, "attribute"},
		{"an attribute with another name", `s.log.Warn("a file cannot be read", "location", path)`, "attribute"},
		{"the error itself", `s.log.Warn("a file cannot be read", "error", err)`, "causeOf"},
		{"the text of the error", `s.log.Warn("a file cannot be read", "error", err.Error())`, "causeOf"},
		{"an error with another name", `s.log.Warn("a file cannot be read", "error", failure)`, "causeOf"},
		{"an attribute as a value", `s.log.Warn("a file cannot be read", slog.String("path", path))`, "attribute"},
		{"a message that is put together", `s.log.Warn("cannot read " + path)`, "message"},
		{"a formatted message", `s.log.Warn(fmt.Sprintf("cannot read %s", path))`, "message"},
		{"the default logger", `slog.Default().Warn("a file cannot be read", "path", path)`, "attribute"},
		{"a logger under another name", `log.Warn("a file cannot be read", "error", err)`, "causeOf"},
		{"a logger that carries a path", `s.log.With("path", path)`, "carries"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expr, err := parser.ParseExpr(tt.line)
			if err != nil {
				t.Fatal(err)
			}
			call, ok := expr.(*ast.CallExpr)
			if !ok || !isLogCall(call) {
				t.Fatalf("%s is not seen as a log line", tt.line)
			}
			faults := strings.Join(logFaults(call), "; ")
			if tt.want == "" && faults != "" {
				t.Errorf("faults = %q, want none", faults)
			}
			if tt.want != "" && !strings.Contains(faults, tt.want) {
				t.Errorf("faults = %q, want one about the %s", faults, tt.want)
			}
		})
	}
}

// isLogCall reports whether call writes a log line: a method of a logger with
// at least one argument, on any value. err.Error() has none.
func isLogCall(call *ast.CallExpr) bool {
	method, ok := call.Fun.(*ast.SelectorExpr)
	return ok && logMethods[method.Sel.Name] && len(call.Args) > 0
}

// logFaults returns what is wrong with the form of a log line, or nothing.
func logFaults(call *ast.CallExpr) []string {
	args := call.Args
	if first, ok := args[0].(*ast.Ident); ok && first.Name == "ctx" {
		args = args[1:]
	}
	if len(args) == 0 {
		return []string{"the log line has no message"}
	}
	if method := call.Fun.(*ast.SelectorExpr).Sel.Name; method == "With" || method == "WithGroup" {
		return []string{"a logger that carries an attribute on every line is not allowed"}
	}
	message, ok := literal(args[0])
	if !ok {
		return []string{"the message of the log line is not a fixed text"}
	}
	var faults []string
	for i := 1; i < len(args); i += 2 {
		key, ok := literal(args[i])
		if !ok || !logKeys[key] || i+1 >= len(args) {
			faults = append(faults, fmt.Sprintf("the log line %q has an attribute that is not one of the known names", message))
			continue
		}
		if key == "error" && !isCause(args[i+1]) {
			faults = append(faults, fmt.Sprintf("the log line %q logs an error that does not go through causeOf", message))
		}
	}
	return faults
}

// isCause reports whether e is a call of causeOf, or the text that such a
// call gave, under the name cause.
func isCause(e ast.Expr) bool {
	if name, ok := e.(*ast.Ident); ok {
		return name.Name == "cause"
	}
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	name, ok := call.Fun.(*ast.Ident)
	return ok && name.Name == "causeOf"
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

// TestFailedApplySaysWhenTheCopyStays proves that an apply which fails after
// its copy was written, and then cannot remove the copy, puts the file back,
// names the copy in an answer with a code, and logs the cause without a path.
func TestFailedApplySaysWhenTheCopyStays(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	backup := e.settingsPath() + ".spork-backup-20260102T030405Z"
	e.keys.createErr = &fs.PathError{Op: "open", Path: filepath.Join(e.spork, "state", "keys.json"), Err: syscall.ENOSPC}
	e.svc.remove = func(path string) error {
		return &fs.PathError{Op: "remove", Path: path, Err: syscall.EACCES}
	}

	_, err = e.svc.Apply(context.Background(), "claude-code", p.Token)
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeIntegrationCannotApply {
		t.Fatalf("Apply = %v, want an error with the code %s", err, apitypes.CodeIntegrationCannotApply)
	}
	if !strings.Contains(coded.Message, "could not delete its copy") || !strings.Contains(coded.Message, backup) {
		t.Errorf("the message = %q, want it to name the copy %s", coded.Message, backup)
	}
	if got := readFile(t, e.settingsPath()); got != sampleSettings {
		t.Errorf("the failed apply changed the file:\n%s", got)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Errorf("the copy stat = %v, want the copy kept", err)
	}
	logs := e.logs.String()
	for _, want := range []string{"could not remove the copy of its settings file", "could not be applied, and the copy of its settings file stays"} {
		if !strings.Contains(logs, want) {
			t.Errorf("the log has no line %q:\n%s", want, logs)
		}
	}
	for _, part := range []string{"settings.json", ".claude", "keys.json", "spork-backup"} {
		if strings.Contains(logs, part) {
			t.Errorf("the log holds %q, a part of a path:\n%s", part, logs)
		}
	}
}

// TestCauseOfKeepsTheFixedErrors proves that the cause of an error of this
// package with a fixed text is that text, also when it is wrapped, and that
// any other error without a system error gives no text of its own.
func TestCauseOfKeepsTheFixedErrors(t *testing.T) {
	for _, fixed := range fixedCauses {
		wrapped := fmt.Errorf("put back the rights of %s: %w", "a-private-folder", fixed)
		if got := causeOf(wrapped); got != fixed.Error() {
			t.Errorf("causeOf(%v) = %q, want %q", wrapped, got, fixed.Error())
		}
	}
	both := fmt.Errorf("%w: %w", errRightsNotKnown, syscall.EACCES)
	if got := causeOf(both); got != syscall.EACCES.Error() {
		t.Errorf("causeOf(%v) = %q, want the system error behind the rights that are not known", both, got)
	}
	if got := causeOf(errRightsNotKnown); got != errRightsNotKnown.Error() {
		t.Errorf("causeOf of the rights that are not known = %q, want its text", got)
	}
	unread := &store.NotReadError{File: `state\keys.json`, Err: syscall.EACCES}
	if got := causeOf(fmt.Errorf("create the key in a-private-folder: %w", unread)); got != unread.Error() {
		t.Errorf("causeOf of a file that cannot be read = %q, want %q", got, unread.Error())
	}
	if got := causeOf(errors.New("line 1 of a-private-folder is not valid")); got != "not a system error" {
		t.Errorf("causeOf of another error = %q, want the fixed text", got)
	}
	system := &fs.PathError{Op: "open", Path: "a-private-folder", Err: syscall.EACCES}
	if got := causeOf(system); strings.Contains(got, "a-private-folder") || got != syscall.EACCES.Error() {
		t.Errorf("causeOf of a system error = %q, want the system error alone", got)
	}
}

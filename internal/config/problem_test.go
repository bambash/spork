package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"testing"
)

func TestQuote(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", `""`},
		{"models", `"models"`},
		{"cast iron", `"cast iron"`},
		// A backslash stays single, as the user wrote it.
		{`Pantry\Models`, `"Pantry\Models"`},
		{`\\pantry\share\`, `"\\pantry\share\"`},
		{"Modèles 模型", `"Modèles 模型"`},
		{"it's", `"it's"`},
		// These get the Go escapes, so the value has a clear end and stays on
		// one line.
		{`say "cheese"`, `"say \"cheese\""`},
		{"two\nlines", `"two\nlines"`},
		{"a\tb", `"a\tb"`},
		{"bad \xff byte", `"bad \xff byte"`},
	}
	for _, tt := range tests {
		if got := quote(tt.in); got != tt.want {
			t.Errorf("quote(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestProblemIsAnError(t *testing.T) {
	p := Problem{Code: CodeInvalidChoice, Key: "ui.theme", Message: "The message."}
	var err error = p
	if err.Error() != "The message." {
		t.Errorf("Error() = %q, want the message", err.Error())
	}
	// A caller finds the code through a wrapped error.
	wrapped := fmt.Errorf("load the settings: %w", err)
	var got Problem
	if !errors.As(wrapped, &got) || got != p {
		t.Errorf("errors.As gave %+v, want %+v", got, p)
	}
}

func TestProblemKeepsItsCause(t *testing.T) {
	cause := &fs.PathError{Op: "open", Path: "config.toml", Err: fs.ErrPermission}
	p := Problem{Code: CodeFileUnreadable, Message: "The message."}
	err := p.withCause(cause)

	if err.Error() != "The message." {
		t.Errorf("text = %q, want only the message of the problem", err.Error())
	}
	var got Problem
	if !errors.As(err, &got) || got != p {
		t.Errorf("errors.As gave %+v, want %+v", got, p)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Error("errors.Is does not find the cause")
	}
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) || pathErr != cause {
		t.Error("errors.As does not find the error of the system")
	}
	// The same holds one level up, as a caller wraps the error.
	wrapped := fmt.Errorf("start the daemon: %w", err)
	if !errors.As(wrapped, &got) || got.Code != CodeFileUnreadable || !errors.Is(wrapped, fs.ErrPermission) {
		t.Errorf("a wrapped error lost the problem or the cause: %#v", wrapped)
	}
}

// systemWords is an error in the words of Windows, which start with a capital
// and end with a period.
type systemWords string

func (w systemWords) Error() string { return string(w) }

func TestSystemReason(t *testing.T) {
	denied := systemWords("Access is denied.")
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"a plain error", errors.New("permission denied"), "permission denied"},
		{"a period at the end, as on Windows", denied, "Access is denied"},
		{"a path error", &fs.PathError{Op: "open", Path: "config.toml", Err: denied}, "Access is denied"},
		{"a rename error", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: fs.ErrPermission}, "permission denied"},
		{
			"a path error that was wrapped twice",
			fmt.Errorf("write the file: %w", fmt.Errorf("replace it: %w", &fs.PathError{Op: "open", Path: "x", Err: fs.ErrNotExist})),
			"file does not exist",
		},
	}
	for _, tt := range tests {
		if got := systemReason(tt.err); got != tt.want {
			t.Errorf("%s: systemReason = %q, want %q", tt.name, got, tt.want)
		}
	}
}

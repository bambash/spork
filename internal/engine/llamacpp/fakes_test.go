package llamacpp

import (
	"context"
	"io/fs"
	"path/filepath"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// fakeRunner answers the questions to the program from a table, and keeps
// every command that it got.
type fakeRunner struct {
	mu    sync.Mutex
	calls []Command
	// answer returns the output for a command.
	answer func(Command) (Output, error)
}

func (f *fakeRunner) Run(_ context.Context, c Command) (Output, error) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	return f.answer(c)
}

func (f *fakeRunner) commands() []Command {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Command(nil), f.calls...)
}

// serving returns a runner that answers --version and --help like a copy of
// a recorded build.
func serving(t *testing.T, dir string) *fakeRunner {
	t.Helper()
	version, help := recorded(t, dir, "version.stderr.txt"), recordedHelp(t, dir)
	return &fakeRunner{answer: func(c Command) (Output, error) {
		switch {
		case len(c.Args) == 1 && c.Args[0] == "--version":
			return Output{Stderr: []byte(version)}, nil
		case len(c.Args) == 1 && c.Args[0] == "--help":
			return Output{Stdout: []byte(help)}, nil
		}
		t.Errorf("the adapter ran the program with %q: only --version and --help are allowed", c.Args)
		return Output{ExitCode: 2}, nil
	}}
}

// root returns an absolute path that exists on the system of the test.
func root(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

func testInstallation(exe string) engine.Installation {
	return engine.Installation{Engine: engine.LlamaCpp, Version: "b13504-53e4a1aa6", Root: filepath.Dir(exe), Executable: exe, Health: engine.HealthOK}
}

// lookingFiles is a disk with nothing on it that notes what it was asked.
type lookingFiles struct{ looked *[]string }

func (l lookingFiles) Stat(name string) (fs.FileInfo, error) {
	*l.looked = append(*l.looked, name)
	return nil, fs.ErrNotExist
}
func (lookingFiles) ReadDir(string) ([]fs.DirEntry, error) { return nil, fs.ErrNotExist }
func (lookingFiles) ReadFile(string) ([]byte, error)       { return nil, fs.ErrNotExist }

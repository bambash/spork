package enginemgr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/proc"
)

func TestProcRunnerGivesTheExitCodeAndTheTail(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test runs /bin/sh")
	}
	r := NewProcRunner(proc.New(nil))
	res, err := r.Run(t.Context(), Command{
		Program: "/bin/sh", Args: []string{"-c", "echo one; echo two; exit 3"},
		Dir: t.TempDir(), Env: []string{"PATH=/usr/bin:/bin"}, Timeout: 10 * time.Second,
		LogFile: filepath.Join(t.TempDir(), "logs", "run.log"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || !slices.Equal(res.Tail, []string{"one", "two"}) {
		t.Errorf("result = %+v, want the code 3 and the two lines", res)
	}
}

func TestProcRunnerEndsAProgramAfterItsTimeLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test runs /bin/sh")
	}
	r := NewProcRunner(proc.New(nil))
	began := time.Now()
	_, err := r.Run(t.Context(), Command{
		Program: "/bin/sh", Args: []string{"-c", "sleep 30"},
		Dir: t.TempDir(), Env: []string{"PATH=/usr/bin:/bin"}, Timeout: 300 * time.Millisecond,
		LogFile: filepath.Join(t.TempDir(), "run.log"),
	})
	if !errors.Is(err, ErrRunTimeout) {
		t.Fatalf("err = %v, want ErrRunTimeout", err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("the run took %s", took)
	}
}

// TestProcRunnerKeepsTheOutputOfAProgramThatDoesNotEnd runs the test binary as
// a program that writes its output and then hangs. The time limit is raised
// until the program has written its standard output, so the test does not
// depend on the speed of the machine.
func TestProcRunnerKeepsTheOutputOfAProgramThatDoesNotEnd(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{roleEnv + "=print-and-hang"}
	if root := os.Getenv("SYSTEMROOT"); root != "" {
		env = append(env, "SYSTEMROOT="+root)
	}
	r := NewProcRunner(proc.New(nil))
	for _, limit := range []time.Duration{time.Second, 4 * time.Second, 16 * time.Second} {
		dir := t.TempDir()
		res, err := r.Run(t.Context(), Command{
			Program: exe, Dir: dir, Env: env, Timeout: limit,
			LogFile:    filepath.Join(dir, "run.log"),
			StdoutFile: filepath.Join(dir, "run.out"),
		})
		if !errors.Is(err, ErrRunTimeout) {
			t.Fatalf("limit %s: err = %v, want ErrRunTimeout", limit, err)
		}
		if len(res.Stdout) == 0 {
			continue
		}
		if got := strings.TrimSpace(string(res.Stdout)); got != "an invented answer line" {
			t.Errorf("the standard output is not the wanted line")
		}
		if !slices.Equal(res.Tail, []string{"an invented log line"}) {
			t.Errorf("the tail is not the wanted line")
		}
		return
	}
	t.Fatal("the program wrote no standard output within 16 s")
}

// TestCommandResultKeepsTheOutput checks that every end of a run returns the
// output that the files hold. No process runs here.
func TestCommandResultKeepsTheOutput(t *testing.T) {
	stillRunning := errors.New("invented wait error")
	cases := []struct {
		name    string
		end     runEnd
		wantErr error
		wantSub string
		code    int
	}{
		{name: "the program ended with code 3", end: runEnd{code: 3, known: true}, code: 3},
		{name: "the time limit passed", end: runEnd{waitErr: stillRunning}, wantErr: ErrRunTimeout},
		{name: "the caller's context ended", end: runEnd{waitErr: stillRunning, callerErr: context.Canceled}, wantErr: context.Canceled},
		{name: "the stop failed", end: runEnd{waitErr: stillRunning, stopErr: errors.New("invented stop error")}, wantSub: "invented stop error"},
		{name: "the exit code is not known", end: runEnd{}, wantSub: "is not known"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			stdout := filepath.Join(dir, "run.out")
			logFile := filepath.Join(dir, "run.log")
			if err := os.WriteFile(stdout, []byte("an invented answer line\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(logFile, []byte("an invented log line\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			res, err := Command{Program: "invented-tool", StdoutFile: stdout, LogFile: logFile}.result(tc.end)
			switch {
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			case tc.wantSub != "" && (err == nil || !strings.Contains(err.Error(), tc.wantSub)):
				t.Errorf("err = %v, want an error that names the cause", err)
			case tc.wantErr == nil && tc.wantSub == "" && err != nil:
				t.Errorf("err = %v, want none", err)
			}
			if res.ExitCode != tc.code {
				t.Errorf("ExitCode = %d, want %d", res.ExitCode, tc.code)
			}
			if got := strings.TrimSpace(string(res.Stdout)); got != "an invented answer line" {
				t.Errorf("the standard output is not the wanted line")
			}
			if !slices.Equal(res.Tail, []string{"an invented log line"}) {
				t.Errorf("the tail is not the wanted line")
			}
		})
	}
}

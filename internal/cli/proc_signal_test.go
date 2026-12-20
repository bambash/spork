package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/proc"
)

// Some tests need the command as a process of its own, and a process for it
// to stop. Both are this test binary, started again. An environment variable
// selects the part, and the "-test.run" flag selects the function that plays
// it, so the new process runs no other test.
const (
	// commandEnv makes TestCommandProcess run the spork command line.
	commandEnv = "SPORK_CLI_TEST_COMMAND"
	// childEnv makes TestChildProcess wait for a stop request.
	childEnv = "SPORK_CLI_TEST_CHILD"

	commandRun = "-test.run=^TestCommandProcess$"
	childRun   = "-test.run=^TestChildProcess$"

	// childLifetime is the time after which the child ends by itself. It
	// keeps the child from staying on the machine when a test run is cut
	// off before its cleanup.
	childLifetime = time.Minute
	// processWait is how long a test waits for another process.
	processWait = 30 * time.Second
)

// TestCommandProcess is not a test. With commandEnv set, it is the spork
// command line with the arguments that follow "--".
func TestCommandProcess(t *testing.T) {
	if os.Getenv(commandEnv) == "" {
		return
	}
	os.Exit(Main(flag.Args(), os.Stdout, os.Stderr))
}

// TestChildProcess is not a test. With childEnv set, it is a program that
// stops when it is asked.
func TestChildProcess(t *testing.T) {
	if os.Getenv(childEnv) == "" {
		return
	}
	requests := make(chan os.Signal, 1)
	// The break event comes as os.Interrupt on Windows.
	signal.Notify(requests, os.Interrupt)
	fmt.Println("child ready")
	select {
	case <-requests:
		fmt.Println("child stopping")
		os.Exit(0)
	case <-time.After(childLifetime):
		os.Exit(3)
	}
}

func testBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	return exe
}

func TestProcSignalIsNotInTheHelp(t *testing.T) {
	code, out, _ := run(t)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	if strings.Contains(out, "proc-signal") {
		t.Errorf("the help lists the helper command:\n%s", out)
	}

	// The command is there all the same.
	code, out, _ = run(t, "proc-signal", "--help")
	if code != ExitOK || !strings.Contains(out, "proc-signal <pid>") {
		t.Errorf("help of the command: exit code = %d, output:\n%s", code, out)
	}
}

func TestProcSignalRefusesBadArguments(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"no process ID", []string{"proc-signal"}},
		{"two process IDs", []string{"proc-signal", "4242", "4243"}},
		{"a word", []string{"proc-signal", "engine"}},
		{"a fraction", []string{"proc-signal", "42.5"}},
		{"an empty argument", []string{"proc-signal", ""}},
		{"a number that is too large", []string{"proc-signal", "99999999999999999999"}},
		{"a flag", []string{"proc-signal", "--force", "4242"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, errOut := run(t, tt.args...)
			if code != ExitUsage {
				t.Errorf("exit code = %d, want %d", code, ExitUsage)
			}
			if !strings.HasPrefix(errOut, "spork: ") {
				t.Errorf("error output does not say what is wrong:\n%s", errOut)
			}
		})
	}
}

// These numbers are refused before the command touches a console, so the
// command can run inside the test process.
func TestProcSignalRefusesANumberThatIsNoProcessID(t *testing.T) {
	want := "not a process ID"
	if runtime.GOOS != "windows" {
		want = "not supported"
	}
	for _, number := range []string{"0", "-8", "4294967296"} {
		code, _, errOut := run(t, "proc-signal", "--", number)
		if code != ExitError {
			t.Errorf("proc-signal %s: exit code = %d, want %d", number, code, ExitError)
		}
		if !strings.Contains(errOut, want) {
			t.Errorf("proc-signal %s: error output does not hold %q:\n%s", number, want, errOut)
		}
	}
}

// On Windows the command leaves the console of its process, so this test
// runs it as a process of its own.
func TestProcSignalFailsForAProcessItCannotReach(t *testing.T) {
	tests := []struct {
		name string
		pid  string
		// want is a part of the error output on Windows.
		want string
	}{
		// No process has an ID this high.
		{"an ID that no process has", "4294967280", "attach console"},
		// Windows gives out multiples of four, and takes any other number
		// for the multiple of four below it.
		{"a number that is no multiple of four", "4294967281", "not a process ID"},
		{"the System process", "4", "not a process ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command(testBinary(t), commandRun, "--", "proc-signal", tt.pid)
			cmd.Env = append(os.Environ(), commandEnv+"=1")
			var errOut bytes.Buffer
			cmd.Stderr = &errOut

			err := cmd.Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != ExitError {
				t.Fatalf("the command ended with %v, want exit code %d\n%s", err, ExitError, errOut.String())
			}
			want := tt.want
			if runtime.GOOS != "windows" {
				want = "not supported"
			}
			if !strings.Contains(errOut.String(), want) {
				t.Errorf("error output does not hold %q:\n%s", want, errOut.String())
			}
		})
	}
}

// The whole path on Windows: Stop runs the command as its helper, the
// command sends the break event, and the process stops by itself.
func TestProcSignalAsksAProcessToStop(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Stop uses the helper command on Windows only")
	}
	exe := testBinary(t)
	logFile := filepath.Join(t.TempDir(), "child.log")
	m := proc.New(nil)
	id, err := m.Start(context.Background(), proc.Spec{
		Program: exe,
		Args:    []string{childRun},
		// A Windows program needs SYSTEMROOT to load system libraries.
		Env:     []string{childEnv + "=1", "SYSTEMROOT=" + os.Getenv("SYSTEMROOT")},
		Dir:     t.TempDir(),
		LogFile: logFile,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	// The child must go also when the test fails.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), processWait)
		defer cancel()
		if err := m.Stop(ctx, id, proc.StopOptions{}); err != nil {
			t.Errorf("cleanup of process %d: %v", id.PID, err)
		}
	})
	waitForLogLine(t, logFile, "child ready")

	// The helper process gets the environment of the test process.
	t.Setenv(commandEnv, "1")
	ctx, cancel := context.WithTimeout(context.Background(), 2*processWait)
	defer cancel()
	const grace = 20 * time.Second
	start := time.Now()
	err = m.Stop(ctx, id, proc.StopOptions{Grace: grace, Helper: []string{exe, commandRun, "--", "proc-signal"}})
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if took := time.Since(start); took >= grace {
		t.Errorf("Stop took %v: the command did not stop the process, the hard end did", took)
	}
	if m.Alive(id) {
		t.Error("the process still runs after Stop")
	}
	waitForLogLine(t, logFile, "child stopping")
	if code, known, err := m.Wait(ctx, id); err != nil || !known || code != 0 {
		t.Errorf("Wait = %d, %v, %v; want 0, true, nil", code, known, err)
	}
}

// waitForLogLine waits until the file holds the line.
func waitForLogLine(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(processWait)
	for {
		content, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("read the log: %v", err)
		}
		for _, line := range strings.FieldsFunc(string(content), func(r rune) bool { return r == '\n' || r == '\r' }) {
			if line == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the log has no line %q. It holds:\n%s", want, content)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

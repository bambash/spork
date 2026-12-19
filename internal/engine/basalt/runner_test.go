package basalt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// helper returns the command that plays a role with this test binary.
func helper(t *testing.T, role string) Command {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Command{
		Path: exe, Dir: t.TempDir(), Timeout: 20 * time.Second, MaxOutput: 1 << 10,
		Env: append(os.Environ(), roleEnv+"="+role),
	}
}

func TestRunnerReadsOutputAndExitCode(t *testing.T) {
	res, err := NewRunner().Run(context.Background(), helper(t, "echo"))
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 7 || string(res.Stdout) != "out text" || string(res.Stderr) != "err text" {
		t.Errorf("result = %d %q %q", res.ExitCode, res.Stdout, res.Stderr)
	}
	res, err = NewRunner().Run(context.Background(), helper(t, "silent"))
	if err != nil || res.ExitCode != 0 || len(res.Stdout) != 0 {
		t.Errorf("a program that ends well gives %+v, %v", res, err)
	}
}

func TestRunnerTimeLimit(t *testing.T) {
	cmd := helper(t, "hang")
	cmd.Timeout = 300 * time.Millisecond
	start := time.Now()
	_, err := NewRunner().Run(context.Background(), cmd)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("error = %v, want ErrTimeout", err)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("the run took %v", took)
	}
}

func TestRunnerCallerGivesUp(t *testing.T) {
	cmd := helper(t, "hang")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := NewRunner().Run(ctx, cmd)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrTimeout) {
		t.Errorf("error = %v, want the deadline of the caller", err)
	}
}

func TestRunnerKeepsTheFirstBytesOfALongOutput(t *testing.T) {
	cmd := helper(t, "flood")
	cmd.MaxOutput = 100
	res, err := NewRunner().Run(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stdout) != 100 || res.ExitCode != 0 {
		t.Errorf("kept %d bytes, exit code %d", len(res.Stdout), res.ExitCode)
	}
}

func TestRunnerGivesNoConsoleInput(t *testing.T) {
	res, err := NewRunner().Run(context.Background(), helper(t, "stdin"))
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Stdout) != "stdin bytes: 0" {
		t.Errorf("output = %q", res.Stdout)
	}
}

func TestRunnerUsesTheEnvironmentAndFolderOfTheCommand(t *testing.T) {
	cmd := helper(t, "env")
	cmd.MaxOutput = 1 << 20
	cmd.Env = append(cmd.Env, "ENGINE_NOTE=a plain value")
	res, err := NewRunner().Run(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Stdout), "ENGINE_NOTE=a plain value") {
		t.Error("the environment of the command did not reach the program")
	}
	cmd = helper(t, "cwd")
	res, err = NewRunner().Run(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(cmd.Dir)
	got, _ := filepath.EvalSymlinks(string(res.Stdout))
	if got != want && (runtime.GOOS != "windows" || !strings.EqualFold(got, want)) {
		t.Errorf("working folder = %q, want %q", got, want)
	}
}

func TestRunnerErrors(t *testing.T) {
	missing := Command{Path: filepath.Join(t.TempDir(), "no-such-program"), Timeout: time.Second, MaxOutput: 10}
	if _, err := NewRunner().Run(context.Background(), missing); err == nil || errors.Is(err, ErrTimeout) {
		t.Errorf("a program that does not exist gives %v", err)
	}
	noLimit := helper(t, "silent")
	noLimit.Timeout = 0
	if _, err := NewRunner().Run(context.Background(), noLimit); err == nil {
		t.Error("a run with no time limit was accepted")
	}
}

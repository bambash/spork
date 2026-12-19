package basalt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Command is one run of a program for a question: its output is read and
// the program ends. It is never a start of a server.
type Command struct {
	// Path is the absolute path of the program.
	Path string
	// Args are the arguments, without the program name.
	Args []string
	// Dir is the working directory.
	Dir string
	// Env is the complete environment. Nothing comes from the caller.
	Env []string
	// Timeout is how long the program may run. The run ends the program
	// and its tree after that.
	Timeout time.Duration
	// MaxOutput limits what is kept of each output stream, in bytes. The
	// program can write more. The rest is dropped.
	MaxOutput int
}

// Result is what a finished program left.
type Result struct {
	ExitCode int
	Stdout   []byte
	Stderr   []byte
}

// ErrTimeout is the error of Runner.Run when the program did not end within
// its time limit.
var ErrTimeout = errors.New("the program did not end in time")

// Runner runs a program with a time limit and reads its output.
//
// A program that ran and ended with an exit code, whatever the code is, gives
// a Result and no error. An error means that the program did not start, did
// not end in time (ErrTimeout), or that the caller's context ended.
type Runner interface {
	Run(ctx context.Context, cmd Command) (Result, error)
}

// Files is how the adapter looks at the disk.
type Files interface {
	// Stat returns the facts of a file or folder.
	Stat(path string) (fs.FileInfo, error)
}

// osFiles looks at the real disk.
type osFiles struct{}

// Stat returns the facts of a file of the real disk.
func (osFiles) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

// NewRunner returns the runner that starts real processes. The program gets
// no console input and no visible window. The run ends the program when the
// time limit is over. The launcher of Basalt holds its children in a job that
// ends with it, so they end too.
func NewRunner() Runner { return execRunner{} }

type execRunner struct{}

// waitDelay is how long Run waits for the output pipes after the program
// ended. A grandchild that holds a pipe open would hold Run otherwise.
const waitDelay = 2 * time.Second

// Run starts the program and waits for it to end.
func (execRunner) Run(ctx context.Context, c Command) (Result, error) {
	if c.Timeout <= 0 {
		return Result{}, errors.New("run a program: no time limit")
	}
	runCtx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	// The command and its arguments come from the adapter, which builds
	// them from a probed install and never from a recipe.
	cmd := exec.CommandContext(runCtx, c.Path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdin = nil
	cmd.WaitDelay = waitDelay
	hide(cmd)
	out, errOut := &capped{limit: c.MaxOutput}, &capped{limit: c.MaxOutput}
	cmd.Stdout, cmd.Stderr = out, errOut
	err := cmd.Run()
	res := Result{Stdout: out.buf.Bytes(), Stderr: errOut.buf.Bytes()}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return res, nil
	case ctx.Err() != nil:
		return Result{}, fmt.Errorf("run %s: %w", filepath.Base(c.Path), ctx.Err())
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return Result{}, fmt.Errorf("run %s: %w", filepath.Base(c.Path), ErrTimeout)
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
		return res, nil
	default:
		return Result{}, fmt.Errorf("run %s: %w", filepath.Base(c.Path), err)
	}
}

// capped keeps the first limit bytes that are written to it and drops the
// rest. It never fails, so a program that writes a lot is not blocked.
type capped struct {
	buf   bytes.Buffer
	limit int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

package enginemgr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/bambash/spork/internal/proc"
)

const (
	// tailEvery is how often a run reads the end of its log for the job.
	tailEvery = 2 * time.Second
	// stopTimeout bounds the end of a process tree after a cancel or a
	// time limit.
	stopTimeout = 30 * time.Second
)

// ErrRunTimeout is the error of Runner.Run when the program did not end
// within its time limit. The run ended the program and its tree.
var ErrRunTimeout = errors.New("the program did not end in time")

// Command is one run of a program that an install needs: uv or the doctor
// of an engine.
type Command struct {
	// Program is the absolute path of the program.
	Program string
	// Args are the arguments, without the program name.
	Args []string
	// Dir is the working folder.
	Dir string
	// Env is the complete environment.
	Env []string
	// Timeout is how long the program may run.
	Timeout time.Duration
	// LogFile gets the output of the program.
	LogFile string
	// StdoutFile, when set, gets the standard output of the program instead of
	// LogFile, and the run reads its first maxStdoutBytes into RunResult.Stdout.
	StdoutFile string
	// OnTail, when set, gets the last lines of the log every two seconds
	// while the program runs.
	OnTail func(lines []string)
}

// RunResult is what a finished program left.
type RunResult struct {
	ExitCode int
	// Tail holds the last lines of the output, at most 20.
	Tail []string
	// Stdout holds the standard output of the run, at most maxStdoutBytes, when
	// the command named a StdoutFile. It is empty otherwise.
	Stdout []byte
}

// Runner runs a program to its end. A program that ended, with any exit
// code, gives no error. An error means that it did not start, that the
// caller's context ended (the error of the context), or that the time limit
// passed (ErrRunTimeout). In both last cases the run ended the program and
// every process that it started.
type Runner interface {
	Run(ctx context.Context, cmd Command) (RunResult, error)
}

// procRunner starts the programs with the process helper of the engines.
type procRunner struct{ procs *proc.Manager }

// NewProcRunner returns the Runner that starts real processes through
// procs. A process has no window and no console input, and a cancel ends
// its whole tree, so uv and the Python that it starts end together.
func NewProcRunner(procs *proc.Manager) Runner { return procRunner{procs: procs} }

// Run starts the program, follows its log, and waits for its end.
func (r procRunner) Run(ctx context.Context, c Command) (RunResult, error) {
	if c.Timeout <= 0 || c.LogFile == "" {
		return RunResult{}, errors.New("run a program: no time limit or no log file")
	}
	if err := os.MkdirAll(filepath.Dir(c.LogFile), 0o700); err != nil {
		return RunResult{}, fmt.Errorf("make the log folder: %w", err)
	}
	id, err := r.procs.Start(ctx, proc.Spec{Program: c.Program, Args: c.Args, Env: c.Env, Dir: c.Dir, LogFile: c.LogFile, StdoutFile: c.StdoutFile})
	if err != nil {
		return RunResult{}, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	tailDone := make(chan struct{})
	go func() {
		defer close(tailDone)
		if c.OnTail == nil {
			return
		}
		ticker := time.NewTicker(tailEvery)
		defer ticker.Stop()
		for {
			select {
			case <-waitCtx.Done():
				return
			case <-ticker.C:
				if lines, err := proc.Tail(c.LogFile, maxTailLines); err == nil {
					c.OnTail(lines)
				}
			}
		}
	}()
	code, known, waitErr := r.procs.Wait(waitCtx, id)
	cancel()
	<-tailDone
	tail, _ := proc.Tail(c.LogFile, maxTailLines)
	if waitErr != nil {
		stopCtx, end := context.WithTimeout(context.Background(), stopTimeout)
		defer end()
		// No grace time: the request to stop is for a console of an engine,
		// and uv has nothing to save.
		if err := r.procs.Stop(stopCtx, id, proc.StopOptions{}); err != nil {
			return RunResult{Tail: tail}, fmt.Errorf("end %s and the processes that it started: %w", filepath.Base(c.Program), err)
		}
		if ctx.Err() != nil {
			return RunResult{Tail: tail}, ctx.Err()
		}
		return RunResult{Tail: tail}, ErrRunTimeout
	}
	if !known {
		return RunResult{Tail: tail}, fmt.Errorf("the exit code of %s is not known", filepath.Base(c.Program))
	}
	return RunResult{ExitCode: code, Tail: tail, Stdout: readStdout(c.StdoutFile)}, nil
}

// maxStdoutBytes bounds the standard output that a run keeps. The answer of
// the port's check is a few kilobytes.
const maxStdoutBytes = 1 << 20

// readStdout returns the first maxStdoutBytes of the file at path. An empty
// path, or a file that cannot be read, gives nothing.
func readStdout(path string) []byte {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, maxStdoutBytes))
	return data
}

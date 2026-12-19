package llamacpp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// maxOutputBytes limits what a question to the program may print. The help
// text is about 70 KB.
const maxOutputBytes = 1 << 20

// execRunner runs a program for real, with no console window and no console
// input.
type execRunner struct{}

// Run starts the program, waits for it within the limit, and returns what it
// wrote. A program that the limit ended is killed.
func (execRunner) Run(ctx context.Context, c Command) (Output, error) {
	limited, cancel := context.WithTimeout(ctx, c.Limit)
	defer cancel()
	cmd := exec.CommandContext(limited, c.Executable, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdin = nil
	var stdout, stderr cappedBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A program that left a child behind would keep the pipes open.
	cmd.WaitDelay = time.Second
	hideWindow(cmd)
	err := cmd.Run()
	out := Output{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out, nil
	case errors.As(err, &exit) && limited.Err() == nil:
		out.ExitCode = exit.ExitCode()
		return out, nil
	case ctx.Err() != nil:
		return out, fmt.Errorf("run the program: %w", ctx.Err())
	case limited.Err() != nil:
		return out, ErrTimedOut
	default:
		return out, fmt.Errorf("run the program: %w", err)
	}
}

// cappedBuffer keeps the first maxOutputBytes bytes and drops the rest.
type cappedBuffer struct{ buf bytes.Buffer }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := maxOutputBytes - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// Bytes returns what was kept.
func (b *cappedBuffer) Bytes() []byte { return b.buf.Bytes() }

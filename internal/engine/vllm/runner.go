package vllm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// maxOutput limits what a run keeps of each output stream.
const maxOutput = maxHelpBytes

// execRunner runs programs on this machine.
type execRunner struct{}

// Run runs the program to its end. The program has no console input and no
// window. A program that outlives the timeout is ended with its processes.
func (execRunner) Run(ctx context.Context, spec RunSpec) (RunResult, error) {
	if spec.Timeout <= 0 {
		return RunResult{}, errors.New("run a program: the run has no time limit")
	}
	ctx, cancel := context.WithTimeout(ctx, spec.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, spec.Path, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	cmd.WaitDelay = 5 * time.Second
	hideWindow(cmd)
	var stdout, stderr limitedBuffer
	stdout.max, stderr.max = maxOutput, maxOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// Stdin stays nil, so the program reads the null device.
	err := cmd.Run()
	result := RunResult{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes()}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		result.ExitCode = exit.ExitCode()
		if ctx.Err() != nil {
			return result, fmt.Errorf("run a program: %w", ctx.Err())
		}
	default:
		return result, fmt.Errorf("run a program: %w", err)
	}
	return result, nil
}

// limitedBuffer keeps the first max bytes and drops the rest, so a program
// that never stops writing cannot fill the memory.
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

package telemetry

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ErrToolMissing is the error of the GPU numbers on a machine that has no
// nvidia-smi.
var ErrToolMissing = errors.New("telemetry: the NVIDIA tool is not on this machine")

// errNotYet is the error of a reader that has no value yet, such as the
// tool before its first line. The sampler does not log it.
var errNotYet = errors.New("telemetry: no reading yet")

const (
	// toolFile is the file of the tool, in the system folder of Windows
	// and on PATH. The look-up uses the whole name, so it finds no .bat or
	// .cmd file of that name.
	toolFile = "nvidia-smi.exe"
	// wslToolPath is the full path of the tool under WSL2. WSL2 keeps the
	// tool in this folder, and a service has no such folder on its PATH.
	wslToolPath = "/usr/lib/wsl/lib/nvidia-smi"
	// staleAfter is the age from which the last line of the tool no longer
	// counts. The tool prints every Interval.
	staleAfter = 3 * Interval
	// restartWait is the time between an end of the tool and its next
	// start.
	restartWait = 30 * time.Second
	// maxLine is the longest line that the reader takes, in bytes. A line
	// of a device has less than a hundred.
	maxLine = 4096
	// toolPipeWait is the time that the end of the tool waits for its
	// output after the tool has ended or was ended.
	toolPipeWait = time.Second
)

// startFunc starts the tool. It returns the standard output of the tool and
// the function that waits for its end. The tool ends when ctx ends.
type startFunc func(ctx context.Context) (io.Reader, func() error, error)

// SMI is the GPUSource of the real machine: one nvidia-smi that runs while
// Run runs and prints the numbers of each device every Interval.
type SMI struct {
	start       startFunc
	now         func() time.Time
	restartWait time.Duration

	mu sync.Mutex
	// lines holds the last line of each device, by the number of the
	// device. It is emptied when the tool ends.
	lines map[int]gpuLine
	// at is when the last good line came.
	at time.Time
	// err is why lines is empty, or the last line that could not be read.
	err error
	// facts holds the name and the memory size of the GPU of the last lines.
	// They do not change while the tool is silent, so Latest gives them
	// beside its error (D1560-2). No other field is ever set.
	facts GPU
}

// NewSMI returns the GPUSource that runs the nvidia-smi of this machine.
func NewSMI() *SMI {
	return newSMIWith(func(ctx context.Context) (io.Reader, func() error, error) {
		return startTool(ctx, runtime.GOOS, os.Getenv, exec.LookPath)
	})
}

// newSMIWith returns an SMI that starts the tool with start. A test passes
// recorded output.
func newSMIWith(start startFunc) *SMI {
	return &SMI{start: start, now: time.Now, restartWait: restartWait, lines: map[int]gpuLine{}}
}

// Run starts the tool and reads its lines until ctx ends. When the tool
// ends by itself, Run starts it again after restartWait. When the machine
// has no tool, Run returns at once, and Latest gives ErrToolMissing.
func (s *SMI) Run(ctx context.Context) {
	for {
		err := s.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		s.fail(err)
		if errors.Is(err, ErrToolMissing) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.restartWait):
		}
	}
}

// runOnce starts the tool, reads its lines until its output ends, and ends
// the tool. It returns why the reading stopped. It never returns nil.
func (s *SMI) runOnce(ctx context.Context) error {
	toolCtx, stop := context.WithCancel(ctx)
	defer stop()
	out, wait, err := s.start(toolCtx)
	if err != nil {
		return err
	}
	readErr := s.consume(out)
	// The output can end with a line that is too long while the tool
	// still runs. End the tool before the wait.
	stop()
	waitErr := wait()
	switch {
	case readErr != nil:
		return fmt.Errorf("read the output of the NVIDIA tool: %w", readErr)
	case waitErr != nil:
		return fmt.Errorf("the NVIDIA tool ended: %w", waitErr)
	default:
		return errors.New("the NVIDIA tool ended")
	}
}

// consume reads the lines of the tool until its output ends. A blank line
// is skipped. A line that is not a device line is skipped too, and its
// error is kept. It returns the error of the read, and nil at the end of
// the output.
func (s *SMI) consume(r io.Reader) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 512), maxLine)
	for scanner.Scan() {
		text := scanner.Text()
		if strings.TrimSpace(text) == "" {
			continue
		}
		line, err := parseGPULine(text)
		s.mu.Lock()
		if err != nil {
			s.err = fmt.Errorf("the NVIDIA tool printed a line that Spork cannot read: %w", err)
		} else {
			s.lines[line.index] = line
			s.at = s.now()
		}
		s.mu.Unlock()
	}
	return scanner.Err()
}

// fail empties the lines and keeps the reason. A missing tool also drops the
// kept facts of the GPU, because there is no GPU to keep them for.
func (s *SMI) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = map[int]gpuLine{}
	s.err = err
	if errors.Is(err, ErrToolMissing) {
		s.facts = GPU{}
	}
}

// Latest returns the numbers of the GPU from the last lines of the tool.
// The error is errNotYet before the first line, the reason of the last
// failure while the tool gives no line, an error when the last line is
// older than staleAfter, and an error when no line reports a memory size.
// With an error that comes from a silent or ended tool, the GPU holds its
// name and its memory size from the last lines, and nothing else.
func (s *SMI) Latest(now time.Time) (GPU, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lines) == 0 {
		if s.err != nil {
			return staticFacts(s.facts), s.err
		}
		return GPU{}, errNotYet
	}
	lines := make([]gpuLine, 0, len(s.lines))
	for _, line := range s.lines {
		lines = append(lines, line)
	}
	line, ok := chooseGPU(lines)
	if !ok {
		s.facts = GPU{}
		return GPU{}, errors.New("the NVIDIA tool lists no device that reports a memory size")
	}
	s.facts = staticFacts(line.wire())
	if now.Sub(s.at) > staleAfter {
		return staticFacts(s.facts), fmt.Errorf("the NVIDIA tool has printed no line for %s", now.Sub(s.at).Round(time.Second))
	}
	return copyLive(line.wire()), nil
}

// staticFacts returns the facts of a GPU that do not change while the machine
// runs: its name and its memory size. The size is a copy.
func staticFacts(gpu GPU) GPU {
	facts := GPU{Name: gpu.Name}
	facts.MemoryTotalBytes = copyBytes(gpu.MemoryTotalBytes)
	return facts
}

// copyLive returns the numbers of a GPU with its memory size copied, so that
// a sample never shares that pointer with the lines that the tool keeps.
func copyLive(gpu GPU) GPU {
	gpu.MemoryTotalBytes = copyBytes(gpu.MemoryTotalBytes)
	return gpu
}

// copyBytes returns a copy of a size, or nil.
func copyBytes(size *int64) *int64 {
	if size == nil {
		return nil
	}
	value := *size
	return &value
}

// startTool starts nvidia-smi with the one command of this package. The
// tool gets no window, no input, and only the variables of toolEnv. Its
// error output is dropped.
func startTool(ctx context.Context, goos string, getenv func(string) string, lookPath func(string) (string, error)) (io.Reader, func() error, error) {
	path, err := findTool(goos, getenv, lookPath)
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.CommandContext(ctx, path, gpuQueryFields, gpuQueryFormat, gpuQueryLoop)
	cmd.Env = toolEnv(getenv)
	hideWindow(cmd)
	// When ctx ends, the tool is ended. A program that the tool started
	// could still hold its output open. Do not wait for that program.
	cmd.WaitDelay = toolPipeWait
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("start the NVIDIA tool: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("start the NVIDIA tool: %w", err)
	}
	return out, cmd.Wait, nil
}

// findTool returns the full path of the tool, by the rules of package
// machine: the copy in the system folder of Windows first, because it fits
// the driver, then a copy on PATH. A relative path and a file that is not a
// program are refused.
func findTool(goos string, getenv func(string) string, lookPath func(string) (string, error)) (string, error) {
	if goos == "windows" {
		if root := getenv("SystemRoot"); filepath.IsAbs(root) {
			candidate := filepath.Join(root, "System32", toolFile)
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				return candidate, nil
			}
		}
	}
	names := []string{toolFile}
	if goos != "windows" {
		names = []string{"nvidia-smi", wslToolPath}
	}
	for _, name := range names {
		path, err := lookPath(name)
		if err != nil || !filepath.IsAbs(path) {
			continue
		}
		if goos == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
			continue
		}
		return path, nil
	}
	return "", ErrToolMissing
}

// toolEnv returns the environment of the tool. SystemRoot lets a Windows
// program load system libraries, and ProgramFiles lets the NVIDIA tool find
// its own libraries. It is never nil, because nil would give the tool the
// whole environment of Spork.
func toolEnv(getenv func(string) string) []string {
	env := []string{}
	for _, name := range []string{"SystemRoot", "ProgramFiles"} {
		if value := getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

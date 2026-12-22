package machine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Tool runs the NVIDIA tool, nvidia-smi, which the NVIDIA driver installs.
// SystemDeps gives the real one. A test gives recorded output.
//
// The interface has one method and that method takes no arguments. So the
// one query of this package is all that can reach the tool: some other
// arguments of the tool change settings of the driver.
type Tool interface {
	// Query asks the tool for its list of devices and returns what the tool
	// wrote to its standard output.
	//
	// The error is ErrToolMissing when the machine has no such tool. It is
	// a *ToolExitError when the tool ended with an exit code other than
	// zero. It is ErrToolOutput when the tool wrote more than Query reads.
	// It is the error of ctx when ctx ended before the tool did, and the
	// tool is ended then. Any other error means that the tool could not be
	// started.
	Query(ctx context.Context) ([]byte, error)
}

// ErrToolMissing is the error of a Tool on a machine that has no
// nvidia-smi.
var ErrToolMissing = errors.New("machine: the NVIDIA tool is not on this machine")

// ErrToolOutput is the error of a Tool whose program wrote more than a list
// of devices can hold.
var ErrToolOutput = errors.New("machine: the NVIDIA tool wrote more than Spork reads")

// ToolExitError is the error of a Tool whose program ended with an exit code
// other than zero.
type ToolExitError struct {
	// Code is the exit code.
	Code int
	// Line is the first line that the tool wrote, cut to a length that
	// fits a message. It is empty when the tool wrote nothing.
	Line string
}

// Error returns the exit code and the first line of the tool.
func (e *ToolExitError) Error() string {
	if e.Line == "" {
		return fmt.Sprintf("machine: the NVIDIA tool ended with the exit code %d", e.Code)
	}
	return fmt.Sprintf("machine: the NVIDIA tool ended with the exit code %d: %s", e.Code, e.Line)
}

// The two arguments of the one query that Spork sends to nvidia-smi.
//
// Never add an argument, and never run the tool with another list. Other
// arguments of the tool change settings of the driver. A test pins the two
// texts.
//
// The name stands last in the list of fields, because a name can hold a
// comma. The sizes come without a unit, in units of 2^20 bytes.
const (
	queryFields = "--query-gpu=index,memory.total,driver_version,name"
	queryFormat = "--format=csv,noheader,nounits"
)

const (
	// toolName is the name of the tool in messages.
	toolName = "nvidia-smi"
	// toolFile is the file of the tool, in the system folder of Windows and
	// on PATH. The look-up uses the whole name. A name without the extension
	// would also find a .bat or a .cmd file of that name, and Windows runs
	// such a file through the command interpreter.
	toolFile = "nvidia-smi.exe"
	// wslToolPath is the full path of the tool under WSL2. WSL2 keeps the
	// tool in this folder, and a service has no such folder on its PATH.
	wslToolPath = "/usr/lib/wsl/lib/nvidia-smi"
	// maxToolOutput is the most that Query keeps of what the tool writes,
	// in bytes. A list of devices has less than a hundred bytes for each
	// device.
	maxToolOutput = 64 << 10
	// toolPipeWait is the time that Query waits for the output of the tool
	// after the tool has ended or was ended.
	toolPipeWait = time.Second
)

// toolEnvironment names the variables of the environment of Spork that the
// tool gets. It gets no other variable.
//
// SystemRoot: a Windows program needs it to load the libraries of the
// system. ProgramFiles: the tool looks for its own library with it. Without
// it, the tool of driver 621.12 ended with "Failed to initialize NVML:
// Unknown Error" on the reference machine.
func toolEnvironment() []string {
	return []string{"SystemRoot", "ProgramFiles"}
}

// toolNames returns the names to look for, in order. On Windows it is the
// file name. Elsewhere it is the plain name on PATH, then the WSL2 path.
func toolNames(goos string) []string {
	if goos == "windows" {
		return []string{toolFile}
	}
	return []string{toolName, wslToolPath}
}

// smi is the real Tool. Its fields stand in for the system, so a test can
// point it at a folder of its own.
type smi struct {
	// goos is the name of the system, as runtime.GOOS gives it.
	goos string
	// getenv reads a variable of the environment of Spork.
	getenv func(string) string
	// lookPath finds a program on PATH, as exec.LookPath does.
	lookPath func(file string) (string, error)
}

// newSMI returns the Tool that runs the nvidia-smi of this machine.
func newSMI() *smi {
	return &smi{goos: runtime.GOOS, getenv: os.Getenv, lookPath: exec.LookPath}
}

// Query runs nvidia-smi with the one query of this package.
//
// The tool gets no window, no input, and only the variables of
// toolEnvironment.
func (s *smi) Query(ctx context.Context) ([]byte, error) {
	path, err := s.find()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, queryFields, queryFormat)
	cmd.Env = s.environment()
	stdout := &cappedBuffer{limit: maxToolOutput}
	stderr := &cappedBuffer{limit: maxToolOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	hideWindow(cmd)
	// When ctx ends, the tool is ended. A program that the tool started
	// could still hold its output open. Do not wait for that program.
	cmd.WaitDelay = toolPipeWait

	err = cmd.Run()
	if err == nil {
		if stdout.dropped {
			return nil, ErrToolOutput
		}
		return stdout.data, nil
	}
	// A tool that was ended because ctx ended reports an exit code too.
	// The cause is the end of ctx.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("run %s: %w", toolName, ctxErr)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		line := firstLine(stderr.data)
		if line == "" {
			line = firstLine(stdout.data)
		}
		return nil, &ToolExitError{Code: exit.ExitCode(), Line: line}
	}
	return nil, fmt.Errorf("run %s: %w", toolName, err)
}

// find returns the full path of the tool.
//
// The NVIDIA driver puts a copy of the tool into the system folder of
// Windows. That copy fits the driver, so it comes first. A copy on PATH can
// be older: it comes second. A copy that PATH names by a relative path is
// not used, because such a path depends on the working directory.
//
// The system folder is System32 under the Windows folder, and the SystemRoot
// variable of the process names the Windows folder.
func (s *smi) find() (string, error) {
	if s.goos == "windows" {
		if root := s.getenv("SystemRoot"); filepath.IsAbs(root) {
			candidate := filepath.Join(root, "System32", toolFile)
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				return candidate, nil
			}
		}
	}
	for _, name := range toolNames(s.goos) {
		path, err := s.lookPath(name)
		if err != nil || !filepath.IsAbs(path) {
			continue
		}
		// Windows gives back the file that it found. Refuse anything but the
		// program file, whatever the look-up did.
		if s.goos == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
			continue
		}
		return path, nil
	}
	return "", ErrToolMissing
}

// environment returns the environment of the tool: the variables of
// toolEnvironment that Spork has itself. The result is never nil, because
// nil would give the tool the whole environment of Spork.
func (s *smi) environment() []string {
	env := []string{}
	for _, name := range toolEnvironment() {
		if value := s.getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// cappedBuffer keeps the first bytes that are written to it, up to its
// limit, and drops the rest. It takes every write whole, so the program that
// writes is never held up.
type cappedBuffer struct {
	data    []byte
	limit   int
	dropped bool
}

// Write keeps what fits and reports the whole of p as written.
func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.limit - len(b.data)
	if len(p) > room {
		b.dropped = true
		b.data = append(b.data, p[:room]...)
		return len(p), nil
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

// maxMessageLine is the longest piece of the output of the tool that goes
// into a message, in bytes.
const maxMessageLine = 200

// firstLine returns the first line of the output of the tool that is not
// blank, as text for a message: on one line, without control characters, and
// cut to maxMessageLine.
func firstLine(output []byte) string {
	for line := range bytes.Lines(output) {
		if text := messageText(string(line)); text != "" {
			return text
		}
	}
	return ""
}

// messageText prepares a piece of the output of the tool for a message. The
// tool is another program, so the text can hold anything.
func messageText(text string) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	text = strings.TrimSpace(text)
	if len(text) > maxMessageLine {
		cut := maxMessageLine
		// Do not cut inside a character.
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = strings.TrimSpace(text[:cut]) + "..."
	}
	return text
}

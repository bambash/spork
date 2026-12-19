package proc

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// waitLimit is how long a test waits for something that a helper process
// must do. A busy machine can take seconds to start a process.
const waitLimit = 30 * time.Second

// lockedBuffer is a buffer that several goroutines can write to.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// testManager returns a Manager for real processes. Its messages are shown
// when the test fails.
func testManager(t *testing.T) *Manager {
	t.Helper()
	m, _ := testManagerWithMessages(t)
	return m
}

// testManagerWithMessages is testManager, and also returns the buffer that
// holds the messages of the Manager.
func testManagerWithMessages(t *testing.T) (*Manager, *lockedBuffer) {
	t.Helper()
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("the package has no process support on this system")
	}
	messages := &lockedBuffer{}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("messages of the Manager:\n%s", messages.String())
		}
	})
	handler := slog.NewTextHandler(messages, &slog.HandlerOptions{Level: slog.LevelDebug})
	return New(slog.New(handler)), messages
}

// testContext returns a context that ends well before the test binary is
// stopped for taking too long.
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*waitLimit)
	t.Cleanup(cancel)
	return ctx
}

func testBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	return exe
}

// helperSpec returns the spec that starts this test binary in a helper role.
// The log file and the working directory are in folders of the test.
func helperSpec(t *testing.T, role string, env ...string) Spec {
	t.Helper()
	return Spec{
		Program: testBinary(t),
		Env:     roleEnviron(role, env...),
		Dir:     t.TempDir(),
		LogFile: filepath.Join(t.TempDir(), "helper.log"),
	}
}

// startHelper starts a helper. The helper and every process it starts are
// ended when the test ends, whatever the test did.
func startHelper(t *testing.T, m *Manager, spec Spec) Identity {
	t.Helper()
	id, err := m.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	endAtCleanup(t, m, id)
	return id
}

// endAtCleanup ends the tree of id when the test ends.
func endAtCleanup(t *testing.T, m *Manager, id Identity) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
		defer cancel()
		if err := m.Stop(ctx, id, StopOptions{}); err != nil {
			t.Errorf("cleanup of process %d: %v", id.PID, err)
		}
	})
}

// stopOptions returns the options of a stop that asks first. On Windows the
// helper command is this test binary, called the way Spork calls itself.
func stopOptions(t *testing.T, grace time.Duration) StopOptions {
	t.Helper()
	return StopOptions{Grace: grace, Helper: []string{testBinary(t), signalCommand}}
}

// endedCode is the exit code of a process that Stop ended.
func endedCode() int {
	if runtime.GOOS == "windows" {
		// The code that Stop gives to the process.
		return 1
	}
	// The process was ended by the kill signal, which has the number 9.
	return 128 + 9
}

// unheardCode is the exit code of a process that was asked to stop and has
// no handler for the request.
func unheardCode() int {
	if runtime.GOOS == "windows" {
		// The status "the application ended as a result of CTRL+C".
		return 0xC000013A
	}
	// The process was ended by the terminate signal, which has the
	// number 15.
	return 128 + 15
}

// logLines returns the lines of a log file. A missing file has no lines.
func logLines(t *testing.T, path string) []string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read the log: %v", err)
	}
	return strings.FieldsFunc(string(content), func(r rune) bool { return r == '\n' || r == '\r' })
}

// waitUntil waits until cond is true.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting until %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitForLine waits until the log holds a line that starts with prefix, and
// returns that line.
func waitForLine(t *testing.T, path, prefix string) string {
	t.Helper()
	var found string
	deadline := time.Now().Add(waitLimit)
	for {
		lines := logLines(t, path)
		for _, line := range lines {
			if strings.HasPrefix(line, prefix) {
				found = line
				break
			}
		}
		if found != "" {
			return found
		}
		if time.Now().After(deadline) {
			t.Fatalf("the log has no line that starts with %q. It holds:\n%s", prefix, strings.Join(lines, "\n"))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// readyPID waits until the helper named who has reported that it is ready,
// and returns its process ID.
func readyPID(t *testing.T, path, who string) int {
	t.Helper()
	prefix := who + " ready "
	line := waitForLine(t, path, prefix)
	pid, err := strconv.Atoi(strings.TrimPrefix(line, prefix))
	if err != nil {
		t.Fatalf("bad ready line %q: %v", line, err)
	}
	return pid
}

// find returns the identity with the given process ID.
func find(ids []Identity, pid int) (Identity, bool) {
	for _, id := range ids {
		if id.PID == pid {
			return id, true
		}
	}
	return Identity{}, false
}

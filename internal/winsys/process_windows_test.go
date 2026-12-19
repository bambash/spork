package winsys

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The tests start this test binary again as a helper process. roleEnv selects
// what the helper does. No test starts any other program.
const (
	roleEnv   = "SPORK_WINSYS_TEST_ROLE"
	targetEnv = "SPORK_WINSYS_TEST_TARGET"

	roleSleep     = "sleep"
	roleWaitBreak = "wait-break"
	roleSendBreak = "send-break"

	// A helper that nobody ends leaves by itself after this time.
	roleLifetime = time.Minute

	exitGotBreak  = 42
	exitNoBreak   = 3
	exitTerminate = 7
)

func TestMain(m *testing.M) {
	switch os.Getenv(roleEnv) {
	case "":
		os.Exit(m.Run())
	case roleSleep:
		fmt.Println("ready")
		time.Sleep(roleLifetime)
		os.Exit(exitNoBreak)
	case roleWaitBreak:
		os.Exit(waitBreak())
	case roleSendBreak:
		os.Exit(sendBreak())
	default:
		fmt.Fprintln(os.Stderr, "unknown helper role")
		os.Exit(2)
	}
}

// waitBreak is the helper that ends with exitGotBreak when a break event
// arrives.
func waitBreak() int {
	events := make(chan os.Signal, 1)
	signal.Notify(events, os.Interrupt)
	fmt.Println("ready")
	select {
	case <-events:
		return exitGotBreak
	case <-time.After(roleLifetime):
		return exitNoBreak
	}
}

// sendBreak is the helper that sends a break event to the console of the
// process named in targetEnv. It must not run in the test process, because
// it changes the console of its own process.
func sendBreak() int {
	pid, err := strconv.ParseUint(os.Getenv(targetEnv), 10, 32)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad target:", err)
		return 2
	}
	// The event must not end this process when Windows sends it here too.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)
	// The helper has no console when it is started detached. That is fine.
	_ = FreeConsole()
	if err := AttachConsole(uint32(pid)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := SendConsoleBreak(uint32(pid)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// helper is a started helper process.
type helper struct {
	cmd *exec.Cmd
	// ended is closed when the helper has ended and its exit code is known.
	ended chan struct{}
}

// pid returns the process ID of the helper.
func (h *helper) pid() int { return h.cmd.Process.Pid }

// startRole starts a helper and waits until it has printed "ready". The
// helper is ended when the test ends.
func startRole(t *testing.T, role string, flags uint32) *helper {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), roleEnv+"="+role)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("make the output pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the %s helper: %v", role, err)
	}
	line, readErr := bufio.NewReader(stdout).ReadString('\n')

	// A command can be waited for once, and only after the last read from
	// its pipe. This goroutine is the only caller of Wait.
	h := &helper{cmd: cmd, ended: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(h.ended)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-h.ended
	})
	if readErr != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("the %s helper did not get ready: %q, %v", role, line, readErr)
	}
	return h
}

func TestProcessesHoldsThisProcess(t *testing.T) {
	entries, err := Processes()
	if err != nil {
		t.Fatalf("Processes: %v", err)
	}
	self := uint32(os.Getpid())
	for _, entry := range entries {
		if entry.PID != self {
			continue
		}
		if entry.ParentPID != uint32(os.Getppid()) {
			t.Errorf("parent = %d, want %d", entry.ParentPID, os.Getppid())
		}
		if !strings.HasSuffix(strings.ToLower(entry.Exe), ".exe") {
			t.Errorf("Exe = %q, want the name of a program file", entry.Exe)
		}
		return
	}
	t.Fatalf("the snapshot of %d processes does not hold process %d", len(entries), self)
}

func TestCreationTimeOfThisProcess(t *testing.T) {
	process, err := OpenProcess(uint32(os.Getpid()), ProcessQueryLimited|ProcessSynchronize)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer process.Close()

	first, err := process.CreationTime()
	if err != nil {
		t.Fatalf("CreationTime: %v", err)
	}
	second, err := process.CreationTime()
	if err != nil {
		t.Fatalf("CreationTime, second call: %v", err)
	}
	if first != second {
		t.Errorf("the creation time changed: %d, then %d", first, second)
	}

	// The value is in 100-nanosecond steps since 1601. This process started
	// a moment ago.
	const stepsFrom1601To1970 = 116444736000000000
	created := time.Unix(0, (first-stepsFrom1601To1970)*100)
	if age := time.Since(created); age < 0 || age > time.Hour {
		t.Errorf("the creation time is %v, which is %v ago", created, age)
	}

	exited, err := process.Exited()
	if err != nil {
		t.Fatalf("Exited: %v", err)
	}
	if exited {
		t.Error("Exited reports that the test process has ended")
	}
}

func TestOpenProcessOfAnUnusedID(t *testing.T) {
	// Process IDs are small numbers. This one is far above them.
	const unused = 0xFFFFFFF0
	process, err := OpenProcess(unused, ProcessQueryLimited)
	if err == nil {
		process.Close()
		t.Fatal("OpenProcess opened a process ID that should not exist")
	}
	if !errors.Is(err, ErrProcessNotFound) {
		t.Errorf("error = %v, want ErrProcessNotFound", err)
	}
}

// This test only tries to open processes. It needs a process that Windows
// does not let the test open, such as a service. It skips when the machine
// has none, for example when the test runs with every right.
func TestOpenProcessOfAProcessThatRefusesTheOpen(t *testing.T) {
	entries, err := Processes()
	if err != nil {
		t.Fatalf("Processes: %v", err)
	}
	for _, entry := range entries {
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.PID)
		if err == nil {
			_ = windows.CloseHandle(handle)
			continue
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			continue
		}
		process, err := OpenProcess(entry.PID, ProcessQueryLimited)
		switch {
		case err == nil:
			// The process ended, and its ID went to a new process.
			process.Close()
		case errors.Is(err, ErrProcessNotFound):
			// The process ended.
		case errors.Is(err, ErrProcessDenied):
			return
		default:
			t.Fatalf("OpenProcess of a process that Windows refuses to open: error = %v, want ErrProcessDenied", err)
		}
	}
	t.Skip("no process of this machine refuses the open")
}

func TestHasExitCodeNeedsOnlyTheQueryRight(t *testing.T) {
	target := startRole(t, roleSleep, CreateNoWindow)
	process, err := OpenProcess(uint32(target.pid()), ProcessQueryLimited)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer process.Close()

	// This handle cannot wait, so Exited has no answer.
	if exited, err := process.Exited(); err == nil {
		t.Errorf("Exited on a handle without the wait right = %v, want an error", exited)
	}
	if has, err := process.HasExitCode(); err != nil || has {
		t.Fatalf("HasExitCode on a running process = %v, %v; want false, nil", has, err)
	}

	if err := target.cmd.Process.Kill(); err != nil {
		t.Fatalf("end the helper: %v", err)
	}
	waitExit(t, target)
	// The handle is still open, so the ID still names the ended process.
	if has, err := process.HasExitCode(); err != nil || !has {
		t.Errorf("HasExitCode on the ended process = %v, %v; want true, nil", has, err)
	}
}

func TestTerminateGivesTheExitCode(t *testing.T) {
	target := startRole(t, roleSleep, CreateNoWindow)
	process, err := OpenProcess(uint32(target.pid()), ProcessTerminate|ProcessQueryLimited|ProcessSynchronize)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer process.Close()

	if exited, err := process.Wait(50 * time.Millisecond); err != nil || exited {
		t.Fatalf("Wait on a running process = %v, %v; want false, nil", exited, err)
	}
	if err := process.Terminate(exitTerminate); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	exited, err := process.Wait(15 * time.Second)
	if err != nil || !exited {
		t.Fatalf("Wait after Terminate = %v, %v; want true, nil", exited, err)
	}
	code, err := process.ExitCode()
	if err != nil {
		t.Fatalf("ExitCode: %v", err)
	}
	if code != exitTerminate {
		t.Errorf("exit code = %d, want %d", code, exitTerminate)
	}
	// The handle is still open, so the ID still names the ended process.
	again, err := OpenProcess(uint32(target.pid()), ProcessQueryLimited|ProcessSynchronize)
	if err != nil {
		t.Fatalf("OpenProcess of the ended process: %v", err)
	}
	defer again.Close()
	if exited, err := again.Exited(); err != nil || !exited {
		t.Errorf("Exited on the ended process = %v, %v; want true, nil", exited, err)
	}
}

func TestCloseTwice(t *testing.T) {
	process, err := OpenProcess(uint32(os.Getpid()), ProcessQueryLimited)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	if err := process.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := process.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestConstantsMatchWindows(t *testing.T) {
	tests := []struct {
		name      string
		got, want uint32
	}{
		{"ProcessTerminate", ProcessTerminate, windows.PROCESS_TERMINATE},
		{"ProcessQueryLimited", ProcessQueryLimited, windows.PROCESS_QUERY_LIMITED_INFORMATION},
		{"ProcessSynchronize", ProcessSynchronize, windows.SYNCHRONIZE},
		{"DetachedProcess", DetachedProcess, windows.DETACHED_PROCESS},
		{"CreateNewProcessGroup", CreateNewProcessGroup, windows.CREATE_NEW_PROCESS_GROUP},
		{"CreateBreakawayFromJob", CreateBreakawayFromJob, windows.CREATE_BREAKAWAY_FROM_JOB},
		{"CreateNoWindow", CreateNoWindow, windows.CREATE_NO_WINDOW},
		// Windows documents the exit code of a running process under the
		// name STILL_ACTIVE, with the value of this status.
		{"stillActive", stillActive, uint32(windows.STATUS_PENDING)},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %#x, want %#x", tt.name, tt.got, tt.want)
		}
	}
}

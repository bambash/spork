package winsys

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// sendBreakTo runs the send-break helper against the process pid and returns
// its output and its error.
func sendBreakTo(t *testing.T, pid int) (string, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	sender := exec.Command(exe)
	sender.Env = append(os.Environ(), roleEnv+"="+roleSendBreak, targetEnv+"="+strconv.Itoa(pid))
	sender.SysProcAttr = &syscall.SysProcAttr{CreationFlags: DetachedProcess}
	out, err := sender.CombinedOutput()
	return string(out), err
}

// waitExit waits for the helper to end and returns its exit code.
func waitExit(t *testing.T, h *helper) int {
	t.Helper()
	select {
	case <-h.ended:
		return h.cmd.ProcessState.ExitCode()
	case <-time.After(15 * time.Second):
		t.Fatal("the helper did not end")
		return -1
	}
}

func TestBreakReachesAProcessOnAnotherConsole(t *testing.T) {
	target := startRole(t, roleWaitBreak, CreateNoWindow|CreateNewProcessGroup)

	if out, err := sendBreakTo(t, target.pid()); err != nil {
		t.Fatalf("the send-break helper failed: %v\n%s", err, out)
	}
	if code := waitExit(t, target); code != exitGotBreak {
		t.Errorf("the target ended with code %d, want %d (it got the break event)", code, exitGotBreak)
	}
}

func TestAttachConsoleFailsForAProcessWithoutAConsole(t *testing.T) {
	target := startRole(t, roleSleep, DetachedProcess)

	out, err := sendBreakTo(t, target.pid())
	if err == nil {
		t.Fatalf("the send-break helper attached to a process that has no console:\n%s", out)
	}
	t.Logf("the helper refused, as it should: %v: %s", err, out)
}

// The target has a console of its own and the process group of the test
// process, so it leads no group, and its parent is not on its console. A
// break event that names it fails and reaches no process.
func TestBreakFailsForAProcessWithoutAGroupWhoseParentIsOnAnotherConsole(t *testing.T) {
	target := startRole(t, roleWaitBreak, CreateNoWindow)

	out, err := sendBreakTo(t, target.pid())
	if err == nil {
		t.Errorf("the send-break helper reported no error:\n%s", out)
	}
	select {
	case <-target.ended:
		t.Errorf("the target ended with code %d, want it to run on: it must get no event",
			target.cmd.ProcessState.ExitCode())
	case <-time.After(300 * time.Millisecond):
	}
}

package proc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

func TestLaunchLeavesTheJobOfTheCallerWhenItCan(t *testing.T) {
	const (
		plain = winsys.CreateNoWindow | winsys.CreateNewProcessGroup
		leave = plain | winsys.CreateBreakawayFromJob
	)
	denied := &os.PathError{Op: "fork/exec", Path: "engine.exe", Err: syscall.ERROR_ACCESS_DENIED}
	missing := &os.PathError{Op: "fork/exec", Path: "engine.exe", Err: syscall.ERROR_FILE_NOT_FOUND}
	tests := []struct {
		name string
		// results holds the error of each call of the start function.
		results   []error
		wantFlags []uint32
		// wantTied is set when the process runs inside a job of the caller.
		wantTied bool
		wantErr  error
	}{
		{"the job lets the process leave", []error{nil}, []uint32{leave}, false, nil},
		{"the job keeps its processes", []error{denied, nil}, []uint32{leave, plain}, true, nil},
		{"the start fails for another reason", []error{missing}, []uint32{leave}, false, missing},
		{"the second try fails too", []error{denied, denied}, []uint32{leave, plain}, false, denied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Any process will do as the result of a start that works.
			started, err := os.FindProcess(os.Getpid())
			if err != nil {
				t.Fatal(err)
			}
			defer started.Release()

			spec := Spec{
				Program: filepath.Join(t.TempDir(), "engine.exe"),
				Args:    []string{"--port", "0"},
				Dir:     t.TempDir(),
			}
			files := []*os.File{os.Stdin, os.Stdout, os.Stderr}
			var gotFlags []uint32
			start := func(name string, argv []string, attr *os.ProcAttr) (*os.Process, error) {
				call := len(gotFlags)
				gotFlags = append(gotFlags, attr.Sys.CreationFlags)
				if name != spec.Program {
					t.Errorf("call %d: program = %q, want %q", call, name, spec.Program)
				}
				if want := []string{spec.Program, "--port", "0"}; !slices.Equal(argv, want) {
					t.Errorf("call %d: arguments = %q, want %q", call, argv, want)
				}
				if attr.Dir != spec.Dir {
					t.Errorf("call %d: folder = %q, want %q", call, attr.Dir, spec.Dir)
				}
				// A nil environment would give the process the environment
				// of the caller.
				if attr.Env == nil || len(attr.Env) != 0 {
					t.Errorf("call %d: environment = %#v, want an empty list that is not nil", call, attr.Env)
				}
				if !slices.Equal(attr.Files, files) {
					t.Errorf("call %d: the standard files are not the given ones", call)
				}
				if call >= len(tt.results) {
					t.Fatalf("the start function was called %d times, want %d", call+1, len(tt.results))
				}
				if err := tt.results[call]; err != nil {
					return nil, err
				}
				return started, nil
			}

			process, tied, err := launchWith(start, spec, files)
			if !slices.Equal(gotFlags, tt.wantFlags) {
				t.Errorf("creation flags of the calls = %#x, want %#x", gotFlags, tt.wantFlags)
			}
			if tied != tt.wantTied {
				t.Errorf("tied = %v, want %v", tied, tt.wantTied)
			}
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil || process != started {
				t.Errorf("launchWith = %v, %v; want the started process", process, err)
			}
		})
	}
}

// When nothing can ask the processes, Stop ends them at once: a grace time
// would only wait for a request that never came.
func TestStopEndsTheTreeAtOnceWhenTheRequestCannotBeSent(t *testing.T) {
	tests := []struct {
		name   string
		helper func(t *testing.T) []string
		// wantMessage is a part of what the Manager logs about the request.
		wantMessage string
	}{
		{
			name:        "no helper",
			helper:      func(*testing.T) []string { return nil },
			wantMessage: "no stop helper is set",
		},
		{
			name: "a helper that does not exist",
			helper: func(t *testing.T) []string {
				return []string{filepath.Join(t.TempDir(), "no-such-helper.exe"), signalCommand}
			},
			wantMessage: "the stop request failed",
		},
		{
			name: "a helper that fails",
			helper: func(t *testing.T) []string {
				return []string{testBinary(t), signalCommand, "one-argument-too-many"}
			},
			wantMessage: "the stop helper takes one process ID",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, messages := testManagerWithMessages(t)
			root, leaf, logFile := startTree(t, m, modePolite)

			const grace = time.Minute
			start := time.Now()
			if err := m.Stop(testContext(t), root, StopOptions{Grace: grace, Helper: tt.helper(t)}); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if took := time.Since(start); took >= grace/2 {
				t.Errorf("Stop took %v, want it to end the tree at once and not wait for the grace time of %v", took, grace)
			}
			if m.Alive(root) || m.Alive(leaf) {
				t.Errorf("after Stop: root runs = %v, leaf runs = %v; want both gone", m.Alive(root), m.Alive(leaf))
			}
			// The processes would have stopped by themselves, but nothing
			// reached them.
			for _, line := range logLines(t, logFile) {
				if strings.Contains(line, "stopping") {
					t.Errorf("a process got a stop request: %q", line)
				}
			}
			if code, known, err := m.Wait(testContext(t), root); err != nil || !known || code != killExitCode {
				t.Errorf("Wait = %d, %v, %v; want %d, true, nil", code, known, err, killExitCode)
			}
			if !strings.Contains(messages.String(), tt.wantMessage) {
				t.Errorf("the messages of the Manager do not hold %q:\n%s", tt.wantMessage, messages.String())
			}
		})
	}
}

// runStopHelper runs the stop helper for a process ID, the way Stop runs it,
// and returns its exit code and its output.
func runStopHelper(t *testing.T, pid string) (code int, output string) {
	t.Helper()
	cmd := exec.Command(testBinary(t), signalCommand, pid)
	// The helper must not share the console of the test process.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: winsys.DetachedProcess}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, string(out)
	case errors.As(err, &exit):
		return exit.ExitCode(), string(out)
	}
	t.Fatalf("run the stop helper for %s: %v\n%s", pid, err, out)
	return -1, ""
}

// The stop helper must fail, and say why, for a process that it cannot
// reach. Stop then falls back to the hard end.
func TestTheStopHelperFailsForAProcessItCannotReach(t *testing.T) {
	// Windows gives out low numbers, so no process has this ID.
	const unused = 0xFFFFFFF0
	code, out := runStopHelper(t, strconv.FormatUint(unused, 10))
	if code != 1 {
		t.Fatalf("the stop helper ended with code %d, want 1\n%s", code, out)
	}
	if !strings.Contains(out, "attach console") {
		t.Errorf("the stop helper does not say what failed:\n%s", out)
	}

	// Numbers that are no process ID. The helper refuses them before it
	// touches a console.
	for _, pid := range []string{"-4", "0", "4", strconv.FormatUint(unused+1, 10), strconv.FormatUint(unused+3, 10)} {
		code, out := runStopHelper(t, pid)
		if code != 1 {
			t.Errorf("the stop helper ended with code %d for %s, want 1\n%s", code, pid, out)
		}
		if !strings.Contains(out, "not a process ID") {
			t.Errorf("the stop helper does not refuse %s:\n%s", pid, out)
		}
	}
}

func TestValidPID(t *testing.T) {
	tests := []struct {
		pid  int
		want bool
	}{
		{8, true},
		{12, true},
		{4096, true},
		{0xFFFFFFFC, true},
		// The idle process and the System process.
		{0, false},
		{4, false},
		// Windows would take each of these for the process 4096.
		{4097, false},
		{4098, false},
		{4099, false},
		{1, false},
		{2, false},
		{3, false},
		{5, false},
		{-4, false},
		{-4096, false},
		{0xFFFFFFFF, false},
		{1 << 32, false},
		{1<<32 + 4096, false},
	}
	for _, tt := range tests {
		if got := validPID(tt.pid); got != tt.want {
			t.Errorf("validPID(%d) = %v, want %v", tt.pid, got, tt.want)
		}
	}
}

func TestBaseName(t *testing.T) {
	tests := []struct{ exe, want string }{
		{"engine.exe", "engine.exe"},
		{`tools\engine.exe`, "engine.exe"},
		{`\Device\HarddiskVolume3\tools\engine.exe`, "engine.exe"},
		{"tools/bin/engine.exe", "engine.exe"},
		{`tools\`, ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := baseName(tt.exe); got != tt.want {
			t.Errorf("baseName(%q) = %q, want %q", tt.exe, got, tt.want)
		}
	}
}

// Windows ignores the two low bits of a process ID, so three more numbers
// open the same process. A check that compares the numbers, such as the one
// for the calling process, takes them for other processes. An identity with
// such a number names no process, also when its creation stamp is right.
func TestAnAliasOfAProcessIDNamesNoProcess(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modeIgnore)
	id := startHelper(t, m, spec)
	readyPID(t, spec.LogFile, "leaf")
	sys := newWindowsSystem()
	helper := []string{testBinary(t), signalCommand}

	for low := 1; low <= 3; low++ {
		alias := Identity{PID: id.PID + low, Created: id.Created}
		if _, err := sys.created(alias.PID); !errors.Is(err, errGone) {
			t.Errorf("created(%d): error = %v, want errGone", alias.PID, err)
		}
		if m.Alive(alias) {
			t.Errorf("Alive(%+v) = true", alias)
		}
		if tree, err := m.Tree(alias); err != nil || len(tree) != 0 {
			t.Errorf("Tree(%+v) = %v, %v; want no processes", alias, tree, err)
		}
		if err := sys.ask(testContext(t), alias, helper); err != nil {
			t.Errorf("ask(%+v): %v", alias, err)
		}
		if err := sys.kill(alias); err != nil {
			t.Errorf("kill(%+v): %v", alias, err)
		}
		withRequest := StopOptions{Grace: time.Second, Helper: helper, FromStart: true}
		for _, opts := range []StopOptions{{}, withRequest} {
			if err := m.Stop(testContext(t), alias, opts); err != nil {
				t.Errorf("Stop(%+v) with grace %v: %v", alias, opts.Grace, err)
			}
		}
		if _, known, err := m.Wait(testContext(t), alias); err != nil || known {
			t.Errorf("Wait(%+v) = known %v, %v; want false, nil", alias, known, err)
		}
	}

	// Give a wrong stop the time to show.
	time.Sleep(200 * time.Millisecond)
	if !m.Alive(id) {
		t.Fatal("the process was stopped through an alias of its ID")
	}
	if lines := logLines(t, spec.LogFile); len(lines) != 1 {
		t.Errorf("the process wrote more than its ready line, so something reached it:\n%s", strings.Join(lines, "\n"))
	}
	// The next part aims at the test process. Do not run it when an alias
	// got through above.
	if t.Failed() {
		return
	}

	// A saved identity that was damaged: the creation stamp of the calling
	// process, and a number that Windows takes for its ID.
	created, err := sys.created(os.Getpid())
	if err != nil {
		t.Fatalf("read the creation stamp of the test process: %v", err)
	}
	for low := 1; low <= 3; low++ {
		alias := Identity{PID: os.Getpid() + low, Created: created}
		if m.Alive(alias) {
			t.Fatalf("Alive(%+v) = true for an alias of the test process", alias)
		}
		if err := m.Stop(testContext(t), alias, StopOptions{}); err != nil {
			t.Errorf("Stop(%+v): %v", alias, err)
		}
	}
}

// The Windows code refuses the calling process by itself, whatever the
// Manager has checked before.
func TestTheWindowsCodeRefusesTheCallingProcess(t *testing.T) {
	sys := newWindowsSystem()
	// The creation stamp is not the one of the test process, so that a
	// missing check ends nothing.
	self := Identity{PID: os.Getpid(), Created: 1}
	if err := sys.kill(self); !errors.Is(err, errStopSelf) {
		t.Errorf("kill of the test process: error = %v, want errStopSelf", err)
	}
	if err := sys.ask(testContext(t), self, []string{testBinary(t), signalCommand}); !errors.Is(err, errStopSelf) {
		t.Errorf("ask of the test process: error = %v, want errStopSelf", err)
	}
}

// A break event names a process group. This test records what Windows does
// with the ID of a process inside a tree, which leads no group: it reports
// no error, and it sends the event to every process on the console. That is
// why Stop asks a root from Start only.
func TestABreakEventForAProcessInsideATreeReachesTheWholeConsole(t *testing.T) {
	m := testManager(t)
	// The root started the leaf without a process group of its own, so the
	// leaf is in the group of the root.
	root, leaf, logFile := startTree(t, m, modeIgnore)
	// A second tree. Start gave it another console.
	_, _, otherLog := startTree(t, m, modeIgnore)

	// The helper runs in a process of its own: it changes the console of
	// its process.
	if code, out := runStopHelper(t, strconv.Itoa(leaf.PID)); code != 0 {
		t.Fatalf("the stop helper ended with code %d for a process inside a tree, want 0\n%s", code, out)
	}
	waitForLine(t, logFile, "leaf ignored the request")
	// The event named the leaf, and the root got it too.
	waitForLine(t, logFile, "root ignored the request")

	// The event does not leave the console.
	time.Sleep(200 * time.Millisecond)
	for _, line := range logLines(t, otherLog) {
		if strings.Contains(line, "request") {
			t.Errorf("a process on another console got the event: %q", line)
		}
	}
	if !m.Alive(root) || !m.Alive(leaf) {
		t.Errorf("after the event: root runs = %v, leaf runs = %v; want both to run", m.Alive(root), m.Alive(leaf))
	}
}

// The identity check of the Windows code uses one handle for the check and
// for the end, so it can be tested only with real processes.
func TestKillChecksTheCreationStampOnWindows(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)
	id := startHelper(t, m, spec)
	readyPID(t, spec.LogFile, "leaf")
	sys := newWindowsSystem()

	other := Identity{PID: id.PID, Created: id.Created + 1}
	if err := sys.kill(other); err != nil {
		t.Errorf("kill with another creation stamp: %v", err)
	}
	if err := sys.ask(testContext(t), other, []string{testBinary(t), signalCommand}); err != nil {
		t.Errorf("ask with another creation stamp: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if !m.Alive(id) {
		t.Fatal("the process was ended through an identity with another creation stamp")
	}

	if err := sys.kill(id); err != nil {
		t.Fatalf("kill: %v", err)
	}
	if code, known, err := m.Wait(testContext(t), id); err != nil || !known || code != killExitCode {
		t.Errorf("Wait = %d, %v, %v; want %d, true, nil", code, known, err, killExitCode)
	}
	// A process that is gone is not an error.
	if err := sys.kill(id); err != nil {
		t.Errorf("kill of a process that is gone: %v", err)
	}
	if err := sys.ask(testContext(t), id, []string{testBinary(t), signalCommand}); err != nil {
		t.Errorf("ask of a process that is gone: %v", err)
	}
	if _, err := sys.created(id.PID); !errors.Is(err, errGone) {
		t.Errorf("created of a process that is gone: error = %v, want errGone", err)
	}
}

// errOpenRefused is the error of an open that Windows refuses.
var errOpenRefused = fmt.Errorf("open process: %w", winsys.ErrProcessDenied)

// openRecorder stands between the Windows code and the open call. It records
// the rights of each open of one process, and it can fail such an open. Every
// other open goes through unchanged.
type openRecorder struct {
	pid uint32
	// fail returns the error of an open for the given rights, or nil to let
	// the open through. A nil function lets every open through.
	fail   func(access uint32) error
	rights []uint32
}

// system returns the Windows code on the recorder.
func (r *openRecorder) system() windowsSystem {
	open := newWindowsSystem().open
	return windowsSystem{open: func(pid uint32, access uint32) (*winsys.Process, error) {
		if pid == r.pid {
			r.rights = append(r.rights, access)
			if r.fail != nil {
				if err := r.fail(access); err != nil {
					return nil, err
				}
			}
		}
		return open(pid, access)
	}}
}

// A saved identity can outlive its process, and its ID can go to a process
// that the user cannot open, such as a service. Such an identity must not
// stay alive.
//
// This test only tries to open processes. It asks, ends and waits for none
// of them. It skips when the machine has no process that refuses the open,
// for example when the test runs with every right.
func TestAnIDOfAProcessThatRefusesALookIsNotAlive(t *testing.T) {
	m := testManager(t)
	sys := newWindowsSystem()
	own, err := sys.created(os.Getpid())
	if err != nil {
		t.Fatalf("read the creation stamp of the test process: %v", err)
	}
	entries, err := winsys.Processes()
	if err != nil {
		t.Fatalf("list the processes: %v", err)
	}
	for _, entry := range entries {
		pid := int(entry.PID)
		// The Windows code takes no other number for a process ID.
		if !validPID(pid) || !refusesTheOpen(entry.PID) {
			continue
		}
		_, lookErr := sys.created(pid)
		// The test cannot know the creation stamp of the process. No stamp
		// must make the identity alive.
		var alive []int64
		for _, created := range []int64{1, own, math.MaxInt64} {
			if m.Alive(Identity{PID: pid, Created: created}) {
				alive = append(alive, created)
			}
		}
		if !refusesTheOpen(entry.PID) {
			// The process ended during the looks, so they tell nothing.
			// Try the next one.
			continue
		}
		if !errors.Is(lookErr, errRefused) {
			t.Errorf("created(%d) for a process that refuses the open: error = %v, want errRefused", pid, lookErr)
		}
		if len(alive) != 0 {
			t.Errorf("Alive = true for the ID %d of a process that refuses a look, with the creation stamps %v", pid, alive)
		}
		return
	}
	t.Skip("no process of this machine refuses the open")
}

// refusesTheOpen reports whether a process has the ID and Windows does not
// let the caller open it for a look. It only tries to open the process.
func refusesTheOpen(pid uint32) bool {
	process, err := winsys.OpenProcess(pid, winsys.ProcessQueryLimited)
	if err == nil {
		process.Close()
	}
	return errors.Is(err, winsys.ErrProcessDenied)
}

// Start makes a process that the caller can always open. So the Windows code
// takes a process that refuses a look for another process. This test refuses
// the open of a helper of its own. No call must touch the helper.
func TestTheWindowsCodeTakesAProcessThatRefusesALookForAnotherProcess(t *testing.T) {
	started := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modeIgnore)
	id := startHelper(t, started, spec)
	readyPID(t, spec.LogFile, "leaf")
	helper := []string{testBinary(t), signalCommand}

	rec := &openRecorder{pid: uint32(id.PID), fail: func(uint32) error { return errOpenRefused }}
	sys := rec.system()

	if _, err := sys.created(id.PID); !errors.Is(err, errRefused) {
		t.Errorf("created: error = %v, want errRefused", err)
	}
	if err := sys.ask(testContext(t), id, helper); err != nil {
		t.Errorf("ask: %v", err)
	}
	if code, known, err := sys.wait(testContext(t), id); err != nil || known {
		t.Errorf("wait = %d, %v, %v; want no exit code and no error", code, known, err)
	}
	// The right to end a process is another matter. Windows can refuse it
	// for a process that it lets the caller look at, so a refusal is an
	// error there.
	if err := sys.kill(id); !errors.Is(err, winsys.ErrProcessDenied) {
		t.Errorf("kill: error = %v, want the error of the open", err)
	}

	m := newManager(sys, realClock{}, nil)
	if m.Alive(id) {
		t.Error("Alive = true for a process that refuses a look")
	}
	if tree, err := m.Tree(id); err != nil || len(tree) != 0 {
		t.Errorf("Tree = %v, %v; want no processes and no error", tree, err)
	}
	withRequest := StopOptions{Grace: time.Second, Helper: helper, FromStart: true}
	for _, opts := range []StopOptions{{}, withRequest} {
		if err := m.Stop(testContext(t), id, opts); !errors.Is(err, ErrIdentityMismatch) {
			t.Errorf("Stop with grace %v: error = %v, want ErrIdentityMismatch", opts.Grace, err)
		}
	}
	if code, known, err := m.Wait(testContext(t), id); err != nil || known {
		t.Errorf("Wait = %d, %v, %v; want no exit code and no error", code, known, err)
	}

	// Give a wrong stop the time to show.
	time.Sleep(200 * time.Millisecond)
	if !started.Alive(id) {
		t.Fatal("the process was stopped although the look at it was refused")
	}
	if lines := logLines(t, spec.LogFile); len(lines) != 1 {
		t.Errorf("the process wrote more than its ready line, so something reached it:\n%s", strings.Join(lines, "\n"))
	}
}

// An open can fail without an answer, for example when the system has no
// handle left. That says nothing about the process.
func TestTheWindowsCodeCannotSayWhenAnOpenFailsForAnotherReason(t *testing.T) {
	started := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modeIgnore)
	id := startHelper(t, started, spec)
	readyPID(t, spec.LogFile, "leaf")
	helper := []string{testBinary(t), signalCommand}

	rec := &openRecorder{pid: uint32(id.PID), fail: func(uint32) error { return errShortage }}
	sys := rec.system()

	if _, err := sys.created(id.PID); !errors.Is(err, errShortage) {
		t.Errorf("created: error = %v, want the error of the open", err)
	}
	if err := sys.ask(testContext(t), id, helper); !errors.Is(err, errShortage) {
		t.Errorf("ask: error = %v, want the error of the open", err)
	}
	if err := sys.kill(id); !errors.Is(err, errShortage) {
		t.Errorf("kill: error = %v, want the error of the open", err)
	}
	if _, _, err := sys.wait(testContext(t), id); !errors.Is(err, errShortage) {
		t.Errorf("wait: error = %v, want the error of the open", err)
	}

	m := newManager(sys, realClock{}, nil)
	if !m.Alive(id) {
		t.Error("Alive = false, but nothing says that the process is gone")
	}
	if tree, err := m.Tree(id); !errors.Is(err, errShortage) || len(tree) != 0 {
		t.Errorf("Tree = %v, %v; want no processes and the error of the open", tree, err)
	}
	if err := m.Stop(testContext(t), id, StopOptions{}); !errors.Is(err, errShortage) {
		t.Errorf("Stop: error = %v, want the error of the open", err)
	}
	if _, _, err := m.Wait(testContext(t), id); !errors.Is(err, errShortage) {
		t.Errorf("Wait: error = %v, want the error of the open", err)
	}

	time.Sleep(200 * time.Millisecond)
	if !started.Alive(id) {
		t.Fatal("the process was stopped although nothing confirmed its identity")
	}
	if lines := logLines(t, spec.LogFile); len(lines) != 1 {
		t.Errorf("the process wrote more than its ready line, so something reached it:\n%s", strings.Join(lines, "\n"))
	}
}

// Windows can refuse the wait right for a process that it lets the caller
// look at. That refusal does not say whose process this is. The wait then
// looks at the process until it is gone.
func TestWaitLooksAtAProcessThatRefusesTheWaitRight(t *testing.T) {
	started := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)
	id := startHelper(t, started, spec)
	readyPID(t, spec.LogFile, "leaf")

	rec := &openRecorder{pid: uint32(id.PID), fail: func(access uint32) error {
		if access&winsys.ProcessSynchronize != 0 {
			return errOpenRefused
		}
		return nil
	}}
	sys := rec.system()

	// Another creation stamp names another process: the wait is over at once.
	other := Identity{PID: id.PID, Created: id.Created + 1}
	if code, known, err := sys.wait(testContext(t), other); err != nil || known {
		t.Errorf("wait for another creation stamp = %d, %v, %v; want no exit code and no error", code, known, err)
	}

	type exit struct {
		code  int
		known bool
		err   error
	}
	waited := make(chan exit, 1)
	waitCtx := testContext(t)
	go func() {
		code, known, err := sys.wait(waitCtx, id)
		waited <- exit{code, known, err}
	}()
	select {
	case got := <-waited:
		t.Fatalf("wait returned %+v while the process runs", got)
	case <-time.After(5 * waitSlice):
	}

	if err := started.Stop(testContext(t), id, StopOptions{}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case got := <-waited:
		if got.err != nil || got.known {
			t.Errorf("wait = %+v, want no exit code and no error", got)
		}
	case <-time.After(waitLimit):
		t.Fatal("wait did not return after the process had ended")
	}
}

// A wait by looks ends with its context.
func TestWaitByLooksEndsWithItsContext(t *testing.T) {
	started := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)
	id := startHelper(t, started, spec)
	readyPID(t, spec.LogFile, "leaf")

	rec := &openRecorder{pid: uint32(id.PID), fail: func(access uint32) error {
		if access&winsys.ProcessSynchronize != 0 {
			return errOpenRefused
		}
		return nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*waitSlice)
	defer cancel()
	_, known, err := rec.system().wait(ctx, id)
	if !errors.Is(err, context.DeadlineExceeded) || known {
		t.Errorf("wait = known %v, %v; want false and context.DeadlineExceeded", known, err)
	}
	if !started.Alive(id) {
		t.Error("the process is gone after a wait")
	}
}

// A refused open has a meaning for a look, so a look asks for the least: the
// right to query. Only the wait and the end ask for more.
func TestTheWindowsCodeAsksOnlyForTheRightsItNeeds(t *testing.T) {
	started := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modeIgnore)
	id := startHelper(t, started, spec)
	readyPID(t, spec.LogFile, "leaf")

	rec := &openRecorder{pid: uint32(id.PID)}
	sys := rec.system()
	const (
		look = winsys.ProcessQueryLimited
		wait = winsys.ProcessQueryLimited | winsys.ProcessSynchronize
		end  = winsys.ProcessTerminate | winsys.ProcessQueryLimited | winsys.ProcessSynchronize
	)
	calls := []struct {
		name string
		call func() error
		want uint32
	}{
		{"created", func() error { _, err := sys.created(id.PID); return err }, look},
		{"ask", func() error { return sys.ask(testContext(t), id, []string{testBinary(t), signalCommand}) }, look},
		{"kill", func() error { return sys.kill(id) }, end},
		// The process has ended. The wait opens it all the same.
		{"wait", func() error { _, _, err := sys.wait(testContext(t), id); return err }, wait},
	}
	for _, c := range calls {
		rec.rights = nil
		if err := c.call(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if want := []uint32{c.want}; !slices.Equal(rec.rights, want) {
			t.Errorf("%s opened the process for the rights %#x, want %#x", c.name, rec.rights, want)
		}
	}
}

// Windows sets the exit code of a process when its end begins. The process
// can hold its memory and its files for some time after that. A process
// counts as gone only when its end is complete.
func TestAProcessIsGoneOnlyWhenItsEndIsComplete(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)
	id := startHelper(t, m, spec)
	readyPID(t, spec.LogFile, "leaf")
	sys := newWindowsSystem()

	// This handle tells exactly when the end is complete. It also keeps the
	// ended process in the system, so its ID still opens it.
	watch, err := winsys.OpenProcess(uint32(id.PID), winsys.ProcessSynchronize)
	if err != nil {
		t.Fatalf("open the helper: %v", err)
	}
	defer watch.Close()

	if err := sys.kill(id); err != nil {
		t.Fatalf("kill: %v", err)
	}
	deadline := time.Now().Add(waitLimit)
	for {
		_, err := sys.created(id.PID)
		if errors.Is(err, errGone) {
			break
		}
		if err != nil {
			t.Fatalf("created: %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatal("the ended process still reads as running")
		}
	}
	if exited, err := watch.Exited(); err != nil || !exited {
		t.Errorf("the process reads as gone, and its end is not complete: Exited = %v, %v", exited, err)
	}
	if m.Alive(id) {
		t.Error("Alive = true for a process that has ended and that an open handle keeps in the system")
	}
}

// A look has no wait right. For a process with an exit code it asks for that
// right in a second open. When Windows refuses, the exit code is all that
// tells that the process has ended.
func TestTheLookTakesTheExitCodeWhenItCannotWait(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)
	id := startHelper(t, m, spec)
	readyPID(t, spec.LogFile, "leaf")

	// This handle keeps the ended process in the system.
	keep, err := winsys.OpenProcess(uint32(id.PID), winsys.ProcessQueryLimited)
	if err != nil {
		t.Fatalf("open the helper: %v", err)
	}
	defer keep.Close()

	rec := &openRecorder{pid: uint32(id.PID), fail: func(access uint32) error {
		if access&winsys.ProcessSynchronize != 0 {
			return errOpenRefused
		}
		return nil
	}}
	sys := rec.system()

	if created, err := sys.created(id.PID); err != nil || created != id.Created {
		t.Fatalf("created of the running process = %d, %v; want %d, nil", created, err, id.Created)
	}
	if want := []uint32{winsys.ProcessQueryLimited}; !slices.Equal(rec.rights, want) {
		t.Errorf("the look at a running process opened it for the rights %#x, want %#x", rec.rights, want)
	}

	if err := m.Stop(testContext(t), id, StopOptions{}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	rec.rights = nil
	if _, err := sys.created(id.PID); !errors.Is(err, errGone) {
		t.Errorf("created of the ended process: error = %v, want errGone", err)
	}
	if want := []uint32{winsys.ProcessQueryLimited, winsys.ProcessSynchronize}; !slices.Equal(rec.rights, want) {
		t.Errorf("the look at an ended process opened it for the rights %#x, want %#x", rec.rights, want)
	}
}

func TestNumbersThatAreNoProcessIDAreGone(t *testing.T) {
	sys := newWindowsSystem()
	self := os.Getpid()
	for _, pid := range []int{0, -1, -4, 4, 1 << 32, 1 << 40, self + 1, self + 2, self + 3} {
		if _, err := sys.created(pid); !errors.Is(err, errGone) {
			t.Errorf("created(%d): error = %v, want errGone", pid, err)
		}
		// The creation stamp belongs to no process, so that a missing check
		// ends nothing.
		id := Identity{PID: pid, Created: 1}
		if err := sys.kill(id); err != nil {
			t.Errorf("kill(%d): %v", pid, err)
		}
		if _, known, err := sys.wait(testContext(t), id); err != nil || known {
			t.Errorf("wait(%d) = known %v, %v; want false, nil", pid, known, err)
		}
	}
}

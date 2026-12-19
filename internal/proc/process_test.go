package proc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// startTree starts a tree helper in the given mode and waits until the root
// and the leaf are ready. It returns the identities of both and the log.
func startTree(t *testing.T, m *Manager, mode string) (root, leaf Identity, logFile string) {
	t.Helper()
	spec := helperSpec(t, roleTree, modeEnv+"="+mode)
	root = startHelper(t, m, spec)
	readyPID(t, spec.LogFile, "root")
	leafPID := readyPID(t, spec.LogFile, "leaf")

	tree, err := m.Tree(root)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	leaf, ok := find(tree, leafPID)
	if !ok {
		t.Fatalf("Tree = %v, which does not hold the leaf process %d", tree, leafPID)
	}
	// The leaf must also go when a test fails after the root has ended.
	endAtCleanup(t, m, leaf)
	return root, leaf, spec.LogFile
}

func TestTreeFindsTheChildAndTheGrandchild(t *testing.T) {
	m := testManager(t)
	root, leaf, _ := startTree(t, m, modePlain)

	tree, err := m.Tree(root)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	if len(tree) == 0 || tree[0] != root {
		t.Fatalf("Tree = %v, want the root %v first", tree, root)
	}
	if !slices.Contains(tree, leaf) {
		t.Errorf("Tree = %v, want it to hold the leaf %v", tree, leaf)
	}
	for _, id := range tree {
		if !m.Alive(id) {
			t.Errorf("Tree holds %v, which does not run", id)
		}
		if id.PID == os.Getpid() {
			t.Errorf("Tree holds the test process")
		}
	}
	if leaf.Created < root.Created {
		t.Errorf("the leaf (stamp %d) is older than the root (stamp %d)", leaf.Created, root.Created)
	}

	// The tree of the leaf does not go up to the root.
	leafTree, err := m.Tree(leaf)
	if err != nil {
		t.Fatalf("Tree of the leaf: %v", err)
	}
	if len(leafTree) == 0 || leafTree[0] != leaf || slices.Contains(leafTree, root) {
		t.Errorf("Tree of the leaf = %v, want the leaf first and no root", leafTree)
	}
}

func TestStopEndsTheWholeTreeWhenItIsAsked(t *testing.T) {
	m := testManager(t)
	root, leaf, logFile := startTree(t, m, modePolite)
	tree, err := m.Tree(root)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}

	const grace = 20 * time.Second
	start := time.Now()
	if err := m.Stop(testContext(t), root, stopOptions(t, grace)); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if took := time.Since(start); took >= grace {
		t.Errorf("Stop took %v: the request did not stop the tree, the hard end did", took)
	}
	for _, id := range tree {
		if m.Alive(id) {
			t.Errorf("process %d still runs after Stop", id.PID)
		}
	}
	if m.Alive(leaf) {
		t.Errorf("the leaf still runs after Stop")
	}

	// Both processes got the request and ended by themselves.
	waitForLine(t, logFile, "root stopping")
	waitForLine(t, logFile, "leaf stopping")
	code, known, err := m.Wait(testContext(t), root)
	if err != nil || !known || code != 0 {
		t.Errorf("Wait = %d, %v, %v; want 0, true, nil", code, known, err)
	}
}

// A program that does not listen for the stop request is ended by the
// request itself: the system does to it what it does to any program.
func TestStopEndsATreeThatDoesNotListen(t *testing.T) {
	m := testManager(t)
	root, leaf, _ := startTree(t, m, modePlain)

	const grace = 20 * time.Second
	start := time.Now()
	if err := m.Stop(testContext(t), root, stopOptions(t, grace)); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if took := time.Since(start); took >= grace {
		t.Errorf("Stop took %v: the request did not stop the tree, the hard end did", took)
	}
	if m.Alive(root) || m.Alive(leaf) {
		t.Errorf("after Stop: root runs = %v, leaf runs = %v; want both gone", m.Alive(root), m.Alive(leaf))
	}
	code, known, err := m.Wait(testContext(t), root)
	if err != nil || !known || code != unheardCode() {
		t.Errorf("Wait = %d, %v, %v; want %d, true, nil", code, known, err, unheardCode())
	}
}

func TestStopEndsATreeThatIgnoresTheRequest(t *testing.T) {
	m := testManager(t)
	root, leaf, logFile := startTree(t, m, modeIgnore)
	tree, err := m.Tree(root)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}

	// First show that the request reaches both processes and stops neither.
	// This Stop has a long grace time. The test calls it off when both
	// processes have reported the request, however long that takes.
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	longGrace := stopOptions(t, 2*waitLimit)
	calledOff := make(chan error, 1)
	go func() { calledOff <- m.Stop(ctx, root, longGrace) }()
	waitForLine(t, logFile, "root ignored the request")
	waitForLine(t, logFile, "leaf ignored the request")
	cancel()
	select {
	case err := <-calledOff:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Stop that was called off: error = %v, want context.Canceled", err)
		}
	case <-time.After(waitLimit):
		t.Fatal("Stop did not return after its context ended")
	}
	if !m.Alive(root) || !m.Alive(leaf) {
		t.Fatalf("after the Stop that was called off: root runs = %v, leaf runs = %v; want both to run",
			m.Alive(root), m.Alive(leaf))
	}

	// Then the whole Stop: the grace time passes, and Stop ends the tree.
	const grace = 500 * time.Millisecond
	start := time.Now()
	if err := m.Stop(testContext(t), root, stopOptions(t, grace)); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if took := time.Since(start); took < grace {
		t.Errorf("Stop took %v, want it to wait for the grace time of %v first", took, grace)
	}
	for _, id := range tree {
		if m.Alive(id) {
			t.Errorf("process %d still runs after Stop", id.PID)
		}
	}
	if m.Alive(leaf) {
		t.Errorf("the leaf still runs after Stop")
	}
	code, known, err := m.Wait(testContext(t), root)
	if err != nil || !known || code != endedCode() {
		t.Errorf("Wait = %d, %v, %v; want %d, true, nil", code, known, err, endedCode())
	}
}

// A request names a process group, so it is for a root only. For a process
// inside a tree Stop sends no request: on Windows it would reach the other
// processes on the console too.
func TestStopSendsNoRequestForAProcessInsideATree(t *testing.T) {
	m := testManager(t)
	root, leaf, logFile := startTree(t, m, modeIgnore)

	const grace = 20 * time.Second
	start := time.Now()
	if err := m.Stop(testContext(t), leaf, stopOptions(t, grace)); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if took := time.Since(start); took >= grace {
		t.Errorf("Stop took %v, want it to end the process without the grace time", took)
	}
	if m.Alive(leaf) {
		t.Error("the leaf still runs after Stop")
	}

	// Give a request the time to show.
	time.Sleep(200 * time.Millisecond)
	if !m.Alive(root) {
		t.Error("Stop of the leaf ended the root")
	}
	for _, line := range logLines(t, logFile) {
		if strings.Contains(line, "request") {
			t.Errorf("a process got a stop request: %q", line)
		}
	}
}

func TestStopWithoutGraceEndsTheTreeAtOnce(t *testing.T) {
	m := testManager(t)
	root, leaf, logFile := startTree(t, m, modeIgnore)

	if err := m.Stop(testContext(t), root, StopOptions{}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if m.Alive(root) || m.Alive(leaf) {
		t.Errorf("after Stop: root runs = %v, leaf runs = %v; want both gone", m.Alive(root), m.Alive(leaf))
	}
	for _, line := range logLines(t, logFile) {
		if strings.Contains(line, "request") {
			t.Errorf("a process got a stop request, but Stop had no grace time: %q", line)
		}
	}
	// A second Stop finds nothing to do.
	if err := m.Stop(testContext(t), root, stopOptions(t, time.Second)); err != nil {
		t.Errorf("Stop of a process that is gone: %v", err)
	}
}

func TestAnotherCreationStampIsNotOurs(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)
	id := startHelper(t, m, spec)
	readyPID(t, spec.LogFile, "leaf")

	// The same process ID, as it would look after the system gave it to a
	// process that Spork did not start.
	for _, other := range []Identity{
		{PID: id.PID, Created: id.Created + 1},
		{PID: id.PID, Created: id.Created - 1},
		{PID: id.PID},
	} {
		if m.Alive(other) {
			t.Errorf("Alive(%v) = true for a creation stamp that is not the one of the process", other)
		}
		if tree, err := m.Tree(other); err != nil || len(tree) != 0 {
			t.Errorf("Tree(%v) = %v, %v; want no processes", other, tree, err)
		}
		if err := m.Stop(testContext(t), other, StopOptions{}); !errors.Is(err, ErrIdentityMismatch) {
			t.Errorf("Stop(%v) without grace: error = %v, want ErrIdentityMismatch", other, err)
		}
		if err := m.Stop(testContext(t), other, stopOptions(t, time.Second)); !errors.Is(err, ErrIdentityMismatch) {
			t.Errorf("Stop(%v) with grace: error = %v, want ErrIdentityMismatch", other, err)
		}
		// The process that this identity names is gone, so there is nothing
		// to wait for.
		if _, known, err := m.Wait(testContext(t), other); err != nil || known {
			t.Errorf("Wait(%v) = known %v, %v; want false, nil", other, known, err)
		}
	}

	// Give a wrong stop the time to show.
	time.Sleep(200 * time.Millisecond)
	if !m.Alive(id) {
		t.Fatal("the process was stopped through an identity with another creation stamp")
	}
	if lines := logLines(t, spec.LogFile); len(lines) != 1 {
		t.Errorf("the process wrote more than its ready line, so something reached it:\n%s", strings.Join(lines, "\n"))
	}
}

// A program records itself with Self, and another process finds it by that
// record. The helper prints its own identity, as a daemon writes it into a
// file. The test is the other process.
func TestSelfNamesTheCallingProcess(t *testing.T) {
	m := testManager(t)
	mine, err := m.Self()
	if err != nil {
		t.Fatalf("Self: %v", err)
	}
	if mine.PID != os.Getpid() {
		t.Errorf("Self names the process %d, and the test process is %d", mine.PID, os.Getpid())
	}
	if !m.Alive(mine) {
		t.Error("Alive = false for the identity of the calling process")
	}
	if again, err := m.Self(); err != nil || again != mine {
		t.Errorf("a second Self = %+v, %v; want %+v, nil", again, err, mine)
	}

	spec := helperSpec(t, roleSelf, modeEnv+"="+modePlain)
	started := startHelper(t, m, spec)
	// The identity goes through JSON, as it does in a file.
	const prefix = "identity "
	var theirs Identity
	saved := strings.TrimPrefix(waitForLine(t, spec.LogFile, prefix), prefix)
	if err := json.Unmarshal([]byte(saved), &theirs); err != nil {
		t.Fatalf("read the recorded identity %q: %v", saved, err)
	}

	if theirs == mine {
		t.Fatalf("the child records the identity of its parent: %+v", theirs)
	}
	// A process reads its own stamp the way its starter read it.
	if theirs != started {
		t.Errorf("the child records the identity %+v, and Start returned %+v for it", theirs, started)
	}
	if !m.Alive(theirs) {
		t.Error("Alive = false for the recorded identity of a running process")
	}

	if err := m.Stop(testContext(t), started, StopOptions{}); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if m.Alive(theirs) {
		t.Error("Alive = true for the recorded identity of a process that has ended")
	}
	if !m.Alive(mine) {
		t.Error("Alive = false for the calling process after the stop of its child")
	}
}

func TestTheProcessOutlivesItsStarter(t *testing.T) {
	m := testManager(t)
	beatLog := filepath.Join(t.TempDir(), "beat.log")
	spec := helperSpec(t, roleStarter, logEnv+"="+beatLog)

	// The starter starts a process through a Manager of its own and ends,
	// like a daemon that goes away.
	starter := startHelper(t, m, spec)
	if code, known, err := m.Wait(testContext(t), starter); err != nil || !known || code != 0 {
		t.Fatalf("Wait for the starter = %d, %v, %v; want 0, true, nil\n%s",
			code, known, err, strings.Join(logLines(t, spec.LogFile), "\n"))
	}

	// The identity went through JSON, as it does in the state file.
	const prefix = "started "
	var id Identity
	saved := strings.TrimPrefix(waitForLine(t, spec.LogFile, prefix), prefix)
	if err := json.Unmarshal([]byte(saved), &id); err != nil {
		t.Fatalf("read the saved identity %q: %v", saved, err)
	}
	endAtCleanup(t, m, id)

	if !m.Alive(id) {
		t.Fatalf("the process %v did not outlive its starter", id)
	}
	// It still writes to its log, with no starter to pass the bytes on.
	before := len(logLines(t, beatLog))
	waitUntil(t, "the process writes more lines", func() bool { return len(logLines(t, beatLog)) > before+2 })

	// This Manager did not start the process. It can wait for it and stop it.
	type exit struct {
		code  int
		known bool
		err   error
	}
	waited := make(chan exit, 1)
	waitCtx := testContext(t)
	go func() {
		code, known, err := m.Wait(waitCtx, id)
		waited <- exit{code, known, err}
	}()
	// On Windows the exit code is known only when Wait has opened the
	// process before it ends.
	time.Sleep(500 * time.Millisecond)

	// The identity is the saved result of a Start call, and the caller
	// says so. Without that, Stop would send no request.
	const grace = 20 * time.Second
	opts := stopOptions(t, grace)
	opts.FromStart = true
	start := time.Now()
	if err := m.Stop(testContext(t), id, opts); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if took := time.Since(start); took >= grace {
		t.Errorf("Stop took %v: the request did not stop the process, the hard end did", took)
	}
	if m.Alive(id) {
		t.Error("the process still runs after Stop")
	}
	waitForLine(t, beatLog, "beat stopping")

	select {
	case got := <-waited:
		if got.err != nil {
			t.Fatalf("Wait: %v", got.err)
		}
		if runtime.GOOS == "windows" {
			if !got.known || got.code != 0 {
				t.Errorf("Wait = %d, known %v; want 0, true", got.code, got.known)
			}
		} else if got.known {
			t.Errorf("Wait = %d, known true; this system gives the exit code to the parent only", got.code)
		}
	case <-time.After(waitLimit):
		t.Fatal("Wait did not return after the process ended")
	}
}

func TestStartGivesTheProcessWhatTheSpecSays(t *testing.T) {
	m := testManager(t)
	t.Setenv("SPORK_PROC_TEST_LEAK", "from the environment of the test")
	spec := helperSpec(t, roleDump, "SPORK_PROC_TEST_GIVEN=yes")
	spec.Args = []string{"first", "second argument"}
	// Start appends to a log that is there already.
	if err := os.WriteFile(spec.LogFile, []byte("line from before the start\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	id := startHelper(t, m, spec)
	if code, known, err := m.Wait(testContext(t), id); err != nil || !known || code != 0 {
		t.Fatalf("Wait = %d, %v, %v; want 0, true, nil", code, known, err)
	}
	lines := logLines(t, spec.LogFile)
	show := strings.Join(lines, "\n")

	if len(lines) == 0 || lines[0] != "line from before the start" {
		t.Errorf("the log does not start with the line it held before:\n%s", show)
	}
	for _, want := range []string{
		"arg first",
		"arg second argument",
		// The null device: a read ends at once and gives nothing.
		"stdin closed after 0 bytes",
		// Standard error goes to the same file as standard output.
		"line on standard error",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("the log has no line %q:\n%s", want, show)
		}
	}

	// The environment is the given one and nothing else.
	var got []string
	for _, line := range lines {
		entry, ok := strings.CutPrefix(line, "env ")
		if !ok {
			continue
		}
		if strings.HasPrefix(entry, "SPORK_PROC_TEST_LEAK=") {
			t.Errorf("the process got a variable from the environment of the test: %s", entry)
		}
		// Windows puts variables of its own into every process, whatever
		// the starter gives: the current folder of each drive, in names
		// that start with "=", and the processor architecture.
		if runtime.GOOS == "windows" &&
			(strings.HasPrefix(entry, "=") || strings.HasPrefix(entry, "PROCESSOR_ARCHITECTURE=")) {
			continue
		}
		got = append(got, entry)
	}
	want := slices.Clone(spec.Env)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("environment of the process = %q, want %q", got, want)
	}

	var dir string
	for _, line := range lines {
		if rest, ok := strings.CutPrefix(line, "dir "); ok {
			dir = rest
		}
	}
	gotDir, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("the process reported the folder %q: %v", dir, err)
	}
	wantDir, err := os.Stat(spec.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(gotDir, wantDir) {
		t.Errorf("working directory = %q, want %q", dir, spec.Dir)
	}
}

// On Windows a job of the caller can refuse to let a new process leave. Such
// a process can end with the job, so Start must say so.
func TestStartWarnsAboutAProcessThatStaysInAJobOfTheCaller(t *testing.T) {
	const warning = "could not leave the job of the caller"
	for _, tied := range []bool{false, true} {
		m, messages := testManagerWithMessages(t)
		start := m.launch
		m.launch = func(spec Spec, files []*os.File) (*os.Process, bool, error) {
			process, _, err := start(spec, files)
			return process, tied, err
		}

		id := startHelper(t, m, helperSpec(t, roleExit, codeEnv+"=0"))
		if _, _, err := m.Wait(testContext(t), id); err != nil {
			t.Fatalf("Wait: %v", err)
		}
		if warned := strings.Contains(messages.String(), warning); warned != tied {
			t.Errorf("the process stays in the job = %v, but the Manager warned = %v:\n%s", tied, warned, messages.String())
		}
	}
}

func TestStartDropsTheOutputWithoutALogFile(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleDump)
	spec.LogFile = ""
	id := startHelper(t, m, spec)
	if code, known, err := m.Wait(testContext(t), id); err != nil || !known || code != 0 {
		t.Errorf("Wait = %d, %v, %v; want 0, true, nil", code, known, err)
	}
}

func TestStartMakesTheLogFolder(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleExit, codeEnv+"=0")
	spec.LogFile = filepath.Join(t.TempDir(), "logs", "deeper", "helper.log")
	id := startHelper(t, m, spec)
	if _, _, err := m.Wait(testContext(t), id); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if _, err := os.Stat(spec.LogFile); err != nil {
		t.Errorf("the log file was not made: %v", err)
	}
}

func TestStartDoesNotTieTheProcessToItsContext(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)
	ctx, cancel := context.WithCancel(context.Background())
	id, err := m.Start(ctx, spec)
	if err != nil {
		cancel()
		t.Fatalf("Start: %v", err)
	}
	endAtCleanup(t, m, id)
	readyPID(t, spec.LogFile, "leaf")

	cancel()
	time.Sleep(300 * time.Millisecond)
	if !m.Alive(id) {
		t.Error("the process ended when the context of Start ended")
	}
}

func TestStartWithAnEndedContextStartsNothing(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := m.Start(ctx, spec); !errors.Is(err, context.Canceled) {
		t.Errorf("Start: error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(spec.LogFile); !os.IsNotExist(err) {
		t.Errorf("Start made the log file although it started nothing: %v", err)
	}
}

func TestStartEndsAProcessWhoseStartWasGivenUp(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)

	entered := make(chan struct{})
	release := make(chan struct{})
	spawned := make(chan Identity, 1)
	// A start that takes long: it comes through only after the caller has
	// given up.
	slowSpawn := func() (*child, error) {
		close(entered)
		<-release
		c, err := m.spawn(context.Background(), spec)
		if err == nil {
			spawned <- c.id
		} else {
			close(spawned)
		}
		return c, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := m.startBounded(ctx, slowSpawn)
		done <- err
	}()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("startBounded: error = %v, want context.Canceled", err)
	}

	close(release)
	id, ok := <-spawned
	if !ok {
		t.Fatal("the helper did not start")
	}
	endAtCleanup(t, m, id)
	waitUntil(t, "the process of the given-up start is ended", func() bool { return !m.Alive(id) })
}

func TestStartRefusesABadSpec(t *testing.T) {
	m := testManager(t)
	tests := []struct {
		name string
		spec Spec
	}{
		{"no program", Spec{}},
		{"a relative program path", Spec{Program: filepath.Join("bin", "engine")}},
		{"a bare program name", Spec{Program: "engine"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if id, err := m.Start(context.Background(), tt.spec); err == nil {
				endAtCleanup(t, m, id)
				t.Errorf("Start accepted the spec and started process %d", id.PID)
			}
		})
	}
}

func TestStartOfAMissingProgramFails(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf)
	spec.Program = filepath.Join(t.TempDir(), "no-such-program.exe")

	id, err := m.Start(context.Background(), spec)
	if err == nil {
		endAtCleanup(t, m, id)
		t.Fatal("Start of a program that does not exist returned no error")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("error = %v, want it to wrap os.ErrNotExist", err)
	}
	if !strings.Contains(err.Error(), "no-such-program") {
		t.Errorf("the error does not name the program: %v", err)
	}
}

func TestWaitGivesTheExitCodeOfAProcessThatEndedBefore(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleExit, codeEnv+"=7")
	id := startHelper(t, m, spec)

	// Nobody waits while the process ends.
	waitUntil(t, "the process has ended", func() bool { return !m.Alive(id) })
	time.Sleep(100 * time.Millisecond)

	for range 2 {
		code, known, err := m.Wait(testContext(t), id)
		if err != nil || !known || code != 7 {
			t.Errorf("Wait = %d, %v, %v; want 7, true, nil", code, known, err)
		}
	}
}

func TestWaitHonoursItsContext(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)
	id := startHelper(t, m, spec)
	readyPID(t, spec.LogFile, "leaf")

	// Once for the Manager that started the process, and once for a
	// Manager that only knows the identity.
	for name, manager := range map[string]*Manager{"own process": m, "process of another Manager": testManager(t)} {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_, known, err := manager.Wait(ctx, id)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || known {
			t.Errorf("%s: Wait = known %v, %v; want false and context.DeadlineExceeded", name, known, err)
		}
	}
	if !m.Alive(id) {
		t.Error("the process ended while Wait only waited")
	}
}

func TestStopRefusesTheCallingProcess(t *testing.T) {
	m := testManager(t)
	created, err := m.sys.created(os.Getpid())
	if err != nil {
		t.Fatalf("read the creation stamp of the test process: %v", err)
	}
	self := Identity{PID: os.Getpid(), Created: created}
	if !m.Alive(self) {
		t.Fatal("Alive reports that the test process does not run")
	}
	if err := m.Stop(testContext(t), self, StopOptions{}); !errors.Is(err, errStopSelf) {
		t.Errorf("Stop of the test process: error = %v, want errStopSelf", err)
	}
}

func TestProcessesHoldsAStartedProcess(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf, modeEnv+"="+modePlain)
	id := startHelper(t, m, spec)
	readyPID(t, spec.LogFile, "leaf")

	infos, err := m.Processes()
	if err != nil {
		t.Fatalf("Processes: %v", err)
	}
	// The helper is this test binary, started again.
	wantName := filepath.Base(testBinary(t))
	if runtime.GOOS == "linux" && len(wantName) > 15 {
		// Linux keeps the first 15 bytes of a program name.
		wantName = wantName[:15]
	}
	var helper, self *Info
	for i, info := range infos {
		switch {
		case info.ID == id:
			helper = &infos[i]
		case info.ID.PID == os.Getpid():
			self = &infos[i]
		}
		// A Windows file name holds no separator, so a name with one would
		// be a path.
		if runtime.GOOS == "windows" && strings.ContainsAny(info.Name, `\/`) {
			t.Errorf("Processes gives the name %q, want a file name without a folder", info.Name)
		}
	}
	if helper == nil {
		t.Fatalf("Processes lists %d processes, and the started process %+v is not one of them", len(infos), id)
	}
	if helper.ParentPID != os.Getpid() {
		t.Errorf("parent of the started process = %d, want the test process %d", helper.ParentPID, os.Getpid())
	}
	if !strings.EqualFold(helper.Name, wantName) {
		t.Errorf("name of the started process = %q, want %q", helper.Name, wantName)
	}

	if self == nil {
		t.Fatalf("Processes lists %d processes, and the test process is not one of them", len(infos))
	}
	if self.ParentPID != os.Getppid() {
		t.Errorf("parent of the test process = %d, want %d", self.ParentPID, os.Getppid())
	}
	if !strings.EqualFold(self.Name, wantName) {
		t.Errorf("name of the test process = %q, want %q", self.Name, wantName)
	}
	if !m.Alive(self.ID) {
		t.Errorf("Processes gives the identity %+v for the test process, which names no running process", self.ID)
	}
}

func TestFollowDeliversProgressLinesOfARunningProcess(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleProgress)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lines := make(chan string, 16)
	done := make(chan error, 1)
	go func() {
		// Most times the log file does not exist yet at the first look. The
		// backlog covers the run in which the helper was faster.
		opts := FollowOptions{Backlog: 100, Poll: 10 * time.Millisecond}
		done <- Follow(ctx, spec.LogFile, opts, func(line string) { lines <- line })
	}()

	id := startHelper(t, m, spec)
	// The helper ends each line with a carriage return and writes no
	// newline at all.
	for _, want := range []string{"step 1 of 3", "step 2 of 3", "step 3 of 3"} {
		select {
		case got := <-lines:
			if got != want {
				t.Fatalf("Follow gave %q, want %q", got, want)
			}
		case <-time.After(waitLimit):
			t.Fatalf("Follow did not give the line %q", want)
		}
	}
	if !m.Alive(id) {
		t.Error("the helper has ended, so the lines did not come from a running process")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Follow returned %v after its context ended, want nil", err)
		}
	case <-time.After(waitLimit):
		t.Fatal("Follow did not return after its context ended")
	}
}

func TestIdentityKeepsItsValueInJSON(t *testing.T) {
	// A Windows creation stamp. It is larger than 2^53.
	id := Identity{PID: 21988, Created: 134105267331234567}
	saved, err := json.Marshal(id)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if want := `{"pid":21988,"created":"134105267331234567"}`; string(saved) != want {
		t.Errorf("JSON = %s, want %s", saved, want)
	}
	var back Identity
	if err := json.Unmarshal(saved, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if back != id {
		t.Errorf("after JSON: %+v, want %+v", back, id)
	}

	// A reader that holds JSON numbers as floating point must not change
	// the stamp when it writes the value again.
	var generic map[string]any
	if err := json.Unmarshal(saved, &generic); err != nil {
		t.Fatalf("Unmarshal into a map: %v", err)
	}
	again, err := json.Marshal(generic)
	if err != nil {
		t.Fatalf("Marshal of the map: %v", err)
	}
	back = Identity{}
	if err := json.Unmarshal(again, &back); err != nil {
		t.Fatalf("Unmarshal after the map: %v", err)
	}
	if back != id {
		t.Errorf("after a reader with floating point numbers: %+v, want %+v", back, id)
	}
}

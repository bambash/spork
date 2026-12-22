package fleet

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/proc"
)

// The tests in this file start real processes: the test program itself, as
// the fake engine (see TestMain). No test starts any other program.

// realLifetime is the maximum lifetime of every engine process that a test
// starts. A test program that is killed cannot end its engines, so they end
// by themselves.
const realLifetime = 2 * time.Minute

// realWait is the real time after which a test with a process stops
// waiting.
const realWait = 60 * time.Second

// portTries is how often a test starts an engine again when another program
// took its port in the moment between the choice of the system and the
// start of the engine.
const portTries = 3

// listenOnLoopback holds a port that the system chose on 127.0.0.1, and
// returns the listener and its port. The test closes the listener.
func listenOnLoopback(t *testing.T) (net.Listener, int) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on a port that the system chooses: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener, listener.Addr().(*net.TCPAddr).Port
}

// freePort returns a port that the system chose and that is free now.
func freePort(t *testing.T) int {
	t.Helper()
	listener, port := listenOnLoopback(t)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// realProcs is the process manager of the system, and it records every
// start. Every process that it started ends when the test ends, also when
// the test fails.
type realProcs struct {
	*proc.Manager

	mu    sync.Mutex
	specs []proc.Spec
	ids   []proc.Identity
	// orphan makes each start ask the fake engine for the failure "orphan"
	// in the place of "crash". The engine offers no such setting, so the
	// fleet cannot ask for it.
	orphan bool
	// crashFile, when set, makes each start with the failure "crash" wait
	// for this file (see crashOnSignal).
	crashFile string
	// execVia, when set, makes each start run the engine through the program
	// execVia, which replaces itself with the engine (see replaceProgram).
	execVia string
	// earlyWorker makes each start ask the engine for a worker before it is
	// ready (fake.EarlyWorkerArg).
	earlyWorker bool
	// noGroup makes each start ask for no group.
	noGroup bool
}

func newRealProcs(t *testing.T, logs *logBuffer) *realProcs {
	t.Helper()
	p := &realProcs{Manager: proc.New(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), realWait)
		defer cancel()
		p.mu.Lock()
		ids := slices.Clone(p.ids)
		p.mu.Unlock()
		for _, id := range ids {
			// No grace time: the test is over, and the engine has nothing to
			// lose. The identity is a root that Start made.
			if err := p.Stop(ctx, id, proc.StopOptions{FromStart: true}); err != nil {
				t.Errorf("end the engine process %d after the test: %v", id.PID, err)
			}
		}
	})
	return p
}

func (p *realProcs) Start(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
	p.mu.Lock()
	for i := range len(spec.Args) - 1 {
		if spec.Args[i] != "--fail" || spec.Args[i+1] != "crash" {
			continue
		}
		spec.Args = slices.Clone(spec.Args)
		if p.orphan {
			spec.Args[i+1] = "orphan"
		}
		if p.crashFile != "" {
			// The first argument is the command of the fake engine.
			spec.Args = slices.Insert(spec.Args, 1, fake.CrashFileArg, p.crashFile)
		}
		break
	}
	if p.earlyWorker {
		// The worker argument comes before the crash file, which the loop
		// above inserted at the same place.
		spec.Args = slices.Clone(spec.Args)
		spec.Args = slices.Insert(spec.Args, 1, fake.EarlyWorkerArg)
	}
	if p.noGroup {
		spec.Group = false
	}
	if p.execVia != "" {
		spec.Args = append([]string{replaceCommand, p.execVia}, spec.Args...)
	}
	p.mu.Unlock()
	id, err := p.Manager.Start(ctx, spec)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.specs = append(p.specs, spec)
	if err == nil {
		p.ids = append(p.ids, id)
	}
	return id, err
}

// args returns the arguments of every start.
func (p *realProcs) args() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, spec := range p.specs {
		out = append(out, spec.Program)
		out = append(out, spec.Args...)
	}
	return out
}

// lastID returns the identity of the process that was started last.
func (p *realProcs) lastID(t *testing.T) proc.Identity {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.ids) == 0 {
		t.Fatal("no process was started")
	}
	return p.ids[len(p.ids)-1]
}

// setOrphan makes each later start ask the fake engine for the failure
// "orphan" (see orphan).
func (p *realProcs) setOrphan(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.orphan = on
}

// setStartMode sets the options that the later starts get (see earlyWorker
// and noGroup).
func (p *realProcs) setStartMode(earlyWorker, noGroup bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.earlyWorker, p.noGroup = earlyWorker, noGroup
}

// crashOnSignal makes each later engine with the failure "crash" run until
// the test calls crash. The test then sees the engine ready before it ends,
// however slow the machine is.
func (p *realProcs) crashOnSignal(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "crash")
	p.mu.Lock()
	defer p.mu.Unlock()
	p.crashFile = path
}

// crash gives the signal of crashOnSignal.
func (p *realProcs) crash(t *testing.T) {
	t.Helper()
	p.mu.Lock()
	path := p.crashFile
	p.mu.Unlock()
	if path == "" {
		t.Fatal("crash needs crashOnSignal before the start")
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("signal the crash: %v", err)
	}
}

// lastLog returns the log file of the process that was started last.
func (p *realProcs) lastLog(t *testing.T) string {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.specs) == 0 {
		t.Fatal("no process was started")
	}
	return p.specs[len(p.specs)-1].LogFile
}

// workerPattern finds the process ID of the worker that the fake engine
// starts, in its log.
var workerPattern = regexp.MustCompile(`msg=worker pid=(\d+)`)

// workerOf returns the process ID of the worker that the engine wrote into
// its log file.
func workerOf(t *testing.T, logFile string) int {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read the engine log: %v", err)
	}
	found := workerPattern.FindSubmatch(data)
	if found == nil {
		t.Fatalf("the engine log names no worker:\n%s", data)
	}
	pid, err := strconv.Atoi(string(found[1]))
	if err != nil {
		t.Fatalf("read the worker process ID: %v", err)
	}
	return pid
}

// wantNoWorker waits until no process with the ID runs as the test program.
// The worker of the fake engine is that program.
func (h *realHarness) wantNoWorker(pid int) {
	h.t.Helper()
	self, err := os.Executable()
	if err != nil {
		h.t.Fatalf("find the test program: %v", err)
	}
	name := filepath.Base(self)
	limit := time.Now().Add(realWait)
	for {
		infos, err := h.procs.Processes()
		if err != nil {
			h.t.Fatalf("list the processes: %v", err)
		}
		if !slices.ContainsFunc(infos, func(info proc.Info) bool {
			return info.ID.PID == pid && sameProgram(name, info.Name)
		}) {
			return
		}
		if time.Now().After(limit) {
			h.t.Fatalf("the worker %d still runs\nthe log:\n%s", pid, h.logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// realHarness is a fleet with real engine processes and the real time.
type realHarness struct {
	t      *testing.T
	layout config.Layout
	procs  *realProcs
	events *recorder
	logs   *logBuffer
	m      *Manager
	// replies holds the JSON of everything that the fleet gave out, as the
	// admin API sends it to a client.
	replies []string
}

func newRealHarness(t *testing.T, layout config.Layout, stopOnClose bool) *realHarness {
	t.Helper()
	return newRealHarnessOnPort(t, layout, stopOnClose, freePort(t))
}

// newRealHarnessOnPort is newRealHarness with the engine port range set to
// port. A fleet that takes over an engine needs the range of the fleet that
// started it, because a record outside the range is not taken over.
func newRealHarnessOnPort(t *testing.T, layout config.Layout, stopOnClose bool, port int) *realHarness {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test program: %v", err)
	}
	return newRealHarnessRunning(t, layout, stopOnClose, port, program)
}

// newRealHarnessRunning is newRealHarnessOnPort with the engine program set to
// program: the test program or a link to it. Spork itself stays the test
// program, so the stop helper is the same in every fleet.
func newRealHarnessRunning(t *testing.T, layout config.Layout, stopOnClose bool, port int, program string) *realHarness {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test program: %v", err)
	}
	logs := &logBuffer{}
	h := &realHarness{t: t, layout: layout, procs: newRealProcs(t, logs), events: &recorder{}, logs: logs}
	adapter := fake.New(fake.AdapterOptions{Executable: program, MaxLifetime: realLifetime})
	m, err := New(Deps{
		Engines:     mustRegistry(t, adapter),
		Models:      demoModels(t),
		Installs:    builtIn(t, adapter),
		Procs:       h.procs,
		Events:      h.events,
		Layout:      layout,
		Ports:       config.Engines{PortMin: port, PortMax: port},
		Self:        self,
		Logger:      slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		StopOnClose: stopOnClose,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h.m = m
	t.Cleanup(h.close)
	return h
}

func (h *realHarness) close() {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), realWait)
	defer cancel()
	if err := h.m.Close(ctx); err != nil {
		h.t.Errorf("Close: %v", err)
	}
}

// reply keeps the JSON of a value that the fleet gave out.
func (h *realHarness) reply(v any) {
	h.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		h.t.Fatalf("write the reply as JSON: %v", err)
	}
	h.replies = append(h.replies, string(data))
}

// start starts the demo model and waits until the instance has the state
// want or has ended. It starts again when another program took the port.
func (h *realHarness) start(options map[string]any, want apitypes.InstanceState) apitypes.Instance {
	h.t.Helper()
	for try := 1; ; try++ {
		started, err := h.m.Start(h.t.Context(), StartRequest{Model: demoModel, Options: options})
		if err != nil {
			h.t.Fatalf("Start: %v", err)
		}
		h.reply(started)
		got := h.waitFor(started.ID, func(in apitypes.Instance) bool { return in.State == want || !isActive(in.State) })
		if got.Failure != nil && got.Failure.Class == string(engine.ExitPortInUse) && try < portTries {
			h.t.Logf("another program took the port %d; the test starts the engine again", got.Port)
			port := freePort(h.t)
			h.m.ports = config.Engines{PortMin: port, PortMax: port}
			continue
		}
		if got.State != want {
			h.t.Fatalf("the instance is %s, want %s; failure %+v\nthe log:\n%s", got.State, want, got.Failure, h.logs.String())
		}
		return got
	}
}

// waitFor waits in real time until the instance is as ok wants it, and
// returns it.
func (h *realHarness) waitFor(id string, ok func(apitypes.Instance) bool) apitypes.Instance {
	h.t.Helper()
	limit := time.Now().Add(realWait)
	for {
		got, found := h.m.Get(id)
		if !found {
			h.t.Fatalf("the fleet knows no instance %s", id)
		}
		if ok(got) {
			return got
		}
		if time.Now().After(limit) {
			h.t.Fatalf("timed out; the instance is %+v\nthe log:\n%s", got, h.logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ended waits until the watcher of the instance has returned, so every
// event of the instance is out, and returns the instance.
func (h *realHarness) ended(id string) apitypes.Instance {
	h.t.Helper()
	h.m.mu.Lock()
	in := h.m.findLocked(id)
	h.m.mu.Unlock()
	if in == nil {
		h.t.Fatalf("the fleet knows no instance %s", id)
	}
	select {
	case <-in.done:
	case <-time.After(realWait):
		h.t.Fatalf("timed out while waiting for the end of the instance\nthe log:\n%s", h.logs.String())
	}
	got, _ := h.m.Get(id)
	return got
}

// wantGone checks that the engine process has ended.
func (h *realHarness) wantGone(id proc.Identity) {
	h.t.Helper()
	limit := time.Now().Add(realWait)
	for h.procs.Alive(id) {
		if time.Now().After(limit) {
			h.t.Fatalf("the engine process %d still runs", id.PID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// readKey returns the engine key of an instance that runs.
func readKey(t *testing.T, layout config.Layout, id string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(layout.InstancesDir(), id, engine.KeyFileName))
	if err != nil {
		t.Fatalf("read the key file: %v", err)
	}
	key := strings.TrimSpace(string(data))
	if len(key) < 40 {
		t.Fatalf("the key file holds %d characters, want a key", len(key))
	}
	return key
}

// wantStatesInOrder checks the states that the events of the instance went
// through. The engine can be ready before the watcher sees its load, so
// the state loading may be missing.
func wantStatesInOrder(t *testing.T, got []apitypes.InstanceState, want ...apitypes.InstanceState) {
	t.Helper()
	withoutLoading := slices.DeleteFunc(slices.Clone(want), func(s apitypes.InstanceState) bool {
		return s == apitypes.InstanceLoading
	})
	if !slices.Equal(got, want) && !slices.Equal(got, withoutLoading) {
		t.Errorf("the events went through the states %v, want %v", got, want)
	}
}

// A real engine goes from starting to ready, and a stop ends its process.
// Each change arrives as an event, in order. The key of the engine is in
// no argument, no state file, no event, no reply and no log line.
func TestARealEngineStartsAndStops(t *testing.T) {
	h := newRealHarness(t, newLayout(t), false)
	ready := h.start(map[string]any{"load-time": 1.0}, apitypes.InstanceReady)
	id := h.procs.lastID(t)
	key := readKey(t, h.layout, ready.ID)

	if ready.ReadyAt == nil || ready.LoadSeconds == nil || ready.PID != id.PID {
		t.Errorf("the ready instance = %+v, want its time of ready, its load time and the process ID %d", ready, id.PID)
	}
	serving := h.m.Serving()
	wantURL := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(ready.Port))
	if len(serving) != 1 || serving[0].Endpoint.BaseURL != wantURL || serving[0].Endpoint.Key.Reveal() != key {
		t.Errorf("Serving = %d entries, want the one instance at %s with its key", len(serving), wantURL)
	}
	h.reply(h.m.List())
	lines, err := h.m.LogTail(ready.ID, 200)
	if err != nil {
		t.Fatalf("LogTail: %v", err)
	}
	h.reply(lines)

	stopping, err := h.m.RequestStop(ready.ID)
	if err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	h.reply(stopping)
	if err := h.m.Stop(t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.wantGone(id)
	stopped := h.ended(ready.ID)
	h.reply(stopped)
	if stopped.State != apitypes.InstanceStopped || stopped.Failure != nil {
		t.Errorf("the instance after the stop = %s with the failure %+v, want stopped with none", stopped.State, stopped.Failure)
	}
	wantStatesInOrder(t, h.events.states(ready.ID),
		apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady,
		apitypes.InstanceStopping, apitypes.InstanceStopped)
	if _, err := os.Stat(filepath.Join(h.layout.InstancesDir(), ready.ID)); !os.IsNotExist(err) {
		t.Errorf("the instance folder with the key file is still there: %v", err)
	}

	h.close()
	state, err := os.ReadFile(filepath.Join(h.layout.StateDir(), stateFileName))
	if err != nil {
		t.Fatalf("read the state file: %v", err)
	}
	places := map[string]string{
		"the arguments of the process": strings.Join(h.procs.args(), "\n"),
		"the state file":               string(state),
		"the events":                   h.events.text(t),
		"the replies":                  strings.Join(h.replies, "\n"),
		"the log of the daemon":        h.logs.String(),
	}
	for place, text := range places {
		if text == "" {
			t.Errorf("%s is empty, so the search for the key proves nothing", place)
		}
		if strings.Contains(text, key) {
			t.Errorf("%s holds the engine key", place)
		}
	}
}

// A load that fails ends as failed, with a reason and the end of the log.
func TestARealEngineWhoseLoadFails(t *testing.T) {
	h := newRealHarness(t, newLayout(t), false)
	failed := h.start(map[string]any{"load-time": 0.5, "fail": "load"}, apitypes.InstanceFailed)
	h.wantGone(h.procs.lastID(t))
	failed = h.ended(failed.ID)
	// The engine reports the failure and ends at once. The watcher can see
	// either first.
	if failed.Failure == nil {
		t.Fatalf("the failed instance has no failure")
	}
	if code := failed.Failure.Code; code != apitypes.FailureLoadFailed && code != apitypes.FailureEngineExited {
		t.Errorf("failure code = %q, want %q or %q", code, apitypes.FailureLoadFailed, apitypes.FailureEngineExited)
	}
	if failed.Failure.Class == "" || failed.Failure.Message == "" || len(failed.Failure.LogTail) == 0 {
		t.Errorf("failure = %+v, want a class, a message and the end of the log", failed.Failure)
	}
}

// An engine that crashes after ready ends as failed with the class crash.
func TestARealEngineThatCrashesAfterReady(t *testing.T) {
	h := newRealHarness(t, newLayout(t), false)
	h.procs.crashOnSignal(t)
	ready := h.start(map[string]any{"load-time": 0.3, "fail": "crash", "crash-after": 0}, apitypes.InstanceReady)
	h.procs.crash(t)
	h.wantGone(h.procs.lastID(t))
	failed := h.ended(ready.ID)
	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("the instance is %s, want failed", failed.State)
	}
	wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitCrash)
	if len(failed.Failure.LogTail) == 0 {
		t.Error("the failure holds no line of the log")
	}
	wantStatesInOrder(t, h.events.states(ready.ID),
		apitypes.InstanceStarting, apitypes.InstanceLoading, apitypes.InstanceReady, apitypes.InstanceFailed)
}

// An engine whose first process ends while its worker runs has the worker
// ended by the stop of its group (D81).
func TestARealEngineThatLeavesAWorkerHasTheWorkerEnded(t *testing.T) {
	h := newRealHarness(t, newLayout(t), false)
	h.procs.setOrphan(true)
	h.procs.crashOnSignal(t)
	ready := h.start(map[string]any{"load-time": 0.3, "fail": "crash", "crash-after": 0}, apitypes.InstanceReady)
	if h.procs.lastID(t).Group == "" {
		t.Fatalf("the engine has no group; the log:\n%s", h.logs.String())
	}
	h.procs.crash(t)
	failed := h.ended(ready.ID)
	if failed.State != apitypes.InstanceFailed {
		t.Fatalf("the instance is %s, want failed", failed.State)
	}
	failure := wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitCrash)
	if strings.Contains(failure.Message, "could not confirm") {
		t.Errorf("message = %q, want no note of an unconfirmed stop", failure.Message)
	}
	h.wantNoWorker(workerOf(t, h.procs.lastLog(t)))
	if !strings.Contains(h.logs.String(), "the fleet ends the processes that it left") {
		t.Errorf("the log lacks the line of the stop; the log:\n%s", h.logs.String())
	}
	h.procs.setOrphan(false)
	h.start(map[string]any{"load-time": 0.3}, apitypes.InstanceReady)
}

// A new daemon ends the worker of an engine that ended while no daemon ran.
// Only Windows proves a group that a new process manager did not start.
func TestANewFleetEndsTheWorkerOfAnEngineThatEnded(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("a Linux group is proven only by the process manager that started its first process (D81)")
	}
	layout := newLayout(t)
	first := newRealHarness(t, layout, false)
	first.procs.setOrphan(true)
	ready := first.start(map[string]any{"load-time": 0.3, "fail": "crash", "crash-after": 3}, apitypes.InstanceReady)
	logFile := first.procs.lastLog(t)
	first.close()

	// The crash can come before or after the take-over, and either way the
	// second fleet ends the worker.
	second := newRealHarnessOnPort(t, layout, false, first.m.ports.PortMin)
	got := second.waitFor(ready.ID, func(in apitypes.Instance) bool { return !isActive(in.State) })
	if got.Failure == nil || (got.Failure.Code != apitypes.FailureEngineExited && got.Failure.Code != apitypes.FailureEndedWhileAway) {
		t.Fatalf("failure = %+v, want the code %s or %s; the log:\n%s",
			got.Failure, apitypes.FailureEngineExited, apitypes.FailureEndedWhileAway, second.logs.String())
	}
	second.wantNoWorker(workerOf(t, logFile))
}

// recordedWorker waits until the state file names, under the instance id, the
// worker that the engine log names, and returns the identity of the worker.
func recordedWorker(t *testing.T, layout config.Layout, id, logFile string) proc.Identity {
	t.Helper()
	pid := workerOf(t, logFile)
	limit := time.Now().Add(realWait)
	for {
		data, err := os.ReadFile(filepath.Join(layout.StateDir(), stateFileName))
		var state stateFile
		if err == nil && json.Unmarshal(data, &state) == nil {
			for _, in := range state.Instances {
				if in.Instance.ID != id {
					continue
				}
				for _, worker := range in.Tree {
					if worker.PID == pid {
						return worker
					}
				}
			}
		}
		if time.Now().After(limit) {
			t.Fatalf("the state file names no worker %d of the instance %s; the state file: %s", pid, id, data)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A new daemon ends the worker of an engine whose first process ended while
// no daemon ran. The worker starts before the engine is ready, so only the
// state file of the first daemon names it.
func TestANewFleetEndsARecordedWorkerOfAnEngineThatEnded(t *testing.T) {
	cases := []struct {
		name    string
		grouped bool
	}{
		{name: "in a group", grouped: true},
		{name: "without a group"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layout := newLayout(t)
			first := newRealHarness(t, layout, false)
			first.procs.setStartMode(true, !tc.grouped)
			first.procs.crashOnSignal(t)
			ready := first.start(map[string]any{"load-time": 0.3, "fail": "crash", "crash-after": 0}, apitypes.InstanceReady)
			engineID := first.procs.lastID(t)
			worker := recordedWorker(t, layout, ready.ID, first.procs.lastLog(t))
			first.close()
			first.procs.crash(t)
			first.wantGone(engineID)
			if !first.procs.Alive(worker) {
				t.Fatalf("the worker %d ended with its engine, before the new daemon started", worker.PID)
			}

			second := newRealHarnessOnPort(t, layout, false, ready.Port)
			got := second.waitFor(ready.ID, func(in apitypes.Instance) bool { return !isActive(in.State) })
			if got.Failure == nil || got.Failure.Code != apitypes.FailureEndedWhileAway {
				t.Fatalf("failure = %+v, want the code %s; the log:\n%s", got.Failure, apitypes.FailureEndedWhileAway, second.logs.String())
			}
			second.wantNoWorker(worker.PID)
			if tc.grouped && runtime.GOOS == "windows" {
				// The first manager still holds the job of the group, so the
				// group stop ends the worker, and no recorded stop runs.
				return
			}
			if !strings.Contains(second.logs.String(), "ended a recorded process") {
				t.Errorf("the log lacks the line of the recorded worker; the log:\n%s", second.logs.String())
			}
		})
	}
}

// rewriteFirstRecord changes the first record of the state file with change,
// as a record that an earlier daemon saved with another state would read.
func rewriteFirstRecord(t *testing.T, layout config.Layout, change func(in *savedInstance)) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(layout.StateDir(), stateFileName))
	if err != nil {
		t.Fatalf("read the state file: %v", err)
	}
	var state stateFile
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("decode the state file: %v", err)
	}
	change(&state.Instances[0])
	writeState(t, layout, state.Instances...)
}

// A new daemon leaves a real engine process alone when the record holds no
// boot ID: nothing proves that the process is the engine. The test ends its
// own child by the identity it recorded, also when an assertion fails.
// Windows needs no boot ID, so the test is for Linux only.
func TestANewFleetLeavesARealProcessWithoutABootIDAlone(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux needs a boot ID for a proof")
	}
	layout := newLayout(t)
	first := newRealHarness(t, layout, false)
	ready := first.start(map[string]any{"load-time": 0.3}, apitypes.InstanceReady)
	id := first.procs.lastID(t)
	t.Cleanup(func() {
		// The identity is the one of the child that this test started.
		_ = first.procs.Stop(context.Background(), id, proc.StopOptions{FromStart: true})
	})
	first.close()
	rewriteFirstRecord(t, layout, func(in *savedInstance) {
		in.Instance.State = apitypes.InstanceLoading
		in.Boot = ""
	})

	second := newRealHarnessOnPort(t, layout, false, ready.Port)
	got, _ := second.m.Get(ready.ID)
	if got.Failure == nil || got.Failure.Code != apitypes.FailureLeftRunning {
		t.Fatalf("failure = %+v, want the code %s; the log:\n%s", got.Failure, apitypes.FailureLeftRunning, second.logs.String())
	}
	if !second.procs.Alive(id) {
		t.Fatal("the fleet ended a process that it could not prove")
	}
	if err := first.procs.Stop(t.Context(), id, proc.StopOptions{FromStart: true}); err != nil {
		t.Fatalf("Stop of the test's own child: %v", err)
	}
	second.waitFor(ready.ID, func(in apitypes.Instance) bool {
		return in.Failure != nil && in.Failure.Code == apitypes.FailureEndedWhileAway
	})
}

// A new daemon stops a real engine process that the record proves. It is the
// one case that runs on every system: Windows proves a record by its start
// time, and Linux by the boot ID that the record saved.
func TestANewFleetStopsARealProvenProcess(t *testing.T) {
	layout := newLayout(t)
	first := newRealHarness(t, layout, false)
	ready := first.start(map[string]any{"load-time": 0.3}, apitypes.InstanceReady)
	id := first.procs.lastID(t)
	t.Cleanup(func() {
		// The identity is the one of the child that this test started.
		_ = first.procs.Stop(context.Background(), id, proc.StopOptions{FromStart: true})
	})
	first.close()
	rewriteFirstRecord(t, layout, func(in *savedInstance) {
		in.Instance.State = apitypes.InstanceLoading
	})

	second := newRealHarnessOnPort(t, layout, false, ready.Port)
	got := second.waitFor(ready.ID, func(in apitypes.Instance) bool { return in.Failure != nil })
	if got.Failure.Code != apitypes.FailureDaemonRestarted {
		t.Fatalf("failure = %+v, want the code %s; the log:\n%s", got.Failure, apitypes.FailureDaemonRestarted, second.logs.String())
	}
	second.wantGone(id)
}

// Close leaves a ready engine running, and a second fleet on the same home,
// as a daemon that starts again, takes it over. A stop in the second fleet
// ends the engine.
func TestANewFleetTakesOverTheRealEngineOfTheFleetBefore(t *testing.T) {
	layout := newLayout(t)
	first := newRealHarness(t, layout, false)
	ready := first.start(map[string]any{"load-time": 0.3}, apitypes.InstanceReady)
	id := first.procs.lastID(t)
	key := readKey(t, layout, ready.ID)

	first.close()
	if !first.procs.Alive(id) {
		t.Fatal("Close ended a ready engine, and StopOnClose is not set")
	}

	// The second fleet keeps the port range of the first one: the record of
	// the engine has a port in that range.
	second := newRealHarnessOnPort(t, layout, false, first.m.ports.PortMin)
	got, ok := second.m.Get(ready.ID)
	if !ok || got.State != apitypes.InstanceReady || got.PID != id.PID || got.Failure != nil {
		t.Fatalf("the instance in the new fleet = %+v, want it ready with the process %d\nthe log:\n%s", got, id.PID, second.logs.String())
	}
	serving := second.m.Serving()
	if len(serving) != 1 || serving[0].InstanceID != ready.ID || serving[0].Endpoint.Key.Reveal() != key {
		t.Fatalf("Serving = %d entries, want the instance of the fleet before with its key", len(serving))
	}
	if err := second.m.Stop(t.Context(), ready.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	second.wantGone(id)
	if got := second.ended(ready.ID); got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance after the stop = %s with the failure %+v, want stopped with none", got.State, got.Failure)
	}
	if _, err := os.Stat(filepath.Join(layout.InstancesDir(), ready.ID)); !os.IsNotExist(err) {
		t.Errorf("the instance folder with the key files is still there: %v", err)
	}
	if strings.Contains(first.logs.String()+second.logs.String(), key) {
		t.Error("the log of a fleet holds the engine key")
	}
}

// A launcher can replace itself with another program, as basalt does on Linux.
// The process keeps its ID and its start time, and the program name changes.
// The first case starts the engine through a link. The second starts it
// through a launcher that replaces itself with a program of another name, so
// the process runs under that name. A new fleet takes over both.
func TestANewFleetTakesOverAnEngineStartedThroughALink(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the name of a process that replaces itself with exec is a Linux case")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test program: %v", err)
	}
	dir := t.TempDir()
	engineLink := filepath.Join(dir, "engine-link")
	otherLink := filepath.Join(dir, "other-name")
	for _, link := range []string{engineLink, otherLink} {
		if err := os.Symlink(self, link); err != nil {
			t.Fatalf("link the test program: %v", err)
		}
	}
	cases := map[string]string{
		"a link to the program":                     "",
		"a link to a launcher that replaces itself": otherLink,
	}
	for name, execVia := range cases {
		t.Run(name, func(t *testing.T) {
			layout := newLayout(t)
			first := newRealHarnessRunning(t, layout, false, freePort(t), engineLink)
			first.procs.execVia = execVia
			ready := first.start(map[string]any{"load-time": 0.3}, apitypes.InstanceReady)
			id := first.procs.lastID(t)
			key := readKey(t, layout, ready.ID)
			if execVia != "" {
				infos, err := first.procs.Processes()
				if err != nil {
					t.Fatalf("list the processes: %v", err)
				}
				var got string
				for _, info := range infos {
					if info.ID.Same(id) {
						got = info.Name
					}
				}
				if got != "other-name" {
					t.Fatalf("the name of the engine process = %q, want %q: the launcher did not replace its program", got, "other-name")
				}
			}

			first.close()
			if !first.procs.Alive(id) {
				t.Fatal("Close ended a ready engine, and StopOnClose is not set")
			}

			second := newRealHarnessRunning(t, layout, false, first.m.ports.PortMin, engineLink)
			got, ok := second.m.Get(ready.ID)
			if !ok || got.State != apitypes.InstanceReady || got.PID != id.PID || got.Failure != nil {
				t.Fatalf("the instance in the new fleet = %+v, want it ready with the process %d\nthe log:\n%s", got, id.PID, second.logs.String())
			}
			serving := second.m.Serving()
			if len(serving) != 1 || serving[0].InstanceID != ready.ID || serving[0].Endpoint.Key.Reveal() != key {
				t.Fatalf("Serving = %d entries, want the instance of the fleet before with its key", len(serving))
			}
			if err := second.m.Stop(t.Context(), ready.ID); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			second.wantGone(id)
			if got := second.ended(ready.ID); got.State != apitypes.InstanceStopped || got.Failure != nil {
				t.Errorf("the instance after the stop = %s with the failure %+v, want stopped with none", got.State, got.Failure)
			}
		})
	}
}

// With StopOnClose, Close stops the engine and marks the instance.
func TestCloseWithStopOnCloseEndsTheRealEngine(t *testing.T) {
	h := newRealHarness(t, newLayout(t), true)
	ready := h.start(map[string]any{"load-time": 0.3}, apitypes.InstanceReady)
	id := h.procs.lastID(t)

	h.close()
	h.wantGone(id)
	got, _ := h.m.Get(ready.ID)
	if got.State != apitypes.InstanceStopped || got.Failure != nil {
		t.Errorf("the instance after Close = %s with the failure %+v, want stopped with none", got.State, got.Failure)
	}
	var state stateFile
	data, err := os.ReadFile(filepath.Join(h.layout.StateDir(), stateFileName))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Instances) != 1 || state.Instances[0].Instance.State != apitypes.InstanceStopped {
		t.Errorf("the state file = %+v, want the one instance as stopped", state.Instances)
	}
}

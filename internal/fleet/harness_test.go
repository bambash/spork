package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/proc"
)

// testWait is the real time after which a test stops waiting. It is far
// longer than any step of a test takes.
const testWait = 30 * time.Second

// The ports of the unit tests. No program listens on them: a question of
// the adapter goes to the pretend engine of the fake process table.
const (
	testPortMin = 40100
	testPortMax = 40102
)

// demoModel is the model that the tests start.
const demoModel = "demo-mirepoix-9b"

// The lines that the fake engine writes into its log, as the real process
// writes them.
const (
	loadFailureLine = `level=ERROR msg="out of memory: the pretend model does not fit"`
	crashLine       = `level=ERROR msg="fatal error: the pretend engine crashed, as it was told to"`
	refusedLine     = `level=ERROR msg="refused setting" reason="the fake engine refuses its settings, as it was told to"`
	stoppedLine     = `level=INFO msg=stopped`
)

func testStart() time.Time { return time.Date(2031, time.March, 4, 5, 6, 7, 0, time.UTC) }

// stepClock is a clock that stands still until the test moves it. A
// goroutine that sleeps waits until the test moves the clock to the end of
// its sleep. So the test decides what happens when, and nothing depends on
// the speed of the machine.
type stepClock struct {
	mu       sync.Mutex
	now      time.Time
	sleepers []*sleeper
	// changes counts the sleeps that began and the sleeps that ended.
	changes int
	// slept holds the length of every sleep, in the order they began.
	slept []time.Duration
}

type sleeper struct {
	until time.Time
	woken chan struct{}
}

func newStepClock() *stepClock { return &stepClock{now: testStart()} }

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *stepClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	c.mu.Lock()
	s := &sleeper{until: c.now.Add(d), woken: make(chan struct{})}
	c.sleepers = append(c.sleepers, s)
	c.slept = append(c.slept, d)
	c.changes++
	c.mu.Unlock()

	select {
	case <-s.woken:
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		// The clock can have ended the sleep in the same moment.
		if i := slices.Index(c.sleepers, s); i >= 0 {
			c.sleepers = slices.Delete(c.sleepers, i, i+1)
			c.changes++
		}
		c.mu.Unlock()
		return ctx.Err()
	}
}

// state returns the count of changes and the number of goroutines that
// sleep now.
func (c *stepClock) state() (changes, asleep int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.changes, len(c.sleepers)
}

// nextWake returns the earliest end of a sleep.
func (c *stepClock) nextWake() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sleepers) == 0 {
		return time.Time{}, false
	}
	at := c.sleepers[0].until
	for _, s := range c.sleepers[1:] {
		if s.until.Before(at) {
			at = s.until
		}
	}
	return at, true
}

// moveTo moves the clock forward to at. With wake it ends every sleep that
// is over then.
func (c *stepClock) moveTo(at time.Time, wake bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if at.After(c.now) {
		c.now = at
	}
	if !wake {
		return
	}
	c.sleepers = slices.DeleteFunc(c.sleepers, func(s *sleeper) bool {
		if s.until.After(c.now) {
			return false
		}
		close(s.woken)
		c.changes++
		return true
	})
}

// sleeps returns the length of every sleep so far.
func (c *stepClock) sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.slept)
}

// logBuffer holds the log of the fleet under test.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// recorder is the publisher of the tests. It keeps every event.
type recorder struct {
	mu     sync.Mutex
	events []apitypes.Instance
	// other holds what was published and is no event of the fleet.
	other []string
	// onEvent runs for every event of the fleet, in the goroutine that
	// publishes.
	onEvent func(apitypes.Instance)
}

func (r *recorder) Publish(topic string, data any) {
	r.mu.Lock()
	snap, ok := data.(apitypes.Instance)
	if topic != apitypes.TopicFleetInstance || !ok {
		r.other = append(r.other, fmt.Sprintf("%s: %T", topic, data))
		r.mu.Unlock()
		return
	}
	r.events = append(r.events, snap)
	onEvent := r.onEvent
	r.mu.Unlock()
	if onEvent != nil {
		onEvent(snap)
	}
}

// all returns the events of one instance, oldest first.
func (r *recorder) all(id string) []apitypes.Instance {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []apitypes.Instance
	for _, e := range r.events {
		if e.ID == id {
			out = append(out, e)
		}
	}
	return out
}

// count returns the number of events of all instances.
func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events) + len(r.other)
}

// states returns the states that the events of one instance went through:
// the state of each event, with a state that repeats named once.
func (r *recorder) states(id string) []apitypes.InstanceState {
	var out []apitypes.InstanceState
	for _, e := range r.all(id) {
		if len(out) == 0 || out[len(out)-1] != e.State {
			out = append(out, e.State)
		}
	}
	return out
}

// text returns everything that was published, as the event stream writes
// it.
func (r *recorder) text(t *testing.T) string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := json.Marshal(r.events)
	if err != nil {
		t.Fatalf("write the events as JSON: %v", err)
	}
	return string(data) + "\n" + strings.Join(r.other, "\n")
}

// fakeProcs is the process table of the unit tests. A process that it
// "starts" is a fake engine in this test process, behind an HTTP server on a
// port that the system chose. fakeProcs is also the HTTP client of the
// adapter: it sends a question for the port of an instance to the pretend
// engine that was started for that port.
type fakeProcs struct {
	t      *testing.T
	clock  *stepClock
	client *http.Client

	mu     sync.Mutex
	serial int
	procs  map[proc.Identity]*fakeProc
	byPort map[int]*fakeProc
	// started holds the spec of every start, and stopped every stop.
	started []proc.Spec
	stopped []stopCall
	// asked counts the questions that the adapter sent.
	asked int
	// The errors that a test makes the table return.
	startErr, stopErr, waitErr error
	// listErr is the error of Processes.
	listErr error
	// unnamed makes Processes give every process an empty program name.
	unnamed bool
	// deaf makes every pretend engine give no answer to the adapter.
	deaf bool
	// startGate and stopGate make a start and a stop wait until the test
	// closes the channel.
	startGate, stopGate chan struct{}
	// gateGraced makes stopGate hold only a stop with a grace time. A stop
	// with none passes, as the hard end of a fleet that closes does.
	gateGraced bool
	// chatter returns lines that a new process writes into its log first.
	// It gets the key of the engine, as an engine that prints its settings
	// has it.
	chatter func(key string) []string
	// children lists the processes that a process started, by its identity.
	// Tree reads it.
	children map[proc.Identity][]proc.Identity
	// treeErr is the error of Tree.
	treeErr error
	// stopErrOf is the error of a stop of one process. A stop of another
	// process is not affected.
	stopErrOf map[proc.Identity]error
}

type stopCall struct {
	id   proc.Identity
	opts proc.StopOptions
}

// fakeProc is one pretend process.
type fakeProc struct {
	id   proc.Identity
	spec proc.Spec
	// name is the program name in Processes. Empty means the file name of
	// the program of the spec.
	name   string
	engine *fake.Server
	listen *httptest.Server
	// exitAt is when the process ends by itself, with exitCode, when exits
	// is true.
	exitAt   time.Time
	exitCode int
	exits    bool

	done  chan struct{}
	ended bool
	code  int
}

func newFakeProcs(t *testing.T, clock *stepClock) *fakeProcs {
	p := &fakeProcs{
		t:         t,
		clock:     clock,
		client:    engine.NewClient(10 * time.Second),
		procs:     make(map[proc.Identity]*fakeProc),
		byPort:    make(map[int]*fakeProc),
		children:  make(map[proc.Identity][]proc.Identity),
		stopErrOf: make(map[proc.Identity]error),
	}
	t.Cleanup(p.closeAll)
	return p
}

func (p *fakeProcs) Start(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
	p.mu.Lock()
	gate := p.startGate
	p.started = append(p.started, spec)
	p.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return proc.Identity{}, ctx.Err()
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.startErr != nil {
		return proc.Identity{}, p.startErr
	}
	if len(spec.Args) == 0 || spec.Args[0] != fake.Command {
		p.t.Errorf("the fleet starts %q, want the hidden command of the fake engine first", spec.Args)
		return proc.Identity{}, errors.New("not the fake engine")
	}
	var cfg fake.ProcessConfig
	flags := flag.NewFlagSet(fake.Command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	cfg.Bind(flags)
	if err := flags.Parse(spec.Args[1:]); err != nil {
		p.t.Errorf("the fake engine cannot read the arguments %q: %v", spec.Args, err)
		return proc.Identity{}, err
	}
	data, err := os.ReadFile(cfg.KeyFile)
	if err != nil {
		p.t.Errorf("the key file is not there when the process starts: %v", err)
		return proc.Identity{}, err
	}
	key := strings.TrimSpace(string(data))

	p.serial++
	fp := &fakeProc{
		id:   proc.Identity{PID: 40000 + p.serial, Created: int64(7000 + p.serial)},
		spec: spec,
		done: make(chan struct{}),
	}
	p.procs[fp.id] = fp
	p.byPort[cfg.Port] = fp
	if p.chatter != nil {
		fp.log(p.t, p.chatter(key)...)
	}

	server, err := fake.NewServer(fake.Config{
		Model:         cfg.Model,
		ContextLength: cfg.Context,
		Vision:        cfg.Vision,
		Key:           engine.NewSecret(key),
		LoadTime:      time.Duration(cfg.LoadTime * float64(time.Second)),
		Fail:          fake.Failure(cfg.Fail),
		CrashAfter:    time.Duration(cfg.CrashAfter * float64(time.Second)),
		Clock:         p.clock,
	})
	if errors.Is(err, fake.ErrRefused) {
		// The real process starts and ends at once with this code.
		fp.log(p.t, refusedLine)
		fp.end(fake.ExitRefused)
		return fp.id, nil
	}
	if err != nil {
		p.t.Errorf("the fake engine does not take its settings: %v", err)
		return proc.Identity{}, err
	}
	fp.engine = server
	fp.listen = httptest.NewServer(server)
	fp.exitAt, fp.exitCode, fp.exits = server.Exit()
	fp.log(p.t, fmt.Sprintf("level=INFO msg=listening addr=127.0.0.1:%d model=%s", cfg.Port, cfg.Model))
	return fp.id, nil
}

func (p *fakeProcs) Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error {
	p.mu.Lock()
	gate := p.stopGate
	if p.gateGraced && opts.Grace <= 0 {
		gate = nil
	}
	p.stopped = append(p.stopped, stopCall{id: id, opts: opts})
	p.mu.Unlock()
	// The real process manager ends no process for a caller that is gone.
	if err := ctx.Err(); err != nil {
		return err
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopErr != nil {
		return p.stopErr
	}
	if err := p.stopErrOf[id]; err != nil {
		return err
	}
	if fp := p.procs[id]; fp != nil && !fp.ended {
		fp.log(p.t, stoppedLine)
		fp.end(fake.ExitOK)
	} else if p.runningWithPID(id.PID) {
		// The ID belongs to another process now, as the real manager says.
		return proc.ErrIdentityMismatch
	}
	return nil
}

// runningWithPID reports whether a process with the process ID runs. The
// caller holds the mutex.
func (p *fakeProcs) runningWithPID(pid int) bool {
	for id, fp := range p.procs {
		if id.PID == pid && !fp.ended {
			return true
		}
	}
	return false
}

// Tree returns the process and the processes that it started, and the ones
// that those started, as far as they run. It is empty when the process does
// not run.
func (p *fakeProcs) Tree(id proc.Identity) ([]proc.Identity, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.treeErr != nil {
		return nil, p.treeErr
	}
	if fp := p.procs[id]; fp == nil || fp.ended {
		return nil, nil
	}
	out := []proc.Identity{id}
	for queue := []proc.Identity{id}; len(queue) > 0; queue = queue[1:] {
		for _, child := range p.children[queue[0]] {
			if fp := p.procs[child]; fp != nil && !fp.ended {
				out = append(out, child)
				queue = append(queue, child)
			}
		}
	}
	return out, nil
}

// addChild adds a process that a pretend process started. The child runs,
// and no engine answers for it, as adopt does.
func (p *fakeProcs) addChild(parent, child proc.Identity) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.procs[child] = &fakeProc{id: child, done: make(chan struct{})}
	p.children[parent] = append(p.children[parent], child)
}

func (p *fakeProcs) Wait(ctx context.Context, id proc.Identity) (int, bool, error) {
	p.mu.Lock()
	fp, err := p.procs[id], p.waitErr
	p.mu.Unlock()
	if err != nil {
		return 0, false, err
	}
	if fp == nil {
		return 0, false, nil
	}
	select {
	case <-fp.done:
		p.mu.Lock()
		defer p.mu.Unlock()
		return fp.code, true, nil
	case <-ctx.Done():
		return 0, false, ctx.Err()
	}
}

func (p *fakeProcs) Alive(id proc.Identity) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	fp := p.procs[id]
	return fp != nil && !fp.ended
}

// Processes lists the pretend processes that run, with the file name of
// their program, as the process table of the system does.
func (p *fakeProcs) Processes() ([]proc.Info, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listErr != nil {
		return nil, p.listErr
	}
	var out []proc.Info
	for _, fp := range p.procs {
		if fp.ended {
			continue
		}
		name := fp.name
		if name == "" && fp.spec.Program != "" {
			name = filepath.Base(fp.spec.Program)
		}
		if p.unnamed {
			name = ""
		}
		out = append(out, proc.Info{ID: fp.id, Name: name})
	}
	return out, nil
}

// rename gives a pretend process another program name in Processes.
func (p *fakeProcs) rename(id proc.Identity, name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if fp := p.procs[id]; fp != nil {
		fp.name = name
	}
}

// Do sends a question of the adapter to the pretend engine that was started
// for the port of the question. No engine on the port means no answer, as
// for a port on which nothing listens.
func (p *fakeProcs) Do(req *http.Request) (*http.Response, error) {
	port, _ := strconv.Atoi(req.URL.Port())
	p.mu.Lock()
	p.asked++
	target := ""
	if fp := p.byPort[port]; fp != nil && !fp.ended && fp.listen != nil && !p.deaf {
		target = fp.listen.URL
	}
	p.mu.Unlock()
	if target == "" {
		return nil, errors.New("no pretend engine listens on this port")
	}
	to, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	out := req.Clone(req.Context())
	out.URL.Scheme, out.URL.Host, out.Host, out.RequestURI = to.Scheme, to.Host, to.Host, ""
	return p.client.Do(out)
}

// set changes the fields of the table under its mutex.
func (p *fakeProcs) set(change func(p *fakeProcs)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(p)
}

// adopt adds a process that an earlier daemon started: it runs, and no
// engine answers for it.
func (p *fakeProcs) adopt(id proc.Identity) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.procs[id] = &fakeProc{id: id, done: make(chan struct{})}
}

// last returns the process that was started last.
func (p *fakeProcs) last() *fakeProc {
	p.t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	var found *fakeProc
	for _, fp := range p.procs {
		if found == nil || fp.id.PID > found.id.PID {
			found = fp
		}
	}
	if found == nil {
		p.t.Fatal("no process was started")
	}
	return found
}

// exit ends a process by itself with the given exit code, as a crash does.
func (p *fakeProcs) exit(id proc.Identity, code int, lines ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fp := p.procs[id]
	if fp == nil || fp.ended {
		p.t.Errorf("the process %d does not run", id.PID)
		return
	}
	fp.log(p.t, lines...)
	fp.end(code)
}

// nextExit returns the earliest time at which a process ends by itself.
func (p *fakeProcs) nextExit() (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var at time.Time
	found := false
	for _, fp := range p.procs {
		if fp.ended || !fp.exits {
			continue
		}
		if !found || fp.exitAt.Before(at) {
			at, found = fp.exitAt, true
		}
	}
	return at, found
}

// tick ends every process whose own end is due at the time now.
func (p *fakeProcs) tick(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, fp := range p.procs {
		if fp.ended || !fp.exits || now.Before(fp.exitAt) {
			continue
		}
		if fp.exitCode == fake.ExitCrashed {
			fp.log(p.t, crashLine)
		} else {
			fp.log(p.t, loadFailureLine)
		}
		fp.end(fp.exitCode)
	}
}

// running returns the number of processes that have not ended.
func (p *fakeProcs) running() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, fp := range p.procs {
		if !fp.ended {
			n++
		}
	}
	return n
}

// stops returns every stop so far.
func (p *fakeProcs) stops() []stopCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.stopped)
}

// specs returns the spec of every start so far.
func (p *fakeProcs) specs() []proc.Spec {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.started)
}

// questions returns the number of questions that the adapter sent so far.
func (p *fakeProcs) questions() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked
}

func (p *fakeProcs) closeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, fp := range p.procs {
		if !fp.ended {
			fp.end(fake.ExitOK)
		}
	}
}

// log appends lines to the log file of the process, as the process itself
// does.
func (fp *fakeProc) log(t *testing.T, lines ...string) {
	if fp.spec.LogFile == "" || len(lines) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(fp.spec.LogFile), 0o700); err != nil {
		t.Errorf("create the log folder: %v", err)
		return
	}
	file, err := os.OpenFile(fp.spec.LogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Errorf("open the log of the pretend process: %v", err)
		return
	}
	defer file.Close()
	for _, line := range lines {
		if _, err := file.WriteString(line + "\n"); err != nil {
			t.Errorf("write the log of the pretend process: %v", err)
		}
	}
}

// end marks the process as ended. The caller holds the mutex of the table.
func (fp *fakeProc) end(code int) {
	if fp.ended {
		return
	}
	fp.ended, fp.code = true, code
	if fp.engine != nil {
		fp.engine.Close()
	}
	if fp.listen != nil {
		fp.listen.Close()
	}
	close(fp.done)
}

// scriptedEngine is the fake adapter with two parts that a test writes: the
// answers to Ready, and a change of every plan.
type scriptedEngine struct {
	engine.Engine
	// ready answers the question number n, counted from 0. Nil means the
	// answer of the adapter.
	ready func(n int, ep engine.Endpoint) (engine.Readiness, error)
	// plan changes the plan of the adapter. Nil means no change.
	plan func(plan engine.LaunchPlan) engine.LaunchPlan
	// checks answers the key question. Nil means the answer of the adapter.
	checks func(ep engine.Endpoint) (bool, error)

	mu sync.Mutex
	n  int
}

// ChecksKey answers the key question with checks, or with the adapter when
// checks is nil.
func (s *scriptedEngine) ChecksKey(ctx context.Context, ep engine.Endpoint) (bool, error) {
	if s.checks != nil {
		return s.checks(ep)
	}
	checker, ok := s.Engine.(engine.KeyChecker)
	if !ok {
		return false, errors.New("the adapter has no key question")
	}
	return checker.ChecksKey(ctx, ep)
}

func (s *scriptedEngine) Ready(ctx context.Context, ep engine.Endpoint) (engine.Readiness, error) {
	if s.ready == nil {
		return s.Engine.Ready(ctx, ep)
	}
	if err := ctx.Err(); err != nil {
		return engine.Readiness{}, err
	}
	s.mu.Lock()
	n := s.n
	s.n++
	s.mu.Unlock()
	return s.ready(n, ep)
}

func (s *scriptedEngine) Plan(ctx context.Context, req engine.LaunchRequest) (engine.LaunchPlan, error) {
	plan, err := s.Engine.Plan(ctx, req)
	if err != nil || s.plan == nil {
		return plan, err
	}
	return s.plan(plan), nil
}

// scripted puts a scriptedEngine in the place of the fake adapter.
func scripted(t *testing.T, script *scriptedEngine) func(*Deps) {
	return func(d *Deps) {
		inner, err := d.Engines.Get(engine.Fake)
		if err != nil {
			t.Fatalf("find the fake adapter: %v", err)
		}
		script.Engine = inner
		d.Engines = mustRegistry(t, script)
	}
}

// answers returns a script for Ready that gives the answers in order, and
// the last one for every later question.
func answers(list ...engine.Readiness) func(int, engine.Endpoint) (engine.Readiness, error) {
	return func(n int, _ engine.Endpoint) (engine.Readiness, error) {
		return list[min(n, len(list)-1)], nil
	}
}

// loading is the answer of an engine that loads, with the given progress.
func loading(progress float64) engine.Readiness {
	return engine.Readiness{State: engine.StateLoading, Progress: engine.Known(progress)}
}

// harness is one fleet under test, with the fakes around it.
type harness struct {
	t       *testing.T
	layout  config.Layout
	clock   *stepClock
	procs   *fakeProcs
	events  *recorder
	logs    *logBuffer
	adapter *fake.Adapter
	self    string
	// busyPorts are the ports that PortFree reports as taken.
	busyPorts map[int]bool
	// sleepers is the number of goroutines that sleep on the clock while an
	// instance loads: the watcher, and nothing else in most tests. The
	// pretend time moves only when that many goroutines sleep.
	sleepers int
	// whileUnsaved, when it is set, runs each time stateText finds a change
	// that the state file does not hold yet.
	whileUnsaved func()
	m            *Manager
}

// newLayout returns a layout in a new temporary home directory with its
// folders.
func newLayout(t *testing.T) config.Layout {
	t.Helper()
	layout := config.Layout{Home: configtest.Home(t)}
	if err := layout.Ensure(); err != nil {
		t.Fatalf("create the home directory: %v", err)
	}
	return layout
}

// newHarness builds a fleet in a new home directory, with the fake engine
// and its demo models. A change function can adjust the dependencies
// before the fleet is built.
func newHarness(t *testing.T, changes ...func(*Deps)) *harness {
	t.Helper()
	return newHarnessIn(t, newLayout(t), changes...)
}

// newHarnessIn builds a fleet on a home directory that exists.
func newHarnessIn(t *testing.T, layout config.Layout, changes ...func(*Deps)) *harness {
	t.Helper()
	clock := newStepClock()
	return buildHarness(t, layout, clock, newFakeProcs(t, clock), changes...)
}

// restart closes the fleet and builds a new one on the same home directory,
// with the same clock and the same process table, as a daemon that starts
// again does.
func (h *harness) restart(changes ...func(*Deps)) *harness {
	h.t.Helper()
	h.close()
	return buildHarness(h.t, h.layout, h.clock, h.procs, changes...)
}

func buildHarness(t *testing.T, layout config.Layout, clock *stepClock, procs *fakeProcs, changes ...func(*Deps)) *harness {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test program: %v", err)
	}
	h := &harness{
		t:         t,
		layout:    layout,
		clock:     clock,
		procs:     procs,
		events:    &recorder{},
		logs:      &logBuffer{},
		adapter:   fake.New(fake.AdapterOptions{Executable: self, HTTP: procs}),
		self:      self,
		busyPorts: make(map[int]bool),
		sleepers:  1,
	}
	deps := Deps{
		Engines:  mustRegistry(t, h.adapter),
		Models:   demoModels(t),
		Installs: builtIn(t, h.adapter),
		Procs:    procs,
		Events:   h.events,
		Layout:   layout,
		Ports:    config.Engines{PortMin: testPortMin, PortMax: testPortMax},
		Self:     self,
		Clock:    clock,
		PortFree: func(port int) bool { return !h.busyPorts[port] },
		Environ:  func() []string { return []string{"PATH=" + filepath.Join(layout.Home, "pretend-bin")} },
		// An empty boot ID makes every test take the path of a system that
		// needs none, on every system. onBoot changes it.
		BootID: func() (string, error) { return "", nil },
		Logger: slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	for _, change := range changes {
		change(&deps)
	}
	m, err := New(deps)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h.m = m
	t.Cleanup(h.close)
	return h
}

// noBootID makes the fleet unable to read the boot ID: an error, not an
// empty text.
func noBootID(d *Deps) {
	d.BootID = func() (string, error) { return "", errors.New("no boot ID in this test") }
}

// onBoot makes the fleet see the given run of the system.
func onBoot(id string) func(*Deps) {
	return func(d *Deps) { d.BootID = func() (string, error) { return id, nil } }
}

// close closes the fleet. A fleet can be closed more than once.
//
// Close measures the time it has left on the clock of the fleet, so the
// deadline is on that clock. A timer of the system ends the context when a
// test hangs.
func (h *harness) close() {
	h.t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), h.clock.Now().Add(testWait))
	defer cancel()
	hang := time.AfterFunc(testWait, cancel)
	defer hang.Stop()
	if err := h.m.Close(ctx); err != nil {
		h.t.Errorf("Close: %v", err)
	}
}

func mustRegistry(t *testing.T, engines ...engine.Engine) *engine.Registry {
	t.Helper()
	registry, err := engine.NewRegistry(engines...)
	if err != nil {
		t.Fatalf("build the registry: %v", err)
	}
	return registry
}

// demoModels returns the demo models of the fake engine as a model source,
// the way the daemon fills it in demo mode.
func demoModels(t *testing.T) *StaticModels {
	t.Helper()
	var entries []ModelEntry
	for _, m := range fake.DemoModels() {
		entries = append(entries, ModelEntry{Engine: engine.Fake, Ref: m.Ref, Title: m.Title, SizeBytes: m.SizeBytes, Demo: true})
	}
	models, err := NewStaticModels(entries)
	if err != nil {
		t.Fatalf("build the model source: %v", err)
	}
	return models
}

// builtIn returns the built-in copy of the fake engine as the one copy.
func builtIn(t *testing.T, adapter *fake.Adapter) *StaticInstalls {
	t.Helper()
	installation := adapter.BuiltIn()
	capabilities, err := adapter.Capabilities(t.Context(), installation)
	if err != nil {
		t.Fatalf("read the capabilities of the fake engine: %v", err)
	}
	installs, err := NewStaticInstalls(Install{Installation: installation, Capabilities: capabilities})
	if err != nil {
		t.Fatalf("build the list of engine copies: %v", err)
	}
	return installs
}

// start starts the demo model with the given options.
func (h *harness) start(options map[string]any) apitypes.Instance {
	h.t.Helper()
	instance, err := h.m.Start(h.t.Context(), StartRequest{Model: demoModel, Options: options})
	if err != nil {
		h.t.Fatalf("Start: %v", err)
	}
	return instance
}

// get returns the instance as the fleet shows it now.
func (h *harness) get(id string) apitypes.Instance {
	h.t.Helper()
	instance, ok := h.m.Get(id)
	if !ok {
		h.t.Fatalf("the fleet knows no instance %s", id)
	}
	return instance
}

// until lets the pretend time pass, one thing that happens after the other,
// until done reports true. The time moves only while a goroutine sleeps: a
// goroutine that works is given the time to finish its work first. So done
// sees each step of the watcher, and the time never runs past the step at
// which done turns true.
func (h *harness) until(what string, done func() bool) {
	h.t.Helper()
	limit := time.Now().Add(testWait)
	for {
		// The count is read first. A goroutine that sleeps has finished
		// its work before, so done sees all of that work.
		changes, asleep := h.clock.state()
		if done() {
			return
		}
		if time.Now().After(limit) {
			h.t.Fatalf("timed out while waiting for %s; the instances are %+v\nthe log:\n%s", what, h.m.List(), h.logs.String())
		}
		if asleep < h.sleepers {
			time.Sleep(200 * time.Microsecond)
			continue
		}
		h.step(changes)
	}
}

// step moves the pretend time to the next thing that happens: the end of a
// sleep, or the end of a process that ends by itself.
func (h *harness) step(changes int) {
	h.t.Helper()
	wakeAt, sleeping := h.clock.nextWake()
	if !sleeping {
		return
	}
	exitAt, exits := h.procs.nextExit()
	if !exits || exitAt.After(wakeAt) {
		h.clock.moveTo(wakeAt, true)
		return
	}
	// The process ends before the sleep does. Its end wakes the watcher,
	// so the clock wakes nobody here.
	h.clock.moveTo(exitAt, false)
	h.procs.tick(exitAt)
	limit := time.Now().Add(testWait)
	for {
		if now, _ := h.clock.state(); now != changes {
			return
		}
		if time.Now().After(limit) {
			h.t.Fatal("a process ended, and no sleep ended with it")
		}
		time.Sleep(200 * time.Microsecond)
	}
}

// eventually waits in real time until ok reports true. It does not move
// the pretend time.
func (h *harness) eventually(what string, ok func() bool) {
	h.t.Helper()
	limit := time.Now().Add(testWait)
	for !ok() {
		if time.Now().After(limit) {
			h.t.Fatalf("timed out while waiting for %s; the instances are %+v\nthe log:\n%s", what, h.m.List(), h.logs.String())
		}
		time.Sleep(200 * time.Microsecond)
	}
}

// untilState lets the time pass until the instance has the state, and
// returns the instance.
func (h *harness) untilState(id string, state apitypes.InstanceState) apitypes.Instance {
	h.t.Helper()
	h.until("the state "+string(state), func() bool { return h.get(id).State == state })
	return h.get(id)
}

// ended lets the time pass until the watcher of the instance has returned,
// and returns the instance. Every event of the instance is out then.
func (h *harness) ended(id string) apitypes.Instance {
	h.t.Helper()
	h.m.mu.Lock()
	in := h.m.findLocked(id)
	h.m.mu.Unlock()
	if in == nil {
		h.t.Fatalf("the fleet knows no instance %s", id)
	}
	h.until("the end of the instance", func() bool {
		select {
		case <-in.done:
			return true
		default:
			return false
		}
	})
	return h.get(id)
}

// elapse moves the pretend time forward by d, and ends the processes whose
// own end is due then. A test uses it when no goroutine sleeps, so nothing
// else moves the time.
func (h *harness) elapse(d time.Duration) {
	at := h.clock.Now().Add(d)
	h.clock.moveTo(at, true)
	h.procs.tick(at)
}

// keyOf returns the engine key of an instance that runs, from its key file.
func (h *harness) keyOf(id string) string {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.layout.InstancesDir(), id, engine.KeyFileName))
	if err != nil {
		h.t.Fatalf("read the key file: %v", err)
	}
	key := strings.TrimSpace(string(data))
	if len(key) < 40 {
		h.t.Fatalf("the key file holds %d characters, want a key", len(key))
	}
	return key
}

// statePath returns the path of the state file.
func (h *harness) statePath() string {
	return filepath.Join(h.layout.StateDir(), stateFileName)
}

// stateText returns the state file once it holds every change that queues a
// durable event so far (see allSaved). A snapshot shows a change before its
// save ends. On Windows, an open fails while a rename replaces the file, so
// the read holds the mutex of the saves. A change that queues no durable event,
// such as a new policy or a new tree, is not waited for.
func (h *harness) stateText() string {
	h.t.Helper()
	h.eventually("the save of the last change", func() bool {
		if h.allSaved() {
			return true
		}
		if h.whileUnsaved != nil {
			h.whileUnsaved()
		}
		return false
	})
	h.m.saveMu.Lock()
	defer h.m.saveMu.Unlock()
	data, err := os.ReadFile(h.statePath())
	if err != nil {
		h.t.Fatalf("read the state file: %v", err)
	}
	return string(data)
}

// allSaved reports whether a finished save covers every change of the state. A
// durable event stays in the outbox until then.
func (h *harness) allSaved() bool {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	return !slices.ContainsFunc(h.m.outbox, func(q queued) bool {
		return q.durable && q.seq > h.m.savedSeq
	})
}

// wantCloseWaits checks that Close does not finish while a save is held. Close
// then returns the error of its context.
func wantCloseWaits(h *harness) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := h.m.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		h.t.Errorf("Close = %v while a save was under way, want the error of its context", err)
	}
}

// savedState returns the content of the state file.
func (h *harness) savedState() stateFile {
	h.t.Helper()
	var state stateFile
	if err := json.Unmarshal([]byte(h.stateText()), &state); err != nil {
		h.t.Fatalf("read the state file: %v", err)
	}
	return state
}

// instanceFolders returns the names in the folder of the instances.
func (h *harness) instanceFolders() []string {
	h.t.Helper()
	entries, err := os.ReadDir(h.layout.InstancesDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		h.t.Fatalf("read the folder of the instances: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// wantStates checks the states that the events of an instance went through.
func (h *harness) wantStates(id string, want ...apitypes.InstanceState) {
	h.t.Helper()
	// The last event can still be on its way to the publisher.
	h.eventually("the events", func() bool { return len(h.events.states(id)) >= len(want) })
	if got := h.events.states(id); !slices.Equal(got, want) {
		h.t.Errorf("the events went through the states %v, want %v", got, want)
	}
}

// wantNothingLeft checks that a start that failed left nothing behind: no
// instance, no process, no folder, no event, and no record in the state
// file.
func (h *harness) wantNothingLeft() {
	h.t.Helper()
	if list := h.m.List(); len(list) != 0 {
		h.t.Errorf("the fleet shows %d instances, want none: %+v", len(list), list)
	}
	if n := h.procs.running(); n != 0 {
		h.t.Errorf("%d processes run, want none", n)
	}
	if names := h.instanceFolders(); len(names) != 0 {
		h.t.Errorf("the folder of the instances holds %q, want nothing", names)
	}
	if n := h.events.count(); n != 0 {
		h.t.Errorf("%d events were published, want none", n)
	}
	if info, err := os.Stat(h.statePath()); err == nil && !info.IsDir() {
		if state := h.savedState(); len(state.Instances) != 0 {
			h.t.Errorf("the state file names %d instances, want none", len(state.Instances))
		}
	}
	if use := h.m.InUse(); len(use) != 0 {
		h.t.Errorf("InUse = %+v, want nothing", use)
	}
}

// wantCode checks that err is an error of the fleet with the code.
func wantCode(t *testing.T, err error, code string) *Error {
	t.Helper()
	var coded *Error
	if !errors.As(err, &coded) {
		t.Fatalf("error = %v, want an error of the fleet with the code %s", err, code)
	}
	if coded.Code != code {
		t.Fatalf("code = %q, want %q; message: %s", coded.Code, code, coded.Message)
	}
	if coded.Message == "" {
		t.Errorf("the error %s has no message", code)
	}
	if CodeOf(err) != code {
		t.Errorf("CodeOf = %q, want %q", CodeOf(err), code)
	}
	return coded
}

// wantFailure checks the failure of an instance, and returns it.
func wantFailure(t *testing.T, instance apitypes.Instance, code string, class engine.ExitClass) *apitypes.InstanceFailure {
	t.Helper()
	if instance.Failure == nil {
		t.Fatalf("the instance in the state %s has no failure, want the code %s", instance.State, code)
	}
	if instance.Failure.Code != code || instance.Failure.Class != string(class) {
		t.Errorf("failure = code %q and class %q, want %q and %q; message: %s",
			instance.Failure.Code, instance.Failure.Class, code, class, instance.Failure.Message)
	}
	if instance.Failure.Message == "" {
		t.Errorf("the failure %s has no message", code)
	}
	if instance.Failure.LogTail == nil {
		t.Errorf("the failure %s has no list of log lines", code)
	}
	if instance.StoppedAt == nil {
		t.Errorf("the instance with the failure %s has no time of its end", code)
	}
	return instance.Failure
}

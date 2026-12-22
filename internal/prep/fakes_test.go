package prep

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/models/basaltpack"
	"github.com/bambash/spork/internal/proc"
)

// fakeClock does not wait. A wait for a stop never ends unless expireWaits is set,
// so a test that needs a stop to time out sets it before the start. Every other wait
// ends at once unless holdWaits is set; then it never ends.
type fakeClock struct {
	expireWaits bool
	holdWaits   bool
	// tick, when set, is the channel that the log of a job is read on. A test
	// sends on it to drive the tick path.
	tick chan time.Time
}

func (c *fakeClock) Now() time.Time { return time.Now() }

func (c *fakeClock) Sleep(time.Duration) {}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	switch {
	case c.expireWaits:
		ch <- time.Now()
	case d == stopTimeout:
	case !c.holdWaits:
		ch <- time.Now()
	}
	return ch
}

func (c *fakeClock) Every(time.Duration) (<-chan time.Time, func()) {
	if c.tick != nil {
		return c.tick, func() {}
	}
	return make(chan time.Time), func() {}
}

// fakeSources lists a fixed set of models.
type fakeSources struct {
	list []Source
	err  error
}

func (f *fakeSources) List(context.Context) ([]Source, error) {
	return append([]Source(nil), f.list...), f.err
}

func (f *fakeSources) Get(_ context.Context, id string) (Source, error) {
	for _, s := range f.list {
		if s.ModelID == id {
			return s, nil
		}
	}
	return Source{}, fmt.Errorf("get %s: %w", id, ErrSourceNotFound)
}

// fakeEngines reports one copy.
type fakeEngines struct {
	eng Engine
	err error
}

func (f *fakeEngines) Basalt(context.Context) (Engine, error) { return f.eng, f.err }

// fakeConverters reports a fixed state and returns a fixed converter.
type fakeConverters struct {
	state string
	conv  Converter
	err   error
	// onEnsure, when set, runs at the start of Ensure.
	onEnsure func()
}

func (f *fakeConverters) State(string, Engine) string { return f.state }

func (f *fakeConverters) Ensure(_ context.Context, _ string, _ Engine, onBytes func(done, total int64)) (Converter, error) {
	if f.onEnsure != nil {
		f.onEnsure()
	}
	if onBytes != nil {
		onBytes(0, 0)
	}
	return f.conv, f.err
}

// fakeProcs runs each started process as a Go function. The function gets a
// context that a stop cancels, and returns the exit code. The flags change how a
// stop behaves, for the tests of the cases where a stop does not end the process.
type fakeProcs struct {
	run      func(ctx context.Context, spec proc.Spec) int
	startErr error
	// stopErr is returned by Stop after the process was cancelled.
	stopErr error
	// ignoreStop makes Stop do nothing: the process keeps running.
	ignoreStop bool
	// forceAlive makes Alive report a stopped process as alive.
	forceAlive bool
	// holdStop makes Stop wait for its context and return the error of the
	// context. It does not touch the process. The error goes to ended.
	holdStop bool
	// began receives a value at the start of each Stop, when it is set.
	began chan struct{}
	// ended receives the error that a held Stop returns, when it is set.
	ended   chan error
	started chan struct{}

	// group is the group that Start gives a process. Empty gives a process without a
	// group, as before.
	group string
	// groupErr is returned by Stop for an identity with a group, after the first
	// process has ended, and for an unknown identity with a group.
	groupErr error
	// members are processes of the group that the fake reports. The value says whether
	// the member runs. Alive answers from it first, and Tree lists the running ones.
	members map[proc.Identity]bool

	mu    sync.Mutex
	next  int
	specs []proc.Spec
	stops []fakeStop
	procs map[proc.Identity]*fakeProc
}

// fakeStop records one call of Stop.
type fakeStop struct {
	id   proc.Identity
	opts proc.StopOptions
}

// fakeProc is one process of a fakeProcs.
type fakeProc struct {
	cancel  context.CancelFunc
	done    chan struct{}
	code    int
	stopped bool
}

func newFakeProcs(run func(ctx context.Context, spec proc.Spec) int) *fakeProcs {
	return &fakeProcs{
		run:     run,
		started: make(chan struct{}, 16),
		procs:   map[proc.Identity]*fakeProc{},
		members: map[proc.Identity]bool{},
	}
}

func (f *fakeProcs) Start(_ context.Context, spec proc.Spec) (proc.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return proc.Identity{}, f.startErr
	}
	if err := os.MkdirAll(filepath.Dir(spec.LogFile), 0o700); err != nil {
		return proc.Identity{}, err
	}
	f.next++
	id := proc.Identity{PID: 1000 + f.next, Created: int64(f.next), Group: f.group}
	pctx, cancel := context.WithCancel(context.Background())
	p := &fakeProc{cancel: cancel, done: make(chan struct{})}
	f.procs[id] = p
	f.specs = append(f.specs, spec)
	go func() {
		p.code = f.run(pctx, spec)
		close(p.done)
	}()
	select {
	case f.started <- struct{}{}:
	default:
	}
	return id, nil
}

func (f *fakeProcs) Wait(ctx context.Context, id proc.Identity) (int, bool, error) {
	f.mu.Lock()
	p := f.procs[id]
	f.mu.Unlock()
	if p == nil {
		return 0, false, nil
	}
	select {
	case <-p.done:
		return p.code, true, nil
	case <-ctx.Done():
		return 0, false, ctx.Err()
	}
}

func (f *fakeProcs) Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error {
	f.mu.Lock()
	f.stops = append(f.stops, fakeStop{id: id, opts: opts})
	p := f.procs[id]
	if p != nil {
		p.stopped = true
	}
	groupErr := f.groupErrFor(id)
	f.mu.Unlock()
	if f.began != nil {
		f.began <- struct{}{}
	}
	if f.holdStop {
		<-ctx.Done()
		f.ended <- ctx.Err()
		return ctx.Err()
	}
	if p == nil {
		return groupErr
	}
	if f.ignoreStop {
		return nil
	}
	p.cancel()
	if f.stopErr != nil {
		return f.stopErr
	}
	select {
	case <-p.done:
		return groupErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// groupErrFor returns groupErr for an identity with a group, and nil otherwise. The
// caller holds mu.
func (f *fakeProcs) groupErrFor(id proc.Identity) error {
	if id.Group == "" {
		return nil
	}
	return f.groupErr
}

// Tree returns id and the members that run, sorted by PID. It returns nil when the
// process is unknown or has ended.
func (f *fakeProcs) Tree(id proc.Identity) ([]proc.Identity, error) {
	f.mu.Lock()
	p := f.procs[id]
	f.mu.Unlock()
	if p == nil {
		return nil, nil
	}
	select {
	case <-p.done:
		return nil, nil
	default:
	}
	out := []proc.Identity{id}
	var members []proc.Identity
	f.mu.Lock()
	for m, run := range f.members {
		if run {
			members = append(members, m)
		}
	}
	f.mu.Unlock()
	sort.Slice(members, func(i, j int) bool { return members[i].PID < members[j].PID })
	return append(out, members...), nil
}

func (f *fakeProcs) Alive(id proc.Identity) bool {
	f.mu.Lock()
	if run, ok := f.members[id]; ok {
		f.mu.Unlock()
		return run
	}
	p := f.procs[id]
	forced := f.forceAlive && p != nil && p.stopped
	f.mu.Unlock()
	if p == nil {
		return false
	}
	if forced {
		return true
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// killAll cancels every process that the fake still runs. A test calls it at its
// end, so a process that ignored a stop does not outlive the test.
func (f *fakeProcs) killAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.procs {
		p.cancel()
	}
}

// startedSpecs returns the specs of the processes that were started.
func (f *fakeProcs) startedSpecs() []proc.Spec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proc.Spec(nil), f.specs...)
}

// stopCalls returns the calls of Stop.
func (f *fakeProcs) stopCalls() []fakeStop {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeStop(nil), f.stops...)
}

// fakeFleet reports a number of running instances that a test may change at any time.
type fakeFleet struct{ busy atomic.Int64 }

func (f *fakeFleet) Busy() int { return int(f.busy.Load()) }

// fakeMemory reports a fixed amount of free RAM.
type fakeMemory struct {
	avail int64
	known bool
}

func (f *fakeMemory) AvailableRAM() (int64, bool) { return f.avail, f.known }

// fakeSpace reports a fixed amount of free space.
type fakeSpace struct {
	free uint64
	err  error
}

func (f *fakeSpace) Free(string) (uint64, error) { return f.free, f.err }

// fakeGuard counts the holds and the releases.
type fakeGuard struct {
	mu       sync.Mutex
	holds    int
	releases int
}

func (f *fakeGuard) Hold(string) func() {
	f.mu.Lock()
	f.holds++
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.releases++
		f.mu.Unlock()
	}
}

func (f *fakeGuard) counts() (holds, releases int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.holds, f.releases
}

// fakeEvents records the topic of each event.
type fakeEvents struct {
	mu     sync.Mutex
	topics []string
	jobs   []apitypes.PrepJob
}

var _ events.Publisher = (*fakeEvents)(nil)

func (f *fakeEvents) Publish(topic string, data any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.topics = append(f.topics, topic)
	if j, ok := data.(apitypes.PrepJob); ok {
		f.jobs = append(f.jobs, j)
	}
}

func (f *fakeEvents) count(topic string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, t := range f.topics {
		if t == topic {
			n++
		}
	}
	return n
}

// fakeVerify checks nothing. It reports the file at path as the one part of a pack.
func fakeVerify(_ context.Context, path string, onBytes func(done, total int64)) (*basaltpack.Info, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if onBytes != nil {
		onBytes(st.Size(), st.Size())
	}
	return &basaltpack.Info{
		Parts:       []basaltpack.Part{{Index: 0, Path: path, StatedBytes: st.Size(), Present: true}},
		StatedBytes: st.Size(),
		Sections:    []basaltpack.Section{{Name: "layers/0", Bytes: st.Size()}},
	}, nil
}

// argValue returns the value that follows flag in args, or "".
func argValue(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

// appendLine appends one line to the file, as a converter does to its log.
func appendLine(path, line string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	_, _ = f.WriteString(line + "\n")
}

// converterSectionRow returns a section row in the form of the converter.
func converterSectionRow(name string, gib float64, mbs int) string {
	return fmt.Sprintf("  %-44s %9.3f GiB %9d MB/s", name, gib, mbs)
}

// okConverter writes a pack at --out, like a converter that succeeds.
func okConverter(_ context.Context, spec proc.Spec) int {
	out := argValue(spec.Args, "--out")
	appendLine(spec.LogFile, "reading the source GGUFs ...")
	appendLine(spec.LogFile, "writing sections:")
	appendLine(spec.LogFile, converterSectionRow("layers/0", 0.001, 100))
	if err := os.WriteFile(out, []byte("pack bytes"), 0o600); err != nil {
		appendLine(spec.LogFile, "convert: "+err.Error())
		return 1
	}
	appendLine(spec.LogFile, fmt.Sprintf("done: 1 sections, 0.001 GiB, 1.0 s -> %s", out))
	return 0
}

// failConverter stops with an error, like a converter with a bad input.
func failConverter(_ context.Context, spec proc.Spec) int {
	appendLine(spec.LogFile, "convert: bad input")
	return 1
}

// hangConverter writes a partial file beside --out, then waits until it is stopped.
func hangConverter(ctx context.Context, spec proc.Spec) int {
	out := argValue(spec.Args, "--out")
	_ = os.WriteFile(filepath.Join(filepath.Dir(out), ".partial.uuid.partial"), []byte("partial"), 0o600)
	appendLine(spec.LogFile, converterSectionRow("layers/0", 0.001, 100))
	<-ctx.Done()
	return 1
}

// blockConverter waits until it is stopped. It writes nothing.
func blockConverter(ctx context.Context, _ proc.Spec) int {
	<-ctx.Done()
	return 1
}

// hostileEnv is an environment with credentials, a proxy and loader variables. The
// converter must get none of them. The values are invented.
var hostileEnv = []string{
	"PATH=/bin",
	"HF_TOKEN=invented-hf-value",
	"GITHUB_TOKEN=invented-github-value",
	"GH_TOKEN=invented-gh-value",
	"SPORK_ADMIN_KEY=invented-spork-value",
	"LD_PRELOAD=/invented/preload.so",
	"PYTHONPATH=/invented/path",
	"PYTHONSTARTUP=/invented/startup.py",
	"CUDA_INJECTION64_PATH=/invented/inject.dll",
	"TMP=/old",
}

// harness is a service with fakes for every dependency.
type harness struct {
	t       *testing.T
	home    string
	models  string
	src     Source
	sources *fakeSources
	engines *fakeEngines
	convs   *fakeConverters
	procs   *fakeProcs
	events  *fakeEvents
	guard   *fakeGuard
	fleet   *fakeFleet
	mem     *fakeMemory
	// system is the system of the memory counters. Empty means Windows.
	system apitypes.MemorySystem
	space  *fakeSpace
	clock  *fakeClock
	opts   Options
	ended  chan apitypes.PrepJob
	svc    *Service
}

// newHarness builds a service with fakes. The edit function may change the
// options before the service is made. The converter environment is hostileEnv.
func newHarness(t *testing.T, run func(context.Context, proc.Spec) int, edit func(*Options, *harness)) *harness {
	t.Helper()
	root := t.TempDir()
	h := &harness{t: t, home: filepath.Join(root, "home"), models: filepath.Join(root, "models")}
	library := filepath.Join(root, "library")
	for _, d := range []string{h.home, h.models, library} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gguf := filepath.Join(library, "Example-7B-Q4_K_M.gguf")
	if err := os.WriteFile(gguf, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	h.src = Source{
		ModelID:      "example-7b",
		Title:        "Example 7B",
		Kind:         SourceGGUF,
		Path:         gguf,
		Files:        []string{gguf},
		Bytes:        4096,
		Architecture: "deepseek41",
	}
	h.sources = &fakeSources{list: []Source{h.src}}
	h.engines = &fakeEngines{eng: Engine{
		Version: "0.10.0",
		Root:    filepath.Join(h.home, "engines", "basalt"),
		Python:  filepath.Join(h.home, "engines", "python"),
		Healthy: true,
	}}
	h.convs = &fakeConverters{
		state: apitypes.PrepConverterReady,
		conv:  Converter{Script: filepath.Join(h.home, "tools", "convert", "convert.py"), Version: "0.10.0"},
	}
	if run == nil {
		run = okConverter
	}
	h.procs = newFakeProcs(run)
	t.Cleanup(h.procs.killAll)
	h.events = &fakeEvents{}
	h.guard = &fakeGuard{}
	h.fleet = &fakeFleet{}
	h.mem = &fakeMemory{avail: 64 << 30, known: true}
	h.space = &fakeSpace{free: 1 << 40}
	h.clock = &fakeClock{}
	h.ended = make(chan apitypes.PrepJob, 8)
	var n int
	opts := Options{
		Layout:     config.Layout{Home: h.home},
		ModelsDir:  func() string { return h.models },
		Sources:    h.sources,
		Engines:    h.engines,
		Converters: h.convs,
		Procs:      h.procs,
		Fleet:      h.fleet,
		Memory:     h.mem,
		System:     func() apitypes.MemorySystem { return h.system },
		FreeSpace:  h.space.Free,
		Guard:      h.guard,
		Verify:     fakeVerify,
		Events:     h.events,
		OnEnd:      func(j apitypes.PrepJob) { h.ended <- j },
		Clock:      h.clock,
		Environ:    func() []string { return append([]string(nil), hostileEnv...) },
		// An empty boot ID makes the service bootless, as on Windows: the tests of
		// the converter keep their meaning on every system.
		BootID: func() (string, error) { return "", nil },
		NewID: func() string {
			n++
			return fmt.Sprintf("p-%012x", n)
		},
	}
	if edit != nil {
		edit(&opts, h)
	}
	svc, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	// The read loop of a held state waits on this channel, which never fires. The
	// fake clock would end every wait at once, and the loop would spin.
	svc.after = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	h.opts = opts
	h.svc = svc
	return h
}

// request returns the request for the default source and recipe.
func (h *harness) request() apitypes.PrepRequest {
	return apitypes.PrepRequest{ModelID: h.src.ModelID, RecipeID: "gguf-deepseek41"}
}

// waitEnd waits for the job to end, and returns it.
func (h *harness) waitEnd() apitypes.PrepJob {
	h.t.Helper()
	select {
	case j := <-h.ended:
		return j
	case <-time.After(20 * time.Second):
		h.t.Fatal("the job did not end")
		return apitypes.PrepJob{}
	}
}

// errorCode returns the code of an *Error, or "" for another error.
func errorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

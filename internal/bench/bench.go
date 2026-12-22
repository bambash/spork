package bench

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"sync"

	"github.com/bambash/spork/internal/api/apitypes"
)

// DefaultKeep is the number of ended runs that the bench keeps on disk. A
// new run removes the oldest beyond it.
const DefaultKeep = 200

// Instances is what the bench asks of the fleet. The daemon adapts the
// fleet to it, so the bench does not import the fleet.
type Instances interface {
	// ReadyID returns the ID of the instance that is ready now, or an empty
	// text when none is ready. It is called before every request, so it
	// must be cheap.
	ReadyID() string
	// Target returns the instance that is ready now, as a result records
	// it, and false when none is ready.
	Target(ctx context.Context) (apitypes.BenchTarget, bool)
}

// Machine reads the profile of the machine. *machine.Reader has this
// method.
type Machine interface {
	// Read reads the profile of the machine.
	Read(ctx context.Context) (apitypes.MachineProfile, error)
}

// Options is what New needs to build a Service.
type Options struct {
	// Dir is the folder of the results: history/bench in the home
	// directory. New creates it.
	Dir string
	// Handler takes the chat requests of a run: the internal handler of
	// the gateway. It is required.
	Handler http.Handler
	// Instances names the ready instance. It is required.
	Instances Instances
	// Machine reads the machine for the snapshot of a run. With nil the
	// snapshot is empty.
	Machine Machine
	// Clock is the time source. Nil means the system clock.
	Clock Clock
	// Rand gives the random part of a run ID. Nil means crypto/rand.Reader.
	Rand io.Reader
	// Runs is the number of measured requests of each case. 0 means
	// DefaultRuns.
	Runs int
	// Keep is the number of ended runs kept on disk. 0 means DefaultKeep.
	Keep int
	// Logger takes the warnings. Nil means slog.Default.
	Logger *slog.Logger
}

// Service runs the benchmarks and keeps their results. New builds it. Its
// methods are safe for use by several goroutines.
type Service struct {
	dir       string
	handler   http.Handler
	instances Instances
	machine   Machine
	clock     Clock
	rand      io.Reader
	runs      int
	keep      int
	log       *slog.Logger

	mu sync.Mutex
	// cur is the run that measures, or nil.
	cur    *active
	closed bool
}

// active is the run that measures.
type active struct {
	// run is guarded by Service.mu.
	run    apitypes.BenchRun
	cancel context.CancelFunc
	// done is closed when the run has ended and its file is written.
	done chan struct{}
}

// New builds the bench and creates its folder.
func New(opts Options) (*Service, error) {
	switch {
	case opts.Dir == "":
		return nil, errors.New("build the bench: Dir is required")
	case opts.Handler == nil:
		return nil, errors.New("build the bench: Handler is required")
	case opts.Instances == nil:
		return nil, errors.New("build the bench: Instances is required")
	case opts.Runs < 0 || opts.Keep < 0:
		return nil, errors.New("build the bench: Runs and Keep must not be negative")
	}
	if err := os.MkdirAll(opts.Dir, 0o750); err != nil {
		return nil, fmt.Errorf("create the bench folder: %w", err)
	}
	s := &Service{
		dir: opts.Dir, handler: opts.Handler, instances: opts.Instances, machine: opts.Machine,
		clock: opts.Clock, rand: opts.Rand, runs: opts.Runs, keep: opts.Keep, log: opts.Logger,
	}
	if s.clock == nil {
		s.clock = systemClock{}
	}
	if s.rand == nil {
		s.rand = rand.Reader
	}
	if s.runs == 0 {
		s.runs = DefaultRuns
	}
	if s.keep == 0 {
		s.keep = DefaultKeep
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	return s, nil
}

// Start begins a run on the instance that is ready now and returns it in
// the state running. The run measures in the background; List and Get show
// its progress.
//
// Start never loads or unloads a model. It fails with CodeNoModelLoaded
// when no instance is ready, and with CodeBenchBusy while another run
// measures.
func (s *Service) Start(ctx context.Context) (apitypes.BenchRun, error) {
	// The refusals of a closed or a busy bench come first. The target is
	// read without the lock, because the fleet may take a while; the checks
	// are made again under the lock before the run is held.
	s.mu.Lock()
	err := s.refusalLocked()
	s.mu.Unlock()
	if err != nil {
		return apitypes.BenchRun{}, err
	}
	target, ok := s.instances.Target(ctx)
	if !ok {
		return apitypes.BenchRun{}, errNoModel()
	}
	if target.LaunchSettings == nil {
		target.LaunchSettings = map[string]any{}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refusalLocked(); err != nil {
		return apitypes.BenchRun{}, err
	}
	id, err := s.newID()
	if err != nil {
		return apitypes.BenchRun{}, fmt.Errorf("start a benchmark: %w", err)
	}
	plan := planCases(target.ContextLength)
	run := apitypes.BenchRun{
		ID:        id,
		State:     apitypes.BenchRunning,
		StartedAt: s.clock.Now(),
		Progress:  apitypes.BenchProgress{Step: 1, Steps: 1 + len(plan)*s.runs, Case: plan[0].id, Runs: s.runs},
		Suite:     Suite,
		Settings:  apitypes.BenchSettings{Temperature: Temperature, Runs: s.runs, WarmupRuns: 1},
		Target:    target,
		Cases:     make([]apitypes.BenchCaseResult, 0, len(plan)),
	}
	for _, c := range plan {
		run.Cases = append(run.Cases, apitypes.BenchCaseResult{
			ID: c.id, Kind: c.kind, PromptWords: c.promptWords, MaxTokens: c.maxTokens,
			Samples: []apitypes.BenchSample{},
		})
	}
	// The run outlives the request that starts it. Cancel and Close end it.
	runCtx, cancel := context.WithCancel(context.Background())
	a := &active{run: run, cancel: cancel, done: make(chan struct{})}
	s.cur = a
	go s.execute(runCtx, a, id, cloneRun(run).Target, plan)
	return cloneRun(run), nil
}

// refusalLocked returns the reason a new run cannot start: the bench is
// closed, or a run is held. The caller holds s.mu.
func (s *Service) refusalLocked() error {
	if s.closed {
		return errors.New("start a benchmark: the bench is closed")
	}
	if s.cur != nil {
		return errBusy()
	}
	return nil
}

// List returns the run that the bench holds, if any, and the saved runs,
// newest first. The held run is Running whatever its state, because it is
// saved only after it has ended: a saved run with the same ID is left out of
// the results, so a run shows once.
func (s *Service) List(_ context.Context) (apitypes.BenchListResponse, error) {
	out := apitypes.BenchListResponse{Results: []apitypes.BenchSummary{}, Keep: s.keep}
	s.mu.Lock()
	if a := s.cur; a != nil {
		r := cloneRun(a.run)
		out.Running = &r
	}
	s.mu.Unlock()
	runs, err := s.readAll()
	if err != nil {
		return apitypes.BenchListResponse{}, err
	}
	for _, r := range runs {
		if out.Running != nil && r.ID == out.Running.ID {
			continue
		}
		out.Results = append(out.Results, summaryOf(r))
	}
	return out, nil
}

// Get returns the run with the ID: the one that measures, or a saved one.
// It fails with CodeBenchNotFound for an ID that names no run.
func (s *Service) Get(_ context.Context, id string) (apitypes.BenchRun, error) {
	s.mu.Lock()
	if a := s.cur; a != nil && a.run.ID == id {
		r := cloneRun(a.run)
		s.mu.Unlock()
		return r, nil
	}
	s.mu.Unlock()
	return s.read(id)
}

// Cancel stops the run with the ID: the request that runs ends at once. It
// waits until the run has ended and its file is written, or until ctx
// ends, and returns the run. It fails with CodeBenchNotRunning for a run
// that has ended, and with CodeBenchNotFound for an ID that names no run.
func (s *Service) Cancel(ctx context.Context, id string) (apitypes.BenchRun, error) {
	s.mu.Lock()
	a := s.cur
	if a == nil || a.run.ID != id {
		s.mu.Unlock()
		if _, err := s.read(id); err != nil {
			return apitypes.BenchRun{}, err
		}
		return apitypes.BenchRun{}, errNotRunning()
	}
	s.mu.Unlock()
	a.cancel()
	select {
	case <-a.done:
	case <-ctx.Done():
		return apitypes.BenchRun{}, fmt.Errorf("cancel the benchmark %s: %w", id, ctx.Err())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneRun(a.run), nil
}

// Close cancels the run that measures, waits until its file is written or
// ctx ends, and refuses every later start. The daemon calls it at shutdown.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	a := s.cur
	s.mu.Unlock()
	if a == nil {
		return nil
	}
	a.cancel()
	select {
	case <-a.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for the benchmark to end: %w", ctx.Err())
	}
}

// execute measures a run, then saves it.
func (s *Service) execute(ctx context.Context, a *active, id string, target apitypes.BenchTarget, plan []benchCase) {
	defer close(a.done)
	defer a.cancel()
	machine := s.snapshot(ctx)
	s.update(a, func(r *apitypes.BenchRun) { r.Machine = machine })
	s.finish(a, s.measureAll(ctx, a, id, target, plan))
}

// measureAll sends the warm-up and then the measured requests of each
// case, one at a time.
func (s *Service) measureAll(ctx context.Context, a *active, id string, target apitypes.BenchTarget, plan []benchCase) error {
	step := 0
	one := func(c benchCase, run int) (apitypes.BenchSample, error) {
		step++
		s.update(a, func(r *apitypes.BenchRun) {
			r.Progress.Step, r.Progress.Case, r.Progress.Run = step, c.id, run
		})
		// A request that names a model that is not loaded can make the
		// gateway load it, and a benchmark never loads a model.
		if s.instances.ReadyID() != target.InstanceID {
			return apitypes.BenchSample{}, &runFailure{code: apitypes.BenchFailureModelChanged,
				message: "The loaded model changed during the benchmark, so it stopped. Load the model again and start a new benchmark."}
		}
		body, err := requestBody(target.ServedName, fmt.Sprintf("%s-%d", id, step), c)
		if err != nil {
			return apitypes.BenchSample{}, err
		}
		return measure(ctx, s.handler, s.clock, body)
	}

	warm, err := one(plan[0], 0)
	if err != nil {
		return err
	}
	s.update(a, func(r *apitypes.BenchRun) { r.Warmup = &warm })
	for i, c := range plan {
		for run := 1; run <= s.runs; run++ {
			sample, err := one(c, run)
			if err != nil {
				return err
			}
			s.update(a, func(r *apitypes.BenchRun) {
				r.Cases[i].Samples = append(r.Cases[i].Samples, sample)
				r.Cases[i].Median = mediansOf(r.Cases[i].Samples)
			})
		}
	}
	return nil
}

// finish sets the end of a run, writes its file, and frees the bench for
// the next run. The file is written before the bench is free, so a list
// that no longer shows the run as running shows it as saved.
func (s *Service) finish(a *active, err error) {
	var failure *runFailure
	s.mu.Lock()
	r := &a.run
	now := s.clock.Now()
	r.EndedAt = &now
	r.Progress.Case = ""
	switch {
	case err == nil:
		r.State = apitypes.BenchDone
	case errors.As(err, &failure):
		r.State = apitypes.BenchFailed
		r.Failure = &apitypes.BenchFailure{Code: failure.code, Message: failure.message}
	case errors.Is(err, context.Canceled):
		r.State = apitypes.BenchCancelled
		r.Failure = &apitypes.BenchFailure{Code: apitypes.BenchFailureCancelled, Message: "The benchmark was cancelled."}
	default:
		s.log.Warn("a benchmark could not send a request", "run", r.ID, "error", err)
		r.State = apitypes.BenchFailed
		r.Failure = &apitypes.BenchFailure{Code: apitypes.BenchFailureRequest,
			Message: "The benchmark could not send a request. The daemon log has the details."}
	}
	ended := cloneRun(*r)
	s.mu.Unlock()

	if err := s.save(ended); err != nil {
		s.log.Warn("the result of a benchmark could not be saved", "run", ended.ID, "error", err)
	}
	s.mu.Lock()
	s.cur = nil
	s.mu.Unlock()
}

// update changes the run under the lock.
func (s *Service) update(a *active, change func(r *apitypes.BenchRun)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&a.run)
}

// snapshot reads what a result records of the machine. A part that cannot
// be read stays empty. It copies no firmware version and nothing that
// names the user or the machine itself.
func (s *Service) snapshot(ctx context.Context) apitypes.BenchMachine {
	var m apitypes.BenchMachine
	if s.machine == nil {
		return m
	}
	p, err := s.machine.Read(ctx)
	if err != nil {
		return m
	}
	if p.Device != nil {
		m.Maker, m.Product = p.Device.Maker, p.Device.Model
	}
	if p.GPU != nil {
		m.GPU, m.DriverVersion, m.GPUMemoryShareBytes = p.GPU.Name, p.GPU.DriverVersion, p.GPU.MemoryShareBytes
	}
	m.OS, m.Arch, m.MemoryKind = p.OS, p.Architecture, p.MemoryKind
	m.WSL2 = wsl2Of(p)
	if p.Memory != nil {
		// The RAM that the system sees. On an RTX Spark it does not include
		// the share of the GPU. Under WSL2 it is the RAM of the virtual machine.
		m.RAMBytes = p.Memory.VisibleBytes
	}
	return m
}

// wsl2Of says whether the system of a profile is Linux under WSL2. It is nil
// when the profile does not say: no system, or a Linux system whose kernel
// release was not read. A false from a kernel that was not read would be a
// claim that Spork did not make. Off Linux the answer is false.
func wsl2Of(p apitypes.MachineProfile) *bool {
	var v bool
	switch p.OS {
	case "":
		return nil
	case apitypes.MachineOSLinux:
		if p.Linux == nil || p.Linux.Kernel == "" {
			return nil
		}
		v = p.Linux.WSL2
	default:
		v = false
	}
	return &v
}

// newID returns a new run ID: "b-", the start time in UTC, and 4 random
// bytes in hex.
func (s *Service) newID() (string, error) {
	var b [4]byte
	if _, err := io.ReadFull(s.rand, b[:]); err != nil {
		return "", fmt.Errorf("make a run ID: %w", err)
	}
	return "b-" + s.clock.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:]), nil
}

// cloneRun returns a copy that shares no slice, map or changing pointer
// with run, so a caller can read it while the run goes on. The samples are
// never changed after they are added, so their pointers are shared. The
// pointer of Machine.WSL2 is shared too: nothing changes it after the
// snapshot.
func cloneRun(run apitypes.BenchRun) apitypes.BenchRun {
	out := run
	out.Target.LaunchSettings = maps.Clone(run.Target.LaunchSettings)
	if out.Target.LaunchSettings == nil {
		out.Target.LaunchSettings = map[string]any{}
	}
	if run.Target.LoadSeconds != nil {
		l := *run.Target.LoadSeconds
		out.Target.LoadSeconds = &l
	}
	if run.EndedAt != nil {
		t := *run.EndedAt
		out.EndedAt = &t
	}
	if run.Failure != nil {
		f := *run.Failure
		out.Failure = &f
	}
	if run.Warmup != nil {
		w := *run.Warmup
		out.Warmup = &w
	}
	out.Cases = make([]apitypes.BenchCaseResult, len(run.Cases))
	for i, c := range run.Cases {
		c.Samples = slices.Clone(c.Samples)
		if c.Samples == nil {
			c.Samples = []apitypes.BenchSample{}
		}
		out.Cases[i] = c
	}
	return out
}

// summaryOf returns the line of a saved run in the list.
func summaryOf(run apitypes.BenchRun) apitypes.BenchSummary {
	var decode []*float64
	for _, c := range run.Cases {
		if c.Kind != apitypes.BenchKindGeneration {
			continue
		}
		for _, s := range c.Samples {
			decode = append(decode, s.DecodeTokensPerSecond)
		}
	}
	target := run.Target
	if target.LaunchSettings == nil {
		target.LaunchSettings = map[string]any{}
	}
	return apitypes.BenchSummary{
		ID: run.ID, State: run.State, StartedAt: run.StartedAt, Target: target, Machine: run.Machine,
		DecodeTokensPerSecond: median(decode),
	}
}

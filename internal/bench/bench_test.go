package bench

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/store"
)

// fakeInstances is the fleet of the tests.
type fakeInstances struct {
	mu     sync.Mutex
	target apitypes.BenchTarget
	ready  bool
	// changeAt, when above 0, makes ReadyID name another instance from its
	// changeAt-th call on.
	changeAt, calls int
}

func (f *fakeInstances) ReadyID() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	switch {
	case !f.ready:
		return ""
	case f.changeAt > 0 && f.calls >= f.changeAt:
		return "i-other0001"
	}
	return f.target.InstanceID
}

func (f *fakeInstances) Target(context.Context) (apitypes.BenchTarget, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.target, f.ready
}

func exampleTarget() apitypes.BenchTarget {
	return apitypes.BenchTarget{InstanceID: "i-test0001", Model: "demo-chat", ModelName: "Demo Chat 1B",
		ServedName: "demo-chat", Engine: "fake", EngineName: "Fake engine", EngineVersion: "0.0.1-test",
		ContextLength: 8192, LaunchSettings: map[string]any{"context": 8192.0}}
}

type fakeMachine struct{}

func (fakeMachine) Read(context.Context) (apitypes.MachineProfile, error) {
	return apitypes.MachineProfile{
		OS:           apitypes.MachineOSWindows,
		Architecture: "arm64",
		MemoryKind:   apitypes.MachineMemoryUnified,
		Device:       &apitypes.MachineDevice{Maker: "Example Maker", Model: "Example Laptop 14", FirmwareVersion: "9.8.7-example"},
		GPU:          &apitypes.MachineGPU{Name: "Example GPU", DriverVersion: "600.01", MemoryShareBytes: 64 << 30},
		Memory:       &apitypes.MachineMemory{VisibleBytes: 32 << 30},
	}, nil
}

// stubMachine returns the profile it holds, or its error. A test sets it on
// a Service after New.
type stubMachine struct {
	profile apitypes.MachineProfile
	err     error
}

func (m stubMachine) Read(context.Context) (apitypes.MachineProfile, error) {
	return m.profile, m.err
}

// engineHandler serves a fake engine as the gateway reaches it: it adds the
// key of the engine to each request.
func engineHandler(t *testing.T, cfg fake.Config) http.Handler {
	t.Helper()
	key := engine.NewSecret("bench-test-key")
	cfg.Key = key
	if cfg.Model == "" {
		cfg.Model = "demo-chat"
	}
	srv, err := fake.NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(srv.Close)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+key.Reveal())
		srv.ServeHTTP(w, r)
	})
}

func newService(t *testing.T, h http.Handler, inst Instances, clock Clock, changes ...func(*Options)) *Service {
	t.Helper()
	opts := Options{Dir: filepath.Join(t.TempDir(), "bench"), Handler: h, Instances: inst,
		Machine: fakeMachine{}, Clock: clock, Logger: slog.New(slog.DiscardHandler)}
	for _, change := range changes {
		change(&opts)
	}
	s, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s
}

// waitEnded waits until the run has ended and its file is written, and
// returns it.
func waitEnded(t *testing.T, s *Service, id string) apitypes.BenchRun {
	t.Helper()
	s.mu.Lock()
	var done chan struct{}
	if s.cur != nil && s.cur.run.ID == id {
		done = s.cur.done
	}
	s.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatalf("the run %s did not end", id)
		}
	}
	run, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	return run
}

// blockingHandler writes one token and then holds the request until the
// caller goes away. started is closed at the first token, ended when the
// request has seen its end.
func blockingHandler() (h http.Handler, started, ended chan struct{}) {
	started, ended = make(chan struct{}), make(chan struct{})
	var startOnce, endOnce sync.Once
	h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"Hello"}}]}`+"\n\n")
		startOnce.Do(func() { close(started) })
		<-r.Context().Done()
		endOnce.Do(func() { close(ended) })
	})
	return h, started, ended
}

// countingHandler counts the requests that reach it, then serves them.
type countingHandler struct {
	next http.Handler
	mu   sync.Mutex
	n    int
}

func (c *countingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
	c.next.ServeHTTP(w, r)
}

func (c *countingHandler) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func TestMeasuredSpeedIsTheSetSpeed(t *testing.T) {
	// The bench reads the reply in the goroutine that writes it, and the
	// fake engine and the bench read one manual clock, so the measured
	// speeds are the set speeds up to rounding to nanoseconds. The five
	// percent bound is the acceptance of the issue, not a timing margin. The
	// test reads no wall clock.
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h := engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, clock)
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	ended := waitEnded(t, s, run.ID)
	if ended.State != apitypes.BenchDone {
		t.Fatalf("state = %q, want done (failure %+v)", ended.State, ended.Failure)
	}
	within := func(name string, got *float64, want float64) {
		t.Helper()
		if got == nil {
			t.Errorf("%s is nil, want about %v", name, want)
			return
		}
		if math.Abs(*got-want)/want > 0.05 {
			t.Errorf("%s = %v, want %v within five percent", name, *got, want)
		}
	}
	check := func(name string, sample apitypes.BenchSample) {
		t.Helper()
		if sample.OutputTokens < 2 {
			t.Errorf("%s has %d output tokens, want at least 2", name, sample.OutputTokens)
		}
		within(name+" decode", sample.DecodeTokensPerSecond, 25)
		within(name+" prompt", sample.PromptTokensPerSecond, 500)
	}
	if ended.Warmup == nil {
		t.Fatal("the warm-up is missing")
	}
	check("warm-up", *ended.Warmup)
	for _, c := range ended.Cases {
		if len(c.Samples) != 3 {
			t.Fatalf("case %s has %d samples, want 3", c.ID, len(c.Samples))
		}
		for _, sample := range c.Samples {
			check(c.ID, sample)
		}
		within(c.ID+" median decode", c.Median.DecodeTokensPerSecond, 25)
	}
}

func TestResultHoldsWhatRepeatsIt(t *testing.T) {
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h := engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, clock)
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitEnded(t, s, run.ID)

	var got apitypes.BenchRun
	if err := store.ReadJSON(filepath.Join(s.dir, run.ID+".json"), &got); err != nil {
		t.Fatalf("read the file: %v", err)
	}
	if got.Suite != Suite {
		t.Errorf("suite = %q, want %q", got.Suite, Suite)
	}
	if want := (apitypes.BenchSettings{Temperature: 0, Runs: 3, WarmupRuns: 1}); got.Settings != want {
		t.Errorf("settings = %+v, want %+v", got.Settings, want)
	}
	if !reflect.DeepEqual(got.Target, exampleTarget()) {
		t.Errorf("target = %+v, want %+v", got.Target, exampleTarget())
	}
	wantMachine := apitypes.BenchMachine{Maker: "Example Maker", Product: "Example Laptop 14", GPU: "Example GPU",
		DriverVersion: "600.01", GPUMemoryShareBytes: 64 << 30, OS: "windows", Arch: "arm64",
		WSL2: boolPtr(false), RAMBytes: 32 << 30, MemoryKind: apitypes.MachineMemoryUnified}
	if !reflect.DeepEqual(got.Machine, wantMachine) {
		t.Errorf("machine = %+v, want %+v", got.Machine, wantMachine)
	}
	if got.StartedAt.IsZero() || got.EndedAt == nil {
		t.Errorf("started %v, ended %v: want both set", got.StartedAt, got.EndedAt)
	}
	if got.Warmup == nil {
		t.Error("the warm-up is missing from the file")
	}
	wantIDs := []string{"conversation", "structured", "prose", "prompt-500", "prompt-2000"}
	wantMax := []int{256, 256, 256, 16, 16}
	wantWords := []int{0, 0, 0, 500, 2000}
	if len(got.Cases) != len(wantIDs) {
		t.Fatalf("cases = %d, want %d", len(got.Cases), len(wantIDs))
	}
	for i, c := range got.Cases {
		if c.ID != wantIDs[i] || c.MaxTokens != wantMax[i] || c.PromptWords != wantWords[i] {
			t.Errorf("case %d = %s max %d words %d, want %s max %d words %d", i,
				c.ID, c.MaxTokens, c.PromptWords, wantIDs[i], wantMax[i], wantWords[i])
		}
		if len(c.Samples) != 3 {
			t.Errorf("case %s has %d samples, want 3", c.ID, len(c.Samples))
		}
	}
}

func TestResultKeepsNoReplyTextAndNoFirmware(t *testing.T) {
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h := engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, clock)
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitEnded(t, s, run.ID)
	data, err := os.ReadFile(filepath.Join(s.dir, run.ID+".json"))
	if err != nil {
		t.Fatalf("read the file: %v", err)
	}
	if strings.Contains(string(data), "9.8.7-example") {
		t.Error("the file holds the firmware version")
	}
	reply := fake.NewReply(conversationText, generationTokens)
	if len(reply.Tokens) < 10 {
		t.Fatalf("the reply has %d tokens, want at least 10", len(reply.Tokens))
	}
	mid := len(reply.Tokens) / 2
	text := strings.Join(reply.Tokens[mid:mid+5], "")
	if strings.Contains(string(data), text) {
		t.Errorf("the file holds reply text %q", text)
	}
}

func boolPtr(v bool) *bool { return &v }

// TestARunRecordsTheSystem reads the machine of a run from its file and from
// the summary of List. Every case uses invented names and sizes.
func TestARunRecordsTheSystem(t *testing.T) {
	gpu := &apitypes.MachineGPU{Name: "Example GPU 16", DriverVersion: "600.01", MemoryShareBytes: 16 << 30}
	linux := func(kernel string, wsl2 bool) *apitypes.MachineLinux {
		return &apitypes.MachineLinux{Distribution: "Example Distro", Version: "9.1", Kernel: kernel, WSL2: wsl2}
	}
	gpuPart := apitypes.BenchMachine{GPU: "Example GPU 16", DriverVersion: "600.01", GPUMemoryShareBytes: 16 << 30}
	earlier := time.Date(2025, 12, 31, 23, 0, 0, 0, time.UTC)
	with := func(m apitypes.BenchMachine, change func(*apitypes.BenchMachine)) apitypes.BenchMachine {
		change(&m)
		return m
	}
	cases := []struct {
		name    string
		profile apitypes.MachineProfile
		err     error
		want    apitypes.BenchMachine
	}{
		{
			name: "Linux native",
			profile: apitypes.MachineProfile{OS: apitypes.MachineOSLinux, Architecture: "amd64",
				MemoryKind: apitypes.MachineMemoryDiscrete, Linux: linux("6.8.0", false), GPU: gpu,
				Memory: &apitypes.MachineMemory{VisibleBytes: 32 << 30}},
			want: with(gpuPart, func(m *apitypes.BenchMachine) {
				m.OS, m.Arch, m.WSL2, m.RAMBytes, m.MemoryKind = "linux", "amd64", boolPtr(false), 32<<30, apitypes.MachineMemoryDiscrete
			}),
		},
		{
			name: "Linux under WSL2",
			profile: apitypes.MachineProfile{OS: apitypes.MachineOSLinux, Architecture: "amd64",
				MemoryKind: apitypes.MachineMemoryDiscrete, Linux: linux("5.15.167.4", true), GPU: gpu,
				Memory: &apitypes.MachineMemory{VisibleBytes: 8 << 30}},
			want: with(gpuPart, func(m *apitypes.BenchMachine) {
				m.OS, m.Arch, m.WSL2, m.RAMBytes, m.MemoryKind = "linux", "amd64", boolPtr(true), 8<<30, apitypes.MachineMemoryDiscrete
			}),
		},
		{
			name: "Windows on Arm",
			profile: apitypes.MachineProfile{OS: apitypes.MachineOSWindows, Architecture: "arm64",
				MemoryKind: apitypes.MachineMemoryUnified, GPU: gpu, Memory: &apitypes.MachineMemory{VisibleBytes: 32 << 30}},
			want: with(gpuPart, func(m *apitypes.BenchMachine) {
				m.OS, m.Arch, m.WSL2, m.RAMBytes, m.MemoryKind = "windows", "arm64", boolPtr(false), 32<<30, apitypes.MachineMemoryUnified
			}),
		},
		{
			// The driver can be updated between the two reads, so the run holds no version.
			name: "GPU facts of an earlier read",
			profile: apitypes.MachineProfile{OS: apitypes.MachineOSWindows, Architecture: "arm64",
				MemoryKind: apitypes.MachineMemoryUnified, GPU: gpu, DevicesReadAt: &earlier,
				Memory: &apitypes.MachineMemory{VisibleBytes: 32 << 30}},
			want: with(gpuPart, func(m *apitypes.BenchMachine) {
				m.DriverVersion = ""
				m.OS, m.Arch, m.WSL2, m.RAMBytes, m.MemoryKind = "windows", "arm64", boolPtr(false), 32<<30, apitypes.MachineMemoryUnified
			}),
		},
		{
			// A Linux kernel that was not read gives no WSL2 mark, not a false one.
			name: "Linux with no kernel release",
			profile: apitypes.MachineProfile{OS: apitypes.MachineOSLinux, Architecture: "amd64",
				MemoryKind: apitypes.MachineMemoryDiscrete, Linux: linux("", false), GPU: gpu,
				Memory: &apitypes.MachineMemory{VisibleBytes: 32 << 30}},
			want: with(gpuPart, func(m *apitypes.BenchMachine) {
				m.OS, m.Arch, m.RAMBytes, m.MemoryKind = "linux", "amd64", 32<<30, apitypes.MachineMemoryDiscrete
			}),
		},
		{
			// No memory part: the RAM is left out, not recorded as 0.
			name: "no memory part",
			profile: apitypes.MachineProfile{OS: apitypes.MachineOSWindows, Architecture: "arm64",
				MemoryKind: apitypes.MachineMemoryUnified, GPU: gpu},
			want: with(gpuPart, func(m *apitypes.BenchMachine) {
				m.OS, m.Arch, m.WSL2, m.MemoryKind = "windows", "arm64", boolPtr(false), apitypes.MachineMemoryUnified
			}),
		},
		{
			// A profile that cannot be read gives none of the five fields.
			name: "profile error",
			err:  errors.New("example read failure"),
			want: apitypes.BenchMachine{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			h := engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})
			s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, clock,
				func(o *Options) { o.Runs = 1 })
			s.machine = stubMachine{profile: tc.profile, err: tc.err}
			run, err := s.Start(context.Background())
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			waitEnded(t, s, run.ID)

			var got apitypes.BenchRun
			if err := store.ReadJSON(filepath.Join(s.dir, run.ID+".json"), &got); err != nil {
				t.Fatalf("read the file: %v", err)
			}
			if !reflect.DeepEqual(got.Machine, tc.want) {
				t.Errorf("file machine = %+v, want %+v", got.Machine, tc.want)
			}
			list, err := s.List(context.Background())
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(list.Results) != 1 || !reflect.DeepEqual(list.Results[0].Machine, tc.want) {
				t.Errorf("summary machine = %+v, want %+v", list.Results, tc.want)
			}
		})
	}
}

// TestARunLeavesOutTheLinuxText checks that the file of a run holds none of
// the distribution and the kernel text of its profile.
func TestARunLeavesOutTheLinuxText(t *testing.T) {
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h := engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, clock,
		func(o *Options) { o.Runs = 1 })
	s.machine = stubMachine{profile: apitypes.MachineProfile{
		OS: apitypes.MachineOSLinux, Architecture: "amd64", MemoryKind: apitypes.MachineMemoryDiscrete,
		Linux: &apitypes.MachineLinux{Distribution: "Example Distro", Version: "9.1", Kernel: "6.9.1"},
	}}
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitEnded(t, s, run.ID)
	data, err := os.ReadFile(filepath.Join(s.dir, run.ID+".json"))
	if err != nil {
		t.Fatalf("read the file: %v", err)
	}
	for _, text := range []string{"Example Distro", "6.9.1"} {
		if strings.Contains(string(data), text) {
			t.Errorf("the file holds %q", text)
		}
	}
}

func TestCancelStopsTheRunningRequest(t *testing.T) {
	h, started, ended := blockingHandler()
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, nil)
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the request did not reach the handler")
	}
	got, err := s.Cancel(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	select {
	case <-ended:
	default:
		t.Error("the request was still running after Cancel returned")
	}
	if got.State != apitypes.BenchCancelled || got.Failure == nil || got.Failure.Code != apitypes.BenchFailureCancelled {
		t.Errorf("run = state %q failure %+v, want cancelled", got.State, got.Failure)
	}
	if _, err := os.Stat(filepath.Join(s.dir, run.ID+".json")); err != nil {
		t.Errorf("the file was not written: %v", err)
	}
	list, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Running != nil || len(list.Results) != 1 {
		t.Errorf("list = running %v, %d results; want no running run and one result", list.Running, len(list.Results))
	}
}

func TestStartWithoutALoadedModelIsRefused(t *testing.T) {
	counter := &countingHandler{next: engineHandler(t, fake.Config{Clock: fake.NewManualClock(time.Unix(0, 0))})}
	s := newService(t, counter, &fakeInstances{ready: false}, nil)
	_, err := s.Start(context.Background())
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeNoModelLoaded {
		t.Fatalf("Start error = %v, want code %s", err, apitypes.CodeNoModelLoaded)
	}
	if counter.count() != 0 {
		t.Errorf("the engine received %d requests, want none", counter.count())
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatalf("read the folder: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("the folder holds %d files, want none", len(entries))
	}
}

func TestSecondStartIsRefusedWhileOneRuns(t *testing.T) {
	h, started, _ := blockingHandler()
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, nil)
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the request did not reach the handler")
	}
	_, err = s.Start(context.Background())
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeBenchBusy {
		t.Fatalf("second Start error = %v, want code %s", err, apitypes.CodeBenchBusy)
	}
	if _, err := s.Cancel(context.Background(), run.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
}

func TestRunStopsWhenTheModelChanges(t *testing.T) {
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	counter := &countingHandler{next: engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})}
	s := newService(t, counter, &fakeInstances{ready: true, target: exampleTarget(), changeAt: 3}, clock)
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	ended := waitEnded(t, s, run.ID)
	if ended.State != apitypes.BenchFailed || ended.Failure == nil || ended.Failure.Code != apitypes.BenchFailureModelChanged {
		t.Errorf("run = state %q failure %+v, want failed with %s", ended.State, ended.Failure, apitypes.BenchFailureModelChanged)
	}
	if counter.count() != 2 {
		t.Errorf("the engine received %d requests, want 2", counter.count())
	}
}

func TestRunFailsWhenTheEngineAnswersAnError(t *testing.T) {
	failing := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":{"message":"No model is loaded."}}`)
	})
	s := newService(t, failing, &fakeInstances{ready: true, target: exampleTarget()}, nil)
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	ended := waitEnded(t, s, run.ID)
	if ended.State != apitypes.BenchFailed || ended.Failure == nil || ended.Failure.Code != apitypes.BenchFailureRequest {
		t.Fatalf("run = state %q failure %+v, want failed with %s", ended.State, ended.Failure, apitypes.BenchFailureRequest)
	}
	if !strings.Contains(ended.Failure.Message, "503") {
		t.Errorf("message %q does not hold the status 503", ended.Failure.Message)
	}
}

func TestCancelOfAnEndedRunIsRefused(t *testing.T) {
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h := engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, clock, func(o *Options) { o.Runs = 1 })
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitEnded(t, s, run.ID)

	_, err = s.Cancel(context.Background(), run.ID)
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeBenchNotRunning {
		t.Errorf("Cancel of an ended run = %v, want code %s", err, apitypes.CodeBenchNotRunning)
	}
	_, err = s.Cancel(context.Background(), "b-20990101-000000-00000000")
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeBenchNotFound {
		t.Errorf("Cancel of an unknown run = %v, want code %s", err, apitypes.CodeBenchNotFound)
	}
}

// A run that is held and already saved under the same ID is listed once, as
// the running run, and not among the results.
func TestListShowsAHeldRunOnceAsRunning(t *testing.T) {
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	s := newService(t, engineHandler(t, fake.Config{Clock: clock}), &fakeInstances{ready: true, target: exampleTarget()}, clock)
	run := apitypes.BenchRun{ID: "b-20260101-000000-0a0b0c0d", State: apitypes.BenchDone,
		StartedAt: clock.Now(), Target: exampleTarget(), Cases: []apitypes.BenchCaseResult{}}
	if err := s.save(run); err != nil {
		t.Fatalf("save: %v", err)
	}
	// Hold the run as the service does between the end and the clearing of cur.
	done := make(chan struct{})
	close(done)
	s.mu.Lock()
	s.cur = &active{run: run, cancel: func() {}, done: done}
	s.mu.Unlock()
	t.Cleanup(func() {
		s.mu.Lock()
		s.cur = nil
		s.mu.Unlock()
	})

	list, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Running == nil || list.Running.ID != run.ID {
		t.Fatalf("running = %+v, want the held run %s", list.Running, run.ID)
	}
	if len(list.Results) != 0 {
		t.Errorf("results = %d, want the held run left out", len(list.Results))
	}
}

func TestCloseCancelsTheRunAndRefusesNewStarts(t *testing.T) {
	h, started, _ := blockingHandler()
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, nil)
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the request did not reach the handler")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	saved, err := s.Get(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if saved.State != apitypes.BenchCancelled {
		t.Errorf("state = %q, want cancelled", saved.State)
	}
	_, err = s.Start(context.Background())
	var coded *Error
	if err == nil || errors.As(err, &coded) {
		t.Errorf("Start after Close = %v, want a plain error", err)
	}
}

// TestStartStoresTheLoadTimeWithTheRun checks that a run keeps the load time
// of its instance after it ends, so a later report can show it.
func TestStartStoresTheLoadTimeWithTheRun(t *testing.T) {
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h := engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})
	target := exampleTarget()
	load := 12.5
	target.LoadSeconds = &load
	s := newService(t, h, &fakeInstances{ready: true, target: target}, clock, func(o *Options) { o.Runs = 1 })
	run, err := s.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if run.Target.LoadSeconds == nil || *run.Target.LoadSeconds != 12.5 {
		t.Fatalf("the started run has LoadSeconds %v, want 12.5", run.Target.LoadSeconds)
	}
	ended := waitEnded(t, s, run.ID)
	if ended.State != apitypes.BenchDone {
		t.Fatalf("state = %q, want done (failure %+v)", ended.State, ended.Failure)
	}
	if ended.Target.LoadSeconds == nil || *ended.Target.LoadSeconds != 12.5 {
		t.Errorf("the ended run has LoadSeconds %v, want 12.5", ended.Target.LoadSeconds)
	}
}

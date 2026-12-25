package fleet

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/catalog"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/proc"
)

const (
	fitGiBTest = int64(1) << 30
	// fitModelName is the model of the fit tests. Its facts are invented.
	fitModelName = "demo-tarragon-7b"
)

// fitAdapter is an engine adapter for the fit tests. It answers with the ID
// and the schema of the test. A test fails when the fit route probes a copy,
// reads its capabilities or plans a load, because the route may do none of them.
type fitAdapter struct {
	engine.Engine
	t      *testing.T
	id     engine.ID
	schema engine.Schema
}

func (a fitAdapter) ID() engine.ID            { return a.id }
func (a fitAdapter) Name() string             { return "Test engine" }
func (a fitAdapter) Formats() []engine.Format { return []engine.Format{engine.FormatGGUF} }

func (a fitAdapter) Schema(engine.Capabilities) engine.Schema { return a.schema }

func (a fitAdapter) Probe(context.Context, string) (engine.Installation, error) {
	a.t.Error("the fit route probed a copy")
	return engine.Installation{}, errors.New("probe")
}

func (a fitAdapter) Capabilities(context.Context, engine.Installation) (engine.Capabilities, error) {
	a.t.Error("the fit route read the capabilities of a copy")
	return engine.Capabilities{}, errors.New("capabilities")
}

func (a fitAdapter) Plan(context.Context, engine.LaunchRequest) (engine.LaunchPlan, error) {
	a.t.Error("the fit route planned a load")
	return engine.LaunchPlan{}, errors.New("plan")
}

// fitEntry returns a model of the fit tests. Its facts are invented: a model
// of 4 GiB with 32 layers and 8 KV heads of 128 dimensions.
func fitEntry(id engine.ID, name string) ModelEntry {
	return ModelEntry{
		Engine:    id,
		Ref:       engine.ModelRef{ID: name, Name: name, Format: engine.FormatGGUF, ContextLength: 32768},
		Title:     "Test model",
		SizeBytes: 4 * fitGiBTest,
		Fit: fit.Model{
			Format:        string(engine.FormatGGUF),
			SizeBytes:     4 * fitGiBTest,
			OnDisk:        true,
			Quant:         "Q4_K_M",
			ContextTokens: 32768,
			Geometry:      fit.Geometry{Layers: 32, KVLayers: 32, KVHeads: 8, KeyDim: 128, ValueDim: 128},
		},
	}
}

// testInstalls holds one copy for each engine. A test fails when the fit route
// searches for a copy. Kept says which engines hold a copy that is kept.
type testInstalls struct {
	t    *testing.T
	kept map[engine.ID]Install
}

func (s *testInstalls) Installation(context.Context, engine.ID) (engine.Installation, engine.Capabilities, error) {
	s.t.Error("the fit route searched for a copy")
	return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("search: %w", ErrNotInstalled)
}

func (s *testInstalls) Kept(id engine.ID) (Install, bool) {
	in, ok := s.kept[id]
	return in, ok
}

// keptCopy returns an installs with one kept copy of the engine.
func keptCopy(t *testing.T, id engine.ID) *testInstalls {
	t.Helper()
	return &testInstalls{t: t, kept: map[engine.ID]Install{
		id: {Installation: engine.Installation{Engine: id}, Capabilities: engine.NewCapabilities(nil, nil, nil)},
	}}
}

// failingProcs fails a test that starts or stops a process.
type failingProcs struct{ t *testing.T }

func (p failingProcs) Start(context.Context, proc.Spec) (proc.Identity, error) {
	p.t.Error("the fit route started a process")
	return proc.Identity{}, errors.New("start")
}

func (p failingProcs) Stop(context.Context, proc.Identity, proc.StopOptions) error {
	p.t.Error("the fit route stopped a process")
	return errors.New("stop")
}

func (p failingProcs) Wait(context.Context, proc.Identity) (int, bool, error) {
	return 0, false, errors.New("wait")
}

func (p failingProcs) Alive(proc.Identity) bool { return false }

func (p failingProcs) Processes() ([]proc.Info, error) { return nil, nil }

// fitSample returns a vitals sample of the test machine: 16 GiB of GPU share,
// 32 GiB of Windows RAM, 20 GiB free, 10 GiB committed of a 64 GiB limit, so the
// page file is above the share. The home disk and the models disk each have
// 400 GiB free. A zero argument leaves its reading nil.
func fitSample(at time.Time, gpuShare int64) apitypes.Vitals {
	v := apitypes.Vitals{At: at}
	v.GPU.MemoryTotalBytes = ptrInt(gpuShare)
	v.Memory.TotalBytes = ptrInt(32 * fitGiBTest)
	v.Memory.AvailableBytes = ptrInt(20 * fitGiBTest)
	v.Memory.CommitChargeBytes = ptrInt(10 * fitGiBTest)
	v.Memory.CommitLimitBytes = ptrInt(64 * fitGiBTest)
	v.Disks = []apitypes.VitalsDisk{
		{Role: apitypes.MachineFolderHome, FreeBytes: ptrInt(400 * fitGiBTest)},
		{Role: apitypes.MachineFolderModels, FreeBytes: ptrInt(400 * fitGiBTest)},
	}
	return v
}

func ptrInt(v int64) *int64 { return &v }

// fitInstalls is what the fit tests give the fleet as its copies: a copy that
// the route may read without a search.
type fitInstalls interface {
	Installs
	KeptInstalls
}

// fitHarness builds a fleet for the fit tests. It holds one adapter for each
// engine ID, the models and the copies that the test names, the coefficients of
// the fit model and a sample list that the test fills. It returns the harness
// and a pointer to the samples.
func fitHarness(t *testing.T, ids []engine.ID, models []ModelEntry, installs fitInstalls, changes ...func(*Deps)) (*harness, *[]apitypes.Vitals) {
	t.Helper()
	coef, err := catalog.FitCoefficients()
	if err != nil {
		t.Fatalf("load the fit coefficients: %v", err)
	}
	adapters := make([]engine.Engine, 0, len(ids))
	for _, id := range ids {
		schema, _ := realSchemaOf(t, id)
		adapters = append(adapters, fitAdapter{t: t, id: id, schema: schema})
	}
	src, err := NewStaticModels(models)
	if err != nil {
		t.Fatalf("build the model source: %v", err)
	}
	samples := &[]apitypes.Vitals{}
	h := newHarness(t, func(d *Deps) {
		d.Engines = mustRegistry(t, adapters...)
		d.Models = src
		d.Installs = installs
		d.FitCoefficients = &coef
		d.Samples = func() []apitypes.Vitals { return append([]apitypes.Vitals(nil), (*samples)...) }
		d.Procs = failingProcs{t: t}
		for _, change := range changes {
			change(d)
		}
	})
	return h, samples
}

// addInstance puts an instance of the given state into the fleet's list, the
// way a start does, and returns it. The stop time may be nil.
func (h *harness) addInstance(id string, state apitypes.InstanceState, stopped *time.Time) {
	h.t.Helper()
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	h.m.list = append([]*instance{{id: id, snap: apitypes.Instance{ID: id, State: state, StoppedAt: stopped}}}, h.m.list...)
}

// setInstance changes the state of an instance in the fleet's list.
func (h *harness) setInstance(id string, state apitypes.InstanceState, stopped *time.Time) {
	h.t.Helper()
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	in := h.m.findLocked(id)
	if in == nil {
		h.t.Fatalf("no instance %s", id)
	}
	in.snap.State = state
	in.snap.StoppedAt = stopped
}

// labelOf returns the label or the reason of one model in the list.
func labelOf(t *testing.T, list apitypes.FitListResponse, model string) (string, string) {
	t.Helper()
	for _, e := range list.Models {
		if e.Model != model {
			continue
		}
		if e.Label != nil {
			return string(*e.Label), ""
		}
		return "", string(*e.Unavailable)
	}
	t.Fatalf("the list has no model %s", model)
	return "", ""
}

// TestFitListLabelsAModelOnAnIdleMachine checks the labels of an idle machine:
// a small model fits, and the basis is current.
func TestFitListLabelsAModelOnAnIdleMachine(t *testing.T) {
	entry := fitEntry(engine.LlamaCpp, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.LlamaCpp}, []ModelEntry{entry}, keptCopy(t, engine.LlamaCpp))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	list, err := h.m.FitList(t.Context())
	if err != nil {
		t.Fatalf("FitList: %v", err)
	}
	if label, reason := labelOf(t, list, fitModelName); label != "fits" {
		t.Errorf("label = %q (%q), want fits", label, reason)
	}
	if list.Basis == nil || *list.Basis != apitypes.FitBasisCurrent {
		t.Errorf("basis = %v, want current", list.Basis)
	}
}

// TestFitOnLinuxShowsNoPageFileStep checks that a Basalt load on a Linux sample
// never shows the larger page file step, and that its verdict holds no commit
// limit, because Linux enforces none here.
func TestFitOnLinuxShowsNoPageFileStep(t *testing.T) {
	_, entry := basaltPackPair("demo-pack-linux", "NVFP4", 20*fitGiBTest, 8192,
		fit.Geometry{Layers: 40, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256})
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	s := fitSample(h.clock.Now(), 16*fitGiBTest)
	s.Memory.System = apitypes.MemorySystemLinux
	s.Memory.CommitChargeBytes = nil
	s.Memory.CommitLimitBytes = nil
	*samples = append(*samples, s)

	answer, err := h.m.Fit(t.Context(), entry.Ref.ID, nil)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	if answer.Verdict == nil {
		t.Fatalf("no verdict: %v", answer.Unavailable)
	}
	if answer.Shown != nil && answer.Shown.NextStep != nil && *answer.Shown.NextStep == apitypes.FitNextStepLargerPageFile {
		t.Errorf("shown step %q on Linux", *answer.Shown.NextStep)
	}
	for _, l := range answer.Verdict.Limits {
		if l.Code == apitypes.FitLimitCommit {
			t.Errorf("commit limit listed on Linux with no commit limit")
		}
	}
}

// TestFitCommitLimitBindsOnLinux checks the step of an enforced commit limit that
// binds. The load keeps its weights in RAM, so the commit sum is over. Windows
// shows the larger page file. Linux shows the free RAM step, because the page
// file is a Windows setting.
func TestFitCommitLimitBindsOnLinux(t *testing.T) {
	for _, tc := range []struct {
		name string
		sys  apitypes.MemorySystem
		want apitypes.FitNextStep
	}{
		{"Windows", "", apitypes.FitNextStepLargerPageFile},
		{"Linux", apitypes.MemorySystemLinux, apitypes.FitNextStepFreeRAM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := fitEntry(engine.LlamaCpp, fitModelName)
			entry.SizeBytes = 8 * fitGiBTest
			entry.Fit.SizeBytes = 8 * fitGiBTest
			h, samples := fitHarness(t, []engine.ID{engine.LlamaCpp}, []ModelEntry{entry}, keptCopy(t, engine.LlamaCpp))
			s := fitSample(h.clock.Now(), 16*fitGiBTest)
			s.Memory.System = tc.sys
			s.Memory.CommitLimitBytes = ptrInt(8000 << 20)
			s.Memory.CommitChargeBytes = ptrInt(5000 << 20)
			*samples = append(*samples, s)
			answer, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"load-mode": "none", "n-gpu-layers": 0})
			if err != nil {
				t.Fatalf("Fit: %v", err)
			}
			if answer.Shown == nil || answer.Shown.NextStep == nil {
				t.Fatalf("no step shown: %+v", answer.Shown)
			}
			if got := *answer.Shown.NextStep; got != tc.want {
				t.Errorf("step %q, want %q", got, tc.want)
			}
		})
	}
}

// listOf returns the list of the fit route, and fails the test on an error.
func listOf(t *testing.T, h *harness) apitypes.FitListResponse {
	t.Helper()
	list, err := h.m.FitList(t.Context())
	if err != nil {
		t.Fatalf("FitList: %v", err)
	}
	return list
}

// TestFitKeptReadingLifecycle checks the rule of the readings. A start keeps the
// reading of its moment. While the instance runs, the labels use that reading
// (before_load), whatever the samples say now. After the instance ends, the
// labels use the window after its end (current). The kept reading stays for
// fitHoldAfterEnd after the end, so a quick start can use it, and then it is
// gone.
func TestFitKeptReadingLifecycle(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	t0 := h.clock.Now()
	*samples = append(*samples, fitSample(t0, 16*fitGiBTest))

	idle := listOf(t, h)
	idleLabel, _ := labelOf(t, idle, fitModelName)
	if idle.Basis == nil || *idle.Basis != apitypes.FitBasisCurrent {
		t.Fatalf("idle basis = %v, want current", idle.Basis)
	}

	// A start holds the place while it keeps the reading, then its instance
	// takes over from the place.
	h.m.mu.Lock()
	h.m.reserved = true
	h.m.mu.Unlock()
	h.m.keepFitReading("")
	h.addInstance("i-kept", apitypes.InstanceReady, nil)
	h.m.mu.Lock()
	h.m.reserved = false
	h.m.mu.Unlock()

	low := fitSample(t0.Add(time.Second), 16*fitGiBTest)
	*low.Memory.AvailableBytes = 1 * fitGiBTest
	*samples = append(*samples, low)
	running := listOf(t, h)
	if running.Basis == nil || *running.Basis != apitypes.FitBasisBeforeLoad {
		t.Fatalf("running basis = %v, want before_load", running.Basis)
	}
	if label, _ := labelOf(t, running, fitModelName); label != idleLabel {
		t.Errorf("running label = %q, want the label before the start, %q", label, idleLabel)
	}

	h.clock.moveTo(t0.Add(2*time.Second), false)
	stopped := t0.Add(2 * time.Second)
	h.setInstance("i-kept", apitypes.InstanceStopped, &stopped)
	after := listOf(t, h)
	if after.Basis == nil || *after.Basis != apitypes.FitBasisCurrent {
		t.Errorf("basis after the instance ended = %v, want current", after.Basis)
	}
	if label, reason := labelOf(t, after, fitModelName); label != "" || reason != "machine_settling" {
		t.Errorf("after the end with no sample since = %q (%q), want machine_settling", label, reason)
	}
	h.m.mu.Lock()
	kept := h.m.fitKept
	h.m.mu.Unlock()
	if kept == nil {
		t.Error("the kept reading is gone right after the last instance ended, want it kept for a quick start")
	}
	h.clock.moveTo(stopped.Add(fitHoldAfterEnd), false)
	listOf(t, h)
	h.m.mu.Lock()
	kept = h.m.fitKept
	h.m.mu.Unlock()
	if kept != nil {
		t.Errorf("the kept reading is still there %v after the last instance ended: %+v", fitHoldAfterEnd, *kept)
	}
}

// TestFitWindowLeavesOutTheSettlingTime checks that the window of an idle
// machine leaves out the samples of the first fitSettle after an instance ends,
// for a stop and for a failure. A sample of the engine that is still in memory
// is never in the reading.
func TestFitWindowLeavesOutTheSettlingTime(t *testing.T) {
	cases := []struct {
		state  apitypes.InstanceState
		age    time.Duration
		usable bool
	}{
		{apitypes.InstanceStopped, 0, false},
		{apitypes.InstanceStopped, 5 * time.Second, false},
		{apitypes.InstanceStopped, fitSettle, true},
		{apitypes.InstanceFailed, 0, false},
		{apitypes.InstanceFailed, 5 * time.Second, false},
		{apitypes.InstanceFailed, fitSettle, true},
	}
	for _, tc := range cases {
		t.Run(string(tc.state)+tc.age.String(), func(t *testing.T) {
			entry := fitEntry(engine.Basalt, fitModelName)
			h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
			ended := h.clock.Now()
			h.addInstance("i-ended", tc.state, &ended)
			*samples = append(*samples, engineSample(ended))
			h.clock.moveTo(ended.Add(tc.age), false)
			*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))

			machine, ok := h.m.idleReading(ended)
			if ok != tc.usable {
				t.Fatalf("idleReading reports %v, want %v", ok, tc.usable)
			}
			list := listOf(t, h)
			label, reason := labelOf(t, list, fitModelName)
			if !tc.usable {
				if reason != "machine_settling" || list.Basis == nil || *list.Basis != apitypes.FitBasisCurrent {
					t.Errorf("the label is %q (%q) with basis %v, want machine_settling with current", label, reason, list.Basis)
				}
				return
			}
			if *machine.CommitChargeBytes != 10*fitGiBTest {
				t.Errorf("the committed memory is %d, want the 10 GiB of the fresh sample", *machine.CommitChargeBytes)
			}
			if label == "" {
				t.Errorf("the label is empty, reason %q, want a label", reason)
			}
		})
	}
}

// TestFitNoUsableSampleAndNoEarlierReading checks that a start with no usable
// sample and no reading from before the load keeps none. The labels then say
// no_idle_reading, as after a daemon restart.
func TestFitNoUsableSampleAndNoEarlierReading(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	now := h.clock.Now()
	h.addInstance("i-ended", apitypes.InstanceStopped, &now)
	*samples = append(*samples, engineSample(now))
	h.clock.moveTo(now.Add(time.Second), false)
	h.m.keepFitReading("")
	h.addInstance("i-next", apitypes.InstanceReady, nil)

	if h.keptNow() != nil {
		t.Error("the start kept a reading with no usable sample and no earlier reading")
	}
	list := listOf(t, h)
	if label, reason := labelOf(t, list, fitModelName); label != "" || reason != "no_idle_reading" {
		t.Errorf("the label is %q (%q), want no_idle_reading", label, reason)
	}
	if list.Basis != nil {
		t.Errorf("the basis is %v, want none", *list.Basis)
	}
}

// TestFitStartKeepsTheReading checks that a start keeps the reading of its
// moment, with the fake engine that the harness runs.
func TestFitStartKeepsTheReading(t *testing.T) {
	var h *harness
	h = newHarness(t, func(d *Deps) {
		d.Samples = func() []apitypes.Vitals { return []apitypes.Vitals{fitSample(h.clock.Now(), 16*fitGiBTest)} }
	})
	h.start(nil)
	h.m.mu.Lock()
	kept := h.m.fitKept
	h.m.mu.Unlock()
	if kept == nil || kept.GPUShareBytes != 16*fitGiBTest {
		t.Fatalf("the start kept %+v, want the 16 GiB reading", kept)
	}
}

// TestFitNoIdleReading checks that an instance with no kept reading gives no
// label to any model, and that the basis is not given.
func TestFitNoIdleReading(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	h.addInstance("i-adopted", apitypes.InstanceReady, nil)
	list := listOf(t, h)
	if label, reason := labelOf(t, list, fitModelName); label != "" || reason != "no_idle_reading" {
		t.Errorf("label = %q (%q), want no_idle_reading", label, reason)
	}
	if list.Basis != nil {
		t.Errorf("basis = %v, want none", *list.Basis)
	}
	_, err := h.m.Fit(t.Context(), fitModelName, nil)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	answer, _ := h.m.Fit(t.Context(), fitModelName, nil)
	if answer.Unavailable == nil || *answer.Unavailable != apitypes.FitUnavailableNoIdleReading {
		t.Errorf("answer = %+v, want no_idle_reading", answer)
	}
}

// TestFitPrepJobGivesNoLabel checks that a prep job that runs or is reserved
// gives no label.
func TestFitPrepJobGivesNoLabel(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	h.m.SetPrepCheck(func() (bool, string) { return true, "job-1" })
	list := listOf(t, h)
	if label, reason := labelOf(t, list, fitModelName); label != "" || reason != "prep_running" {
		t.Errorf("label = %q (%q), want prep_running", label, reason)
	}
	answer, err := h.m.Fit(t.Context(), fitModelName, nil)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	if answer.Unavailable == nil || *answer.Unavailable != apitypes.FitUnavailablePrepRunning || answer.Basis != nil {
		t.Errorf("answer = %+v, want prep_running with no basis", answer)
	}
}

// TestFitStaleSamplerIsSettling checks that a newest sample older than ten
// seconds gives machine_settling, with the basis current.
func TestFitStaleSamplerIsSettling(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	*samples = append(*samples, fitSample(h.clock.Now().Add(-11*time.Second), 16*fitGiBTest))
	list := listOf(t, h)
	if label, reason := labelOf(t, list, fitModelName); label != "" || reason != "machine_settling" {
		t.Errorf("label = %q (%q), want machine_settling", label, reason)
	}
	if list.Basis == nil || *list.Basis != apitypes.FitBasisCurrent {
		t.Errorf("basis = %v, want current", list.Basis)
	}
}

// TestFitNoSampleIsSettling checks that a fleet with no sample gives
// machine_settling for every model.
func TestFitNoSampleIsSettling(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, _ := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	if label, reason := labelOf(t, listOf(t, h), fitModelName); label != "" || reason != "machine_settling" {
		t.Errorf("label = %q (%q), want machine_settling", label, reason)
	}
}

// TestFitListNeverSearchesForACopy checks that a copy that is not kept gives
// engine_not_checked in the list, and that no search runs. The test copies fail
// on a search.
func TestFitListNeverSearchesForACopy(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, &testInstalls{t: t, kept: map[engine.ID]Install{}})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	if label, reason := labelOf(t, listOf(t, h), fitModelName); label != "" || reason != "engine_not_checked" {
		t.Errorf("label = %q (%q), want engine_not_checked", label, reason)
	}
}

// keepAfterSearch keeps no copy until its first search, and then keeps the copy
// that the search found.
type keepAfterSearch struct {
	found bool
}

func (s *keepAfterSearch) Installation(context.Context, engine.ID) (engine.Installation, engine.Capabilities, error) {
	s.found = true
	return engine.Installation{Engine: engine.Basalt}, engine.NewCapabilities(nil, nil, nil), nil
}

func (s *keepAfterSearch) Kept(id engine.ID) (Install, bool) {
	if !s.found {
		return Install{}, false
	}
	return Install{Installation: engine.Installation{Engine: id}, Capabilities: engine.NewCapabilities(nil, nil, nil)}, true
}

// TestFitFindsACopyThatIsNotKept checks that the single-model route searches for
// the copy of its engine when none is kept, and gives a verdict with one search.
func TestFitFindsACopyThatIsNotKept(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	installs := &searchInstalls{}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, installs)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	answer, err := h.m.Fit(t.Context(), fitModelName, nil)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	if installs.searches != 1 {
		t.Errorf("searches = %d, want 1", installs.searches)
	}
	if answer.Verdict == nil {
		t.Errorf("Fit gives no verdict: %+v", answer)
	}
}

// TestFitWithNoUsableCopySaysNotChecked checks that the single-model route gives
// engine_not_checked, and no error, when the search finds no usable copy.
func TestFitWithNoUsableCopySaysNotChecked(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, noCopyInstalls{err: ErrNotInstalled})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	answer, err := h.m.Fit(t.Context(), fitModelName, nil)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	if answer.Unavailable == nil || *answer.Unavailable != apitypes.FitUnavailableEngineNotChecked {
		t.Errorf("answer = %+v, want engine_not_checked", answer)
	}
}

// TestFitListHasALabelAfterOneSearch checks that the list has no label before a
// search, and that it has one after the single-model route found the copy.
func TestFitListHasALabelAfterOneSearch(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, &keepAfterSearch{})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	if label, reason := labelOf(t, listOf(t, h), fitModelName); label != "" || reason != "engine_not_checked" {
		t.Fatalf("before any search the list gives %q (%q), want engine_not_checked", label, reason)
	}
	if _, err := h.m.Fit(t.Context(), fitModelName, nil); err != nil {
		t.Fatalf("Fit: %v", err)
	}
	if label, reason := labelOf(t, listOf(t, h), fitModelName); label == "" {
		t.Errorf("after one search the list has no label (%q)", reason)
	}
}

// TestFitFakeEngineNotModeled checks that the fake engine gives no label.
func TestFitFakeEngineNotModeled(t *testing.T) {
	h := newHarness(t, func(d *Deps) {
		coef, err := catalog.FitCoefficients()
		if err != nil {
			t.Fatalf("load the fit coefficients: %v", err)
		}
		d.FitCoefficients = &coef
	})
	list := listOf(t, h)
	if len(list.Models) == 0 {
		t.Fatal("the demo models are missing")
	}
	for _, e := range list.Models {
		if e.Unavailable == nil || *e.Unavailable != apitypes.FitUnavailableEngineNotModeled {
			t.Errorf("%s: %+v, want engine_not_modeled", e.Model, e)
		}
	}
}

// TestFitUnknownNeverFits checks that a passing input with one fact removed never
// gives fits. The check runs for each modeled engine: no size, no cache shape,
// and no GPU reading.
func TestFitUnknownNeverFits(t *testing.T) {
	cases := []struct {
		name   string
		change func(e *ModelEntry)
		gpu    int64
	}{
		{"size unknown", func(e *ModelEntry) { e.Fit.SizeBytes = 0 }, 16 * fitGiBTest},
		{"cache shape unknown", func(e *ModelEntry) { e.Fit.Geometry = fit.Geometry{} }, 16 * fitGiBTest},
		{"GPU reading missing", func(e *ModelEntry) {}, 0},
	}
	// Basalt holds its RAM tier itself, so a verdict needs a cap on it: the
	// resident budget. The other engines need no launch setting.
	optionsOf := func(id engine.ID) map[string]any {
		if id == engine.Basalt {
			return map[string]any{"resident-budget-gib": 1}
		}
		return nil
	}
	for _, id := range []engine.ID{engine.Basalt, engine.LlamaCpp, engine.VLLM} {
		t.Run(string(id), func(t *testing.T) {
			base := fitEntry(id, fitModelName)
			h, samples := fitHarness(t, []engine.ID{id}, []ModelEntry{base}, keptCopy(t, id))
			*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
			answer, err := h.m.Fit(t.Context(), fitModelName, optionsOf(id))
			if err != nil || answer.Verdict == nil {
				t.Fatalf("the base input: %v, %+v", err, answer)
			}
			if label := answer.Verdict.Label; label != apitypes.FitLabelFits {
				t.Fatalf("the base input gives %q with %v, want fits, so the other cases mean something", label, answer.Verdict.Reasons)
			}
			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					entry := fitEntry(id, fitModelName)
					c.change(&entry)
					h, samples := fitHarness(t, []engine.ID{id}, []ModelEntry{entry}, keptCopy(t, id))
					*samples = append(*samples, fitSample(h.clock.Now(), c.gpu))
					answer, err := h.m.Fit(t.Context(), fitModelName, optionsOf(id))
					if err != nil {
						t.Fatalf("Fit: %v", err)
					}
					if answer.Verdict == nil {
						// No label is also a refusal to say fits.
						if answer.Unavailable == nil {
							t.Fatalf("the answer holds neither a verdict nor a reason: %+v", answer)
						}
						return
					}
					if label := answer.Verdict.Label; label == apitypes.FitLabelFits || label == apitypes.FitLabelStreams {
						t.Errorf("label = %q with %v, want a label that is not fits", label, answer.Verdict.Reasons)
					}
				})
			}
			t.Run("copy not kept", func(t *testing.T) {
				h, samples := fitHarness(t, []engine.ID{id}, []ModelEntry{base}, &testInstalls{t: t, kept: map[engine.ID]Install{}})
				*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
				if label, reason := labelOf(t, listOf(t, h), fitModelName); label != "" || reason != "engine_not_checked" {
					t.Errorf("label = %q (%q), want engine_not_checked", label, reason)
				}
			})
		})
	}
}

// TestFitInvalidOptionValue checks that a value that does not fit its setting
// fails with the code option_value_invalid and names its key.
func TestFitInvalidOptionValue(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	_, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"kv": "no-such-type"})
	coded := wantCode(t, err, apitypes.CodeOptionValueInvalid)
	if coded.Detail["key"] != "kv" {
		t.Errorf("detail = %v, want the key kv", coded.Detail)
	}
}

// TestFitModelNotFound checks that an unknown model gives model_not_found.
func TestFitModelNotFound(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, _ := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	_, err := h.m.Fit(t.Context(), "no-such-model", nil)
	wantCode(t, err, apitypes.CodeModelNotFound)
}

// TestFitContainsAFault checks that a fault of the fit model gives check_failed,
// and that the log holds the model ID and the type of the fault, never an option
// value.
func TestFitContainsAFault(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	h.m.fitEvaluate = func(fit.Input, fit.Coefficients) fit.Verdict { panic("a fault with a value") }
	answer, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"kv": "int8"})
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	if answer.Unavailable == nil || *answer.Unavailable != apitypes.FitUnavailableCheckFailed {
		t.Errorf("answer = %+v, want check_failed", answer)
	}
	logged := h.logs.String()
	if !strings.Contains(logged, fitModelName) || !strings.Contains(logged, "fault=string") {
		t.Errorf("the log = %q, want the model ID and the fault type", logged)
	}
	if strings.Contains(logged, "int8") || strings.Contains(logged, "a fault with a value") {
		t.Errorf("the log holds an option value or the text of the fault: %q", logged)
	}
}

// TestFitListCapsAt512 checks that a library of 513 models gives 512 entries and
// says that it is truncated.
func TestFitListCapsAt512(t *testing.T) {
	var models []ModelEntry
	for i := range 513 {
		models = append(models, fitEntry(engine.Basalt, fmt.Sprintf("demo-model-%03d", i)))
	}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, models, keptCopy(t, engine.Basalt))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	list := listOf(t, h)
	if len(list.Models) != fitListLimit || !list.Truncated {
		t.Errorf("entries = %d, truncated = %v, want %d and true", len(list.Models), list.Truncated, fitListLimit)
	}
}

// TestFitContextChangesTheLabel checks that the context of the settings moves the
// label, with no start. The tier is set, so the short context can fit.
func TestFitContextChangesTheLabel(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	short, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"max-context": 256, "resident-budget-gib": 1})
	if err != nil || short.Verdict == nil {
		t.Fatalf("short context: %v, %+v", err, short)
	}
	long, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"max-context": 1 << 22, "resident-budget-gib": 1})
	if err != nil || long.Verdict == nil {
		t.Fatalf("long context: %v, %+v", err, long)
	}
	if short.Verdict.Label == long.Verdict.Label {
		t.Errorf("both contexts give %q, want the label to move", short.Verdict.Label)
	}
	if long.Verdict.Label == apitypes.FitLabelFits {
		t.Errorf("a context of 4 M tokens gives fits")
	}
}

// TestFitBasaltGrowingCache checks the numbers of a read on the reference machine
// with an invented pack of 55.1 GiB that states 1,048,576 tokens: a start with the
// full context and a tier of 8 GiB is tight, and with kv-pool full, which holds
// the whole cache of 126 GiB from the start, it will not fit.
func TestFitBasaltGrowingCache(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	entry.Ref.ContextLength = 1048576
	entry.SizeBytes = 56422 << 20
	entry.Fit.SizeBytes = 56422 << 20
	entry.Fit.ContextTokens = 1048576
	entry.Fit.Geometry = fit.Geometry{Layers: 63, KVLayers: 63, KVHeads: 4, KeyDim: 128, ValueDim: 128}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	sample := fitSample(h.clock.Now(), 96*fitGiBTest)
	sample.Memory.TotalBytes = ptrInt(32742236160)
	sample.Memory.AvailableBytes = ptrInt(8 * fitGiBTest)
	sample.Memory.CommitChargeBytes = ptrInt(79 * fitGiBTest)
	sample.Memory.CommitLimitBytes = ptrInt(129536 << 20)
	*samples = append(*samples, sample)

	grows, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"resident-budget-gib": 8})
	if err != nil || grows.Verdict == nil {
		t.Fatalf("growing cache: %v, %+v", err, grows)
	}
	if grows.Verdict.Label != apitypes.FitLabelTight {
		t.Errorf("growing cache: label %q, want tight; reasons %v", grows.Verdict.Label, grows.Verdict.Reasons)
	}

	held, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"resident-budget-gib": 8, "kv-pool": "full"})
	if err != nil || held.Verdict == nil {
		t.Fatalf("full pool: %v, %+v", err, held)
	}
	if held.Verdict.Label != apitypes.FitLabelWillNotFit {
		t.Errorf("full pool: label %q, want will_not_fit; reasons %v", held.Verdict.Label, held.Verdict.Reasons)
	}
}

// TestFitBasaltGrowingCacheShowsAShorterContext checks the numbers of a second
// read on the reference machine with the same invented pack and a kept reading of
// 35.2 GiB committed and 10.4 GiB of available RAM. The pack is tight by the
// cache of its whole context, and the page shows the context at which the cache
// fits beside the weights, not a smaller model.
func TestFitBasaltGrowingCacheShowsAShorterContext(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	entry.Ref.ContextLength = 1048576
	entry.SizeBytes = 56422 << 20
	entry.Fit.SizeBytes = 56422 << 20
	entry.Fit.ContextTokens = 1048576
	entry.Fit.Geometry = fit.Geometry{Layers: 63, KVLayers: 63, KVHeads: 4, KeyDim: 128, ValueDim: 128}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	sample := fitSample(h.clock.Now(), 96*fitGiBTest)
	sample.Memory.TotalBytes = ptrInt(32742236160)
	sample.Memory.AvailableBytes = ptrInt(10650 << 20)
	sample.Memory.CommitChargeBytes = ptrInt(36045 << 20)
	sample.Memory.CommitLimitBytes = ptrInt(129536 << 20)
	*samples = append(*samples, sample)

	got, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"resident-budget-gib": 8})
	if err != nil || got.Verdict == nil || got.Shown == nil {
		t.Fatalf("fit: %v, %+v", err, got)
	}
	if got.Verdict.Label != apitypes.FitLabelTight {
		t.Errorf("label %q, want tight; reasons %v", got.Verdict.Label, got.Verdict.Reasons)
	}
	if step := got.Shown.NextStep; step == nil || *step != apitypes.FitNextStepShorterContext {
		t.Fatalf("next step %v, want shorter_context", step)
	}
	if tokens := got.Shown.Tokens; tokens == nil || *tokens != 202752 {
		t.Errorf("tokens %v, want 202752", tokens)
	}

	short, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"resident-budget-gib": 8, "max-context": 202752})
	if err != nil || short.Verdict == nil {
		t.Fatalf("fit at the shorter context: %v, %+v", err, short)
	}
	if short.Verdict.Label != apitypes.FitLabelFits {
		t.Errorf("label at 202752 tokens %q, want fits; reasons %v", short.Verdict.Label, short.Verdict.Reasons)
	}
}

// TestFitBasaltFitsShowsTheLongestConversation checks the pack of the test above on a
// 96 GiB share: the load fits, and the page says how long a conversation fits
// beside the weights, without a step.
func TestFitBasaltFitsShowsTheLongestConversation(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	entry.Ref.ContextLength = 1048576
	entry.SizeBytes = 56422 << 20
	entry.Fit.SizeBytes = 56422 << 20
	entry.Fit.ContextTokens = 1048576
	entry.Fit.Geometry = fit.Geometry{Layers: 63, KVLayers: 63, KVHeads: 4, KeyDim: 128, ValueDim: 128}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt), splitChange(96, 31222))
	sample := fitSample(h.clock.Now(), 96*fitGiBTest)
	sample.Memory.TotalBytes = ptrInt(32742236160)
	sample.Memory.AvailableBytes = ptrInt(10650 << 20)
	sample.Memory.CommitChargeBytes = ptrInt(36045 << 20)
	sample.Memory.CommitLimitBytes = ptrInt(129536 << 20)
	*samples = append(*samples, sample)

	got, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"resident-budget-gib": 8})
	if err != nil || got.Verdict == nil || got.Shown == nil {
		t.Fatalf("fit: %v, %+v", err, got)
	}
	if got.Verdict.Label != apitypes.FitLabelFits {
		t.Errorf("label %q, want fits; reasons %v", got.Verdict.Label, got.Verdict.Reasons)
	}
	if step := got.Shown.NextStep; step != nil {
		t.Errorf("next step %v, want none", *step)
	}
	if tokens := got.Shown.Tokens; tokens == nil || *tokens != 202752 {
		t.Errorf("tokens %v, want 202752", tokens)
	}
}

// TestFitBasaltWeightsThatFillTheGPUKeepTheirStep checks an invented pack of 241.2 GiB on a 96 GiB share with a growing cache: the weights fill the GPU, so the step is a smaller model and not a shorter context.
func TestFitBasaltWeightsThatFillTheGPUKeepTheirStep(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	entry.Ref.ContextLength = 1048576
	entry.SizeBytes = 246989 << 20
	entry.Fit.SizeBytes = 246989 << 20
	entry.Fit.ContextTokens = 1048576
	entry.Fit.Geometry = fit.Geometry{Layers: 40, KVLayers: 40, KVHeads: 4, KeyDim: 128, ValueDim: 128}
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt))
	sample := fitSample(h.clock.Now(), 96*fitGiBTest)
	sample.Memory.TotalBytes = ptrInt(32742236160)
	sample.Memory.AvailableBytes = ptrInt(10650 << 20)
	sample.Memory.CommitChargeBytes = ptrInt(36045 << 20)
	sample.Memory.CommitLimitBytes = ptrInt(129536 << 20)
	*samples = append(*samples, sample)

	got, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"resident-budget-gib": 8})
	if err != nil || got.Verdict == nil || got.Shown == nil {
		t.Fatalf("fit: %v, %+v", err, got)
	}
	t.Logf("binding %v, limit %v, next step %v, tokens %v", got.Verdict.Binding, got.Shown.Limit, got.Shown.NextStep, got.Shown.Tokens)
	if got.Verdict.Label != apitypes.FitLabelTight {
		t.Errorf("label %q, want tight; reasons %v", got.Verdict.Label, got.Verdict.Reasons)
	}
	if step := got.Shown.NextStep; step == nil || *step != apitypes.FitNextStepSmallerModel {
		t.Errorf("next step %v, want smaller_model", step)
	}
}

// TestFitReadsTheDiskOfTheModels checks which disk the disk limit reads. A vLLM
// pack holds an engine cache of 29 GiB on the disk, and the place of that cache
// is not recorded. So the limit counts the disk with less free space of the
// models disk and the home disk, and a disk with no reading is left out.
func TestFitReadsTheDiskOfTheModels(t *testing.T) {
	diskOf := func(role apitypes.MachineFolderRole, free int64) apitypes.VitalsDisk {
		return apitypes.VitalsDisk{Role: role, FreeBytes: ptrInt(free * fitGiBTest)}
	}
	nullDisk := func(role apitypes.MachineFolderRole) apitypes.VitalsDisk {
		return apitypes.VitalsDisk{Role: role}
	}
	cases := []struct {
		name  string
		disks []apitypes.VitalsDisk
		over  bool
	}{
		{"models 10 GiB, home 400 GiB", []apitypes.VitalsDisk{diskOf(apitypes.MachineFolderHome, 400), diskOf(apitypes.MachineFolderModels, 10)}, true},
		{"models 400 GiB, home 10 GiB", []apitypes.VitalsDisk{diskOf(apitypes.MachineFolderHome, 10), diskOf(apitypes.MachineFolderModels, 400)}, true},
		{"no models entry, home 10 GiB", []apitypes.VitalsDisk{diskOf(apitypes.MachineFolderHome, 10)}, true},
		{"models entry with no reading, home 400 GiB", []apitypes.VitalsDisk{diskOf(apitypes.MachineFolderHome, 400), nullDisk(apitypes.MachineFolderModels)}, false},
		{"both 400 GiB", []apitypes.VitalsDisk{diskOf(apitypes.MachineFolderHome, 400), diskOf(apitypes.MachineFolderModels, 400)}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entry := fitEntry(engine.VLLM, fitModelName)
			h, samples := fitHarness(t, []engine.ID{engine.VLLM}, []ModelEntry{entry}, keptCopy(t, engine.VLLM))
			sample := fitSample(h.clock.Now(), 16*fitGiBTest)
			sample.Disks = tc.disks
			*samples = append(*samples, sample)
			ans, err := h.m.Fit(t.Context(), fitModelName, map[string]any{})
			if err != nil || ans.Verdict == nil {
				t.Fatalf("Fit: %v, %+v", err, ans)
			}
			over := false
			for _, l := range ans.Verdict.Limits {
				if l.Code == apitypes.FitLimitDisk {
					over = l.Status == apitypes.FitStatusOver
				}
			}
			if over != tc.over {
				t.Errorf("disk over %v, want %v; limits %+v", over, tc.over, ans.Verdict.Limits)
			}
		})
	}
}

// mistralCacheReads are the measured sizes of the catalog for Mistral 5 Nano
// MXFP4, the three points of D1749.
func mistralCacheReads(fit.Model) []fit.CacheRead {
	return []fit.CacheRead{
		{Tokens: 199883, Slots: 4, Bytes: 3640655872},
		{Tokens: 364761, Slots: 4, Bytes: 6282018816},
		{Tokens: 999311, Slots: 1, Bytes: 8901320704},
	}
}

// TestFitBasaltNamesTheMeasuredConversation checks the longest conversation of
// Mistral 5 Nano MXFP4 on a machine with a 96 GiB share, a commit charge of 45
// GiB and a cap of 8 GiB (D1749). The steps of the search are multiples of 256.
//
// With one slot, the first two points do not hold a conversation longer than
// 364,761 tokens, so the search uses the third point up to 999,311 tokens. The
// cache is then 8.29 GiB, and the commit sum is 45 + 55.1 + 2 + 1.5 + 2 + 8.29 =
// 113.9 GiB, under the threshold of 120.2 GiB. Above 999,311 tokens the estimate
// of 64,512 bytes for each token is over 60 GiB, so the longest step is 999,168.
//
// With four slots, a conversation of up to 364,761 tokens uses the first two
// points. The third point is for one slot, so it does not apply, and above
// 364,761 tokens no point applies. The estimate does not fit there. The longest
// step is 364,544.

// The values hold for a commit charge of 45 GiB of 126.5 GiB. A higher charge
// gives shorter lengths.
func TestFitBasaltNamesTheMeasuredConversation(t *testing.T) {
	_, entry := basaltPackPair("demo-mistral-5-nano", "MXFP4", 59214119810, 1048576,
		fit.Geometry{Layers: 72, KVLayers: 72, KVHeads: 1, KeyDim: 256, ValueDim: 192})
	run := func(t *testing.T, reads bool, options map[string]any) apitypes.FitAnswer {
		t.Helper()
		change := func(d *Deps) {
			splitChange(96, 31222)(d)
			if reads {
				d.CacheReads = mistralCacheReads
			}
		}
		h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptCopy(t, engine.Basalt), change)
		sample := splitSample(h.clock.Now(), 96, 31222, 12, 129536)
		sample.Memory.CommitChargeBytes = ptrInt(45 * fitGiBTest)
		*samples = append(*samples, sample)
		got, err := h.m.Fit(t.Context(), entry.Ref.ID, options)
		if err != nil || got.Verdict == nil || got.Shown == nil {
			t.Fatalf("fit: %v, %+v", err, got)
		}
		return got
	}
	cases := []struct {
		name    string
		options map[string]any
		tokens  int64
	}{
		{"one slot", map[string]any{"resident-budget-gib": 8}, 999168},
		{"four slots", map[string]any{"resident-budget-gib": 8, "max-running": 4}, 364544},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := run(t, true, tc.options)
			if got.Verdict.Label != apitypes.FitLabelFits {
				t.Errorf("label %q, want fits; reasons %v", got.Verdict.Label, got.Verdict.Reasons)
			}
			if tokens := got.Shown.Tokens; tokens == nil || *tokens != tc.tokens {
				t.Errorf("tokens %v, want %d", tokens, tc.tokens)
			}
			without := run(t, false, tc.options)
			if without.Verdict.Label != got.Verdict.Label {
				t.Errorf("label without the measured sizes %q, want %q", without.Verdict.Label, got.Verdict.Label)
			}
			if tokens := without.Shown.Tokens; tokens == nil || *tokens >= tc.tokens {
				t.Errorf("tokens without the measured sizes %v, want fewer than %d", tokens, tc.tokens)
			}
		})
	}
}

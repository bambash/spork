package fleet

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/catalog"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
)

// mixedHarness builds a fleet with the fake engine and its demo models, and a
// Basalt adapter for the fit route. The fake engine starts processes through the
// harness process table, so a start and a swap run as they do in the other
// tests. The models of the test are added to the demo models.
func mixedHarness(t *testing.T, models []ModelEntry, changes ...func(*Deps)) (*harness, *[]apitypes.Vitals) {
	t.Helper()
	coef, err := catalog.FitCoefficients()
	if err != nil {
		t.Fatalf("load the fit coefficients: %v", err)
	}
	schema, _ := realSchemaOf(t, engine.Basalt)
	var entries []ModelEntry
	for _, m := range fake.DemoModels() {
		entries = append(entries, ModelEntry{Engine: engine.Fake, Ref: m.Ref, Title: m.Title, SizeBytes: m.SizeBytes, Demo: true})
	}
	entries = append(entries, models...)
	src, err := NewStaticModels(entries)
	if err != nil {
		t.Fatalf("build the model source: %v", err)
	}
	samples := &[]apitypes.Vitals{}
	h := newHarness(t, func(d *Deps) {
		self, err := os.Executable()
		if err != nil {
			t.Fatalf("find the test program: %v", err)
		}
		fakeAd := fake.New(fake.AdapterOptions{Executable: self, HTTP: d.Procs.(engine.Doer)})
		d.Engines = mustRegistry(t, fakeAd, fitAdapter{t: t, id: engine.Basalt, schema: schema})
		inst := fakeAd.BuiltIn()
		caps, err := fakeAd.Capabilities(t.Context(), inst)
		if err != nil {
			t.Fatalf("read the capabilities of the fake engine: %v", err)
		}
		copies, err := NewStaticInstalls(
			Install{Installation: inst, Capabilities: caps},
			Install{Installation: engine.Installation{Engine: engine.Basalt}, Capabilities: engine.NewCapabilities(nil, nil, nil)},
		)
		if err != nil {
			t.Fatalf("build the copies: %v", err)
		}
		d.Installs = copies
		d.Models = src
		d.FitCoefficients = &coef
		d.Samples = func() []apitypes.Vitals { return append([]apitypes.Vitals(nil), (*samples)...) }
		for _, change := range changes {
			change(d)
		}
	})
	return h, samples
}

// keptNow returns the reading that the fleet keeps, under the lock.
func (h *harness) keptNow() *fitMachine {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	if h.m.fitKept == nil {
		return nil
	}
	k := *h.m.fitKept
	return &fitMachine{AvailableRAMBytes: k.AvailableRAMBytes}
}

// fitMachine holds the part of a kept reading that the tests compare.
type fitMachine struct {
	AvailableRAMBytes *int64
}

// lowRAMSample returns a sample whose free RAM is 1 GiB.
func lowRAMSample(at time.Time) apitypes.Vitals {
	s := fitSample(at, 16*fitGiBTest)
	*s.Memory.AvailableBytes = 1 * fitGiBTest
	return s
}

// TestFitGapAfterAnEndedStartGivesNoLabel checks that, in the gap of a plain
// start, after an earlier instance has ended, the routes give no label. The
// reading of the earlier instance is cleared before the new one is worked out.
func TestFitGapAfterAnEndedStartGivesNoLabel(t *testing.T) {
	h, samples := mixedHarness(t, []ModelEntry{fitEntry(engine.Basalt, fitModelName)})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	stopped := h.clock.Now()
	h.addInstance("i-earlier", apitypes.InstanceStopped, &stopped)
	h.m.keepFitReading("")
	if h.keptNow() == nil {
		t.Fatal("the earlier start kept no reading, so the gap has nothing to clear")
	}
	var during apitypes.FitListResponse
	h.m.fitGap = func() { during = listOf(t, h) }
	h.start(nil)
	h.m.fitGap = nil
	if label, reason := labelOf(t, during, fitModelName); label != "" || reason != "no_idle_reading" {
		t.Errorf("in the gap the label is %q (%q), want no_idle_reading", label, reason)
	}
	if during.Basis != nil {
		t.Errorf("in the gap the basis is %v, want none", *during.Basis)
	}
}

// TestSwapKeepsTheReadingBeforeTheFirstLoad checks that a real swap of a running
// instance keeps the reading of the first load, not the reading of the moment of
// the swap, when the RAM has fallen since.
func TestSwapKeepsTheReadingBeforeTheFirstLoad(t *testing.T) {
	h, samples := mixedHarness(t, nil)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	first := h.start(nil)
	h.untilState(first.ID, apitypes.InstanceReady)
	before := h.keptNow()
	if before == nil || *before.AvailableRAMBytes != 20*fitGiBTest {
		t.Fatalf("the first start kept %+v, want 20 GiB free", before)
	}
	*samples = append(*samples, lowRAMSample(h.clock.Now().Add(time.Second)))

	if _, err := h.m.Swap(t.Context(), fake.DemoModels()[1].Ref.ID, first.ID); err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if after := h.keptNow(); after == nil || *after.AvailableRAMBytes != 20*fitGiBTest {
		t.Errorf("after the swap the reading is %+v, want the 20 GiB of the first load", after)
	}
}

// TestSwapOfAnEndedInstanceTakesAFreshReading checks the decision of a swap whose
// replaced instance has already ended: it takes a fresh reading from the samples
// since that end. A swap only targets an active instance, so this happens when
// the instance ends between the check of the swap and the reservation of the
// place. The decision is tested where the start makes it.
func TestSwapOfAnEndedInstanceTakesAFreshReading(t *testing.T) {
	h, samples := mixedHarness(t, nil)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	stopped := h.clock.Now()
	h.addInstance("i-ended", apitypes.InstanceStopped, &stopped)
	h.m.keepFitReading("")
	*samples = append(*samples, lowRAMSample(h.clock.Now().Add(time.Second)))
	h.m.keepFitReading("i-ended")
	if got := h.keptNow(); got == nil || *got.AvailableRAMBytes != 1*fitGiBTest {
		t.Errorf("the reading after a swap of the ended instance is %+v, want the fresh 1 GiB", got)
	}
}

// TestFailedStartDropsTheKeptReading checks that a start that fails drops the
// reading it kept. While the place is reserved the routes say no_idle_reading.
// After the failure they answer from the window of samples.
func TestFailedStartDropsTheKeptReading(t *testing.T) {
	h, samples := mixedHarness(t, []ModelEntry{fitEntry(engine.Basalt, fitModelName)})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	h.procs.set(func(p *fakeProcs) { p.startErr = errors.New("refused by the test") })
	var during apitypes.FitListResponse
	var keptDuring *fitMachine
	h.m.fitGap = func() {
		keptDuring = h.keptNow()
		during = listOf(t, h)
	}
	if _, err := h.m.Start(t.Context(), StartRequest{Model: fake.DemoModels()[0].Ref.ID}); err == nil {
		t.Fatal("the start with a failing process succeeded")
	}
	h.m.fitGap = nil
	if keptDuring != nil {
		t.Errorf("the reading held during the reservation is %+v, want none", keptDuring)
	}
	if label, reason := labelOf(t, during, fitModelName); label != "" || reason != "no_idle_reading" {
		t.Errorf("while the place is reserved the label is %q (%q), want no_idle_reading", label, reason)
	}
	if h.keptNow() != nil {
		t.Error("the reading of the failed start is still kept")
	}
	after := listOf(t, h)
	if after.Basis == nil || *after.Basis != apitypes.FitBasisCurrent {
		t.Errorf("after the failure the basis is %v, want current", after.Basis)
	}
}

// TestFailedSwapKeepsTheReadingOfTheRunningInstance checks that a swap refused
// before the running instance stops leaves that instance's reading in place.
func TestFailedSwapKeepsTheReadingOfTheRunningInstance(t *testing.T) {
	h, samples := mixedHarness(t, []ModelEntry{fitEntry(engine.Basalt, fitModelName)}, func(d *Deps) {
		d.InFlight = func(string) int { return 1 }
	})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	first := h.start(nil)
	h.untilState(first.ID, apitypes.InstanceReady)
	*samples = append(*samples, lowRAMSample(h.clock.Now().Add(time.Second)))
	if _, err := h.m.Swap(t.Context(), fake.DemoModels()[1].Ref.ID, first.ID); err == nil {
		t.Fatal("a swap of an instance with a request in flight succeeded")
	}
	if after := h.keptNow(); after == nil || *after.AvailableRAMBytes != 20*fitGiBTest {
		t.Errorf("after the refused swap the reading is %+v, want the 20 GiB of the running instance", after)
	}
	list := listOf(t, h)
	if list.Basis == nil || *list.Basis != apitypes.FitBasisBeforeLoad {
		t.Errorf("basis = %v, want before_load", list.Basis)
	}
}

// floatSettingHarness builds a fleet whose Basalt schema takes a fractional
// max-context. The schema accepts the value, but the fit model reads a context
// as a whole number, so the value does not parse for it.
func floatSettingHarness(t *testing.T, models []ModelEntry) (*harness, *[]apitypes.Vitals) {
	t.Helper()
	coef, err := catalog.FitCoefficients()
	if err != nil {
		t.Fatalf("load the fit coefficients: %v", err)
	}
	schema := engine.Schema{ContextKey: "max-context", ContextGrows: true, Settings: []engine.Setting{
		{Key: "max-context", Type: engine.TypeFloat, Unit: "tokens", Min: engine.Known(256.0), Max: engine.Known(float64(1 << 22))},
	}}
	src, err := NewStaticModels(models)
	if err != nil {
		t.Fatalf("build the model source: %v", err)
	}
	samples := &[]apitypes.Vitals{}
	h := newHarness(t, func(d *Deps) {
		d.Engines = mustRegistry(t, fitAdapter{t: t, id: engine.Basalt, schema: schema})
		d.Models = src
		d.Installs = keptCopy(t, engine.Basalt)
		d.FitCoefficients = &coef
		d.Samples = func() []apitypes.Vitals { return append([]apitypes.Vitals(nil), (*samples)...) }
		d.Procs = failingProcs{t: t}
	})
	return h, samples
}

// TestUnparsedLaunchValueIsTightThroughFitAndList checks that a launch value that
// does not parse gives tight with input_invalid, through the single-model route
// and through the list, and never fits.
func TestUnparsedLaunchValueIsTightThroughFitAndList(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := floatSettingHarness(t, []ModelEntry{entry})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))

	answer, err := h.m.Fit(t.Context(), fitModelName, map[string]any{"max-context": 4096.5})
	if err != nil || answer.Verdict == nil {
		t.Fatalf("Fit: %v, %+v", err, answer)
	}
	assertInvalidTight(t, "Fit", string(answer.Verdict.Label), answer.Verdict.Reasons)

	saved, err := engine.OptionsFrom(map[string]any{"max-context": 4096.5})
	if err != nil {
		t.Fatalf("read the saved settings: %v", err)
	}
	if err := h.m.saved.set(fitModelName, saved); err != nil {
		t.Fatalf("save the settings: %v", err)
	}
	list := listOf(t, h)
	label, _ := labelOf(t, list, fitModelName)
	if label == "" {
		t.Fatal("the list gives no label for the model")
	}
	reasons := h.labelReasons(t, fitModelName)
	assertInvalidTight(t, "FitList", label, reasons)
}

// assertInvalidTight checks that a label is tight and holds input_invalid.
func assertInvalidTight(t *testing.T, route, label string, reasons []apitypes.FitReason) {
	t.Helper()
	if label == string(apitypes.FitLabelFits) || label == string(apitypes.FitLabelStreams) {
		t.Errorf("%s: label = %q for an unparsed launch value, want tight", route, label)
	}
	found := false
	for _, r := range reasons {
		if r == apitypes.FitReasonInputInvalid {
			found = true
		}
	}
	if !found {
		t.Errorf("%s: reasons = %v, want input_invalid", route, reasons)
	}
}

// labelReasons returns the reasons of the model's verdict, through the single
// route, which the list does not show.
func (h *harness) labelReasons(t *testing.T, model string) []apitypes.FitReason {
	t.Helper()
	answer, err := h.m.Fit(t.Context(), model, nil)
	if err != nil || answer.Verdict == nil {
		t.Fatalf("Fit for the reasons: %v, %+v", err, answer)
	}
	return answer.Verdict.Reasons
}

// TestFitCheckContainsAStageFault checks that a fault at one stage of the fit
// check gives check_failed for that model only. The list still answers the other
// models.
func TestFitCheckContainsAStageFault(t *testing.T) {
	bad := fitEntry(engine.Basalt, "demo-bad-7b")
	good := fitEntry(engine.Basalt, fitModelName)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{bad, good}, keptCopy(t, engine.Basalt))
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	h.m.fitStage = func(model, stage string) {
		if model == "demo-bad-7b" && stage == "evaluate" {
			panic("a fault at the evaluate stage")
		}
	}
	list := listOf(t, h)
	if label, reason := labelOf(t, list, "demo-bad-7b"); label != "" || reason != "check_failed" {
		t.Errorf("the faulty model gives %q (%q), want check_failed", label, reason)
	}
	if label, _ := labelOf(t, list, fitModelName); label == "" {
		t.Error("the list lost the other model")
	}
	h.m.fitStage = func(model, stage string) {
		if model == "demo-bad-7b" && stage == "wire" {
			panic("a fault at the wire stage")
		}
	}
	answer, err := h.m.Fit(t.Context(), "demo-bad-7b", nil)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	if answer.Unavailable == nil || *answer.Unavailable != apitypes.FitUnavailableCheckFailed {
		t.Errorf("Fit of the faulty model = %+v, want check_failed", answer)
	}
}

// TestComebackAfterAFailedSwapTakesAFreshReading checks that a swap whose new
// model fails stops the running model, and that the comeback of that model
// starts with a fresh reading. The reading of the first load does not survive
// the stop, so the comeback's gap shows no stale reading.
func TestComebackAfterAFailedSwapTakesAFreshReading(t *testing.T) {
	h, samples := mixedHarness(t, nil)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	first := h.start(nil)
	h.untilState(first.ID, apitypes.InstanceReady)
	if got := h.keptNow(); got == nil || *got.AvailableRAMBytes != 20*fitGiBTest {
		t.Fatalf("the first start kept %+v, want 20 GiB free", got)
	}
	*samples = append(*samples, lowRAMSample(h.clock.Now().Add(time.Second)))

	// The first start of the swap fails. The comeback is the second start, and
	// the hook lets it succeed. Its gap is the place where a stale reading would
	// show.
	h.procs.set(func(p *fakeProcs) { p.startErr = errors.New("the new model refused to start") })
	gaps := 0
	var comebackGap *fitMachine
	comebackGapSeen := false
	h.m.fitGap = func() {
		gaps++
		if gaps == 1 {
			h.procs.set(func(p *fakeProcs) { p.startErr = nil })
			comebackGap = h.keptNow()
			comebackGapSeen = true
		}
	}
	if _, err := h.m.Swap(t.Context(), fake.DemoModels()[1].Ref.ID, first.ID); err == nil {
		t.Fatal("the swap of a model that refuses to start succeeded")
	}
	h.m.fitGap = nil
	if !comebackGapSeen {
		t.Fatal("the comeback did not run a start that keeps a reading")
	}
	if comebackGap != nil {
		t.Errorf("in the comeback's gap the reading is %+v, want none", comebackGap)
	}
	if got := h.keptNow(); got == nil || *got.AvailableRAMBytes != 1*fitGiBTest {
		t.Errorf("after the comeback the reading is %+v, want the fresh 1 GiB", got)
	}
}

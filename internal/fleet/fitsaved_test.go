package fleet

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/store"
)

// restartedWithLabels loads the demo model and lets it get ready, closes the
// fleet, and builds a new fleet with the same change. The engine of the demo
// model keeps running in the process table, so the new fleet takes it over.
func restartedWithLabels(t *testing.T, change func(*Deps), h *harness) *harness {
	t.Helper()
	readyThenClosed(h)
	return h.restart(change)
}

// TestFitLabelsStayAfterARestart checks that a label of a model that is loaded
// keeps its basis before_load after a restart of the daemon, and that the reading
// is the one from before the load.
func TestFitLabelsStayAfterARestart(t *testing.T) {
	change, samples := mixedChange(t, []ModelEntry{fitEntry(engine.Basalt, fitModelName)})
	h := newHarness(t, change)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	h = restartedWithLabels(t, change, h)
	*samples = append(*samples, lowRAMSample(h.clock.Now().Add(time.Second)))

	got := h.keptNow()
	if got == nil || *got.AvailableRAMBytes != 20*fitGiBTest {
		t.Fatalf("after the restart the reading is %+v, want the 20 GiB free of before the load", got)
	}
	list := listOf(t, h)
	if label, reason := labelOf(t, list, fitModelName); label == "" {
		t.Errorf("after the restart the model has no label (%q)", reason)
	}
	if list.Basis == nil || *list.Basis != apitypes.FitBasisBeforeLoad {
		t.Errorf("after the restart the basis is %v, want before_load", list.Basis)
	}
}

// TestFitLabelsStayAfterTwoRestarts checks that the reading survives a second
// restart too. The first restart changes nothing in the file, so the file keeps
// the reading that the first close left.
func TestFitLabelsStayAfterTwoRestarts(t *testing.T) {
	change, samples := mixedChange(t, []ModelEntry{fitEntry(engine.Basalt, fitModelName)})
	h := newHarness(t, change)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	h = restartedWithLabels(t, change, h)
	h = h.restart(change)

	got := h.keptNow()
	if got == nil || *got.AvailableRAMBytes != 20*fitGiBTest {
		t.Fatalf("after two restarts the reading is %+v, want the 20 GiB free of before the load", got)
	}
}

// TestFitReadingSurvivesARestartThatSaves checks a restart that changes the
// state file, so that restore saves it. The record with an empty ID is dropped,
// and the save must still hold the reading. A later restart then keeps the labels.
func TestFitReadingSurvivesARestartThatSaves(t *testing.T) {
	change, samples := mixedChange(t, []ModelEntry{fitEntry(engine.Basalt, fitModelName)})
	h := newHarness(t, change)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	readyThenClosed(h)

	data, err := os.ReadFile(h.statePath())
	if err != nil {
		t.Fatalf("read the state file: %v", err)
	}
	var state stateFile
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("decode the state file: %v", err)
	}
	if state.FitReading == nil {
		t.Fatal("the state file holds no reading, so the test has nothing to keep")
	}
	state.Instances = append(state.Instances, savedInstance{})
	if err := store.WriteJSON(h.statePath(), state, 0o600); err != nil {
		t.Fatalf("write the state file: %v", err)
	}

	h = h.restart(change)
	if saved := h.savedState(); saved.FitReading == nil {
		t.Fatal("the restart that saved the state file dropped the reading from it")
	}
	h = h.restart(change)
	if got := h.keptNow(); got == nil || *got.AvailableRAMBytes != 20*fitGiBTest {
		t.Fatalf("after the saving restart the reading is %+v, want the 20 GiB free of before the load", got)
	}
}

// TestFitSharedRuleSurvivesARestart checks that a label which only the shared
// GPU rule gives (D1294) is the same after a restart of the daemon. The restored
// reading does not hold SharedGPU: fitCheck sets it from the machine profile at
// every check, so the restart keeps the rule. A machine that shares its GPU
// memory is given by the profile of splitChange (unified memory).
func TestFitSharedRuleSurvivesARestart(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	entry.Ref.ContextLength = 1048576
	entry.SizeBytes = 56422 << 20
	entry.Fit.SizeBytes = 56422 << 20
	entry.Fit.ContextTokens = 1048576
	entry.Fit.Geometry = fit.Geometry{Layers: 63, KVLayers: 63, KVHeads: 4, KeyDim: 128, ValueDim: 128}
	change, samples := mixedChange(t, []ModelEntry{entry}, splitChange(96, 31222))
	h := newHarness(t, change)
	*samples = append(*samples, splitSample(h.clock.Now(), 96, 31222, 12, 129536))
	options := map[string]any{"resident-budget-gib": 8}
	before := fitLabelOf(t, h, options)
	if before != apitypes.FitLabelFits {
		t.Fatalf("before the restart the label is %q, want fits: the test needs the shared rule", before)
	}

	readyThenClosed(h)
	h = h.restart(change)
	*samples = append(*samples, splitSample(h.clock.Now().Add(time.Second), 96, 31222, 1, 129536))
	if h.keptNow() == nil {
		t.Fatal("the restart kept no reading, so the label does not come from before the load")
	}
	if after := fitLabelOf(t, h, options); after != before {
		t.Errorf("after the restart the label is %q, want %q as before the restart", after, before)
	}
}

// fitLabelOf returns the label of fitModelName from the fit route, with the
// options given, and fails the test when there is no verdict.
func fitLabelOf(t *testing.T, h *harness, options map[string]any) apitypes.FitLabel {
	t.Helper()
	got, err := h.m.Fit(t.Context(), fitModelName, options)
	if err != nil || got.Verdict == nil {
		t.Fatalf("fit: %v, %+v", err, got)
	}
	return got.Verdict.Label
}

// TestFitReadingOfAnEndedEngineIsNotUsed checks that a restart does not use the
// reading of an engine that ended before the restart.
func TestFitReadingOfAnEndedEngineIsNotUsed(t *testing.T) {
	change, samples := mixedChange(t, nil)
	h := newHarness(t, change)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	first := h.start(nil)
	h.untilState(first.ID, apitypes.InstanceReady)
	if err := h.m.Stop(t.Context(), first.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.ended(first.ID)
	h.close()

	h = h.restart(change)
	if got := h.keptNow(); got != nil {
		t.Errorf("after the restart the reading is %+v, want none for an ended engine", got)
	}
}

// TestFitReadingOfAnEarlierBootIsNotUsed checks that a restart into a later run
// of the system does not use the reading of an engine that ran in the earlier
// one.
func TestFitReadingOfAnEarlierBootIsNotUsed(t *testing.T) {
	change, samples := mixedChange(t, nil, onBoot("boot-a"))
	h := newHarness(t, change)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	h = restartedWithLabels(t, change, h)
	if h.keptNow() == nil {
		t.Fatal("the restart in the same boot kept no reading, so the test has nothing to compare")
	}

	h = h.restart(change, onBoot("boot-b"))
	if got := h.keptNow(); got != nil {
		t.Errorf("after a restart in a later boot the reading is %+v, want none", got)
	}
}

// TestAStateFileWithNoReadingGivesNoLabel checks that a state file of an earlier
// version, which has no reading, gives no_idle_reading and no reading of zeros.
func TestAStateFileWithNoReadingGivesNoLabel(t *testing.T) {
	change, samples := mixedChange(t, []ModelEntry{fitEntry(engine.Basalt, fitModelName)})
	h := newHarness(t, change)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	readyThenClosed(h)

	data, err := os.ReadFile(h.statePath())
	if err != nil {
		t.Fatalf("read the state file: %v", err)
	}
	var state stateFile
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("decode the state file: %v", err)
	}
	if state.FitReading == nil {
		t.Fatal("the state file holds no reading, so the test has nothing to remove")
	}
	state.FitReading = nil
	if err := store.WriteJSON(h.statePath(), state, 0o600); err != nil {
		t.Fatalf("write the state file: %v", err)
	}

	h = h.restart(change)
	if h.keptNow() != nil {
		t.Fatalf("the restart with no reading in the file kept %+v", h.keptNow())
	}
	if label, reason := labelOf(t, listOf(t, h), fitModelName); label != "" || reason != "no_idle_reading" {
		t.Errorf("label = %q (%q), want no_idle_reading", label, reason)
	}
}

// TestTheStateFileHoldsNumbersOnlyForTheReading checks that the reading in the
// state file holds numbers and the name of the memory rules, and no name that
// names a machine or a folder. With no sample the key is absent.
func TestTheStateFileHoldsNumbersOnlyForTheReading(t *testing.T) {
	change, samples := mixedChange(t, []ModelEntry{fitEntry(engine.Basalt, fitModelName)})
	h := newHarness(t, change)
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	readyThenClosed(h)

	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(h.stateText()), &doc); err != nil {
		t.Fatalf("decode the state file: %v", err)
	}
	raw, ok := doc["fit_reading"]
	if !ok {
		t.Fatal("the state file has no fit_reading key")
	}
	var reading map[string]any
	if err := json.Unmarshal(raw, &reading); err != nil {
		t.Fatalf("decode fit_reading: %v", err)
	}
	for key, value := range reading {
		if key == "system" {
			if _, ok := value.(string); !ok {
				t.Errorf("system is %T, want a string", value)
			}
			continue
		}
		if _, ok := value.(float64); !ok {
			t.Errorf("%s is %T, want a number", key, value)
		}
		if strings.Contains(key, "name") || strings.Contains(key, "path") {
			t.Errorf("the reading holds the key %s", key)
		}
	}

	bare, _ := mixedChange(t, nil)
	noSample := newHarness(t, bare)
	readyThenClosed(noSample)
	var empty map[string]json.RawMessage
	if err := json.Unmarshal([]byte(noSample.stateText()), &empty); err != nil {
		t.Fatalf("decode the state file with no sample: %v", err)
	}
	if _, ok := empty["fit_reading"]; ok {
		t.Error("the state file has a fit_reading key with no sample")
	}
}

// TestSavedReadingKeepsEveryField checks that the form in the state file keeps
// every field of the machine reading, through JSON and back. A field that is
// added to fit.Machine must be added to savedReading too, unless the machine
// profile gives it at every check. DedicatedGPU and SharedGPU are such fields:
// fitCheck sets both from the profile, so a restored reading does not need them
// and the state file does not hold them (D1517, D1294). The restart test
// TestFitSharedRuleSurvivesARestart checks that the label stays after a restart.
func TestSavedReadingKeepsEveryField(t *testing.T) {
	if n := reflect.TypeOf(fit.Machine{}).NumField(); n != 9 {
		t.Fatalf("fit.Machine has %d fields, want 9: extend savedReading (D1517) and this count", n)
	}
	full := fit.Machine{
		GPUShareBytes: 1, WindowsRAMBytes: 2,
		AvailableRAMBytes: ptrInt(3), CommitChargeBytes: ptrInt(4),
		CommitLimitBytes: ptrInt(5), DiskFreeBytes: ptrInt(6),
		System: fit.System("test-rules"),
	}
	cases := map[string]fit.Machine{
		"every field": full,
		"nil pointers": {
			GPUShareBytes: 1, WindowsRAMBytes: 2, System: fit.System("test-rules"),
		},
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(savedReadingOf(m))
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var back savedReading
			if err := json.Unmarshal(data, &back); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got := *back.machine()
			if !reflect.DeepEqual(got, m) {
				t.Errorf("the reading came back as %+v, want %+v", got, m)
			}
		})
	}
}

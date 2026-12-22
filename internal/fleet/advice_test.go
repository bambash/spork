package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/advisor"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/version"
)

// dropKey removes every member with the name from a decoded JSON document.
func dropKey(doc any, name string) {
	switch v := doc.(type) {
	case map[string]any:
		delete(v, name)
		for _, child := range v {
			dropKey(child, name)
		}
	case []any:
		for _, child := range v {
			dropKey(child, name)
		}
	}
}

// rewriteStateFile closes the harness, applies edit to the decoded state file,
// and returns a harness that starts on the edited file.
func (h *harness) rewriteStateFile(t *testing.T, edit func(doc any), changes ...func(*Deps)) *harness {
	t.Helper()
	h.close()
	raw, err := os.ReadFile(h.statePath())
	if err != nil {
		t.Fatalf("read the state file: %v", err)
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode the state file: %v", err)
	}
	edit(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode the state file: %v", err)
	}
	if err := os.WriteFile(h.statePath(), out, 0o600); err != nil {
		t.Fatalf("write the state file: %v", err)
	}
	return buildHarness(t, h.layout, h.clock, h.procs, changes...)
}

// editAdvice applies edit to every advice object of the decoded state file.
func editAdvice(doc any, edit func(advice map[string]any)) {
	switch v := doc.(type) {
	case map[string]any:
		if advice, ok := v["advice"].(map[string]any); ok {
			edit(advice)
		}
		for _, child := range v {
			editAdvice(child, edit)
		}
	case []any:
		for _, child := range v {
			editAdvice(child, edit)
		}
	}
}

// A record may hold no advice. The fleet gives the failure its advice when it
// restores the record, and keeps it.
func TestRestoredFailureWithoutAdvice(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "refuse"})
	failed := h.ended(started.ID)
	if failed.Failure == nil || failed.Failure.Advice == nil {
		t.Fatal("the failure has no advice before the restart")
	}

	again := h.rewriteStateFile(t, func(doc any) { dropKey(doc, "advice") })
	got, ok := again.m.Get(started.ID)
	if !ok || got.Failure == nil {
		t.Fatalf("the restored instance %s has no failure", started.ID)
	}
	if got.Failure.Advice == nil || got.Failure.Advice.Code != "setting_refused" {
		t.Fatalf("restored advice = %+v, want setting_refused", got.Failure.Advice)
	}
	first, err := json.Marshal(got.Failure.Advice)
	if err != nil {
		t.Fatal(err)
	}
	later, _ := again.m.Get(started.ID)
	second, err := json.Marshal(later.Failure.Advice)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Errorf("advice changed between two reads:\n%s\n%s", first, second)
	}
}

// A record whose advice fails the check is computed again. The advice that the
// failure gave before the edit is the one that comes back.
func TestRestoredAdviceThatFailsTheCheckIsComputedAgain(t *testing.T) {
	tests := []struct {
		name string
		edit func(advice map[string]any)
	}{
		{"an unknown action", func(a map[string]any) { a["action"] = "reboot_machine" }},
		{"a text of more than 1 KiB", func(a map[string]any) { a["cause"] = strings.Repeat("x", 2048) }},
		{"a harmless line outside the log tail", func(a map[string]any) { a["harmless_lines"] = []any{float64(99)} }},
		{"a negative harmless line", func(a map[string]any) { a["harmless_lines"] = []any{float64(-1)} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			started := h.start(map[string]any{"fail": "refuse"})
			failed := h.ended(started.ID)
			want, err := json.Marshal(failed.Failure.Advice)
			if err != nil {
				t.Fatal(err)
			}

			again := h.rewriteStateFile(t, func(doc any) { editAdvice(doc, tt.edit) })
			got, ok := again.m.Get(started.ID)
			if !ok || got.Failure == nil || got.Failure.Advice == nil {
				t.Fatalf("the restored instance %s has no advice", started.ID)
			}
			have, err := json.Marshal(got.Failure.Advice)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(have, want) {
				t.Errorf("restored advice = %s, want the computed %s", have, want)
			}
		})
	}
}

// A fault in the advisor leaves the failure recorded, with no advice.
func TestAdvisorFaultKeepsTheFailure(t *testing.T) {
	h := newHarness(t, func(d *Deps) {
		d.Advise = func(advisor.Input) advisor.Advice { panic("pretend advisor fault") }
	})
	started := h.start(map[string]any{"fail": "refuse"})
	failed := h.ended(started.ID)
	wantFailure(t, failed, apitypes.FailureEngineExited, engine.ExitRefusedSetting)
	if failed.Failure.Advice != nil {
		t.Errorf("advice = %+v, want none after a fault", failed.Failure.Advice)
	}
	raw, err := json.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"advice":null`) {
		t.Errorf("the JSON holds no null advice: %s", raw)
	}
}

// A fault in the advisor on a restore does not stop the fleet from starting.
func TestAdvisorFaultOnRestoreStartsTheFleet(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "refuse"})
	h.ended(started.ID)

	again := h.rewriteStateFile(t,
		func(doc any) { dropKey(doc, "advice") },
		func(d *Deps) { d.Advise = func(advisor.Input) advisor.Advice { panic("pretend advisor fault") } })
	got, ok := again.m.Get(started.ID)
	if !ok || got.Failure == nil {
		t.Fatalf("the restored instance %s is missing", started.ID)
	}
	if got.Failure.Advice != nil {
		t.Errorf("restored advice = %+v, want none after a fault", got.Failure.Advice)
	}
	if n := len(again.m.List()); n != 1 {
		t.Errorf("the fleet lists %d instances, want 1", n)
	}
}

// A caller that changes a returned advice changes nothing in the fleet.
func TestReturnedAdviceIsACopy(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "refuse"})
	h.ended(started.ID)

	h.m.mu.Lock()
	in := h.m.findLocked(started.ID)
	in.snap.Failure.Advice.HarmlessLines = []int{3, 4}
	h.m.mu.Unlock()

	first, _ := h.m.Get(started.ID)
	first.Failure.Advice.HarmlessLines[0] = 99
	first.Failure.Advice.Cause = "changed by the caller"
	second, _ := h.m.Get(started.ID)
	if got := second.Failure.Advice.HarmlessLines; !slices.Equal(got, []int{3, 4}) {
		t.Errorf("harmless lines = %v after a change of a returned copy, want [3 4]", got)
	}
	if second.Failure.Advice.Cause == "changed by the caller" {
		t.Error("the cause of the stored advice changed with a returned copy")
	}
}

// TestAdviceKnowsTheSystem holds for a new failure and for a restored one: the
// fleet passes the system of the daemon to the advisor.
func TestAdviceKnowsTheSystem(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	record := func(d *Deps) {
		d.Advise = func(in advisor.Input) advisor.Advice {
			mu.Lock()
			seen = append(seen, in.GOOS)
			mu.Unlock()
			return advisor.Advise(in)
		}
	}
	h := newHarness(t, record)
	started := h.start(map[string]any{"fail": "refuse"})
	h.ended(started.ID)
	h.rewriteStateFile(t, func(doc any) { dropKey(doc, "advice") }, record)

	mu.Lock()
	defer mu.Unlock()
	if want := []string{runtime.GOOS, runtime.GOOS}; !slices.Equal(seen, want) {
		t.Errorf("systems passed to the advisor = %q, want %q", seen, want)
	}
}

func TestFailedInstanceJSONHasEmptyHarmlessList(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "refuse"})
	failed := h.ended(started.ID)
	raw, err := json.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"advice":{`) {
		t.Errorf("the JSON of the failed instance has no advice object: %s", raw)
	}
	if !strings.Contains(string(raw), `"harmless_lines":[]`) {
		t.Errorf("the JSON of the failed instance does not hold harmless_lines as []: %s", raw)
	}
}

func TestSameFailureGivesTheSameAdviceOnEveryRead(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "slow"})
	h.ended(started.ID)

	first, _ := h.m.Get(started.ID)
	second, _ := h.m.Get(started.ID)
	a, err := json.Marshal(first.Failure.Advice)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(second.Failure.Advice)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Errorf("advice differs between two reads:\n%s\n%s", a, b)
	}
}

func TestRefusalCarriesAdvice(t *testing.T) {
	refused := errLaunchRefused(
		engine.NewError(engine.CodeOptionValueInvalid, "moe-cache-mib", "the value is too large"),
		engine.NewSecret("test-key-not-real"))
	if refused == nil {
		t.Fatal("errLaunchRefused gave no error for a coded refusal")
	}
	if refused.Code != apitypes.CodeLaunchRefused {
		t.Fatalf("code = %q, want %q", refused.Code, apitypes.CodeLaunchRefused)
	}
	advice, ok := refused.Detail["advice"].(*apitypes.FailureAdvice)
	if !ok {
		t.Fatalf("detail advice = %T, want *apitypes.FailureAdvice", refused.Detail["advice"])
	}
	if advice.Code != "setting_refused" || advice.Setting != "moe-cache-mib" {
		t.Errorf("advice = %+v, want setting_refused for moe-cache-mib", advice)
	}
	if !strings.Contains(advice.Cause, "moe-cache-mib") {
		t.Errorf("cause = %q, want the setting name", advice.Cause)
	}
	if advice.HarmlessLines == nil {
		t.Error("harmless_lines is nil, want an empty list")
	}

	free := errNoFreePort(19000, 19010)
	noPort, ok := free.Detail["advice"].(*apitypes.FailureAdvice)
	if !ok || noPort.Code != "no_free_port" || noPort.Action != "" {
		t.Errorf("no free port advice = %+v, want no_free_port with no action", free.Detail["advice"])
	}
}

// A refusal that the plan does not list keeps its detail as it was.
func TestRefusalWithoutAdviceKeepsItsDetail(t *testing.T) {
	err := errSettingsInvalid(engine.NewError(engine.CodeOptionUnknown, "bogus", "the engine does not take bogus"))
	var coded *Error
	if !errors.As(err, &coded) {
		t.Fatalf("errSettingsInvalid = %v, want a fleet error", err)
	}
	if _, has := coded.Detail["advice"]; has {
		t.Errorf("detail = %v, want no advice for a settings refusal", coded.Detail)
	}
}

func TestFactsReadOnlyForLibraries(t *testing.T) {
	withGPU := machine.Profile{GPU: &apitypes.MachineGPU{DriverVersion: "611.00"}}
	tests := []struct {
		name        string
		engineID    engine.ID
		class       engine.ExitClass
		profile     machine.Profile
		err         error
		wantRead    bool
		wantVersion string
	}{
		{"a missing library of Basalt reads the driver", engine.Basalt, engine.ExitMissingLibrary, withGPU, nil, true, "611.00"},
		{"a missing library with no GPU gives no version", engine.Basalt, engine.ExitMissingLibrary, machine.Profile{}, nil, true, ""},
		{"a read error gives no version", engine.Basalt, engine.ExitMissingLibrary, withGPU, errors.New("no tool"), true, ""},
		{"an out of memory failure reads nothing", engine.Basalt, engine.ExitOutOfMemory, withGPU, nil, false, ""},
		{"a missing library of llama.cpp reads nothing", engine.LlamaCpp, engine.ExitMissingLibrary, withGPU, nil, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			m := &Manager{readMachine: func(context.Context) (machine.Profile, error) {
				reads++
				return tt.profile, tt.err
			}}
			got := m.factsFor(&instance{engineID: tt.engineID}, tt.class)
			if (reads == 1) != tt.wantRead || reads > 1 {
				t.Errorf("the machine profile was read %d times, want read: %v", reads, tt.wantRead)
			}
			if got.DriverVersion != tt.wantVersion {
				t.Errorf("driver version = %q, want %q", got.DriverVersion, tt.wantVersion)
			}
		})
	}
}

func TestFactsGiveUpAtTheTimeout(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	m := &Manager{
		factsTimeout: 20 * time.Millisecond,
		readMachine: func(context.Context) (machine.Profile, error) {
			<-release
			return machine.Profile{GPU: &apitypes.MachineGPU{DriverVersion: "611.00"}}, nil
		},
	}
	got := m.factsFor(&instance{engineID: engine.Basalt}, engine.ExitMissingLibrary)
	if got.DriverVersion != "" {
		t.Errorf("driver version = %q after the timeout, want none", got.DriverVersion)
	}
}

// The wire holds no log line of the engine. A marker in the log tail never
// reaches the advice, for any engine, class or setting.
func TestAdviceHoldsNoMarker(t *testing.T) {
	const marker = "MARKER-7731-not-for-the-wire"
	tails := [][]string{
		{"cudamalloc failed: out of memory " + marker},
		{"cannot pin the buffer " + marker, "out of memory"},
		{"ModuleNotFoundError: no module named " + marker},
		{"invalid magic characters " + marker},
		{"paging file is too small " + marker},
		{"error: refused " + marker, "--moe-cache-mib"},
	}
	for _, id := range []engine.ID{engine.Basalt, engine.LlamaCpp, engine.VLLM} {
		for _, class := range []engine.ExitClass{engine.ExitOutOfMemory, engine.ExitMissingLibrary, engine.ExitRefusedSetting, engine.ExitCrash, engine.ExitUnknown} {
			for _, tail := range tails {
				a := advisor.Advise(advisor.Input{
					Engine: id, Class: class, ExitCode: 1, ExitKnown: true,
					LogTail: tail, Settings: []string{"moe-cache-mib"},
				})
				raw, err := json.Marshal(adviceOf(a))
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(raw), marker) {
					t.Errorf("advice for %s and %s holds the marker: %s", id, class, raw)
				}
			}
		}
	}
}

// The read ends with the manager's context, so a shutdown does not wait for the
// NVIDIA tool.
func TestFactsReadEndsWithTheManagerContext(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := &Manager{
		ctx:          ctx,
		factsTimeout: time.Minute,
		readMachine: func(context.Context) (machine.Profile, error) {
			<-release
			return machine.Profile{GPU: &apitypes.MachineGPU{DriverVersion: "611.00"}}, nil
		},
	}
	began := time.Now()
	got := m.factsFor(&instance{engineID: engine.Basalt}, engine.ExitMissingLibrary)
	if waited := time.Since(began); waited > time.Second {
		t.Errorf("the read held the failure for %s after the context ended", waited)
	}
	if got.DriverVersion != "" {
		t.Errorf("driver version = %q after the context ended, want none", got.DriverVersion)
	}
}

// The report action carries the address of the new-issue page, and no other
// action does.
func TestReportActionCarriesTheAddress(t *testing.T) {
	report := adviceOf(advisor.Advice{Code: "unknown", Cause: "c", NextStep: "n", Action: advisor.ActionReport})
	if report.ReportURL != version.NewIssueURL() {
		t.Errorf("report_url = %q, want %q", report.ReportURL, version.NewIssueURL())
	}
	for _, action := range []advisor.Action{advisor.ActionNone, advisor.ActionLoadAgain, advisor.ActionLaunchSettings, advisor.ActionDoctor} {
		got := adviceOf(advisor.Advice{Code: "x", Cause: "c", NextStep: "n", Action: action})
		if got.ReportURL != "" {
			t.Errorf("action %q carries report_url %q, want none", action, got.ReportURL)
		}
	}
}

// A stored report address is never used: the restored advice carries the
// address of the build.
func TestStoredReportAddressIsIgnored(t *testing.T) {
	h := newHarness(t)
	started := h.start(map[string]any{"fail": "refuse"})
	h.ended(started.ID)

	again := h.rewriteStateFile(t, func(doc any) {
		editAdvice(doc, func(a map[string]any) {
			a["action"] = "report"
			a["report_url"] = "https://example.invalid/elsewhere"
		})
	})
	got, ok := again.m.Get(started.ID)
	if !ok || got.Failure == nil || got.Failure.Advice == nil {
		t.Fatalf("the restored instance %s has no advice", started.ID)
	}
	if got.Failure.Advice.Action != apitypes.AdviceActionReport {
		t.Fatalf("restored action = %q, want report", got.Failure.Advice.Action)
	}
	if got.Failure.Advice.ReportURL != version.NewIssueURL() {
		t.Errorf("report_url = %q, want the address of the build", got.Failure.Advice.ReportURL)
	}
}

// The JSON of an advice carries report_url only for the action report.
func TestReportURLIsOmittedForOtherActions(t *testing.T) {
	other := adviceOf(advisor.Advice{Code: "x", Cause: "c", NextStep: "n", Action: advisor.ActionLoadAgain})
	raw, err := json.Marshal(other)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "report_url") {
		t.Errorf("JSON of a load_again advice has report_url: %s", raw)
	}
	report := adviceOf(advisor.Advice{Code: "x", Cause: "c", NextStep: "n", Action: advisor.ActionReport})
	raw, err = json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"report_url":"`) {
		t.Errorf("JSON of a report advice has no report_url: %s", raw)
	}
}

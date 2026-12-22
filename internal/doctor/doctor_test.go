package doctor

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
)

var exampleTime = time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)

// testDeps returns deps on a new home in a temporary folder, with a fixed
// clock. The system is Windows, so the present expectations hold on every
// test system.
func testDeps(t *testing.T) Deps {
	t.Helper()
	return Deps{Layout: config.Layout{Home: t.TempDir()}, Now: func() time.Time { return exampleTime }, GOOS: "windows"}
}

// TestRegistryOnLinux checks the checks that stay on Linux, in their order.
func TestRegistryOnLinux(t *testing.T) {
	deps := testDeps(t)
	deps.GOOS = "linux"
	var ids []string
	for _, c := range Registry(deps) {
		ids = append(ids, c.ID)
	}
	want := []string{"machine.identity", "driver.version", "memory.share", "memory.headroom", "runtime.basalt",
		"storage.space", "env.hf", "home-writable", "home-access", "fleet-state", "stores-readable", "ports-free"}
	if !slices.Equal(ids, want) {
		t.Errorf("the checks on Linux are %v, want %v", ids, want)
	}
}

// TestRegistryOnWindowsHasNoBasaltCheck checks that runtime.basalt is a check
// of Linux only, and that Windows keeps its two runtime checks.
func TestRegistryOnWindowsHasNoBasaltCheck(t *testing.T) {
	var ids []string
	for _, c := range Registry(testDeps(t)) {
		ids = append(ids, c.ID)
	}
	if slices.Contains(ids, "runtime.basalt") {
		t.Errorf("Windows has the check runtime.basalt: %v", ids)
	}
	if !slices.Contains(ids, "runtime.vcredist") || !slices.Contains(ids, "runtime.webview2") {
		t.Errorf("Windows lacks its runtime checks: %v", ids)
	}
}

// fixed returns a check that always gives the result.
func fixed(id string, status apitypes.DoctorStatus) Check {
	return Check{ID: id, Title: "Example " + id, Group: GroupSpork,
		Run: func(context.Context) Result { return Result{Status: status, Summary: "Example summary."} }}
}

// memoryFix is a fix of a value in memory. The value starts as "off".
type memoryFix struct {
	mu       sync.Mutex
	value    string
	failNext bool
	applies  int
}

func (m *memoryFix) get() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.value
}

func (m *memoryFix) fix() *Fix {
	return &Fix{
		ID: "example-fix", Change: "Sets the example value to on.", Proposed: "on",
		Read: func(context.Context, string) (string, error) { return m.get(), nil },
		Apply: func(context.Context, string) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.applies++
			if m.failNext {
				return errors.New("example failure")
			}
			m.value = "on"
			return nil
		},
		Restore: func(_ context.Context, _, previous string) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.value = previous
			return nil
		},
	}
}

// fixCheck is a warn check that offers the memory fix while the value is
// not "on".
func fixCheck(m *memoryFix) Check {
	return Check{ID: "example-warn", Title: "Example warn", Group: GroupSpork, Fix: m.fix(),
		Run: func(context.Context) Result {
			if m.get() == "on" {
				return Result{Status: apitypes.DoctorOK, Summary: "On."}
			}
			return Result{Status: apitypes.DoctorWarn, Summary: "Off.", OfferFix: true}
		}}
}

// wantCode fails the test unless err is an *Error with the code.
func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var de *Error
	if !errors.As(err, &de) || de.Code != code {
		t.Fatalf("error = %v, want an *Error with the code %s", err, code)
	}
}

func TestSlowCheckBecomesAFindingAndTheRunGoesOn(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	slow := Check{ID: "example-slow", Title: "Example slow", Group: GroupSpork,
		Run: func(context.Context) Result {
			<-release // ignores ctx on purpose
			return Result{Status: apitypes.DoctorOK, Summary: "Late."}
		}}
	deps := testDeps(t)
	deps.Timeout = 50 * time.Millisecond
	d, err := NewWith(deps, slow, fixed("example-ok", apitypes.DoctorOK))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("Run took %s, want it to end at the time limit", took)
	}
	got := report.Groups[0].Findings
	if got[0].Check != "example-slow" || got[0].Status != apitypes.DoctorWarn || !strings.Contains(got[0].Summary, "did not finish") {
		t.Errorf("slow finding = %+v, want warn with \"did not finish\"", got[0])
	}
	if got[1].Status != apitypes.DoctorOK {
		t.Errorf("the other finding = %+v, want ok", got[1])
	}
}

func TestPanickingCheckBecomesAFinding(t *testing.T) {
	var buf bytes.Buffer
	panicky := Check{ID: "example-panic", Title: "Example panic", Group: GroupSpork,
		Run: func(context.Context) Result { panic("example panic") }}
	deps := testDeps(t)
	deps.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	d, err := NewWith(deps, panicky, fixed("example-ok", apitypes.DoctorOK))
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := report.Groups[0].Findings
	if got[0].Status != apitypes.DoctorWarn || !strings.Contains(got[0].Summary, "stopped with an error") {
		t.Errorf("panic finding = %+v, want warn with \"stopped with an error\"", got[0])
	}
	if got[1].Status != apitypes.DoctorOK {
		t.Errorf("the other finding = %+v, want ok", got[1])
	}
	if !strings.Contains(buf.String(), "example panic") {
		t.Errorf("log = %q, want it to hold the panic", buf.String())
	}
}

func TestInvalidStatusBecomesWarn(t *testing.T) {
	empty := Check{ID: "example-empty", Title: "Example empty", Group: GroupSpork,
		Run: func(context.Context) Result { return Result{} }}
	d, err := NewWith(testDeps(t), empty)
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	f := report.Groups[0].Findings[0]
	if f.Status != apitypes.DoctorWarn {
		t.Errorf("status = %q, want warn", f.Status)
	}
	if f.Evidence == nil || len(f.Evidence) != 0 {
		t.Errorf("evidence = %#v, want an empty list that is not nil", f.Evidence)
	}
}

func TestRunOnlyRunsTheNamedChecks(t *testing.T) {
	var a, b, c atomic.Int32
	counted := func(id string, n *atomic.Int32) Check {
		return Check{ID: id, Title: "Example " + id, Group: GroupSpork,
			Run: func(context.Context) Result {
				n.Add(1)
				return Result{Status: apitypes.DoctorOK, Summary: "Counted."}
			}}
	}
	d, err := NewWith(testDeps(t), counted("a", &a), counted("b", &b), counted("c", &c))
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background(), "c")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := report.Groups[0].Findings
	if len(got) != 1 || got[0].Check != "c" {
		t.Errorf("findings = %+v, want one finding for c", got)
	}
	if a.Load() != 0 || b.Load() != 0 || c.Load() != 1 {
		t.Errorf("calls a,b,c = %d,%d,%d, want 0,0,1", a.Load(), b.Load(), c.Load())
	}
}

func TestRunWithAnUnknownCheckIsCheckNotFound(t *testing.T) {
	d, err := NewWith(testDeps(t), fixed("a", apitypes.DoctorOK))
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Run(context.Background(), "nope")
	wantCode(t, err, apitypes.CodeCheckNotFound)
}

func TestReportKeepsTheLastRunUntilFresh(t *testing.T) {
	var counted, other atomic.Int32
	countCheck := func(id string, n *atomic.Int32) Check {
		return Check{ID: id, Title: "Example " + id, Group: GroupSpork,
			Run: func(context.Context) Result {
				n.Add(1)
				return Result{Status: apitypes.DoctorOK, Summary: "Counted."}
			}}
	}
	d, err := NewWith(testDeps(t), countCheck("counted", &counted), countCheck("other", &other))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := d.Report(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Report(ctx, false); err != nil {
		t.Fatal(err)
	}
	if counted.Load() != 1 {
		t.Fatalf("runs after two Report(false) = %d, want 1", counted.Load())
	}
	if _, err := d.Report(ctx, true); err != nil {
		t.Fatal(err)
	}
	if counted.Load() != 2 {
		t.Fatalf("runs after Report(true) = %d, want 2", counted.Load())
	}
	if _, err := d.Run(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	report, err := d.Report(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if counted.Load() != 2 {
		t.Errorf("runs after Report(false) = %d, want 2 (no new run)", counted.Load())
	}
	if n := len(report.Groups[0].Findings); n != 2 {
		t.Errorf("findings of the last report = %d, want 2: a run of one check must not replace it", n)
	}
}

func TestCancelledRunIsAnError(t *testing.T) {
	d, err := NewWith(testDeps(t), fixed("a", apitypes.DoctorOK))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = d.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want one that wraps context.Canceled", err)
	}
}

func TestFindingsAreGroupedInTheOrderOfTheChecks(t *testing.T) {
	inGroup := func(id, group string) Check {
		c := fixed(id, apitypes.DoctorOK)
		c.Group = group
		return c
	}
	d, err := NewWith(testDeps(t), inGroup("first", GroupSpork), inGroup("second", "other"), inGroup("third", GroupSpork))
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Groups) != 2 || report.Groups[0].ID != GroupSpork || report.Groups[1].ID != "other" {
		t.Fatalf("groups = %+v, want the groups spork and other in that order", report.Groups)
	}
	spork := report.Groups[0]
	if spork.Title != "Spork" || report.Groups[1].Title != "other" {
		t.Errorf("titles = %q, %q, want Spork and other", spork.Title, report.Groups[1].Title)
	}
	if len(spork.Findings) != 2 || spork.Findings[0].Check != "first" || spork.Findings[1].Check != "third" {
		t.Errorf("spork findings = %+v, want first then third", spork.Findings)
	}
	if !report.RanAt.Equal(exampleTime) {
		t.Errorf("RanAt = %s, want %s", report.RanAt, exampleTime)
	}
}

func TestNewWithRefusesBadChecks(t *testing.T) {
	ok := fixed("a", apitypes.DoctorOK)
	badFix := func(f Fix) Check {
		c := fixed("b", apitypes.DoctorOK)
		c.Fix = &f
		return c
	}
	m := &memoryFix{}
	noRestore := *m.fix()
	noRestore.Restore = nil
	deps := testDeps(t)
	tests := []struct {
		name   string
		deps   Deps
		checks []Check
	}{
		{"empty ID", deps, []Check{{Title: "t", Group: GroupSpork, Run: ok.Run}}},
		{"missing Run", deps, []Check{{ID: "x", Title: "t", Group: GroupSpork}}},
		{"duplicate check ID", deps, []Check{ok, ok}},
		{"duplicate fix ID", deps, []Check{fixCheck(m), badFix(*m.fix())}},
		{"fix without Restore", deps, []Check{badFix(noRestore)}},
		{"relative home", Deps{Layout: config.Layout{Home: "relative"}}, []Check{ok}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewWith(tt.deps, tt.checks...); err == nil {
				t.Errorf("NewWith returned no error, want one")
			}
		})
	}
}

func TestRegistryHasTheBuiltInChecks(t *testing.T) {
	want := []struct{ id, group string }{
		{"machine.identity", GroupMachine},
		{"driver.version", GroupMachine},
		{"device.wifi", GroupMachine},
		{"memory.share", GroupMemory},
		{"memory.pagefile", GroupMemory},
		{"memory.headroom", GroupMemory},
		{"runtime.vcredist", GroupRuntimes},
		{"runtime.webview2", GroupRuntimes},
		{"storage.space", GroupStorage},
		{"env.wsl", GroupEnv},
		{"env.ports", GroupEnv},
		{"env.hf", GroupEnv},
		{"home-writable", GroupSpork},
		{"home-access", GroupSpork},
		{"fleet-state", GroupSpork},
		{"stores-readable", GroupSpork},
		{"ports-free", GroupSpork},
	}
	checks := Registry(testDeps(t))
	if len(checks) != len(want) {
		t.Fatalf("the registry has %d checks, want %d", len(checks), len(want))
	}
	for i, w := range want {
		if checks[i].ID != w.id || checks[i].Group != w.group {
			t.Errorf("check %d = %s in %s, want %s in %s", i, checks[i].ID, checks[i].Group, w.id, w.group)
		}
	}
	for _, g := range []string{GroupMachine, GroupMemory, GroupRuntimes, GroupEngines, GroupStorage, GroupEnv} {
		if groupTitle(g) == g {
			t.Errorf("the group %s has no title", g)
		}
	}
	if _, err := New(testDeps(t)); err != nil {
		t.Errorf("New: %v", err)
	}
}

func TestRegistryHasNoPowerCheck(t *testing.T) {
	for _, c := range Registry(testDeps(t)) {
		if strings.HasPrefix(c.ID, "power.") || c.Group == "power" {
			t.Errorf("the registry has the check %s in the group %s; Doctor does not report on power settings", c.ID, c.Group)
		}
		// The one fix is the privacy fix of the home folder, on its own check.
		if c.Fix != nil && (c.ID != "home-access" || c.Fix.ID != fixHomePrivate) {
			t.Errorf("the check %s offers the fix %s; only home-access offers %s", c.ID, c.Fix.ID, fixHomePrivate)
		}
	}
}

func TestRegistryChecksTheEngineDirsOnlyWhenSet(t *testing.T) {
	has := func(checks []Check) bool {
		for _, c := range checks {
			if c.ID == "engine-dirs-access" {
				return true
			}
		}
		return false
	}
	deps := testDeps(t)
	if has(Registry(deps)) {
		t.Error("the engine folders check runs without engines.dirs")
	}
	deps.Config.Engines.Dirs = []string{"  ", ""}
	if has(Registry(deps)) {
		t.Error("the engine folders check runs for blank entries only")
	}
	deps.Config.Engines.Dirs = []string{t.TempDir()}
	if !has(Registry(deps)) {
		t.Error("the engine folders check is missing with engines.dirs set")
	}
}

func TestRegistryAddsOneEngineCheckPerEngine(t *testing.T) {
	deps := testDeps(t)
	deps.Engines = &EngineSource{Engines: []EngineRef{{ID: engine.Basalt, Name: "Basalt"}, {ID: engine.LlamaCpp, Name: "llama.cpp"}}}
	var ids []string
	var groups []string
	for _, c := range Registry(deps) {
		ids = append(ids, c.ID)
		groups = append(groups, c.Group)
	}
	at := slices.Index(ids, "runtime.webview2")
	if at < 0 || at+2 >= len(ids) {
		t.Fatalf("the checks are %v, want the engine checks after runtime.webview2", ids)
	}
	if ids[at+1] != "engine.basalt" || ids[at+2] != "engine.llamacpp" || ids[at+3] != "storage.space" {
		t.Errorf("the checks after runtime.webview2 are %v, want engine.basalt, engine.llamacpp, then storage.space", ids[at+1:at+4])
	}
	if groups[at+1] != GroupEngines || groups[at+2] != GroupEngines {
		t.Errorf("the engine checks are in the groups %v, want %s", groups[at+1:at+3], GroupEngines)
	}
}

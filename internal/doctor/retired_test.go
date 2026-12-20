package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/winsys"
)

// exampleScheme is an invented power scheme GUID.
const exampleScheme = "a1b2c3d4-0001-4002-8003-0123456789ab"

// powerKey names one value of a scheme. kind is "timeout" or "action".
type powerKey struct {
	scheme  string
	kind    string
	setting int
	source  winsys.PowerSource
}

func timeoutKey(scheme string, s winsys.PowerTimeoutSetting, src winsys.PowerSource) powerKey {
	return powerKey{scheme, "timeout", int(s), src}
}

func actionKey(scheme string, s winsys.PowerActionSetting, src winsys.PowerSource) powerKey {
	return powerKey{scheme, "action", int(s), src}
}

// fakePower is a PowerStore in memory. It never touches Windows. With
// writeErr set, a write is counted and returns writeErr, and stores nothing.
type fakePower struct {
	mu       sync.Mutex
	timeouts map[powerKey]winsys.PowerTimeout
	actions  map[powerKey]winsys.PowerAction
	writeErr error
	writes   []powerKey
}

func newFakePower() *fakePower {
	return &fakePower{timeouts: map[powerKey]winsys.PowerTimeout{}, actions: map[powerKey]winsys.PowerAction{}}
}

func (f *fakePower) ReadTimeout(scheme string, s winsys.PowerTimeoutSetting, src winsys.PowerSource) (winsys.PowerTimeout, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.timeouts[timeoutKey(scheme, s, src)]
	if !ok {
		return winsys.PowerTimeout{}, winsys.ErrPowerValueNotPresent
	}
	return t, nil
}

func (f *fakePower) ReadAction(scheme string, s winsys.PowerActionSetting, src winsys.PowerSource) (winsys.PowerAction, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.actions[actionKey(scheme, s, src)]
	if !ok {
		return 0, winsys.ErrPowerValueNotPresent
	}
	return a, nil
}

func (f *fakePower) WriteTimeout(scheme string, s winsys.PowerTimeoutSetting, src winsys.PowerSource, t winsys.PowerTimeout) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := timeoutKey(scheme, s, src)
	f.writes = append(f.writes, key)
	if f.writeErr != nil {
		return f.writeErr
	}
	f.timeouts[key] = t
	return nil
}

func (f *fakePower) WriteAction(scheme string, s winsys.PowerActionSetting, src winsys.PowerSource, a winsys.PowerAction) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := actionKey(scheme, s, src)
	f.writes = append(f.writes, key)
	if f.writeErr != nil {
		return f.writeErr
	}
	f.actions[key] = a
	return nil
}

// writeCount returns the number of writes that the fake received.
func writeCount(f *fakePower) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.writes)
}

// lidOnACKey is the key of the lid action on AC power of the example scheme.
var lidOnACKey = actionKey(exampleScheme, winsys.LidAction, winsys.PowerSourceAC)

// lidEntry is a journal entry of the retired lid fix on the example scheme.
func lidEntry() journalEntry {
	return journalEntry{Fix: fixLidOnAC, Target: exampleScheme, Previous: "sleep", Value: "do nothing", AppliedAt: exampleTime}
}

// recordRetired writes a journal entry of a retired fix, as a machine can
// hold it.
func recordRetired(t *testing.T, deps Deps, e journalEntry) {
	t.Helper()
	if err := (journal{layout: deps.Layout}).put(e); err != nil {
		t.Fatal(err)
	}
}

// retiredDoctor builds a doctor with the fake power store and the checks.
func retiredDoctor(t *testing.T, f *fakePower, checks ...Check) (*Doctor, Deps) {
	t.Helper()
	deps := testDeps(t)
	deps.Power = f
	d, err := NewWith(deps, checks...)
	if err != nil {
		t.Fatal(err)
	}
	return d, deps
}

// findingOf returns the finding of a check in a report, with the ID of its
// group.
func findingOf(r apitypes.DoctorReport, check string) (apitypes.DoctorFinding, string, bool) {
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Check == check {
				return f, g.ID, true
			}
		}
	}
	return apitypes.DoctorFinding{}, "", false
}

func TestUndoOfTheRetiredLidFixWritesTheOldValueBack(t *testing.T) {
	f := newFakePower()
	f.actions[lidOnACKey] = winsys.PowerActionNothing
	d, deps := retiredDoctor(t, f)
	recordRetired(t, deps, lidEntry())

	res, err := d.Undo(context.Background(), fixLidOnAC)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if v, _ := f.ReadAction(exampleScheme, winsys.LidAction, winsys.PowerSourceAC); v != winsys.PowerActionSleep {
		t.Errorf("lid on AC after undo = %d, want sleep", v)
	}
	if writeCount(f) != 1 || f.writes[0] != lidOnACKey {
		t.Errorf("writes = %+v, want one write of the lid on AC of the recorded scheme", f.writes)
	}
	if res.Fix.ID != fixLidOnAC || res.Fix.Applied || res.Previous != "do nothing" || res.Value != "sleep" {
		t.Errorf("undo result = %+v, want the lid fix not applied, from do nothing to sleep", res)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after undo = %+v, want no entry", left)
	}
}

func TestUndoOfTheRetiredBatterySleepFixWritesTheOldValueBack(t *testing.T) {
	key := timeoutKey(exampleScheme, winsys.SleepTimeout, winsys.PowerSourceBattery)
	f := newFakePower()
	f.timeouts[key] = winsys.PowerTimeout{After: 10 * time.Minute}
	d, deps := retiredDoctor(t, f)
	recordRetired(t, deps, journalEntry{Fix: fixBatterySleep, Target: exampleScheme, Previous: "5 minutes", Value: "10 minutes", AppliedAt: exampleTime})

	if _, err := d.Undo(context.Background(), fixBatterySleep); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if v, _ := f.ReadTimeout(exampleScheme, winsys.SleepTimeout, winsys.PowerSourceBattery); v.After != 5*time.Minute || v.Never {
		t.Errorf("sleep on battery after undo = %+v, want 5 minutes", v)
	}
	if writeCount(f) != 1 || f.writes[0] != key {
		t.Errorf("writes = %+v, want one write of the battery sleep timeout", f.writes)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after undo = %+v, want no entry", left)
	}
}

func TestUndoOfARetiredFixRefusesAChangedValue(t *testing.T) {
	f := newFakePower()
	f.actions[lidOnACKey] = winsys.PowerActionHibernate
	d, deps := retiredDoctor(t, f)
	recordRetired(t, deps, lidEntry())

	_, err := d.Undo(context.Background(), fixLidOnAC)
	wantCode(t, err, apitypes.CodeFixRefused)
	if writeCount(f) != 0 {
		t.Errorf("the refused undo wrote %d times, want none", writeCount(f))
	}
	if v, _ := f.ReadAction(exampleScheme, winsys.LidAction, winsys.PowerSourceAC); v != winsys.PowerActionHibernate {
		t.Errorf("lid on AC after the refused undo = %d, want hibernate", v)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after the refused undo = %+v, want no entry", left)
	}
}

func TestUndoOfARetiredFixKeepsTheEntryWhenWindowsRefuses(t *testing.T) {
	f := newFakePower()
	f.actions[lidOnACKey] = winsys.PowerActionNothing
	f.writeErr = fmt.Errorf("write power action: %w", fs.ErrPermission)
	d, deps := retiredDoctor(t, f)
	recordRetired(t, deps, lidEntry())

	_, err := d.Undo(context.Background(), fixLidOnAC)
	wantCode(t, err, apitypes.CodeFixRefused)
	var de *Error
	if errors.As(err, &de) && (!strings.Contains(de.Message, "administrator") || !strings.Contains(de.Message, "--undo "+fixLidOnAC)) {
		t.Errorf("refusal message = %q, want it to name administrator rights and the undo command", de.Message)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 1 {
		t.Errorf("journal after the refusal = %+v, want the entry kept", left)
	}
}

func TestUndoOfARetiredFixWithoutAPowerStoreChangesNothing(t *testing.T) {
	deps := testDeps(t)
	d, err := NewWith(deps)
	if err != nil {
		t.Fatal(err)
	}
	recordRetired(t, deps, lidEntry())

	_, err = d.Undo(context.Background(), fixLidOnAC)
	if !errors.Is(err, winsys.ErrUnsupported) {
		t.Errorf("undo without a power store = %v, want winsys.ErrUnsupported", err)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 1 {
		t.Errorf("journal after the failed undo = %+v, want the entry kept", left)
	}
}

func TestRetiredFixesAreNeverOffered(t *testing.T) {
	f := newFakePower()
	f.actions[lidOnACKey] = winsys.PowerActionSleep
	d, deps := retiredDoctor(t, f)
	ctx := context.Background()

	for _, id := range []string{fixLidOnAC, fixBatterySleep} {
		_, err := d.Preview(ctx, id)
		wantCode(t, err, apitypes.CodeFixRefused)
		_, err = d.Apply(ctx, id, "example-token")
		wantCode(t, err, apitypes.CodeFixRefused)
		_, err = d.Undo(ctx, id)
		wantCode(t, err, apitypes.CodeFixNotApplied)
	}
	if writeCount(f) != 0 {
		t.Errorf("the refused previews and applies wrote %d times, want none", writeCount(f))
	}
	if journalExists(deps.Layout.Home) {
		t.Error("the journal file exists, want none")
	}
	_, err := d.Preview(ctx, "power.unknown")
	wantCode(t, err, apitypes.CodeFixNotFound)
}

func TestReportShowsAnAppliedRetiredFix(t *testing.T) {
	f := newFakePower()
	f.actions[lidOnACKey] = winsys.PowerActionNothing
	d, deps := retiredDoctor(t, f, fixed("a", apitypes.DoctorOK))
	ctx := context.Background()

	report, err := d.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := findingOf(report, fixLidOnAC); ok {
		t.Fatal("the report names the retired fix with an empty journal")
	}

	recordRetired(t, deps, lidEntry())
	report, err = d.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, group, ok := findingOf(report, fixLidOnAC)
	if !ok {
		t.Fatalf("report = %+v, want a finding of the retired fix", report)
	}
	if group != GroupSpork || got.Status != apitypes.DoctorInfo || got.Fix == nil || got.Fix.ID != fixLidOnAC || !got.Fix.Applied {
		t.Errorf("finding = %+v in the group %s, want info in spork with the fix applied", got, group)
	}
	if !strings.Contains(got.Summary, fixLidOnAC) {
		t.Errorf("summary = %q, want it to name the fix", got.Summary)
	}
	if v, ok := findingEvidence(got, "value before the fix"); !ok || v != "sleep" {
		t.Errorf("value before the fix = %q (found %v), want sleep", v, ok)
	}
	if report.Grade != apitypes.DoctorGradeA || len(report.Deductions) != 0 {
		t.Errorf("grade %s with deductions %v, want A with none", report.Grade, report.Deductions)
	}

	only, err := d.Run(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := findingOf(only, fixLidOnAC); ok {
		t.Error("a run of chosen checks names the retired fix, want only the chosen checks")
	}

	if _, err := d.Undo(ctx, fixLidOnAC); err != nil {
		t.Fatalf("undo: %v", err)
	}
	report, err = d.Report(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := findingOf(report, fixLidOnAC); ok {
		t.Error("the report after the undo still names the retired fix")
	}
}

// findingEvidence returns the value of the evidence with the label.
func findingEvidence(f apitypes.DoctorFinding, label string) (string, bool) {
	for _, e := range f.Evidence {
		if e.Label == label {
			return e.Value, true
		}
	}
	return "", false
}

func TestNewWithRefusesAFixWithTheIDOfARetiredFix(t *testing.T) {
	c := fixCheck(&memoryFix{value: "off"})
	c.Fix.ID = fixLidOnAC
	if _, err := NewWith(testDeps(t), c); err == nil {
		t.Error("NewWith returned no error, want one for the ID of a retired fix")
	}
}

func TestPowerWriteResult(t *testing.T) {
	if err := powerWriteResult(fixLidOnAC, nil); err != nil {
		t.Errorf("nil = %v, want nil", err)
	}
	notApplied := fmt.Errorf("%w: the scheme is not the active scheme", winsys.ErrPowerValueNotApplied)
	if err := powerWriteResult(fixLidOnAC, notApplied); err != nil {
		t.Errorf("not applied = %v, want nil", err)
	}
	denied := powerWriteResult(fixLidOnAC, fmt.Errorf("write: %w", fs.ErrPermission))
	wantCode(t, denied, apitypes.CodeFixRefused)
	other := powerWriteResult(fixLidOnAC, errors.New("example failure"))
	var de *Error
	if other == nil || errors.As(other, &de) {
		t.Errorf("other error = %v, want a plain error", other)
	}
}

func TestTimeoutWordsReadBack(t *testing.T) {
	tests := []winsys.PowerTimeout{
		{Never: true},
		{After: time.Second},
		{After: 90 * time.Second},
		{After: time.Minute},
		{After: 10 * time.Minute},
		{After: 2 * time.Hour},
	}
	for _, want := range tests {
		words := timeoutWords(want)
		got, err := parseTimeoutWords(words)
		if err != nil {
			t.Errorf("parseTimeoutWords(%q): %v", words, err)
			continue
		}
		if got != want {
			t.Errorf("timeout %q read back as %+v, want %+v", words, got, want)
		}
	}
	for _, bad := range []string{"soon", "0 minutes"} {
		if _, err := parseTimeoutWords(bad); err == nil {
			t.Errorf("parseTimeoutWords(%q) returned no error", bad)
		}
	}
}

func TestActionWordsReadBack(t *testing.T) {
	actions := append(powerActions(), winsys.PowerAction(7))
	for _, want := range actions {
		words := actionWords(want)
		got, err := parseActionWords(words)
		if err != nil {
			t.Errorf("parseActionWords(%q): %v", words, err)
			continue
		}
		if got != want {
			t.Errorf("action %q read back as %d, want %d", words, got, want)
		}
	}
	if _, err := parseActionWords("fly"); err == nil {
		t.Error("parseActionWords(fly) returned no error")
	}
}

package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// journalOnDisk reads the entries of the undo journal of a home.
func journalOnDisk(t *testing.T, home string) []journalEntry {
	t.Helper()
	var f journalFile
	if err := store.ReadJSON(filepath.Join(home, "state", "doctor-journal.json"), &f); err != nil {
		t.Fatalf("read the journal: %v", err)
	}
	return f.Entries
}

// journalExists says whether the journal file is on disk.
func journalExists(home string) bool {
	_, err := os.Stat(filepath.Join(home, "state", "doctor-journal.json"))
	return err == nil
}

func newFixDoctor(t *testing.T, deps Deps, m *memoryFix) *Doctor {
	t.Helper()
	d, err := NewWith(deps, fixCheck(m))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestApplyNeedsThePreviewToken(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()

	_, err := d.Apply(ctx, "example-fix", "")
	wantCode(t, err, apitypes.CodeFixTokenInvalid)
	_, err = d.Apply(ctx, "example-fix", "wrong")
	wantCode(t, err, apitypes.CodeFixTokenInvalid)
	if _, err := d.Preview(ctx, "example-fix"); err != nil {
		t.Fatal(err)
	}
	_, err = d.Apply(ctx, "example-fix", "wrong")
	wantCode(t, err, apitypes.CodeFixTokenInvalid)
	if m.get() != "off" {
		t.Errorf("value = %q, want off", m.get())
	}
	if journalExists(deps.Layout.Home) {
		t.Errorf("the journal file exists, want none after refused applies")
	}
}

func TestPreviewTokenWorksOnce(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	_, err = d.Apply(ctx, "example-fix", p.Token)
	wantCode(t, err, apitypes.CodeFixTokenInvalid)
}

func TestPreviewTokenExpires(t *testing.T) {
	now := exampleTime
	deps := testDeps(t)
	deps.Now = func() time.Time { return now }
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(PreviewLifetime)
	_, err = d.Apply(ctx, "example-fix", p.Token)
	wantCode(t, err, apitypes.CodeFixTokenInvalid)
	if m.get() != "off" {
		t.Errorf("value = %q, want off", m.get())
	}
}

func TestPreviewChangesNothing(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	p, err := d.Preview(context.Background(), "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if p.Current != "off" || p.Proposed != "on" {
		t.Errorf("preview current, proposed = %q, %q, want off, on", p.Current, p.Proposed)
	}
	if len(p.Token) != 64 {
		t.Errorf("token length = %d, want 64", len(p.Token))
	}
	if !p.ExpiresAt.Equal(exampleTime.Add(PreviewLifetime)) {
		t.Errorf("ExpiresAt = %s, want %s", p.ExpiresAt, exampleTime.Add(PreviewLifetime))
	}
	if m.get() != "off" {
		t.Errorf("value = %q, want off", m.get())
	}
	if journalExists(deps.Layout.Home) {
		t.Errorf("the journal file exists after a preview")
	}
}

func TestApplyAndUndoRestoreTheRecordedValue(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.Apply(ctx, "example-fix", p.Token)
	if err != nil {
		t.Fatal(err)
	}
	if m.get() != "on" || res.Previous != "off" || res.Value != "on" || !res.Fix.Applied {
		t.Fatalf("apply: value %q, result %+v", m.get(), res)
	}
	entries := journalOnDisk(t, deps.Layout.Home)
	if len(entries) != 1 || entries[0].Fix != "example-fix" || entries[0].Previous != "off" {
		t.Fatalf("journal = %+v, want one entry with previous off", entries)
	}

	// A new doctor on the same home reads the journal from disk.
	again := newFixDoctor(t, deps, m)
	undo, err := again.Undo(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if m.get() != "off" || undo.Value != "off" || undo.Fix.Applied {
		t.Errorf("undo: value %q, result %+v", m.get(), undo)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after undo = %+v, want no entry", left)
	}
	_, err = again.Undo(ctx, "example-fix")
	wantCode(t, err, apitypes.CodeFixNotApplied)
}

func TestApplyTwiceKeepsTheFirstPreviousValue(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.value = "half"
	m.mu.Unlock()
	p, err = d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Undo(ctx, "example-fix"); err != nil {
		t.Fatal(err)
	}
	if m.get() != "off" {
		t.Errorf("value after undo = %q, want off", m.get())
	}
}

func TestFailedApplyLeavesNoJournalEntry(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	m.mu.Lock()
	m.failNext = true
	m.mu.Unlock()
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Apply(ctx, "example-fix", p.Token)
	if err == nil {
		t.Fatal("apply returned no error, want the failure of the fix")
	}
	var de *Error
	if errors.As(err, &de) {
		t.Errorf("error = %v, want a plain error, not an *Error", err)
	}
	_, err = d.Undo(ctx, "example-fix")
	wantCode(t, err, apitypes.CodeFixNotApplied)
}

func TestFailedSecondApplyKeepsTheFirstUndoEntry(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.value = "half"
	m.failNext = true
	m.mu.Unlock()
	p, err = d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Apply(ctx, "example-fix", p.Token)
	if err == nil {
		t.Fatal("second apply returned no error, want the failure of the fix")
	}
	var de *Error
	if errors.As(err, &de) {
		t.Errorf("error = %v, want a plain error, not an *Error", err)
	}
	entries := journalOnDisk(t, deps.Layout.Home)
	if len(entries) != 1 || entries[0].Previous != "off" {
		t.Fatalf("journal after the failed apply = %+v, want one entry with previous off", entries)
	}
	// Undo refuses a value that Spork did not write, so put back the value
	// of the first apply before the undo.
	m.mu.Lock()
	m.value = "on"
	m.mu.Unlock()
	if _, err := d.Undo(ctx, "example-fix"); err != nil {
		t.Fatalf("undo after the failed apply: %v", err)
	}
	if m.get() != "off" {
		t.Errorf("value after undo = %q, want off", m.get())
	}
}

func TestSecondApplyIsANoOp(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	p, err = d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.Apply(ctx, "example-fix", p.Token)
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if m.applies != 1 {
		t.Errorf("the fix ran %d times, want 1: the second apply must write nothing", m.applies)
	}
	if entries := journalOnDisk(t, deps.Layout.Home); len(entries) != 1 {
		t.Errorf("journal = %+v, want one entry", entries)
	}
	if !res.Fix.Applied || res.Previous != "on" {
		t.Errorf("second apply result = %+v, want applied, previous on", res)
	}
}

func TestUndoRefusesWhenTheValueChanged(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.value = "half"
	m.mu.Unlock()
	_, err = d.Undo(ctx, "example-fix")
	wantCode(t, err, apitypes.CodeFixRefused)
	if m.get() != "half" {
		t.Errorf("value after refused undo = %q, want half", m.get())
	}
	if entries := journalOnDisk(t, deps.Layout.Home); len(entries) != 0 {
		t.Errorf("journal = %+v, want no entry after the refused undo", entries)
	}
}

func TestUnknownFixIsFixNotFound(t *testing.T) {
	d := newFixDoctor(t, testDeps(t), &memoryFix{value: "off"})
	ctx := context.Background()
	_, err := d.Preview(ctx, "nope")
	wantCode(t, err, apitypes.CodeFixNotFound)
	_, err = d.Apply(ctx, "nope", "")
	wantCode(t, err, apitypes.CodeFixNotFound)
	_, err = d.Undo(ctx, "nope")
	wantCode(t, err, apitypes.CodeFixNotFound)
}

func TestReportShowsTheFixOfAFinding(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()

	report, err := d.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f := report.Groups[0].Findings[0]
	if f.Fix == nil || f.Fix.ID != "example-fix" || f.Fix.Applied {
		t.Fatalf("finding fix = %+v, want example-fix not applied", f.Fix)
	}

	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	report, err = d.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f = report.Groups[0].Findings[0]
	if f.Status != apitypes.DoctorOK || f.Fix == nil || !f.Fix.Applied {
		t.Errorf("after apply, finding = %+v, want ok with the fix applied", f)
	}

	if _, err := d.Undo(ctx, "example-fix"); err != nil {
		t.Fatal(err)
	}
	report, err = d.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f = report.Groups[0].Findings[0]
	if f.Status != apitypes.DoctorWarn || f.Fix == nil || f.Fix.Applied {
		t.Errorf("after undo, finding = %+v, want warn with the fix not applied", f)
	}
}

func TestFixIsNotOfferedWithoutOfferFix(t *testing.T) {
	m := &memoryFix{value: "off"}
	quiet := m.fix()
	quiet.ID = "quiet-fix"
	check := Check{ID: "quiet", Title: "Quiet", Group: GroupSpork, Fix: quiet,
		Run: func(context.Context) Result {
			return Result{Status: apitypes.DoctorWarn, Summary: "Off, but no fix is offered."}
		}}
	d, err := NewWith(testDeps(t), check)
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f := report.Groups[0].Findings[0]; f.Fix != nil {
		t.Errorf("finding fix = %+v, want none", f.Fix)
	}
}

// targetFix is a fix with a value per target. Its Target returns current.
type targetFix struct {
	mu      sync.Mutex
	current string
	values  map[string]string
}

func (m *targetFix) setCurrent(target string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.current = target
}

func (m *targetFix) value(target string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.values[target]
}

// check is a warn check that offers the target fix.
func (m *targetFix) check() Check {
	f := &Fix{
		ID: "example-target-fix", Change: "Sets the example value of the current target to on.", Proposed: "on",
		Target: func(context.Context) (string, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.current, nil
		},
		Read: func(_ context.Context, target string) (string, error) { return m.value(target), nil },
		Apply: func(_ context.Context, target string) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.values[target] = "on"
			return nil
		},
		Restore: func(_ context.Context, target, previous string) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.values[target] = previous
			return nil
		},
	}
	return Check{ID: "example-target", Title: "Example target", Group: GroupSpork, Fix: f,
		Run: func(context.Context) Result {
			return Result{Status: apitypes.DoctorWarn, Summary: "Off.", OfferFix: true}
		}}
}

// newTargetFix returns a target fix on the target "first", with "first" off
// and "second" at "other".
func newTargetFix() *targetFix {
	return &targetFix{current: "first", values: map[string]string{"first": "off", "second": "other"}}
}

// applyTargetFix previews the target fix and applies it with the new token.
func applyTargetFix(t *testing.T, d *Doctor) error {
	t.Helper()
	p, err := d.Preview(context.Background(), "example-target-fix")
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	_, err = d.Apply(context.Background(), "example-target-fix", p.Token)
	return err
}

func TestApplyRefusesATargetThatChangedSincePreview(t *testing.T) {
	m := newTargetFix()
	d, err := NewWith(testDeps(t), m.check())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-target-fix")
	if err != nil {
		t.Fatal(err)
	}
	m.setCurrent("second")
	_, err = d.Apply(ctx, "example-target-fix", p.Token)
	wantCode(t, err, apitypes.CodeFixRefused)
	if m.value("first") != "off" || m.value("second") != "other" {
		t.Errorf("values = %q and %q, want off and other", m.value("first"), m.value("second"))
	}
}

func TestApplyRefusesAnotherTargetThanTheJournal(t *testing.T) {
	m := newTargetFix()
	deps := testDeps(t)
	d, err := NewWith(deps, m.check())
	if err != nil {
		t.Fatal(err)
	}
	if err := applyTargetFix(t, d); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	m.setCurrent("second")
	wantCode(t, applyTargetFix(t, d), apitypes.CodeFixRefused)
	if m.value("second") != "other" {
		t.Errorf("value of second = %q, want other", m.value("second"))
	}
	if entries := journalOnDisk(t, deps.Layout.Home); len(entries) != 1 || entries[0].Target != "first" {
		t.Errorf("journal = %+v, want one entry on first", entries)
	}
}

func TestUndoRestoresTheTargetOfTheApply(t *testing.T) {
	m := newTargetFix()
	deps := testDeps(t)
	d, err := NewWith(deps, m.check())
	if err != nil {
		t.Fatal(err)
	}
	if err := applyTargetFix(t, d); err != nil {
		t.Fatalf("apply: %v", err)
	}
	m.setCurrent("second")
	if _, err := d.Undo(context.Background(), "example-target-fix"); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if m.value("first") != "off" || m.value("second") != "other" {
		t.Errorf("values = %q and %q, want off and other", m.value("first"), m.value("second"))
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after undo = %+v, want no entry", left)
	}
}

// recordFix is a memory fix that keeps a record. Its record is the value with
// the prefix "record-of-", and Restore takes the record, as the home fix does.
type recordFix struct {
	memoryFix
	restored []string
	// applyHook runs inside Apply, before the value changes.
	applyHook func()
	// keepUndo makes Apply fail with an error whose old state is not back.
	keepUndo bool
	// restoreFail makes Restore fail, and leaves the value as it is.
	restoreFail bool
}

func (r *recordFix) fix() *Fix {
	return &Fix{
		ID: "example-fix", Change: "Sets the example value to on.", Proposed: "on",
		Read: func(context.Context, string) (string, error) { return r.get(), nil },
		Apply: func(context.Context, string) error {
			if r.applyHook != nil {
				r.applyHook()
			}
			if r.keepUndo {
				return &Error{Code: apitypes.CodeFixRefused, Message: "example refusal", keepUndo: true}
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			r.value = "on"
			return nil
		},
		Restore: func(_ context.Context, _, record string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.restoreFail {
				return errors.New("restore failed")
			}
			r.restored = append(r.restored, record)
			r.value = strings.TrimPrefix(record, "record-of-")
			return nil
		},
		Record: func(context.Context, string) (string, error) {
			return "record-of-" + r.get(), nil
		},
	}
}

func newRecordDoctor(t *testing.T, deps Deps, r *recordFix) *Doctor {
	t.Helper()
	check := Check{ID: "example-warn", Title: "Example warn", Group: GroupSpork, Fix: r.fix(),
		Run: func(context.Context) Result {
			return Result{Status: apitypes.DoctorWarn, Summary: "Off.", OfferFix: true}
		}}
	d, err := NewWith(deps, check)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRecordGoesToTheJournalAndToRestore(t *testing.T) {
	deps := testDeps(t)
	r := &recordFix{memoryFix: memoryFix{value: "off"}}
	d := newRecordDoctor(t, deps, r)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	entries := journalOnDisk(t, deps.Layout.Home)
	if len(entries) != 1 || entries[0].Record != "record-of-off" {
		t.Fatalf("journal = %+v, want the record", entries)
	}
	if strings.Contains(fmt.Sprintf("%+v", p), "record-of") {
		t.Error("the preview shows the record")
	}
	if _, err := d.Undo(ctx, "example-fix"); err != nil {
		t.Fatal(err)
	}
	if len(r.restored) != 1 || r.restored[0] != "record-of-off" {
		t.Errorf("Restore got %v, want the record", r.restored)
	}
}

func TestApplyWithARecordReplacesAnOldEntry(t *testing.T) {
	deps := testDeps(t)
	r := &recordFix{memoryFix: memoryFix{value: "off"}}
	d := newRecordDoctor(t, deps, r)
	old := journalEntry{Fix: "example-fix", Previous: "older", Value: "on", Record: "old-record"}
	if err := d.journal.put(old); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	entries := journalOnDisk(t, deps.Layout.Home)
	if len(entries) != 1 || entries[0].Record != "record-of-off" || entries[0].Previous != "off" {
		t.Errorf("journal = %+v, want the new entry in place of the old one", entries)
	}
}

func TestApplyWritesTheRecordAgainAfterTheChange(t *testing.T) {
	deps := testDeps(t)
	r := &recordFix{memoryFix: memoryFix{value: "off"}}
	d := newRecordDoctor(t, deps, r)
	// The change empties the journal, as another process could.
	r.applyHook = func() {
		if err := store.WriteJSON(filepath.Join(deps.Layout.Home, "state", "doctor-journal.json"), journalFile{}, journalMode); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	entries := journalOnDisk(t, deps.Layout.Home)
	if len(entries) != 1 || entries[0].Record != "record-of-off" {
		t.Errorf("journal after the change = %+v, want the record again", entries)
	}
}

func TestUndoWithoutARecordChangesNothing(t *testing.T) {
	deps := testDeps(t)
	r := &recordFix{memoryFix: memoryFix{value: "on"}}
	d := newRecordDoctor(t, deps, r)
	if err := d.journal.put(journalEntry{Fix: "example-fix", Previous: "off", Value: "on"}); err != nil {
		t.Fatal(err)
	}
	_, err := d.Undo(context.Background(), "example-fix")
	wantCode(t, err, apitypes.CodeFixRefused)
	if r.get() != "on" || len(r.restored) != 0 {
		t.Errorf("undo without a record changed the value to %q, restored %v", r.get(), r.restored)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal = %+v, want the entry dropped", left)
	}
}

func TestFailedApplyKeepsTheEntryWhenTheOldStateIsNotBack(t *testing.T) {
	deps := testDeps(t)
	r := &recordFix{memoryFix: memoryFix{value: "off"}, keepUndo: true}
	d := newRecordDoctor(t, deps, r)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err == nil {
		t.Fatal("Apply: no error")
	}
	entries := journalOnDisk(t, deps.Layout.Home)
	if len(entries) != 1 || entries[0].Record != "record-of-off" {
		t.Errorf("journal = %+v, want the entry kept for the undo", entries)
	}
}

func TestFixesWithoutARecordKeepTheirJournalForm(t *testing.T) {
	deps := testDeps(t)
	m := &memoryFix{value: "off"}
	d := newFixDoctor(t, deps, m)
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Apply(ctx, "example-fix", p.Token); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(deps.Layout.Home, "state", "doctor-journal.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"record"`) {
		t.Errorf("the journal of a fix without a record holds a record key: %s", raw)
	}
}

// markedEntry returns the journal entry of the example fix, or nil.
func markedEntry(t *testing.T, home string) *journalEntry {
	t.Helper()
	for _, e := range journalOnDisk(t, home) {
		if e.Fix == "example-fix" {
			e := e
			return &e
		}
	}
	return nil
}

// applyRecordFix runs the preview and the apply of the example fix.
func applyRecordFix(t *testing.T, d *Doctor) error {
	t.Helper()
	ctx := context.Background()
	p, err := d.Preview(ctx, "example-fix")
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Apply(ctx, "example-fix", p.Token)
	return err
}

// An apply that fails with the old state not back keeps its record, marked,
// through two failed undos. The record goes only when a restore succeeds.
func TestFailedApplyKeepsAMarkedEntryUntilARestoreSucceeds(t *testing.T) {
	deps := testDeps(t)
	r := &recordFix{memoryFix: memoryFix{value: "off"}, keepUndo: true, restoreFail: true}
	d := newRecordDoctor(t, deps, r)
	ctx := context.Background()
	if err := applyRecordFix(t, d); err == nil {
		t.Fatal("Apply: no error")
	}
	if e := markedEntry(t, deps.Layout.Home); e == nil || !e.NotRestored || e.Record != "record-of-off" {
		t.Fatalf("journal after the failed apply = %+v, want the record marked", e)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := d.Undo(ctx, "example-fix"); err == nil {
			t.Fatalf("undo %d with the restore failing: no error", attempt)
		}
		if e := markedEntry(t, deps.Layout.Home); e == nil || e.Record != "record-of-off" {
			t.Fatalf("undo %d: the record is gone while the restore fails: %+v", attempt, e)
		}
	}
	r.restoreFail = false
	if _, err := d.Undo(ctx, "example-fix"); err != nil {
		t.Fatalf("undo with the restore working: %v", err)
	}
	if len(r.restored) != 1 || r.restored[0] != "record-of-off" {
		t.Errorf("Restore got %v, want the record once", r.restored)
	}
	if e := markedEntry(t, deps.Layout.Home); e != nil {
		t.Errorf("journal after a successful restore = %+v, want the entry gone", e)
	}
}

// An undo whose restore fails keeps its record, marked. The next undo restores
// from the same record.
func TestUndoWhoseRestoreFailsCanBeRetried(t *testing.T) {
	deps := testDeps(t)
	r := &recordFix{memoryFix: memoryFix{value: "off"}}
	d := newRecordDoctor(t, deps, r)
	if err := applyRecordFix(t, d); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	r.restoreFail = true
	if _, err := d.Undo(context.Background(), "example-fix"); err == nil {
		t.Fatal("undo with the restore failing: no error")
	}
	if e := markedEntry(t, deps.Layout.Home); e == nil || !e.NotRestored || e.Record != "record-of-off" {
		t.Fatalf("journal after the failed undo = %+v, want the record marked", e)
	}
	r.restoreFail = false
	if _, err := d.Undo(context.Background(), "example-fix"); err != nil {
		t.Fatalf("second undo: %v", err)
	}
	if r.get() != "off" || len(r.restored) != 1 || r.restored[0] != "record-of-off" {
		t.Errorf("value %q, restored %v, want off from the record", r.get(), r.restored)
	}
	if e := markedEntry(t, deps.Layout.Home); e != nil {
		t.Errorf("journal after the second undo = %+v, want the entry gone", e)
	}
}

// An account that may change nothing: the change and the restore both fail.
// The next undo must not blame something else, and must not delete the entry.
func TestAccountThatMayChangeNothingKeepsItsEntry(t *testing.T) {
	deps := testDeps(t)
	r := &recordFix{memoryFix: memoryFix{value: "off"}, keepUndo: true, restoreFail: true}
	d := newRecordDoctor(t, deps, r)
	if err := applyRecordFix(t, d); err == nil {
		t.Fatal("Apply: no error")
	}
	_, err := d.Undo(context.Background(), "example-fix")
	if err == nil {
		t.Fatal("undo with the restore failing: no error")
	}
	var fixErr *Error
	if errors.As(err, &fixErr) && fixErr.Code == apitypes.CodeFixRefused {
		t.Errorf("the undo refused as a changed value: %s", err)
	}
	if strings.Contains(err.Error(), "something else") {
		t.Errorf("the undo blames something else: %s", err)
	}
	if e := markedEntry(t, deps.Layout.Home); e == nil || e.Record != "record-of-off" {
		t.Errorf("journal after the undo = %+v, want the entry kept", e)
	}
}

// An apply over a marked entry is refused, and the record is not replaced.
func TestApplyOverAMarkedEntryIsRefused(t *testing.T) {
	deps := testDeps(t)
	r := &recordFix{memoryFix: memoryFix{value: "off"}, keepUndo: true, restoreFail: true}
	d := newRecordDoctor(t, deps, r)
	if err := applyRecordFix(t, d); err == nil {
		t.Fatal("first Apply: no error")
	}
	r.keepUndo = false
	err := applyRecordFix(t, d)
	wantCode(t, err, apitypes.CodeFixRefused)
	if e := markedEntry(t, deps.Layout.Home); e == nil || e.Record != "record-of-off" || !e.NotRestored {
		t.Errorf("journal after the refused apply = %+v, want the record kept and marked", e)
	}
}

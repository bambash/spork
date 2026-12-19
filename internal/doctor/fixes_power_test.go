package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"spork/internal/api/apitypes"
	"spork/internal/winsys"
)

// otherScheme is an invented second power scheme GUID.
const otherScheme = "b1c2d3e4-0002-4003-8004-0123456789ab"

// powerDoctor builds a doctor with one check, and fails the test on error.
func powerDoctor(t *testing.T, check Check) *Doctor {
	t.Helper()
	d, err := NewWith(testDeps(t), check)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// previewAndApply previews a fix and applies it with the new token.
func previewAndApply(t *testing.T, d *Doctor, id string) (apitypes.DoctorFixResult, error) {
	t.Helper()
	p, err := d.Preview(context.Background(), id)
	if err != nil {
		t.Fatalf("preview %s: %v", id, err)
	}
	return d.Apply(context.Background(), id, p.Token)
}

func TestLidFixAppliesUndoesAndIsANoOpTheSecondTime(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	setAction(f, winsys.LidAction, winsys.PowerSourceBattery, winsys.PowerActionSleep)
	deps := testDeps(t)
	d, err := NewWith(deps, powerLid(f))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	p, err := d.Preview(ctx, fixLidOnAC)
	if err != nil {
		t.Fatal(err)
	}
	if p.Current != "sleep" || p.Proposed != "do nothing" {
		t.Fatalf("preview = current %q, proposed %q; want sleep and do nothing", p.Current, p.Proposed)
	}
	res, err := d.Apply(ctx, fixLidOnAC, p.Token)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if v, _ := f.ReadAction(exampleScheme, winsys.LidAction, winsys.PowerSourceAC); v != winsys.PowerActionNothing {
		t.Fatalf("lid on AC after apply = %d, want do nothing", v)
	}
	if v, _ := f.ReadAction(exampleScheme, winsys.LidAction, winsys.PowerSourceBattery); v != winsys.PowerActionSleep {
		t.Errorf("lid on battery after apply = %d, want sleep", v)
	}
	if writeCount(f) != 1 || f.writes[0] != actionKey(exampleScheme, winsys.LidAction, winsys.PowerSourceAC) {
		t.Errorf("writes = %+v, want one write of the lid on AC", f.writes)
	}
	if !res.Fix.Applied || res.Previous != "sleep" {
		t.Errorf("apply result = %+v, want applied with previous sleep", res)
	}
	entries := journalOnDisk(t, deps.Layout.Home)
	if len(entries) != 1 || entries[0].Target != exampleScheme || entries[0].Previous != "sleep" {
		t.Fatalf("journal = %+v, want one entry on the example scheme with previous sleep", entries)
	}

	// A second apply on the value that the fix sets writes nothing.
	if _, err := previewAndApply(t, d, fixLidOnAC); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if writeCount(f) != 1 {
		t.Errorf("writes after the second apply = %d, want 1", writeCount(f))
	}
	if again := journalOnDisk(t, deps.Layout.Home); len(again) != 1 || again[0] != entries[0] {
		t.Errorf("journal after the second apply = %+v, want it unchanged", again)
	}

	undo, err := d.Undo(ctx, fixLidOnAC)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if v, _ := f.ReadAction(exampleScheme, winsys.LidAction, winsys.PowerSourceAC); v != winsys.PowerActionSleep {
		t.Errorf("lid on AC after undo = %d, want sleep", v)
	}
	if writeCount(f) != 2 || undo.Value != "sleep" {
		t.Errorf("after undo: writes %d, result %+v; want 2 writes and value sleep", writeCount(f), undo)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after undo = %+v, want no entry", left)
	}
}

func TestBatterySleepFixAppliesUndoesAndIsANoOpTheSecondTime(t *testing.T) {
	f := newFakePower()
	setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 5 * time.Minute})
	deps := testDeps(t)
	d, err := NewWith(deps, powerSleep(f, true))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	p, err := d.Preview(ctx, fixBatterySleep)
	if err != nil {
		t.Fatal(err)
	}
	if p.Current != "5 minutes" || p.Proposed != "10 minutes" {
		t.Fatalf("preview = current %q, proposed %q; want 5 minutes and 10 minutes", p.Current, p.Proposed)
	}
	if _, err := d.Apply(ctx, fixBatterySleep, p.Token); err != nil {
		t.Fatalf("apply: %v", err)
	}
	got, _ := f.ReadTimeout(exampleScheme, winsys.SleepTimeout, winsys.PowerSourceBattery)
	if got.After != 10*time.Minute || writeCount(f) != 1 {
		t.Fatalf("after apply: timeout %+v, writes %d; want 10 minutes and 1 write", got, writeCount(f))
	}
	if f.writes[0] != timeoutKey(exampleScheme, winsys.SleepTimeout, winsys.PowerSourceBattery) {
		t.Errorf("the write went to %+v, want the battery sleep timeout only", f.writes[0])
	}

	if _, err := previewAndApply(t, d, fixBatterySleep); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if writeCount(f) != 1 {
		t.Errorf("writes after the second apply = %d, want 1", writeCount(f))
	}

	if _, err := d.Undo(ctx, fixBatterySleep); err != nil {
		t.Fatalf("undo: %v", err)
	}
	got, _ = f.ReadTimeout(exampleScheme, winsys.SleepTimeout, winsys.PowerSourceBattery)
	if got.After != 5*time.Minute {
		t.Errorf("timeout after undo = %+v, want 5 minutes", got)
	}
}

func TestPowerFixPreviewStatesOldAndNewValue(t *testing.T) {
	tests := []struct {
		name  string
		id    string
		setup func(*fakePower)
		check func(*fakePower) Check
	}{
		{"lid", fixLidOnAC,
			func(f *fakePower) { setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionHibernate) },
			func(f *fakePower) Check { return powerLid(f) }},
		{"battery sleep", fixBatterySleep,
			func(f *fakePower) {
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 2 * time.Minute})
			},
			func(f *fakePower) Check { return powerSleep(f, true) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakePower()
			tt.setup(f)
			d := powerDoctor(t, tt.check(f))
			p, err := d.Preview(context.Background(), tt.id)
			if err != nil {
				t.Fatal(err)
			}
			if p.Current == p.Proposed || p.Current == "" || p.Proposed == "" {
				t.Errorf("preview = current %q, proposed %q; want two different words", p.Current, p.Proposed)
			}
			if strings.Contains(p.Current+p.Proposed, "-") {
				t.Errorf("preview holds a GUID: current %q, proposed %q", p.Current, p.Proposed)
			}
		})
	}
}

func TestPowerUndoRefusesAChangedValue(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	deps := testDeps(t)
	d, err := NewWith(deps, powerLid(f))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := previewAndApply(t, d, fixLidOnAC); err != nil {
		t.Fatal(err)
	}
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionHibernate)
	writes := writeCount(f)

	_, err = d.Undo(context.Background(), fixLidOnAC)
	wantCode(t, err, apitypes.CodeFixRefused)
	if v, _ := f.ReadAction(exampleScheme, winsys.LidAction, winsys.PowerSourceAC); v != winsys.PowerActionHibernate {
		t.Errorf("lid on AC after refused undo = %d, want hibernate", v)
	}
	if writeCount(f) != writes {
		t.Errorf("the refused undo wrote %d times, want none", writeCount(f)-writes)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after refused undo = %+v, want no entry", left)
	}
}

func TestPowerUndoWritesToTheSchemeOfTheApply(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	d := powerDoctor(t, powerLid(f))
	if _, err := previewAndApply(t, d, fixLidOnAC); err != nil {
		t.Fatal(err)
	}

	// The user switches to another plan, which has the lid on AC at sleep.
	f.mu.Lock()
	f.scheme = otherScheme
	f.mu.Unlock()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)

	if _, err := d.Undo(context.Background(), fixLidOnAC); err != nil {
		t.Fatalf("undo on another active plan: %v", err)
	}
	if v, _ := f.ReadAction(exampleScheme, winsys.LidAction, winsys.PowerSourceAC); v != winsys.PowerActionSleep {
		t.Errorf("lid on AC of the apply scheme = %d, want sleep", v)
	}
	last := f.writes[len(f.writes)-1]
	if last != actionKey(exampleScheme, winsys.LidAction, winsys.PowerSourceAC) {
		t.Errorf("undo wrote %+v, want the lid on AC of the apply scheme", last)
	}
	if v, _ := f.ReadAction(otherScheme, winsys.LidAction, winsys.PowerSourceAC); v != winsys.PowerActionSleep {
		t.Errorf("lid on AC of the other scheme = %d, want it untouched", v)
	}
}

func TestPowerApplyOnAnotherSchemeIsRefused(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	d := powerDoctor(t, powerLid(f))
	if _, err := previewAndApply(t, d, fixLidOnAC); err != nil {
		t.Fatal(err)
	}

	f.mu.Lock()
	f.scheme = otherScheme
	f.mu.Unlock()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	writes := writeCount(f)

	_, err := previewAndApply(t, d, fixLidOnAC)
	wantCode(t, err, apitypes.CodeFixRefused)
	if writeCount(f) != writes {
		t.Errorf("apply on another plan wrote %d times, want none", writeCount(f)-writes)
	}
}

func TestPowerFixRefusesAPolicy(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	f.policy[actionKey("", winsys.LidAction, winsys.PowerSourceAC)] = true
	deps := testDeps(t)
	d, err := NewWith(deps, powerLid(f))
	if err != nil {
		t.Fatal(err)
	}

	_, err = previewAndApply(t, d, fixLidOnAC)
	wantCode(t, err, apitypes.CodeFixRefused)
	if writeCount(f) != 0 {
		t.Errorf("a policy refusal wrote %d times, want none", writeCount(f))
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after the refusal = %+v, want no entry", left)
	}
}

func TestPowerFixRefusesAccessDenied(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	f.writeErr = fmt.Errorf("write power action: %w", fs.ErrPermission)
	deps := testDeps(t)
	d, err := NewWith(deps, powerLid(f))
	if err != nil {
		t.Fatal(err)
	}

	_, err = previewAndApply(t, d, fixLidOnAC)
	wantCode(t, err, apitypes.CodeFixRefused)
	var de *Error
	if errors.As(err, &de) && (!strings.Contains(de.Message, "administrator") || !strings.Contains(de.Message, fixLidOnAC)) {
		t.Errorf("refusal message = %q, want it to name administrator rights and the fix ID", de.Message)
	}
	if v, _ := f.ReadAction(exampleScheme, winsys.LidAction, winsys.PowerSourceAC); v != winsys.PowerActionSleep {
		t.Errorf("lid on AC after the refusal = %d, want sleep", v)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after the refusal = %+v, want no entry", left)
	}
}

func TestPowerFixPassesOtherWriteErrors(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	f.writeErr = errors.New("example failure")
	deps := testDeps(t)
	d, err := NewWith(deps, powerLid(f))
	if err != nil {
		t.Fatal(err)
	}

	_, err = previewAndApply(t, d, fixLidOnAC)
	if err == nil {
		t.Fatal("apply returned no error, want the write failure")
	}
	var de *Error
	if errors.As(err, &de) {
		t.Errorf("error = %v, want a plain error, not an *Error", err)
	}
	if left := journalOnDisk(t, deps.Layout.Home); len(left) != 0 {
		t.Errorf("journal after the failed write = %+v, want no entry", left)
	}
}

func TestBatterySleepFixRefusesALongerTimeout(t *testing.T) {
	f := newFakePower()
	setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 30 * time.Minute})
	d := powerDoctor(t, powerSleep(f, true))

	_, err := previewAndApply(t, d, fixBatterySleep)
	wantCode(t, err, apitypes.CodeFixRefused)
	if writeCount(f) != 0 {
		t.Errorf("a longer timeout was written %d times, want none", writeCount(f))
	}
}

func TestApplyRefusesAChangedPlanSincePreview(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	d := powerDoctor(t, powerLid(f))
	ctx := context.Background()
	p, err := d.Preview(ctx, fixLidOnAC)
	if err != nil {
		t.Fatal(err)
	}

	// The user makes another plan active between the preview and the apply.
	f.mu.Lock()
	f.scheme = otherScheme
	f.mu.Unlock()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	writes := writeCount(f)

	_, err = d.Apply(ctx, fixLidOnAC, p.Token)
	wantCode(t, err, apitypes.CodeFixRefused)
	if writeCount(f) != writes {
		t.Errorf("apply after a plan change wrote %d times, want none", writeCount(f)-writes)
	}
}

func TestApplyRefusesAChangedValueSincePreview(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	d := powerDoctor(t, powerLid(f))
	ctx := context.Background()
	p, err := d.Preview(ctx, fixLidOnAC)
	if err != nil {
		t.Fatal(err)
	}

	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionHibernate)
	writes := writeCount(f)

	_, err = d.Apply(ctx, fixLidOnAC, p.Token)
	wantCode(t, err, apitypes.CodeFixRefused)
	if writeCount(f) != writes {
		t.Errorf("apply after a value change wrote %d times, want none", writeCount(f)-writes)
	}
	// The token is single-use: a second apply with it is refused as invalid.
	_, err = d.Apply(ctx, fixLidOnAC, p.Token)
	wantCode(t, err, apitypes.CodeFixTokenInvalid)
}

func TestApplyWithAnUnchangedPreviewStillApplies(t *testing.T) {
	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	d := powerDoctor(t, powerLid(f))
	res, err := previewAndApply(t, d, fixLidOnAC)
	if err != nil {
		t.Fatalf("apply after an unchanged preview: %v", err)
	}
	if !res.Fix.Applied || writeCount(f) != 1 {
		t.Errorf("result %+v with %d writes, want applied with one write", res, writeCount(f))
	}
}

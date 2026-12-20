package doctor

import (
	"context"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// Run runs the checks and returns the report. With IDs, it runs only those
// checks, in the order of the registry; an unknown ID is an *Error with the
// code check_not_found. A run of every check becomes the last report.
// Run fails when ctx ends during the run.
func (d *Doctor) Run(ctx context.Context, only ...string) (apitypes.DoctorReport, error) {
	checks, err := d.pick(only)
	if err != nil {
		return apitypes.DoctorReport{}, err
	}
	ranAt := d.now()
	results := make([]Result, len(checks))
	var wg sync.WaitGroup
	for i, c := range checks {
		wg.Go(func() { results[i] = d.runOne(ctx, c) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return apitypes.DoctorReport{}, fmt.Errorf("run the doctor checks: %w", err)
	}
	var retired []apitypes.DoctorFinding
	if len(only) == 0 {
		retired = d.retiredFindings()
	}
	report := d.report(ranAt, checks, results, d.appliedFixes(), retired)
	if len(only) == 0 {
		d.mu.Lock()
		d.last = &report
		d.mu.Unlock()
	}
	return report, nil
}

// Report returns the last report. It runs every check when there is no last
// report, or when fresh is true.
func (d *Doctor) Report(ctx context.Context, fresh bool) (apitypes.DoctorReport, error) {
	if !fresh {
		d.mu.Lock()
		last := d.last
		d.mu.Unlock()
		if last != nil {
			return *last, nil
		}
	}
	return d.Run(ctx)
}

// forgetLast drops the last report, because a fix changed what it shows.
func (d *Doctor) forgetLast() {
	d.mu.Lock()
	d.last = nil
	d.mu.Unlock()
}

// pick returns the checks with the given IDs in the order of the registry,
// or every check for no IDs.
func (d *Doctor) pick(only []string) ([]Check, error) {
	if len(only) == 0 {
		return d.checks, nil
	}
	for _, id := range only {
		if !slices.ContainsFunc(d.checks, func(c Check) bool { return c.ID == id }) {
			return nil, &Error{Code: apitypes.CodeCheckNotFound, Message: fmt.Sprintf("Spork has no check with the ID %q.", id)}
		}
	}
	var out []Check
	for _, c := range d.checks {
		if slices.Contains(only, c.ID) {
			out = append(out, c)
		}
	}
	return out, nil
}

// runOne runs one check with the time limit. It returns when the check
// returns or the limit ends, whichever is first. A check that runs on after
// the limit ends later on its own; its result is dropped.
func (d *Doctor) runOne(ctx context.Context, c Check) Result {
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	done := make(chan Result, 1)
	go func() {
		defer func() {
			if v := recover(); v != nil {
				d.log.Error("a doctor check panicked", "check", c.ID, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
				done <- Result{
					Status:      apitypes.DoctorWarn,
					Summary:     "The check stopped with an error, so Spork cannot tell.",
					Explanation: "This is a fault in Spork. The log has the details.",
				}
			}
		}()
		done <- c.Run(ctx)
	}()
	select {
	case r := <-done:
		return clean(r)
	case <-ctx.Done():
		return clean(Result{
			Status:      apitypes.DoctorWarn,
			Summary:     fmt.Sprintf("The check did not finish within %s, so Spork cannot tell.", d.timeout),
			Explanation: "The machine may be busy. Run the doctor again in a moment.",
		})
	}
}

// clean gives a result a valid status and a list of evidence that is not
// nil.
func clean(r Result) Result {
	switch r.Status {
	case apitypes.DoctorOK, apitypes.DoctorInfo, apitypes.DoctorWarn, apitypes.DoctorFail:
	default:
		r = Result{Status: apitypes.DoctorWarn, Summary: "The check gave no valid status, so Spork cannot tell.",
			Explanation: "This is a fault in Spork."}
	}
	if r.Evidence == nil {
		r.Evidence = []apitypes.DoctorEvidence{}
	}
	return r
}

// appliedFixes returns the IDs of the fixes in the journal. A journal that
// cannot be read counts as empty, with a warning in the log.
func (d *Doctor) appliedFixes() map[string]bool {
	applied, err := d.journal.applied()
	if err != nil {
		d.log.Warn("the doctor cannot read its undo journal", "error", err)
		return map[string]bool{}
	}
	return applied
}

// report builds the report of a run: the findings in groups, in the order
// of the checks, then the findings of the applied retired fixes, and the
// grade.
func (d *Doctor) report(ranAt time.Time, checks []Check, results []Result, applied map[string]bool, retired []apitypes.DoctorFinding) apitypes.DoctorReport {
	groups := []apitypes.DoctorGroup{}
	index := make(map[string]int)
	findings := make([]apitypes.DoctorFinding, 0, len(checks)+len(retired))
	add := func(group string, f apitypes.DoctorFinding) {
		findings = append(findings, f)
		g, ok := index[group]
		if !ok {
			g = len(groups)
			index[group] = g
			groups = append(groups, apitypes.DoctorGroup{ID: group, Title: groupTitle(group), Findings: []apitypes.DoctorFinding{}})
		}
		groups[g].Findings = append(groups[g].Findings, f)
	}
	for i, c := range checks {
		add(c.Group, finding(c, results[i], applied))
	}
	// A retired fix belongs to no check. Its finding joins the group of
	// Spork itself, so its undo stays in view.
	for _, f := range retired {
		add(GroupSpork, f)
	}
	grade, reason, deductions := Grade(findings)
	return apitypes.DoctorReport{
		RanAt: ranAt.UTC(), Grade: grade, GradeReason: reason, Deductions: deductions, Groups: groups,
	}
}

// finding turns the result of a check into its finding. The finding names
// the fix of the check when the check offers it for a finding that is not
// ok, and when the fix is applied, so it can be undone.
func finding(c Check, r Result, applied map[string]bool) apitypes.DoctorFinding {
	f := apitypes.DoctorFinding{
		Check: c.ID, Title: c.Title, Status: r.Status, Summary: r.Summary,
		Explanation: r.Explanation, Evidence: r.Evidence, FieldNote: r.FieldNote,
	}
	if c.Fix != nil {
		isApplied := applied[c.Fix.ID]
		if isApplied || (r.OfferFix && r.Status != apitypes.DoctorOK) {
			w := c.Fix.wire(isApplied)
			f.Fix = &w
		}
	}
	return f
}

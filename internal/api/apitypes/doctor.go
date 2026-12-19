package apitypes

import "time"

// DoctorStatus is the status of one finding of the doctor.
type DoctorStatus string

// The statuses of a finding, from good to bad.
const (
	// DoctorOK: the check found nothing to change.
	DoctorOK DoctorStatus = "ok"
	// DoctorInfo: the check found something worth knowing. It does not
	// lower the grade.
	DoctorInfo DoctorStatus = "info"
	// DoctorWarn: the check found something that needs a look, or the check
	// could not finish. It lowers the grade.
	DoctorWarn DoctorStatus = "warn"
	// DoctorFail: the check found something that keeps Spork from working
	// well. It lowers the grade to C.
	DoctorFail DoctorStatus = "fail"
)

// DoctorGrade sums up the findings of one run. Package doctor holds the
// rule.
type DoctorGrade string

// The grades, from good to bad.
const (
	DoctorGradeA DoctorGrade = "A"
	DoctorGradeB DoctorGrade = "B"
	DoctorGradeC DoctorGrade = "C"
)

// DoctorReport is the result of one run of the doctor. It is the answer of
// GET /api/v1/doctor and the output of "spork doctor --json". Its keys are
// stable for scripts.
type DoctorReport struct {
	// RanAt is the time at which the run began.
	RanAt time.Time `json:"ran_at"`
	// Grade sums up the findings.
	Grade DoctorGrade `json:"grade"`
	// GradeReason says in one sentence why the grade is what it is.
	GradeReason string `json:"grade_reason"`
	// Deductions are the check IDs of the findings that lowered the grade:
	// those with the status fail first, then those with warn, each in the
	// order of the report. The list is empty for the grade A.
	Deductions []string `json:"deductions"`
	// Groups hold the findings, in the order of the checks.
	Groups []DoctorGroup `json:"groups"`
}

// DoctorGroup is one group of findings, such as the findings about Spork
// itself.
type DoctorGroup struct {
	// ID is stable, such as "spork".
	ID string `json:"id"`
	// Title names the group for people.
	Title string `json:"title"`
	// Findings are the findings of the group, in the order of the checks.
	Findings []DoctorFinding `json:"findings"`
}

// DoctorFinding is what one check found.
type DoctorFinding struct {
	// Check is the ID of the check. "spork doctor --check" takes it.
	Check string `json:"check"`
	// Title says what the check looks at.
	Title string `json:"title"`
	// Status is ok, info, warn or fail.
	Status DoctorStatus `json:"status"`
	// Summary is one line.
	Summary string `json:"summary"`
	// Explanation says why the finding matters and what to do. It can be
	// empty.
	Explanation string `json:"explanation"`
	// Evidence holds the values that the check read, in its order.
	Evidence []DoctorEvidence `json:"evidence"`
	// FieldNote is the heading anchor of the section of docs/field-notes.md
	// that explains the finding, or empty.
	FieldNote string `json:"field_note"`
	// Fix is the fix that the finding offers, or a fix of the check that is
	// applied and can be undone. It is left out when there is none.
	Fix *DoctorFix `json:"fix,omitempty"`
}

// DoctorEvidence is one value that a check read.
type DoctorEvidence struct {
	// Label names the value, such as "control.port".
	Label string `json:"label"`
	// Value is the value as text.
	Value string `json:"value"`
}

// DoctorFix describes a fix.
type DoctorFix struct {
	// ID names the fix in the fix routes and in "spork doctor --fix".
	ID string `json:"id"`
	// Change says in plain words what the fix changes.
	Change string `json:"change"`
	// NeedsAdmin says that the fix needs administrator rights.
	NeedsAdmin bool `json:"needs_admin"`
	// Applied says that the undo journal holds the fix, so it can be undone.
	Applied bool `json:"applied"`
}

// DoctorFixPreview is the answer of the preview of a fix. Nothing has
// changed yet.
type DoctorFixPreview struct {
	// Fix is the fix.
	Fix DoctorFix `json:"fix"`
	// Current is the value that the fix would change, as it is now.
	Current string `json:"current"`
	// Proposed is the value that the fix would set.
	Proposed string `json:"proposed"`
	// Token confirms the apply. It works once, until ExpiresAt.
	Token string `json:"token"`
	// ExpiresAt is the end of the token.
	ExpiresAt time.Time `json:"expires_at"`
}

// DoctorFixApplyRequest is the body of POST /api/v1/doctor/fixes/{id}/apply.
type DoctorFixApplyRequest struct {
	// Token is the token of the last preview of the fix.
	Token string `json:"token"`
}

// DoctorFixResult is the answer of an apply or an undo.
type DoctorFixResult struct {
	// Fix is the fix after the change. Applied is true after an apply and
	// false after an undo.
	Fix DoctorFix `json:"fix"`
	// Previous is the value before this change.
	Previous string `json:"previous"`
	// Value is the value after this change.
	Value string `json:"value"`
}

// The codes of the doctor routes.
const (
	// CodeCheckNotFound: the doctor has no check with this ID. The status is
	// 404.
	CodeCheckNotFound = "check_not_found"
	// CodeFixNotFound: the doctor has no fix with this ID. The status is 404.
	CodeFixNotFound = "fix_not_found"
	// CodeFixTokenInvalid: the token is missing, is not the token of the
	// last preview of the fix, was used, or is too old. The status is 400.
	CodeFixTokenInvalid = "fix_token_invalid"
	// CodeFixNotApplied: the undo journal holds no entry for the fix, so
	// there is nothing to undo. The status is 409.
	CodeFixNotApplied = "fix_not_applied"
	// CodeFixRefused: the fix cannot change the value now, for the reason
	// that the message gives: a policy of the organisation sets it, Windows
	// refuses the change without administrator rights, the value is not one
	// that the fix changes, or the value changed after the apply, so an
	// undo would overwrite that change. The status is 409.
	CodeFixRefused = "fix_refused"
)

package doctor

import (
	"fmt"

	"github.com/bambash/spork/internal/api/apitypes"
)

// WarnsForC is the number of warn findings that makes the grade C without a
// fail finding.
const WarnsForC = 3

// Grade sums up the findings. The rule:
//
//   - C: at least one finding has the status fail, or at least WarnsForC
//     findings have the status warn.
//   - B: at least one and fewer than WarnsForC findings have the status
//     warn, and none has the status fail.
//   - A: every finding has the status ok or info. A run with no findings
//     is A as well.
//
// The status info never lowers the grade. The grade is a prompt to look,
// not a score.
//
// Grade also returns the reason in one sentence, and the deductions: the
// check IDs of the fail findings, then those of the warn findings, each in
// the order of the findings. The deductions are never nil.
func Grade(findings []apitypes.DoctorFinding) (apitypes.DoctorGrade, string, []string) {
	var fails, warns []string
	for _, f := range findings {
		switch f.Status {
		case apitypes.DoctorFail:
			fails = append(fails, f.Check)
		case apitypes.DoctorWarn:
			warns = append(warns, f.Check)
		}
	}
	deductions := append(append([]string{}, fails...), warns...)
	switch {
	case len(fails) > 0 && len(warns) > 0:
		return apitypes.DoctorGradeC, failed(len(fails)) + " and " + needLook(len(warns)) + ".", deductions
	case len(fails) > 0:
		return apitypes.DoctorGradeC, failed(len(fails)) + ".", deductions
	case len(warns) >= WarnsForC:
		return apitypes.DoctorGradeC, needLook(len(warns)) + ".", deductions
	case len(warns) > 0:
		return apitypes.DoctorGradeB, needLook(len(warns)) + ".", deductions
	}
	return apitypes.DoctorGradeA, "No check found a problem.", deductions
}

func failed(n int) string {
	if n == 1 {
		return "1 check failed"
	}
	return fmt.Sprintf("%d checks failed", n)
}

func needLook(n int) string {
	if n == 1 {
		return "1 check needs a look"
	}
	return fmt.Sprintf("%d checks need a look", n)
}

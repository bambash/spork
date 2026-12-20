package doctor

import (
	"reflect"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

func TestGradeBoundaries(t *testing.T) {
	finding := func(id string, s apitypes.DoctorStatus) apitypes.DoctorFinding {
		return apitypes.DoctorFinding{Check: id, Status: s}
	}
	ok, info := apitypes.DoctorOK, apitypes.DoctorInfo
	warn, fail := apitypes.DoctorWarn, apitypes.DoctorFail
	tests := []struct {
		name       string
		findings   []apitypes.DoctorFinding
		grade      apitypes.DoctorGrade
		reason     string
		deductions []string
	}{
		{"none", nil, apitypes.DoctorGradeA, "No check found a problem.", []string{}},
		{"ok, ok", []apitypes.DoctorFinding{finding("a", ok), finding("b", ok)}, apitypes.DoctorGradeA, "No check found a problem.", []string{}},
		{"ok, info, info", []apitypes.DoctorFinding{finding("a", ok), finding("b", info), finding("c", info)}, apitypes.DoctorGradeA, "No check found a problem.", []string{}},
		{"1 warn", []apitypes.DoctorFinding{finding("w1", warn)}, apitypes.DoctorGradeB, "1 check needs a look.", []string{"w1"}},
		{"2 warns", []apitypes.DoctorFinding{finding("w1", warn), finding("w2", warn)}, apitypes.DoctorGradeB, "2 checks need a look.", []string{"w1", "w2"}},
		{"3 warns", []apitypes.DoctorFinding{finding("w1", warn), finding("w2", warn), finding("w3", warn)}, apitypes.DoctorGradeC, "3 checks need a look.", []string{"w1", "w2", "w3"}},
		{"1 fail", []apitypes.DoctorFinding{finding("f1", fail)}, apitypes.DoctorGradeC, "1 check failed.", []string{"f1"}},
		{"warn and fail", []apitypes.DoctorFinding{finding("w1", warn), finding("f1", fail)}, apitypes.DoctorGradeC, "1 check failed and 1 check needs a look.", []string{"f1", "w1"}},
		{"2 fails", []apitypes.DoctorFinding{finding("f1", fail), finding("f2", fail)}, apitypes.DoctorGradeC, "2 checks failed.", []string{"f1", "f2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			grade, reason, deductions := Grade(tt.findings)
			if grade != tt.grade || reason != tt.reason {
				t.Errorf("Grade = %s %q, want %s %q", grade, reason, tt.grade, tt.reason)
			}
			if deductions == nil || !reflect.DeepEqual(deductions, tt.deductions) {
				t.Errorf("deductions = %#v, want %#v", deductions, tt.deductions)
			}
		})
	}
}

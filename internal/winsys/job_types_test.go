package winsys

import (
	"errors"
	"testing"
)

// This file has no build constraint: the name form is plain text code, and
// the nil checks give the same error on every system.
func TestValidJobName(t *testing.T) {
	valid := "spork-group-0123456789abcdef0123456789abcdef"
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"the form with digits and lowercase letters", valid, true},
		{"all zeros", "spork-group-00000000000000000000000000000000", true},
		{"all letters a to f", "spork-group-ffffffffffffffffffffffffffffffff", true},
		{"empty", "", false},
		{"the prefix only", "spork-group-", false},
		{"31 digits", "spork-group-0123456789abcdef0123456789abcde", false},
		{"33 digits", "spork-group-0123456789abcdef0123456789abcdef0", false},
		{"uppercase digit letters", "spork-group-0123456789ABCDEF0123456789ABCDEF", false},
		{"a letter after f", "spork-group-0123456789abcdef0123456789abcdeg", false},
		{"a path separator", "spork-group-0123456789abcdef0123456789abcd\\", false},
		{"the Global namespace", `Global\spork-group-0123456789abcdef0123456789abcdef`, false},
		{"the Local namespace", `Local\spork-group-0123456789abcdef0123456789abcdef`, false},
		{"a trailing newline", valid + "\n", false},
		{"another prefix", "spork-other-0123456789abcdef0123456789abcdef", false},
		{"a name of a file", "x", false},
		{"a state-file name", "Global\\x", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidJobName(tt.in); got != tt.want {
				t.Errorf("ValidJobName(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// Every method of a nil *Job returns ErrNilHandle on every system, and no
// method reaches the system first. The Process argument of Contains is nil
// too.
func TestJobMethodsOnANilPointer(t *testing.T) {
	var job *Job
	calls := []struct {
		name string
		call func() error
	}{
		{"Assign", func() error { return job.Assign(1) }},
		{"Contains", func() error { _, err := job.Contains(&Process{}); return err }},
		{"ProcessIDs", func() error { _, err := job.ProcessIDs(); return err }},
		{"ActiveProcesses", func() error { _, err := job.ActiveProcesses(); return err }},
		{"InheritableHandle", func() error { _, _, err := job.InheritableHandle(); return err }},
		{"Terminate", func() error { return job.Terminate(1) }},
		{"Close", func() error { return job.Close() }},
		{"Contains with a nil process", func() error { _, err := (&Job{}).Contains(nil); return err }},
	}
	for _, tt := range calls {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if !errors.Is(err, ErrNilHandle) {
				t.Errorf("error = %v, want ErrNilHandle", err)
			}
			if errors.Is(err, ErrUnsupported) {
				t.Errorf("error = %v, which is also ErrUnsupported: the error must be the same on every system", err)
			}
		})
	}
}

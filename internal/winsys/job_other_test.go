//go:build !windows

package winsys

import (
	"errors"
	"testing"
)

func TestEveryJobCallIsUnsupported(t *testing.T) {
	job := &Job{}
	process := &Process{}
	calls := map[string]func() error{
		"CreateJob":         func() error { _, err := CreateJob("spork-group-00000000000000000000000000000000"); return err },
		"OpenJob":           func() error { _, err := OpenJob("spork-group-00000000000000000000000000000000"); return err },
		"Assign":            func() error { return job.Assign(1) },
		"Contains":          func() error { _, err := job.Contains(process); return err },
		"ProcessIDs":        func() error { _, err := job.ProcessIDs(); return err },
		"ActiveProcesses":   func() error { _, err := job.ActiveProcesses(); return err },
		"InheritableHandle": func() error { _, _, err := job.InheritableHandle(); return err },
		"Terminate":         func() error { return job.Terminate(1) },
		"Close":             func() error { return job.Close() },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: error = %v, want ErrUnsupported", name, err)
		}
	}
}

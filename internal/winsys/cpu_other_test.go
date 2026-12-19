//go:build !windows

package winsys

import (
	"errors"
	"testing"
)

func TestEveryProcessorCallIsUnsupported(t *testing.T) {
	calls := map[string]func() error{
		"ProcessorName":         func() error { _, err := ProcessorName(); return err },
		"ProcessorCores":        func() error { _, err := ProcessorCores(); return err },
		"ProcessorArchitecture": func() error { _, err := ProcessorArchitecture(); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: error = %v, want ErrUnsupported", name, err)
		}
	}
}

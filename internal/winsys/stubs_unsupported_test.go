//go:build !windows && !linux

package winsys

import (
	"errors"
	"testing"
)

// TestStubsOfUnsupportedSystems checks that the readers of the memory and the
// disk return ErrUnsupported on a system that is neither Windows nor Linux. No
// CI system runs this file: the Linux and the Windows jobs skip it. Run
// `GOOS=darwin go vet ./internal/winsys/` to type-check it.
func TestStubsOfUnsupportedSystems(t *testing.T) {
	if _, err := Memory(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Memory: error = %v, want ErrUnsupported", err)
	}
	if _, err := DiskFreeSpace("/"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("DiskFreeSpace: error = %v, want ErrUnsupported", err)
	}
}

//go:build !windows && !linux

package winsys

import (
	"errors"
	"testing"
)

// TestMemoryForIsUnsupportedWhereMemoryIs checks that MemoryFor returns
// ErrUnsupported on a system that is neither Windows nor Linux, as Memory does.
// Run `GOOS=darwin go vet ./internal/winsys/` to type-check this file.
func TestMemoryForIsUnsupportedWhereMemoryIs(t *testing.T) {
	if _, err := MemoryFor(1); !errors.Is(err, ErrUnsupported) {
		t.Errorf("MemoryFor: error = %v, want ErrUnsupported", err)
	}
}

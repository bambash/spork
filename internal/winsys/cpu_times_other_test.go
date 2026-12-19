//go:build !windows

package winsys

import (
	"errors"
	"testing"
)

func TestSystemCPUTimesIsUnsupported(t *testing.T) {
	if _, err := SystemCPUTimes(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SystemCPUTimes: error = %v, want ErrUnsupported", err)
	}
}

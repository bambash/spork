package daemon

import (
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/telemetry"
	"github.com/bambash/spork/internal/winsys"
)

// TestHeldMemoryGivesTheGPUNumberAndNoRAM checks that the fleet gets the GPU
// number of a read and no RAM number, as D1312 says. The numbers are invented.
func TestHeldMemoryGivesTheGPUNumberAndNoRAM(t *testing.T) {
	gpu, ram := int64(55), int64(3)
	read := func([]proc.Identity) (telemetry.ProcessMemory, error) {
		return telemetry.ProcessMemory{GPUBytes: &gpu, RAMBytes: &ram}, nil
	}
	gotGPU, gotRAM, err := heldMemoryWith(read, slog.New(slog.NewTextHandler(io.Discard, nil)))(nil)
	if err != nil {
		t.Fatalf("heldMemoryWith: %v", err)
	}
	if gotGPU == nil || *gotGPU != gpu {
		t.Errorf("GPU = %v, want %d", gotGPU, gpu)
	}
	if gotRAM != nil {
		t.Errorf("RAM = %d, want none: the working set is not an honest number on Windows", *gotRAM)
	}
}

// TestHeldMemoryIsEmptyWithoutCounters checks that a system with no counters
// gives no numbers and no error.
func TestHeldMemoryIsEmptyWithoutCounters(t *testing.T) {
	read := func([]proc.Identity) (telemetry.ProcessMemory, error) {
		return telemetry.ProcessMemory{}, winsys.ErrUnsupported
	}
	gotGPU, gotRAM, err := heldMemoryWith(read, slog.New(slog.NewTextHandler(io.Discard, nil)))(nil)
	if err != nil || gotGPU != nil || gotRAM != nil {
		t.Errorf("heldMemoryWith = (%v, %v, %v), want no numbers and no error", gotGPU, gotRAM, err)
	}
}

// TestHeldMemoryKeepsAnOtherError checks that a failed read reaches the fleet.
func TestHeldMemoryKeepsAnOtherError(t *testing.T) {
	failure := errors.New("the counters did not answer")
	read := func([]proc.Identity) (telemetry.ProcessMemory, error) {
		return telemetry.ProcessMemory{}, failure
	}
	_, _, err := heldMemoryWith(read, slog.New(slog.NewTextHandler(io.Discard, nil)))(nil)
	if !errors.Is(err, failure) {
		t.Errorf("error = %v, want the failure", err)
	}
}

// TestHeldMemoryIsNilInDemoMode checks that the demo engine reads nothing.
func TestHeldMemoryIsNilInDemoMode(t *testing.T) {
	if heldMemory(true, slog.Default()) != nil {
		t.Error("heldMemory in demo mode is not nil")
	}
}

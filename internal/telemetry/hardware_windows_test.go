package telemetry

import (
	"context"
	"os"
	"testing"

	"github.com/bambash/spork/internal/machine"
)

// This test reads the real machine. tools/preflight.ps1 runs it on an RTX
// Spark with SPORK_TEST_HARDWARE=1. It only reads: it runs nvidia-smi with
// the one command of the package and calls the reads of package winsys.
// Compare the logged numbers with Task Manager and with nvidia-smi.
func TestSampleTheRealMachine(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.ps1 runs it with SPORK_TEST_HARDWARE=1")
	}
	folders := machine.Folders{Home: t.TempDir()}
	s := New(Options{Readers: SystemReaders(func() machine.Folders { return folders })})
	ctx, cancel := context.WithTimeout(context.Background(), 3*Interval+Interval/2)
	defer cancel()
	s.Run(ctx)

	latest, ok := s.Latest()
	if !ok {
		t.Fatal("no sample")
	}
	g := latest.GPU
	if g.MemoryTotalBytes == nil || g.UtilizationPercent == nil || g.TemperatureCelsius == nil {
		t.Errorf("GPU = %+v, want the memory, the use and the temperature", g)
	}
	if latest.Memory.AvailableBytes == nil || latest.Memory.CommitLimitBytes == nil {
		t.Errorf("Memory = %+v, want every counter", latest.Memory)
	}
	if latest.CPUUsePercent == nil {
		t.Error("no CPU use after three samples")
	}
	if len(latest.Disks) != 1 || latest.Disks[0].FreeBytes == nil {
		t.Errorf("Disks = %+v, want the home disk", latest.Disks)
	}
	show := func(p *int64) any {
		if p == nil {
			return nil
		}
		return float64(*p) / (1 << 30)
	}
	t.Logf("GPU %q: use %v %%, memory %v of %v GiB, %v C, %v W", g.Name, deref(g.UtilizationPercent),
		show(g.MemoryUsedBytes), show(g.MemoryTotalBytes), deref(g.TemperatureCelsius), deref(g.PowerWatts))
	t.Logf("RAM %v of %v GiB available; commit %v of %v GiB; CPU %v %%; power %s %v",
		show(latest.Memory.AvailableBytes), show(latest.Memory.TotalBytes),
		show(latest.Memory.CommitChargeBytes), show(latest.Memory.CommitLimitBytes),
		deref(latest.CPUUsePercent), latest.Power.Source, derefInt(latest.Power.BatteryPercent))
}

// deref returns the value of a pointer for a log line, or nil.
func deref(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

// derefInt returns the value of a pointer for a log line, or nil.
func derefInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

package telemetry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
)

// vitalsWait is the time that the test gives nvidia-smi for its first line. A
// machine that keeps no NVIDIA driver loaded needs seconds for it.
const vitalsWait = 30 * time.Second

// The bounds of the GPU memory. They are far from the size of any RTX GPU, so
// they catch a wrong unit and name no product.
const (
	leastGPUMemory = int64(2) << 30
	mostGPUMemory  = int64(1) << 40
)

// TestHardwareLinuxVitals samples the vitals of the real machine until the GPU
// has numbers, and compares them with the machine profile. It only reads: it
// runs nvidia-smi with the one command of the package. tools/preflight.sh runs
// it with SPORK_TEST_HARDWARE=1. It logs numbers only, never a name or a text
// of the tool.
func TestHardwareLinuxVitals(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.sh runs it with SPORK_TEST_HARDWARE=1")
	}
	home := t.TempDir()
	folders := func() machine.Folders { return machine.Folders{Home: home} }
	readers := SystemReaders(folders)
	s := New(Options{Readers: readers})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()

	var latest Sample
	noTool := false
	for deadline := time.Now().Add(vitalsWait); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if _, err := readers.GPU.Latest(time.Now()); errors.Is(err, ErrToolMissing) {
			noTool = true
			break
		}
		if sample, ok := s.Latest(); ok && sample.GPU.MemoryTotalBytes != nil {
			latest = sample
			break
		}
	}
	// The sampler ends the tool and returns before the test goes on.
	cancel()
	<-done
	switch {
	case noTool:
		t.Fatal("Spork found no nvidia-smi, so the vitals have no GPU")
	case latest.GPU.MemoryTotalBytes == nil:
		t.Fatalf("nvidia-smi gave no GPU numbers within %s", vitalsWait)
	}

	checkGPUVitals(t, latest.GPU)
	profile, err := machine.New(machine.SystemDeps(folders)).Read(t.Context())
	if err != nil {
		t.Fatalf("read the machine profile: %v", err)
	}
	if profile.GPU == nil {
		t.Error("the machine profile has no GPU, and the vitals have one")
	} else {
		if profile.GPU.MemoryShareBytes != *latest.GPU.MemoryTotalBytes {
			t.Errorf("the GPU memory is %d bytes in the vitals and %d in the profile",
				*latest.GPU.MemoryTotalBytes, profile.GPU.MemoryShareBytes)
		}
		if profile.GPU.Name != latest.GPU.Name {
			t.Error("the vitals and the profile name two GPUs")
		}
	}

	memory := latest.Memory
	if memory.System != apitypes.MemorySystemLinux {
		t.Errorf("the memory system is %q, want %q", memory.System, apitypes.MemorySystemLinux)
	}
	if memory.AvailableBytes == nil || memory.TotalBytes == nil {
		t.Error("the vitals have no RAM")
	} else if *memory.AvailableBytes <= 0 || *memory.AvailableBytes > *memory.TotalBytes {
		t.Errorf("%d of %d bytes of RAM are available", *memory.AvailableBytes, *memory.TotalBytes)
	}
	t.Logf("RAM: %s available of %s", gibText(memory.AvailableBytes), gibText(memory.TotalBytes))

	if len(latest.Disks) != 1 || latest.Disks[0].FreeBytes == nil || latest.Disks[0].TotalBytes == nil {
		t.Errorf("the vitals have %d disks, want the home disk with its sizes", len(latest.Disks))
	} else if disk := latest.Disks[0]; *disk.FreeBytes > *disk.TotalBytes {
		t.Errorf("%d of %d bytes of the disk are free", *disk.FreeBytes, *disk.TotalBytes)
	}
}

// checkGPUVitals checks and logs the numbers of the GPU. The memory must be
// there. A driver can leave out the use, the temperature and the power, so a
// missing one is logged and is no failure.
func checkGPUVitals(t *testing.T, gpu GPU) {
	t.Helper()
	total := *gpu.MemoryTotalBytes
	if total < leastGPUMemory || total > mostGPUMemory {
		t.Errorf("the GPU memory is %d bytes, want %d to %d", total, leastGPUMemory, mostGPUMemory)
	}
	if gpu.MemoryUsedBytes == nil {
		t.Error("the vitals have no used GPU memory")
	} else if *gpu.MemoryUsedBytes < 0 || *gpu.MemoryUsedBytes > total {
		t.Errorf("%d of %d bytes of GPU memory are in use", *gpu.MemoryUsedBytes, total)
	}
	t.Logf("GPU memory: %s used of %s", gibText(gpu.MemoryUsedBytes), gibText(gpu.MemoryTotalBytes))
	for _, reading := range []struct {
		name, unit string
		value      *float64
		most       float64
	}{
		{"GPU use", "%", gpu.UtilizationPercent, 100},
		{"GPU temperature", "C", gpu.TemperatureCelsius, 130},
		{"GPU power", "W", gpu.PowerWatts, 5000},
	} {
		if reading.value == nil {
			t.Logf("%s: the driver gives none", reading.name)
			continue
		}
		if *reading.value < 0 || *reading.value > reading.most {
			t.Errorf("%s is %g %s, want 0 to %g", reading.name, *reading.value, reading.unit, reading.most)
		}
		t.Logf("%s: %g %s", reading.name, *reading.value, reading.unit)
	}
}

// gibText writes a number of bytes in GiB, or says that there is none.
func gibText(n *int64) string {
	if n == nil {
		return "not read"
	}
	return fmt.Sprintf("%.1f GiB", float64(*n)/(1<<30))
}

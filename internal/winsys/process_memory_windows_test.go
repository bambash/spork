package winsys

import (
	"os"
	"sort"
	"testing"
	"time"
)

// The test process reads its own working set, which needs no hardware: its
// working set is above zero.
func TestWorkingSetBytesOfTheTestProcess(t *testing.T) {
	process, err := OpenProcess(uint32(os.Getpid()), ProcessQueryLimited)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer func() { _ = process.Close() }()

	working, err := process.WorkingSetBytes()
	if err != nil {
		t.Fatalf("WorkingSetBytes: %v", err)
	}
	if working == 0 {
		t.Error("WorkingSetBytes = 0 for the test process")
	}
}

// The test reads the GPU counters of the machine once. It reads the real
// counters, so it runs only with SPORK_TEST_HARDWARE=1, and CI skips it.
func TestHardwareGPUProcessMemories(t *testing.T) {
	needHardware(t)

	start := time.Now()
	entries, err := GPUProcessMemories()
	elapsed := time.Since(start)
	t.Logf("GPUProcessMemories took %v", elapsed)
	if err != nil {
		t.Fatalf("GPUProcessMemories: %v", err)
	}
	if len(entries) == 0 {
		t.Log("GPUProcessMemories listed no process")
		return
	}

	// The five largest entries, with no program name in the log.
	sort.Slice(entries, func(i, j int) bool { return entries[i].DedicatedBytes > entries[j].DedicatedBytes })
	for i, entry := range entries {
		if i == 5 {
			break
		}
		t.Logf("process %d, %s: %.2f GiB", entry.PID, entry.Adapter, float64(entry.DedicatedBytes)/(1<<30))
	}
}

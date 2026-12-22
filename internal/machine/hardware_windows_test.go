package machine

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"
)

// This test reads the real machine. tools/preflight.ps1 runs it on an RTX
// Spark with SPORK_TEST_HARDWARE=1. It only reads: it runs nvidia-smi with
// the one query of the package and calls the reads of package winsys.
func TestReadTheRealMachine(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.ps1 runs it with SPORK_TEST_HARDWARE=1")
	}
	// The folder of the test is a temporary one. The test prints no folder.
	folders := Folders{Home: t.TempDir()}
	reader := New(SystemDeps(func() Folders { return folders }))

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	profile, err := reader.Read(ctx)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	checkProfile(t, profile)

	// An RTX Spark runs Windows on Arm, and its GPU shares the memory of the
	// CPU. It has no Linux part.
	if profile.OS != OSWindows {
		t.Errorf("OS = %q, want %q", profile.OS, OSWindows)
	}
	if profile.Architecture != ArchARM64 {
		t.Errorf("Architecture = %q, want %q", profile.Architecture, ArchARM64)
	}
	if profile.MemoryKind != MemoryUnified {
		t.Errorf("MemoryKind = %q, want %q", profile.MemoryKind, MemoryUnified)
	}
	if profile.Linux != nil {
		t.Errorf("the profile of Windows has a Linux part: %+v", *profile.Linux)
	}

	if profile.Device == nil {
		t.Errorf("no device: %+v", profile.DeviceAbsent)
	} else {
		if profile.Device.Maker == "" || profile.Device.Model == "" {
			t.Errorf("the device has no maker or no model: %+v", *profile.Device)
		}
		t.Logf("device: %s %s, firmware %s", profile.Device.Maker, profile.Device.Model, profile.Device.FirmwareVersion)
	}
	if processor := profile.Processor; processor == nil {
		t.Errorf("no processor: %+v", profile.ProcessorAbsent)
	} else {
		if processor.Name == "" || processor.Cores < 1 {
			t.Errorf("the processor has no name or no cores: %+v", *processor)
		}
		t.Logf("processor: %s, %d cores, %d logical processors, classes %+v",
			processor.Name, processor.Cores, processor.LogicalProcessors, processor.CoreClasses)
	}
	if profile.Windows == nil {
		t.Errorf("no Windows: %+v", profile.WindowsAbsent)
	} else {
		t.Logf("windows: %s build %d, %s, %s", profile.Windows.Version, profile.Windows.Build,
			profile.Windows.Edition, profile.Windows.Architecture)
	}
	if profile.GPU == nil {
		t.Errorf("no GPU: %+v", profile.GPUAbsent)
	} else {
		if profile.GPU.DriverVersion == "" || profile.GPU.Name == "" {
			t.Errorf("the GPU has no name or no driver version: %+v", *profile.GPU)
		}
		// The firmware sets the share, and an owner can change it. So the
		// test checks that the value is sane, and compares it with an exact
		// size only when the person who runs the test says what to expect.
		if profile.GPU.MemoryShareBytes < gib {
			t.Errorf("the GPU share is %d bytes, want 1 GiB at least", profile.GPU.MemoryShareBytes)
		}
		if expect := os.Getenv("SPORK_TEST_EXPECT_SHARE_GIB"); expect != "" {
			gibs, err := strconv.ParseInt(expect, 10, 64)
			if err != nil || gibs <= 0 {
				t.Fatalf("SPORK_TEST_EXPECT_SHARE_GIB = %q, want a whole number of GiB", expect)
			}
			if want := gibs * gib; profile.GPU.MemoryShareBytes != want {
				t.Errorf("the GPU share is %d bytes, want %d (SPORK_TEST_EXPECT_SHARE_GIB=%s)", profile.GPU.MemoryShareBytes, want, expect)
			}
		}
		t.Logf("gpu: %s, driver %s, share %d bytes", profile.GPU.Name, profile.GPU.DriverVersion, profile.GPU.MemoryShareBytes)
	}
	if profile.NPU != nil {
		t.Logf("npu: %s", profile.NPU.Name)
	}
	if profile.Memory == nil {
		t.Errorf("no memory: %+v", profile.MemoryAbsent)
	} else {
		if profile.Memory.VisibleBytes < 512*mib {
			t.Errorf("Windows sees %d bytes, want 512 MiB at least", profile.Memory.VisibleBytes)
		}
		// The share and the memory that Windows sees are parts of one
		// memory. Together they are a size that a laptop can have.
		if profile.GPU != nil && profile.GPU.MemoryShareBytes+profile.Memory.VisibleBytes > 1<<40 {
			t.Errorf("the share (%d bytes) and the memory that Windows sees (%d bytes) are more than 1 TiB together",
				profile.GPU.MemoryShareBytes, profile.Memory.VisibleBytes)
		}
		t.Logf("memory that Windows sees: %d bytes", profile.Memory.VisibleBytes)
	}
	if profile.PageFiles == nil {
		t.Errorf("no page files: %+v", profile.PageFilesAbsent)
	} else {
		t.Logf("page files: %d settings, %d existing", len(profile.PageFiles.Settings), len(profile.PageFiles.Existing))
	}
	for _, disk := range profile.Disks {
		t.Logf("a disk of Spork: %d bytes free of %d", disk.FreeBytes, disk.TotalBytes)
	}
	if len(profile.Disks) != 1 || len(profile.FoldersWithoutDisk) != 0 {
		t.Errorf("want one disk for the home folder: %d disks, %d folders without one", len(profile.Disks), len(profile.FoldersWithoutDisk))
	}
	// Any RTX Spark passes. The verdict is "spark" exactly when the device
	// is on the confirmed list, and "spark_untested" for every other one.
	switch {
	case profile.Verdict.Kind != VerdictSpark && profile.Verdict.Kind != VerdictSparkUntested:
		t.Errorf("the verdict is %q (%s), want %q or %q on an RTX Spark",
			profile.Verdict.Kind, profile.Verdict.Reason, VerdictSpark, VerdictSparkUntested)
	case profile.Device != nil && isConfirmed(*profile.Device) != (profile.Verdict.Kind == VerdictSpark):
		t.Errorf("the device is confirmed: %t, and the verdict is %q", isConfirmed(*profile.Device), profile.Verdict.Kind)
	}
	t.Logf("verdict: %s; the read took %v", profile.Verdict.Kind, elapsed)
	// The tool can take seconds on its first start. The limits of the
	// package are the limit of the test, and the time is logged.
	if limit := ToolTimeout + DiskTimeout + time.Second; elapsed > limit {
		t.Errorf("Read took %v, want %v at most", elapsed, limit)
	}
}

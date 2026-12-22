package fit

import (
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// sampleAt returns a vitals sample with the given live counters, a home disk
// and a models disk. A nil argument is a reading that was not taken.
func sampleAt(at time.Time, avail, commit, limit, home int64, gpuTotal, winTotal *int64) apitypes.Vitals {
	return apitypes.Vitals{
		At:  at,
		GPU: apitypes.VitalsGPU{MemoryTotalBytes: gpuTotal},
		Memory: apitypes.VitalsMemory{
			AvailableBytes:    ptr(avail),
			TotalBytes:        winTotal,
			CommitChargeBytes: ptr(commit),
			CommitLimitBytes:  ptr(limit),
		},
		Disks: []apitypes.VitalsDisk{
			{Role: apitypes.MachineFolderHome, FreeBytes: ptr(home)},
			{Role: apitypes.MachineFolderModels, FreeBytes: ptr(int64(1))},
		},
	}
}

// TestMachineFromSamplesSystem checks that one Linux sample in the window makes
// the machine Linux, and that a sample without a system is Windows.
func TestMachineFromSamplesSystem(t *testing.T) {
	at := func(d time.Duration, linux bool) apitypes.Vitals {
		s := sampleAt(sampleStart.Add(d), 20480*mib, 10240*mib, 129526*mib, 512000*mib, ptr(int64(81920*mib)), ptr(int64(46000*mib)))
		if linux {
			s.Memory.System = apitypes.MemorySystemLinux
		}
		return s
	}

	cases := []struct {
		name    string
		samples []apitypes.Vitals
		since   time.Time
		want    System
	}{
		{"no system", []apitypes.Vitals{at(0, false)}, sampleStart, SystemWindows},
		{"one Linux sample in the window", []apitypes.Vitals{at(0, false), at(time.Second, true)}, sampleStart, SystemLinux},
		// The Linux sample is before since, so the window holds Windows only.
		{"Linux sample before the window", []apitypes.Vitals{at(0, true), at(time.Second, false)}, sampleStart.Add(time.Second / 2), SystemWindows},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, ok := MachineFromSamples(tc.samples, tc.since, apitypes.MachineFolderModels)
			if !ok {
				t.Fatal("no window")
			}
			if m.System != tc.want {
				t.Errorf("system %q, want %q", m.System, tc.want)
			}
		})
	}
}

var sampleStart = time.Date(2026, time.December, 21, 10, 0, 0, 0, time.UTC)

// TestMachineFromSamplesWorstValues checks that each live counter takes its
// worst value over the window, and that the capacities come from the newest sample.
func TestMachineFromSamplesWorstValues(t *testing.T) {
	samples := []apitypes.Vitals{
		sampleAt(sampleStart, 20480*mib, 10240*mib, 129526*mib, 512000*mib, ptr(int64(81920*mib)), ptr(int64(46000*mib))),
		sampleAt(sampleStart.Add(10*time.Second), 8192*mib, 14336*mib, 120000*mib, 400000*mib, ptr(int64(81920*mib)), ptr(int64(46000*mib))),
		sampleAt(sampleStart.Add(20*time.Second), 16384*mib, 12000*mib, 129526*mib, 450000*mib, ptr(int64(98304*mib)), ptr(int64(31222*mib))),
	}
	m, ok := MachineFromSamples(samples, sampleStart, apitypes.MachineFolderHome)
	if !ok {
		t.Fatal("no machine from three samples")
	}
	if m.AvailableRAMBytes == nil || *m.AvailableRAMBytes != 8192*mib {
		t.Errorf("available RAM %v, want the least, 8192 MiB", m.AvailableRAMBytes)
	}
	if m.CommitChargeBytes == nil || *m.CommitChargeBytes != 14336*mib {
		t.Errorf("commit charge %v, want the greatest, 14336 MiB", m.CommitChargeBytes)
	}
	if m.CommitLimitBytes == nil || *m.CommitLimitBytes != 120000*mib {
		t.Errorf("commit limit %v, want the least, 120000 MiB", m.CommitLimitBytes)
	}
	if m.DiskFreeBytes == nil || *m.DiskFreeBytes != 400000*mib {
		t.Errorf("disk free %v, want the least home disk, 400000 MiB", m.DiskFreeBytes)
	}
	if m.GPUShareBytes != 98304*mib {
		t.Errorf("GPU share %d, want the newest, 98304 MiB", m.GPUShareBytes)
	}
	if m.WindowsRAMBytes != 31222*mib {
		t.Errorf("Windows RAM %d, want the newest, 31222 MiB", m.WindowsRAMBytes)
	}
}

// TestMachineFromSamplesSince checks that samples before since are ignored, and
// that a window with no sample gives false.
func TestMachineFromSamplesSince(t *testing.T) {
	samples := []apitypes.Vitals{
		sampleAt(sampleStart, 1*mib, 10240*mib, 129526*mib, 512000*mib, nil, nil),
		sampleAt(sampleStart.Add(30*time.Second), 5000*mib, 10240*mib, 129526*mib, 512000*mib, nil, nil),
	}
	t.Run("the sample before since is ignored", func(t *testing.T) {
		m, ok := MachineFromSamples(samples, sampleStart.Add(20*time.Second), apitypes.MachineFolderHome)
		if !ok {
			t.Fatal("no machine")
		}
		if m.AvailableRAMBytes == nil || *m.AvailableRAMBytes != 5000*mib {
			t.Errorf("available RAM %v, want 5000 MiB", m.AvailableRAMBytes)
		}
	})
	t.Run("no sample gives false", func(t *testing.T) {
		if _, ok := MachineFromSamples(samples, sampleStart.Add(time.Hour), apitypes.MachineFolderHome); ok {
			t.Error("ok for a window with no sample")
		}
		if _, ok := MachineFromSamples(nil, sampleStart, apitypes.MachineFolderHome); ok {
			t.Error("ok for no samples")
		}
	})
}

// TestMachineFromSamplesNullReadings checks that a reading null in every sample
// stays unread, that a null in some samples gives the worst known value, and
// that a negative reading makes the reading unknown.
func TestMachineFromSamplesNullReadings(t *testing.T) {
	t.Run("null in every sample", func(t *testing.T) {
		s := sampleAt(sampleStart, 0, 0, 0, 0, nil, nil)
		s.Memory = apitypes.VitalsMemory{}
		s.Disks = nil
		m, ok := MachineFromSamples([]apitypes.Vitals{s, s}, sampleStart, apitypes.MachineFolderHome)
		if !ok {
			t.Fatal("no machine")
		}
		if m.AvailableRAMBytes != nil || m.CommitChargeBytes != nil || m.CommitLimitBytes != nil || m.DiskFreeBytes != nil {
			t.Errorf("live counters %v %v %v %v, want all nil", m.AvailableRAMBytes, m.CommitChargeBytes, m.CommitLimitBytes, m.DiskFreeBytes)
		}
		if m.GPUShareBytes != 0 || m.WindowsRAMBytes != 0 {
			t.Errorf("capacities %d %d, want 0", m.GPUShareBytes, m.WindowsRAMBytes)
		}
	})
	t.Run("null in some samples", func(t *testing.T) {
		a := sampleAt(sampleStart, 0, 10240*mib, 129526*mib, 512000*mib, nil, nil)
		a.Memory.AvailableBytes = nil
		b := sampleAt(sampleStart.Add(time.Second), 8192*mib, 10240*mib, 129526*mib, 512000*mib, nil, nil)
		c := sampleAt(sampleStart.Add(2*time.Second), 9000*mib, 10240*mib, 129526*mib, 512000*mib, nil, nil)
		m, _ := MachineFromSamples([]apitypes.Vitals{a, b, c}, sampleStart, apitypes.MachineFolderHome)
		if m.AvailableRAMBytes == nil || *m.AvailableRAMBytes != 8192*mib {
			t.Errorf("available RAM %v, want the worst known, 8192 MiB", m.AvailableRAMBytes)
		}
	})
	t.Run("a negative reading makes it unknown", func(t *testing.T) {
		a := sampleAt(sampleStart, -1, 10240*mib, 129526*mib, 512000*mib, nil, nil)
		b := sampleAt(sampleStart.Add(time.Second), 8192*mib, 10240*mib, 129526*mib, 512000*mib, nil, nil)
		m, _ := MachineFromSamples([]apitypes.Vitals{a, b}, sampleStart, apitypes.MachineFolderHome)
		if m.AvailableRAMBytes != nil {
			t.Errorf("available RAM %v, want nil", *m.AvailableRAMBytes)
		}
	})
}

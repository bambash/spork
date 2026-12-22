package fit

import (
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestMachineFromCarriesTheSystem checks that the memory system of the vitals
// sample reaches the machine, and that a sample without one is Windows.
func TestMachineFromCarriesTheSystem(t *testing.T) {
	profile := apitypes.MachineProfile{}
	for _, tc := range []struct {
		name string
		sys  apitypes.MemorySystem
		want System
	}{
		{"absent", "", SystemWindows},
		{"linux", apitypes.MemorySystemLinux, SystemLinux},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &apitypes.Vitals{Memory: apitypes.VitalsMemory{System: tc.sys}}
			if m := MachineFrom(profile, v, apitypes.MachineFolderModels); m.System != tc.want {
				t.Errorf("system %q, want %q", m.System, tc.want)
			}
		})
	}
}

func TestMachineFrom(t *testing.T) {
	profile := apitypes.MachineProfile{
		GPU:    &apitypes.MachineGPU{MemoryShareBytes: 98304 * mib},
		Memory: &apitypes.MachineMemory{VisibleBytes: 31222 * mib},
	}
	vitals := &apitypes.Vitals{
		Memory: apitypes.VitalsMemory{
			AvailableBytes:    ptr(int64(20480 * mib)),
			CommitChargeBytes: ptr(int64(10240 * mib)),
			CommitLimitBytes:  ptr(int64(129526 * mib)),
		},
		Disks: []apitypes.VitalsDisk{
			{Role: apitypes.MachineFolderHome, FreeBytes: ptr(int64(100 * mib))},
			{Role: apitypes.MachineFolderModels, FreeBytes: ptr(int64(512000 * mib))},
		},
	}

	t.Run("reads the profile and the vitals", func(t *testing.T) {
		m := MachineFrom(profile, vitals, apitypes.MachineFolderModels)
		if m.GPUShareBytes != 98304*mib || m.WindowsRAMBytes != 31222*mib {
			t.Errorf("share %d, Windows RAM %d", m.GPUShareBytes, m.WindowsRAMBytes)
		}
		if m.AvailableRAMBytes == nil || *m.AvailableRAMBytes != 20480*mib {
			t.Errorf("available RAM %v", m.AvailableRAMBytes)
		}
		if m.CommitChargeBytes == nil || *m.CommitChargeBytes != 10240*mib {
			t.Errorf("commit charge %v", m.CommitChargeBytes)
		}
		if m.CommitLimitBytes == nil || *m.CommitLimitBytes != 129526*mib {
			t.Errorf("commit limit %v", m.CommitLimitBytes)
		}
		if m.DiskFreeBytes == nil || *m.DiskFreeBytes != 512000*mib {
			t.Errorf("disk free %v, want the models folder", m.DiskFreeBytes)
		}
	})

	t.Run("the disk follows the role", func(t *testing.T) {
		m := MachineFrom(profile, vitals, apitypes.MachineFolderHome)
		if m.DiskFreeBytes == nil || *m.DiskFreeBytes != 100*mib {
			t.Errorf("disk free %v, want the home folder", m.DiskFreeBytes)
		}
	})

	t.Run("a role with no disk leaves the disk unread", func(t *testing.T) {
		m := MachineFrom(profile, vitals, apitypes.MachineFolderExtraModels)
		if m.DiskFreeBytes != nil {
			t.Errorf("disk free %v, want nil", *m.DiskFreeBytes)
		}
	})

	t.Run("no vitals leaves the live counters unread", func(t *testing.T) {
		m := MachineFrom(profile, nil, apitypes.MachineFolderModels)
		if m.GPUShareBytes != 98304*mib || m.WindowsRAMBytes != 31222*mib {
			t.Errorf("share %d, Windows RAM %d", m.GPUShareBytes, m.WindowsRAMBytes)
		}
		if m.AvailableRAMBytes != nil || m.CommitChargeBytes != nil || m.CommitLimitBytes != nil || m.DiskFreeBytes != nil {
			t.Errorf("a live counter was read without vitals: %+v", m)
		}
	})

	t.Run("an empty profile reads nothing", func(t *testing.T) {
		m := MachineFrom(apitypes.MachineProfile{}, nil, apitypes.MachineFolderModels)
		if m != (Machine{}) {
			t.Errorf("machine %+v, want the zero value", m)
		}
	})

	t.Run("the sample owns its values", func(t *testing.T) {
		m := MachineFrom(profile, vitals, apitypes.MachineFolderModels)
		*vitals.Memory.AvailableBytes = 1
		if *m.AvailableRAMBytes == 1 {
			t.Errorf("the machine sample shares the pointer of the vitals")
		}
	})
}

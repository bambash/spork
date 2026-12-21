package fit

import "github.com/bambash/spork/internal/api/apitypes"

// MachineFrom returns the machine sample of a machine profile and a vitals
// sample. The profile gives the GPU share and the Windows RAM. The vitals give
// the live counters, and the free space of the disk whose folder has role.
// A nil vitals or a missing reading leaves the field unread.
func MachineFrom(p apitypes.MachineProfile, v *apitypes.Vitals, role apitypes.MachineFolderRole) Machine {
	var m Machine
	if p.GPU != nil {
		m.GPUShareBytes = p.GPU.MemoryShareBytes
	}
	if p.Memory != nil {
		m.WindowsRAMBytes = p.Memory.VisibleBytes
	}
	if v == nil {
		return m
	}
	m.AvailableRAMBytes = copyInt(v.Memory.AvailableBytes)
	m.CommitChargeBytes = copyInt(v.Memory.CommitChargeBytes)
	m.CommitLimitBytes = copyInt(v.Memory.CommitLimitBytes)
	for _, d := range v.Disks {
		if d.Role == role {
			m.DiskFreeBytes = copyInt(d.FreeBytes)
			break
		}
	}
	return m
}

// copyInt returns a copy of a pointer, so the machine sample owns its values.
func copyInt(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

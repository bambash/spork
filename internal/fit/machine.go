package fit

import (
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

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
	if v.Memory.System == apitypes.MemorySystemLinux {
		m.System = SystemLinux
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

// MachineFromSamples returns the machine of a window of vitals samples. The
// window holds the samples whose time is at or after since. The second value
// is false when the window holds no sample.
//
// The capacities come from the newest sample that holds them: the GPU share
// and the Windows RAM. The live counters take the worst value of the window,
// so a label does not change while a person reads it. The least free RAM, the
// least commit limit and the least free disk space are the worst values. The
// greatest commit charge is the worst value. A reading that is null in every
// sample of the window stays unread. A null in some samples leaves the worst
// of the others. A negative reading in any sample leaves the reading unread.
// The limit is then unknown, except the commit limit on Linux, which is left
// out.
//
// The caller must pass a since that is later than the end of the last instance
// by the time that its memory takes to be free. An earlier sample carries that
// memory into the worst values.
func MachineFromSamples(samples []apitypes.Vitals, since time.Time, role apitypes.MachineFolderRole) (Machine, bool) {
	var window []apitypes.Vitals
	for _, s := range samples {
		if !s.At.Before(since) {
			window = append(window, s)
		}
	}
	if len(window) == 0 {
		return Machine{}, false
	}

	var m Machine
	m.GPUShareBytes = newestInt(window, func(s apitypes.Vitals) *int64 { return s.GPU.MemoryTotalBytes })
	m.WindowsRAMBytes = newestInt(window, func(s apitypes.Vitals) *int64 { return s.Memory.TotalBytes })

	m.AvailableRAMBytes = worstOf(window, func(s apitypes.Vitals) *int64 { return s.Memory.AvailableBytes }, false)
	m.CommitChargeBytes = worstOf(window, func(s apitypes.Vitals) *int64 { return s.Memory.CommitChargeBytes }, true)
	m.CommitLimitBytes = worstOf(window, func(s apitypes.Vitals) *int64 { return s.Memory.CommitLimitBytes }, false)
	m.DiskFreeBytes = worstOf(window, func(s apitypes.Vitals) *int64 { return diskFree(s, role) }, false)
	for _, s := range window {
		if s.Memory.System == apitypes.MemorySystemLinux {
			m.System = SystemLinux
			break
		}
	}
	return m, true
}

// newestInt returns the reading of the newest sample that holds one, or 0 when
// no sample does. A capacity that does not change is read from one sample.
func newestInt(window []apitypes.Vitals, get func(apitypes.Vitals) *int64) int64 {
	var out int64
	var at time.Time
	found := false
	for _, s := range window {
		v := get(s)
		if v == nil {
			continue
		}
		if !found || s.At.After(at) {
			out, at, found = *v, s.At, true
		}
	}
	return out
}

// worstOf returns the greatest value when high is true, and the least value
// otherwise, over the samples that hold the reading. It returns nil when no
// sample holds it, or when a sample holds a negative value.
func worstOf(window []apitypes.Vitals, get func(apitypes.Vitals) *int64, high bool) *int64 {
	var best int64
	found := false
	for _, s := range window {
		v := get(s)
		if v == nil {
			continue
		}
		if *v < 0 {
			return nil
		}
		if !found || (high && *v > best) || (!high && *v < best) {
			best, found = *v, true
		}
	}
	if !found {
		return nil
	}
	return &best
}

// diskFree returns the free space of the disk with the role, or nil when the
// sample has no such disk.
func diskFree(s apitypes.Vitals, role apitypes.MachineFolderRole) *int64 {
	for _, d := range s.Disks {
		if d.Role == role {
			return d.FreeBytes
		}
	}
	return nil
}

// copyInt returns a copy of a pointer, so the machine sample owns its values.
func copyInt(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

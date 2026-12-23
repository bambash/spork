package fleet

import "github.com/bambash/spork/internal/fit"

// savedReading is the kept machine reading in the state file (D1517). It holds
// numbers and the name of the memory rules, and nothing that names a machine.
// The kind of GPU memory is not here: the machine profile gives it.
type savedReading struct {
	GPUShareBytes     int64  `json:"gpu_share_bytes"`
	WindowsRAMBytes   int64  `json:"windows_ram_bytes"`
	AvailableRAMBytes *int64 `json:"available_ram_bytes,omitempty"`
	CommitChargeBytes *int64 `json:"commit_charge_bytes,omitempty"`
	CommitLimitBytes  *int64 `json:"commit_limit_bytes,omitempty"`
	DiskFreeBytes     *int64 `json:"disk_free_bytes,omitempty"`
	// System says which memory rules the reading follows.
	System fit.System `json:"system"`
}

// savedReadingOf returns the form of a kept reading in the state file.
func savedReadingOf(m fit.Machine) *savedReading {
	return &savedReading{
		GPUShareBytes: m.GPUShareBytes, WindowsRAMBytes: m.WindowsRAMBytes,
		AvailableRAMBytes: m.AvailableRAMBytes, CommitChargeBytes: m.CommitChargeBytes,
		CommitLimitBytes: m.CommitLimitBytes, DiskFreeBytes: m.DiskFreeBytes,
		System: m.System,
	}
}

// machine returns the reading that the fit model takes.
func (r savedReading) machine() *fit.Machine {
	return &fit.Machine{
		GPUShareBytes: r.GPUShareBytes, WindowsRAMBytes: r.WindowsRAMBytes,
		AvailableRAMBytes: r.AvailableRAMBytes, CommitChargeBytes: r.CommitChargeBytes,
		CommitLimitBytes: r.CommitLimitBytes, DiskFreeBytes: r.DiskFreeBytes,
		System: r.System,
	}
}

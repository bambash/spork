package apitypes

import "time"

// TopicVitals is the topic of the event that the vitals sampler sends for
// each sample, every two seconds. Its data is a Vitals.
const TopicVitals = "vitals.sample"

// Vitals is one sample of the vitals of the machine.
//
// A value that Spork could not read is null, never zero: the reader failed,
// the device reports no such value, or the value needs a second sample.
// Every size is in bytes.
type Vitals struct {
	// At is the time of the sample.
	At time.Time `json:"at"`
	// GPU holds the numbers of the GPU.
	GPU VitalsGPU `json:"gpu"`
	// Memory holds the memory counters of Windows.
	Memory VitalsMemory `json:"memory"`
	// CPUUsePercent is the use of all logical processors together since
	// the sample before, from 0 to 100. It is null in the first sample.
	CPUUsePercent *float64 `json:"cpu_use_percent" tstype:"number | null,required"`
	// Disks has one entry for the disk of the home directory, and one for
	// the disk of the models folder when the settings name one.
	Disks []VitalsDisk `json:"disks"`
	// Power holds the power source and the charge of the battery.
	Power VitalsPower `json:"power"`
}

// VitalsGPU holds the numbers of the GPU, as the NVIDIA tool prints them.
// The GPU is the device with the largest memory size, as in the machine
// profile.
type VitalsGPU struct {
	// Name is the name of the GPU. It is empty when Spork has not read the GPU
	// yet, or when there is none.
	Name string `json:"name"`
	// UtilizationPercent is the part of the last sample period in which
	// the GPU ran work, from 0 to 100.
	UtilizationPercent *float64 `json:"utilization_percent" tstype:"number | null,required"`
	// MemoryUsedBytes is the memory of the GPU in use.
	MemoryUsedBytes *int64 `json:"memory_used_bytes" tstype:"number | null,required"`
	// MemoryTotalBytes is the memory of the GPU. On an RTX Spark it is the
	// share that the firmware gives to the GPU. It stays while the NVIDIA
	// tool is silent, and the other numbers are then null.
	MemoryTotalBytes *int64 `json:"memory_total_bytes" tstype:"number | null,required"`
	// TemperatureCelsius is the temperature of the GPU in degrees Celsius.
	TemperatureCelsius *float64 `json:"temperature_celsius" tstype:"number | null,required"`
	// PowerWatts is the power that the GPU draws, in watts.
	PowerWatts *float64 `json:"power_watts" tstype:"number | null,required"`
}

// VitalsMemory holds the memory counters of Windows. They do not hold the
// share of the GPU. On Linux they hold the counters of the system, or the
// memory limit of Spork when it is smaller.
type VitalsMemory struct {
	// AvailableBytes is the memory that Windows can give out at once.
	AvailableBytes *int64 `json:"available_bytes" tstype:"number | null,required"`
	// TotalBytes is the physical memory that Windows can use.
	TotalBytes *int64 `json:"total_bytes" tstype:"number | null,required"`
	// CommitChargeBytes is the memory that all processes and Windows have
	// committed.
	CommitChargeBytes *int64 `json:"commit_charge_bytes" tstype:"number | null,required"`
	// CommitLimitBytes is the most that can be committed: physical memory
	// plus the page files at their current size.
	CommitLimitBytes *int64 `json:"commit_limit_bytes" tstype:"number | null,required"`
	// System names the system whose memory rules the counters follow. It is
	// "linux" when the counters come from Linux. It is absent on Windows and
	// when the memory was not read. On Linux the two commit numbers are null
	// when the system does not enforce its commit limit.
	System MemorySystem `json:"system,omitempty"`
}

// MemorySystem names the system whose memory rules the counters follow.
type MemorySystem string

// The systems that the memory counters can come from.
const (
	// MemorySystemLinux: the counters come from Linux.
	MemorySystemLinux MemorySystem = "linux"
)

// VitalsDisk is the space of the disk that holds one folder of Spork.
type VitalsDisk struct {
	// Role says which folder: MachineFolderHome or MachineFolderModels.
	Role MachineFolderRole `json:"role"`
	// FreeBytes is the free space that Spork can use.
	FreeBytes *int64 `json:"free_bytes" tstype:"number | null,required"`
	// TotalBytes is the size of the disk.
	TotalBytes *int64 `json:"total_bytes" tstype:"number | null,required"`
}

// VitalsPowerSource says where the machine takes its power from.
type VitalsPowerSource string

// The power sources.
const (
	// VitalsPowerAC: the machine runs on external power.
	VitalsPowerAC VitalsPowerSource = "ac"
	// VitalsPowerBattery: the machine runs on its battery.
	VitalsPowerBattery VitalsPowerSource = "battery"
	// VitalsPowerUnknown: Spork could not read the power source.
	VitalsPowerUnknown VitalsPowerSource = "unknown"
)

// VitalsPower is the power state of the machine.
type VitalsPower struct {
	// Source is the power source.
	Source VitalsPowerSource `json:"source"`
	// BatteryPercent is the charge of the battery, from 0 to 100. It is null
	// on a machine without a battery.
	BatteryPercent *int `json:"battery_percent" tstype:"number | null,required"`
}

// VitalsResponse is the answer of GET /api/v1/vitals.
type VitalsResponse struct {
	// Sample is the last sample. It is null before the first one.
	Sample *Vitals `json:"sample" tstype:"Vitals | null,required"`
}

// VitalsHistoryResponse is the answer of GET /api/v1/vitals/history.
type VitalsHistoryResponse struct {
	// Samples holds the samples of the last ten minutes, oldest first. It
	// is empty before the first sample.
	Samples []Vitals `json:"samples"`
}

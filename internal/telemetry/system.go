package telemetry

import (
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// SystemReaders returns the readers of the real machine: package winsys for
// Windows, and one nvidia-smi for the GPU. folders returns the folders of
// Spork, as machine.FoldersFrom gives them. Nothing runs before the sampler
// runs.
func SystemReaders(folders func() machine.Folders) Readers {
	return Readers{
		GPU:           NewSMI(),
		Memory:        winsys.Memory,
		CPUTimes:      winsys.SystemCPUTimes,
		Power:         winsys.SystemPowerStatus,
		DiskFreeSpace: winsys.DiskFreeSpace,
		Folders:       folders,
	}
}

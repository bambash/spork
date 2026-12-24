// Package telemetry samples the vitals of the machine: the GPU, the memory
// of Windows, the processors, the disks of Spork and the power. A Sampler
// takes a sample every Interval, keeps the samples of the last
// HistoryLength, and publishes each sample on the event hub.
//
// The sampler reads through Readers, so its tests give recorded values and
// run on any system. A reader that fails is logged once. Its values are null
// in the samples until it works again, and never zero. The name and the
// memory size of the GPU stay, because they do not change (D1560-2).
//
// The numbers of the GPU come from one nvidia-smi that runs as long as the
// sampler and prints a line for each device every two seconds. A start of
// the tool for each sample would cost a process start and a start of the
// driver library every two seconds.
//
// The package only reads. It changes no setting of Windows or of the driver.
package telemetry

import (
	"context"
	"log/slog"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

const (
	// Interval is the time between two samples.
	Interval = 2 * time.Second
	// HistoryLength is the time that the history covers.
	HistoryLength = 10 * time.Minute
	// historySize is the number of samples that the history holds.
	historySize = int(HistoryLength / Interval)
)

// The types of a sample are the wire types of the admin API, as in package
// machine. The comments are in package apitypes.
type (
	// Sample is apitypes.Vitals.
	Sample = apitypes.Vitals
	// GPU is apitypes.VitalsGPU.
	GPU = apitypes.VitalsGPU
	// Memory is apitypes.VitalsMemory.
	Memory = apitypes.VitalsMemory
	// Disk is apitypes.VitalsDisk.
	Disk = apitypes.VitalsDisk
	// Power is apitypes.VitalsPower.
	Power = apitypes.VitalsPower
)

// Readers holds what the sampler reads. A nil field means that the sampler
// does not read that part, and its values are null in every sample.
// SystemReaders gives the readers of the real machine.
type Readers struct {
	// GPU gives the numbers of the GPU.
	GPU GPUSource
	// Memory reads the memory counters of Windows.
	Memory func() (winsys.MemoryStatus, error)
	// CPUTimes reads the processor times of the whole machine.
	CPUTimes func() (winsys.CPUTimes, error)
	// Power reads the power source and the charge of the battery.
	Power func() (winsys.PowerStatus, error)
	// DiskFreeSpace reads the space of the volume that holds a folder. The
	// sampler calls it from a goroutine of its own.
	DiskFreeSpace func(path string) (winsys.DiskSpace, error)
	// Folders returns the folders of Spork. The sampler reads the disks of
	// Home and Models, and calls it at each sample, so a change of the
	// settings shows in the next sample.
	Folders func() machine.Folders
}

// GPUSource gives the numbers of the GPU.
type GPUSource interface {
	// Run keeps the numbers fresh until ctx ends. The sampler runs it in a
	// goroutine of its own and waits for it before Run of the sampler
	// returns.
	Run(ctx context.Context)
	// Latest returns the numbers of the GPU as they are at now, or the
	// reason why it has none. With an error, the GPU holds its name and its
	// memory size when they are known, and nothing else.
	Latest(now time.Time) (GPU, error)
}

// Clock is the time source of the sampler.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// After returns a channel that receives once, after d.
	After(d time.Duration) <-chan time.Time
}

// systemClock is the clock of the system.
type systemClock struct{}

// Now returns the time of the system.
func (systemClock) Now() time.Time { return time.Now() }

// After calls time.After.
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Options holds what New needs.
type Options struct {
	// Readers holds what the sampler reads.
	Readers Readers
	// Events gets each sample under apitypes.TopicVitals. Nil means no
	// events.
	Events events.Publisher
	// Logger takes the failures of the readers. Nil means no log.
	Logger *slog.Logger
	// Clock gives the time of the samples and the wait between them. Nil
	// means the clock of the system.
	Clock Clock
}

package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/winsys"
)

// diskWait is the time that a sample waits for the disk of a folder. A
// local disk answers in less than a millisecond. A share on a server that is
// gone can take Windows half a minute.
const diskWait = time.Second

// errDiskLate is the error of a disk that did not answer within diskWait,
// or whose read from an earlier sample has not ended.
var errDiskLate = errors.New("the disk did not answer in time")

// Sampler takes a sample every Interval while Run runs, and keeps the
// samples of the last HistoryLength. Latest and History are safe for use by
// several goroutines while Run runs.
type Sampler struct {
	readers Readers
	events  events.Publisher
	log     *slog.Logger
	clock   Clock
	// diskWait is diskWait. A test makes it short.
	diskWait time.Duration

	// lastCPU and failing belong to the goroutine that takes the samples.
	// lastCPU is the last reading of the processor times, or nil.
	lastCPU *winsys.CPUTimes
	// failing names the readers whose last read failed.
	failing map[string]bool

	// diskMu guards diskBusy, which names the folders whose disk read has
	// not returned.
	diskMu   sync.Mutex
	diskBusy map[string]bool

	// mu guards history.
	mu      sync.Mutex
	history ring
}

// New returns a sampler. It reads nothing before Run.
func New(opts Options) *Sampler {
	s := &Sampler{
		readers:  opts.Readers,
		events:   opts.Events,
		log:      opts.Logger,
		clock:    opts.Clock,
		diskWait: diskWait,
		failing:  map[string]bool{},
		diskBusy: map[string]bool{},
		history:  newRing(historySize),
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if s.clock == nil {
		s.clock = systemClock{}
	}
	return s
}

// Run takes a sample at once and then one every Interval, until ctx ends.
// It runs the GPU source while it runs, and returns after the source has
// returned. Call Run once.
func (s *Sampler) Run(ctx context.Context) {
	var wg sync.WaitGroup
	if s.readers.GPU != nil {
		wg.Go(func() { s.readers.GPU.Run(ctx) })
	}
	defer wg.Wait()
	for {
		s.record(s.take())
		select {
		case <-ctx.Done():
			return
		case <-s.clock.After(Interval):
		}
	}
}

// Latest returns the last sample, and false before the first one.
func (s *Sampler) Latest() (Sample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.history.last()
}

// History returns the samples of the last HistoryLength, oldest first. It
// is never nil.
func (s *Sampler) History() []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.history.all()
}

// record keeps a sample and publishes it. Nobody changes a sample after
// this: every sample holds values of its own.
func (s *Sampler) record(sample Sample) {
	s.mu.Lock()
	s.history.add(sample)
	s.mu.Unlock()
	if s.events != nil {
		s.events.Publish(apitypes.TopicVitals, sample)
	}
}

// take reads every part once and returns the sample.
func (s *Sampler) take() Sample {
	now := s.clock.Now()
	sample := Sample{
		At:    now.UTC(),
		Disks: []Disk{},
		Power: Power{Source: apitypes.VitalsPowerUnknown},
	}
	if gpu := s.readers.GPU; gpu != nil {
		reading, err := gpu.Latest(now)
		s.note("gpu", err)
		// With an error, the reading holds the static facts at most.
		sample.GPU = reading
	}
	if read := s.readers.Memory; read != nil {
		status, err := read()
		if s.note("memory", err) {
			sample.Memory = memoryOf(status)
		}
	}
	if read := s.readers.CPUTimes; read != nil {
		times, err := read()
		if s.note("cpu", err) {
			if s.lastCPU != nil {
				sample.CPUUsePercent = cpuPercent(*s.lastCPU, times)
			}
			s.lastCPU = &times
		} else {
			s.lastCPU = nil
		}
	}
	if read := s.readers.Power; read != nil {
		status, err := read()
		if s.note("power", err) {
			sample.Power = powerOf(status)
		}
	}
	sample.Disks = s.disks()
	return sample
}

// note logs the first failure of a reader and the first success after it,
// and reports whether the read worked. errNotYet is no failure, and it is
// not logged.
func (s *Sampler) note(reader string, err error) bool {
	if err == nil {
		if s.failing[reader] {
			delete(s.failing, reader)
			s.log.Info("a vitals reader works again", "reader", reader)
		}
		return true
	}
	if errors.Is(err, errNotYet) {
		return false
	}
	if !s.failing[reader] {
		s.failing[reader] = true
		s.log.Warn("a vitals reader failed; its values are not known until it works again",
			"reader", reader, "error", err)
	}
	return false
}

// disks reads the disks of the home directory and of the models folder. A
// folder without a path has no entry. A disk that cannot be read has an
// entry with null values.
func (s *Sampler) disks() []Disk {
	disks := []Disk{}
	if s.readers.Folders == nil || s.readers.DiskFreeSpace == nil {
		return disks
	}
	folders := s.readers.Folders()
	for _, folder := range []struct {
		role apitypes.MachineFolderRole
		path string
	}{
		{apitypes.MachineFolderHome, folders.Home},
		{apitypes.MachineFolderModels, folders.Models},
	} {
		if folder.path == "" {
			continue
		}
		disk := Disk{Role: folder.role}
		space, err := s.diskSpace(folder.path)
		if s.note("disk "+string(folder.role), err) {
			disk.FreeBytes = bytesOf(space.FreeBytes)
			disk.TotalBytes = positiveBytes(space.TotalBytes)
		}
		disks = append(disks, disk)
	}
	return disks
}

// diskSpace reads the space of the disk of a folder and waits at most
// s.diskWait. Windows gives no way to end such a read, so a late read goes
// on in its goroutine, and no new read of the same folder starts before it
// returns.
func (s *Sampler) diskSpace(path string) (winsys.DiskSpace, error) {
	s.diskMu.Lock()
	if s.diskBusy[path] {
		s.diskMu.Unlock()
		return winsys.DiskSpace{}, errDiskLate
	}
	s.diskBusy[path] = true
	s.diskMu.Unlock()

	type answer struct {
		space winsys.DiskSpace
		err   error
	}
	// The channel has room for the answer, so a late read never waits.
	answers := make(chan answer, 1)
	go func() {
		space, err := s.readers.DiskFreeSpace(path)
		s.diskMu.Lock()
		delete(s.diskBusy, path)
		s.diskMu.Unlock()
		answers <- answer{space: space, err: err}
	}()
	timer := time.NewTimer(s.diskWait)
	defer timer.Stop()
	select {
	case a := <-answers:
		return a.space, a.err
	case <-timer.C:
		return winsys.DiskSpace{}, errDiskLate
	}
}

// memoryOf turns the memory counters of the system into the values of a
// sample. On Linux the commit numbers are null unless the system enforces its
// commit limit, because a limit that is not enforced says nothing about a
// load.
func memoryOf(status winsys.MemoryStatus) Memory {
	// A memory limit of the control group of Spork holds for the engine, which
	// is a child of Spork, so the smaller number is the RAM of a load.
	if l := status.Linux; l != nil && l.LimitBytes > 0 {
		status.PhysicalTotalBytes = min(status.PhysicalTotalBytes, l.LimitBytes)
		status.PhysicalAvailableBytes = min(status.PhysicalAvailableBytes, l.LimitAvailableBytes)
	}
	memory := Memory{
		AvailableBytes:    bytesOf(status.PhysicalAvailableBytes),
		TotalBytes:        positiveBytes(status.PhysicalTotalBytes),
		CommitChargeBytes: bytesOf(status.CommitChargeBytes),
		CommitLimitBytes:  positiveBytes(status.CommitLimitBytes),
	}
	if status.Linux != nil {
		memory.System = apitypes.MemorySystemLinux
		if !status.Linux.CommitEnforced {
			memory.CommitChargeBytes, memory.CommitLimitBytes = nil, nil
		}
	}
	return memory
}

// powerOf turns the power status of Windows into the values of a sample.
func powerOf(status winsys.PowerStatus) Power {
	power := Power{Source: apitypes.VitalsPowerUnknown}
	switch status.Source {
	case winsys.PowerSourceAC:
		power.Source = apitypes.VitalsPowerAC
	case winsys.PowerSourceBattery:
		power.Source = apitypes.VitalsPowerBattery
	}
	if status.BatteryPercentKnown {
		percent := status.BatteryPercent
		power.BatteryPercent = &percent
	}
	return power
}

// bytesOf returns a size for the wire, or nil when it does not fit.
func bytesOf(size uint64) *int64 {
	if size > math.MaxInt64 {
		return nil
	}
	value := int64(size)
	return &value
}

// positiveBytes is bytesOf for a size that cannot be zero, such as the size
// of a disk: a zero gives nil.
func positiveBytes(size uint64) *int64 {
	if size == 0 {
		return nil
	}
	return bytesOf(size)
}

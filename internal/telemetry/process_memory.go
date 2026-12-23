package telemetry

import (
	"errors"
	"fmt"

	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/winsys"
)

// ProcessMemory is the memory that a set of processes holds. A nil field has
// no reading.
type ProcessMemory struct {
	// GPUBytes is the dedicated GPU memory of the processes on the adapter
	// where they use the most.
	GPUBytes *int64
	// RAMBytes is the sum of the working sets.
	RAMBytes *int64
}

// memoryProcess is an open process, as the reader needs it.
type memoryProcess interface {
	CreationTime() (int64, error)
	WorkingSetBytes() (uint64, error)
	Close() error
}

// ReadProcessMemory reads the memory of the processes. The error joins the
// parts that failed; the parts that worked are in the result. A process that
// has ended, or whose ID now belongs to another process, is left out.
func ReadProcessMemory(ids []proc.Identity) (ProcessMemory, error) {
	return readProcessMemory(ids, openMemoryProcess, winsys.GPUProcessMemories)
}

// openMemoryProcess opens a process for its creation time and its working
// set. It returns a nil interface, not a nil pointer, when the open fails.
func openMemoryProcess(pid uint32) (memoryProcess, error) {
	process, err := winsys.OpenProcess(pid, winsys.ProcessQueryLimited)
	if err != nil {
		return nil, err
	}
	return process, nil
}

// readProcessMemory is ReadProcessMemory with the calls of Windows passed in,
// so that the tests run on every system. open opens one process, and gpu
// reads the GPU counters once.
func readProcessMemory(
	ids []proc.Identity,
	open func(pid uint32) (memoryProcess, error),
	gpu func() ([]winsys.GPUProcessMemory, error),
) (ProcessMemory, error) {
	var (
		errs        []error
		handles     []memoryProcess
		kept        []memoryProcess
		keptPIDs    = map[uint32]bool{}
		ramReadable = true
		gpuReadable = true
	)
	// Every handle stays open until the end of the read, so that no ID can
	// move to another process while it is read. Close errors leave nothing
	// to act on.
	defer func() {
		for _, handle := range handles {
			_ = handle.Close()
		}
	}()

	for _, id := range ids {
		if id.PID <= 0 || keptPIDs[uint32(id.PID)] {
			continue
		}
		pid := uint32(id.PID)
		handle, err := open(pid)
		if errors.Is(err, winsys.ErrProcessNotFound) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("open process %d: %w", pid, err))
			ramReadable, gpuReadable = false, false
			continue
		}
		handles = append(handles, handle)
		created, err := handle.CreationTime()
		if err != nil {
			errs = append(errs, fmt.Errorf("read creation time of process %d: %w", pid, err))
			ramReadable, gpuReadable = false, false
			continue
		}
		if created != id.Created {
			// The ID belongs to another process now: the one we knew has ended.
			continue
		}
		kept = append(kept, handle)
		keptPIDs[pid] = true
	}

	var result ProcessMemory
	if ramReadable && len(kept) > 0 {
		var sum uint64
		for _, handle := range kept {
			working, err := handle.WorkingSetBytes()
			if err != nil {
				errs = append(errs, fmt.Errorf("read working set: %w", err))
				ramReadable = false
				break
			}
			sum += working
		}
		if ramReadable {
			value := int64(sum)
			result.RAMBytes = &value
		}
	}

	if gpuReadable && len(kept) > 0 {
		entries, err := gpu()
		if err != nil {
			errs = append(errs, fmt.Errorf("read GPU process memory: %w", err))
		} else {
			result.GPUBytes = largestAdapterSum(entries, keptPIDs)
		}
	}
	return result, errors.Join(errs...)
}

// largestAdapterSum adds the dedicated memory of the processes in keep for
// each adapter, and returns the largest sum. It returns nil when no entry
// belongs to a process in keep, and also when an entry of such a process is
// unreadable: the sum would then be too low, and a partial sum is never given.
// The sum is never taken over two adapters: a second device, such as an NPU,
// is not added in.
func largestAdapterSum(entries []winsys.GPUProcessMemory, keep map[uint32]bool) *int64 {
	sums := map[string]uint64{}
	for _, entry := range entries {
		if !keep[entry.PID] {
			continue
		}
		if entry.Unreadable {
			return nil
		}
		sums[entry.Adapter] += entry.DedicatedBytes
	}
	if len(sums) == 0 {
		return nil
	}
	var best uint64
	for _, sum := range sums {
		best = max(best, sum)
	}
	value := int64(best)
	return &value
}

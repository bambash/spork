package winsys

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

var (
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	// kernel32 exports GetPerformanceInfo under this name.
	procGetPerformanceInfo = kernel32.NewProc("K32GetPerformanceInfo")
)

// memoryStatusEx is the MEMORYSTATUSEX structure. The blank fields are
// members that this package does not read.
type memoryStatusEx struct {
	length    uint32
	_         uint32 // dwMemoryLoad
	totalPhys uint64
	availPhys uint64
	// ullTotalPageFile, ullAvailPageFile, ullTotalVirtual, ullAvailVirtual,
	// ullAvailExtendedVirtual
	_ [5]uint64
}

// performanceInformation is the PERFORMANCE_INFORMATION structure. The blank
// fields are members that this package does not read. Every count of memory
// is in pages.
type performanceInformation struct {
	size        uint32
	commitTotal uintptr
	commitLimit uintptr
	// CommitPeak, PhysicalTotal, PhysicalAvailable, SystemCache,
	// KernelTotal, KernelPaged, KernelNonpaged
	_        [7]uintptr
	pageSize uintptr
	_        [3]uint32 // HandleCount, ProcessCount, ThreadCount
}

// The size of PERFORMANCE_INFORMATION in the Windows header: ten numbers of
// the size of a pointer and four 32-bit numbers. On a 64-bit system, 4
// unused bytes follow the first 32-bit number and 4 follow the last one,
// which gives 104 bytes.
const performanceInformationSize = 10*unsafe.Sizeof(uintptr(0)) + 4*4 + 2*(unsafe.Sizeof(uintptr(0))-4)

// The sizes of the two structures in the Windows header.
var (
	_ [unsafe.Sizeof(memoryStatusEx{}) - 64]struct{}
	_ [64 - unsafe.Sizeof(memoryStatusEx{})]struct{}

	_ [unsafe.Sizeof(performanceInformation{}) - performanceInformationSize]struct{}
	_ [performanceInformationSize - unsafe.Sizeof(performanceInformation{})]struct{}
)

// MemoryFor is Memory on Windows. Windows has no memory limit of a process
// that Spork reads, so the counters are those of the whole machine.
func MemoryFor(int) (MemoryStatus, error) {
	return Memory()
}

// Memory returns the memory counters of Windows: physical memory, and the
// commit charge with its limit. The counters are for the whole machine.
func Memory() (MemoryStatus, error) {
	if err := findProcs(procGlobalMemoryStatusEx, procGetPerformanceInfo); err != nil {
		return MemoryStatus{}, fmt.Errorf("read memory status: %w", err)
	}
	physical := memoryStatusEx{length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	result, _, callErr := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&physical)))
	if !succeeded(result) {
		return MemoryStatus{}, fmt.Errorf("read memory status: GlobalMemoryStatusEx: %w", lastError(callErr))
	}

	// GlobalMemoryStatusEx reports the commit limit of the calling process,
	// which a job can make smaller. The counters of the whole machine come
	// from GetPerformanceInfo.
	var performance performanceInformation
	performance.size = uint32(unsafe.Sizeof(performance))
	result, _, callErr = procGetPerformanceInfo.Call(
		uintptr(unsafe.Pointer(&performance)),
		unsafe.Sizeof(performance))
	if !succeeded(result) {
		return MemoryStatus{}, fmt.Errorf("read memory status: GetPerformanceInfo: %w", lastError(callErr))
	}
	charge, chargeFits := multiply(uint64(performance.commitTotal), uint64(performance.pageSize))
	limit, limitFits := multiply(uint64(performance.commitLimit), uint64(performance.pageSize))
	if !chargeFits || !limitFits {
		return MemoryStatus{}, fmt.Errorf("read memory status: GetPerformanceInfo: %d and %d pages of %d bytes are more than a 64-bit number of bytes",
			performance.commitTotal, performance.commitLimit, performance.pageSize)
	}
	return MemoryStatus{
		PhysicalTotalBytes:     physical.totalPhys,
		PhysicalAvailableBytes: physical.availPhys,
		CommitChargeBytes:      charge,
		CommitLimitBytes:       limit,
	}, nil
}

// memoryManagementKey is the registry key that holds the page file settings.
const memoryManagementKey = `SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management`

// PageFileSettings returns the page file settings of Windows: one entry for
// each page file that Windows is set to use. The list is empty when the
// machine is set to have no page file. A blank entry of the registry value is
// not a setting, and the list leaves it out.
//
// Windows reads the settings when it starts, so they say what was asked
// for. ExistingPageFiles says which page files Windows uses now, and the
// commit limit of Memory holds their current size.
func PageFileSettings() ([]PageFileSetting, error) {
	var entries []string
	err := readMachineKey(memoryManagementKey, func(key registry.Key) error {
		var err error
		entries, err = registryStrings(key, "PagingFiles")
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read page file settings: %w", err)
	}
	settings, err := parsePagingFiles(entries)
	if err != nil {
		return nil, fmt.Errorf("read page file settings: %w", err)
	}
	return settings, nil
}

// ExistingPageFiles returns the paths of the page files that Windows uses
// now. The list is empty when Windows runs without a page file. A blank entry
// of the registry value is not a path, and the list leaves it out.
func ExistingPageFiles() ([]string, error) {
	var entries []string
	err := readMachineKey(memoryManagementKey, func(key registry.Key) error {
		var err error
		entries, err = registryStrings(key, "ExistingPageFiles")
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read existing page files: %w", err)
	}
	return win32Paths(entries), nil
}

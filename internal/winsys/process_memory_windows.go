package winsys

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pdh                             = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQuery                = pdh.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounter        = pdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData         = pdh.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterArray = pdh.NewProc("PdhGetFormattedCounterArrayW")
	procPdhCloseQuery               = pdh.NewProc("PdhCloseQuery")
	procGetProcessMemoryInfo        = kernel32.NewProc("K32GetProcessMemoryInfo")
)

const (
	// gpuMemoryCounter is the dedicated GPU memory of each process and adapter.
	gpuMemoryCounter = `\GPU Process Memory(*)\Dedicated Usage`
	// pdhFmtLarge asks for the value as a 64-bit integer.
	pdhFmtLarge = 0x00000400
	// pdhMoreData is the status of an array call whose buffer is too small.
	pdhMoreData uint32 = 0x800007D2
	// pdhAttempts is how many times the size call and the buffer call are
	// tried. The process list can grow between the two calls.
	pdhAttempts = 3
)

// pdhError turns the status of a PDH call into an error. A status of zero is
// success. The status is shown in hexadecimal, as the Windows header shows it.
func pdhError(call string, result uintptr) error {
	if code := uint32(result); code != 0 {
		return fmt.Errorf("%s: PDH status 0x%08X", call, code)
	}
	return nil
}

// GPUProcessMemories returns an entry for each process and adapter that the
// GPU counters of Windows list. The counters need no administrator rights.
// The counter is a level, not a rate, so one collection gives the value.
func GPUProcessMemories() ([]GPUProcessMemory, error) {
	if err := findProcs(procPdhOpenQuery, procPdhAddEnglishCounter, procPdhCollectQueryData,
		procPdhGetFormattedCounterArray, procPdhCloseQuery); err != nil {
		return nil, fmt.Errorf("read GPU process memory: %w", err)
	}
	var query uintptr
	result, _, _ := procPdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&query)))
	if err := pdhError("PdhOpenQuery", result); err != nil {
		return nil, fmt.Errorf("read GPU process memory: %w", err)
	}
	defer func() { _, _, _ = procPdhCloseQuery.Call(query) }()

	// The English call takes the counter path in English, whatever the
	// language of Windows is.
	path, err := windows.UTF16PtrFromString(gpuMemoryCounter)
	if err != nil {
		return nil, fmt.Errorf("read GPU process memory: %w", err)
	}
	var counter uintptr
	result, _, _ = procPdhAddEnglishCounter.Call(query, uintptr(unsafe.Pointer(path)), 0,
		uintptr(unsafe.Pointer(&counter)))
	if err := pdhError("PdhAddEnglishCounter", result); err != nil {
		return nil, fmt.Errorf("read GPU process memory: %w", err)
	}
	result, _, _ = procPdhCollectQueryData.Call(query)
	if err := pdhError("PdhCollectQueryData", result); err != nil {
		return nil, fmt.Errorf("read GPU process memory: %w", err)
	}
	return readCounterArray(counter)
}

// readCounterArray reads the formatted array of a counter. The first call
// tells the size, and the second call fills a buffer of that size. The
// buffer is a slice of uint64 and not of a struct with pointers: Windows
// writes the names into it as text, and the collector of Go must not read
// that text as pointers.
func readCounterArray(counter uintptr) ([]GPUProcessMemory, error) {
	for attempt := 0; attempt < pdhAttempts; attempt++ {
		var size, count uint32
		result, _, _ := procPdhGetFormattedCounterArray.Call(counter, pdhFmtLarge,
			uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
		if uint32(result) == 0 {
			// Success without a buffer: the counter has no instances.
			return nil, nil
		}
		if uint32(result) != pdhMoreData {
			return nil, pdhError("PdhGetFormattedCounterArray", result)
		}

		buf := make([]uint64, max(1, (uint64(size)+7)/8))
		bufSize := uint32(len(buf) * 8)
		result, _, _ = procPdhGetFormattedCounterArray.Call(counter, pdhFmtLarge,
			uintptr(unsafe.Pointer(&bufSize)), uintptr(unsafe.Pointer(&count)),
			uintptr(unsafe.Pointer(&buf[0])))
		if uint32(result) == pdhMoreData {
			runtime.KeepAlive(buf)
			continue
		}
		if err := pdhError("PdhGetFormattedCounterArray", result); err != nil {
			runtime.KeepAlive(buf)
			return nil, err
		}

		base := uintptr(unsafe.Pointer(&buf[0]))
		raw := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), len(buf)*8)
		items, err := decodeCounterItems(raw, base, int(count))
		runtime.KeepAlive(buf)
		if err != nil {
			return nil, fmt.Errorf("read GPU process memory: %w", err)
		}
		return gpuEntriesOf(items), nil
	}
	return nil, fmt.Errorf("read GPU process memory: the list kept growing over %d attempts", pdhAttempts)
}

// processMemoryCounters is the PROCESS_MEMORY_COUNTERS structure. The
// working set is the field WorkingSetSize. The other fields are not read.
type processMemoryCounters struct {
	cb             uint32
	pageFaultCount uint32
	// PeakWorkingSetSize comes first, then WorkingSetSize.
	_              uintptr
	workingSetSize uintptr
	// QuotaPeakPagedPoolUsage, QuotaPagedPoolUsage,
	// QuotaPeakNonPagedPoolUsage, QuotaNonPagedPoolUsage, PagefileUsage,
	// PeakPagefileUsage
	_ [6]uintptr
}

// The size of PROCESS_MEMORY_COUNTERS on a 64-bit system: two 32-bit numbers
// and eight pointer-sized numbers.
const processMemoryCountersSize = 2*4 + 8*8

// The sizes of the structure in the Windows header.
var (
	_ [unsafe.Sizeof(processMemoryCounters{}) - processMemoryCountersSize]struct{}
	_ [processMemoryCountersSize - unsafe.Sizeof(processMemoryCounters{})]struct{}
)

// WorkingSetBytes returns the RAM that the process has mapped and resident
// now, mapped files included. It needs ProcessQueryLimited.
func (p *Process) WorkingSetBytes() (uint64, error) {
	if err := findProcs(procGetProcessMemoryInfo); err != nil {
		return 0, fmt.Errorf("read working set: %w", err)
	}
	var counters processMemoryCounters
	counters.cb = uint32(unsafe.Sizeof(counters))
	result, _, callErr := procGetProcessMemoryInfo.Call(uintptr(p.handle),
		uintptr(unsafe.Pointer(&counters)), uintptr(counters.cb))
	if !succeeded(result) {
		return 0, fmt.Errorf("read working set: K32GetProcessMemoryInfo: %w", lastError(callErr))
	}
	return uint64(counters.workingSetSize), nil
}

package winsys

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var procGetLogicalProcessorInformationEx = kernel32.NewProc("GetLogicalProcessorInformationEx")

// firstProcessorKey is the registry key of the first logical processor.
// Windows fills it at every start.
const firstProcessorKey = `HARDWARE\DESCRIPTION\System\CentralProcessor\0`

// ProcessorName returns the name of the processor, as Settings and Task
// Manager show it. The text is as Windows holds it, and some processors pad
// it with spaces. It is empty when Windows holds no such value.
//
// On a machine with more than one processor chip it is the name of the first
// one.
func ProcessorName() (string, error) {
	var name string
	err := readMachineKey(firstProcessorKey, func(key registry.Key) error {
		var err error
		name, err = registryString(key, "ProcessorNameString")
		return err
	})
	if err != nil {
		return "", fmt.Errorf("read processor name: %w", err)
	}
	return name, nil
}

// ProcessorCores returns the counts of the processors of the machine: the
// cores, the logical processors, and the cores of each efficiency class.
//
// The counts come from GetLogicalProcessorInformationEx, which gives one
// record for each core, with the efficiency class of the core and the mask
// of its logical processors. The call covers every processor group. The
// older calls count logical processors only, know no efficiency class, or
// see only the processor group of the calling thread.
//
// The counts are never zero: a list without a core is an error.
func ProcessorCores() (CoreCounts, error) {
	buffer, err := processorCoreRecords()
	if err != nil {
		return CoreCounts{}, fmt.Errorf("read processor cores: GetLogicalProcessorInformationEx: %w", err)
	}
	cores, err := parseProcessorCores(buffer, int(unsafe.Sizeof(uintptr(0))))
	if err != nil {
		return CoreCounts{}, fmt.Errorf("read processor cores: GetLogicalProcessorInformationEx: %w", err)
	}
	counts, err := countCores(cores)
	if err != nil {
		return CoreCounts{}, fmt.Errorf("read processor cores: GetLogicalProcessorInformationEx: %w", err)
	}
	return counts, nil
}

const (
	// coreBufferTries is the number of times that processorCoreRecords
	// gives Windows a buffer. Windows names the size that it needs, and
	// that size grows between two calls only when a processor is added to
	// the running machine.
	coreBufferTries = 3
	// maxCoreBuffer is the largest buffer that processorCoreRecords
	// allocates, in bytes. A core record has 48 bytes, so the limit holds
	// more cores than Windows supports.
	maxCoreBuffer = 1 << 20
)

// processorCoreRecords returns the bytes that
// GetLogicalProcessorInformationEx writes for the processor cores.
func processorCoreRecords() ([]byte, error) {
	if err := findProcs(procGetLogicalProcessorInformationEx); err != nil {
		return nil, err
	}
	// Without a buffer the call fails and gives the size that it needs.
	var size uint32
	result, _, callErr := procGetLogicalProcessorInformationEx.Call(
		relationProcessorCore, 0, uintptr(unsafe.Pointer(&size)))
	if succeeded(result) {
		// Windows had nothing to write.
		return nil, nil
	}
	for try := 1; ; try++ {
		// Every failure but "the buffer is too small" ends the read.
		if err := lastError(callErr); !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil, err
		}
		if try > coreBufferTries {
			return nil, fmt.Errorf("the buffer was too small %d times", coreBufferTries)
		}
		if size == 0 || size > maxCoreBuffer {
			return nil, fmt.Errorf("the buffer that Windows asks for has %d bytes, and this package gives 1 to %d", size, maxCoreBuffer)
		}
		// The records hold 64-bit numbers, so the buffer starts where such a
		// number can start. A slice of bytes does not promise that.
		words := make([]uint64, (size+7)/8)
		capacity := uint32(len(words)) * 8
		size = capacity
		result, _, callErr = procGetLogicalProcessorInformationEx.Call(
			relationProcessorCore,
			uintptr(unsafe.Pointer(&words[0])),
			uintptr(unsafe.Pointer(&size)))
		if succeeded(result) {
			if size > capacity {
				return nil, fmt.Errorf("the call reports %d bytes in a buffer of %d", size, capacity)
			}
			written := unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), capacity)[:size]
			// The copy keeps the bytes and lets the buffer of numbers go.
			return append([]byte(nil), written...), nil
		}
	}
}

// ProcessorArchitecture returns the architecture of the processor that
// Windows runs on.
//
// That is not always the architecture of the calling program: Windows on Arm
// also runs programs that are built for x86 and for x64. Microsoft documents
// the answer of IsWow64Process2 as the architecture of the machine in that
// case too. A test measured the answer for a program that is built for Arm,
// and for no other.
func ProcessorArchitecture() (Architecture, error) {
	var process, native uint16
	if err := windows.IsWow64Process2(windows.CurrentProcess(), &process, &native); err != nil {
		return 0, fmt.Errorf("read processor architecture: IsWow64Process2: %w", err)
	}
	// Zero is IMAGE_FILE_MACHINE_UNKNOWN, which names no architecture.
	if native == 0 {
		return 0, fmt.Errorf("read processor architecture: IsWow64Process2: %w", errNoArchitecture)
	}
	return Architecture(native), nil
}

// errNoArchitecture is the error of ProcessorArchitecture when the call
// succeeds and names no architecture.
var errNoArchitecture = errors.New("the call succeeded and named no architecture")

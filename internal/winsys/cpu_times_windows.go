package winsys

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetSystemTimes = kernel32.NewProc("GetSystemTimes")

// SystemCPUTimes returns the processor times of the whole machine since
// Windows started. See CPUTimes for how to get the use from two readings.
func SystemCPUTimes() (CPUTimes, error) {
	if err := findProcs(procGetSystemTimes); err != nil {
		return CPUTimes{}, fmt.Errorf("read processor times: %w", err)
	}
	var idle, kernel, user windows.Filetime
	result, _, callErr := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)))
	if !succeeded(result) {
		return CPUTimes{}, fmt.Errorf("read processor times: GetSystemTimes: %w", lastError(callErr))
	}
	return CPUTimes{
		Idle:   filetimeDuration(idle.LowDateTime, idle.HighDateTime),
		Kernel: filetimeDuration(kernel.LowDateTime, kernel.HighDateTime),
		User:   filetimeDuration(user.LowDateTime, user.HighDateTime),
	}, nil
}

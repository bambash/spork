package winsys

import (
	"fmt"
	"time"
)

var procGetTickCount64 = kernel32.NewProc("GetTickCount64")

// Uptime returns the time since the last full start of Windows. The count
// goes on through sleep and hibernation, and so through "Shut down" with
// Fast Startup, which hibernates the kernel. Only a restart or a cold start
// resets it.
func Uptime() (time.Duration, error) {
	if err := findProcs(procGetTickCount64); err != nil {
		return 0, fmt.Errorf("read uptime: %w", err)
	}
	// GetTickCount64 cannot fail. Its 64-bit result fits the register of a
	// 64-bit system whole.
	ms, _, _ := procGetTickCount64.Call()
	return time.Duration(ms) * time.Millisecond, nil
}

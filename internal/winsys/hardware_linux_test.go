package winsys

import (
	"fmt"
	"os"
	"syscall"
	"testing"
)

// TestHardwareLinuxMemory compares the memory that Spork reads from
// /proc/meminfo with the numbers of the sysinfo call of the kernel. It only
// reads. tools/preflight.sh runs it with SPORK_TEST_HARDWARE=1.
func TestHardwareLinuxMemory(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.sh runs it with SPORK_TEST_HARDWARE=1")
	}
	status, err := Memory()
	if err != nil {
		t.Fatalf("Memory: %v", err)
	}
	if status.Linux == nil {
		t.Fatal("the memory status has no Linux part")
	}
	var info syscall.Sysinfo_t
	if err := syscall.Sysinfo(&info); err != nil {
		t.Fatalf("sysinfo: %v", err)
	}
	unit := uint64(info.Unit)
	if kernel := info.Totalram * unit; !nearlyEqual(status.PhysicalTotalBytes, kernel) {
		t.Errorf("the RAM is %d bytes, and the kernel says %d", status.PhysicalTotalBytes, kernel)
	}
	if kernel := info.Totalswap * unit; !nearlyEqual(status.Linux.SwapTotalBytes, kernel) {
		t.Errorf("the swap is %d bytes, and the kernel says %d", status.Linux.SwapTotalBytes, kernel)
	}
	if status.PhysicalAvailableBytes == 0 || status.PhysicalAvailableBytes > status.PhysicalTotalBytes {
		t.Errorf("%d of %d bytes of RAM are available", status.PhysicalAvailableBytes, status.PhysicalTotalBytes)
	}
	if status.Linux.SwapFreeBytes > status.Linux.SwapTotalBytes {
		t.Errorf("%d of %d bytes of swap are free", status.Linux.SwapFreeBytes, status.Linux.SwapTotalBytes)
	}
	if status.CommitLimitBytes == 0 {
		t.Error("the commit limit is 0")
	}
	t.Logf("RAM: %s available of %s", gibText(status.PhysicalAvailableBytes), gibText(status.PhysicalTotalBytes))
	t.Logf("swap: %s free of %s", gibText(status.Linux.SwapFreeBytes), gibText(status.Linux.SwapTotalBytes))
	t.Logf("commit limit: %s, enforced: %t", gibText(status.CommitLimitBytes), status.Linux.CommitEnforced)
}

// nearlyEqual reports whether got is within a tenth of want. The two numbers
// come from two reads, and a wrong unit is far outside.
func nearlyEqual(got, want uint64) bool {
	return got >= want-want/10 && got <= want+want/10
}

// gibText writes a number of bytes in GiB.
func gibText(n uint64) string {
	return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
}

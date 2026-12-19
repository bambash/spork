package winsys

import (
	"fmt"
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// needHardware skips a test that reads facts of the real machine, unless the
// hardware preflight runs it. tools/preflight.ps1 sets the variable.
func needHardware(t *testing.T) {
	t.Helper()
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.ps1 runs it with SPORK_TEST_HARDWARE=1")
	}
}

// powerSourceNames holds the names of the power sources, for a log line.
var powerSourceNames = map[PowerSource]string{
	PowerSourceUnknown: "unknown",
	PowerSourceAC:      "AC",
	PowerSourceBattery: "battery",
}

// gibibytes writes a number of bytes as gibibytes, for a log line.
func gibibytes(size uint64) string {
	return fmt.Sprintf("%.1f GiB", float64(size)/(1<<30))
}

// filledBytes calls a procedure that fills a structure and takes its address
// as the only argument. It returns the number of bytes that Windows wrote,
// counted to the last byte that it changed.
//
// The procedure gets a buffer that is much larger than any structure of this
// package, so a wrong size in this package cannot make Windows write outside
// the buffer. The call runs twice, on buffers with two different fill bytes:
// a byte that Windows wrote differs from the fill in one of the runs at
// least.
func filledBytes(t *testing.T, proc *windows.LazyProc, worked func(result uintptr) bool) int {
	t.Helper()
	if err := proc.Find(); err != nil {
		t.Fatalf("find %s: %v", proc.Name, err)
	}
	written := 0
	for _, fill := range []byte{0xA5, 0x5A} {
		var buffer [512]byte
		for i := range buffer {
			buffer[i] = fill
		}
		result, _, callErr := proc.Call(uintptr(unsafe.Pointer(&buffer)))
		if !worked(result) {
			t.Fatalf("%s: %v", proc.Name, callErr)
		}
		for i := len(buffer) - 1; i >= written; i-- {
			if buffer[i] != fill {
				written = i + 1
				break
			}
		}
	}
	return written
}

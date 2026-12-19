package winsys

import (
	"testing"
	"time"
)

// The test reads the processor times twice and checks that they only grow
// and that the kernel time holds the idle time.
func TestSystemCPUTimes(t *testing.T) {
	needHardware(t)

	first, err := SystemCPUTimes()
	if err != nil {
		t.Fatalf("SystemCPUTimes: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	second, err := SystemCPUTimes()
	if err != nil {
		t.Fatalf("SystemCPUTimes: %v", err)
	}
	for _, times := range []CPUTimes{first, second} {
		if times.Kernel < times.Idle || times.Kernel+times.User == 0 {
			t.Errorf("times = %+v, want a kernel time that holds the idle time", times)
		}
	}
	if second.Idle < first.Idle || second.Kernel < first.Kernel || second.User < first.User {
		t.Errorf("the times went back: %+v, then %+v", first, second)
	}
	t.Logf("processor times: %+v", second)
}

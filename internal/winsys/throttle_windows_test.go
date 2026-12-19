package winsys

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

var throttleModeNames = map[ThrottleMode]string{
	ThrottleSystemManaged: "system managed",
	ThrottleOff:           "off",
	ThrottleOn:            "on",
}

var priorityClassNames = map[PriorityClass]string{
	PriorityClassIdle:        "idle",
	PriorityClassBelowNormal: "below normal",
	PriorityClassNormal:      "normal",
	PriorityClassAboveNormal: "above normal",
	PriorityClassHigh:        "high",
	PriorityClassRealtime:    "realtime",
}

// The test changes the power throttling state of one process only: a helper
// that the test starts and ends. The state of a process ends with the
// process, and the test also puts the first state back.
func TestSetPowerThrottlingOfAHelperProcess(t *testing.T) {
	needHardware(t)

	target := startRole(t, roleSleep, CreateNoWindow)
	process, err := OpenProcess(uint32(target.pid()), ProcessSetInformation|ProcessQueryLimited)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	// Cleanups run in reverse order: this close runs after the cleanup
	// below, and before the cleanup that ends the helper.
	t.Cleanup(func() { process.Close() })

	first, err := process.PowerThrottling()
	if err != nil {
		t.Fatalf("PowerThrottling: %v", err)
	}
	t.Logf("a new process: execution speed throttling %s, timer resolution throttling %s",
		throttleModeNames[first.ExecutionSpeed], throttleModeNames[first.IgnoreTimerResolution])
	t.Cleanup(func() {
		if err := process.SetPowerThrottling(first); err != nil {
			t.Errorf("put the first state back: %v", err)
		}
	})

	states := []PowerThrottling{
		{ExecutionSpeed: ThrottleOff},
		{ExecutionSpeed: ThrottleOn},
		{IgnoreTimerResolution: ThrottleOff},
		{IgnoreTimerResolution: ThrottleOn},
		{ExecutionSpeed: ThrottleOff, IgnoreTimerResolution: ThrottleOff},
		{ExecutionSpeed: ThrottleOn, IgnoreTimerResolution: ThrottleOn},
		{ExecutionSpeed: ThrottleOff, IgnoreTimerResolution: ThrottleOn},
		{},
	}
	for _, want := range states {
		if err := process.SetPowerThrottling(want); err != nil {
			t.Fatalf("SetPowerThrottling(%+v): %v", want, err)
		}
		got, err := process.PowerThrottling()
		if err != nil {
			t.Fatalf("PowerThrottling after SetPowerThrottling(%+v): %v", want, err)
		}
		if got != want {
			t.Errorf("PowerThrottling = %+v after SetPowerThrottling(%+v)", got, want)
		}
	}

	class, err := process.PriorityClass()
	if err != nil {
		t.Fatalf("PriorityClass: %v", err)
	}
	name, known := priorityClassNames[class]
	if !known {
		t.Errorf("PriorityClass = %#x, want one of the six classes of Windows", uint32(class))
	}
	t.Logf("priority class of the helper: %s", name)
}

func TestSetPowerThrottlingNeedsTheSetRight(t *testing.T) {
	needHardware(t)

	target := startRole(t, roleSleep, CreateNoWindow)
	process, err := OpenProcess(uint32(target.pid()), ProcessQueryLimited)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer process.Close()

	err = process.SetPowerThrottling(PowerThrottling{ExecutionSpeed: ThrottleOff})
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("SetPowerThrottling on a handle without the set right: error = %v, want access denied", err)
	}
	// The read needs the query right only.
	if _, err := process.PowerThrottling(); err != nil {
		t.Errorf("PowerThrottling on a handle with the query right: %v", err)
	}
}

// The test reads the state of the test process and changes nothing.
func TestPowerThrottlingOfThisProcess(t *testing.T) {
	needHardware(t)

	process, err := OpenProcess(uint32(os.Getpid()), ProcessQueryLimited)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer process.Close()

	throttling, err := process.PowerThrottling()
	if err != nil {
		t.Fatalf("PowerThrottling: %v", err)
	}
	t.Logf("this process: execution speed throttling %s, timer resolution throttling %s",
		throttleModeNames[throttling.ExecutionSpeed], throttleModeNames[throttling.IgnoreTimerResolution])

	class, err := process.PriorityClass()
	if err != nil {
		t.Fatalf("PriorityClass: %v", err)
	}
	name, known := priorityClassNames[class]
	if !known {
		t.Errorf("PriorityClass = %#x, want one of the six classes of Windows", uint32(class))
	}
	t.Logf("priority class of this process: %s", name)
}

func TestThrottleConstantsMatchWindows(t *testing.T) {
	tests := []struct {
		name      string
		got, want uint32
	}{
		{"ProcessSetInformation", ProcessSetInformation, windows.PROCESS_SET_INFORMATION},
		{"PriorityClassIdle", uint32(PriorityClassIdle), windows.IDLE_PRIORITY_CLASS},
		{"PriorityClassBelowNormal", uint32(PriorityClassBelowNormal), windows.BELOW_NORMAL_PRIORITY_CLASS},
		{"PriorityClassNormal", uint32(PriorityClassNormal), windows.NORMAL_PRIORITY_CLASS},
		{"PriorityClassAboveNormal", uint32(PriorityClassAboveNormal), windows.ABOVE_NORMAL_PRIORITY_CLASS},
		{"PriorityClassHigh", uint32(PriorityClassHigh), windows.HIGH_PRIORITY_CLASS},
		{"PriorityClassRealtime", uint32(PriorityClassRealtime), windows.REALTIME_PRIORITY_CLASS},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %#x, want %#x", tt.name, tt.got, tt.want)
		}
	}
}

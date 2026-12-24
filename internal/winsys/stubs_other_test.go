//go:build !windows

package winsys

import (
	"errors"
	"testing"
	"time"
)

func TestEveryMachineCallIsUnsupported(t *testing.T) {
	// The GUID of the power scheme is invented.
	const scheme = "a1b2c3d4-0001-4002-8003-0123456789ab"
	// A method on a nil pointer returns ErrNilHandle, so the test gives the
	// methods a value. No function returns such a value on this system.
	request := &PowerRequest{}
	process := &Process{}
	hour := PowerTimeout{After: time.Hour}
	calls := map[string]func() error{
		"CreatePowerRequest":      func() error { _, err := CreatePowerRequest("a reason"); return err },
		"PowerRequest.Set":        func() error { return request.Set(PowerRequestSystemRequired) },
		"PowerRequest.Clear":      func() error { return request.Clear(PowerRequestDisplayRequired) },
		"PowerRequest.Close":      func() error { return request.Close() },
		"IdleTime":                func() error { _, err := IdleTime(); return err },
		"Session":                 func() error { _, err := Session(); return err },
		"SystemPowerStatus":       func() error { _, err := SystemPowerStatus(); return err },
		"ActivePowerScheme":       func() error { _, err := ActivePowerScheme(); return err },
		"ReadPowerTimeout":        func() error { _, err := ReadPowerTimeout(scheme, SleepTimeout, PowerSourceAC); return err },
		"ReadPowerAction":         func() error { _, err := ReadPowerAction(scheme, LidAction, PowerSourceBattery); return err },
		"WritePowerTimeout":       func() error { return WritePowerTimeout(scheme, SleepTimeout, PowerSourceAC, hour) },
		"WritePowerAction":        func() error { return WritePowerAction(scheme, LidAction, PowerSourceBattery, PowerActionSleep) },
		"SystemPowerCapabilities": func() error { _, err := SystemPowerCapabilities(); return err },
		"PowerTimeoutSetByPolicy": func() error { _, err := PowerTimeoutSetByPolicy(SleepTimeout, PowerSourceBattery); return err },
		"PowerActionSetByPolicy":  func() error { _, err := PowerActionSetByPolicy(LidAction, PowerSourceAC); return err },
		"EffectivePowerMode":      func() error { _, err := EffectivePowerMode(); return err },
		"Uptime":                  func() error { _, err := Uptime(); return err },
		"PowerThrottling":         func() error { _, err := process.PowerThrottling(); return err },
		"SetPowerThrottling":      func() error { return process.SetPowerThrottling(PowerThrottling{}) },
		"PriorityClass":           func() error { _, err := process.PriorityClass(); return err },
		"PageFileSettings":        func() error { _, err := PageFileSettings(); return err },
		"ExistingPageFiles":       func() error { _, err := ExistingPageFiles(); return err },
		"Device":                  func() error { _, err := Device(); return err },
		"OSVersion":               func() error { _, err := OSVersion(); return err },
		"VCRuntimeARM64":          func() error { _, err := VCRuntimeARM64(); return err },
		"WebView2":                func() error { _, err := WebView2(); return err },
		"TCPListeners":            func() error { _, err := TCPListeners(); return err },
		"FileSizeOnDisk":          func() error { _, err := FileSizeOnDisk("example.bin"); return err },
		"NetAdapters":             func() error { _, err := NetAdapters(); return err },
		"GPUProcessMemories":      func() error { _, err := GPUProcessMemories(); return err },
		"WorkingSetBytes":         func() error { _, err := process.WorkingSetBytes(); return err },
		"ConsoleVirtualTerminal":  func() error { _, err := ConsoleVirtualTerminal(0); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: error = %v, want ErrUnsupported", name, err)
		}
	}
}

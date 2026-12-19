package winsys

import (
	"testing"
	"unsafe"
)

func TestSystemPowerStatus(t *testing.T) {
	needHardware(t)

	status, err := SystemPowerStatus()
	if err != nil {
		t.Fatalf("SystemPowerStatus: %v", err)
	}
	switch status.Source {
	case PowerSourceUnknown, PowerSourceAC, PowerSourceBattery:
	default:
		t.Errorf("Source = %d, want one of the three named sources", status.Source)
	}
	if status.BatteryPercentKnown && (status.BatteryPercent < 0 || status.BatteryPercent > 100) {
		t.Errorf("BatteryPercent = %d, want 0 to 100", status.BatteryPercent)
	}
	if !status.BatteryPercentKnown && status.BatteryPercent != 0 {
		t.Errorf("BatteryPercent = %d for a charge that is not known, want 0", status.BatteryPercent)
	}
	t.Logf("power source: %s; battery percent: %d (known: %v); battery saver: %v",
		powerSourceNames[status.Source], status.BatteryPercent, status.BatteryPercentKnown, status.BatterySaver)
}

// Windows gets no size for this structure, so the test measures what
// Windows writes.
func TestSystemPowerStatusLayout(t *testing.T) {
	needHardware(t)

	written := filledBytes(t, procGetSystemPowerStatus, succeeded)
	if want := int(unsafe.Sizeof(systemPowerStatus{})); written != want {
		t.Errorf("GetSystemPowerStatus wrote %d bytes, and systemPowerStatus has %d", written, want)
	}
}

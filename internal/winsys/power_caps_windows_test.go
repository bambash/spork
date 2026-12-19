package winsys

import (
	"testing"
	"unsafe"
)

func TestSystemPowerCapabilities(t *testing.T) {
	needHardware(t)

	capabilities, err := SystemPowerCapabilities()
	if err != nil {
		t.Fatalf("SystemPowerCapabilities: %v", err)
	}
	t.Logf("Modern Standby: %v; S3: %v; hibernate (S4): %v; hibernation file: %v; lid: %v; batteries: %v",
		capabilities.ModernStandby, capabilities.SleepS3, capabilities.HibernateS4, capabilities.HibernationFile,
		capabilities.LidPresent, capabilities.BatteriesPresent)
}

// Windows gets no size for this structure, so the test measures what
// Windows writes.
func TestSystemPowerCapabilitiesLayout(t *testing.T) {
	needHardware(t)

	written := filledBytes(t, procGetPwrCapabilities, func(result uintptr) bool { return byte(result) != 0 })
	if want := int(unsafe.Sizeof(systemPowerCapabilities{})); written != want {
		t.Errorf("GetPwrCapabilities wrote %d bytes, and systemPowerCapabilities has %d", written, want)
	}
}

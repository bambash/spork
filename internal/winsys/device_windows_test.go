package winsys

import "testing"

// The three texts name the product. They hold no serial number, no host name
// and no user name: the code reads no value that does.
//
// A value that Windows does not hold reads as an empty text without an
// error. So the test also checks that no text is empty: the hardware that
// this test runs on has all three, and a wrong value name in the code would
// read as an empty text.
func TestDevice(t *testing.T) {
	needHardware(t)

	info, err := Device()
	if err != nil {
		t.Fatalf("Device: %v", err)
	}
	if info.Maker == "" {
		t.Error("Maker is empty")
	}
	if info.Model == "" {
		t.Error("Model is empty")
	}
	if info.FirmwareVersion == "" {
		t.Error("FirmwareVersion is empty")
	}
	t.Logf("maker: %q; model: %q; firmware version: %q", info.Maker, info.Model, info.FirmwareVersion)
}

func TestOSVersion(t *testing.T) {
	needHardware(t)

	version, err := OSVersion()
	if err != nil {
		t.Fatalf("OSVersion: %v", err)
	}
	// Go itself needs Windows 10 or newer.
	if version.Major < 10 {
		t.Errorf("Major = %d, want 10 or more", version.Major)
	}
	if version.Build == 0 {
		t.Error("Build = 0")
	}
	if version.Edition == "" {
		t.Error("Edition is empty")
	}
	t.Logf("Windows %d.%d, build %d, edition %q", version.Major, version.Minor, version.Build, version.Edition)
}

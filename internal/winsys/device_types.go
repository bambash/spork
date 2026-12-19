package winsys

// DeviceInfo names the machine, with the texts that its firmware gives to
// Windows. A text is empty when Windows holds no such value.
type DeviceInfo struct {
	// Maker is the name of the company that made the machine.
	Maker string
	// Model is the product name of the machine.
	Model string
	// FirmwareVersion is the version of the firmware (BIOS or UEFI).
	FirmwareVersion string
}

// WindowsVersion names the Windows that runs on the machine.
type WindowsVersion struct {
	// Major is the major version number. Windows 10 and Windows 11 both
	// have 10.
	Major uint32
	// Minor is the minor version number.
	Minor uint32
	// Build is the build number, for example 26100.
	Build uint32
	// Edition is the edition as Windows names it, for example
	// "Professional". It is empty when Windows holds no such value.
	Edition string
}

package winsys

import (
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Registry keys of the local machine. Windows fills the first one from the
// firmware at every start.
const (
	firmwareKey       = `HARDWARE\DESCRIPTION\System\BIOS`
	currentVersionKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
)

// Device returns the maker, the model and the firmware version of the
// machine.
func Device() (DeviceInfo, error) {
	var info DeviceInfo
	err := readMachineKey(firmwareKey, func(key registry.Key) error {
		var err error
		if info.Maker, err = registryString(key, "SystemManufacturer"); err != nil {
			return err
		}
		if info.Model, err = registryString(key, "SystemProductName"); err != nil {
			return err
		}
		info.FirmwareVersion, err = registryString(key, "BIOSVersion")
		return err
	})
	if err != nil {
		return DeviceInfo{}, fmt.Errorf("read device identity: %w", err)
	}
	return info, nil
}

// OSVersion returns the version, the build and the edition of Windows.
//
// The numbers come from RtlGetVersion, which gives the true version to every
// program. The calls that Windows documents for programs answer with an
// older version to a program that does not declare support for the new one.
func OSVersion() (WindowsVersion, error) {
	numbers := windows.RtlGetVersion()
	version := WindowsVersion{
		Major: numbers.MajorVersion,
		Minor: numbers.MinorVersion,
		Build: numbers.BuildNumber,
	}
	err := readMachineKey(currentVersionKey, func(key registry.Key) error {
		var err error
		version.Edition, err = registryString(key, "EditionID")
		return err
	})
	if err != nil {
		return WindowsVersion{}, fmt.Errorf("read Windows version: %w", err)
	}
	return version, nil
}

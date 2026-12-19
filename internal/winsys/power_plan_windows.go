package winsys

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procPowerGetActiveScheme  = powrprof.NewProc("PowerGetActiveScheme")
	procPowerReadACValueIndex = powrprof.NewProc("PowerReadACValueIndex")
	procPowerReadDCValueIndex = powrprof.NewProc("PowerReadDCValueIndex")
)

// The size of GUID in the Windows header.
var (
	_ [unsafe.Sizeof(guid{}) - 16]struct{}
	_ [16 - unsafe.Sizeof(guid{})]struct{}
)

// ActivePowerScheme returns the GUID of the active power scheme, in the text
// form that powercfg prints. Pass it to the power plan reads and writes of
// this package.
//
// The user can make another scheme active at any time. A caller that reads a
// value, writes it and later writes the old value back reads the scheme once
// and passes the same GUID to all three calls.
func ActivePowerScheme() (string, error) {
	scheme, err := activePowerScheme()
	if err != nil {
		return "", err
	}
	return scheme.String(), nil
}

// activePowerScheme returns the GUID of the active power scheme.
func activePowerScheme() (guid, error) {
	if err := findProcs(procPowerGetActiveScheme); err != nil {
		return guid{}, fmt.Errorf("read active power scheme: %w", err)
	}
	// Windows allocates the GUID and gives its address. The value is copied
	// and the memory is freed before this function returns. The first
	// argument is a registry key that Windows reserves. It must be zero.
	var allocated *guid
	result, _, _ := procPowerGetActiveScheme.Call(0, uintptr(unsafe.Pointer(&allocated)))
	if err := codeError(result); err != nil {
		return guid{}, fmt.Errorf("read active power scheme: PowerGetActiveScheme: %w", err)
	}
	if allocated == nil {
		return guid{}, fmt.Errorf("read active power scheme: PowerGetActiveScheme: %w", errNoErrorCode)
	}
	scheme := *allocated
	if _, err := windows.LocalFree(windows.Handle(unsafe.Pointer(allocated))); err != nil {
		return guid{}, fmt.Errorf("read active power scheme: LocalFree: %w", err)
	}
	return scheme, nil
}

// readPowerIndex reads one number of a power scheme. The error is
// ErrPowerValueNotPresent when Windows has no such setting or no such scheme.
func readPowerIndex(scheme guid, value powerValue) (uint32, error) {
	proc := procPowerReadACValueIndex
	if value.source == PowerSourceBattery {
		proc = procPowerReadDCValueIndex
	}
	if err := findProcs(proc); err != nil {
		return 0, err
	}
	var index uint32
	// The first argument is a registry key that Windows reserves. It must
	// be zero.
	result, _, _ := proc.Call(0,
		uintptr(unsafe.Pointer(&scheme)),
		uintptr(unsafe.Pointer(&value.subgroup)),
		uintptr(unsafe.Pointer(&value.setting)),
		uintptr(unsafe.Pointer(&index)))
	err := codeError(result)
	switch {
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
		return 0, fmt.Errorf("%s: %w", proc.Name, ErrPowerValueNotPresent)
	case err != nil:
		return 0, fmt.Errorf("%s: %w", proc.Name, err)
	}
	return index, nil
}

// ReadPowerTimeout reads a timeout of a power scheme: the value for AC power
// or the value for battery power. scheme is the GUID of the scheme, as
// ActivePowerScheme returns it. The read fails before it asks Windows when
// scheme is empty or the GUID of zeros.
//
// The result is the value that the scheme holds. Windows uses another value
// when group policy enforces one, and the read does not show that. The error
// is ErrPowerValueNotPresent when Windows has no such setting or no such
// scheme.
func ReadPowerTimeout(scheme string, setting PowerTimeoutSetting, source PowerSource) (PowerTimeout, error) {
	target, err := parsePowerScheme(scheme)
	if err != nil {
		return PowerTimeout{}, fmt.Errorf("read power timeout: %w", err)
	}
	value, err := timeoutValue(setting, source)
	if err != nil {
		return PowerTimeout{}, fmt.Errorf("read power timeout: %w", err)
	}
	seconds, err := readPowerIndex(target, value)
	if err != nil {
		return PowerTimeout{}, fmt.Errorf("read power timeout: %w", err)
	}
	return powerTimeoutFromSeconds(seconds), nil
}

// ReadPowerAction reads an action of a power scheme: the value for AC power
// or the value for battery power. scheme is the GUID of the scheme, as
// ActivePowerScheme returns it. The read fails before it asks Windows when
// scheme is empty or the GUID of zeros.
//
// The result is the value that the scheme holds. Windows uses another value
// when group policy enforces one, and the read does not show that. The error
// is ErrPowerValueNotPresent when Windows has no such setting or no such
// scheme.
func ReadPowerAction(scheme string, setting PowerActionSetting, source PowerSource) (PowerAction, error) {
	target, err := parsePowerScheme(scheme)
	if err != nil {
		return 0, fmt.Errorf("read power action: %w", err)
	}
	value, err := actionValue(setting, source)
	if err != nil {
		return 0, fmt.Errorf("read power action: %w", err)
	}
	index, err := readPowerIndex(target, value)
	if err != nil {
		return 0, fmt.Errorf("read power action: %w", err)
	}
	return PowerAction(index), nil
}

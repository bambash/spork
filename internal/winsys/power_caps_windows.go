package winsys

import (
	"fmt"
	"unsafe"
)

var procGetPwrCapabilities = powrprof.NewProc("GetPwrCapabilities")

// systemPowerCapabilities is the SYSTEM_POWER_CAPABILITIES structure. The
// blank fields are members that this package does not read. A comment names
// them, in the order of the Windows header. Each member up to BatteryScale
// has one byte.
type systemPowerCapabilities struct {
	_                [2]byte // PowerButtonPresent, SleepButtonPresent
	lidPresent       byte
	_                [2]byte // SystemS1, SystemS2
	systemS3         byte
	systemS4         byte
	_                byte // SystemS5
	hiberFilePresent byte
	// FullWake, VideoDimPresent, ApmPresent, UpsPresent, ThermalControl,
	// ProcessorThrottle, ProcessorMinThrottle, ProcessorMaxThrottle,
	// FastSystemS4, Hiberboot, WakeAlarmPresent
	_    [11]byte
	aoAc byte
	// DiskSpinDown, HiberFileType, AoAcConnectivitySupported, spare3 (6
	// bytes)
	_                [9]byte
	batteriesPresent byte
	_                byte         // BatteriesAreShortTerm
	_                [3][2]uint32 // BatteryScale: three pairs of Granularity and Capacity
	// AcOnLineWake, SoftLidWake, RtcWake, MinDeviceWakeState,
	// DefaultLowLatencyWake
	_ [5]uint32
}

// The size of SYSTEM_POWER_CAPABILITIES in the Windows header, and the
// places of the members that this package reads.
var (
	_ [unsafe.Sizeof(systemPowerCapabilities{}) - 76]struct{}
	_ [76 - unsafe.Sizeof(systemPowerCapabilities{})]struct{}

	_ [unsafe.Offsetof(systemPowerCapabilities{}.lidPresent) - 2]struct{}
	_ [2 - unsafe.Offsetof(systemPowerCapabilities{}.lidPresent)]struct{}
	_ [unsafe.Offsetof(systemPowerCapabilities{}.systemS3) - 5]struct{}
	_ [5 - unsafe.Offsetof(systemPowerCapabilities{}.systemS3)]struct{}
	_ [unsafe.Offsetof(systemPowerCapabilities{}.systemS4) - 6]struct{}
	_ [6 - unsafe.Offsetof(systemPowerCapabilities{}.systemS4)]struct{}
	_ [unsafe.Offsetof(systemPowerCapabilities{}.hiberFilePresent) - 8]struct{}
	_ [8 - unsafe.Offsetof(systemPowerCapabilities{}.hiberFilePresent)]struct{}
	_ [unsafe.Offsetof(systemPowerCapabilities{}.aoAc) - 20]struct{}
	_ [20 - unsafe.Offsetof(systemPowerCapabilities{}.aoAc)]struct{}
	_ [unsafe.Offsetof(systemPowerCapabilities{}.batteriesPresent) - 30]struct{}
	_ [30 - unsafe.Offsetof(systemPowerCapabilities{}.batteriesPresent)]struct{}
)

// SystemPowerCapabilities returns the sleep states of the machine.
func SystemPowerCapabilities() (PowerCapabilities, error) {
	if err := findProcs(procGetPwrCapabilities); err != nil {
		return PowerCapabilities{}, fmt.Errorf("read power capabilities: %w", err)
	}
	var capabilities systemPowerCapabilities
	result, _, callErr := procGetPwrCapabilities.Call(uintptr(unsafe.Pointer(&capabilities)))
	// The call returns a BOOLEAN, which has 8 bits. Windows does not define
	// the rest of the register.
	if byte(result) == 0 {
		return PowerCapabilities{}, fmt.Errorf("read power capabilities: GetPwrCapabilities: %w", lastError(callErr))
	}
	return PowerCapabilities{
		ModernStandby:    capabilities.aoAc != 0,
		SleepS3:          capabilities.systemS3 != 0,
		HibernateS4:      capabilities.systemS4 != 0,
		HibernationFile:  capabilities.hiberFilePresent != 0,
		LidPresent:       capabilities.lidPresent != 0,
		BatteriesPresent: capabilities.batteriesPresent != 0,
	}, nil
}

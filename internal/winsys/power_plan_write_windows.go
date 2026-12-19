package winsys

import (
	"fmt"
	"unsafe"
)

var (
	procPowerWriteACValueIndex = powrprof.NewProc("PowerWriteACValueIndex")
	procPowerWriteDCValueIndex = powrprof.NewProc("PowerWriteDCValueIndex")
	procPowerSetActiveScheme   = powrprof.NewProc("PowerSetActiveScheme")
)

// storePowerIndex writes one number into a power scheme.
func storePowerIndex(write powerWrite) error {
	proc := procPowerWriteACValueIndex
	if write.value.source == PowerSourceBattery {
		proc = procPowerWriteDCValueIndex
	}
	// The first argument is a registry key that Windows reserves. It must
	// be zero.
	result, _, _ := proc.Call(0,
		uintptr(unsafe.Pointer(&write.scheme)),
		uintptr(unsafe.Pointer(&write.value.subgroup)),
		uintptr(unsafe.Pointer(&write.value.setting)),
		uintptr(write.index))
	if err := codeError(result); err != nil {
		return fmt.Errorf("%s: %w", proc.Name, err)
	}
	return nil
}

// activatePowerScheme makes a power scheme the active one.
func activatePowerScheme(scheme guid) error {
	// The first argument is a registry key that Windows reserves. It must
	// be zero.
	result, _, _ := procPowerSetActiveScheme.Call(0, uintptr(unsafe.Pointer(&scheme)))
	if err := codeError(result); err != nil {
		return fmt.Errorf("PowerSetActiveScheme: %w", err)
	}
	return nil
}

// runPowerWrite makes a checked write with the calls of Windows. It looks up
// every procedure before the first call, so a procedure that Windows does not
// have fails the write before anything is stored.
func runPowerWrite(write powerWrite) error {
	err := findProcs(procPowerWriteACValueIndex, procPowerWriteDCValueIndex,
		procPowerGetActiveScheme, procPowerSetActiveScheme)
	if err != nil {
		return err
	}
	return write.run(powerWriteCalls{
		store:        storePowerIndex,
		activeScheme: activePowerScheme,
		activate:     activatePowerScheme,
	})
}

// WritePowerTimeout writes a timeout of a power scheme, for AC power or for
// battery power. scheme is the GUID of the scheme, as ActivePowerScheme
// returns it. The write changes a setting of the machine that stays after the
// process has ended.
//
// The write stores the value in the scheme. Then it asks Windows which scheme
// is active. When that is the given scheme, the write makes it active again,
// because Windows uses a new value only from then on. The write makes no
// other scheme active, with one exception: a user who chooses another scheme
// between the read of the active scheme and the activation gets the written
// scheme back.
//
// The error tells the caller whether it has something to undo:
//   - No error: the scheme holds the value and Windows uses it.
//   - An error that is ErrPowerValueNotApplied: the scheme holds the value
//     and Windows does not use it. Either the scheme is not the active one,
//     or Windows did not say which scheme is active, or the call that makes
//     the scheme active again failed.
//   - Any other error: nothing was stored.
//
// A timeout must be Never, or a whole number of seconds above zero. The check
// of the arguments is a check of the range only. Nothing is stored when an
// argument is not valid, or when scheme is empty or the GUID of zeros.
//
// The function has not run on a real machine yet. No test calls it, because
// it changes the machine. The tests cover the check of the arguments, and the
// order and the errors of the three calls with other functions in their
// place.
func WritePowerTimeout(scheme string, setting PowerTimeoutSetting, source PowerSource, timeout PowerTimeout) error {
	write, err := timeoutWrite(scheme, setting, source, timeout)
	if err != nil {
		return fmt.Errorf("write power timeout: %w", err)
	}
	if err := runPowerWrite(write); err != nil {
		return fmt.Errorf("write power timeout: %w", err)
	}
	return nil
}

// WritePowerAction writes an action of a power scheme, for AC power or for
// battery power. scheme is the GUID of the scheme, as ActivePowerScheme
// returns it. The write changes a setting of the machine that stays after the
// process has ended.
//
// The steps of the write and the meaning of its error are those of
// WritePowerTimeout: an error that is ErrPowerValueNotApplied means that the
// scheme holds the value and Windows does not use it, and any other error
// means that nothing was stored.
//
// The action must be one that Windows offers for the setting. The check of
// the arguments is a check of the range only: it accepts PowerActionHibernate
// on a machine that has hibernation turned off. The caller reads
// SystemPowerCapabilities first. Nothing is stored when an argument is not
// valid, or when scheme is empty or the GUID of zeros.
//
// The function has not run on a real machine yet. No test calls it, because
// it changes the machine. The tests cover the check of the arguments, and the
// order and the errors of the three calls with other functions in their
// place.
func WritePowerAction(scheme string, setting PowerActionSetting, source PowerSource, action PowerAction) error {
	write, err := actionWrite(scheme, setting, source, action)
	if err != nil {
		return fmt.Errorf("write power action: %w", err)
	}
	if err := runPowerWrite(write); err != nil {
		return fmt.Errorf("write power action: %w", err)
	}
	return nil
}

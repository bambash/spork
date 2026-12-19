package doctor

import (
	"time"

	"spork/internal/winsys"
)

// PowerStore reads the power settings of Windows, and writes the two values
// that the power fixes change. SystemPower gives the real store; tests pass
// a fake. Only the closures of the power fixes call the writes, and only
// after a preview and an explicit apply or undo.
type PowerStore interface {
	// ActiveScheme returns the GUID of the active power scheme.
	ActiveScheme() (string, error)
	// ReadTimeout reads a timeout of a scheme.
	ReadTimeout(scheme string, setting winsys.PowerTimeoutSetting, source winsys.PowerSource) (winsys.PowerTimeout, error)
	// ReadAction reads an action of a scheme.
	ReadAction(scheme string, setting winsys.PowerActionSetting, source winsys.PowerSource) (winsys.PowerAction, error)
	// TimeoutSetByPolicy reports whether group policy sets a timeout.
	TimeoutSetByPolicy(setting winsys.PowerTimeoutSetting, source winsys.PowerSource) (bool, error)
	// ActionSetByPolicy reports whether group policy sets an action.
	ActionSetByPolicy(setting winsys.PowerActionSetting, source winsys.PowerSource) (bool, error)
	// WriteTimeout writes one timeout of a scheme, as winsys.WritePowerTimeout.
	WriteTimeout(scheme string, setting winsys.PowerTimeoutSetting, source winsys.PowerSource, timeout winsys.PowerTimeout) error
	// WriteAction writes one action of a scheme, as winsys.WritePowerAction.
	WriteAction(scheme string, setting winsys.PowerActionSetting, source winsys.PowerSource, action winsys.PowerAction) error
	// Capabilities returns the sleep states, the lid and the battery.
	Capabilities() (winsys.PowerCapabilities, error)
	// Status returns the power source.
	Status() (winsys.PowerStatus, error)
	// Mode returns the effective power mode.
	Mode() (winsys.PowerMode, error)
	// Uptime returns the time since the last full start.
	Uptime() (time.Duration, error)
}

// SystemPower returns the PowerStore of this machine, built on winsys. On a
// system other than Windows every call returns winsys.ErrUnsupported.
func SystemPower() PowerStore { return systemPower{} }

// systemPower is the PowerStore of winsys.
type systemPower struct{}

// ActiveScheme returns the GUID of the active power scheme.
func (systemPower) ActiveScheme() (string, error) { return winsys.ActivePowerScheme() }

// ReadTimeout reads a timeout of a scheme.
func (systemPower) ReadTimeout(scheme string, setting winsys.PowerTimeoutSetting, source winsys.PowerSource) (winsys.PowerTimeout, error) {
	return winsys.ReadPowerTimeout(scheme, setting, source)
}

// ReadAction reads an action of a scheme.
func (systemPower) ReadAction(scheme string, setting winsys.PowerActionSetting, source winsys.PowerSource) (winsys.PowerAction, error) {
	return winsys.ReadPowerAction(scheme, setting, source)
}

// TimeoutSetByPolicy reports whether group policy sets a timeout.
func (systemPower) TimeoutSetByPolicy(setting winsys.PowerTimeoutSetting, source winsys.PowerSource) (bool, error) {
	return winsys.PowerTimeoutSetByPolicy(setting, source)
}

// ActionSetByPolicy reports whether group policy sets an action.
func (systemPower) ActionSetByPolicy(setting winsys.PowerActionSetting, source winsys.PowerSource) (bool, error) {
	return winsys.PowerActionSetByPolicy(setting, source)
}

// WriteTimeout writes one timeout of a scheme.
func (systemPower) WriteTimeout(scheme string, setting winsys.PowerTimeoutSetting, source winsys.PowerSource, timeout winsys.PowerTimeout) error {
	return winsys.WritePowerTimeout(scheme, setting, source, timeout)
}

// WriteAction writes one action of a scheme.
func (systemPower) WriteAction(scheme string, setting winsys.PowerActionSetting, source winsys.PowerSource, action winsys.PowerAction) error {
	return winsys.WritePowerAction(scheme, setting, source, action)
}

// Capabilities returns the sleep states of the machine.
func (systemPower) Capabilities() (winsys.PowerCapabilities, error) {
	return winsys.SystemPowerCapabilities()
}

// Status returns the power source of the machine.
func (systemPower) Status() (winsys.PowerStatus, error) { return winsys.SystemPowerStatus() }

// Mode returns the effective power mode.
func (systemPower) Mode() (winsys.PowerMode, error) { return winsys.EffectivePowerMode() }

// Uptime returns the time since the last full start.
func (systemPower) Uptime() (time.Duration, error) { return winsys.Uptime() }

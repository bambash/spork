package doctor

import "github.com/bambash/spork/internal/winsys"

// PowerStore reads and writes the two values of a power plan that the
// retired fixes changed. SystemPower gives the real store; tests pass a
// fake. Only an explicit undo of a retired fix calls the writes.
type PowerStore interface {
	// ReadTimeout reads a timeout of a scheme.
	ReadTimeout(scheme string, setting winsys.PowerTimeoutSetting, source winsys.PowerSource) (winsys.PowerTimeout, error)
	// ReadAction reads an action of a scheme.
	ReadAction(scheme string, setting winsys.PowerActionSetting, source winsys.PowerSource) (winsys.PowerAction, error)
	// WriteTimeout writes one timeout of a scheme, as winsys.WritePowerTimeout.
	WriteTimeout(scheme string, setting winsys.PowerTimeoutSetting, source winsys.PowerSource, timeout winsys.PowerTimeout) error
	// WriteAction writes one action of a scheme, as winsys.WritePowerAction.
	WriteAction(scheme string, setting winsys.PowerActionSetting, source winsys.PowerSource, action winsys.PowerAction) error
}

// SystemPower returns the PowerStore of this machine, built on winsys. On a
// system other than Windows every call returns winsys.ErrUnsupported.
func SystemPower() PowerStore { return systemPower{} }

// systemPower is the PowerStore of winsys.
type systemPower struct{}

// ReadTimeout reads a timeout of a scheme.
func (systemPower) ReadTimeout(scheme string, setting winsys.PowerTimeoutSetting, source winsys.PowerSource) (winsys.PowerTimeout, error) {
	return winsys.ReadPowerTimeout(scheme, setting, source)
}

// ReadAction reads an action of a scheme.
func (systemPower) ReadAction(scheme string, setting winsys.PowerActionSetting, source winsys.PowerSource) (winsys.PowerAction, error) {
	return winsys.ReadPowerAction(scheme, setting, source)
}

// WriteTimeout writes one timeout of a scheme.
func (systemPower) WriteTimeout(scheme string, setting winsys.PowerTimeoutSetting, source winsys.PowerSource, timeout winsys.PowerTimeout) error {
	return winsys.WritePowerTimeout(scheme, setting, source, timeout)
}

// WriteAction writes one action of a scheme.
func (systemPower) WriteAction(scheme string, setting winsys.PowerActionSetting, source winsys.PowerSource, action winsys.PowerAction) error {
	return winsys.WritePowerAction(scheme, setting, source, action)
}

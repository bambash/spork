package winsys

import (
	"errors"
	"fmt"
)

// ErrPowerValueNotApplied is the error of WritePowerTimeout and
// WritePowerAction when the power scheme holds the new value and Windows does
// not use it yet. The text of the error gives the reason. A caller that
// undoes its writes has something to undo then. Any other error of a write
// means that nothing was stored.
var ErrPowerValueNotApplied = errors.New("winsys: the power scheme holds the new value and Windows does not use it yet")

// powerWrite is one write to a power scheme with checked arguments: the
// scheme, the place of the number in the scheme, and the number.
type powerWrite struct {
	scheme guid
	value  powerValue
	index  uint32
}

// timeoutWrite checks the arguments of WritePowerTimeout.
func timeoutWrite(scheme string, setting PowerTimeoutSetting, source PowerSource, timeout PowerTimeout) (powerWrite, error) {
	target, err := parsePowerScheme(scheme)
	if err != nil {
		return powerWrite{}, err
	}
	value, err := timeoutValue(setting, source)
	if err != nil {
		return powerWrite{}, err
	}
	seconds, err := powerTimeoutSeconds(timeout)
	if err != nil {
		return powerWrite{}, err
	}
	return powerWrite{scheme: target, value: value, index: seconds}, nil
}

// actionWrite checks the arguments of WritePowerAction.
func actionWrite(scheme string, setting PowerActionSetting, source PowerSource, action PowerAction) (powerWrite, error) {
	target, err := parsePowerScheme(scheme)
	if err != nil {
		return powerWrite{}, err
	}
	value, err := actionValue(setting, source)
	if err != nil {
		return powerWrite{}, err
	}
	index, err := powerActionIndex(setting, action)
	if err != nil {
		return powerWrite{}, err
	}
	return powerWrite{scheme: target, value: value, index: index}, nil
}

// powerWriteCalls holds the three Windows calls of a write to a power scheme.
// The calls are values, so a test can put its own functions in their place:
// the order of the calls and the error of each outcome are checked on every
// system, and no test changes a power scheme.
type powerWriteCalls struct {
	// store writes the number into the scheme.
	store func(write powerWrite) error
	// activeScheme returns the scheme that is active now.
	activeScheme func() (guid, error)
	// activate makes a scheme the active one.
	activate func(scheme guid) error
}

// run stores the number in the scheme, and then makes Windows use it when
// the scheme is the active one.
//
// Windows does not use a new value of the active scheme until that scheme is
// made active again. run asks which scheme is active after it has stored the
// number, and makes only that scheme active. A user who chooses another
// scheme between that read and the activation gets the written scheme back;
// apart from that moment, a write never changes the scheme that the user has
// chosen.
//
// An error that is ErrPowerValueNotApplied means that the scheme holds the
// new number. Any other error comes from the store call, and the scheme holds
// what it held before.
func (w powerWrite) run(calls powerWriteCalls) error {
	if err := calls.store(w); err != nil {
		return err
	}
	active, err := calls.activeScheme()
	if err != nil {
		return fmt.Errorf("%w: the active scheme is not known: %w", ErrPowerValueNotApplied, err)
	}
	if active != w.scheme {
		return fmt.Errorf("%w: the scheme is not the active scheme", ErrPowerValueNotApplied)
	}
	if err := calls.activate(w.scheme); err != nil {
		return fmt.Errorf("%w: %w", ErrPowerValueNotApplied, err)
	}
	return nil
}

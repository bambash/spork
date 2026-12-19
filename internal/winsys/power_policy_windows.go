package winsys

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

// PowerTimeoutSetByPolicy reports whether group policy sets a timeout for a
// power source. Windows then uses the value of the policy, whatever the power
// scheme holds, so a write to the scheme has no effect. The read opens the
// registry for reading only.
func PowerTimeoutSetByPolicy(setting PowerTimeoutSetting, source PowerSource) (bool, error) {
	value, err := timeoutValue(setting, source)
	if err != nil {
		return false, fmt.Errorf("read power policy: %w", err)
	}
	set, err := powerSetByPolicy(value)
	if err != nil {
		return false, fmt.Errorf("read power policy: %w", err)
	}
	return set, nil
}

// PowerActionSetByPolicy reports whether group policy sets an action for a
// power source. See PowerTimeoutSetByPolicy.
func PowerActionSetByPolicy(setting PowerActionSetting, source PowerSource) (bool, error) {
	value, err := actionValue(setting, source)
	if err != nil {
		return false, fmt.Errorf("read power policy: %w", err)
	}
	set, err := powerSetByPolicy(value)
	if err != nil {
		return false, fmt.Errorf("read power policy: %w", err)
	}
	return set, nil
}

// powerSetByPolicy reports whether the policy key of a value holds it. A key
// or a value that does not exist means no policy. The key opens for reading
// only.
func powerSetByPolicy(value powerValue) (bool, error) {
	path, name := powerPolicyPlace(value)
	set := false
	err := readMachineKey(path, func(key registry.Key) error {
		_, _, err := key.GetValue(name, nil)
		switch {
		case errors.Is(err, registry.ErrNotExist):
			return nil
		case err != nil:
			return fmt.Errorf("RegQueryValueEx of %s: %w", name, err)
		}
		set = true
		return nil
	})
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return set, err
}

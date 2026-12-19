package winsys

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

// readMachineKey opens a registry key of the local machine, calls read with
// it, and closes it. The key is opened for the reading of values only, so
// no call through it can change the registry.
func readMachineKey(path string, read func(key registry.Key) error) (err error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return fmt.Errorf("RegOpenKeyEx: %w", err)
	}
	defer func() {
		if closeErr := key.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("RegCloseKey: %w", closeErr)
		}
	}()
	return read(key)
}

// registryString reads a text value. A value that does not exist reads as
// the empty text.
func registryString(key registry.Key, name string) (string, error) {
	value, _, err := key.GetStringValue(name)
	switch {
	case errors.Is(err, registry.ErrNotExist):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("RegQueryValueEx of %s: %w", name, err)
	}
	return value, nil
}

// registryStrings reads a value that holds a list of texts. A value that
// does not exist reads as an empty list.
func registryStrings(key registry.Key, name string) ([]string, error) {
	values, _, err := key.GetStringsValue(name)
	switch {
	case errors.Is(err, registry.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("RegQueryValueEx of %s: %w", name, err)
	}
	return values, nil
}

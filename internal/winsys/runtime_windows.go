package winsys

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

// vcRuntimeARM64Key is the key where the installer of the Visual C++
// runtime for Arm64 records it.
const vcRuntimeARM64Key = `SOFTWARE\Microsoft\VisualStudio\14.0\VC\Runtimes\ARM64`

// The keys where the installer of the WebView2 runtime records its version.
// The installer is a 32-bit program, so the key for the machine is in the
// 32-bit view of the registry.
const (
	webView2MachineKey = `SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	webView2UserKey    = `Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
)

// VCRuntimeARM64 returns what the installer of the Visual C++ runtime for
// Arm64 recorded. A runtime that is not installed gives the zero VCRuntime
// and no error.
func VCRuntimeARM64() (VCRuntime, error) {
	var rt VCRuntime
	err := readOptionalKey(registry.LOCAL_MACHINE, vcRuntimeARM64Key, func(key registry.Key) error {
		installed, _, err := key.GetIntegerValue("Installed")
		switch {
		case errors.Is(err, registry.ErrNotExist):
		case err != nil:
			return fmt.Errorf("RegQueryValueEx of Installed: %w", err)
		default:
			rt.Installed = installed
		}
		rt.Version, err = registryString(key, "Version")
		return err
	})
	if err != nil {
		return VCRuntime{}, fmt.Errorf("read the Visual C++ runtime: %w", err)
	}
	return rt, nil
}

// WebView2 returns the versions of the WebView2 runtime that its installer
// recorded for the machine and for the user. A runtime that is not
// installed gives empty versions and no error.
func WebView2() (WebView2Runtime, error) {
	var rt WebView2Runtime
	read := func(root registry.Key, path string, into *string) error {
		return readOptionalKey(root, path, func(key registry.Key) error {
			var err error
			*into, err = registryString(key, "pv")
			return err
		})
	}
	if err := read(registry.LOCAL_MACHINE, webView2MachineKey, &rt.Machine); err != nil {
		return WebView2Runtime{}, fmt.Errorf("read the WebView2 runtime of the machine: %w", err)
	}
	if err := read(registry.CURRENT_USER, webView2UserKey, &rt.User); err != nil {
		return WebView2Runtime{}, fmt.Errorf("read the WebView2 runtime of the user: %w", err)
	}
	return rt, nil
}

// readOptionalKey opens a registry key for the reading of values, calls
// read with it, and closes it. A key that does not exist is no error, and
// read is not called. The key is opened for reading only, so no call
// through it can change the registry.
func readOptionalKey(root registry.Key, path string, read func(key registry.Key) error) (err error) {
	key, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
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

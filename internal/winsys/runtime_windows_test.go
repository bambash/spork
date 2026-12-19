package winsys

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

// A key that does not exist is no error, and the read function is not
// called. The test only opens a key for reading; the key does not exist.
func TestReadOptionalKeyOfAMissingKey(t *testing.T) {
	called := false
	err := readOptionalKey(registry.CURRENT_USER, `Software\Spork-example-key-that-does-not-exist`, func(registry.Key) error {
		called = true
		return nil
	})
	if err != nil || called {
		t.Errorf("err = %v, called = %v, want no error and no call", err, called)
	}
}

// The test reads the records of the two runtimes on the real machine and
// logs them. It only reads the registry.
func TestRuntimesOfTheRealMachine(t *testing.T) {
	needHardware(t)
	vc, err := VCRuntimeARM64()
	if err != nil {
		t.Fatalf("VCRuntimeARM64: %v", err)
	}
	t.Logf("Visual C++ runtime for Arm64: installed %d, version %q", vc.Installed, vc.Version)
	if vc.Installed > 1 {
		t.Errorf("Installed = %d, want 0 or 1", vc.Installed)
	}
	wv, err := WebView2()
	if err != nil {
		t.Fatalf("WebView2: %v", err)
	}
	t.Logf("WebView2 runtime: machine %q, user %q", wv.Machine, wv.User)
}

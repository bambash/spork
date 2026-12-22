package enginemgr

import (
	"regexp"
	"strings"
	"testing"
)

func TestDefaultUVPinIncludesLinuxAMD64(t *testing.T) {
	pin, ok := DefaultUVPins()["linux-x64"]
	if !ok {
		t.Fatal("no pinned uv for linux-x64")
	}
	if pin.Version != "0.14.0" || pin.Exe != "uv" || pin.Dir != "uv-x86_64-unknown-linux-gnu" || pin.Format != "tar.gz" {
		t.Errorf("pin = %+v, want the Linux uv archive", pin)
	}
	if !strings.HasSuffix(pin.URL, "uv-x86_64-unknown-linux-gnu.tar.gz") {
		t.Errorf("URL = %q, want the Linux x64 archive", pin.URL)
	}
	if pin.Size <= 0 || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(pin.SHA256) {
		t.Errorf("size or SHA-256 is not pinned: %+v", pin)
	}
}

// TestDefaultUVPinIsComplete checks the pinned uv of Windows on Arm: a
// version, an https address, a size, a SHA-256 of 64 hex digits and the
// program name.
func TestDefaultUVPinIsComplete(t *testing.T) {
	pin, ok := DefaultUVPins()["windows-arm64"]
	if !ok {
		t.Fatal("no pinned uv for windows-arm64")
	}
	hexSum := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if !ValidVersion(pin.Version) {
		t.Errorf("the uv version %q is not a version", pin.Version)
	}
	if !strings.HasPrefix(pin.URL, "https://") {
		t.Errorf("the uv address %q is not https", pin.URL)
	}
	if pin.Size <= 0 {
		t.Errorf("the uv size = %d", pin.Size)
	}
	if !hexSum.MatchString(pin.SHA256) {
		t.Errorf("the uv SHA-256 %q is not 64 hex digits", pin.SHA256)
	}
	if pin.Exe != "uv.exe" {
		t.Errorf("the uv program = %q", pin.Exe)
	}
}

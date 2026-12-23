package enginemgr

import (
	"regexp"
	"strings"
	"testing"
)

// TestDefaultUVPins checks the pinned uv of each platform that has one: the
// archive of that platform, one version for all, a size and a SHA-256 of 64
// hex digits. It does not check that the SHA-256 is the one of the release.
func TestDefaultUVPins(t *testing.T) {
	const version = "0.14.0"
	hexSum := regexp.MustCompile(`^[0-9a-f]{64}$`)
	tests := []struct {
		platform, archive, exe, dir, format string
	}{
		{"windows-arm64", "uv-aarch64-pc-windows-msvc.zip", "uv.exe", "", "zip"},
		{"linux-x64", "uv-x86_64-unknown-linux-gnu.tar.gz", "uv", "uv-x86_64-unknown-linux-gnu", "tar.gz"},
		{"linux-arm64", "uv-aarch64-unknown-linux-gnu.tar.gz", "uv", "uv-aarch64-unknown-linux-gnu", "tar.gz"},
	}
	pins := DefaultUVPins()
	if len(pins) != len(tests) {
		t.Errorf("%d pins, want %d: add a row for each platform", len(pins), len(tests))
	}
	sums := map[string]string{}
	for _, tt := range tests {
		t.Run(tt.platform, func(t *testing.T) {
			pin, ok := pins[tt.platform]
			if !ok {
				t.Fatalf("no pinned uv for %s", tt.platform)
			}
			if pin.Version != version || pin.Exe != tt.exe || pin.Dir != tt.dir || pin.Format != tt.format {
				t.Errorf("pin = %+v, want version %s, program %s in %q, format %s", pin, version, tt.exe, tt.dir, tt.format)
			}
			if !strings.HasPrefix(pin.URL, "https://") || !strings.HasSuffix(pin.URL, "/"+version+"/"+tt.archive) {
				t.Errorf("URL = %q, want the https address of %s of %s", pin.URL, tt.archive, version)
			}
			if pin.Size <= 0 || !hexSum.MatchString(pin.SHA256) {
				t.Errorf("size or SHA-256 is not pinned: %+v", pin)
			}
			if other, taken := sums[pin.SHA256]; taken {
				t.Errorf("the SHA-256 is also the one of %s", other)
			}
			sums[pin.SHA256] = tt.platform
		})
	}
}

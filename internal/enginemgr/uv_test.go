package enginemgr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/config"
)

func TestEnsureUVKeepsOneVerifiedCopy(t *testing.T) {
	fx := newFixture(t)
	in := fx.installer()
	uvPathOnDisk := filepath.Join(fx.layout.ToolsDir(), "uv", "0.0.1", "uv.exe")

	first, _, err := in.ensureUV(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := in.ensureUV(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if first != uvPathOnDisk || second != uvPathOnDisk {
		t.Errorf("paths = %s and %s, want %s", first, second, uvPathOnDisk)
	}
	if data, err := os.ReadFile(uvPathOnDisk); err != nil || string(data) != "invented uv" {
		t.Fatalf("uv.exe = %q, %v", data, err)
	}
	if n := fx.hitsOf(uvPath); n != 1 {
		t.Errorf("downloads = %d, want 1: a verified copy is kept", n)
	}

	// A changed program is found and got again before it runs.
	if err := os.WriteFile(uvPathOnDisk, []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := in.ensureUV(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if n := fx.hitsOf(uvPath); n != 2 {
		t.Errorf("downloads after a change = %d, want 2", n)
	}
	if data, err := os.ReadFile(uvPathOnDisk); err != nil || string(data) != "invented uv" {
		t.Errorf("uv.exe after the change = %q, %v", data, err)
	}
}

func TestEnsureUVRefusesAnArchiveWithAnotherHash(t *testing.T) {
	fx := newFixture(t)
	pin := fx.opts.UVPins[testPlatform]
	pin.SHA256 = strings.Repeat("cd", 32)
	fx.opts.UVPins[testPlatform] = pin
	in := fx.installer()

	_, _, err := in.ensureUV(t.Context(), nil)
	wantInstallCode(t, err, "uv_verify_failed")
	if _, statErr := os.Stat(filepath.Join(fx.layout.ToolsDir(), "uv", "0.0.1")); statErr == nil {
		t.Error("the folder of the uv archive with another hash exists")
	}
}

func TestUVEnvHoldsOnlyWhatUVNeeds(t *testing.T) {
	layout := config.Layout{Home: filepath.Join(t.TempDir(), "home")}
	env, err := uvEnv([]string{
		"PATH=/usr/bin", "EXAMPLE_TOKEN=invented-secret",
		"UV_INDEX_URL=https://example.invalid/simple", "HTTPS_PROXY=http://proxy.example:3128", "PYTHONPATH=/x",
	}, layout)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"UV_CACHE_DIR":          filepath.Join(layout.Home, "cache", "uv"),
		"UV_PYTHON_INSTALL_DIR": filepath.Join(layout.Home, "tools", "python"),
		"UV_PYTHON_PREFERENCE":  "only-managed",
		"UV_NO_CONFIG":          "1",
		"HTTPS_PROXY":           "http://proxy.example:3128",
		"PATH":                  "/usr/bin",
	}
	for key, value := range want {
		if got, ok := envValue(env, key); !ok || got != value {
			t.Errorf("%s = %q, %v; want %q", key, got, ok, value)
		}
	}
	for _, prefix := range []string{"EXAMPLE_TOKEN", "UV_INDEX_URL", "PYTHONPATH"} {
		if hasEnvPrefix(env, prefix) {
			t.Errorf("the environment holds %s", prefix)
		}
	}
}

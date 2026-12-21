package enginemgr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/winsys"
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

func TestEnsureUVRefusesInvalidArchiveDirectory(t *testing.T) {
	tests := []struct{ name, dir string }{
		{"parent", "../uv"},
		{"nested", "uv/other"},
		{"backslash", `uv\folder`},
		{"absolute", "/uv"},
		{"dot", "."},
		{"dot dot", ".."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newLinuxFixture(t)
			pin := fx.opts.UVPins["linux-x64"]
			pin.Dir = tt.dir
			fx.opts.UVPins["linux-x64"] = pin
			in := fx.installer()
			_, _, err := in.ensureUV(t.Context(), nil)
			wantInstallCode(t, err, "uv_not_pinned")
		})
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

func TestUVLeftoverVersion(t *testing.T) {
	tests := []struct {
		name    string
		dir     bool
		version string
		ok      bool
	}{
		{".download-0.14.0.zip", false, "0.14.0", true},
		{".download-0.14.0.tar.gz", false, "0.14.0", true},
		{".download-0.14.0.tar.gz.part", false, "0.14.0", true},
		{".download-0.14.0.tar.gz.part.json", false, "0.14.0", true},
		{".download-0.14.0.tar.gz.part.lock", false, "0.14.0", true},
		{".download-0.14.0.zip.part", false, "0.14.0", true},
		{".download-0.14.0.zip.part.json", false, "0.14.0", true},
		{".download-0.14.0.zip.part.lock", false, "0.14.0", true},
		{".download-1.2.3-rc.zip.zip", false, "1.2.3-rc.zip", true},
		{".download-1.2.3-rc.zip.part", false, "1.2.3-rc", true},
		{".unpack-0.14.0", true, "0.14.0", true},
		{".unpack-0.14.0.unpack.lock", false, "0.14.0", true},
		{".unpack-0.14.0", false, "", false},
		{".download-junk", false, "", false},
		{".unpack-", true, "", false},
		{".download-.zip", false, "", false},
		{"uv.exe", false, "", false},
		{"0.14.0", true, "", false},
	}
	for _, tt := range tests {
		version, ok := uvLeftoverVersion(tt.name, tt.dir)
		if version != tt.version || ok != tt.ok {
			t.Errorf("uvLeftoverVersion(%q, %v) = %q, %v; want %q, %v", tt.name, tt.dir, version, ok, tt.version, tt.ok)
		}
	}
}

func TestRemoveUVLeftoversLeavesTheFilesOfAHeldDownload(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".download-0.0.3.zip.part": "x",
		".unpack-0.0.3/uv.exe":     "x",
	})
	held := filepath.Join(root, ".download-0.0.3.zip.part.lock")
	unlock, err := winsys.LockTransientFile(held)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			_ = unlock()
		}
	})
	if err := removeUVLeftovers(root, "0.0.3"); !errors.Is(err, winsys.ErrLockHeld) {
		t.Fatalf("removeUVLeftovers with a held download: %v, want ErrLockHeld", err)
	}
	for _, p := range []string{
		filepath.Join(root, ".download-0.0.3.zip.part"),
		filepath.Join(root, ".unpack-0.0.3"),
		held,
	} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s: %v, want it to stay", filepath.Base(p), err)
		}
	}
	// The download lock comes first and is held, so holdLocks stops there and
	// never creates the unpack lock file.
	if _, err := os.Lstat(filepath.Join(root, ".unpack-0.0.3.unpack.lock")); err == nil {
		t.Error("the unpack lock file exists: holdLocks should have stopped at the held download lock")
	}
	released = true
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if err := removeUVLeftovers(root, "0.0.3"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("the uv folder after the removal holds %d entries, want none", len(entries))
	}
}

func TestRemoveUVLeftoversLeavesAVersionWhenItsUnpackLockIsHeld(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".download-0.0.5.zip.part": "x",
		".unpack-0.0.5/uv.exe":     "x",
	})
	held := filepath.Join(root, ".unpack-0.0.5.unpack.lock")
	unlock, err := winsys.LockTransientFile(held)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unlock() })
	if err := removeUVLeftovers(root, "0.0.5"); !errors.Is(err, errLockNotTaken) {
		t.Fatalf("removeUVLeftovers with a held unpack lock: %v, want errLockNotTaken", err)
	}
	for _, p := range []string{
		filepath.Join(root, ".download-0.0.5.zip.part"),
		filepath.Join(root, ".unpack-0.0.5", "uv.exe"),
		held,
	} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s: %v, want it to stay", filepath.Base(p), err)
		}
	}
	// The download lock was taken first and must be released again.
	free, err := winsys.LockTransientFile(filepath.Join(root, ".download-0.0.5.zip.part.lock"))
	if err != nil {
		t.Fatalf("the download lock is still held: %v", err)
	}
	if err := free(); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveUVLeftoversRemovesLeftoverLockFiles(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".download-0.0.4.zip.part.lock": "",
		".unpack-0.0.4.unpack.lock":     "",
		".download-0.0.4.zip.part.json": "{}",
	})
	if err := removeUVLeftovers(root, "0.0.4"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("the uv folder after the removal holds %d entries, want none", len(entries))
	}
}

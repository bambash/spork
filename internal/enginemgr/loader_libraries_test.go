package enginemgr

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
)

// The tests of this file run on Linux only: the folder that an install makes
// is checked with the modes and owners of Linux. The Linux jobs of CI run them.

// wheelPath is where the fake server serves the wheel of a platform.
func wheelPath(platform string) string { return "/wheel/" + platform + ".whl" }

// wheelEntries are the entries of the fake cuBLAS wheel. The content is
// invented. The first three are the files that Spork takes.
func wheelEntries() map[string]string {
	return map[string]string{
		"nvidia/cu13/lib/libcublas.so.13":                     "invented libcublas",
		"nvidia/cu13/lib/libcublasLt.so.13":                   "invented libcublasLt",
		"nvidia_cublas-13.11.0.59.dist-info/licenses/LICENSE": "invented licence text",
		"nvidia/cu13/lib/libnvblas.so.13":                     "invented nvblas",
		"nvidia/cu13/include/cublas.h":                        "/* invented */",
		"nvidia_cublas-13.11.0.59.dist-info/RECORD":           "invented record",
	}
}

// wheelFiles are the names that Spork puts into the folder of the copy, with
// their content.
func wheelFiles() map[string]string {
	return map[string]string{
		"libcublas.so.13":    "invented libcublas",
		"libcublasLt.so.13":  "invented libcublasLt",
		"LICENSE-cublas.txt": "invented licence text",
	}
}

// serveWheelData serves data as the wheel of the platform and pins it. The
// pinned files are those of wheelEntries.
func (fx *fixture) serveWheelData(platform string, data []byte) {
	fx.t.Helper()
	fx.setFile(wheelPath(platform), data)
	content := wheelEntries()
	pinned := func(entry, name string) LibraryFile {
		return LibraryFile{Entry: entry, Name: name, Size: int64(len(content[entry])), SHA256: sumHex([]byte(content[entry]))}
	}
	fx.opts.LibraryPins = map[string]LibraryPin{platform: {
		Source: "NVIDIA", Package: "nvidia-cublas", Version: "13.11.0.59",
		URL: fx.srv.URL + wheelPath(platform), Size: int64(len(data)), SHA256: sumHex(data),
		Licence: testLicence,
		Files: []LibraryFile{
			pinned("nvidia/cu13/lib/libcublas.so.13", "libcublas.so.13"),
			pinned("nvidia/cu13/lib/libcublasLt.so.13", "libcublasLt.so.13"),
			pinned("nvidia_cublas-13.11.0.59.dist-info/licenses/LICENSE", "LICENSE-cublas.txt"),
		},
	}}
}

// serveWheel serves the wheel of files for the platform and pins it.
func (fx *fixture) serveWheel(platform string, files map[string]string) {
	fx.t.Helper()
	fx.serveWheelData(platform, zipOf(fx.t, files))
}

// linuxPlatforms are the two Linux platforms of a release, with the folder of
// their uv archive.
var linuxPlatforms = []struct{ platform, uvDir string }{
	{"linux-x64", "uv-x86_64-unknown-linux-gnu"},
	{"linux-arm64", "uv-aarch64-unknown-linux-gnu"},
}

// skipWithoutLinux skips a test that checks the modes of Linux.
func skipWithoutLinux(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the folder checks of an install use Linux modes and owners")
	}
}

// installLinux runs one install of the test release and returns its end.
func installLinux(t *testing.T, fx *fixture) apitypes.EngineInstall {
	t.Helper()
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	return fx.wait()
}

// setCublasDir gives the channel an adapter with the setting engines.cublas_dir.
func setCublasDir(fx *fixture, dir string) {
	channel := fx.opts.Channels[0].(basaltChannel)
	channel.adapter = basalt.New(basalt.Options{GOOS: "linux", CublasDir: dir,
		Runner: versionRunner{version: testVersion}, Environ: func() []string { return nil }})
	fx.opts.Channels[0] = channel
}

// makeCublasFolder makes a folder of the setting with the files, in the modes
// that the folder check accepts.
func makeCublasFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cublas")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The umask can narrow the mode of Mkdir, so the mode is set again.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// findStepNote returns the state and the note of a step of an install.
func findStepNote(end *apitypes.EngineInstall, step string) (string, string) {
	if s := findStep(end, step); s != nil {
		return s.State, s.Note
	}
	return "", ""
}

// doctorLoaderPath returns the variable LD_LIBRARY_PATH of the doctor, which
// is the second run of an install.
func doctorLoaderPath(t *testing.T, fx *fixture) (string, bool) {
	t.Helper()
	commands := fx.runner.commands()
	if len(commands) < 2 {
		t.Fatalf("runs = %d, want uv sync and doctor", len(commands))
	}
	return envValue(commands[1].Env, "LD_LIBRARY_PATH")
}

// resolved returns the path with its links followed, as the adapter gives it.
func resolved(t *testing.T, path string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// sortedNames returns the names of the entries of dir.
func sortedNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

func TestLinuxInstallDownloadsCublasWhenTheSystemHasNone(t *testing.T) {
	skipWithoutLinux(t)
	for _, tt := range linuxPlatforms {
		t.Run(tt.platform, func(t *testing.T) {
			fx := newLinuxFixtureOn(t, tt.platform, tt.uvDir)
			fx.opts.SystemLibraries = func([]string) bool { return false }
			fx.serveWheel(tt.platform, wheelEntries())
			end := installLinux(t, fx)
			if end.State != apitypes.EngineInstallDone {
				t.Fatalf("state = %s, step %s, code %s: %s", end.State, end.FailedStep, end.Code, end.Message)
			}
			folder := filepath.Join(fx.finalDir(), basalt.CublasFolder)
			if got, want := sortedNames(t, folder), []string{"LICENSE-cublas.txt", "libcublas.so.13", "libcublasLt.so.13"}; !slices.Equal(got, want) {
				t.Errorf("folder holds %v, want %v", got, want)
			}
			for name, want := range wheelFiles() {
				info, err := os.Lstat(filepath.Join(folder, name))
				if err != nil {
					t.Fatal(err)
				}
				if data, _ := os.ReadFile(filepath.Join(folder, name)); string(data) != want {
					t.Errorf("%s = %q, want %q", name, data, want)
				}
				if p := info.Mode().Perm(); p != 0o644 && p != 0o755 {
					t.Errorf("%s has mode %o, want 644 or 755", name, p)
				}
			}
			if info, err := os.Lstat(folder); err != nil || info.Mode().Perm() != 0o755 {
				t.Errorf("the folder has mode %v, %v; want 755", info, err)
			}
			if n := fx.hitsOf(wheelPath(tt.platform)); n != 1 {
				t.Errorf("downloads of the wheel = %d, want 1", n)
			}
			if state, note := findStepNote(&end, apitypes.EngineInstallStepLibraries); state != apitypes.EngineStepDone || !strings.Contains(note, "Downloaded nvidia-cublas 13.11.0.59") {
				t.Errorf("libraries step = %s, %q", state, note)
			}
			fx.host.mu.Lock()
			registered := slices.Clone(fx.host.registered)
			fx.host.mu.Unlock()
			if len(registered) != 1 || registered[0].Managed == nil {
				t.Fatalf("registered = %+v, want one managed copy", registered)
			}
			m := registered[0].Managed
			if m.LibrariesFrom != fx.srv.URL+wheelPath(tt.platform) || m.LibrariesPackage != "nvidia-cublas 13.11.0.59" ||
				m.LibrariesArchiveSHA256 != sumHex(fx.files[wheelPath(tt.platform)]) || len(m.Libraries) != 3 {
				t.Errorf("managed facts = %+v", m)
			}
			got, ok := doctorLoaderPath(t, fx)
			if !ok || got != resolved(t, folder) {
				t.Errorf("doctor LD_LIBRARY_PATH = %q, %v; want the folder %q", got, ok, resolved(t, folder))
			}
		})
	}
}

func TestLinuxInstallUsesTheSystemCublas(t *testing.T) {
	skipWithoutLinux(t)
	for _, tt := range linuxPlatforms {
		t.Run(tt.platform, func(t *testing.T) {
			fx := newLinuxFixtureOn(t, tt.platform, tt.uvDir)
			fx.serveWheel(tt.platform, wheelEntries())
			end := installLinux(t, fx)
			if end.State != apitypes.EngineInstallDone {
				t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
			}
			if state, note := findStepNote(&end, apitypes.EngineInstallStepLibraries); state != apitypes.EngineStepSkipped || note != "The system has the cuBLAS libraries, so Spork downloads nothing." {
				t.Errorf("libraries step = %s, %q", state, note)
			}
			if n := fx.hitsOf(wheelPath(tt.platform)); n != 0 {
				t.Errorf("downloads of the wheel = %d, want 0", n)
			}
			if _, err := os.Lstat(filepath.Join(fx.finalDir(), basalt.CublasFolder)); err == nil {
				t.Error("the system has the libraries, and the copy holds a folder of them")
			}
			if _, ok := doctorLoaderPath(t, fx); ok {
				t.Error("the doctor sets LD_LIBRARY_PATH while the system has the libraries")
			}
		})
	}
}

func TestLinuxInstallUsesTheFolderOfTheSetting(t *testing.T) {
	skipWithoutLinux(t)
	for _, tt := range linuxPlatforms {
		t.Run(tt.platform, func(t *testing.T) {
			dir := makeCublasFolder(t, wheelFiles())
			fx := newLinuxFixtureOn(t, tt.platform, tt.uvDir)
			fx.opts.SystemLibraries = func([]string) bool { return false }
			fx.serveWheel(tt.platform, wheelEntries())
			setCublasDir(fx, dir)
			end := installLinux(t, fx)
			if end.State != apitypes.EngineInstallDone {
				t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
			}
			if state, note := findStepNote(&end, apitypes.EngineInstallStepLibraries); state != apitypes.EngineStepSkipped || !strings.Contains(note, "engines.cublas_dir") {
				t.Errorf("libraries step = %s, %q", state, note)
			}
			if n := fx.hitsOf(wheelPath(tt.platform)); n != 0 {
				t.Errorf("downloads of the wheel = %d, want 0", n)
			}
			if got, ok := doctorLoaderPath(t, fx); !ok || got != resolved(t, dir) {
				t.Errorf("doctor LD_LIBRARY_PATH = %q, %v; want the setting's folder", got, ok)
			}
		})
	}
}

func TestLinuxInstallRefusesABadSettingBeforeAnyDownload(t *testing.T) {
	skipWithoutLinux(t)
	dir := makeCublasFolder(t, map[string]string{"libcublas.so.13": "invented libcublas"})
	fx := newLinuxFixtureOn(t, "linux-x64", "uv-x86_64-unknown-linux-gnu")
	fx.opts.SystemLibraries = func([]string) bool { return false }
	fx.serveWheel("linux-x64", wheelEntries())
	setCublasDir(fx, dir)
	end := installLinux(t, fx)
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureCublasNotFound {
		t.Fatalf("state = %s, code %s, want cublas_not_found", end.State, end.Code)
	}
	if !strings.Contains(end.Message, "engines.cublas_dir") {
		t.Errorf("message = %q, want the setting named", end.Message)
	}
	if n := fx.hitsOf(wheelPath("linux-x64")); n != 0 {
		t.Errorf("downloads of the wheel = %d, want 0", n)
	}
	fx.assertNothingWritten("c-old")
}

// publishLinuxRelease serves a release of Basalt for the platform, with an
// archive of its own and the CUDA release cuda, signed by the key of the
// fixture.
func publishLinuxRelease(fx *fixture, platform, version, cuda string) {
	fx.t.Helper()
	top := "basalt-v" + version + "-" + platform + "/"
	archive := tarOf(fx.t, map[string]string{
		top + "bin/basalt":        "invented launcher",
		top + "bin/basalt-vision": "invented vision",
		top + "pyproject.toml":    "[project]\n",
		top + "uv.lock":           "version = 1\n",
	})
	name := basalt.ArchiveName(version, platform)
	m := map[string]any{
		"schema": 1, "version": version, "tag": "v" + version,
		"commit": strings.Repeat("ab", 20), "min_driver": 580,
		"assets": []map[string]any{{
			"name": name, "platform": platform,
			"size": len(archive), "sha256": sumHex(archive), "cuda_version": cuda,
		}},
	}
	body, err := json.Marshal(m)
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.setFile(assetPath(version, name), archive)
	fx.setFile(assetPath(version, basalt.ManifestName), body)
	fx.setFile(assetPath(version, basalt.SignatureName), fx.signer.sign(body, "basalt v"+version))
}

func TestLinuxSecondInstallTakesTheLibrariesOfTheFirst(t *testing.T) {
	skipWithoutLinux(t)
	fx := newLinuxFixtureOn(t, "linux-x64", "uv-x86_64-unknown-linux-gnu")
	fx.opts.SystemLibraries = func([]string) bool { return false }
	fx.serveWheel("linux-x64", wheelEntries())
	if end := installLinux(t, fx); end.State != apitypes.EngineInstallDone {
		t.Fatalf("first install: state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	const second = "1.2.1"
	publishLinuxRelease(fx, "linux-x64", second, "13.0.2")
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: second}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("second install: state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	if n := fx.hitsOf(wheelPath("linux-x64")); n != 1 {
		t.Errorf("downloads of the wheel = %d, want 1: the second install lends", n)
	}
	first := filepath.Join(fx.layout.EnginesDir(), "basalt", testVersion, basalt.CublasFolder)
	again := filepath.Join(fx.layout.EnginesDir(), "basalt", second, basalt.CublasFolder)
	for name := range wheelFiles() {
		a, errA := os.Stat(filepath.Join(first, name))
		b, errB := os.Stat(filepath.Join(again, name))
		if errA != nil || errB != nil || !os.SameFile(a, b) {
			t.Errorf("%s is not shared between the copies: %v, %v", name, errA, errB)
		}
	}
	if err := os.RemoveAll(filepath.Join(fx.layout.EnginesDir(), "basalt", testVersion)); err != nil {
		t.Fatal(err)
	}
	for name, want := range wheelFiles() {
		if data, err := os.ReadFile(filepath.Join(again, name)); err != nil || string(data) != want {
			t.Errorf("%s after the first copy is gone = %q, %v", name, data, err)
		}
	}
}

func TestLinuxAChangedLibraryIsNotLent(t *testing.T) {
	skipWithoutLinux(t)
	fx := newLinuxFixtureOn(t, "linux-x64", "uv-x86_64-unknown-linux-gnu")
	fx.opts.SystemLibraries = func([]string) bool { return false }
	fx.serveWheel("linux-x64", wheelEntries())
	if end := installLinux(t, fx); end.State != apitypes.EngineInstallDone {
		t.Fatalf("first install: state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	// One byte changes, and the size stays the same.
	changed := filepath.Join(fx.layout.EnginesDir(), "basalt", testVersion, basalt.CublasFolder, "libcublas.so.13")
	if err := os.WriteFile(changed, []byte("invented libcublaz"), 0o644); err != nil {
		t.Fatal(err)
	}
	const second = "1.2.1"
	publishLinuxRelease(fx, "linux-x64", second, "13.0.2")
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: second}); err != nil {
		t.Fatal(err)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallDone {
		t.Fatalf("second install: state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	if n := fx.hitsOf(wheelPath("linux-x64")); n != 2 {
		t.Errorf("downloads of the wheel = %d, want 2: a changed copy is not lent", n)
	}
}

func TestLinuxAnAdoptedCopyLendsNothing(t *testing.T) {
	skipWithoutLinux(t)
	fx := newLinuxFixtureOn(t, "linux-x64", "uv-x86_64-unknown-linux-gnu")
	fx.opts.SystemLibraries = func([]string) bool { return false }
	fx.serveWheel("linux-x64", wheelEntries())
	adopted := t.TempDir()
	folder := filepath.Join(adopted, basalt.CublasFolder)
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range wheelFiles() {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fx.host.mu.Lock()
	fx.host.records = append(fx.host.records, Record{ID: "c-adopted", Engine: engine.Basalt, Dir: adopted, Root: adopted,
		Executable: filepath.Join(adopted, "bin", "basalt"), Version: "1.0.0", Adopted: true, Health: engine.HealthOK})
	fx.host.mu.Unlock()
	if end := installLinux(t, fx); end.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	if n := fx.hitsOf(wheelPath("linux-x64")); n != 1 {
		t.Errorf("downloads of the wheel = %d, want 1: a copy that Spork did not install lends nothing", n)
	}
}

// zipWithEntries returns a zip archive of files, and of links, each entry of
// which is a link with the target that the map gives.
func zipWithEntries(t *testing.T, files map[string]string, links map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range links {
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		h.SetMode(fs.ModeSymlink | 0o777)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(target)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLinuxCublasFailuresLeaveNothing(t *testing.T) {
	skipWithoutLinux(t)
	const p = "linux-x64"
	outside := map[string]string{"../../escape.so": "invented escape"}
	cases := []struct {
		name  string
		setup func(fx *fixture)
		code  string
	}{
		{"another SHA-256 of the wheel", func(fx *fixture) {
			fx.serveWheel(p, wheelEntries())
			pin := fx.opts.LibraryPins[p]
			pin.SHA256 = strings.Repeat("0", 64)
			fx.opts.LibraryPins[p] = pin
		}, apitypes.InstallFailureHashMismatch},
		{"another size of the wheel", func(fx *fixture) {
			fx.serveWheel(p, wheelEntries())
			pin := fx.opts.LibraryPins[p]
			pin.Size++
			fx.opts.LibraryPins[p] = pin
		}, apitypes.InstallFailureSizeMismatch},
		{"no wheel at the address", func(fx *fixture) {
			fx.serveWheel(p, wheelEntries())
			pin := fx.opts.LibraryPins[p]
			pin.URL = fx.srv.URL + "/wheel/missing.whl"
			fx.opts.LibraryPins[p] = pin
		}, apitypes.InstallFailureLibraryDownload},
		{"another SHA-256 of a library", func(fx *fixture) {
			fx.serveWheel(p, wheelEntries())
			pin := fx.opts.LibraryPins[p]
			pin.Files = slices.Clone(pin.Files)
			pin.Files[0].SHA256 = strings.Repeat("0", 64)
			fx.opts.LibraryPins[p] = pin
		}, apitypes.InstallFailureHashMismatch},
		{"an entry that leaves the folder", func(fx *fixture) {
			fx.serveWheelData(p, zipWithEntries(fx.t, mergeFiles(wheelEntries(), outside), nil))
		}, apitypes.InstallFailureArchiveRefused},
		{"an entry that is a link", func(fx *fixture) {
			files := wheelEntries()
			delete(files, "nvidia/cu13/lib/libcublas.so.13")
			fx.serveWheelData(p, zipWithEntries(fx.t, files, map[string]string{"nvidia/cu13/lib/libcublas.so.13": "libcublasLt.so.13"}))
		}, apitypes.InstallFailureArchiveRefused},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			fx := newLinuxFixtureOn(t, p, "uv-x86_64-unknown-linux-gnu")
			fx.opts.SystemLibraries = func([]string) bool { return false }
			tt.setup(fx)
			end := installLinux(t, fx)
			if end.State != apitypes.EngineInstallFailed || end.Code != tt.code {
				t.Fatalf("state = %s, code %s, want %s: %s", end.State, end.Code, tt.code, end.Message)
			}
			fx.assertNothingWritten("c-old")
		})
	}
}

func TestLinuxInstallCountsTheLibrariesInTheFreeSpace(t *testing.T) {
	skipWithoutLinux(t)
	const p = "linux-x64"
	fx := newLinuxFixtureOn(t, p, "uv-x86_64-unknown-linux-gnu")
	fx.serveWheel(p, wheelEntries())
	// The pin states a large wheel: the room for it must be counted.
	pin := fx.opts.LibraryPins[p]
	pin.Size = 1 << 30
	fx.opts.LibraryPins[p] = pin
	archive := fx.files[assetPath(testVersion, basalt.ArchiveName(testVersion, p))]
	// The room for the archive, its unpacked copy and the environment, without
	// the libraries.
	free := uint64(2*len(archive)) + uint64(envBound) + 1<<20
	fx.opts.FreeSpace = func(string) (uint64, error) { return free, nil }

	fx.opts.SystemLibraries = func([]string) bool { return false }
	end := installLinux(t, fx)
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureNoSpace {
		t.Fatalf("state = %s, code %s, want no_space: %s", end.State, end.Code, end.Message)
	}
	if n := fx.hitsOf(wheelPath(p)); n != 0 {
		t.Errorf("downloads before the room check = %d, want 0", n)
	}

	// A system with the libraries needs no room for them.
	fx = newLinuxFixtureOn(t, p, "uv-x86_64-unknown-linux-gnu")
	fx.serveWheel(p, wheelEntries())
	fx.opts.FreeSpace = func(string) (uint64, error) { return free, nil }
	if end := installLinux(t, fx); end.State != apitypes.EngineInstallDone {
		t.Fatalf("with the system libraries: state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
}

func TestLinuxAnotherCudaMajorDownloadsNothing(t *testing.T) {
	skipWithoutLinux(t)
	for _, tt := range []struct {
		cuda     string
		download bool
	}{
		{"14.0.0", false},
		{"", true},
	} {
		t.Run("cuda "+tt.cuda, func(t *testing.T) {
			fx := newLinuxFixtureOn(t, "linux-x64", "uv-x86_64-unknown-linux-gnu")
			fx.opts.SystemLibraries = func([]string) bool { return false }
			fx.serveWheel("linux-x64", wheelEntries())
			publishLinuxRelease(fx, "linux-x64", testVersion, tt.cuda)
			end := installLinux(t, fx)
			if end.State != apitypes.EngineInstallDone {
				t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
			}
			state, note := findStepNote(&end, apitypes.EngineInstallStepLibraries)
			n := fx.hitsOf(wheelPath("linux-x64"))
			if tt.download && (n != 1 || state != apitypes.EngineStepDone) {
				t.Errorf("downloads = %d, step %s; want one download", n, state)
			}
			if !tt.download && (n != 0 || state != apitypes.EngineStepSkipped || !strings.Contains(note, "built for CUDA 14.0.0")) {
				t.Errorf("downloads = %d, step %s, note %q; want none and the note", n, state, note)
			}
		})
	}
}

func TestLinuxHomeWithAColonStopsBeforeTheDownload(t *testing.T) {
	skipWithoutLinux(t)
	fx := newLinuxFixtureOn(t, "linux-x64", "uv-x86_64-unknown-linux-gnu")
	fx.opts.SystemLibraries = func([]string) bool { return false }
	fx.serveWheel("linux-x64", wheelEntries())
	fx.layout.Home = filepath.Join(t.TempDir(), "a:b", "home")
	fx.opts.Layout.Home = fx.layout.Home
	end := installLinux(t, fx)
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureLibraryCopy {
		t.Fatalf("state = %s, code %s, want library_copy_failed", end.State, end.Code)
	}
	if n := fx.hitsOf(wheelPath("linux-x64")); n != 0 {
		t.Errorf("downloads = %d, want 0", n)
	}
}

func TestLinuxReleasesNameTheLicenceOnlyWithADownload(t *testing.T) {
	skipWithoutLinux(t)
	fx := newLinuxFixtureOn(t, "linux-x64", "uv-x86_64-unknown-linux-gnu")
	fx.serveWheel("linux-x64", wheelEntries())
	out, err := fx.installer().Releases(t.Context(), "basalt", false)
	if err != nil {
		t.Fatal(err)
	}
	if out.LibrariesLicence != testLicence {
		t.Errorf("licence = %q, want %q", out.LibrariesLicence, testLicence)
	}
	if n := fx.hitsOf(wheelPath("linux-x64")); n != 0 {
		t.Errorf("requests for the wheel = %d, want 0", n)
	}

	fx = newLinuxFixtureOn(t, "linux-x64", "uv-x86_64-unknown-linux-gnu")
	fx.serveWheel("linux-x64", wheelEntries())
	setCublasDir(fx, makeCublasFolder(t, wheelFiles()))
	out, err = fx.installer().Releases(t.Context(), "basalt", false)
	if err != nil {
		t.Fatal(err)
	}
	if out.LibrariesLicence != "" {
		t.Errorf("licence with a setting = %q, want none", out.LibrariesLicence)
	}
}

// glibcCacheEntry is one entry of a glibc loader cache.
type glibcCacheEntry struct {
	flags      uint32
	name, path string
}

// glibcCache returns a loader cache in the format of glibc, with the entries.
// Its offsets count from the magic, which starts the file.
func glibcCache(entries []glibcCacheEntry) []byte {
	const headerLen, entryLen = 48, 24
	header := make([]byte, headerLen)
	copy(header, "glibc-ld.so.cache1.1")
	binary.LittleEndian.PutUint32(header[20:24], uint32(len(entries)))
	table := make([]byte, entryLen*len(entries))
	var text []byte
	offset := func(s string) uint32 {
		at := uint32(headerLen + entryLen*len(entries) + len(text))
		text = append(append(text, s...), 0)
		return at
	}
	for i, e := range entries {
		binary.LittleEndian.PutUint32(table[i*entryLen:], e.flags)
		binary.LittleEndian.PutUint32(table[i*entryLen+4:], offset(e.name))
		binary.LittleEndian.PutUint32(table[i*entryLen+8:], offset(e.path))
	}
	return append(append(header, table...), text...)
}

func TestSystemHasLibrariesReadsTheCache(t *testing.T) {
	skipWithoutLinux(t)
	dir := t.TempDir()
	lib := func(name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("invented library"), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const amd64, arm64 = 0x0303, 0x0a03
	both := []glibcCacheEntry{
		{amd64, "libcublas.so.13", lib("libcublas.so.13")},
		{amd64, "libcublasLt.so.13", lib("libcublasLt.so.13")},
	}
	write := func(data []byte) string {
		path := filepath.Join(dir, "ld.so.cache")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	names := basalt.LoaderLibraries()
	gone := filepath.Join(dir, "gone.so")
	for _, tt := range []struct {
		name     string
		cache    []byte
		platform string
		want     bool
	}{
		{"both names of the processor", glibcCache(both), "linux-x64", true},
		{"the other processor", glibcCache(both), "linux-arm64", false},
		{"one name missing", glibcCache(both[:1]), "linux-x64", false},
		{"a file that is gone", glibcCache([]glibcCacheEntry{
			{amd64, "libcublas.so.13", lib("libcublas.so.13")},
			{amd64, "libcublasLt.so.13", gone},
		}), "linux-x64", false},
		{"the arm64 flags", glibcCache([]glibcCacheEntry{
			{arm64, "libcublas.so.13", lib("libcublas.so.13")},
			{arm64, "libcublasLt.so.13", lib("libcublasLt.so.13")},
		}), "linux-arm64", true},
		{"a damaged cache", glibcCache(both)[:60], "linux-x64", false},
		{"no processor of the platform", glibcCache(both), "windows-arm64", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := systemHasLibrariesIn(write(tt.cache), tt.platform, names); got != tt.want {
				t.Errorf("systemHasLibrariesIn = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMadeCublasFolderPassesTheCheck(t *testing.T) {
	skipWithoutLinux(t)
	dir := makeCublasFolder(t, wheelFiles())
	if err := basalt.CheckCublasFolder(dir); err != nil {
		t.Fatalf("a folder made with the install modes fails the check: %v", err)
	}
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	if err := basalt.CheckCublasFolder(dir); err == nil {
		t.Error("a group-writable folder passes the check")
	}
}

// The tests below are pure logic. They run on every system, Windows included:
// they unpack zip archives and read files, and they check no Linux mode.

// realWheelNames are the 13 entries of the Arm64 and x86-64 cuBLAS wheels of
// 13.11.0.59, as their zip directories state them. The content is invented.
var realWheelNames = []string{
	"nvidia/cu13/include/cublas.h",
	"nvidia/cu13/include/cublasLt.h",
	"nvidia/cu13/include/cublasXt.h",
	"nvidia/cu13/include/cublas_api.h",
	"nvidia/cu13/include/cublas_v2.h",
	"nvidia/cu13/include/nvblas.h",
	"nvidia/cu13/lib/libcublas.so.13",
	"nvidia/cu13/lib/libcublasLt.so.13",
	"nvidia/cu13/lib/libnvblas.so.13",
	"nvidia_cublas-13.11.0.59.dist-info/METADATA",
	"nvidia_cublas-13.11.0.59.dist-info/WHEEL",
	"nvidia_cublas-13.11.0.59.dist-info/licenses/LICENSE",
	"nvidia_cublas-13.11.0.59.dist-info/RECORD",
}

// realLayoutWheel returns a wheel with the entries of the real wheel and
// invented content. The pin's sizes are set to that content, so only the
// entry count and the names are the real ones; the limits are the pin's own.
func realLayoutWheel(t *testing.T, pin LibraryPin) ([]byte, LibraryPin) {
	t.Helper()
	files := make(map[string]string, len(realWheelNames))
	for _, name := range realWheelNames {
		files[name] = "invented " + name
	}
	pin.Files = slices.Clone(pin.Files)
	for i := range pin.Files {
		pin.Files[i].Size = int64(len(files[pin.Files[i].Entry]))
	}
	return zipOf(t, files), pin
}

// TestRealWheelLayoutUnpacksUnderItsPinLimits unpacks a wheel with the entries
// of the real wheel under the limits of the pin of each Linux platform. A limit
// that is too small refuses it, so this test guards the limits.
func TestRealWheelLayoutUnpacksUnderItsPinLimits(t *testing.T) {
	for _, tt := range linuxPlatforms {
		t.Run(tt.platform, func(t *testing.T) {
			pin, ok := DefaultLibraryPins()[tt.platform]
			if !ok {
				t.Fatalf("no pin for %s", tt.platform)
			}
			data, pin := realLayoutWheel(t, pin)
			zipPath := filepath.Join(t.TempDir(), "wheel.zip")
			if err := os.WriteFile(zipPath, data, 0o600); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(t.TempDir(), "unpacked")
			client := fetch.New(fetch.Options{})
			if err := client.ExtractZipFiles(t.Context(), zipPath, dest, zipFilesOf(pin), pinLimits(pin)); err != nil {
				t.Fatalf("the real layout is refused under the pin's limits: %v", err)
			}
			for _, f := range pin.Files {
				if data, err := os.ReadFile(filepath.Join(dest, f.Name)); err != nil || string(data) != "invented "+f.Entry {
					t.Errorf("%s = %q, %v", f.Name, data, err)
				}
			}
		})
	}
}

// TestUnpackLimitsRefuseOversizedContent checks that the unpack refuses a file
// over the one-file cap and a set of files over the total cap of the pin.
func TestUnpackLimitsRefuseOversizedContent(t *testing.T) {
	for _, tt := range linuxPlatforms {
		t.Run(tt.platform, func(t *testing.T) {
			pin := DefaultLibraryPins()[tt.platform]
			data, pin := realLayoutWheel(t, pin)
			zipPath := filepath.Join(t.TempDir(), "wheel.zip")
			if err := os.WriteFile(zipPath, data, 0o600); err != nil {
				t.Fatal(err)
			}
			client := fetch.New(fetch.Options{})
			one, total := pinLimits(pin), pinLimits(pin)
			one.MaxFileBytes = 4
			total.MaxTotalBytes = 8
			for name, limits := range map[string]fetch.Limits{"one file over the cap": one, "files over the total": total} {
				dest := filepath.Join(t.TempDir(), "unpacked")
				var refused *fetch.ArchiveError
				if err := client.ExtractZipFiles(t.Context(), zipPath, dest, zipFilesOf(pin), limits); !errors.As(err, &refused) {
					t.Errorf("%s: err = %v, want an archive refusal", name, err)
				}
				if _, err := os.Lstat(dest); err == nil {
					t.Errorf("%s: the folder %s exists after the refusal", name, dest)
				}
			}
		})
	}
}

// TestWheelDownloadChecksTheWholeFile serves the wheel over https and checks
// the download against the pin: the right bytes pass, and another SHA-256 or
// another size is refused before the file gets its name.
func TestWheelDownloadChecksTheWholeFile(t *testing.T) {
	data := zipOf(t, map[string]string{"nvidia/cu13/lib/libcublas.so.13": "invented"})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	client := fetch.New(fetch.Options{HTTPClient: srv.Client(), CacheDir: t.TempDir(),
		FreeSpace: func(string) (uint64, error) { return 1 << 40, nil }})
	pin := LibraryPin{URL: srv.URL + "/wheel.whl", Size: int64(len(data)), SHA256: sumHex(data)}

	res, err := client.Download(t.Context(), wheelRequest(pin, filepath.Join(t.TempDir(), "wheel.whl")))
	if err != nil {
		t.Fatalf("the right wheel is refused: %v", err)
	}
	if res.SHA256 != pin.SHA256 {
		t.Errorf("hash = %s, want the pinned one", res.SHA256)
	}

	wrongHash := pin
	wrongHash.SHA256 = strings.Repeat("0", 64)
	var hash *fetch.HashMismatchError
	if _, err := client.Download(t.Context(), wheelRequest(wrongHash, filepath.Join(t.TempDir(), "a.whl"))); !errors.As(err, &hash) {
		t.Errorf("another SHA-256: err = %v, want a hash mismatch", err)
	}

	wrongSize := pin
	wrongSize.Size = pin.Size + 1
	var size *fetch.SizeMismatchError
	if _, err := client.Download(t.Context(), wheelRequest(wrongSize, filepath.Join(t.TempDir(), "b.whl"))); !errors.As(err, &size) {
		t.Errorf("another size: err = %v, want a size mismatch", err)
	}
}

// TestUnpackedFileMustMatchItsPin checks the hash and the size of each file
// after the unpack, so a file of another content is never placed.
func TestUnpackedFileMustMatchItsPin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "libcublas.so.13")
	if err := os.WriteFile(path, []byte("invented"), 0o644); err != nil {
		t.Fatal(err)
	}
	good := LibraryFile{Name: "libcublas.so.13", Size: 8, SHA256: sumHex([]byte("invented"))}
	if ok, err := unpackedMatches(t.Context(), path, good); err != nil || !ok {
		t.Errorf("the pinned file = %v, %v; want a match", ok, err)
	}
	wrong := good
	wrong.SHA256 = strings.Repeat("0", 64)
	if ok, err := unpackedMatches(t.Context(), path, wrong); err != nil || ok {
		t.Errorf("another SHA-256 = %v, %v; want no match", ok, err)
	}
	wrongSize := good
	wrongSize.Size = 9
	if ok, err := unpackedMatches(t.Context(), path, wrongSize); err != nil || ok {
		t.Errorf("another size = %v, %v; want no match", ok, err)
	}
}

// TestWheelWithAnotherNameOfALibraryIsRefused checks that the unpack takes
// the entry that the pin names, and no entry with a similar name.
func TestWheelWithAnotherNameOfALibraryIsRefused(t *testing.T) {
	for _, tt := range linuxPlatforms {
		t.Run(tt.platform, func(t *testing.T) {
			pin := DefaultLibraryPins()[tt.platform]
			_, pin = realLayoutWheel(t, pin)
			files := make(map[string]string)
			for _, name := range realWheelNames {
				files[name] = "invented " + name
			}
			delete(files, "nvidia/cu13/lib/libcublas.so.13")
			files["nvidia/cu13/lib/libcublas.so.13.1"] = "invented"
			zipPath := filepath.Join(t.TempDir(), "wheel.zip")
			if err := os.WriteFile(zipPath, zipOf(t, files), 0o600); err != nil {
				t.Fatal(err)
			}
			var missing *fetch.MissingEntryError
			err := fetch.New(fetch.Options{}).ExtractZipFiles(t.Context(), zipPath, filepath.Join(t.TempDir(), "u"), zipFilesOf(pin), pinLimits(pin))
			if !errors.As(err, &missing) || missing.Entry != "nvidia/cu13/lib/libcublas.so.13" {
				t.Errorf("err = %v, want the named entry missing", err)
			}
		})
	}
}

// TestSystemCublasMeansNoDownload checks the order of the libraries step: a
// system that has the libraries downloads nothing, and one that has not gets
// the pin of its platform.
func TestSystemCublasMeansNoDownload(t *testing.T) {
	for _, tt := range linuxPlatforms {
		t.Run(tt.platform, func(t *testing.T) {
			lc := basaltChannel{platform: tt.platform}
			for _, c := range []struct {
				system   bool
				download bool
			}{{true, false}, {false, true}} {
				in := &Installer{platform: tt.platform, libraryPins: DefaultLibraryPins(),
					systemLibraries: func([]string) bool { return c.system }}
				w := &work{in: in, archive: Archive{CUDAVersion: "13.0.2"}}
				skip, pin, err := w.loaderPlan(lc, basalt.LoaderLibraries())
				if err != nil {
					t.Fatal(err)
				}
				if got := skip == ""; got != c.download {
					t.Errorf("system has cuBLAS = %v: download = %v, want %v (skip %q)", c.system, got, c.download, skip)
				}
				if c.download && pin.URL == "" {
					t.Error("the plan to download names no pin")
				}
			}
		})
	}
}

// TestLinuxPinsUnpackUnderTheLimitsOfTheirWheel checks that the unpack of each
// Linux pin runs under cublasWheelLimits, and that those limits hold the real
// wheel: its total of 680,404,638 bytes and its 19 files and folders.
func TestLinuxPinsUnpackUnderTheLimitsOfTheirWheel(t *testing.T) {
	want := cublasWheelLimits()
	if want.MaxTotalBytes < 680_404_638 || want.MaxEntries < 19 {
		t.Errorf("the limits %+v do not hold the real wheel", want)
	}
	for _, tt := range linuxPlatforms {
		if got := pinLimits(DefaultLibraryPins()[tt.platform]); got != want {
			t.Errorf("%s: limits = %+v, want %+v", tt.platform, got, want)
		}
	}
}

package vllm

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fetch"
)

// Digests and sizes in the tests are invented.
const (
	testDigestArchive = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	testDigestWheel   = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	testDigestOther   = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
)

const testWheel = "vllm-0.32.0+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl"

// testManifest is a manifest that names the three fixed requirement files.
const testManifest = `{
  "platform": {"python": "3.13"},
  "vllm": {"version": "0.32.0"},
  "requirements": {
    "constraints": "requirements/constraints.txt",
    "runtime_vendor": "requirements/runtime-vendor.txt",
    "runtime": "requirements/runtime.txt"
  }
}`

// testFiles is the file list of a release: no top folder, one wheel.
var testFiles = []string{
	"manifest.json",
	"Install.cmd",
	"wheels/" + testWheel,
	"requirements/constraints.txt",
	"requirements/runtime-vendor.txt",
	"requirements/runtime.txt",
	"scripts/install.ps1",
	"configs/example.yaml",
}

// releaseWith builds a release from its assets. The assets come from JSON,
// so the digest goes through the same parser as the feed.
func releaseWith(t *testing.T, tag string, assets ...string) fetch.Release {
	t.Helper()
	body := fmt.Sprintf(`{"tag":%q,"assets":[%s]}`, tag, strings.Join(assets, ","))
	var r fetch.Release
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("build release: %v", err)
	}
	return r
}

func assetJSON(name, digest string) string {
	return fmt.Sprintf(`{"name":%q,"url":"https://example.invalid/dl/%s","size":1024,"sha256":%q}`, name, name, digest)
}

func testArchiveName() string { return ArchiveName("0.2.2", "windows-arm64") }

// wantCode asserts that err carries the install code.
func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ie *InstallError
	if !errors.As(err, &ie) {
		t.Fatalf("error = %v, want an InstallError with code %q", err, code)
	}
	if ie.Code != code {
		t.Fatalf("code = %q, want %q (%v)", ie.Code, code, err)
	}
	if ie.InstallCode() != code {
		t.Fatalf("InstallCode = %q, want %q", ie.InstallCode(), code)
	}
}

func TestArchiveName(t *testing.T) {
	tests := []struct {
		name, version, platform, want string
	}{
		{"release", "0.2.2", "windows-arm64", "vllm-for-rtx-spark-0.2.2-win_arm64.zip"},
		{"other platform", "0.2.2", "linux-amd64", ""},
		{"path in version", "0.2.2/../x", "windows-arm64", ""},
		{"empty version", "", "windows-arm64", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ArchiveName(tt.version, tt.platform); got != tt.want {
				t.Fatalf("ArchiveName = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWheelPatternAcceptsReleaseNames(t *testing.T) {
	for _, name := range []string{
		testWheel,
		"vllm-0.33.1+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl", // another vLLM version of the same port release
	} {
		if !WheelPattern("0.2.2").MatchString(name) {
			t.Errorf("WheelPattern(0.2.2) refuses %s", name)
		}
	}
}

func TestWheelPatternRefusesOthers(t *testing.T) {
	for _, name := range []string{
		"vllm-0.32.0+rtx_spark.0.2.3-cp313-cp313-win_arm64.whl", // another port version
		"vllm-0.32.0+rtx_spark.0.2.2-cp312-cp312-win_arm64.whl", // another Python
		"vllm-0.32.0+rtx_spark.0.2.2-cp313-cp313-linux_x86_64.whl",
		"wheels/" + testWheel, // a path, not a name
		"vllm-0.32.0+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl.exe",
		"x" + testWheel,
	} {
		if WheelPattern("0.2.2").MatchString(name) {
			t.Errorf("WheelPattern(0.2.2) accepts %s", name)
		}
	}
	if WheelPattern("0.2.2/..").MatchString(testWheel) {
		t.Errorf("a version that is not a version of the port matches a name")
	}
}

func TestVersionFromTag(t *testing.T) {
	good := map[string]string{"v0.2.2": "0.2.2", "v10.0.1": "10.0.1"}
	for tag, want := range good {
		got, err := VersionFromTag(tag)
		if err != nil || got != want {
			t.Errorf("VersionFromTag(%q) = %q, %v; want %q", tag, got, err, want)
		}
	}
	bad := []string{"0.2.2", "v0.2", "v0.2.2 ", "v-0.2.2", "v0.2.2/..", "v0.2.2\n", "v0.2.2-rc.1", "", "vv0.2.2", "v0.2.2\"x"}
	for _, tag := range bad {
		_, err := VersionFromTag(tag)
		wantCode(t, err, apitypes.InstallFailureReleaseNotFound)
	}
}

func TestPickAssetsHappyPath(t *testing.T) {
	r := releaseWith(t, "v0.2.2",
		assetJSON("Install.cmd", testDigestOther),
		assetJSON(testWheel, testDigestWheel),
		assetJSON(testArchiveName(), testDigestArchive),
	)
	got, err := PickAssets(r)
	if err != nil {
		t.Fatalf("PickAssets: %v", err)
	}
	if got.Version != "0.2.2" {
		t.Errorf("Version = %q", got.Version)
	}
	if got.Archive.Name != testArchiveName() || got.Archive.SHA256 != strings.TrimPrefix(testDigestArchive, "sha256:") {
		t.Errorf("Archive = %+v", got.Archive)
	}
	if got.Archive.Size != 1024 || got.Archive.URL == "" {
		t.Errorf("Archive size or URL = %+v", got.Archive)
	}
	if got.Wheel.Name != testWheel || got.Wheel.SHA256 != strings.TrimPrefix(testDigestWheel, "sha256:") {
		t.Errorf("Wheel = %+v", got.Wheel)
	}
}

func TestPickAssetsRefusals(t *testing.T) {
	archive := assetJSON(testArchiveName(), testDigestArchive)
	wheel := assetJSON(testWheel, testDigestWheel)
	tests := []struct {
		name   string
		tag    string
		assets []string
		code   string
	}{
		{"no archive", "v0.2.2", []string{wheel}, apitypes.InstallFailureNoAsset},
		{"two archives", "v0.2.2", []string{archive, assetJSON(testArchiveName(), testDigestOther), wheel}, apitypes.InstallFailureLayoutWrong},
		{"no wheel", "v0.2.2", []string{archive}, apitypes.InstallFailureLayoutWrong},
		{"two wheels", "v0.2.2", []string{archive, wheel, assetJSON("vllm-0.32.0+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl", testDigestOther)}, apitypes.InstallFailureLayoutWrong},
		{"archive without digest", "v0.2.2", []string{assetJSON(testArchiveName(), ""), wheel}, apitypes.InstallFailureChecksumMissing},
		{"wheel with sha512 only", "v0.2.2", []string{archive, `{"name":"` + testWheel + `","url":"https://example.invalid/w","size":1,"sha256":"sha512:` + strings.Repeat("a", 128) + `"}`}, apitypes.InstallFailureChecksumMissing},
		{"bad tag", "0.2.2", []string{archive, wheel}, apitypes.InstallFailureReleaseNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := PickAssets(releaseWith(t, tt.tag, tt.assets...))
			wantCode(t, err, tt.code)
		})
	}
}

func TestPickAssetsNeverPicksInstallScript(t *testing.T) {
	r := releaseWith(t, "v0.2.2", assetJSON("Install.cmd", testDigestOther))
	_, err := PickAssets(r)
	wantCode(t, err, apitypes.InstallFailureNoAsset)
}

// manifestWith returns testManifest with one value replaced.
func manifestWith(old, new string) string {
	return strings.Replace(testManifest, old, new, 1)
}

func TestReadManifestAccepts(t *testing.T) {
	m, err := ReadManifest([]byte(testManifest))
	if err != nil {
		t.Fatalf("ReadManifest: %v", err)
	}
	want := Manifest{Python: "3.13", VLLMVersion: "0.32.0", Constraints: ConstraintsFile, RuntimeVendor: RuntimeVendorFile, Runtime: RuntimeFile}
	if m != want {
		t.Fatalf("Manifest = %+v, want %+v", m, want)
	}
}

func TestReadManifestPinsPython(t *testing.T) {
	_, err := ReadManifest([]byte(manifestWith(`"3.13"`, `"3.12"`)))
	wantCode(t, err, apitypes.InstallFailureManifestSchema)
}

func TestReadManifestRefusesOtherPaths(t *testing.T) {
	for _, repl := range []string{
		`"../requirements/constraints.txt"`,
		`"requirements/other.txt"`,
		`"requirements/constraints.txt "`,
	} {
		data := manifestWith(`"requirements/constraints.txt"`, repl)
		_, err := ReadManifest([]byte(data))
		wantCode(t, err, apitypes.InstallFailureManifestSchema)
	}
}

func TestReadManifestRefusesBadVersionAndJSON(t *testing.T) {
	_, err := ReadManifest([]byte(manifestWith(`"0.32.0"`, `"0.32.0 --index-url x"`)))
	wantCode(t, err, apitypes.InstallFailureManifestSchema)
	_, err = ReadManifest([]byte(`{"platform":`))
	wantCode(t, err, apitypes.InstallFailureManifestSchema)
}

func TestReadManifestTooLarge(t *testing.T) {
	big := []byte(testManifest + strings.Repeat(" ", maxManifestBytes))
	_, err := ReadManifest(big)
	wantCode(t, err, apitypes.InstallFailureManifestSchema)
}

func TestCheckLayoutNoTopFolder(t *testing.T) {
	m, err := ReadManifest([]byte(testManifest))
	if err != nil {
		t.Fatal(err)
	}
	wheel, err := CheckLayout(testFiles, m, "0.2.2")
	if err != nil {
		t.Fatalf("CheckLayout: %v", err)
	}
	if wheel != testWheel {
		t.Fatalf("wheel = %q, want %q", wheel, testWheel)
	}
}

func TestCheckLayoutRefusals(t *testing.T) {
	m, err := ReadManifest([]byte(testManifest))
	if err != nil {
		t.Fatal(err)
	}
	with := func(extra ...string) []string { return append(slices.Clone(testFiles), extra...) }
	without := func(name string) []string {
		var out []string
		for _, f := range testFiles {
			if f != name {
				out = append(out, f)
			}
		}
		return out
	}
	tests := []struct {
		name  string
		files []string
	}{
		{"two wheels", with("wheels/vllm-0.32.0+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl.bak")},
		{"no wheel", without("wheels/" + testWheel)},
		{"missing requirement", without("requirements/runtime.txt")},
		{"top folder", []string{"vllm-for-rtx-spark-0.2.2/manifest.json"}},
		{"wheel of another port version", append(without("wheels/"+testWheel),
			"wheels/vllm-0.32.0+rtx_spark.0.2.3-cp313-cp313-win_arm64.whl")},
		{"wheel of another vLLM version", append(without("wheels/"+testWheel),
			"wheels/vllm-0.31.0+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := CheckLayout(tt.files, m, "0.2.2")
			wantCode(t, err, apitypes.InstallFailureLayoutWrong)
		})
	}
}

func TestCheckRequirementsAcceptsPinned(t *testing.T) {
	data := []byte(`# invented fixture
torch==2.14.0+cu134
torchvision==0.29.0 ; sys_platform == "win32"
numpy==2.3.1
flash-attn @ https://github.com/NVIDIA/pytorch-windows-ci/releases/download/v1/flash_attn-2.8.0-cp313-cp313-win_arm64.whl#sha256=` + strings.Repeat("a", 64) + `

`)
	if err := CheckRequirements("requirements/runtime.txt", data); err != nil {
		t.Fatalf("CheckRequirements: %v", err)
	}
}

func TestCheckRequirementsRefuses(t *testing.T) {
	hash := strings.Repeat("b", 64)
	tests := []struct {
		name, line string
		lineNo     int
	}{
		{"editable", "-e .", 2},
		{"extra index", "--extra-index-url https://example.invalid/simple", 2},
		{"find links", "--find-links x", 2},
		{"index url", "--index-url https://example.invalid/", 2},
		{"constraints include", "-c other.txt", 2},
		{"requirements include", "-r other.txt", 2},
		{"unpinned", "name>=1", 2},
		{"unpinned bare", "numpy", 2},
		{"git address", "git+https://github.com/x/y.git", 2},
		{"direct on another host", "flash-attn @ https://example.invalid/flash.whl#sha256=" + hash, 2},
		{"direct without hash", "flash-attn @ https://github.com/NVIDIA/pytorch-windows-ci/releases/download/v1/f.whl", 2},
		{"direct with dots", "flash-attn @ https://github.com/NVIDIA/pytorch-windows-ci/releases/download/../f.whl#sha256=" + hash, 2},
		{"local path", "./wheels/x.whl", 2},
		{"windows path", `C:\x\y.whl`, 2},
		{"inline comment", "numpy==2.3.1 # pinned", 2},
		{"unknown marker", `numpy==2.3.1 ; os_name == "nt"`, 2},
		{"control character", "numpy==2.3.1\x07", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := "numpy==2.3.1\n" + tt.line + "\n"
			err := CheckRequirements("requirements/constraints.txt", []byte(data))
			wantCode(t, err, FailureRequirementsRefused)
			msg := fmt.Sprintf("line %d", tt.lineNo)
			if (tt.lineNo > 0 && !strings.Contains(err.Error(), msg)) || !strings.Contains(err.Error(), "requirements/constraints.txt") {
				t.Fatalf("message %q does not name the file and %s", err.Error(), msg)
			}
		})
	}
}

func TestCheckRequirementsTooLarge(t *testing.T) {
	data := []byte(strings.Repeat("# x\n", maxRequirementBytes/4+1))
	wantCode(t, CheckRequirements("requirements/runtime.txt", data), FailureRequirementsRefused)
}

// environmentFixture returns the inputs of EnvironmentArgs with absolute
// paths that exist on the system.
func environmentFixture(t *testing.T) (root, uvExe string, m Manifest) {
	t.Helper()
	dir := t.TempDir()
	m, err := ReadManifest([]byte(testManifest))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "engines", "vllm", "0.2.2"), filepath.Join(dir, "tools", "uv", "uv.exe"), m
}

func TestEnvironmentArgsExact(t *testing.T) {
	root, uv, m := environmentFixture(t)
	py := filepath.Join(root, ".venv", "Scripts", "python.exe")
	venv := filepath.Join(root, ".venv")
	want := [][]string{
		{uv, "venv", "--no-project", "--no-config", "--python", "cpython-3.13-windows-aarch64-none", venv},
		{uv, "pip", "install", "--python", py, "--no-config", "--only-binary=:all:",
			"-c", filepath.FromSlash("requirements/constraints.txt"),
			"--default-index", "https://pypi.nvidia.com/nvtorch_oot/", "--index-strategy", "first-index",
			"--no-deps", "-r", filepath.FromSlash("requirements/runtime-vendor.txt")},
		{uv, "pip", "install", "--python", py, "--no-config", "--only-binary=:all:",
			"-c", filepath.FromSlash("requirements/constraints.txt"), "-c", filepath.FromSlash("requirements/runtime.txt"),
			"--default-index", "https://pypi.org/simple", "--index-strategy", "first-index",
			filepath.Join("wheels", testWheel)},
	}
	got, err := EnvironmentArgs(root, uv, testWheel, m)
	if err != nil {
		t.Fatalf("EnvironmentArgs: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d commands, want %d", len(got), len(want))
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("command %d:\n got %q\nwant %q", i, got[i], want[i])
		}
	}
}

func TestEnvironmentArgsRefusesHostileInput(t *testing.T) {
	root, uv, m := environmentFixture(t)
	badManifest := m
	badManifest.Runtime = "../runtime.txt"
	tests := []struct {
		name, root, uv, wheel string
		m                     Manifest
		code                  string
	}{
		{"relative root", "engines/vllm", uv, testWheel, m, apitypes.InstallFailureInternal},
		{"dotdot root", root + string(filepath.Separator) + "..", uv, testWheel, m, apitypes.InstallFailureInternal},
		{"dash uv", root, "-x", testWheel, m, apitypes.InstallFailureInternal},
		{"quote in uv", root, uv + `"`, testWheel, m, apitypes.InstallFailureInternal},
		{"wheel with separator", root, uv, "wheels/" + testWheel, m, apitypes.InstallFailureInternal},
		{"wheel with dotdot", root, uv, "..x.whl", m, apitypes.InstallFailureInternal},
		{"wheel not a wheel", root, uv, "x.zip", m, apitypes.InstallFailureInternal},
		{"other requirement path", root, uv, testWheel, badManifest, apitypes.InstallFailureManifestSchema},
		{"other Python", root, uv, testWheel, Manifest{Python: "3.12", Constraints: ConstraintsFile, RuntimeVendor: RuntimeVendorFile, Runtime: RuntimeFile}, apitypes.InstallFailureManifestSchema},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EnvironmentArgs(tt.root, tt.uv, tt.wheel, tt.m)
			wantCode(t, err, tt.code)
			if got != nil {
				t.Fatalf("EnvironmentArgs returned %q with an error", got)
			}
		})
	}
}

func TestEnvironmentArgsHaveNoIndexFromArchive(t *testing.T) {
	root, uv, m := environmentFixture(t)
	argvs, err := EnvironmentArgs(root, uv, testWheel, m)
	if err != nil {
		t.Fatal(err)
	}
	for _, argv := range argvs {
		for _, a := range argv {
			switch {
			case strings.Contains(a, "://"):
				if a != NvidiaIndex && a != PyPIIndex {
					t.Errorf("argument %q names an address other than the two indexes", a)
				}
			case strings.HasPrefix(a, "--") && strings.Contains(a, "index") && !strings.Contains(a, "index-strategy"):
				if a != "--default-index" {
					t.Errorf("argument %q names an index option other than --default-index", a)
				}
			case strings.Contains(a, "find-links"), strings.Contains(a, "trusted-host"):
				t.Errorf("argument %q is refused", a)
			}
		}
	}
}

func TestCheckArgsIsolated(t *testing.T) {
	args := CheckArgs()
	if len(args) == 0 || args[0] != "-I" {
		t.Fatalf("CheckArgs = %q, want -I first", args)
	}
	if !slices.Contains(args, "vllm._rtx_spark.runtime.check") {
		t.Fatalf("CheckArgs = %q, want the port's check module", args)
	}
}

func TestInstallEnvDropsHostileBase(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache", "uv")
	pythons := filepath.Join(dir, "tools", "python")
	base := []string{
		"PATH=C:\\Windows\\System32",
		"SYSTEMROOT=C:\\Windows",
		"TEMP=C:\\Temp",
		"GITHUB_TOKEN=test-token-not-real",
		"HF_TOKEN=test-token-not-real",
		"PYTHONPATH=C:\\hostile",
		"PYTHONHOME=C:\\hostile",
		"PIP_INDEX_URL=https://example.invalid/simple",
		"PIP_EXTRA_INDEX_URL=https://example.invalid/extra",
		"UV_INDEX_URL=https://example.invalid/uv",
		"UV_EXTRA_INDEX_URL=https://example.invalid/uvx",
		"UV_INDEX=https://example.invalid/i",
		"UV_CONFIG_FILE=C:\\hostile\\uv.toml",
		"VIRTUAL_ENV=C:\\hostile\\venv",
		"CONDA_PREFIX=C:\\hostile",
		"HTTPS_PROXY=http://proxy.test:8080",
		"CUDA_VISIBLE_DEVICES=0",
		`SSL_CERT_FILE=C:\Certs\ca.pem`,
	}
	env, err := InstallEnv(base, cache, pythons)
	if err != nil {
		t.Fatalf("InstallEnv: %v", err)
	}
	// The allow-list: a name is either a system variable or one that this
	// package sets. Nothing else survives.
	allowed := append(append(engine.SystemEnv(), engine.InstallInheritedNames()...), "UV_NO_CONFIG", "UV_PYTHON_PREFERENCE", "UV_CACHE_DIR", "UV_PYTHON_INSTALL_DIR", "UV_NO_PROGRESS", "NO_COLOR")
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if !slices.Contains(allowed, strings.ToUpper(name)) {
			t.Errorf("variable %s is not in the allow-list", name)
		}
		if strings.Contains(e, "hostile") || strings.Contains(e, "example.invalid") || strings.Contains(e, "test-token") {
			t.Errorf("hostile value survived: %s", e)
		}
	}
	for _, want := range []string{
		"PATH=C:\\Windows\\System32",
		"SYSTEMROOT=C:\\Windows",
		"TEMP=C:\\Temp",
		"UV_NO_CONFIG=1",
		"UV_PYTHON_PREFERENCE=only-managed",
		"UV_CACHE_DIR=" + cache,
		"UV_PYTHON_INSTALL_DIR=" + pythons,
		"UV_NO_PROGRESS=1",
		"NO_COLOR=1",
		"HTTPS_PROXY=http://proxy.test:8080",
		`SSL_CERT_FILE=C:\Certs\ca.pem`,
	} {
		if !slices.Contains(env, want) {
			t.Errorf("environment lacks %q; got %q", want, env)
		}
	}
}

func TestInstallEnvRefusesRelativeFolder(t *testing.T) {
	dir := t.TempDir()
	if _, err := InstallEnv(nil, "cache\\uv", filepath.Join(dir, "p")); err == nil {
		t.Fatal("InstallEnv accepted a relative cache folder")
	}
	// filepath.Join would clean the "..", so the path is joined by hand.
	sep := string(filepath.Separator)
	if _, err := InstallEnv(nil, filepath.Join(dir, "c"), dir+sep+".."+sep+"p"); err == nil {
		t.Fatal("InstallEnv accepted a folder with \"..\"")
	}
}

func TestCheckRequirementsVersionForms(t *testing.T) {
	for _, line := range []string{
		"pkg==3.5.0.post21",
		"pkg==2.0.0rc1",
		"pkg==1.0.dev3",
		"pkg==2.6.0+cu130",
		"pkg==1.0a2.post1.dev4+local.1",
		"pkg==1.0b1",
	} {
		if err := CheckRequirements("requirements/runtime.txt", []byte(line+"\n")); err != nil {
			t.Errorf("CheckRequirements refuses %q: %v", line, err)
		}
	}
	for _, line := range []string{
		"pkg==1.*",
		"pkg~=1.0",
		"pkg>=1.0",
		"pkg==1!2.0",
		"pkg== 1.0",
		"pkg==1.0 ; sys_platform == \"win32\"x",
	} {
		err := CheckRequirements("requirements/runtime.txt", []byte(line+"\n"))
		wantCode(t, err, FailureRequirementsRefused)
	}
}

func TestCheckRequirementsRefusesMoreForms(t *testing.T) {
	long := "# " + strings.Repeat("x", maxRequirementLine)
	tests := []struct {
		name string
		data string
	}{
		{"extras", "pkg[x]==1.0\n"},
		{"hash option", "pkg==1.0 --hash=sha256:" + strings.Repeat("a", 64) + "\n"},
		{"pre option", "--pre\n"},
		{"no-binary option", "--no-binary=:all:\n"},
		{"trusted host option", "--trusted-host example.invalid\n"},
		{"byte order mark", "\xef\xbb\xbfpkg==1.0\n"},
		{"NUL byte", "pkg==1.0\x00\n"},
		{"DEL byte", "pkg==1.0\x7f\n"},
		{"non-ASCII comment", "# caf\xc3\xa9\n"},
		{"very long line", long + "\n"},
		{"trailing backslash", "pkg==1.0 \\\n"},
		{"trailing backslash in comment", "# note \\\n"},
		{"duplicate with other pin", "pkg==1.0\npkg==2.0\n"},
		{"duplicate in two spellings", "Pkg==1.0\npkg==1.0\n"},
		{"duplicate with separators", "my_pkg==1.0\nmy.pkg==1.0\n"},
		{"direct and pin of flash-attn", "pkg==1.0\nflash-attn==1.0\nflash_attn @ https://github.com/NVIDIA/pytorch-windows-ci/releases/download/v1/f.whl#sha256=" + strings.Repeat("a", 64) + "\n"},
		{"direct for another package", "numpy @ https://github.com/NVIDIA/pytorch-windows-ci/releases/download/v1/n.whl#sha256=" + strings.Repeat("a", 64) + "\n"},
		{"direct hash too short", "flash-attn @ https://github.com/NVIDIA/pytorch-windows-ci/releases/download/v1/f.whl#sha256=" + strings.Repeat("a", 63) + "\n"},
		{"too many lines", strings.Repeat("# c\n", maxRequirementLines+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckRequirements("requirements/runtime.txt", []byte(tt.data))
			wantCode(t, err, FailureRequirementsRefused)
		})
	}
}

func TestCheckRequirementsAcceptsCRLFAndLimits(t *testing.T) {
	crlf := []byte("# c\r\ntorch==2.14.0+cu134\r\n\r\nnumpy==2.3.1\r\n")
	if err := CheckRequirements("requirements/runtime.txt", crlf); err != nil {
		t.Fatalf("CRLF file refused: %v", err)
	}
	exact := "# " + strings.Repeat("x", maxRequirementLine-2)
	if err := CheckRequirements("requirements/runtime.txt", []byte(exact+"\n")); err != nil {
		t.Fatalf("a line of exactly %d bytes refused: %v", maxRequirementLine, err)
	}
	var lines []string
	for i := 0; i < maxRequirementLines; i++ {
		lines = append(lines, "# c")
	}
	if err := CheckRequirements("requirements/runtime.txt", []byte(strings.Join(lines, "\n")+"\n")); err != nil {
		t.Fatalf("a file of %d lines refused: %v", maxRequirementLines, err)
	}
}

func TestCheckRequirementsRefusesFlashAttnNameVariant(t *testing.T) {
	line := "Flash.Attn @ https://github.com/NVIDIA/pytorch-windows-ci/releases/download/v1/f.whl#sha256=" + strings.Repeat("A", 64)
	if err := CheckRequirements("requirements/runtime.txt", []byte(line+"\n")); err != nil {
		t.Fatalf("the flash-attn address in another spelling of the name refused: %v", err)
	}
}

func TestCheckLayoutNames(t *testing.T) {
	m, err := ReadManifest([]byte(testManifest))
	if err != nil {
		t.Fatal(err)
	}
	with := func(extra ...string) []string { return append(slices.Clone(testFiles), extra...) }
	tests := []struct {
		name  string
		files []string
		ok    bool
	}{
		{"backslashes read alike", []string{
			`manifest.json`, `requirements\constraints.txt`, `requirements\runtime-vendor.txt`,
			`requirements\runtime.txt`, `wheels\` + testWheel}, true},
		{"folder entry skipped", with("wheels/"), true},
		{"folder entry with backslash skipped", with(`configs\`), true},
		{"absolute name", with("/etc/passwd"), false},
		{"colon", with("C:x"), false},
		{"empty part", with("a//b"), false},
		{"dot part", with("a/./b"), false},
		{"dotdot part", with("a/../b"), false},
		{"control character", with("a\x01b"), false},
		{"case-equal names", with("Install.cmd", "install.CMD"), false},
		{"case-equal wheels", with("wheels/" + strings.ToUpper(testWheel)), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := CheckLayout(tt.files, m, "0.2.2")
			if tt.ok {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			wantCode(t, err, apitypes.InstallFailureLayoutWrong)
		})
	}
}

func TestCheckLayoutFolderIsNotAWheel(t *testing.T) {
	m, err := ReadManifest([]byte(testManifest))
	if err != nil {
		t.Fatal(err)
	}
	// A folder named like a wheel is not counted: the one real wheel is found.
	files := append(slices.Clone(testFiles), "wheels/"+testWheel+"/")
	wheel, err := CheckLayout(files, m, "0.2.2")
	if err != nil || wheel != testWheel {
		t.Fatalf("CheckLayout = %q, %v; want %q", wheel, err, testWheel)
	}
}

func TestPickAssetsSizeBounds(t *testing.T) {
	digest := testDigestArchive
	for _, size := range []string{"0", "-1", "4294967297"} {
		a := fmt.Sprintf(`{"name":%q,"url":"https://example.invalid/a","size":%s,"sha256":%q}`, testArchiveName(), size, digest)
		w := assetJSON(testWheel, testDigestWheel)
		_, err := PickAssets(releaseWith(t, "v0.2.2", a, w))
		wantCode(t, err, apitypes.InstallFailureLayoutWrong)
	}
	a := fmt.Sprintf(`{"name":%q,"url":"https://example.invalid/a","size":%d,"sha256":%q}`, testArchiveName(), int64(maxAssetBytes), digest)
	if _, err := PickAssets(releaseWith(t, "v0.2.2", a, assetJSON(testWheel, testDigestWheel))); err != nil {
		t.Fatalf("a size of exactly 4 GiB refused: %v", err)
	}
}

func TestVersionFromTagLength(t *testing.T) {
	long := "v0.2.2" + strings.Repeat("0", maxVersionTag-5)
	if len(long) != maxVersionTag+1 {
		t.Fatalf("fixture length %d", len(long))
	}
	_, err := VersionFromTag(long)
	wantCode(t, err, apitypes.InstallFailureReleaseNotFound)
}

func TestInstallEnvKeepsCallerProxyAndCertificates(t *testing.T) {
	dir := t.TempDir()
	base := []string{
		"HTTPS_PROXY=http://proxy.test:8080",
		"HTTP_PROXY=http://proxy.test:8080",
		"NO_PROXY=localhost",
		"ALL_PROXY=socks5://proxy.test:1080",
		`SSL_CERT_FILE=C:\Certs\ca.pem`,
		`SSL_CERT_DIR=C:\Certs`,
		"UV_INDEX_URL=https://example.invalid/uv",
		"PIP_INDEX_URL=https://example.invalid/pip",
		"GITHUB_TOKEN=test-token-not-real",
		"PYTHONPATH=C:\\hostile",
	}
	env, err := InstallEnv(base, filepath.Join(dir, "c"), filepath.Join(dir, "p"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"HTTPS_PROXY=http://proxy.test:8080",
		"HTTP_PROXY=http://proxy.test:8080",
		"NO_PROXY=localhost",
		"ALL_PROXY=socks5://proxy.test:1080",
		`SSL_CERT_FILE=C:\Certs\ca.pem`,
		`SSL_CERT_DIR=C:\Certs`,
		"UV_NO_PROGRESS=1",
		"NO_COLOR=1",
	} {
		if !slices.Contains(env, want) {
			t.Errorf("environment lacks %q", want)
		}
	}
	for _, e := range env {
		if strings.Contains(e, "example.invalid") || strings.Contains(e, "test-token") || strings.Contains(e, "hostile") {
			t.Errorf("a value of the base survived: %s", e)
		}
	}
	if !slices.Equal(engine.InstallInheritedNames(), []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"}) {
		t.Errorf("InstallInheritedNames = %q", engine.InstallInheritedNames())
	}
}

// TestCheckRequirementsRefusesLoneLineSeparators checks that each character
// that a tool could read as a line end, other than CR LF, is refused: a lone
// carriage return in a comment and in a pin, and the separators outside ASCII.
func TestCheckRequirementsRefusesLoneLineSeparators(t *testing.T) {
	cases := map[string]string{
		"lone CR in a comment":       "# a\rb\ntorch==2.14.0+cu134\n",
		"lone CR in a pin":           "torch==2.14.0+cu134\rnumpy==2.3.1\n",
		"CR at the end":              "torch==2.14.0+cu134\r",
		"form feed":                  "torch==2.14.0+cu134\f\n",
		"vertical tab":               "torch==2.14.0+cu134\v\n",
		"NEL U+0085":                 "torch==2.14.0+cu134\u0085\n",
		"line separator U+2028":      "torch==2.14.0+cu134\u2028numpy==2.3.1\n",
		"paragraph separator U+2029": "torch==2.14.0+cu134\u2029numpy==2.3.1\n",
	}
	for name, text := range cases {
		err := CheckRequirements("requirements/runtime.txt", []byte(text))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if code := err.(interface{ InstallCode() string }).InstallCode(); code != FailureRequirementsRefused {
			t.Errorf("%s: code %s", name, code)
		}
	}
	if err := CheckRequirements("requirements/runtime.txt", []byte("# a\r\ntorch==2.14.0+cu134\r\n")); err != nil {
		t.Errorf("CR LF refused: %v", err)
	}
}

// TestCheckLayoutRefusesVenvEntries checks that the archive holds nothing at or
// under .venv, the folder that Spork makes itself, not even an empty folder.
func TestCheckLayoutRefusesVenvEntries(t *testing.T) {
	good := []string{
		"manifest.json", ConstraintsFile, RuntimeVendorFile, RuntimeFile,
		"wheels/vllm-0.32.0+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl",
	}
	m := Manifest{Python: "3.13", VLLMVersion: "0.32.0", Constraints: ConstraintsFile,
		RuntimeVendor: RuntimeVendorFile, Runtime: RuntimeFile}
	if _, err := CheckLayout(good, m, "0.2.2"); err != nil {
		t.Fatalf("the layout of the release refused: %v", err)
	}
	for _, extra := range []string{".venv", ".venv/", ".venv/Scripts/python.exe", ".VENV/pyvenv.cfg"} {
		_, err := CheckLayout(append(slices.Clone(good), extra), m, "0.2.2")
		if err == nil {
			t.Errorf("entry %q accepted", extra)
			continue
		}
		if code := err.(interface{ InstallCode() string }).InstallCode(); code != apitypes.InstallFailureLayoutWrong {
			t.Errorf("entry %q: code %s", extra, code)
		}
	}
}

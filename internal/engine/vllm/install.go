package vllm

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fetch"
)

// The facts of the Windows on Arm64 port of vLLM. They come from the public
// repository of the port and its release API. Nothing here has been checked
// on the reference machine.
const (
	// ArchivePrefix starts the file name of the archive of a release.
	ArchivePrefix = "vllm-for-rtx-spark-"
	// NvidiaIndex is the only index for the vendor packages. The archive
	// cannot name another index.
	NvidiaIndex = "https://pypi.nvidia.com/nvtorch_oot/"
	// PyPIIndex is the only index for the other packages.
	PyPIIndex = "https://pypi.org/simple"
	// PythonRequest is the managed Python that uv installs. It is the one
	// Python that the port supports.
	PythonRequest = "cpython-3.13-windows-aarch64-none"

	// ManifestName is the file at the top of the archive that names the
	// wheel and the requirement files.
	ManifestName = "manifest.json"
	// ConstraintsFile, RuntimeVendorFile and RuntimeFile are the only
	// requirement files that the archive may name. They are relative to the
	// folder of the archive.
	ConstraintsFile   = "requirements/constraints.txt"
	RuntimeVendorFile = "requirements/runtime-vendor.txt"
	RuntimeFile       = "requirements/runtime.txt"

	// FailureRequirementsRefused is the code of an install whose requirement
	// file holds a line outside the grammar of this package. It is not yet
	// in apitypes.
	FailureRequirementsRefused = "requirements_refused"
)

const (
	// windowsArm64 is the only platform that the port ships for.
	windowsArm64 = "windows-arm64"
	// pythonVersion is the Python version of the manifest and of the wheel.
	pythonVersion = "3.13"
	// maxManifestBytes and maxRequirementBytes bound the files that the
	// install reads. A larger file is refused.
	maxManifestBytes    = 64 << 10
	maxRequirementBytes = 256 << 10
)

var (
	// portVersionText is a version of the port, such as "0.2.2".
	portVersionText = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	// tagText is a release tag of the form v<x.y.z>. The capture group is
	// the version.
	tagText = regexp.MustCompile(`^v([0-9]+\.[0-9]+\.[0-9]+)$`)
	// pepVersionText is the version of the vLLM package, such as "0.32.0".
	pepVersionText = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*$`)
	// wheelFileText is the plain name of a wheel file.
	wheelFileText = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*\.whl$`)
	// pinText is a requirement pinned by "==", with an optional environment
	// marker from the fixed list.
	pinText = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)==([0-9]+(?:\.[0-9]+)*(?:\+[A-Za-z0-9.]+)?)(?:\s*;\s*(` +
		`sys_platform == "win32"|platform_machine == "ARM64"|python_version == "3.13"` + `))?$`)
	// directText is the NVIDIA flash-attn wheel, named by address and by its
	// SHA-256. The capture groups are the name, the address and the hash.
	directText = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*) @ (https://github\.com/NVIDIA/pytorch-windows-ci/releases/download/[A-Za-z0-9._/+-]+\.whl)#sha256=([0-9a-f]{64})$`)
)

// InstallError is the failure of a step of the install of the port. Code is
// a stable code of package apitypes, or FailureRequirementsRefused.
type InstallError struct {
	Code    string
	Message string
	// Err is the cause, if any.
	Err error
}

// Error returns the message for people.
func (e *InstallError) Error() string { return e.Message }

// Unwrap returns the cause.
func (e *InstallError) Unwrap() error { return e.Err }

// InstallCode returns the code. The install job reads it.
func (e *InstallError) InstallCode() string { return e.Code }

func installErr(code string, cause error, format string, args ...any) error {
	return &InstallError{Code: code, Message: fmt.Sprintf(format, args...), Err: cause}
}

// ArchiveName returns the file name of the archive of a version for a
// platform, such as "vllm-for-rtx-spark-0.2.2-win_arm64.zip". It returns ""
// when the version is not a version of the port or the platform is not the
// one that the port ships for.
func ArchiveName(version, platform string) string {
	if !portVersionText.MatchString(version) || platform != windowsArm64 {
		return ""
	}
	return ArchivePrefix + version + "-win_arm64.zip"
}

// WheelPattern returns the pattern of the wheel of a version, such as
// "vllm-0.32.0+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl". The pattern is
// anchored. A version that is not a version of the port gives a pattern
// that matches no name.
func WheelPattern(version string) *regexp.Regexp {
	if !portVersionText.MatchString(version) {
		return regexp.MustCompile(`a^`)
	}
	return regexp.MustCompile(`^vllm-[0-9]+(?:\.[0-9]+)*\+rtx_spark\.` +
		regexp.QuoteMeta(version) + `-cp313-cp313-win_arm64\.whl$`)
}

// VersionFromTag returns the version of a release tag of the form v<x.y.z>.
// Any other tag is refused with the code release_not_found.
func VersionFromTag(tag string) (string, error) {
	m := tagText.FindStringSubmatch(tag)
	if m == nil {
		return "", installErr(apitypes.InstallFailureReleaseNotFound, nil,
			"The release tag is not a version of the port: the tag must have the form v<x.y.z>.")
	}
	return m[1], nil
}

// PickedAsset is one asset of a release that the install uses. SHA256 is the
// digest from the release API, in lower-case hex.
type PickedAsset struct {
	Name, URL string
	Size      int64
	SHA256    string
}

// Picked holds the two assets that the install downloads.
type Picked struct {
	Version string
	Archive PickedAsset
	Wheel   PickedAsset
}

// PickAssets finds the archive and the wheel of a release. Each one is
// matched by an anchored pattern, and exactly one asset must match. An
// asset without a SHA-256 digest from the release API is refused with the
// code checksum_missing. The install script of the port is never picked.
//
// A release with no archive gives no_asset_for_platform. Any other count of
// a file gives layout_wrong.
func PickAssets(release fetch.Release) (Picked, error) {
	version, err := VersionFromTag(release.Tag)
	if err != nil {
		return Picked{}, err
	}
	archive, err := pickOne(release.Assets, archivePattern(version), "archive",
		apitypes.InstallFailureNoAsset)
	if err != nil {
		return Picked{}, err
	}
	wheel, err := pickOne(release.Assets, WheelPattern(version), "wheel",
		apitypes.InstallFailureLayoutWrong)
	if err != nil {
		return Picked{}, err
	}
	return Picked{Version: version, Archive: archive, Wheel: wheel}, nil
}

// archivePattern returns the pattern of the archive of a version. It is the
// name that ArchiveName gives, anchored.
func archivePattern(version string) *regexp.Regexp {
	name := ArchiveName(version, windowsArm64)
	if name == "" {
		return regexp.MustCompile(`a^`)
	}
	return regexp.MustCompile(`^` + regexp.QuoteMeta(name) + `$`)
}

// pickOne returns the one asset whose name matches the pattern. zeroCode is
// the code for no match. Two or more matches give layout_wrong.
func pickOne(assets []fetch.Asset, pattern *regexp.Regexp, what, zeroCode string) (PickedAsset, error) {
	var found []fetch.Asset
	for _, a := range assets {
		if pattern.MatchString(a.Name) {
			found = append(found, a)
		}
	}
	switch len(found) {
	case 0:
		return PickedAsset{}, installErr(zeroCode, nil, "The release has no %s asset of the port.", what)
	case 1:
	default:
		return PickedAsset{}, installErr(apitypes.InstallFailureLayoutWrong, nil,
			"The release has %d %s assets of the port; it must have one.", len(found), what)
	}
	a := found[0]
	if !a.SHA256.Has() {
		return PickedAsset{}, installErr(apitypes.InstallFailureChecksumMissing, nil,
			"The %s asset %s has no SHA-256 digest in the release.", what, a.Name)
	}
	return PickedAsset{Name: a.Name, URL: a.URL, Size: a.Size, SHA256: a.SHA256.Hex()}, nil
}

// Manifest is the part of manifest.json that the install reads. Each
// requirement field holds one of the fixed paths of this package.
type Manifest struct {
	Python        string
	VLLMVersion   string
	Constraints   string
	RuntimeVendor string
	Runtime       string
}

// manifestFile is the JSON form of manifest.json. Unknown fields are kept
// out of the result.
//
// The key names are assumed, not read from a release. The hardware check
// must confirm them before the install uses this file.
type manifestFile struct {
	Platform struct {
		Python string `json:"python"`
	} `json:"platform"`
	VLLM struct {
		Version string `json:"version"`
	} `json:"vllm"`
	Requirements struct {
		Constraints   string `json:"constraints"`
		RuntimeVendor string `json:"runtime_vendor"`
		Runtime       string `json:"runtime"`
	} `json:"requirements"`
}

// ReadManifest reads manifest.json from its bytes. The data holds at most
// 64 KiB. The Python must be 3.13, the vLLM version must be a version of the
// package, and each requirement path must be one of the three fixed paths.
// Any other value stops with manifest_schema.
func ReadManifest(data []byte) (Manifest, error) {
	if len(data) > maxManifestBytes {
		return Manifest{}, installErr(apitypes.InstallFailureManifestSchema, nil,
			"manifest.json is larger than %d bytes.", maxManifestBytes)
	}
	var f manifestFile
	if err := json.Unmarshal(data, &f); err != nil {
		return Manifest{}, installErr(apitypes.InstallFailureManifestSchema, err, "read manifest.json: the JSON is not valid.")
	}
	m := Manifest{
		Python:        f.Platform.Python,
		VLLMVersion:   f.VLLM.Version,
		Constraints:   f.Requirements.Constraints,
		RuntimeVendor: f.Requirements.RuntimeVendor,
		Runtime:       f.Requirements.Runtime,
	}
	if m.Python != pythonVersion {
		return Manifest{}, installErr(apitypes.InstallFailureManifestSchema, nil,
			"manifest.json names Python %q; the port needs Python %s.", m.Python, pythonVersion)
	}
	if !pepVersionText.MatchString(m.VLLMVersion) {
		return Manifest{}, installErr(apitypes.InstallFailureManifestSchema, nil,
			"manifest.json names the vLLM version %q, which is not a version.", m.VLLMVersion)
	}
	if m.Constraints != ConstraintsFile || m.RuntimeVendor != RuntimeVendorFile || m.Runtime != RuntimeFile {
		return Manifest{}, installErr(apitypes.InstallFailureManifestSchema, nil,
			"manifest.json names a requirement file that is not one of the three that the port has.")
	}
	return m, nil
}

// CheckLayout checks the file list of the unpacked archive and returns the
// name of its wheel. files holds the paths relative to the folder of the
// archive, with "/" as the separator. The archive has no top folder:
// manifest.json, the three requirement files and exactly one file in
// wheels/ must be at their places.
//
// The wheel must match WheelPattern(version), and its vLLM version must be
// the one that the manifest names. Any other layout gives layout_wrong.
func CheckLayout(files []string, m Manifest, version string) (string, error) {
	have := make(map[string]bool, len(files))
	var wheels []string
	for _, f := range files {
		have[f] = true
		if name, ok := strings.CutPrefix(f, "wheels/"); ok {
			wheels = append(wheels, name)
		}
	}
	if !have[ManifestName] {
		return "", installErr(apitypes.InstallFailureLayoutWrong, nil, "The archive has no %s at its top.", ManifestName)
	}
	for _, rel := range []string{ConstraintsFile, RuntimeVendorFile, RuntimeFile} {
		if !have[rel] {
			return "", installErr(apitypes.InstallFailureLayoutWrong, nil, "The archive has no requirement file %s.", rel)
		}
	}
	if len(wheels) != 1 {
		return "", installErr(apitypes.InstallFailureLayoutWrong, nil,
			"The archive holds %d wheels in wheels/; it must hold one.", len(wheels))
	}
	wheel := wheels[0]
	if !WheelPattern(version).MatchString(wheel) {
		return "", installErr(apitypes.InstallFailureLayoutWrong, nil,
			"The wheel %s is not the wheel of version %s.", wheel, version)
	}
	if !strings.HasPrefix(wheel, "vllm-"+m.VLLMVersion+"+rtx_spark.") {
		return "", installErr(apitypes.InstallFailureLayoutWrong, nil,
			"The wheel %s is not the vLLM version that the manifest names.", wheel)
	}
	return wheel, nil
}

// CheckRequirements checks one requirement file. A line is accepted when it
// is blank, a comment, a requirement pinned by "==" (with an optional marker
// from a fixed list), or the NVIDIA flash-attn wheel named by address and
// by its SHA-256. Every other line is refused with requirements_refused,
// and the message names the file and the line number. A file over 256 KiB is
// refused.
func CheckRequirements(name string, data []byte) error {
	if len(data) > maxRequirementBytes {
		return installErr(FailureRequirementsRefused, nil,
			"The requirement file %s is larger than %d bytes.", name, maxRequirementBytes)
	}
	for i, raw := range strings.Split(string(data), "\n") {
		n := i + 1
		line := strings.TrimSpace(raw)
		if strings.IndexFunc(line, unicode.IsControl) >= 0 {
			return refuseLine(name, n, "holds a control character")
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if pinText.MatchString(line) {
			continue
		}
		if m := directText.FindStringSubmatch(line); m != nil {
			if strings.Contains(m[2], "..") {
				return refuseLine(name, n, "names an address with \"..\"")
			}
			continue
		}
		return refuseLine(name, n, "is not a pinned requirement, a comment or the NVIDIA flash-attn wheel")
	}
	return nil
}

func refuseLine(name string, n int, why string) error {
	return installErr(FailureRequirementsRefused, nil,
		"The requirement file %s, line %d, %s. Spork does not accept it.", name, n, why)
}

// CheckArgs returns the arguments of the port's check. The program is the
// Python of the environment. The first argument is -I, so the user's Python
// variables and site folder do not reach the check.
func CheckArgs() []string {
	return []string{"-I", "-m", "vllm._rtx_spark.runtime.check", "doctor", "--json"}
}

// EnvironmentArgs returns the three uv commands that build the environment
// of the port. Each list starts with uvExe, and holds one argument per
// element. root is the version folder, which is the working folder of each
// command. wheel is the file name of the wheel in wheels/.
//
// The venv and the Python are absolute, as the command sets them. The
// requirement files and the wheel are relative to root. Both indexes are
// the ones that this package states; m names no index.
//
// EnvironmentArgs returns nil when an input is refused: a path that is not
// absolute or holds "..", a wheel name that is not a plain file name, or a
// manifest with other requirement paths. A caller must treat nil as a
// refusal.
func EnvironmentArgs(root, uvExe, wheel string, m Manifest) [][]string {
	if checkArgPath(root) != nil || checkArgPath(uvExe) != nil ||
		!wheelFileText.MatchString(wheel) || strings.Contains(wheel, "..") {
		return nil
	}
	if m.Python != pythonVersion || m.Constraints != ConstraintsFile ||
		m.RuntimeVendor != RuntimeVendorFile || m.Runtime != RuntimeFile {
		return nil
	}
	venv := filepath.Join(root, ".venv")
	py := filepath.Join(venv, "Scripts", "python.exe")
	constraints := filepath.FromSlash(m.Constraints)
	vendor := filepath.FromSlash(m.RuntimeVendor)
	runtime := filepath.FromSlash(m.Runtime)
	return [][]string{
		{uvExe, "venv", "--no-project", "--no-config", "--python", PythonRequest, venv},
		{uvExe, "pip", "install", "--python", py, "--no-config", "--only-binary=:all:",
			"-c", constraints, "--default-index", NvidiaIndex, "--index-strategy", "first-index",
			"--no-deps", "-r", vendor},
		{uvExe, "pip", "install", "--python", py, "--no-config", "--only-binary=:all:",
			"-c", constraints, "-c", runtime, "--default-index", PyPIIndex, "--index-strategy", "first-index",
			filepath.Join("wheels", wheel)},
	}
}

// InstallEnv returns the environment of the uv commands as NAME=value
// entries, in the form of os.Environ. It is closed: it keeps the system
// variables of base and the variables that this package sets, and nothing
// else. No token, no PYTHON* variable, no proxy and no index comes from base.
// cacheDir and pythonDir are absolute paths; the uv cache and the managed
// Python go there.
func InstallEnv(base []string, cacheDir, pythonDir string) ([]string, error) {
	if err := checkArgPath(cacheDir); err != nil {
		return nil, installErr(apitypes.InstallFailureInternal, err, "The uv cache folder is not usable.")
	}
	if err := checkArgPath(pythonDir); err != nil {
		return nil, installErr(apitypes.InstallFailureInternal, err, "The managed Python folder is not usable.")
	}
	env, err := engine.BuildEnv(base, engine.EnvSpec{
		Refuse: []string{"UV_*", "PIP_*", "PYTHON*", "VIRTUAL_ENV", "CONDA_*"},
		Set: map[string]string{
			"UV_NO_CONFIG":          "1",
			"UV_PYTHON_PREFERENCE":  "only-managed",
			"UV_CACHE_DIR":          cacheDir,
			"UV_PYTHON_INSTALL_DIR": pythonDir,
		},
	})
	if err != nil {
		return nil, installErr(apitypes.InstallFailureInternal, err, "The environment of the install is not usable.")
	}
	return env, nil
}

// checkArgPath refuses a path that is not absolute, starts with "-", holds
// a quote or a control character, or has a ".." element. A path may hold a
// space, because the arguments are a list.
func checkArgPath(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("the path is empty")
	case !filepath.IsAbs(p):
		return fmt.Errorf("the path is not absolute")
	case strings.HasPrefix(p, "-"):
		return fmt.Errorf("the path starts with a dash")
	case strings.ContainsAny(p, "\"'`"):
		return fmt.Errorf("the path holds a quote")
	case strings.IndexFunc(p, unicode.IsControl) >= 0:
		return fmt.Errorf("the path holds a control character")
	}
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return fmt.Errorf("the path has a \"..\" element")
		}
	}
	return nil
}

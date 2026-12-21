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
	// file holds a line outside the grammar of this package.
	FailureRequirementsRefused = apitypes.InstallFailureRequirementsRefused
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
	// marker from the fixed list. The version follows PEP 440 without an
	// epoch and without a wildcard: a release, an optional pre-release, an
	// optional post-release, an optional development release and an optional
	// local part.
	pinText = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)==(` + pep440Version + `)(?:\s*;\s*(` +
		`sys_platform == "win32"|platform_machine == "ARM64"|python_version == "3.13"` + `))?$`)
	// directText is the NVIDIA flash-attn wheel, named by address and by its
	// SHA-256. The capture groups are the name, the address and the hash.
	directText = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*) @ (https://github\.com/NVIDIA/pytorch-windows-ci/releases/download/[A-Za-z0-9._/+-]+\.whl)#sha256=([0-9A-Fa-f]{64})$`)
	// separatorRun is a run of the separators that PEP 503 treats alike.
	separatorRun = regexp.MustCompile(`[-_.]+`)
)

// pep440Version is the version form that a pinned requirement may use.
const pep440Version = `[0-9]+(?:\.[0-9]+)*(?:(?:a|b|rc)[0-9]+)?(?:\.post[0-9]+)?(?:\.dev[0-9]+)?(?:\+[A-Za-z0-9.]+)?`

// directPackage is the one package that may be named by a direct address:
// the NVIDIA flash-attn wheel that the port lists. Its name is normalised.
const directPackage = "flash-attn"

const (
	// maxRequirementLines and maxRequirementLine bound a requirement file.
	maxRequirementLines = 2000
	maxRequirementLine  = 2048
	// maxVersionTag bounds a release tag before it is read.
	maxVersionTag = 64
	// maxAssetBytes bounds the size that a release states for an asset.
	maxAssetBytes = 4 << 30
)

// InstallError is the failure of a step of the install of the port. Code is
// a stable code of package apitypes.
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
	if len(tag) > maxVersionTag {
		return "", installErr(apitypes.InstallFailureReleaseNotFound, nil,
			"The release tag is longer than %d bytes.", maxVersionTag)
	}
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
	if a.Size <= 0 || a.Size > maxAssetBytes {
		return PickedAsset{}, installErr(apitypes.InstallFailureLayoutWrong, nil,
			"The %s asset %s states a size of %d bytes; the size must be above 0 and at most %d.",
			what, a.Name, a.Size, int64(maxAssetBytes))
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
// archive. Either slash separates the parts of a name. A name that ends with
// a separator is a folder: it is skipped and never counted as a file.
//
// Each other name must be relative, with no empty part, no "." or ".." part,
// no colon and no control character. Two names that are equal without regard
// to letter case are refused. The archive has no top folder: manifest.json,
// the three requirement files and exactly one file in wheels/ must be at
// their places.
//
// The wheel must match WheelPattern(version), and its vLLM version must be
// the one that the manifest names. Any other layout gives layout_wrong.
func CheckLayout(files []string, m Manifest, version string) (string, error) {
	have := make(map[string]bool, len(files))
	seenFold := make(map[string]bool, len(files))
	var wheels []string
	for _, raw := range files {
		f := strings.ReplaceAll(raw, `\`, "/")
		if first, _, _ := strings.Cut(strings.ToLower(strings.TrimSuffix(f, "/")), "/"); first == ".venv" {
			return "", installErr(apitypes.InstallFailureLayoutWrong, nil,
				"The archive holds %s under .venv. Spork makes that folder itself, so the archive may not hold it.", f)
		}
		if strings.HasSuffix(f, "/") {
			continue
		}
		if err := checkListedName(f); err != nil {
			return "", err
		}
		fold := strings.ToLower(f)
		if seenFold[fold] {
			return "", installErr(apitypes.InstallFailureLayoutWrong, nil,
				"The archive holds two names that differ only in case: %s.", f)
		}
		seenFold[fold] = true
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

// checkListedName refuses a name of the file list that is not a plain
// relative path. The name uses "/" as its separator.
func checkListedName(f string) error {
	refuse := func(why string) error {
		return installErr(apitypes.InstallFailureLayoutWrong, nil, "The archive holds a name that %s: %q.", why, f)
	}
	if strings.HasPrefix(f, "/") {
		return refuse("is not relative")
	}
	if strings.ContainsRune(f, ':') {
		return refuse("holds a colon")
	}
	if strings.IndexFunc(f, unicode.IsControl) >= 0 {
		return refuse("holds a control character")
	}
	for _, part := range strings.Split(f, "/") {
		switch part {
		case "":
			return refuse("has an empty part")
		case ".", "..":
			return refuse("has a \".\" or \"..\" part")
		}
	}
	return nil
}

// CheckRequirements checks one requirement file. The file holds only bytes
// from 0x20 to 0x7E, with tab and LF, and CR only as the pair CR LF. It has at most 2,000 lines and
// 256 KiB, and no line has more than 2,048 bytes or ends with a backslash.
//
// A line is accepted when it is blank, a comment, a requirement pinned by
// "==" (with an optional marker from a fixed list), or the NVIDIA flash-attn
// wheel named by address and by its SHA-256. The address form is accepted
// only for flash-attn. Two lines that name the same package after
// normalisation are refused, unless the two lines are identical.
//
// Every refusal is requirements_refused, and the message names the file and
// the line number where there is one.
func CheckRequirements(name string, data []byte) error {
	if len(data) > maxRequirementBytes {
		return installErr(FailureRequirementsRefused, nil,
			"The requirement file %s is larger than %d bytes.", name, maxRequirementBytes)
	}
	for i, b := range data {
		switch {
		case b > 0x7e:
			return installErr(FailureRequirementsRefused, nil,
				"The requirement file %s holds a byte above 0x7E. Spork accepts only plain ASCII.", name)
		case b == '\r':
			// A carriage return ends a line only as the pair CR LF. A lone one
			// is a line end to some tools and text to others.
			if i+1 >= len(data) || data[i+1] != '\n' {
				return installErr(FailureRequirementsRefused, nil,
					"The requirement file %s holds a carriage return that is not followed by a line feed. Spork accepts only CR LF line ends.", name)
			}
		case b == '\t' || b == '\n':
		case b < 0x20 || b == 0x7f:
			return installErr(FailureRequirementsRefused, nil,
				"The requirement file %s holds a control character.", name)
		}
	}
	lines := strings.Split(string(data), "\n")
	if last := len(lines) - 1; last >= 0 && lines[last] == "" {
		lines = lines[:last]
	}
	if len(lines) > maxRequirementLines {
		return installErr(FailureRequirementsRefused, nil,
			"The requirement file %s has more than %d lines.", name, maxRequirementLines)
	}
	seen := make(map[string]string, len(lines))
	for i, raw := range lines {
		n := i + 1
		if len(raw) > maxRequirementLine {
			return refuseLine(name, n, "is longer than 2,048 bytes")
		}
		line := strings.TrimSpace(raw)
		if strings.HasSuffix(line, `\`) {
			return refuseLine(name, n, "ends with a backslash")
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var pkg string
		if m := pinText.FindStringSubmatch(line); m != nil {
			pkg = m[1]
		} else if m := directText.FindStringSubmatch(line); m != nil {
			if normalizeName(m[1]) != directPackage {
				return refuseLine(name, n, "names a direct address for a package that the port does not list for it")
			}
			if strings.Contains(m[2], "..") {
				return refuseLine(name, n, "names an address with \"..\"")
			}
			pkg = m[1]
		} else {
			return refuseLine(name, n, "is not a pinned requirement, a comment or the NVIDIA flash-attn wheel")
		}
		key := normalizeName(pkg)
		if prev, dup := seen[key]; dup {
			if prev == line {
				continue
			}
			return refuseLine(name, n, "names "+pkg+" a second time with another line")
		}
		seen[key] = line
	}
	return nil
}

// normalizeName returns a package name in the form that PEP 503 compares:
// lower case, with each run of "-", "_" and "." as one "-".
func normalizeName(s string) string {
	return separatorRun.ReplaceAllString(strings.ToLower(s), "-")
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
// A refused input is an error: a path that is not absolute or holds "..", or
// a wheel name that is not a plain file name, gives internal_error. A
// manifest with other requirement paths gives manifest_schema.
func EnvironmentArgs(root, uvExe, wheel string, m Manifest) ([][]string, error) {
	if err := checkArgPath(root); err != nil {
		return nil, installErr(apitypes.InstallFailureInternal, err, "The version folder is not usable.")
	}
	if err := checkArgPath(uvExe); err != nil {
		return nil, installErr(apitypes.InstallFailureInternal, err, "The uv program is not usable.")
	}
	if !wheelFileText.MatchString(wheel) || strings.Contains(wheel, "..") {
		return nil, installErr(apitypes.InstallFailureInternal, nil, "The wheel name %q is not a plain file name.", wheel)
	}
	if m.Python != pythonVersion || m.Constraints != ConstraintsFile ||
		m.RuntimeVendor != RuntimeVendorFile || m.Runtime != RuntimeFile {
		return nil, installErr(apitypes.InstallFailureManifestSchema, nil,
			"The manifest does not name the Python and the requirement files of the port.")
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
	}, nil
}

// InstallEnv returns the environment of the uv commands as NAME=value
// entries, in the form of os.Environ. It is closed: it keeps the system
// variables of base, the names of engine.InstallInheritedNames, and the variables
// that this package sets. Nothing else comes from base: no token, no
// PYTHON* variable, no index, and no UV_* variable. cacheDir and pythonDir
// are absolute paths; the uv cache and the managed Python go there.
func InstallEnv(base []string, cacheDir, pythonDir string) ([]string, error) {
	if err := checkArgPath(cacheDir); err != nil {
		return nil, installErr(apitypes.InstallFailureInternal, err, "The uv cache folder is not usable.")
	}
	if err := checkArgPath(pythonDir); err != nil {
		return nil, installErr(apitypes.InstallFailureInternal, err, "The managed Python folder is not usable.")
	}
	env, err := engine.BuildEnv(base, engine.EnvSpec{
		Inherit: engine.InstallInheritedNames(),
		Refuse:  []string{"UV_*", "PIP_*", "PYTHON*", "VIRTUAL_ENV", "CONDA_*"},
		Set: map[string]string{
			"UV_NO_CONFIG":          "1",
			"UV_NO_PROGRESS":        "1",
			"UV_PYTHON_PREFERENCE":  "only-managed",
			"UV_CACHE_DIR":          cacheDir,
			"UV_PYTHON_INSTALL_DIR": pythonDir,
			"NO_COLOR":              "1",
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

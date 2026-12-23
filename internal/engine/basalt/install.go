package basalt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fetch"
)

// The facts of the release channel of Basalt. They are product data: where
// the releases are, and the public key that signs every manifest.
const (
	// ReleaseOwner and ReleaseRepo name the repository whose releases are
	// the releases of Basalt.
	ReleaseOwner = "jesdga95"
	ReleaseRepo  = "basalt"
	// ReleaseDownloadBase is the address under which each release keeps
	// its files: <base>/v<version>/<name>.
	ReleaseDownloadBase = "https://github.com/jesdga95/basalt/releases/download"
	// ReleasePublicKey is the minisign public key that signs release.json,
	// as Basalt's document of the release manifest prints it.
	ReleasePublicKey = "RWRhA2IaIZdjqpYwsI09d0kn79OedZqql6BE0BIpxuM49IRvLdET+a65"
	// ManifestName and SignatureName are the files of a release that
	// describe and sign its archives.
	ManifestName  = "release.json"
	SignatureName = "release.json.minisig"
)

const (
	// manifestSchema is the one schema of release.json that Spork reads.
	manifestSchema = 1
	// maxManifestBytes and maxSignatureBytes bound the two small files.
	maxManifestBytes  = 64 << 10
	maxSignatureBytes = 4 << 10
	// maxArchiveBytes bounds the size that a manifest may state for an
	// archive.
	maxArchiveBytes = 4 << 30
)

var (
	versionText = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z]+(?:\.[0-9A-Za-z]+)*)?$`)
	commitText  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha256Text  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// InstallError is the failure of an install step with a stable code of
// package apitypes (the InstallFailure codes).
type InstallError struct {
	Code    string
	Message string
}

// Error returns the message for people.
func (e *InstallError) Error() string { return e.Message }

// InstallCode returns the code. The install job reads it.
func (e *InstallError) InstallCode() string { return e.Code }

func installErr(code, format string, args ...any) error {
	return &InstallError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// InstallSpec is the release channel of Basalt. DefaultInstallSpec gives
// the real one. A test sets every field to its own server and key.
type InstallSpec struct {
	// Feed is the release feed.
	Feed fetch.Feed
	// DownloadBase is the address under which a release keeps its files.
	DownloadBase string
	// PublicKey is the pinned minisign key of the manifests.
	PublicKey string
}

// DefaultInstallSpec returns the release channel of Basalt.
func DefaultInstallSpec() InstallSpec {
	return InstallSpec{
		Feed:         fetch.Feed{Owner: ReleaseOwner, Repo: ReleaseRepo},
		DownloadBase: ReleaseDownloadBase,
		PublicKey:    ReleasePublicKey,
	}
}

// ReleaseArchive is the archive of one release for one platform, as the
// verified manifest of the release names it.
type ReleaseArchive struct {
	Version, Tag, Commit string
	// MinDriver is the oldest NVIDIA driver branch that the manifest names.
	MinDriver int
	// CUDAVersion is the CUDA release that the archive names, such as
	// "13.0.2". Empty when the manifest names none.
	CUDAVersion string
	// Name is the file name of the archive; URL is where it is.
	Name, URL string
	Size      int64
	SHA256    string
	// Verified is true when a valid signature of the pinned key covers the
	// manifest that names the archive.
	Verified bool
}

// manifest is release.json, Basalt's description of the files of a
// release. Schema, MinDriver and Size are JSON numbers: a text there is an
// error.
type manifest struct {
	Schema    int    `json:"schema"`
	Version   string `json:"version"`
	Tag       string `json:"tag"`
	Commit    string `json:"commit"`
	MinDriver int    `json:"min_driver"`
	Assets    []struct {
		Name     string `json:"name"`
		Platform string `json:"platform"`
		Size     int64  `json:"size"`
		SHA256   string `json:"sha256"`
		// CUDAVersion is the CUDA release that the archive was built with.
		CUDAVersion string `json:"cuda_version"`
	} `json:"assets"`
}

// ValidVersion reports whether v is a version of a release: three numbers
// and an optional suffix such as "-rc.1", without a leading "v".
func ValidVersion(v string) bool { return len(v) <= 64 && versionText.MatchString(v) }

// archiveSuffix returns the suffix of a release archive for a platform.
func archiveSuffix(platform string) string {
	if strings.HasPrefix(platform, "linux-") {
		return ".tar.gz"
	}
	return ".zip"
}

// ArchiveName returns the file name of the archive of a release for a
// platform, such as "basalt-v0.10.0-windows-arm64.zip".
func ArchiveName(version, platform string) string {
	return "basalt-v" + version + "-" + platform + archiveSuffix(platform)
}

// InstallLibraries returns the Windows files that a copy needs beside its
// program and that the archive does not hold (FN-32). Linux uses the system
// loader through InstallLibrariesForPlatform.
func InstallLibraries() []string { return cublasLibraries() }

// InstallLibrariesForPlatform returns the files that an install must copy
// beside the program. Linux uses the system loader instead.
func InstallLibrariesForPlatform(platform string) []string {
	if strings.HasPrefix(platform, "linux-") {
		return nil
	}
	return InstallLibraries()
}

// DoctorArgs returns the arguments of the engine's own check of a copy. The
// port is one that the system chose free, so the check of the port touches
// no port that a running engine or another program holds.
func DoctorArgs(port int) []string {
	return []string{"doctor", "--json", "--port", strconv.Itoa(port)}
}

// DoctorEnv returns the environment of the doctor of the copy at root. The
// doctor opens the cuBLAS libraries, so it gets the same loader folder as a
// start: the install checks what a start uses. The probe does not (see
// scrubbedEnv).
func (a *Adapter) DoctorEnv(root string, environ []string) ([]string, error) {
	set, err := a.ownEnv(root)
	if err != nil {
		return nil, err
	}
	return engine.BuildEnv(environ, engine.EnvSpec{Refuse: refusedEnv(), Set: set})
}

// assetURL returns the address of a file of a release.
func (s InstallSpec) assetURL(version, name string) string {
	return strings.TrimSuffix(s.DownloadBase, "/") + "/v" + version + "/" + name
}

// ReadManifest reads release.json and its signature of the release of
// version, and returns the archive for platform after VerifyManifest.
func (s InstallSpec) ReadManifest(ctx context.Context, client *fetch.Client, version, platform string) (ReleaseArchive, error) {
	if !ValidVersion(version) {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureManifestMismatch, "%q is not a version of Basalt.", version)
	}
	body, err := s.read(ctx, client, version, ManifestName, maxManifestBytes)
	if err != nil {
		return ReleaseArchive{}, err
	}
	signature, err := s.read(ctx, client, version, SignatureName, maxSignatureBytes)
	if err != nil {
		return ReleaseArchive{}, err
	}
	return s.VerifyManifest(body, signature, version, platform)
}

// ReadRelease reads the manifest of the release of version and returns its
// archive for platform. With strict it is ReadManifest: the manifest must
// carry a valid signature of the pinned key. Without strict, the repository
// is not the default one: a manifest with a valid signature of the pinned key
// is verified with every check of ReadManifest, and a manifest without a
// signature file, or with a signature that the pinned key did not make, is
// read as a list of checksums and is not verified. A release without
// release.json has no checksum, and the error has the code checksum_missing.
func (s InstallSpec) ReadRelease(ctx context.Context, client *fetch.Client, version, platform string, strict bool) (ReleaseArchive, error) {
	if strict {
		return s.ReadManifest(ctx, client, version, platform)
	}
	if !ValidVersion(version) {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureManifestMismatch, "%q is not a version of Basalt.", version)
	}
	body, err := s.read(ctx, client, version, ManifestName, maxManifestBytes)
	if notFound(err) {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureChecksumMissing,
			"Basalt %s has no file %s in this repository, so Spork cannot check the download. Spork does not install a release without a checksum.", version, ManifestName)
	}
	if err != nil {
		return ReleaseArchive{}, err
	}
	signature, err := s.read(ctx, client, version, SignatureName, maxSignatureBytes)
	switch {
	case err == nil:
		if _, verr := fetch.VerifyMinisign(s.PublicKey, body, signature); verr == nil {
			return s.VerifyManifest(body, signature, version, platform)
		}
	case !notFound(err):
		return ReleaseArchive{}, err
	}
	return s.readManifest(body, version, platform)
}

// notFound reports whether err is the refusal of read for a file that the
// release does not have.
func notFound(err error) bool {
	var ie *InstallError
	return errors.As(err, &ie) && ie.Code == apitypes.InstallFailureReleaseNotFound
}

// read gets one small file of a release.
func (s InstallSpec) read(ctx context.Context, client *fetch.Client, version, name string, limit int64) ([]byte, error) {
	data, err := client.Bytes(ctx, fetch.BytesRequest{URL: s.assetURL(version, name), MaxSize: limit})
	if err == nil {
		return data, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var status *fetch.HTTPError
	if errors.As(err, &status) && status.StatusCode == http.StatusNotFound {
		return nil, installErr(apitypes.InstallFailureReleaseNotFound,
			"Basalt %s has no file %s. The release does not exist, or it has no signed manifest.", version, name)
	}
	return nil, installErr(apitypes.InstallFailureManifestUnreadable, "Spork could not read %s of Basalt %s: %v", name, version, err)
}

// VerifyManifest checks the manifest of the release of version and returns
// its archive for platform. The signature must be a signature of the pinned
// key, and its trusted comment must be "basalt v<version>". The manifest
// must have schema 1 and name the version and the tag of that release. A
// valid signature proves only who signed: these checks refuse a signed
// manifest of another release that a mirror serves in place of this one.
func (s InstallSpec) VerifyManifest(body, signature []byte, version, platform string) (ReleaseArchive, error) {
	comment, err := fetch.VerifyMinisign(s.PublicKey, body, signature)
	if err != nil {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureSignatureBad,
			"The manifest of Basalt %s does not carry a valid signature of the Basalt key: %v", version, err)
	}
	if strings.TrimSpace(comment) != "basalt v"+version {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureManifestMismatch,
			"The signed comment of the manifest is %q, not \"basalt v%s\". Spork does not install the manifest of another release.", comment, version)
	}
	a, err := s.readManifest(body, version, platform)
	if err != nil {
		return ReleaseArchive{}, err
	}
	a.Verified = true
	return a, nil
}

// readManifest checks the manifest of the release of version without its
// signature and returns its archive for platform, not verified. The manifest
// must have schema 1, name the version and the tag of that release and a
// commit, and name one archive for platform in the form that Spork takes.
func (s InstallSpec) readManifest(body []byte, version, platform string) (ReleaseArchive, error) {
	var m manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureManifestUnreadable, "The manifest of Basalt %s is not one that Spork can read: %v", version, err)
	}
	if m.Schema != manifestSchema {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureManifestSchema,
			"The manifest of Basalt %s has the schema %d. This Spork reads schema %d only. Update Spork.", version, m.Schema, manifestSchema)
	}
	if m.Version != version || m.Tag != "v"+version {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureManifestMismatch,
			"The manifest names the version %q and the tag %q, not Basalt %s.", m.Version, m.Tag, version)
	}
	if !commitText.MatchString(m.Commit) {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureManifestUnreadable, "The manifest of Basalt %s names no commit.", version)
	}
	found := -1
	for i, a := range m.Assets {
		if a.Platform != platform {
			continue
		}
		if found >= 0 {
			return ReleaseArchive{}, installErr(apitypes.InstallFailureNoAsset, "The manifest of Basalt %s names two archives for %s.", version, platform)
		}
		found = i
	}
	if found < 0 {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureNoAsset, "Basalt %s has no archive for %s.", version, platform)
	}
	a := m.Assets[found]
	if a.Name != ArchiveName(version, platform) || a.Size <= 0 || a.Size > maxArchiveBytes || !sha256Text.MatchString(a.SHA256) {
		return ReleaseArchive{}, installErr(apitypes.InstallFailureManifestUnreadable,
			"The manifest of Basalt %s names the archive for %s in a form that Spork does not take.", version, platform)
	}
	return ReleaseArchive{
		Version: version, Tag: m.Tag, Commit: m.Commit, MinDriver: m.MinDriver,
		CUDAVersion: a.CUDAVersion,
		Name:        a.Name, URL: s.assetURL(version, a.Name), Size: a.Size, SHA256: a.SHA256,
	}, nil
}

// cudaText is a CUDA release as a manifest writes it: numbers and dots.
var cudaText = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)

// CUDAMajor returns the major version of the CUDA release that a manifest
// names. An empty text counts as CUDA 13, the major version that Spork pins.
// The result is false when the text is not a CUDA release.
func CUDAMajor(text string) (int, bool) {
	if text == "" {
		return CublasMajor, true
	}
	if !cudaText.MatchString(text) {
		return 0, false
	}
	major, _, _ := strings.Cut(text, ".")
	n, err := strconv.Atoi(major)
	return n, err == nil
}

// CheckLayout checks the unpacked archive in dir and returns the root of
// the copy in it. The archive holds one top folder, named after the archive
// without its suffix. That folder holds the platform's launcher,
// pyproject.toml, and uv.lock as plain files.
func CheckLayout(dir, version, platform string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("read the unpacked archive: %w", err)
	}
	top := strings.TrimSuffix(ArchiveName(version, platform), archiveSuffix(platform))
	if len(entries) != 1 || !entries[0].IsDir() || entries[0].Name() != top {
		return "", installErr(apitypes.InstallFailureLayoutWrong, "The archive does not hold the one folder %s at its top.", top)
	}
	root := filepath.Join(dir, top)
	for _, rel := range []string{filepath.Join("bin", ExecutableNameForPlatform(platform)), "pyproject.toml", "uv.lock"} {
		info, err := os.Lstat(filepath.Join(root, rel))
		if err != nil || !info.Mode().IsRegular() {
			return "", installErr(apitypes.InstallFailureLayoutWrong, "The archive has no file %s in %s.", rel, top)
		}
		if rel == filepath.Join("bin", ExecutableNameForPlatform(platform)) && strings.HasPrefix(platform, "linux-") && info.Mode()&0o111 == 0 {
			return "", installErr(apitypes.InstallFailureLayoutWrong, "The archive has no executable file %s in %s.", rel, top)
		}
	}
	return root, nil
}

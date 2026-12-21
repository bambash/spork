package llamacpp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fetch"
)

const (
	// Platform is the one platform that the install rules cover.
	Platform = "windows-arm64"
	// UnslothOwner is the owner of the repository of the Unsloth build. A
	// repository of this owner is the Unsloth source; any other is upstream.
	UnslothOwner = "unslothai"
	// UnslothRepo is the repository of the Unsloth build that the Unsloth source
	// follows by default.
	UnslothRepo = UnslothOwner + "/llama.cpp"
	// UnslothChecksumFile is the file of an Unsloth release that holds the
	// SHA-256 of its archives.
	UnslothChecksumFile = "llama-prebuilt-sha256.json"

	// unslothSchema is the one schema of the checksum file that Spork reads.
	unslothSchema = 1
	// maxChecksumBytes bounds the checksum file of an Unsloth release.
	maxChecksumBytes = 1 << 20
	// upstreamProgramPattern matches the program archive of one upstream tag.
	// The group is the CUDA version, such as "13.5", which the runtime archive
	// must name too.
	upstreamProgramPattern = `^llama-%s-bin-win-cuda-(13\.[0-9]+)-arm64\.zip$`
)

// InstallError is the failure of a check of a release, with a stable code of
// package apitypes. It has the InstallCode method that the install job reads.
type InstallError struct {
	Code    string
	Message string
}

// Error returns the message for people.
func (e *InstallError) Error() string { return e.Message }

// InstallCode returns the code.
func (e *InstallError) InstallCode() string { return e.Code }

func installErr(code, format string, args ...any) error {
	return &InstallError{Code: code, Message: fmt.Sprintf(format, args...)}
}

var (
	// upstreamBuild is the tag of an upstream build release: the letter b and
	// the build number.
	upstreamBuild = regexp.MustCompile(`^b[0-9]+$`)
	// unslothBuild is the tag of an Unsloth build: the build number, the word
	// mix and the short commit.
	unslothBuild = regexp.MustCompile(`^b[0-9]+-mix-[0-9a-f]{7,40}$`)
	// commitText is a full commit name, in lower case.
	commitText = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// sha256Text is a SHA-256 digest in lower case.
	sha256Text = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// SourceFor returns the source of a repository of llama.cpp: Unsloth for the
// owner unslothai, and upstream for any other owner.
func SourceFor(repoName string) string {
	r, err := config.ParseRepository(repoName)
	if err == nil && strings.EqualFold(r.Owner, UnslothOwner) {
		return ChannelUnsloth
	}
	return ChannelUpstream
}

// ReleaseVersion returns the version of a release of source, which is its tag,
// and whether the release counts as a pre-release. It returns false when the
// tag does not belong to the source. Upstream marks every build as a
// pre-release, so Spork ignores the mark of upstream; the mark of Unsloth
// counts.
func ReleaseVersion(source, tag string, marked bool) (version string, prerelease, ok bool) {
	switch {
	case source == ChannelUpstream && upstreamBuild.MatchString(tag):
		return tag, false, true
	case source == ChannelUnsloth && unslothBuild.MatchString(tag):
		return tag, marked, true
	}
	return "", false, false
}

// PickAssets returns the program archive of a release of source, and for
// upstream the runtime archive of the same CUDA version. Each name is matched
// as a whole. Zero matches and two matches are refusals with the code
// no_asset_for_platform, and so is a platform that has no rules.
func PickAssets(source string, assets []fetch.Asset, tag, platform string) (program fetch.Asset, runtime *fetch.Asset, err error) {
	if platform != Platform {
		return fetch.Asset{}, nil, installErr(apitypes.InstallFailureNoAsset,
			"The release %s has no llama.cpp archive for %s.", tag, platform)
	}
	switch source {
	case ChannelUpstream:
		pattern := regexp.MustCompile(fmt.Sprintf(upstreamProgramPattern, regexp.QuoteMeta(tag)))
		var found []fetch.Asset
		var cuda string
		for _, a := range assets {
			if m := pattern.FindStringSubmatch(a.Name); m != nil {
				found = append(found, a)
				cuda = m[1]
			}
		}
		if err := countRefusal(found, "the program archive of llama.cpp "+tag+" for Windows on Arm with CUDA"); err != nil {
			return fetch.Asset{}, nil, err
		}
		// The runtime must name the same CUDA version as the program.
		rt, err := exactAsset(assets, "cudart-llama-bin-win-cuda-"+cuda+"-arm64.zip")
		if err != nil {
			return fetch.Asset{}, nil, err
		}
		return found[0], &rt, nil
	case ChannelUnsloth:
		prog, err := exactAsset(assets, "app-"+tag+"-windows-arm64-cuda13-portable.zip")
		if err != nil {
			return fetch.Asset{}, nil, err
		}
		return prog, nil, nil
	}
	return fetch.Asset{}, nil, installErr(apitypes.InstallFailureNoAsset, "The source %q of llama.cpp has no archive rules.", source)
}

// exactAsset returns the one asset with the name. Zero or two are refusals.
func exactAsset(assets []fetch.Asset, name string) (fetch.Asset, error) {
	var found []fetch.Asset
	for _, a := range assets {
		if a.Name == name {
			found = append(found, a)
		}
	}
	if err := countRefusal(found, name); err != nil {
		return fetch.Asset{}, err
	}
	return found[0], nil
}

// countRefusal returns the refusal for a number of matches other than one.
func countRefusal(found []fetch.Asset, what string) error {
	switch len(found) {
	case 1:
		return nil
	case 0:
		return installErr(apitypes.InstallFailureNoAsset, "The release holds no %s, so Spork cannot install it.", what)
	}
	return installErr(apitypes.InstallFailureNoAsset, "The release holds %d files that match %s. Spork takes exactly one.", len(found), what)
}

// Manifest is the checksum file of an Unsloth release, after the checks.
type Manifest struct {
	// Commit is the full name of the commit that the build came from.
	Commit string
	// artifacts maps the name of a file to its SHA-256 in lower case.
	artifacts map[string]string
}

// SHA256 returns the digest of the file with the name, and false when the
// file is not in the manifest.
func (m Manifest) SHA256(name string) (string, bool) {
	sum, ok := m.artifacts[name]
	return sum, ok
}

// ParseChecksumManifest reads the checksum file of the release tag of the
// repository repoName. It takes schema 1 only. The release tag and the source
// repository must be the ones asked for, and every digest must be 64 hexadecimal
// digits.
func ParseChecksumManifest(body []byte, tag, repoName string) (Manifest, error) {
	var wire struct {
		Schema       int    `json:"schema"`
		ReleaseTag   string `json:"release_tag"`
		SourceRepo   string `json:"source_repo"`
		SourceCommit string `json:"source_commit"`
		Artifacts    map[string]struct {
			SHA256 string `json:"sha256"`
		} `json:"artifacts"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return Manifest{}, installErr(apitypes.InstallFailureManifestUnreadable,
			"The checksum file of llama.cpp %s is not a JSON document that Spork reads.", tag)
	}
	if wire.Schema != unslothSchema {
		return Manifest{}, installErr(apitypes.InstallFailureManifestSchema,
			"The checksum file of llama.cpp %s has the schema %d. Spork reads schema %d.", tag, wire.Schema, unslothSchema)
	}
	if wire.ReleaseTag != tag {
		return Manifest{}, installErr(apitypes.InstallFailureManifestMismatch,
			"The checksum file names the release %q, not %s.", wire.ReleaseTag, tag)
	}
	_, ownerName, err := repoParts(repoName)
	if err != nil {
		return Manifest{}, err
	}
	if !strings.EqualFold(wire.SourceRepo, ownerName) {
		return Manifest{}, installErr(apitypes.InstallFailureManifestMismatch,
			"The checksum file names the source repository %q, not %s.", wire.SourceRepo, ownerName)
	}
	if !commitText.MatchString(wire.SourceCommit) {
		return Manifest{}, installErr(apitypes.InstallFailureManifestUnreadable,
			"The checksum file of llama.cpp %s names no full commit.", tag)
	}
	m := Manifest{Commit: wire.SourceCommit, artifacts: make(map[string]string, len(wire.Artifacts))}
	for name, a := range wire.Artifacts {
		sum := strings.ToLower(a.SHA256)
		if !sha256Text.MatchString(sum) {
			return Manifest{}, installErr(apitypes.InstallFailureManifestUnreadable,
				"The checksum file of llama.cpp %s names a SHA-256 for %s that is not 64 hexadecimal digits.", tag, name)
		}
		m.artifacts[name] = sum
	}
	return m, nil
}

// ReleaseFiles is the set of one release that an install takes, with the SHA-256 of
// each file and the label of its source.
type ReleaseFiles struct {
	Version, Tag, Commit string
	Program              fetch.Asset
	ProgramSHA256        string
	// Runtime is the runtime archive of upstream, or nil.
	Runtime       *fetch.Asset
	RuntimeSHA256 string
	// Checksum is one of the apitypes.EngineChecksum values: forge_digest for
	// upstream and publisher_manifest for Unsloth.
	Checksum string
}

// ReadFiles checks the release rel of the source for the repository repoName
// and returns the files to install. Upstream takes the digest of each asset
// from the release. Unsloth reads the checksum file of the release, and its
// digest for the program must agree with the release digest when the release
// has one. A file without a digest is refused before any download. A download
// address on another host than the repository is refused.
func ReadFiles(ctx context.Context, client *fetch.Client, source, repoName string, rel fetch.Release, platform string) (ReleaseFiles, error) {
	version, _, ok := ReleaseVersion(source, rel.Tag, rel.Prerelease)
	if !ok {
		return ReleaseFiles{}, installErr(apitypes.InstallFailureReleaseNotFound,
			"The release %s does not belong to the source %s of llama.cpp.", rel.Tag, source)
	}
	host, _, err := repoParts(repoName)
	if err != nil {
		return ReleaseFiles{}, err
	}
	program, runtime, err := PickAssets(source, rel.Assets, rel.Tag, platform)
	if err != nil {
		return ReleaseFiles{}, err
	}
	out := ReleaseFiles{Version: version, Tag: rel.Tag, Program: program, Runtime: runtime}
	if err := checkHost(program, host); err != nil {
		return ReleaseFiles{}, err
	}
	if runtime != nil {
		if err := checkHost(*runtime, host); err != nil {
			return ReleaseFiles{}, err
		}
	}
	switch source {
	case ChannelUpstream:
		if !program.SHA256.Has() {
			return ReleaseFiles{}, checksumMissing(program.Name)
		}
		out.ProgramSHA256, out.Checksum = program.SHA256.Hex(), apitypes.EngineChecksumForge
		if runtime != nil {
			if !runtime.SHA256.Has() {
				return ReleaseFiles{}, checksumMissing(runtime.Name)
			}
			out.RuntimeSHA256 = runtime.SHA256.Hex()
		}
	case ChannelUnsloth:
		sum, commit, err := unslothSum(ctx, client, rel, program, host, repoName)
		if err != nil {
			return ReleaseFiles{}, err
		}
		out.ProgramSHA256, out.Commit, out.Checksum = sum, commit, apitypes.EngineChecksumPublisher
	default:
		return ReleaseFiles{}, installErr(apitypes.InstallFailureNoAsset, "The source %q of llama.cpp has no checksum rules.", source)
	}
	return out, nil
}

// unslothSum reads the checksum file of the release and returns the digest of
// the program and the commit. A digest of the release that disagrees is a
// refusal.
func unslothSum(ctx context.Context, client *fetch.Client, rel fetch.Release, program fetch.Asset, host, repoName string) (string, string, error) {
	file, err := exactAsset(rel.Assets, UnslothChecksumFile)
	if err != nil {
		return "", "", checksumMissing(UnslothChecksumFile)
	}
	if err := checkHost(file, host); err != nil {
		return "", "", err
	}
	body, err := client.Bytes(ctx, fetch.BytesRequest{URL: file.URL, MaxSize: maxChecksumBytes})
	if err != nil {
		return "", "", installErr(apitypes.InstallFailureManifestUnreadable,
			"Spork could not read the checksum file of llama.cpp %s: %v", rel.Tag, err)
	}
	m, err := ParseChecksumManifest(body, rel.Tag, repoName)
	if err != nil {
		return "", "", err
	}
	sum, ok := m.SHA256(program.Name)
	if !ok {
		return "", "", checksumMissing(program.Name)
	}
	if program.SHA256.Has() && program.SHA256.Hex() != sum {
		return "", "", installErr(apitypes.InstallFailureManifestMismatch,
			"The checksum file and the release disagree on the SHA-256 of %s. Spork installs nothing from this release.", program.Name)
	}
	return sum, m.Commit, nil
}

// checksumMissing is the refusal of a file that has no checksum.
func checksumMissing(name string) error {
	return installErr(apitypes.InstallFailureChecksumMissing,
		"The release names no SHA-256 for %s, so Spork cannot check the download. Spork does not install a file without a checksum.", name)
}

// checkHost refuses a download address that is not https on the host of the
// repository.
func checkHost(a fetch.Asset, host string) error {
	u, err := url.Parse(a.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || !strings.EqualFold(u.Host, host) {
		return installErr(apitypes.InstallFailureManifestUnreadable,
			"The release gives the address of %s on another host than the repository, so Spork does not use it.", a.Name)
	}
	return nil
}

// repoParts returns the host of a repository, with its port when it has one,
// and the owner and the name of it.
func repoParts(repoName string) (host, ownerName string, err error) {
	r, err := config.ParseRepository(repoName)
	if err != nil {
		return "", "", fmt.Errorf("read the repository %s: %w", repoName, err)
	}
	return r.Host, r.Owner + "/" + r.Name, nil
}

// CheckLayout checks the unpacked program archive in dir and returns the folder
// that holds llama-server.exe. The program may sit in dir, in dir's only
// folder, or in build\bin\Release of either. It must sit beside
// llama-server-impl.dll.
func CheckLayout(dir string) (string, error) {
	candidates := []string{dir}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("read the unpacked archive: %w", err)
	}
	if len(entries) == 1 && entries[0].IsDir() {
		candidates = append(candidates, filepath.Join(dir, entries[0].Name()))
	}
	for _, c := range candidates {
		for _, root := range []string{c, filepath.Join(c, filepath.FromSlash(releaseLayout))} {
			if !isFile(filepath.Join(root, ExecutableName)) {
				continue
			}
			if !isFile(filepath.Join(root, serverLibrary)) {
				return "", installErr(apitypes.InstallFailureLayoutWrong,
					"The archive holds %s but not %s beside it, so the program cannot start.", ExecutableName, serverLibrary)
			}
			return root, nil
		}
	}
	return "", installErr(apitypes.InstallFailureLayoutWrong,
		"The archive holds no %s at its top, in one folder, or in %s. Spork cannot place it.", ExecutableName, filepath.FromSlash(releaseLayout))
}

// isFile reports whether name is a regular file.
func isFile(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// CheckComplete checks the copy at root after its extra archives are unpacked
// beside the program. The CUDA backend and one file of each runtime library
// must sit beside llama-server.exe. The check reads file names only. A PATH
// entry does not count.
func CheckComplete(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("read the copy of llama.cpp: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Type().IsRegular() {
			names = append(names, strings.ToLower(e.Name()))
		}
	}
	var missing []string
	if !slicesAny(names, func(n string) bool { return n == cudaBackendLibrary }) {
		missing = append(missing, cudaBackendLibrary)
	}
	for _, pattern := range cudaRuntime() {
		p := strings.ToLower(pattern)
		if !slicesAny(names, func(n string) bool { ok, _ := path.Match(p, n); return ok }) {
			missing = append(missing, pattern)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return installErr(apitypes.InstallFailureRuntimeMissing,
		"The archives of llama.cpp hold no file that matches %s beside %s, so the CUDA backend cannot load. Spork removed what it wrote. Report this to the publisher, or install another release.",
		strings.Join(missing, ", "), ExecutableName)
}

// slicesAny reports whether one of the names satisfies f.
func slicesAny(names []string, f func(string) bool) bool {
	for _, n := range names {
		if f(n) {
			return true
		}
	}
	return false
}

// VersionArgs returns the arguments of the check of a copy: --version and
// nothing else. The program never starts a server in an install.
func VersionArgs() []string { return []string{"--version"} }

// VersionEnv returns the environment of the check of a copy: the environment
// that a question to the program gets.
func VersionEnv(environ []string) ([]string, error) {
	env, err := engine.BuildEnv(environ, engine.EnvSpec{Refuse: refusedEnv()})
	if err != nil {
		return nil, fmt.Errorf("build the environment of the check: %w", err)
	}
	return env, nil
}

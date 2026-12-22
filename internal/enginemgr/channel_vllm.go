package enginemgr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/vllm"
	"github.com/bambash/spork/internal/fetch"
)

// The vLLM channel installs the Windows on Arm64 port of vLLM. The port ships
// no checksum file and no signature, so the checksums are the digests that
// the release API gives for the archive and for the wheel. The wheel inside
// the archive is checked against the digest of the wheel asset, and the
// requirement files are checked before any uv command runs.
const (
	// vllmSource is the source of the port: the repository that the setting
	// names.
	vllmSource = "port"
	// vllmManifestLimit and vllmRequirementLimit bound the files that the
	// channel reads from the archive. vllmWheelDir is the folder of the wheel.
	vllmManifestLimit    = 64 << 10
	vllmRequirementLimit = 256 << 10
	vllmWheelDir         = "wheels"
	// vllmEnvBytes is the space that the environment of the port takes, as
	// the estimate of the packages and the Python. It is not measured yet.
	vllmEnvBytes = 10 << 30
	// vllmEnvTimeout bounds the commands of the environment together. It is
	// an estimate, not measured yet.
	vllmEnvTimeout = 90 * time.Minute
	// vllmCheckTimeout bounds the port's check, which imports the engine and
	// can touch the GPU.
	vllmCheckTimeout = 10 * time.Minute
	// vllmDownloadBytes and vllmDiskBytes are the facts that the confirmation
	// shows: the download of the packages and the space of the copy. Both are
	// estimates.
	vllmDownloadBytes = 5 << 30
	vllmDiskBytes     = 10 << 30
	// vllmMinutes is the estimated time that the confirmation shows.
	vllmMinutes = 30
)

// vllmHosts are the host names that an install of the port contacts: the
// release of the repository, the two package indexes, the files of the
// package index, and the managed Python that uv downloads.
func vllmHosts() []string {
	return []string{"github.com", "pypi.nvidia.com", "pypi.org", "files.pythonhosted.org"}
}

// vllmChannel is the channel of the vLLM port. The adapter probes the new copy
// at the end of an install.
type vllmChannel struct {
	adapter *vllm.Adapter
}

// The channel gives every optional part that the install checks for.
var (
	_ Channel             = vllmChannel{}
	_ EnvironmentChannel  = vllmChannel{}
	_ CheckChannel        = vllmChannel{}
	_ InstallFactsChannel = vllmChannel{}
	_ PlatformChannel     = vllmChannel{}
	_ homeChannel         = vllmChannel{}
	_ recordChannel       = vllmChannel{}
	_ uvEnvChannel        = vllmChannel{}
)

// CoversPlatform reports whether the port has an archive for the platform. The
// version changes only the name of the archive.
func (c vllmChannel) CoversPlatform(platform string) bool {
	return vllm.ArchiveName("0.0.0", platform) != ""
}

// NewVLLMChannel returns the channel of the vLLM port. The adapter probes the
// new copy at the end of an install.
func NewVLLMChannel(adapter *vllm.Adapter) Channel {
	return vllmChannel{adapter: adapter}
}

// Engine returns engine.VLLM.
func (c vllmChannel) Engine() engine.ID { return engine.VLLM }

// Feed returns the feed of the repository.
func (c vllmChannel) Feed(repo Repo) fetch.Feed { return repo.Feed }

// SourceOf returns the source of the port.
func (c vllmChannel) SourceOf(Repo) string { return vllmSource }

// Sources returns the one source of vLLM, which follows its default repository.
func (c vllmChannel) Sources() []Source {
	repo, _ := DefaultRepo(engine.VLLM)
	return []Source{{ID: vllmSource, Repository: repo}}
}

// ChecksumSource returns the forge digest: the checksums of the port are the
// digests that the release API gives, and no file of the publisher holds them.
func (c vllmChannel) ChecksumSource(Repo) string { return apitypes.EngineChecksumForge }

// ChecksumAssets returns nil: the port ships no checksum file. The digests of
// the release API are the checksums.
func (c vllmChannel) ChecksumAssets(Repo) []string { return nil }

// SignatureAssets returns nil: no key that Spork pins signs the port, so no
// release of it is verified.
func (c vllmChannel) SignatureAssets(Repo) []string { return nil }

// ReleaseVersion returns the version of a release whose tag has the form
// v<x.y.z>. The tag may come without its "v", as Install gives it. The
// publisher's pre-release mark counts.
//
// A release that lists assets, one of which has no digest, is not offered: the
// install would refuse it, so "newest" must not pick it. A release with no
// assets keeps its version, so that the install refuses it with
// checksum_missing, as the llama.cpp channel does.
func (c vllmChannel) ReleaseVersion(_ Repo, r fetch.Release) (string, bool, bool) {
	version, err := vllm.VersionFromTag(withVTag(r.Tag))
	if err != nil {
		return "", false, false
	}
	if len(r.Assets) > 0 {
		var coded interface{ InstallCode() string }
		if _, err := pickPort(r); errors.As(err, &coded) && coded.InstallCode() == apitypes.InstallFailureChecksumMissing {
			return "", false, false
		}
	}
	return version, r.Prerelease, true
}

// withVTag returns tag with its "v" prefix, which the port's tags have.
func withVTag(tag string) string {
	if strings.HasPrefix(tag, "v") {
		return tag
	}
	return "v" + tag
}

// pickPort returns the archive and the wheel of a release of the port. The
// release is matched by its version, so a tag without its "v" is the same
// release. A release without a digest for either file is refused by the picker.
func pickPort(r fetch.Release) (vllm.Picked, error) {
	version, err := vllm.VersionFromTag(withVTag(r.Tag))
	if err != nil {
		return vllm.Picked{}, err
	}
	r.Tag = "v" + version
	return vllm.PickAssets(r)
}

// PickArchive returns the archive asset of the release for the platform. The
// size of the archive is the download; the wheel is inside the archive, so
// its asset is not downloaded.
func (c vllmChannel) PickArchive(_ Repo, r fetch.Release, platform string) (fetch.Asset, bool) {
	p, err := pickPort(r)
	if err != nil || vllm.ArchiveName(p.Version, platform) == "" {
		return fetch.Asset{}, false
	}
	for _, a := range r.Assets {
		if a.Name == p.Archive.Name {
			return a, true
		}
	}
	return fetch.Asset{}, false
}

// Resolve finds the release of version in the feed of repo and returns its
// archive. The archive and the wheel must each have a digest: the picker
// refuses a release without one before any download. The wheel's digest is
// the one that the archive's wheel must have, so the archive records it as an
// inner file.
func (c vllmChannel) Resolve(ctx context.Context, client *fetch.Client, repo Repo, version, platform string) (Archive, error) {
	if vllm.ArchiveName(version, platform) == "" {
		return Archive{}, fail(apitypes.InstallFailureNoAsset,
			"The vLLM port ships for windows-arm64 only, so Spork cannot install it on %s.", platform)
	}
	res, err := client.Releases(ctx, repo.Feed)
	if err != nil && len(res.Releases) == 0 {
		return Archive{}, fail(apitypes.InstallFailureManifestUnreadable,
			"Spork could not read the releases of %s: %v", repo.Name, err)
	}
	var rel fetch.Release
	found := false
	// The match is by tag alone: a release without a digest is found here and
	// refused with checksum_missing, not reported as missing.
	for _, r := range res.Releases {
		if v, err := vllm.VersionFromTag(withVTag(r.Tag)); err == nil && v == version {
			rel, found = r, true
			break
		}
	}
	if !found {
		return Archive{}, fail(apitypes.InstallFailureReleaseNotFound,
			"The repository %s has no vLLM release %s in its first page of releases, so Spork cannot install it.", repo.Name, version)
	}
	p, err := pickPort(rel)
	if err != nil {
		return Archive{}, err
	}
	// The digests come from the release API. No file of the publisher holds
	// them, so the label is the forge digest.
	return Archive{
		Version: version, Tag: rel.Tag,
		Name: p.Archive.Name, URL: p.Archive.URL, Size: p.Archive.Size, SHA256: p.Archive.SHA256,
		Channel: vllmSource, ChecksumSource: apitypes.EngineChecksumForge,
		Inner: []InnerFile{{Path: vllmWheelDir + "/" + p.Wheel.Name, SHA256: p.Wheel.SHA256}},
	}, nil
}

// checkHome refuses a home folder with a character that the install of the
// port cannot take in a command. The check is the one that the commands use
// (vllm.InstallEnv checks its paths), and the message names no path.
func (c vllmChannel) checkHome(home string) error {
	if _, err := vllm.InstallEnv(nil, home, home); err != nil {
		return fail(apitypes.InstallFailurePreflight,
			"The Spork home holds a character or a form in its path that the vLLM install cannot take, so the install stops before the download. Move the home to a folder whose path uses plain characters, then try again.")
	}
	return nil
}

// CheckLayout reads manifest.json, checks the file list of the archive, and
// returns the archive folder as the root: the archive has no top folder.
func (c vllmChannel) CheckLayout(dir, version, _ string) (string, error) {
	files, err := listTree(dir)
	if err != nil {
		return "", fail(apitypes.InstallFailureLayoutWrong, "Spork could not read the unpacked archive: %v", err)
	}
	var m vllm.Manifest
	data, err := readCapped(filepath.Join(dir, vllm.ManifestName), vllmManifestLimit)
	switch {
	case err == nil:
		if m, err = vllm.ReadManifest(data); err != nil {
			return "", err
		}
	case errors.Is(err, fs.ErrNotExist):
		// vllm.CheckLayout names the missing manifest.
	default:
		return "", fail(apitypes.InstallFailureLayoutWrong, "Spork could not read %s in the archive: %v", vllm.ManifestName, err)
	}
	if _, err := vllm.CheckLayout(files, m, version); err != nil {
		return "", err
	}
	return dir, nil
}

// CheckComplete checks the three requirement files before any uv command
// runs. Each must be a plain file, and each must hold only the lines that
// vllm.CheckRequirements accepts. A refused line stops the install with
// requirements_refused.
func (c vllmChannel) CheckComplete(root string) error {
	for _, rel := range []string{vllm.ConstraintsFile, vllm.RuntimeVendorFile, vllm.RuntimeFile} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			return fail(apitypes.InstallFailureLayoutWrong, "The archive holds no plain file %s, which the release names.", rel)
		}
		data, err := readCapped(p, vllmRequirementLimit)
		if err != nil {
			return fail(apitypes.InstallFailureLayoutWrong, "Spork could not read %s in the archive: %v", rel, err)
		}
		if err := vllm.CheckRequirements(rel, data); err != nil {
			return err
		}
	}
	return nil
}

// Libraries returns nil: the archive holds every file the copy needs.
func (c vllmChannel) Libraries() []string { return nil }

// LibrariesLicence returns "": the port keeps no library of Spork's.
func (c vllmChannel) LibrariesLicence(Repo, string) string { return "" }

// BinDir returns the folder of the port's program in the copy.
func (c vllmChannel) BinDir(root string) string {
	return filepath.Join(root, ".venv", "Scripts")
}

// NeedsEnvironment returns true: the port keeps a Python environment.
func (c vllmChannel) NeedsEnvironment() bool { return true }

// EnvironmentCommands returns the three uv commands of vllm.EnvironmentArgs.
// The wheel is the one file in wheels/, which CheckLayout has checked.
func (c vllmChannel) EnvironmentCommands(root, uvExe string) ([]EnvCommand, error) {
	data, err := readCapped(filepath.Join(root, vllm.ManifestName), vllmManifestLimit)
	if err != nil {
		return nil, fail(apitypes.InstallFailureLayoutWrong, "Spork could not read %s: %v", vllm.ManifestName, err)
	}
	m, err := vllm.ReadManifest(data)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(root, vllmWheelDir))
	if err != nil {
		return nil, fail(apitypes.InstallFailureLayoutWrong, "Spork could not read the wheels of the archive: %v", err)
	}
	if len(entries) != 1 || !entries[0].Type().IsRegular() {
		return nil, fail(apitypes.InstallFailureLayoutWrong, "The archive holds %d wheels in %s; it must hold one.", len(entries), vllmWheelDir)
	}
	args, err := vllm.EnvironmentArgs(root, uvExe, entries[0].Name(), m)
	if err != nil {
		return nil, err
	}
	cmds := make([]EnvCommand, 0, len(args))
	for _, a := range args {
		cmds = append(cmds, EnvCommand{Args: a})
	}
	return cmds, nil
}

// EnvironmentBytes returns the estimate of the space of the environment.
func (c vllmChannel) EnvironmentBytes() int64 { return vllmEnvBytes }

// EnvironmentTimeout returns the estimate of the time of the environment.
func (c vllmChannel) EnvironmentTimeout() time.Duration { return vllmEnvTimeout }

// uvEnvironment returns the environment of the uv commands of the port. It is
// the closed environment of vllm.InstallEnv, which keeps no token, no index
// and no PYTHON*, PIP_*, UV_*, VIRTUAL_ENV or CONDA_* variable.
func (c vllmChannel) uvEnvironment(base []string, layout config.Layout) ([]string, error) {
	return vllm.InstallEnv(base, filepath.Join(layout.CacheDir(), "uv"), filepath.Join(layout.ToolsDir(), "python"))
}

// CheckTimeout returns the limit of the port's check.
func (c vllmChannel) CheckTimeout() time.Duration { return vllmCheckTimeout }

// CheckNeedsIdleGPU returns true: the check of the port touches the GPU.
func (c vllmChannel) CheckNeedsIdleGPU() bool { return true }

// InstallFacts returns the facts that the confirmation shows. The estimates
// are replaced by measured values after the hardware check. The packages of
// the environment are pinned by version, not by hash: uv checks the hash that
// each index gives, and no list of hashes is kept.
func (c vllmChannel) InstallFacts() InstallFacts {
	return InstallFacts{
		Advanced: true, NeedsConfirm: true,
		PackageBytes: vllmDownloadBytes, DiskBytes: vllmDiskBytes,
		Minutes: vllmMinutes, Hosts: vllmHosts(), UnpinnedPackages: true,
	}
}

// recordFacts adds the wheel and the indexes of the install to the record.
// The wheel is the one inner file of the archive.
func (c vllmChannel) recordFacts(a Archive, m *Managed) {
	if len(a.Inner) == 1 {
		m.Wheel = path.Base(a.Inner[0].Path)
		m.WheelSHA256 = a.Inner[0].SHA256
	}
	m.Indexes = []string{vllm.NvidiaIndex, vllm.PyPIIndex}
}

// DoctorCommand returns the port's check: the Python of the environment, with
// -I. The environment is the closed environment of the program.
func (c vllmChannel) DoctorCommand(root string, _ int, environ []string) (Command, error) {
	env, err := vllm.ProgramEnv(environ)
	if err != nil {
		return Command{}, err
	}
	return Command{
		Program: filepath.Join(root, ".venv", "Scripts", "python.exe"),
		Args:    vllm.CheckArgs(),
		Dir:     root,
		Env:     env,
	}, nil
}

// Probe describes the copy at root as the adapter does.
func (c vllmChannel) Probe(ctx context.Context, root string) (engine.Installation, error) {
	return c.adapter.Probe(ctx, root)
}

// listTree returns the names of the entries under dir, relative and with "/"
// between the parts. A folder has a "/" at its end, which vllm.CheckLayout
// skips.
func listTree(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if d.IsDir() {
			name += "/"
		}
		out = append(out, name)
		return nil
	})
	return out, err
}

// readCapped reads the file at path, at most limit bytes and one more. A
// caller that gets more than limit refuses the file.
func readCapped(p string, limit int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit+1))
}

// checkAnswer reads the answer of the port's check. An answer that is not the
// check's JSON, or that names a failed check, fails the install with
// doctor_failed. The detail names the failed checks by their codes.
func (c vllmChannel) checkAnswer(stdout []byte) error {
	problems, err := vllm.ReadCheckAnswer(stdout)
	if err != nil {
		return &failure{code: apitypes.InstallFailureDoctorFailed,
			message: "The check of the port ended with code 0, but its answer cannot be read, so Spork does not record the copy as checked."}
	}
	if len(problems) == 0 {
		return nil
	}
	codes := make([]string, 0, len(problems))
	for _, p := range problems {
		codes = append(codes, p.Code)
	}
	return &failure{code: apitypes.InstallFailureDoctorFailed,
		message: fmt.Sprintf("The check of the port found %d failed checks. The detail names them.", len(problems)),
		detail:  strings.Join(codes, ", ")}
}

package enginemgr

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
)

// Archive is the archive of one release for one platform, as the release
// names it, with the archives of the same release that go beside it.
type Archive struct {
	Version, Tag, Commit string
	// MinDriver is the oldest NVIDIA driver branch that the release names, or
	// 0.
	MinDriver int
	// CUDAVersion is the CUDA release that the archive was built with, as the
	// release names it. Empty when the release names none.
	CUDAVersion string
	// Name is the plain file name of the archive, URL its address.
	Name, URL string
	Size      int64
	SHA256    string
	// Verified is true when a key that Spork pins signed the manifest that
	// names the archive.
	Verified bool
	// Channel is the source of the archive, such as "upstream". Resolve sets
	// it; an install refuses an archive without one.
	Channel string
	// ChecksumSource says where the SHA-256 of the archive and of each extra
	// comes from: one of the apitypes.EngineChecksum values. Any other value,
	// and "signed_manifest" on an archive that is not Verified, is refused.
	ChecksumSource string
	// Extras are the archives of the same release. Each is downloaded with
	// its own SHA-256 and unpacked beside the program.
	Extras []ArchiveFile
	// Inner are the files that the archive must hold inside the copy, each
	// with its SHA-256. Empty means that the archive names none.
	Inner []InnerFile
}

// ArchiveFile is an archive that a release ships beside the archive of its
// program.
type ArchiveFile struct {
	Name, URL string
	Size      int64
	SHA256    string
}

// Channel is what an install job needs to know of one engine: where its
// releases are, how to check a release, and how its copy is laid out. The
// knowledge is the adapter's; this interface keeps the job the same for
// every engine. The repository comes with each call, so a change of the
// setting needs no new channel. A new engine adds a channel and nothing else
// in this package.
type Channel interface {
	// Engine is the ID of the engine.
	Engine() engine.ID
	// Feed is the release feed of the repository repo. A channel may keep a
	// feed of its own for the default repository.
	Feed(repo Repo) fetch.Feed
	// SourceOf is the ID of the source that repo belongs to, such as
	// "upstream".
	SourceOf(repo Repo) string
	// Sources are the sources that the channel knows, the default one first.
	// Each has the fixed repository that the source follows. An engine with one
	// source returns one entry.
	Sources() []Source
	// ChecksumSource is the source of the checksum of an archive of repo, as
	// the release list labels it: one of the apitypes.EngineChecksum values.
	// The label may claim less than the install later proves, never more. Where
	// the install could prove more, the label names the weaker source.
	ChecksumSource(repo Repo) string
	// ChecksumAssets are the files of a release that hold the checksums of
	// its archives, such as a manifest. A release that lacks one is never
	// installed. Empty means that Resolve finds the checksums elsewhere.
	ChecksumAssets(repo Repo) []string
	// SignatureAssets are the files of a release that carry a signature of a
	// key that Spork pins. Empty means that the engine has no pinned key, so
	// no release of it is verified.
	SignatureAssets(repo Repo) []string
	// ReleaseVersion returns the version of a release of repo, which is the
	// tag without its "v" prefix, whether the release is a pre-release, and
	// whether the release belongs to the channel at all. The version is a
	// path part of the install folder, so it must also pass ValidVersion.
	ReleaseVersion(repo Repo, r fetch.Release) (version string, prerelease, ok bool)
	// PickArchive returns the program archive of release r for platform. It
	// returns false when the release has none.
	PickArchive(repo Repo, r fetch.Release, platform string) (fetch.Asset, bool)
	// Resolve reads the release of version from repo and returns its archive
	// for platform, with Verified set when a pinned key checked it. From the
	// default repository a channel with a pinned key refuses a release that
	// the key does not check. An error that is a refusal has an InstallCode
	// method.
	Resolve(ctx context.Context, client *fetch.Client, repo Repo, version, platform string) (Archive, error)
	// CheckLayout checks the unpacked archive in dir and returns the root
	// of the copy in it.
	CheckLayout(dir, version, platform string) (string, error)
	// CheckComplete checks the copy at root after the extra archives are
	// unpacked beside the program. An error that has an InstallCode method
	// stops the install with that code. Nil means that nothing is missing.
	CheckComplete(root string) error
	// Libraries are the files that the copy needs beside its program and
	// that the archive lacks. Empty skips the step.
	Libraries() []string
	// LibrariesLicence is the address of the licence of the libraries that
	// an install from repo can download. Empty means that the pinned archive
	// of the platform gives it.
	LibrariesLicence(repo Repo, platform string) string
	// BinDir is the folder of the program of the copy at root.
	BinDir(root string) string
	// NeedsEnvironment says that the copy needs "uv sync --locked".
	NeedsEnvironment() bool
	// DoctorCommand is the engine's own check of the copy at root. The
	// check may test the port, which the caller chose free.
	DoctorCommand(root string, port int, environ []string) (Command, error)
	// Probe describes the copy at root as the adapter does.
	Probe(ctx context.Context, root string) (engine.Installation, error)
}

// Source is one source of an engine: its ID, such as "upstream", and the
// repository that it follows, in its canonical form. A channel sets both; no
// text that the owner typed becomes a Source.
type Source struct {
	ID, Repository string
}

// doctorFailureChannel lets a channel give a more specific install failure
// for a doctor result. The install captures the standard output of its check
// in RunResult.Stdout, and RunResult.Tail holds those lines too.
type doctorFailureChannel interface {
	doctorFailure(RunResult) error
}

// basaltChannel is the channel of Basalt.
type basaltChannel struct {
	spec     basalt.InstallSpec
	adapter  *basalt.Adapter
	platform string
}

// withPlatform returns a channel that uses the layout of platform. The
// installer attaches it without changing the Channel interface of other
// engines and their tests.
func (c basaltChannel) withPlatform(platform string) Channel {
	c.platform = platform
	return c
}

// NewBasaltChannel returns the channel of Basalt. The adapter probes the
// new copy at the end of an install.
func NewBasaltChannel(spec basalt.InstallSpec, adapter *basalt.Adapter) Channel {
	return basaltChannel{spec: spec, adapter: adapter}
}

// basaltSource is the ID of the one source of Basalt.
const basaltSource = "upstream"

// Engine returns engine.Basalt.
func (c basaltChannel) Engine() engine.ID { return engine.Basalt }

// Feed returns the feed of the spec for the default repository, and the feed
// of repo otherwise.
func (c basaltChannel) Feed(repo Repo) fetch.Feed {
	if repo.Default {
		return c.spec.Feed
	}
	return repo.Feed
}

// SourceOf returns the source of Basalt.
func (c basaltChannel) SourceOf(Repo) string { return basaltSource }

// Sources returns the one source of Basalt, which follows its default
// repository.
func (c basaltChannel) Sources() []Source {
	return []Source{{ID: basaltSource, Repository: basalt.ReleaseOwner + "/" + basalt.ReleaseRepo}}
}

// ChecksumSource returns the signed manifest for the default repository, which
// a pinned key signs, and the publisher's manifest for any other repository.
// The release list reads the same rule when it sets Verified.
func (c basaltChannel) ChecksumSource(repo Repo) string {
	if repo.Default && len(c.SignatureAssets(repo)) > 0 {
		return apitypes.EngineChecksumSigned
	}
	return apitypes.EngineChecksumPublisher
}

// ChecksumAssets returns the manifest.
func (c basaltChannel) ChecksumAssets(Repo) []string { return []string{basalt.ManifestName} }

// SignatureAssets returns the signature of the manifest.
func (c basaltChannel) SignatureAssets(Repo) []string { return []string{basalt.SignatureName} }

// ReleaseVersion returns the version of a Basalt release: three numbers with
// an optional suffix. A release that the publisher marked as a pre-release
// is one.
func (c basaltChannel) ReleaseVersion(_ Repo, r fetch.Release) (string, bool, bool) {
	version := strings.TrimPrefix(r.Tag, "v")
	if !isSemver(version) {
		return "", false, false
	}
	return version, r.Prerelease || strings.Contains(version, "-"), true
}

// PickArchive returns the asset with the name that the Basalt archive of the
// release has for platform.
func (c basaltChannel) PickArchive(repo Repo, r fetch.Release, platform string) (fetch.Asset, bool) {
	version, _, ok := c.ReleaseVersion(repo, r)
	if !ok {
		return fetch.Asset{}, false
	}
	name := basalt.ArchiveName(version, platform)
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return fetch.Asset{}, false
}

// Resolve reads the manifest of the release. From the default repository the
// signature must be valid; from another one a manifest without a valid
// signature counts as not verified.
func (c basaltChannel) Resolve(ctx context.Context, client *fetch.Client, repo Repo, version, platform string) (Archive, error) {
	spec := c.spec
	if !repo.Default {
		spec.Feed, spec.DownloadBase = repo.Feed, repo.DownloadBase
	}
	a, err := spec.ReadRelease(ctx, client, version, platform, repo.Default)
	if err != nil {
		return Archive{}, err
	}
	out := Archive{
		Version: a.Version, Tag: a.Tag, Commit: a.Commit, MinDriver: a.MinDriver,
		CUDAVersion: a.CUDAVersion,
		Name:        a.Name, URL: a.URL, Size: a.Size, SHA256: a.SHA256, Verified: a.Verified,
		Channel: c.SourceOf(repo),
	}
	out.ChecksumSource = apitypes.EngineChecksumPublisher
	if a.Verified {
		out.ChecksumSource = apitypes.EngineChecksumSigned
	}
	return out, nil
}

// CheckLayout checks the unpacked archive of Basalt in dir.
func (c basaltChannel) CheckLayout(dir, version, platform string) (string, error) {
	return basalt.CheckLayout(dir, version, platform)
}

// CheckComplete returns nil: a Basalt archive is complete as it is.
func (c basaltChannel) CheckComplete(string) error { return nil }

// Libraries returns the cuBLAS files that the archive lacks.
func (c basaltChannel) Libraries() []string {
	return basalt.InstallLibrariesForPlatform(c.platform)
}

// LibrariesLicence returns "": the pinned archive of the platform gives the
// licence.
func (c basaltChannel) LibrariesLicence(Repo, string) string { return "" }

// BinDir returns the bin folder of the copy at root.
func (c basaltChannel) BinDir(root string) string { return filepath.Join(root, "bin") }

// NeedsEnvironment returns true: Basalt keeps a Python environment.
func (c basaltChannel) NeedsEnvironment() bool { return true }

// DoctorCommand returns the doctor of the copy at root, with the port.
func (c basaltChannel) DoctorCommand(root string, port int, environ []string) (Command, error) {
	adapter := c.adapter
	if adapter == nil {
		adapter = basalt.New(basalt.Options{})
	}
	env, err := adapter.DoctorEnv(root, environ)
	if err != nil {
		return Command{}, err
	}
	return Command{
		Program: filepath.Join(root, "bin", basalt.ExecutableNameForPlatform(c.platform)),
		Args:    basalt.DoctorArgs(port),
		Dir:     root,
		Env:     env,
	}, nil
}

// doctorFailure maps a Linux cuBLAS failure in the doctor output to the
// install failure that tells the owner how to fix the system loader.
func (c basaltChannel) doctorFailure(res RunResult) error {
	if c.adapter == nil || !strings.HasPrefix(c.platform, "linux-") || res.ExitCode == 0 {
		return nil
	}
	exit := c.adapter.ExplainDoctor(res.ExitCode, res.Stdout, strings.Join(res.Tail, "\n"))
	if exit.Cause != basalt.CauseCublasMissing {
		return nil
	}
	// The text names the ways out on Linux. Spork sets the loader folder of a
	// copy, so the text does not say that Spork passes no loader variable.
	return fail(apitypes.InstallFailureCublasNotFound,
		"Basalt cannot load the cuBLAS libraries. If they come from the system, repair the cuBLAS package of CUDA 13 and run \"sudo ldconfig\". Or set engines.cublas_dir to a folder that holds libcublas.so.13 and libcublasLt.so.13, restart Spork, and install again.")
}

// Probe describes the copy at root as the Basalt adapter does.
func (c basaltChannel) Probe(ctx context.Context, root string) (engine.Installation, error) {
	return c.adapter.Probe(ctx, root)
}

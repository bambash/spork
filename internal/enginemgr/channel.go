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
	// Name is the plain file name of the archive, URL its address.
	Name, URL string
	Size      int64
	SHA256    string
	// Verified is true when a key that Spork pins signed the manifest that
	// names the archive.
	Verified bool
	// Channel is the source of the archive, such as "upstream". Empty means
	// "upstream".
	Channel string
	// ChecksumSource says where the SHA-256 of the archive comes from: one of
	// the apitypes.EngineChecksum values. An archive with no source is refused.
	ChecksumSource string
	// Extras are the archives of the same release. Each is downloaded with
	// its own SHA-256 and unpacked beside the program.
	Extras []ArchiveFile
}

// ArchiveFile is an archive that a release ships beside the archive of its
// program.
type ArchiveFile struct {
	Name, URL string
	Size      int64
	SHA256    string
}

// Source is one source of releases that a channel knows, such as the
// upstream project or a build of it.
type Source struct {
	ID, Repository string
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
	// Sources are the sources that the channel knows. A channel with one
	// source returns one.
	Sources() []Source
	// SourceOf is the ID of the source that repo belongs to, such as
	// "upstream".
	SourceOf(repo Repo) string
	// ChecksumAssets are the files of a release that hold the checksums of
	// its archives, such as a manifest. A release that lacks one is never
	// installed. Empty means that Resolve finds the checksums elsewhere.
	ChecksumAssets(repo Repo) []string
	// SignatureAssets are the files of a release that carry a signature of a
	// key that Spork pins. Empty means that the engine has no pinned key, so
	// no release of it is verified.
	SignatureAssets(repo Repo) []string
	// ChecksumSource says where the checksums of repo come from: one of the
	// apitypes.EngineChecksum values. Empty means that the channel states no
	// way to verify a file, and an install from repo is refused.
	ChecksumSource(repo Repo) string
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

// basaltChannel is the channel of Basalt.
type basaltChannel struct {
	spec    basalt.InstallSpec
	adapter *basalt.Adapter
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

// Sources returns the one source of Basalt, with the default repository.
func (c basaltChannel) Sources() []Source {
	def, _ := DefaultRepo(engine.Basalt)
	return []Source{{ID: basaltSource, Repository: def}}
}

// SourceOf returns the source of Basalt.
func (c basaltChannel) SourceOf(Repo) string { return basaltSource }

// ChecksumAssets returns the manifest.
func (c basaltChannel) ChecksumAssets(Repo) []string { return []string{basalt.ManifestName} }

// SignatureAssets returns the signature of the manifest.
func (c basaltChannel) SignatureAssets(Repo) []string { return []string{basalt.SignatureName} }

// ChecksumSource returns the signed manifest from the default repository, and
// the manifest of the publisher from another one.
func (c basaltChannel) ChecksumSource(repo Repo) string {
	if repo.Default {
		return apitypes.EngineChecksumSigned
	}
	return apitypes.EngineChecksumPublisher
}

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
		Name: a.Name, URL: a.URL, Size: a.Size, SHA256: a.SHA256, Verified: a.Verified,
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
func (c basaltChannel) Libraries() []string { return basalt.InstallLibraries() }

// LibrariesLicence returns "": the pinned archive of the platform gives the
// licence.
func (c basaltChannel) LibrariesLicence(Repo, string) string { return "" }

// BinDir returns the bin folder of the copy at root.
func (c basaltChannel) BinDir(root string) string { return filepath.Join(root, "bin") }

// NeedsEnvironment returns true: Basalt keeps a Python environment.
func (c basaltChannel) NeedsEnvironment() bool { return true }

// DoctorCommand returns the doctor of the copy at root, with the port.
func (c basaltChannel) DoctorCommand(root string, port int, environ []string) (Command, error) {
	env, err := basalt.DoctorEnv(environ)
	if err != nil {
		return Command{}, err
	}
	return Command{
		Program: filepath.Join(root, "bin", basalt.ExecutableName),
		Args:    basalt.DoctorArgs(port),
		Dir:     root,
		Env:     env,
	}, nil
}

// Probe describes the copy at root as the Basalt adapter does.
func (c basaltChannel) Probe(ctx context.Context, root string) (engine.Installation, error) {
	return c.adapter.Probe(ctx, root)
}

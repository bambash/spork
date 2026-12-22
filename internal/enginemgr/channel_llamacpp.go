package enginemgr

import (
	"context"
	"path/filepath"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/fetch"
)

// llamaCppChannel is the channel of llama.cpp. Its source follows the
// repository of the engine: upstream, or Unsloth for the owner unslothai.
type llamaCppChannel struct {
	adapter *llamacpp.Adapter
}

// NewLlamaCppChannel returns the channel of llama.cpp. The adapter probes the
// new copy at the end of an install.
func NewLlamaCppChannel(adapter *llamacpp.Adapter) Channel {
	return llamaCppChannel{adapter: adapter}
}

// Engine returns engine.LlamaCpp.
func (c llamaCppChannel) Engine() engine.ID { return engine.LlamaCpp }

// CoversPlatform reports true for Windows on Arm only: the install rules cover
// no other archive.
func (c llamaCppChannel) CoversPlatform(platform string) bool { return platform == llamacpp.Platform }

var _ PlatformChannel = llamaCppChannel{}

// Feed returns the feed of the repository. The source has no feed of its own.
func (c llamaCppChannel) Feed(repo Repo) fetch.Feed { return repo.Feed }

// SourceOf returns the source of the repository: "unsloth" or "upstream".
func (c llamaCppChannel) SourceOf(repo Repo) string { return llamacpp.SourceFor(repo.Name) }

// Sources returns the upstream source, which follows the default repository,
// and the Unsloth source. The upstream source comes first.
func (c llamaCppChannel) Sources() []Source {
	upstream, _ := DefaultRepo(engine.LlamaCpp)
	return []Source{
		{ID: llamacpp.ChannelUpstream, Repository: upstream},
		{ID: llamacpp.ChannelUnsloth, Repository: llamacpp.UnslothRepo},
	}
}

// ChecksumSource returns the publisher's checksum file for the Unsloth source,
// and the digest of the release feed for upstream. The forge computed that
// digest; the publisher signs nothing.
func (c llamaCppChannel) ChecksumSource(repo Repo) string {
	if c.SourceOf(repo) == llamacpp.ChannelUnsloth {
		return apitypes.EngineChecksumPublisher
	}
	return apitypes.EngineChecksumForge
}

// ChecksumAssets returns the checksum file of an Unsloth release. Upstream has
// none: its checksums are the digests of the release feed.
func (c llamaCppChannel) ChecksumAssets(repo Repo) []string {
	if c.SourceOf(repo) == llamacpp.ChannelUnsloth {
		return []string{llamacpp.UnslothChecksumFile}
	}
	return nil
}

// SignatureAssets returns nil: no key that Spork pins signs a llama.cpp release.
func (c llamaCppChannel) SignatureAssets(Repo) []string { return nil }

// ReleaseVersion returns the version of a release of the source. The
// publisher's pre-release mark is ignored for upstream, and counts for Unsloth.
//
// An upstream release whose program or runtime archive has no digest is not
// offered: the install would refuse it, so "newest" must not pick it. Install
// calls this with a release that has no assets, so that a tag still names a
// version and the install refuses the release at the release step with
// checksum_missing.
func (c llamaCppChannel) ReleaseVersion(repo Repo, r fetch.Release) (string, bool, bool) {
	source := c.SourceOf(repo)
	version, prerelease, ok := llamacpp.ReleaseVersion(source, r.Tag, r.Prerelease)
	if !ok {
		return "", false, false
	}
	if source == llamacpp.ChannelUpstream && len(r.Assets) > 0 && !upstreamDigested(r) {
		return "", false, false
	}
	return version, prerelease, true
}

// upstreamDigested reports whether the archives that the install of an
// upstream release takes have a digest in the feed. A release whose archives
// cannot be picked is not refused here: it stays listed with no archive.
func upstreamDigested(r fetch.Release) bool {
	program, runtime, err := llamacpp.PickAssets(llamacpp.ChannelUpstream, r.Assets, r.Tag, llamacpp.Platform)
	if err != nil {
		return true
	}
	return program.SHA256.Has() && (runtime == nil || runtime.SHA256.Has())
}

// PickArchive returns the program archive of a release for the platform. Its
// size is the size of everything the install downloads: the program archive and
// the runtime archive of upstream.
func (c llamaCppChannel) PickArchive(repo Repo, r fetch.Release, platform string) (fetch.Asset, bool) {
	if _, _, ok := c.ReleaseVersion(repo, r); !ok {
		return fetch.Asset{}, false
	}
	program, runtime, err := llamacpp.PickAssets(c.SourceOf(repo), r.Assets, r.Tag, platform)
	if err != nil {
		return fetch.Asset{}, false
	}
	if runtime != nil {
		program.Size += runtime.Size
	}
	return program, true
}

// Resolve finds the release of version in the feed of repo and checks it. A
// release that the feed does not hold in its first page is not found. The
// match is by tag, so a release that the list leaves out is still checked, and
// the check refuses it with its own code.
func (c llamaCppChannel) Resolve(ctx context.Context, client *fetch.Client, repo Repo, version, platform string) (Archive, error) {
	res, err := client.Releases(ctx, repo.Feed)
	if err != nil && len(res.Releases) == 0 {
		return Archive{}, fail(apitypes.InstallFailureManifestUnreadable,
			"Spork could not read the releases of %s: %v", repo.Name, err)
	}
	var rel fetch.Release
	found := false
	for _, r := range res.Releases {
		if v, _, ok := llamacpp.ReleaseVersion(c.SourceOf(repo), r.Tag, r.Prerelease); ok && v == version {
			rel, found = r, true
			break
		}
	}
	if !found {
		return Archive{}, fail(apitypes.InstallFailureReleaseNotFound,
			"The repository %s has no llama.cpp release %s in its first page of releases, so Spork cannot install it.", repo.Name, version)
	}
	f, err := llamacpp.ReadFiles(ctx, client, c.SourceOf(repo), repo.Name, rel, platform)
	if err != nil {
		return Archive{}, err
	}
	out := Archive{
		Version: f.Version, Tag: f.Tag, Commit: f.Commit,
		Name: f.Program.Name, URL: f.Program.URL, Size: f.Program.Size, SHA256: f.ProgramSHA256,
		Channel: c.SourceOf(repo), ChecksumSource: f.Checksum,
	}
	if f.Runtime != nil {
		out.Extras = []ArchiveFile{{Name: f.Runtime.Name, URL: f.Runtime.URL, Size: f.Runtime.Size, SHA256: f.RuntimeSHA256}}
	}
	return out, nil
}

// CheckLayout checks the unpacked program archive in dir.
func (c llamaCppChannel) CheckLayout(dir, _, _ string) (string, error) {
	return llamacpp.CheckLayout(dir)
}

// CheckComplete checks that the CUDA backend and its runtime sit beside the
// program.
func (c llamaCppChannel) CheckComplete(root string) error {
	return llamacpp.CheckComplete(root)
}

// Libraries returns nil: the archives carry every file the copy needs.
func (c llamaCppChannel) Libraries() []string { return nil }

// LibrariesLicence returns NVIDIA's licence for upstream on the platform that the
// rules cover, because the upstream runtime archive carries NVIDIA's libraries.
// Unsloth downloads no runtime archive, so it names no licence here.
func (c llamaCppChannel) LibrariesLicence(repo Repo, platform string) string {
	if platform != llamacpp.Platform || c.SourceOf(repo) != llamacpp.ChannelUpstream {
		return ""
	}
	return nvidiaLicence
}

// BinDir returns the root: the program sits at the root of the copy.
func (c llamaCppChannel) BinDir(root string) string { return root }

// NeedsEnvironment returns false: llama.cpp keeps no Python environment.
func (c llamaCppChannel) NeedsEnvironment() bool { return false }

// DoctorCommand returns llama-server.exe --version in the root. The port is not
// used: the check starts no server.
func (c llamaCppChannel) DoctorCommand(root string, _ int, environ []string) (Command, error) {
	env, err := llamacpp.VersionEnv(environ)
	if err != nil {
		return Command{}, err
	}
	return Command{
		Program: filepath.Join(root, llamacpp.ExecutableName),
		Args:    llamacpp.VersionArgs(),
		Dir:     root,
		Env:     env,
	}, nil
}

// Probe describes the copy at root as the adapter does.
func (c llamaCppChannel) Probe(ctx context.Context, root string) (engine.Installation, error) {
	return c.adapter.Probe(ctx, root)
}

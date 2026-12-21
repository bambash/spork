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

// Feed returns the feed of the repository. The source has no feed of its own.
func (c llamaCppChannel) Feed(repo Repo) fetch.Feed { return repo.Feed }

// SourceOf returns the source of the repository: "unsloth" or "upstream".
func (c llamaCppChannel) SourceOf(repo Repo) string { return llamacpp.SourceFor(repo.Name) }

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
func (c llamaCppChannel) ReleaseVersion(repo Repo, r fetch.Release) (string, bool, bool) {
	return llamacpp.ReleaseVersion(c.SourceOf(repo), r.Tag, r.Prerelease)
}

// PickArchive returns the program archive of a release for the platform.
func (c llamaCppChannel) PickArchive(repo Repo, r fetch.Release, platform string) (fetch.Asset, bool) {
	if _, _, ok := c.ReleaseVersion(repo, r); !ok {
		return fetch.Asset{}, false
	}
	program, _, err := llamacpp.PickAssets(c.SourceOf(repo), r.Assets, r.Tag, platform)
	return program, err == nil
}

// Resolve finds the release of version in the feed of repo and checks it. A
// release that the feed does not hold in its first page is not found.
func (c llamaCppChannel) Resolve(ctx context.Context, client *fetch.Client, repo Repo, version, platform string) (Archive, error) {
	res, err := client.Releases(ctx, repo.Feed)
	if err != nil && len(res.Releases) == 0 {
		return Archive{}, fail(apitypes.InstallFailureManifestUnreadable,
			"Spork could not read the releases of %s: %v", repo.Name, err)
	}
	var rel fetch.Release
	found := false
	for _, r := range res.Releases {
		if v, _, ok := c.ReleaseVersion(repo, r); ok && v == version {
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

// LibrariesLicence returns NVIDIA's licence on the platform that the rules cover.
func (c llamaCppChannel) LibrariesLicence(_ Repo, platform string) string {
	if platform != llamacpp.Platform {
		return ""
	}
	return llamacpp.LicenceURL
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

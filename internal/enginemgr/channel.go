package enginemgr

import (
	"context"
	"path/filepath"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
)

// Archive is the archive of one release for one platform, as the verified
// manifest of the release names it.
type Archive struct {
	Version, Tag, Commit string
	// MinDriver is the oldest NVIDIA driver branch that the manifest names,
	// or 0.
	MinDriver int
	// Name is the plain file name of the archive, URL its address.
	Name, URL string
	Size      int64
	SHA256    string
	// Verified is true when a key that Spork pins signed the manifest that
	// names the archive.
	Verified bool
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
	// ChecksumAssets are the files of a release that hold the checksums of
	// its archives, such as a manifest. A release that lacks one is never
	// installed. Empty means that Resolve finds the checksums elsewhere.
	ChecksumAssets() []string
	// SignatureAssets are the files of a release that carry a signature of a
	// key that Spork pins. Empty means that the engine has no pinned key, so
	// no release of it is verified.
	SignatureAssets() []string
	// ArchiveName is the file name of the archive of a version for a
	// platform.
	ArchiveName(version, platform string) string
	// Resolve reads the release of version from repo and returns its archive
	// for platform, with Verified set when a pinned key checked it. From the
	// default repository a channel with a pinned key refuses a release that
	// the key does not check. An error that is a refusal has an InstallCode
	// method.
	Resolve(ctx context.Context, client *fetch.Client, repo Repo, version, platform string) (Archive, error)
	// CheckLayout checks the unpacked archive in dir and returns the root
	// of the copy in it.
	CheckLayout(dir, version, platform string) (string, error)
	// Libraries are the files that the copy needs beside its program and
	// that the archive lacks. Empty skips the step.
	Libraries() []string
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

// ChecksumAssets returns the manifest.
func (c basaltChannel) ChecksumAssets() []string { return []string{basalt.ManifestName} }

// SignatureAssets returns the signature of the manifest.
func (c basaltChannel) SignatureAssets() []string { return []string{basalt.SignatureName} }

// ArchiveName returns the file name of the archive of Basalt.
func (c basaltChannel) ArchiveName(version, platform string) string {
	return basalt.ArchiveName(version, platform)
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
	return Archive{
		Version: a.Version, Tag: a.Tag, Commit: a.Commit, MinDriver: a.MinDriver,
		Name: a.Name, URL: a.URL, Size: a.Size, SHA256: a.SHA256, Verified: a.Verified,
	}, nil
}

// CheckLayout checks the unpacked archive of Basalt in dir.
func (c basaltChannel) CheckLayout(dir, version, platform string) (string, error) {
	return basalt.CheckLayout(dir, version, platform)
}

// Libraries returns the cuBLAS files that the archive lacks.
func (c basaltChannel) Libraries() []string { return basalt.InstallLibraries() }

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

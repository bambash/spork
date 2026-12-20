package enginemgr

import (
	"context"
	"path/filepath"

	"spork/internal/engine"
	"spork/internal/engine/basalt"
	"spork/internal/fetch"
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
}

// Channel is what an install job needs to know of one engine: where its
// releases are, how to check a release, and how its copy is laid out. The
// knowledge is the adapter's; this interface keeps the job the same for
// every engine.
type Channel interface {
	// Engine is the ID of the engine.
	Engine() engine.ID
	// Feed is the release feed of the engine.
	Feed() fetch.Feed
	// ManifestAssets are the files that a release needs for an install,
	// such as the manifest and its signature.
	ManifestAssets() []string
	// ArchiveName is the file name of the archive of a version for a
	// platform.
	ArchiveName(version, platform string) string
	// Resolve reads and verifies the manifest of the release of version
	// and returns its archive for platform. An error that is a refusal has
	// an InstallCode method.
	Resolve(ctx context.Context, client *fetch.Client, version, platform string) (Archive, error)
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

// Feed returns the release feed of Basalt.
func (c basaltChannel) Feed() fetch.Feed { return c.spec.Feed }

// ManifestAssets returns the manifest and its signature.
func (c basaltChannel) ManifestAssets() []string {
	return []string{basalt.ManifestName, basalt.SignatureName}
}

// ArchiveName returns the file name of the archive of Basalt.
func (c basaltChannel) ArchiveName(version, platform string) string {
	return basalt.ArchiveName(version, platform)
}

// Resolve reads and verifies the signed manifest of the release.
func (c basaltChannel) Resolve(ctx context.Context, client *fetch.Client, version, platform string) (Archive, error) {
	a, err := c.spec.ReadManifest(ctx, client, version, platform)
	if err != nil {
		return Archive{}, err
	}
	return Archive{
		Version: a.Version, Tag: a.Tag, Commit: a.Commit, MinDriver: a.MinDriver,
		Name: a.Name, URL: a.URL, Size: a.Size, SHA256: a.SHA256,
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

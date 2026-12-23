package enginemgr

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/machine"
)

// loaderChannel is the optional part of a channel whose engine finds its
// libraries through the loader of the system, and not beside its program.
type loaderChannel interface {
	// loaderLibraries returns the names of the libraries, and the folder in
	// the copy that Spork puts them into. No names means that the platform has
	// no such rule.
	loaderLibraries() (names []string, folder string)
	// ownFolder reports whether the person named a folder for them, and why
	// Spork does not use it.
	ownFolder() (set bool, err error)
}

// ldCachePath is the loader cache of glibc. An install reads it to see
// whether the system has the libraries.
const ldCachePath = "/etc/ld.so.cache"

// maxLoaderCacheBytes bounds the read of the loader cache. A real cache is a
// few hundred kilobytes.
const maxLoaderCacheBytes = 16 << 20

// loaderLibraries returns the cuBLAS files that the loader of Linux must find,
// and the folder of the copy that holds them. Only Linux has the rule.
func (c basaltChannel) loaderLibraries() ([]string, string) {
	if !isLinuxPlatform(c.platform) {
		return nil, ""
	}
	return basalt.LoaderLibraries(), basalt.CublasFolder
}

// ownFolder reports whether engines.cublas_dir applies, and whether Spork can
// use its folder.
func (c basaltChannel) ownFolder() (bool, error) {
	if c.adapter == nil || !c.adapter.HasCublasDir() {
		return false, nil
	}
	return true, c.adapter.CheckCublasDir()
}

// isLinuxPlatform reports whether a release platform is a Linux one.
func isLinuxPlatform(platform string) bool {
	return strings.HasPrefix(platform, "linux-")
}

// goarchOf returns the Go name of the processor of a Linux platform, or ""
// for a platform that Spork knows no processor of.
func goarchOf(platform string) string {
	switch platform {
	case "linux-x64":
		return "amd64"
	case "linux-arm64":
		return "arm64"
	}
	return ""
}

// systemHasLibraries is the real reader of the loader cache. Each name must
// have one path in the cache of the processor of platform that is a regular
// file, with its links followed. Any error reads as false, so the install
// downloads the libraries rather than trust a cache that it cannot read.
func systemHasLibraries(platform string, names []string) bool {
	return systemHasLibrariesIn(ldCachePath, platform, names)
}

// systemHasLibrariesIn is systemHasLibraries for the loader cache at path.
func systemHasLibrariesIn(path, platform string, names []string) bool {
	goarch := goarchOf(platform)
	if goarch == "" {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	cache, err := io.ReadAll(io.LimitReader(f, maxLoaderCacheBytes+1))
	if err != nil || len(cache) > maxLoaderCacheBytes {
		return false
	}
	libs, err := machine.LoaderLibraries(cache, goarch)
	if err != nil {
		return false
	}
	for _, name := range names {
		if !anyRegularFile(libs[name]) {
			return false
		}
	}
	return true
}

// anyRegularFile reports whether one of the paths is a regular file, after its
// links are followed.
func anyRegularFile(paths []string) bool {
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// pinnedFiles reports whether dir holds each file of the pin as a regular
// file of the pinned size, whose SHA-256 is the pinned one. The hash is read
// from the disk now, so a file that changed since its install is not lent. A
// file that cannot be read is not lent either. The caller checks ctx.
func pinnedFiles(ctx context.Context, dir string, files []LibraryFile) bool {
	for _, f := range files {
		path := filepath.Join(dir, f.Name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
			return false
		}
		sum, err := fetch.HashFile(ctx, path)
		if err != nil || sum != f.SHA256 {
			return false
		}
	}
	return true
}

// lendLibraries puts the files of the pin into dir from a copy of Basalt that
// Spork installed, and reports the files it put there and the folder it took
// them from. A file is linked, and copied when the link fails. Nothing is lent
// unless every file of the pin is there with the pinned size and SHA-256. The
// result is empty when no copy has them.
func (w *work) lendLibraries(ctx context.Context, pin LibraryPin, dir string) ([]LibraryCopy, string, error) {
	records, defaultID := w.in.host.Copies(w.ch.Engine())
	for _, r := range sourceOrder(records, defaultID) {
		if r.Managed == nil || !filepath.IsAbs(r.Root) {
			continue
		}
		src := filepath.Join(r.Root, basalt.CublasFolder)
		if !pinnedFiles(ctx, src, pin.Files) {
			if ctx.Err() != nil {
				return nil, "", ctx.Err()
			}
			continue
		}
		copied := make([]LibraryCopy, 0, len(pin.Files))
		for _, f := range pin.Files {
			from, to := filepath.Join(src, f.Name), filepath.Join(dir, f.Name)
			if err := os.Link(from, to); err != nil {
				sum, cerr := copyFile(ctx, from, to, f.Size)
				if cerr != nil {
					if ctx.Err() != nil {
						return nil, "", ctx.Err()
					}
					return nil, "", fail(apitypes.InstallFailureLibraryCopy, "Spork could not copy %s from another copy of Basalt: %v", f.Name, cerr)
				}
				if sum != f.SHA256 {
					return nil, "", fail(apitypes.InstallFailureLibraryCopy, "%s from another copy of Basalt changed while Spork copied it.", f.Name)
				}
			}
			copied = append(copied, LibraryCopy{Name: f.Name, SHA256: f.SHA256})
		}
		return copied, src, nil
	}
	return nil, "", nil
}

// hasPinnedLibraries reports whether an install of the channel can download
// its libraries from the pin of the platform. A channel that names libraries
// beside its program can, and so can a loader channel whose libraries the
// person does not name a folder for.
func hasPinnedLibraries(ch Channel) bool {
	if lc, ok := ch.(loaderChannel); ok {
		if names, _ := lc.loaderLibraries(); len(names) > 0 {
			set, _ := lc.ownFolder()
			return !set
		}
	}
	return len(ch.Libraries()) > 0
}

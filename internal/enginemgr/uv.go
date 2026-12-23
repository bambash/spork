package enginemgr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/store"
)

// UVPin names one archive of uv that this Spork trusts.
type UVPin struct {
	Version string
	URL     string
	Size    int64
	SHA256  string
	// Exe is the file name of the program in the archive.
	Exe string
	// Dir is one plain folder name at the top of the archive. Empty means
	// that the program is at the top of the archive.
	Dir string
	// Format is "zip" or "tar.gz". Empty means zip for older pins.
	Format string
}

func (p UVPin) archiveFormat() string {
	if p.Format == "tar.gz" || (p.Format == "" && strings.HasSuffix(p.URL, ".tar.gz")) {
		return "tar.gz"
	}
	return "zip"
}

func (p UVPin) archiveSuffix() string {
	if p.archiveFormat() == "tar.gz" {
		return ".tar.gz"
	}
	return ".zip"
}

func (p UVPin) programPath(root string) string {
	return filepath.Join(root, p.Dir, p.Exe)
}

// DefaultUVPins returns the uv archives of this Spork by platform. On a
// platform without a pin the uv step fails with uv_not_pinned.
func DefaultUVPins() map[string]UVPin {
	return map[string]UVPin{
		"windows-arm64": {
			Version: "0.14.0",
			URL:     "https://github.com/astral-sh/uv/releases/download/0.14.0/uv-aarch64-pc-windows-msvc.zip",
			Size:    16_033_577,
			SHA256:  "8499027486706f43a068b484e8ff22cc2eafe84d9207da46de848832544ff404",
			Exe:     "uv.exe",
			Format:  "zip",
		},
		"linux-x64": {
			Version: "0.14.0",
			URL:     "https://github.com/astral-sh/uv/releases/download/0.14.0/uv-x86_64-unknown-linux-gnu.tar.gz",
			Size:    17_300_110,
			SHA256:  "5ef099434875a9c9178db4c6d058b829f9b0619aaf9258ee38dec848acc216b9",
			Exe:     "uv",
			Dir:     "uv-x86_64-unknown-linux-gnu",
			Format:  "tar.gz",
		},
		"linux-arm64": {
			Version: "0.14.0",
			URL:     "https://github.com/astral-sh/uv/releases/download/0.14.0/uv-aarch64-unknown-linux-gnu.tar.gz",
			Size:    16_372_297,
			SHA256:  "8c02faed8eca1fba99194a9ee56c4795ff78d894bb28559cc2898257d7a88fef",
			Exe:     "uv",
			Dir:     "uv-aarch64-unknown-linux-gnu",
			Format:  "tar.gz",
		},
	}
}

// uvRecordName is the file beside a kept uv that holds the hash of its
// program, so a changed program is found before it runs.
const uvRecordName = "spork-uv.json"

const (
	// uvDownloadPrefix begins the name of the download of uv in tools\uv,
	// followed by the version and the archive suffix.
	uvDownloadPrefix = ".download-"
	// uvUnpackPrefix begins the name of the unpack folder of uv in tools\uv,
	// followed by the version.
	uvUnpackPrefix = ".unpack-"
)

type uvRecord struct {
	Version       string `json:"version"`
	ArchiveSHA256 string `json:"archive_sha256"`
	ExeSHA256     string `json:"exe_sha256"`
}

// uvLimits bounds the unpack of the uv archive.
var uvLimits = fetch.Limits{MaxTotalBytes: 512 << 20, MaxFileBytes: 256 << 20, MaxEntries: 100}

// ensureUV returns the program of the pinned uv of the platform in
// tools\uv\<version>. It downloads and unpacks the pinned archive when the
// program is missing or its hash is not the one that Spork recorded. It
// never uses a uv from the search path. One call runs at a time.
func (in *Installer) ensureUV(ctx context.Context, progress func(done, total int64)) (exe, version string, err error) {
	in.uvMu.Lock()
	defer in.uvMu.Unlock()
	pin, ok := in.uvPins[in.platform]
	if !ok {
		return "", "", fail(apitypes.InstallFailureUVNotPinned, "This Spork has no pinned uv for %s, so it cannot make the Python environment.", in.platform)
	}
	if !isSemver(pin.Version) || plainArchiveName(pin.Exe) != "" ||
		(pin.Dir != "" && plainArchiveName(pin.Dir) != "") ||
		(pin.Format != "" && pin.Format != "zip" && pin.Format != "tar.gz") {
		return "", "", fail(apitypes.InstallFailureUVNotPinned, "The pinned uv for %s is not valid.", in.platform)
	}
	root := filepath.Join(in.layout.ToolsDir(), "uv")
	// A failed or cancelled step leaves no download or unpack behind, unless
	// another process holds its lock.
	defer func() {
		if err != nil {
			if rmErr := removeUVLeftovers(root, pin.Version); errors.Is(rmErr, errLockNotTaken) {
				in.log.Warn("a lock file of a uv download is held or could not be taken, so its files stay", "version", pin.Version)
			} else if rmErr != nil {
				in.log.Warn("the files of a uv step that did not end stay", "version", pin.Version, "cause", cause(rmErr))
			}
		}
	}()
	dir := filepath.Join(root, pin.Version)
	exe = pin.programPath(dir)
	var rec uvRecord
	if err := store.ReadJSON(filepath.Join(dir, uvRecordName), &rec); err == nil &&
		rec.Version == pin.Version && rec.ArchiveSHA256 == pin.SHA256 {
		if sum, err := fetch.HashFile(ctx, exe); err == nil && sum == rec.ExeSHA256 {
			return exe, pin.Version, nil
		}
	}
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	// Missing, or not the program that Spork kept: get it again.
	if err := removeAllRetry(dir); err != nil {
		return "", "", fmt.Errorf("remove the old uv: %w", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", "", fmt.Errorf("make the uv folder: %w", err)
	}
	archivePath := filepath.Join(root, uvDownloadPrefix+pin.Version+pin.archiveSuffix())
	if _, err := in.fetch.Download(ctx, fetch.DownloadRequest{
		URL: pin.URL, Dest: archivePath, Size: pin.Size, SHA256: pin.SHA256, Progress: progress,
	}); err != nil {
		var hash *fetch.HashMismatchError
		var size *fetch.SizeMismatchError
		var large *fetch.TooLargeError
		switch {
		case ctx.Err() != nil:
			return "", "", ctx.Err()
		case errors.As(err, &hash), errors.As(err, &size), errors.As(err, &large):
			return "", "", fail(apitypes.InstallFailureUVVerify, "The uv archive does not have the pinned size and SHA-256: %v", err)
		default:
			return "", "", fail(apitypes.InstallFailureUVDownload, "Spork could not download uv %s: %v", pin.Version, err)
		}
	}
	defer os.Remove(archivePath)
	unpack := filepath.Join(root, uvUnpackPrefix+pin.Version)
	if err := removeAllRetry(unpack); err != nil {
		return "", "", fmt.Errorf("remove an old unpack of uv: %w", err)
	}
	var extractErr error
	if pin.archiveFormat() == "tar.gz" {
		extractErr = in.fetch.ExtractTarGz(ctx, archivePath, unpack, uvLimits)
	} else {
		extractErr = in.fetch.ExtractZip(ctx, archivePath, unpack, uvLimits)
	}
	if extractErr != nil {
		return "", "", fail(apitypes.InstallFailureUVVerify, "Spork could not unpack uv %s: %v", pin.Version, extractErr)
	}
	sum, err := fetch.HashFile(ctx, pin.programPath(unpack))
	if err != nil {
		_ = removeAllRetry(unpack)
		return "", "", fail(apitypes.InstallFailureUVVerify, "The uv archive holds no %s.", filepath.Join(pin.Dir, pin.Exe))
	}
	if err := store.WriteJSON(filepath.Join(unpack, uvRecordName),
		uvRecord{Version: pin.Version, ArchiveSHA256: pin.SHA256, ExeSHA256: sum}, 0o600); err != nil {
		_ = removeAllRetry(unpack)
		return "", "", fmt.Errorf("record the hash of uv: %w", err)
	}
	if err := os.Rename(unpack, dir); err != nil {
		_ = removeAllRetry(unpack)
		return "", "", fmt.Errorf("keep uv in %s: %w", dir, err)
	}
	return exe, pin.Version, nil
}

// uvPaths returns the paths in root of the download and the unpack of uv of a
// version: the zip, its part and state files, and the unpack folder. locks are
// the lock files of package fetch that guard them.
func uvPaths(root, version string) (data, locks []string) {
	unpack := filepath.Join(root, uvUnpackPrefix+version)
	for _, suffix := range []string{".zip", ".tar.gz"} {
		archive := filepath.Join(root, uvDownloadPrefix+version+suffix)
		data = append(data, archive, archive+".part", archive+".part.json")
		locks = append(locks, archive+downloadLockSuffix)
	}
	data = append(data, unpack)
	locks = append(locks, unpack+unpackLockSuffix)
	return data, locks
}

// removeUVLeftovers removes the download of uv of a version, its part files,
// its unpack folder and their lock files. It holds the locks of the download
// and of the unpack while it removes, so no download or unpack of the version
// starts in between in any process. When another holder has a lock, it
// removes nothing and returns an error that wraps errLockNotTaken. A root
// that is gone holds nothing.
func removeUVLeftovers(root, version string) error {
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	data, locks := uvPaths(root, version)
	release, err := holdLocks(locks)
	if err != nil {
		return fmt.Errorf("remove the files of uv %s: %w", version, err)
	}
	var errs []error
	for _, p := range data {
		if err := removeAllRetry(p); err != nil {
			errs = append(errs, err)
		}
	}
	if err := release(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// uvLeftoverVersion returns the version that the name of an entry in tools\uv
// carries: a download, its part, state or lock file, an unpack folder, or the
// lock file of an unpack. dir says that the entry is a folder. ok is false for
// any other name, and for a version that is not three numbers.
func uvLeftoverVersion(name string, dir bool) (version string, ok bool) {
	if rest, found := strings.CutPrefix(name, uvDownloadPrefix); found && !dir {
		// The longest suffix first: a pre-release version can itself end in
		// an archive suffix.
		for _, suffix := range []string{
			".tar.gz" + downloadLockSuffix, ".tar.gz.part.json", ".tar.gz.part", ".tar.gz",
			".zip" + downloadLockSuffix, ".zip.part.json", ".zip.part", ".zip",
		} {
			if v, cut := strings.CutSuffix(rest, suffix); cut {
				return v, isSemver(v)
			}
		}
		return "", false
	}
	if rest, found := strings.CutPrefix(name, uvUnpackPrefix); found {
		if !dir {
			var cut bool
			if rest, cut = strings.CutSuffix(rest, unpackLockSuffix); !cut {
				return "", false
			}
		}
		return rest, isSemver(rest)
	}
	return "", false
}

// uvLeftovers reads root, the uv folder, and returns each version that a name
// of a download or an unpack carries, once and sorted. other are the paths of
// the entries whose name begins as a download or an unpack and carries no
// valid version. A root that is gone holds nothing.
func uvLeftovers(root string) (versions, other []string, err error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read the uv folder: %w", err)
	}
	for _, e := range entries {
		name := e.Name()
		if v, ok := uvLeftoverVersion(name, e.IsDir()); ok {
			if !slices.Contains(versions, v) {
				versions = append(versions, v)
			}
			continue
		}
		if strings.HasPrefix(name, uvDownloadPrefix) || strings.HasPrefix(name, uvUnpackPrefix) {
			other = append(other, filepath.Join(root, name))
		}
	}
	slices.Sort(versions)
	return versions, other, nil
}

// uvEnv returns the environment of "uv sync". It keeps the system variables
// and the proxy settings, and nothing else of Spork's environment: no
// token and no setting of another tool. uv keeps its cache in the cache
// folder of the home, installs a Python only into tools\python, uses only
// such a managed Python (never the system Python), and reads no config file
// of the user.
func uvEnv(environ []string, layout config.Layout) ([]string, error) {
	return engine.BuildEnv(environ, engine.EnvSpec{
		Inherit: engine.InstallInheritedNames(),
		Refuse:  []string{"UV_*", "VIRTUAL_ENV", "CONDA_*"},
		Set: map[string]string{
			"UV_CACHE_DIR":          filepath.Join(layout.CacheDir(), "uv"),
			"UV_PYTHON_INSTALL_DIR": filepath.Join(layout.ToolsDir(), "python"),
			"UV_PYTHON_PREFERENCE":  "only-managed",
			"UV_NO_PROGRESS":        "1",
			"UV_NO_CONFIG":          "1",
			"NO_COLOR":              "1",
		},
	})
}

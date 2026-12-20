package enginemgr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
	// Exe is the file name of the program at the top of the archive.
	Exe string
}

// DefaultUVPins returns the uv archives of this Spork by platform. Only
// Windows on Arm is pinned now. On another platform the uv step fails with
// uv_not_pinned.
func DefaultUVPins() map[string]UVPin {
	return map[string]UVPin{
		"windows-arm64": {
			Version: "0.14.0",
			URL:     "https://github.com/astral-sh/uv/releases/download/0.14.0/uv-aarch64-pc-windows-msvc.zip",
			Size:    16_033_577,
			SHA256:  "8499027486706f43a068b484e8ff22cc2eafe84d9207da46de848832544ff404",
			Exe:     "uv.exe",
		},
	}
}

// uvRecordName is the file beside a kept uv that holds the hash of its
// program, so a changed program is found before it runs.
const uvRecordName = "spork-uv.json"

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
	if !ValidVersion(pin.Version) || pin.Exe == "" || filepath.Base(pin.Exe) != pin.Exe {
		return "", "", fail(apitypes.InstallFailureUVNotPinned, "The pinned uv for %s is not valid.", in.platform)
	}
	root := filepath.Join(in.layout.ToolsDir(), "uv")
	// A failed or cancelled step leaves no download or unpack behind.
	defer func() {
		if err != nil {
			removeUVLeftovers(root, pin.Version)
		}
	}()
	dir := filepath.Join(root, pin.Version)
	exe = filepath.Join(dir, pin.Exe)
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
	zipPath := filepath.Join(root, ".download-"+pin.Version+".zip")
	if _, err := in.fetch.Download(ctx, fetch.DownloadRequest{
		URL: pin.URL, Dest: zipPath, Size: pin.Size, SHA256: pin.SHA256, Progress: progress,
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
	defer os.Remove(zipPath)
	unpack := filepath.Join(root, ".unpack-"+pin.Version)
	if err := removeAllRetry(unpack); err != nil {
		return "", "", fmt.Errorf("remove an old unpack of uv: %w", err)
	}
	if err := in.fetch.ExtractZip(ctx, zipPath, unpack, uvLimits); err != nil {
		return "", "", fail(apitypes.InstallFailureUVVerify, "Spork could not unpack uv %s: %v", pin.Version, err)
	}
	sum, err := fetch.HashFile(ctx, filepath.Join(unpack, pin.Exe))
	if err != nil {
		_ = removeAllRetry(unpack)
		return "", "", fail(apitypes.InstallFailureUVVerify, "The uv archive holds no %s.", pin.Exe)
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

// removeUVLeftovers removes the download of uv of a version, its partial
// file and its unpack folder.
func removeUVLeftovers(root, version string) {
	zipPath := filepath.Join(root, ".download-"+version+".zip")
	for _, p := range []string{zipPath, zipPath + ".part", zipPath + ".part.json", filepath.Join(root, ".unpack-"+version)} {
		_ = removeAllRetry(p)
	}
}

// uvEnv returns the environment of "uv sync". It keeps the system variables
// and the proxy settings, and nothing else of Spork's environment: no
// token and no setting of another tool. uv keeps its cache in the cache
// folder of the home, installs a Python only into tools\python, uses only
// such a managed Python (never the system Python), and reads no config file
// of the user.
func uvEnv(environ []string, layout config.Layout) ([]string, error) {
	return engine.BuildEnv(environ, engine.EnvSpec{
		Inherit: []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"},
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

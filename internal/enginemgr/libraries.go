package enginemgr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
)

// LibraryFile is one file that the install takes from a pinned library
// archive and puts beside the program.
type LibraryFile struct {
	// Entry is the exact name of the file in the archive. The unpack matches
	// it and never uses it as a path.
	Entry string
	// Name is the plain file name beside the program.
	Name string
	// Size and SHA256 are the size and the hash of the unpacked file.
	Size   int64
	SHA256 string
}

// LibraryPin names one archive of a publisher that holds the libraries that
// a channel needs beside its program. Spork downloads that archive only, and
// only when no known copy of the engine has the libraries.
type LibraryPin struct {
	// Source names the publisher for people, such as "NVIDIA".
	Source string
	// Package and Version name the package in the publisher's manifest.
	Package string
	Version string
	// URL is the https address of the archive. Size and SHA256 are its size
	// and hash as the publisher's manifest states them.
	URL    string
	Size   int64
	SHA256 string
	// Files are the files that the install takes from the archive: every
	// name of the channel's Libraries, and the licence of the publisher.
	Files []LibraryFile
	// Licence is the https address of the publisher's licence of the
	// libraries. The Engines tab of the Models page links it before an install starts.
	Licence string
}

// DefaultLibraryPins returns the cuBLAS archives of this Spork by platform.
// Only Windows on Arm is pinned. On another platform an install with no
// known copy of the libraries fails with cublas_not_found.
//
// The archive is the libcublas package of NVIDIA's CUDA redistributables for
// the CUDA release that the windows-arm64 archive of Basalt names in its
// manifest, 13.5.0. The address, the size and the SHA-256 of the archive are
// those of the libcublas entry for windows-arm64 in NVIDIA's manifest
// redistrib_13.5.0.json. The sizes and the hashes of the files come from
// that archive.
func DefaultLibraryPins() map[string]LibraryPin {
	const top = "libcublas-windows-arm64-13.10.0.20-archive/"
	return map[string]LibraryPin{
		"windows-arm64": {
			Source:  "NVIDIA",
			Package: "libcublas",
			Version: "13.10.0.20",
			URL:     "https://developer.download.nvidia.com/compute/cuda/redist/libcublas/windows-arm64/libcublas-windows-arm64-13.10.0.20-archive.zip",
			Size:    279_913_616,
			SHA256:  "346c7a5a18b2b1955b48d8a9daf7b7090eba3175e3b721538b2b41ac61954685",
			Files: []LibraryFile{
				{Entry: top + "bin/arm64/cublas64_13.dll", Name: "cublas64_13.dll",
					Size: 34_663_536, SHA256: "c5816a1b53e1eb250e49a710ea6428083fbcaf95c74bd76252906905c26074dd"},
				{Entry: top + "bin/arm64/cublasLt64_13.dll", Name: "cublasLt64_13.dll",
					Size: 343_527_536, SHA256: "45cd1ea367483d0a9608a4540b01526a637073cba250dd11dd420831a838d2e3"},
				// NVIDIA's licence stays with its libraries.
				{Entry: top + "LICENSE", Name: "LICENSE-cublas.txt",
					Size: 84_470, SHA256: "47168f0a8dbfbbbfb80faab15d6dcfbb3d0deeed8f9b15b0f8c4635bd778bd6a"},
			},
			Licence: nvidiaLicence,
		},
	}
}

// libraryLimits bounds the unpack of a library archive. The pinned cuBLAS
// archive holds 27 entries and about 380 MB of files.
func libraryLimits() fetch.Limits {
	return fetch.Limits{MaxTotalBytes: 2 << 30, MaxFileBytes: 1 << 30, MaxEntries: 1_000}
}

// pinnedSHA256 is a SHA-256 as lower-case hexadecimal text.
var pinnedSHA256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// checkLibraryPin reports what a pin lacks: an https address, a size and a
// SHA-256 of the archive, an https address of the licence, a complete entry
// for each file, and a file for each of names.
func checkLibraryPin(pin LibraryPin, names []string) error {
	if !strings.HasPrefix(pin.URL, "https://") {
		return errors.New("its address does not use https")
	}
	if !strings.HasPrefix(pin.Licence, "https://") {
		return errors.New("it names no https address of the licence")
	}
	if pin.Size <= 0 || !pinnedSHA256.MatchString(pin.SHA256) {
		return errors.New("it states no size or no SHA-256 of the archive")
	}
	have := make(map[string]bool, len(pin.Files))
	for _, f := range pin.Files {
		if f.Entry == "" || f.Name == "" || f.Name == "." || f.Name == ".." ||
			strings.ContainsAny(f.Name, `/\:`) || filepath.Base(f.Name) != f.Name ||
			f.Size <= 0 || !pinnedSHA256.MatchString(f.SHA256) {
			return fmt.Errorf("the file %q is not pinned in full", f.Name)
		}
		have[f.Name] = true
	}
	for _, name := range names {
		if !have[name] {
			return fmt.Errorf("it names no file %s", name)
		}
	}
	return nil
}

// nvidiaLicence is the address of NVIDIA's licence of the CUDA libraries. The
// pinned libraries and the llama.cpp runtime both name it, so it is one constant.
const nvidiaLicence = "https://docs.nvidia.com/cuda/eula/index.html"

// librariesLicence returns the address of the licence of the libraries that
// an install of the channel can download on this platform. The channel answers
// first. Otherwise the pinned archive of the platform gives the address, and the
// answer is empty when no archive is pinned.
func (in *Installer) librariesLicence(ch Channel, repo Repo) string {
	// A channel that downloads no library still names the licence of the
	// runtime that its archives carry.
	if licence := ch.LibrariesLicence(repo, in.platform); licence != "" {
		return licence
	}
	if len(ch.Libraries()) == 0 {
		return ""
	}
	pin, ok := in.libraryPins[in.platform]
	if !ok || !strings.HasPrefix(pin.Licence, "https://") {
		return ""
	}
	return pin.Licence
}

// downloadLibraries gets the pinned archive and checks its size and SHA-256
// before the file gets its name. It unpacks only the files of the pin, each
// under its own name, refuses a file whose stated size is not the pinned size
// before it is written, checks each written file against the pin, and moves
// them beside the program. The archive goes into the staging folder of the job, so a
// failure or a cancel leaves nothing of it.
func (w *work) downloadLibraries(ctx context.Context, pin LibraryPin, names []string) (stepOutcome, error) {
	if err := checkLibraryPin(pin, names); err != nil {
		return stepOutcome{}, fail(apitypes.InstallFailureLibraryDownload,
			"The source of %s that this Spork pins for %s is not valid: %v", strings.Join(names, " and "), w.in.platform, err)
	}
	dir := filepath.Join(w.staging, "libraries")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return stepOutcome{}, fmt.Errorf("make the folder of the library download: %w", err)
	}
	res, err := w.in.fetch.Download(ctx, fetch.DownloadRequest{
		URL: pin.URL, Dest: filepath.Join(dir, "archive.zip"), Size: pin.Size, SHA256: pin.SHA256,
		Progress: func(done, total int64) { w.progress(apitypes.EngineInstallStepLibraries, done, total) },
	})
	if err != nil {
		var hash *fetch.HashMismatchError
		var size *fetch.SizeMismatchError
		var large *fetch.TooLargeError
		var space *fetch.NoSpaceError
		switch {
		case ctx.Err() != nil:
			return stepOutcome{}, ctx.Err()
		case errors.As(err, &hash):
			return stepOutcome{}, fail(apitypes.InstallFailureHashMismatch,
				"The %s archive from %s does not have the SHA-256 that this Spork pins, so Spork removed it: %v", pin.Package, pin.Source, err)
		case errors.As(err, &size), errors.As(err, &large):
			return stepOutcome{}, fail(apitypes.InstallFailureSizeMismatch,
				"The %s archive from %s does not have the size that this Spork pins, so Spork removed it: %v", pin.Package, pin.Source, err)
		case errors.As(err, &space):
			return stepOutcome{}, err
		default:
			return stepOutcome{}, fail(apitypes.InstallFailureLibraryDownload,
				"Spork could not download %s %s from %s: %v", pin.Package, pin.Version, pin.Source, err)
		}
	}
	unpacked := filepath.Join(dir, "unpacked")
	files := make([]fetch.ZipFile, 0, len(pin.Files))
	for _, f := range pin.Files {
		files = append(files, fetch.ZipFile{Entry: f.Entry, Name: f.Name, Size: f.Size})
	}
	err = w.in.fetch.ExtractZipFiles(ctx, res.Path, unpacked, files, libraryLimits())
	// The archive takes space and is not needed any more.
	_ = os.Remove(res.Path)
	if err != nil {
		var missing *fetch.MissingEntryError
		var sized *fetch.EntrySizeError
		var refused *fetch.ArchiveError
		var space *fetch.NoSpaceError
		switch {
		case ctx.Err() != nil:
			return stepOutcome{}, ctx.Err()
		case errors.As(err, &missing):
			return stepOutcome{}, fail(apitypes.InstallFailureLayoutWrong,
				"The %s archive from %s has no file %s.", pin.Package, pin.Source, missing.Entry)
		case errors.As(err, &sized):
			return stepOutcome{}, fail(apitypes.InstallFailureSizeMismatch,
				"The %s archive from %s states %d bytes for %s, and this Spork pins %d, so Spork wrote nothing of it.",
				pin.Package, pin.Source, sized.Got, sized.Entry, sized.Want)
		case errors.As(err, &refused), errors.As(err, &space):
			return stepOutcome{}, err
		default:
			return stepOutcome{}, fail(apitypes.InstallFailureUnpack, "Spork could not unpack the %s archive: %v", pin.Package, err)
		}
	}
	to := w.ch.BinDir(w.root)
	placed := make([]LibraryCopy, 0, len(pin.Files))
	for _, f := range pin.Files {
		from := filepath.Join(unpacked, f.Name)
		info, err := os.Lstat(from)
		if err != nil {
			return stepOutcome{}, fmt.Errorf("read the unpacked %s: %w", f.Name, err)
		}
		sum, err := fetch.HashFile(ctx, from)
		if err != nil {
			if ctx.Err() != nil {
				return stepOutcome{}, ctx.Err()
			}
			return stepOutcome{}, fmt.Errorf("hash the unpacked %s: %w", f.Name, err)
		}
		if !info.Mode().IsRegular() || info.Size() != f.Size || sum != f.SHA256 {
			return stepOutcome{}, fail(apitypes.InstallFailureHashMismatch,
				"%s in the %s archive does not have the size and the SHA-256 that this Spork pins.", f.Name, pin.Package)
		}
		dst := filepath.Join(to, f.Name)
		if _, err := os.Lstat(dst); err == nil {
			return stepOutcome{}, fail(apitypes.InstallFailureLibraryCopy,
				"The archive of %s holds %s already, so Spork does not replace it.", w.ch.Engine(), f.Name)
		}
		if err := os.Rename(from, dst); err != nil {
			return stepOutcome{}, fail(apitypes.InstallFailureLibraryCopy, "Spork could not put %s beside the program: %v", f.Name, err)
		}
		placed = append(placed, LibraryCopy{Name: f.Name, SHA256: sum})
	}
	// The cleanup of the job removes the staging folder in any case.
	_ = removeAllRetry(dir)
	w.libs, w.libsFrom = placed, pin.URL
	w.libsPackage, w.libsArchiveSHA = pin.Package+" "+pin.Version, res.SHA256
	return stepOutcome{note: fmt.Sprintf(
		"Downloaded %s %s from %s. The archive and each file have the size and the SHA-256 that this Spork pins.",
		pin.Package, pin.Version, pin.Source)}, nil
}

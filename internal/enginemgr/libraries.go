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
	// Limits bounds the unpack of the archive. The zero value means
	// libraryLimits().
	Limits fetch.Limits
}

// DefaultLibraryPins returns the cuBLAS archives of this Spork by platform.
// On Windows on Arm the archive is the libcublas package of NVIDIA's CUDA
// redistributables. On Linux it is the wheel nvidia-cublas of NVIDIA on PyPI,
// for the same CUDA release, 13.11.0.59: a wheel is a zip archive that Spork
// can unpack, and NVIDIA's Linux redistributables are .tar.xz files that the
// standard library of Go cannot read. An install on another platform with no
// known copy of the libraries fails with cublas_not_found.
//
// The Windows archive is the libcublas package of NVIDIA's CUDA redistributables
// for the CUDA release that the windows-arm64 archive of Basalt names in its
// manifest, 13.5.0. The address, the size and the SHA-256 of the archive are
// those of the libcublas entry for windows-arm64 in NVIDIA's manifest
// redistrib_13.5.0.json. The sizes and the hashes of the files come from
// that archive. The Linux wheels state the size and the SHA-256 of each file
// in their zip directory and in their RECORD file.
func DefaultLibraryPins() map[string]LibraryPin {
	const top = "libcublas-windows-arm64-13.10.0.20-archive/"
	pins := map[string]LibraryPin{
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
	pins["linux-arm64"] = cublasWheelPin(
		"https://files.pythonhosted.org/packages/7d/ab/81288302e929641df74a6003666893b45948509493d52071c6402793b54d/nvidia_cublas-13.11.0.59-py3-none-manylinux2014_aarch64.manylinux_2_17_aarch64.whl",
		515_919_281, "76ab19833fe8b305ca9ff74a83a695c893e1e8bdafa1c23c0520c12d16ba7ef8",
		LibraryFile{Entry: cublasWheelDir + "libcublas.so.13", Name: "libcublas.so.13",
			Size: 59_361_560, SHA256: "0f9461e76b5c531612c59ce814cb3e1a5693dc5497d64b2e7910c530ab5b2b1e"},
		LibraryFile{Entry: cublasWheelDir + "libcublasLt.so.13", Name: "libcublasLt.so.13",
			Size: 619_653_896, SHA256: "9ccff93b79556ef6a6f54dd4a29119baa14a8c20c7b88d607d1375e0f6a64e60"},
	)
	pins["linux-x64"] = cublasWheelPin(
		"https://files.pythonhosted.org/packages/04/00/2e4c5fea10635a4c722f5d6e6b854ab6846ece521c0f78c6fe873a84e937/nvidia_cublas-13.11.0.59-py3-none-manylinux1_x86_64.manylinux_2_5_x86_64.whl",
		401_110_711, "f174229685d908a1c98313d1ac6c9acb7e5072d6c8c3830c237deb8ea3789ad8",
		LibraryFile{Entry: cublasWheelDir + "libcublas.so.13", Name: "libcublas.so.13",
			Size: 47_361_960, SHA256: "3768b4bc18ed40d2c88a84505721fe13a12a0e33276db172066166653efb4a76"},
		LibraryFile{Entry: cublasWheelDir + "libcublasLt.so.13", Name: "libcublasLt.so.13",
			Size: 517_062_488, SHA256: "26968c2e6912871244d0d90df0dfb71a1343011e128553ab6cbde73f876a3c29"},
	)
	return pins
}

// cublasWheelDir is the folder of the libraries inside the cuBLAS wheel.
const cublasWheelDir = "nvidia/cu13/lib/"

// cublasWheelPin returns the pin of the cuBLAS wheel of NVIDIA for one Linux
// platform. Its files are the two libraries and NVIDIA's licence, which the
// wheel holds beside them. The licence has the same size and hash on both
// platforms.
func cublasWheelPin(url string, size int64, sha string, libs ...LibraryFile) LibraryPin {
	return LibraryPin{
		Source: "NVIDIA", Package: "nvidia-cublas", Version: "13.11.0.59",
		URL: url, Size: size, SHA256: sha, Licence: nvidiaLicence,
		Files: append(libs, LibraryFile{
			Entry: "nvidia_cublas-13.11.0.59.dist-info/licenses/LICENSE", Name: "LICENSE-cublas.txt",
			Size: 82_497, SHA256: "b305b6a8403837284106bed3b03aca0f7692ee321895a21aa9091757a5eebd64",
		}),
		Limits: cublasWheelLimits(),
	}
}

// cublasWheelLimits bounds the unpack of a cuBLAS wheel. The byte cap is above
// the total that the zip directory of the Arm64 wheel of 13.11.0.59 states,
// 680,404,638 bytes. MaxEntries counts the files and the folders of the wheel,
// the folders that are only implied by a path too: its 13 entries make 19 of
// them. The pinned SHA-256 fixes the content, so these caps are defence in
// depth, and a wheel that states more is refused before anything is written.
func cublasWheelLimits() fetch.Limits {
	return fetch.Limits{MaxTotalBytes: 681_000_000, MaxFileBytes: 1 << 30, MaxEntries: 64}
}

// pinLimits returns the limits of the unpack of the archive of a pin.
func pinLimits(pin LibraryPin) fetch.Limits {
	if pin.Limits != (fetch.Limits{}) {
		return pin.Limits
	}
	return libraryLimits()
}

// libraryLimits bounds the unpack of a library archive that a pin does not
// bound itself. The pinned Windows cuBLAS archive holds 27 entries and about
// 380 MB of files.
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
	if !hasPinnedLibraries(ch) {
		return ""
	}
	pin, ok := in.libraryPins[in.platform]
	if !ok || !strings.HasPrefix(pin.Licence, "https://") {
		return ""
	}
	return pin.Licence
}

// wheelRequest returns the request that gets the archive of a pin into dest.
// The request carries the pinned size and SHA-256, so Download checks the whole
// file before it gets its name, and it refuses a body that is larger than the
// pinned size.
func wheelRequest(pin LibraryPin, dest string) fetch.DownloadRequest {
	return fetch.DownloadRequest{URL: pin.URL, Dest: dest, Size: pin.Size, SHA256: pin.SHA256}
}

// zipFilesOf returns the entries that the unpack takes from the archive of a
// pin, each under the name that Spork gives it.
func zipFilesOf(pin LibraryPin) []fetch.ZipFile {
	files := make([]fetch.ZipFile, 0, len(pin.Files))
	for _, f := range pin.Files {
		files = append(files, fetch.ZipFile{Entry: f.Entry, Name: f.Name, Size: f.Size})
	}
	return files
}

// unpackedMatches reports whether path is a regular file of the pinned size
// whose SHA-256 is the pinned one. The hash is read from the disk now.
func unpackedMatches(ctx context.Context, path string, f LibraryFile) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	sum, err := fetch.HashFile(ctx, path)
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular() && info.Size() == f.Size && sum == f.SHA256, nil
}

// downloadLibraries gets the pinned archive and checks its size and SHA-256
// before the file gets its name. It unpacks only the files of the pin, each
// under its own name, refuses a file whose stated size is not the pinned size
// before it is written, checks each written file against the pin, and moves
// them into the folder to, which must not hold them yet. The archive goes into
// the staging folder of the job, so a failure or a cancel leaves nothing of it.
// hint is the text that ends the two messages of a failed download, with its
// own leading punctuation. It is empty where the libraries go beside the
// program, so those messages stay as they are.
func (w *work) downloadLibraries(ctx context.Context, pin LibraryPin, names []string, to, hint string) (stepOutcome, error) {
	if err := checkLibraryPin(pin, names); err != nil {
		return stepOutcome{}, fail(apitypes.InstallFailureLibraryDownload,
			"The source of %s that this Spork pins for %s is not valid: %v", strings.Join(names, " and "), w.in.platform, err)
	}
	dir := filepath.Join(w.staging, "libraries")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return stepOutcome{}, fmt.Errorf("make the folder of the library download: %w", err)
	}
	req := wheelRequest(pin, filepath.Join(dir, "archive.zip"))
	req.Progress = func(done, total int64) { w.progress(apitypes.EngineInstallStepLibraries, done, total) }
	res, err := w.in.fetch.Download(ctx, req)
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
				"The %s archive from %s does not have the SHA-256 that this Spork pins, so Spork removed it: %v%s", pin.Package, pin.Source, err, hint)
		case errors.As(err, &size), errors.As(err, &large):
			return stepOutcome{}, fail(apitypes.InstallFailureSizeMismatch,
				"The %s archive from %s does not have the size that this Spork pins, so Spork removed it: %v", pin.Package, pin.Source, err)
		case errors.As(err, &space):
			return stepOutcome{}, err
		default:
			return stepOutcome{}, fail(apitypes.InstallFailureLibraryDownload,
				"Spork could not download %s %s from %s: %v%s", pin.Package, pin.Version, pin.Source, err, hint)
		}
	}
	unpacked := filepath.Join(dir, "unpacked")
	err = w.in.fetch.ExtractZipFiles(ctx, res.Path, unpacked, zipFilesOf(pin), pinLimits(pin))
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
	placed := make([]LibraryCopy, 0, len(pin.Files))
	for _, f := range pin.Files {
		from := filepath.Join(unpacked, f.Name)
		ok, err := unpackedMatches(ctx, from, f)
		if err != nil {
			if ctx.Err() != nil {
				return stepOutcome{}, ctx.Err()
			}
			return stepOutcome{}, fmt.Errorf("check the unpacked %s: %w", f.Name, err)
		}
		if !ok {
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
		placed = append(placed, LibraryCopy{Name: f.Name, SHA256: f.SHA256})
	}
	// The cleanup of the job removes the staging folder in any case.
	_ = removeAllRetry(dir)
	w.libs, w.libsFrom = placed, pin.URL
	w.libsPackage, w.libsArchiveSHA = pin.Package+" "+pin.Version, res.SHA256
	return stepOutcome{note: fmt.Sprintf(
		"Downloaded %s %s from %s. The archive and each file have the size and the SHA-256 that this Spork pins.",
		pin.Package, pin.Version, pin.Source)}, nil
}

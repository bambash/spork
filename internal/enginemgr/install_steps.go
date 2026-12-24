package enginemgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/units"
)

const (
	// envBound is the space that the install keeps for the Python
	// environment, beside the archive and the unpacked copy.
	envBound = 4 << 30
	// envTimeout bounds "uv sync". It downloads Python packages, and a
	// Python when none fits.
	envTimeout = 30 * time.Minute
	// doctorTimeout bounds the doctor of an engine.
	doctorTimeout = 2 * time.Minute
	// defaultTimeout bounds the switch of the default.
	defaultTimeout = 30 * time.Second
	// winArmDriverFloor is the oldest NVIDIA driver branch with which CUDA
	// works on Windows on Arm, whatever a manifest says (FN-32).
	winArmDriverFloor = 616
)

// maxLibraryBytes bounds the size of one library file that an install
// copies beside the program.
const maxLibraryBytes = 2 << 30

// archiveLimits is the budget of one install: the bytes and the entries that
// the unpack of all its archives may create together.
var archiveLimits = fetch.Limits{MaxTotalBytes: 16 << 30, MaxFileBytes: 8 << 30, MaxEntries: 50_000}

const (
	// maxExtras is the most extra archives that one release may name.
	maxExtras = 8
	// maxArchiveBytes bounds the declared size of an archive of a release. It
	// is the bound that the manifest of Basalt has.
	maxArchiveBytes = 4 << 30
	// maxNameBytes bounds the length of the name of an archive.
	maxNameBytes = 128
	// archiveFolder and extrasFolder are the folders of the downloads in the
	// staging folder. Each holds only the files of its kind, so a name of an
	// archive can never meet a folder that the install makes.
	archiveFolder = "archive"
	extrasFolder  = "extras"
)

// hashText is a SHA-256 digest in hexadecimal, in either letter case.
var hashText = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// deviceNames are the names that Windows reads as devices, with a number
// where one is needed.
var deviceNames = regexp.MustCompile(`^(?i:CON|PRN|AUX|NUL|COM[0-9]|LPT[0-9])$`)

// stepCodes are the codes of a failure of each step that has no code of
// its own.
var stepCodes = map[string]string{
	apitypes.EngineInstallStepRelease:     apitypes.InstallFailureManifestUnreadable,
	apitypes.EngineInstallStepPreflight:   apitypes.InstallFailurePreflight,
	apitypes.EngineInstallStepDownload:    apitypes.InstallFailureDownload,
	apitypes.EngineInstallStepUnpack:      apitypes.InstallFailureUnpack,
	apitypes.EngineInstallStepLibraries:   apitypes.InstallFailureLibraryCopy,
	apitypes.EngineInstallStepUV:          apitypes.InstallFailureUVDownload,
	apitypes.EngineInstallStepPlace:       apitypes.InstallFailurePlace,
	apitypes.EngineInstallStepEnvironment: apitypes.InstallFailureEnvFailed,
	apitypes.EngineInstallStepDoctor:      apitypes.InstallFailureDoctorFailed,
	apitypes.EngineInstallStepRegister:    apitypes.InstallFailureRegister,
}

// failure is the failure of a step with a stable code, and a detail for
// people such as the last lines of a program.
type failure struct {
	code, message, detail string
}

// Error returns the message of the failure.
func (f *failure) Error() string { return f.message }

// InstallCode returns the code of the failure.
func (f *failure) InstallCode() string { return f.code }

// fail returns a failure with the code and the message.
func fail(code, format string, args ...any) error {
	return &failure{code: code, message: fmt.Sprintf(format, args...)}
}

// stepError names the step of an error.
type stepError struct {
	step string
	err  error
}

// Error returns the message of the error that the step gave.
func (e *stepError) Error() string { return e.err.Error() }

// Unwrap returns the error that the step gave.
func (e *stepError) Unwrap() error { return e.err }

// failureOf returns the step, the code, the message and the detail of the
// error of a job.
func failureOf(err error) (step, code, message, detail string) {
	var se *stepError
	if errors.As(err, &se) {
		step = se.step
	}
	message = cut(err.Error(), maxMessageBytes)
	var f *failure
	if errors.As(err, &f) {
		detail = f.detail
	}
	var coded interface{ InstallCode() string }
	var hash *fetch.HashMismatchError
	var size *fetch.SizeMismatchError
	var large *fetch.TooLargeError
	var space *fetch.NoSpaceError
	var archive *fetch.ArchiveError
	switch {
	case errors.As(err, &coded):
		code = coded.InstallCode()
	case errors.As(err, &hash):
		code = apitypes.InstallFailureHashMismatch
	case errors.As(err, &size), errors.As(err, &large):
		code = apitypes.InstallFailureSizeMismatch
	case errors.As(err, &space):
		code = apitypes.InstallFailureNoSpace
	case errors.As(err, &archive):
		code = apitypes.InstallFailureArchiveRefused
	default:
		code = stepCodes[step]
		if code == "" {
			code = apitypes.InstallFailureInternal
		}
	}
	return step, code, message, detail
}

// stepOutcome is how a step ended well.
type stepOutcome struct {
	note    string
	skipped bool
}

// work is one run of a job.
type work struct {
	in *Installer
	j  *job
	ch Channel
	// repo is the repository that the job installs from, as it was when the
	// job started.
	repo         Repo
	version      string
	makeDefault  bool
	final        string
	staging      string
	previousRoot string

	archive     Archive
	archivePath string
	archiveSHA  string
	// extraPaths and extraSHA are the downloaded extra archives and the
	// SHA-256 of each as the download computed it, in the order of
	// archive.Extras.
	extraPaths []string
	extraSHA   []string
	root       string
	libs       []LibraryCopy
	libsFrom   string
	// libsPackage and libsArchiveSHA name the pinned archive that the
	// libraries came from. Both are empty when a copy lent them.
	libsPackage    string
	libsArchiveSHA string
	uvExe          string
	uvVersion      string
	// The values that the channel gives for the parts, read once by
	// checkParts. The hasEnv and hasCheck flags say whether the channel gives
	// them.
	hasEnv, hasCheck bool
	envTimeout       time.Duration
	envBytes         int64
	checkTimeout     time.Duration
	checkIdle        bool
	// read holds the facts that Install read from the channel, or nil for a
	// channel without the part. checkParts checks this copy and never reads
	// the channel again.
	read  *InstallFacts
	facts *InstallFacts
	// checkState and checkAt say what the check of the copy did, for the
	// record: checkPassed, or checkNotRun with the time it was decided.
	checkState string
	checkAt    time.Time
	// placed is true while the version folder exists and belongs to this
	// job.
	placed bool
	copyID string
	// step is the name of the step that runs, for a panic.
	step string
}

// run runs the job to its end. It removes what a failed or cancelled job
// wrote, and sends the last event.
func (in *Installer) run(ctx context.Context, w *work) {
	defer in.wg.Done()
	defer close(w.j.done)
	defer w.j.cancel()
	err := w.stepsSafe(ctx)
	w.cleanup(err)
	in.finish(ctx, w, err)
}

// stepsSafe runs the steps. A panic in a step ends the job as a failure of
// that step with the code internal_error, so the daemon stays up.
func (w *work) stepsSafe(ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			w.in.log.Error("an engine install step panicked", "job", w.j.id, "step", w.step, "panic", r)
			err = &stepError{step: w.step, err: fail(apitypes.InstallFailureInternal,
				"The install stopped because of a fault in Spork.")}
		}
	}()
	return w.steps(ctx)
}

// steps runs the steps in their order and stops at the first error.
func (w *work) steps(ctx context.Context) error {
	for _, s := range []struct {
		name string
		run  func(context.Context) (stepOutcome, error)
	}{
		{apitypes.EngineInstallStepRelease, w.release},
		{apitypes.EngineInstallStepPreflight, w.preflight},
		{apitypes.EngineInstallStepDownload, w.download},
		{apitypes.EngineInstallStepUnpack, w.unpack},
		{apitypes.EngineInstallStepLibraries, w.libraries},
		{apitypes.EngineInstallStepUV, w.uv},
		{apitypes.EngineInstallStepPlace, w.place},
		{apitypes.EngineInstallStepEnvironment, w.environment},
		{apitypes.EngineInstallStepDoctor, w.doctor},
		{apitypes.EngineInstallStepRegister, w.register},
	} {
		w.step = s.name
		if err := ctx.Err(); err != nil {
			return &stepError{step: s.name, err: err}
		}
		w.in.change(w.j, func(st *apitypes.EngineInstall) {
			setStepState(st, s.name, apitypes.EngineStepRunning, "")
		}, true)
		out, err := s.run(ctx)
		if err != nil {
			return &stepError{step: s.name, err: err}
		}
		state := apitypes.EngineStepDone
		if out.skipped {
			state = apitypes.EngineStepSkipped
		}
		note := w.in.scrub.scrub(out.note)
		w.in.change(w.j, func(st *apitypes.EngineInstall) { setStepState(st, s.name, state, note) }, true)
	}
	return nil
}

// release reads the manifest of the release and checks it. A release without
// a checksum, and a release that Spork cannot verify from a repository that
// the owner has not accepted, stop here, before any download of the archive.
func (w *work) release(ctx context.Context) (stepOutcome, error) {
	if err := w.checkParts(); err != nil {
		return stepOutcome{}, err
	}
	a, err := w.ch.Resolve(ctx, w.in.fetch, w.repo, w.version, w.in.platform)
	if err != nil {
		return stepOutcome{}, err
	}
	// The name becomes a file name in the staging folder.
	if reason := plainArchiveName(a.Name); reason != "" {
		return stepOutcome{}, fail(apitypes.InstallFailureManifestUnreadable, "The release names the archive %q, which %s.", a.Name, reason)
	}
	if a.Channel == "" {
		return stepOutcome{}, fail(apitypes.InstallFailureManifestUnreadable,
			"The release of %s %s names no source, so Spork cannot record where it came from.", w.ch.Engine(), w.version)
	}
	sum, err := checkedHash(a.SHA256, a.Name)
	if err != nil {
		return stepOutcome{}, err
	}
	a.SHA256 = sum
	if err := checkLabel(a.ChecksumSource, a.Verified, a.Name); err != nil {
		return stepOutcome{}, err
	}
	if a.Size <= 0 || a.Size > maxArchiveBytes {
		return stepOutcome{}, fail(apitypes.InstallFailureManifestUnreadable,
			"The release names a size of %d bytes for %s. Spork takes a size from 1 byte to 4 GiB.", a.Size, a.Name)
	}
	extras, err := checkExtras(a.Extras, a.Name)
	if err != nil {
		return stepOutcome{}, err
	}
	a.Extras = extras
	inner, err := checkInner(a.Inner)
	if err != nil {
		return stepOutcome{}, err
	}
	a.Inner = inner
	if !a.Verified && !w.repo.Accepted {
		return stepOutcome{}, fail(apitypes.InstallFailureRepoNotAccepted,
			"No key that Spork pins signs %s %s from %s, so Spork cannot verify it. Spork installs it only after you accept this repository on the Engines tab of the Models page.",
			w.ch.Engine(), w.version, w.repo.Name)
	}
	w.archive = a
	if !a.Verified {
		return stepOutcome{note: fmt.Sprintf("%s, %s, not verified: the checksum comes from the release, not from a key that Spork pins.", a.Tag, sizeText(a.Size))}, nil
	}
	return stepOutcome{note: fmt.Sprintf("%s, %s, signed.", a.Tag, sizeText(a.Size))}, nil
}

// preflight checks the free space and the driver before the download.
func (w *work) preflight(ctx context.Context) (stepOutcome, error) {
	dir := w.in.layout.EnginesDir()
	if err := w.in.checkContained(w.final); err != nil {
		return stepOutcome{}, err
	}
	if hc, ok := w.ch.(homeChannel); ok {
		if err := hc.checkHome(w.in.layout.Home); err != nil {
			return stepOutcome{}, err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return stepOutcome{}, fmt.Errorf("make the engines folder: %w", err)
	}
	size := w.archive.Size
	for _, x := range w.archive.Extras {
		size += x.Size
	}
	need := uint64(2 * size)
	what := "the archive and the unpacked copy"
	if w.ch.NeedsEnvironment() {
		// The channel's bytes were read once by checkParts; Basalt keeps envBound.
		envNeed := uint64(envBound)
		if w.hasEnv {
			envNeed = uint64(w.envBytes)
		}
		need += envNeed
		what = "the archive, the unpacked copy and its Python environment"
	}
	// The cuBLAS libraries are counted when the step would lend or download
	// them. A step that skips them needs no room for them.
	if lc, ok := w.ch.(loaderChannel); ok {
		if names, _ := lc.loaderLibraries(); len(names) > 0 {
			if skip, pin, err := w.loaderPlan(lc, names); err == nil && skip == "" {
				need += uint64(pin.Size)
				for _, f := range pin.Files {
					need += uint64(f.Size)
				}
				what += " and the cuBLAS libraries"
			}
		}
	}
	if free, err := w.in.freeSpace(dir); err == nil && free < need {
		return stepOutcome{}, fail(apitypes.InstallFailureNoSpace,
			"The disk of %s has %s free. The install needs about %s for %s. Free some space, then try again.",
			dir, sizeText(int64(free)), sizeText(int64(need)), what)
	}
	floor := w.archive.MinDriver
	if w.in.platform == "windows-arm64" && floor < winArmDriverFloor {
		floor = winArmDriverFloor
	}
	if floor <= 0 {
		return stepOutcome{note: "The release names no driver floor."}, nil
	}
	version := w.in.host.DriverVersion(ctx)
	branch, ok := driverBranch(version)
	if !ok {
		w.in.change(w.j, func(s *apitypes.EngineInstall) {
			s.Warnings = append(s.Warnings, fmt.Sprintf(
				"Spork could not read the version of the NVIDIA driver, so it did not check that it is R%d or newer. The doctor of the engine checks the driver at the end.", floor))
		}, true)
		return stepOutcome{note: "The driver version is not known."}, nil
	}
	if branch < floor {
		return stepOutcome{}, fail(apitypes.InstallFailureDriverTooOld,
			"The NVIDIA driver %s is older than the branch R%d that %s %s needs. Update the driver, restart the machine, then try again.",
			version, floor, w.ch.Engine(), w.version)
	}
	return stepOutcome{note: fmt.Sprintf("Driver %s; R%d or newer is needed.", version, floor)}, nil
}

// download gets the archive and checks its size and SHA-256 against the
// manifest before the file gets its name.
func (w *work) download(ctx context.Context) (stepOutcome, error) {
	for _, sub := range []string{archiveFolder, extrasFolder} {
		if err := os.MkdirAll(filepath.Join(w.staging, sub), 0o700); err != nil {
			return stepOutcome{}, fmt.Errorf("make the staging folder: %w", err)
		}
	}
	// The progress of the step counts the archive and each extra archive.
	const step = apitypes.EngineInstallStepDownload
	total := w.archive.Size
	for _, x := range w.archive.Extras {
		total += x.Size
	}
	res, err := w.in.fetch.Download(ctx, fetch.DownloadRequest{
		URL: w.archive.URL, Dest: filepath.Join(w.staging, archiveFolder, w.archive.Name),
		Size: w.archive.Size, SHA256: w.archive.SHA256,
		Progress: func(done, _ int64) { w.progress(step, done, total) },
	})
	if err != nil {
		return stepOutcome{}, err
	}
	w.archivePath, w.archiveSHA = res.Path, strings.ToLower(res.SHA256)
	done := w.archive.Size
	for _, x := range w.archive.Extras {
		base := done
		extra, err := w.in.fetch.Download(ctx, fetch.DownloadRequest{
			URL: x.URL, Dest: filepath.Join(w.staging, extrasFolder, x.Name), Size: x.Size, SHA256: x.SHA256,
			Progress: func(n, _ int64) { w.progress(step, base+n, total) },
		})
		if err != nil {
			return stepOutcome{}, err
		}
		w.extraPaths = append(w.extraPaths, extra.Path)
		w.extraSHA = append(w.extraSHA, strings.ToLower(extra.SHA256))
		done += x.Size
	}
	if w.archive.Verified {
		return stepOutcome{note: "The size and the SHA-256 match the signed manifest."}, nil
	}
	return stepOutcome{note: "The size and the SHA-256 match the manifest of the release."}, nil
}

// unpack unpacks the archive with the limits of the unpack and checks the
// layout of the copy. Each extra archive is unpacked beside the program, and
// then the channel checks the complete copy.
func (w *work) unpack(ctx context.Context) (stepOutcome, error) {
	// The budget of the install is shared by the program archive and every
	// extra archive: each unpack gets what the earlier ones left.
	budget := w.in.unpackLimits
	dir := filepath.Join(w.staging, "unpacked")
	if err := w.unpackInto(ctx, w.archivePath, dir, &budget); err != nil {
		return stepOutcome{}, err
	}
	// The archive takes space and is not needed any more.
	_ = os.Remove(w.archivePath)
	root, err := w.ch.CheckLayout(dir, w.version, w.in.platform)
	if err != nil {
		return stepOutcome{}, err
	}
	if err := checkInnerFiles(ctx, root, w.archive.Inner); err != nil {
		return stepOutcome{}, err
	}
	w.root = root
	for i, x := range w.archive.Extras {
		from := filepath.Join(w.staging, fmt.Sprintf("extra-%d", i+1))
		if err := w.unpackInto(ctx, w.extraPaths[i], from, &budget); err != nil {
			return stepOutcome{}, err
		}
		_ = os.Remove(w.extraPaths[i])
		if err := placeExtra(from, w.ch.BinDir(root)); err != nil {
			return stepOutcome{}, fmt.Errorf("place the files of %s: %w", x.Name, err)
		}
	}
	if err := w.ch.CheckComplete(root); err != nil {
		return stepOutcome{}, err
	}
	return stepOutcome{}, nil
}

// unpackInto unpacks the archive at path into dir with the safe unpack, under
// the limits that the budget has left. Then it takes what the unpack created
// from the budget. A spent budget is refused before the unpack: a zero limit
// means the default limit of fetch, which is larger.
func (w *work) unpackInto(ctx context.Context, path, dir string, budget *fetch.Limits) error {
	if budget.MaxTotalBytes <= 0 || budget.MaxEntries <= 0 {
		return fail(apitypes.InstallFailureArchiveRefused,
			"The archives of this install hold more than the unpack allows, so Spork stops before %s.", filepath.Base(path))
	}
	var err error
	switch {
	case strings.HasSuffix(path, ".tar.gz"):
		err = w.in.fetch.ExtractTarGz(ctx, path, dir, *budget)
	case strings.HasSuffix(path, ".zip"):
		err = w.in.fetch.ExtractZip(ctx, path, dir, *budget)
	default:
		return fail(apitypes.InstallFailureUnpack,
			"Spork cannot unpack %s. It unpacks a .zip or a .tar.gz archive.", filepath.Base(path))
	}
	if err != nil {
		return err
	}
	used, entries, err := treeSize(dir)
	if err != nil {
		return fmt.Errorf("measure the unpacked archive: %w", err)
	}
	if used > budget.MaxTotalBytes || entries > budget.MaxEntries {
		return fail(apitypes.InstallFailureArchiveRefused,
			"The archives of this install hold more than the unpack allows, so Spork stops at %s.", filepath.Base(path))
	}
	budget.MaxTotalBytes -= used
	budget.MaxEntries -= entries
	return nil
}

// treeSize returns the bytes of the files under dir and the number of the
// entries under it, folders included, but not dir itself.
func treeSize(dir string) (bytes int64, entries int, err error) {
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		entries++
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			bytes += info.Size()
		}
		return nil
	})
	return bytes, entries, err
}

// checkedHash returns the SHA-256 of file in lower case. An empty text is the
// refusal checksum_missing. A text that is not 64 hexadecimal digits cannot
// check a download, so the release is refused before any download.
func checkedHash(sum, file string) (string, error) {
	if sum == "" {
		return "", fail(apitypes.InstallFailureChecksumMissing,
			"The release names no SHA-256 for %s, so Spork cannot check the download. Spork does not install a file without a checksum.", file)
	}
	if !hashText.MatchString(sum) {
		return "", fail(apitypes.InstallFailureManifestUnreadable,
			"The release names a SHA-256 for %s that is not 64 hexadecimal digits.", file)
	}
	return strings.ToLower(sum), nil
}

// checkLabel checks the source that the release gives for the checksum of an
// archive. The source must be one of the three that Spork knows. A signed
// checksum needs a manifest that a key that Spork pins signed.
func checkLabel(source string, verified bool, file string) error {
	switch source {
	case apitypes.EngineChecksumPublisher, apitypes.EngineChecksumForge:
		return nil
	case apitypes.EngineChecksumSigned:
		if verified {
			return nil
		}
		return fail(apitypes.InstallFailureSignatureBad,
			"The release says the checksum of %s is signed, but no key that Spork pins signed it.", file)
	case "":
		return fail(apitypes.InstallFailureChecksumMissing,
			"The release names no source for the checksum of %s, so Spork cannot check it.", file)
	}
	return fail(apitypes.InstallFailureChecksumMissing,
		"The release names the checksum source %q for %s, which Spork does not know.", source, file)
}

// plainArchiveName returns why name cannot be the name of an archive file on
// Windows, or "" when it can. The name is a file name in a folder of its own,
// so it must not be a path, a device, or a name that Windows changes.
func plainArchiveName(name string) string {
	switch {
	case name == "":
		return "is empty"
	case len(name) > maxNameBytes:
		return fmt.Sprintf("is longer than %d bytes", maxNameBytes)
	case name == "." || name == "..":
		return "is not a file name"
	case strings.ContainsAny(name, `/\:`):
		return "holds a separator or a colon"
	case strings.ContainsAny(name, `<>"|?*`):
		return "holds a character that Windows does not allow in a file name"
	case strings.TrimRight(name, ". ") != name:
		return "ends in a dot or a space"
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "holds a control character"
		}
	}
	base, _, _ := strings.Cut(name, ".")
	if deviceNames.MatchString(strings.TrimRight(base, " ")) {
		return "is the name of a device"
	}
	return ""
}

// checkExtras checks the extra archives of a release before any download. The
// names must be plain names that differ from the archive and from each other,
// ignoring letter case. Each has a size within the bound and a SHA-256. It
// returns the extras with their SHA-256 in lower case.
func checkExtras(extras []ArchiveFile, archive string) ([]ArchiveFile, error) {
	if len(extras) > maxExtras {
		return nil, fail(apitypes.InstallFailureManifestUnreadable,
			"The release names %d extra archives. Spork takes at most %d.", len(extras), maxExtras)
	}
	taken := map[string]bool{strings.ToLower(archive): true}
	out := make([]ArchiveFile, 0, len(extras))
	for _, x := range extras {
		if reason := plainArchiveName(x.Name); reason != "" {
			return nil, fail(apitypes.InstallFailureManifestUnreadable, "The release names the extra archive %q, which %s.", x.Name, reason)
		}
		key := strings.ToLower(x.Name)
		if taken[key] {
			return nil, fail(apitypes.InstallFailureLayoutWrong,
				"The release names the file %s more than once, or with the name of the archive in another letter case. Spork cannot place its files.", x.Name)
		}
		taken[key] = true
		if x.Size <= 0 || x.Size > maxArchiveBytes {
			return nil, fail(apitypes.InstallFailureManifestUnreadable,
				"The release names a size of %d bytes for the extra archive %s. Spork takes a size from 1 byte to 4 GiB.", x.Size, x.Name)
		}
		sum, err := checkedHash(x.SHA256, x.Name)
		if err != nil {
			return nil, err
		}
		x.SHA256 = sum
		out = append(out, x)
	}
	return out, nil
}

// placeExtra moves the files of an unpacked extra archive into dest. The
// archive holds its files at the top or inside exactly one folder. A file that
// dest already holds is a clash, and nothing is moved then.
func placeExtra(dir, dest string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fail(apitypes.InstallFailureLayoutWrong, "Spork could not read the unpacked archive: %v", err)
	}
	if len(entries) == 1 && entries[0].IsDir() {
		dir = filepath.Join(dir, entries[0].Name())
		if entries, err = os.ReadDir(dir); err != nil {
			return fail(apitypes.InstallFailureLayoutWrong, "Spork could not read the unpacked archive: %v", err)
		}
	}
	if len(entries) == 0 {
		return fail(apitypes.InstallFailureLayoutWrong, "The archive holds no files.")
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			return fail(apitypes.InstallFailureLayoutWrong, "The archive holds %s, which is not a file at its top level or in one folder.", e.Name())
		}
		if _, err := os.Lstat(filepath.Join(dest, e.Name())); err == nil {
			return fail(apitypes.InstallFailureLayoutWrong, "The archive holds %s, which the program or another archive holds already.", e.Name())
		}
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return fmt.Errorf("make the folder of the program: %w", err)
	}
	for _, e := range entries {
		if err := os.Rename(filepath.Join(dir, e.Name()), filepath.Join(dest, e.Name())); err != nil {
			return fmt.Errorf("move %s: %w", e.Name(), err)
		}
	}
	return nil
}

// libraries puts the files that the archive lacks beside the program and
// records their hash. A healthy copy that the record knows lends them
// first, the default copy first, so an update needs no download. It reads
// the other copy and writes nothing in it. When no copy has them, the step
// downloads the archive that this Spork pins for the platform.
func (w *work) libraries(ctx context.Context) (stepOutcome, error) {
	if lc, ok := w.ch.(loaderChannel); ok {
		if names, folder := lc.loaderLibraries(); len(names) > 0 {
			return w.loaderLibraries(ctx, lc, names, folder)
		}
	}
	names := w.ch.Libraries()
	if len(names) == 0 {
		return stepOutcome{note: "This engine needs no files beside its program.", skipped: true}, nil
	}
	records, defaultID := w.in.host.Copies(w.ch.Engine())
	outside := ""
	for _, r := range sourceOrder(records, defaultID) {
		if r.Executable == "" || r.Root == "" {
			continue
		}
		from := filepath.Dir(r.Executable)
		if !filepath.IsAbs(from) {
			continue
		}
		// The libraries come from the bin folder of the copy only. A copy
		// that keeps them elsewhere is named, unless another copy has them.
		same, err := sameResolvedFolder(from, filepath.Join(r.Root, "bin"))
		if err != nil {
			continue
		}
		if !same {
			outside = from
			continue
		}
		if !allFiles(from, names) {
			continue
		}
		to := w.ch.BinDir(w.root)
		var copied []LibraryCopy
		for _, name := range names {
			sum, err := copyFile(ctx, filepath.Join(from, name), filepath.Join(to, name), w.in.libraryLimit)
			if err != nil {
				return stepOutcome{}, fail(apitypes.InstallFailureLibraryCopy, "Spork could not copy %s from %s: %v", name, from, err)
			}
			copied = append(copied, LibraryCopy{Name: name, SHA256: sum})
		}
		w.libs, w.libsFrom = copied, from
		return stepOutcome{note: "Copied from " + from + "."}, nil
	}
	if pin, ok := w.in.libraryPins[w.in.platform]; ok {
		return w.downloadLibraries(ctx, pin, names, w.ch.BinDir(w.root), "")
	}
	if outside != "" {
		return stepOutcome{}, fail(apitypes.InstallFailureCublasNotFound,
			"Spork found %s beside the program of a recorded copy, but that copy keeps its libraries outside its bin folder. Spork copies them from the bin folder only. Move them into the bin folder of that copy, check it on the Engines tab of the Models page, then install again.",
			strings.Join(names, " and "))
	}
	return stepOutcome{}, fail(apitypes.InstallFailureCublasNotFound,
		"Spork found no healthy copy of %s with %s beside its program. The engine looks for these files beside its program and in the folders of the search path. Put them beside the program of a copy that Spork knows, check that copy on the Engines tab of the Models page, then install again.",
		w.ch.Engine(), strings.Join(names, " and "))
}

// linuxLibraryHint ends the messages of a failed cuBLAS download on Linux. It
// names the way out without root: a folder of the person's own.
const linuxLibraryHint = ". Check the network, then install again. Or put libcublas.so.13 and libcublasLt.so.13 into a folder, set engines.cublas_dir to it, restart Spork, and install again."

// loaderLibraries puts the cuBLAS libraries of a loader channel into the folder
// of the copy that the loader of Linux searches first. The libraries come from
// the folder of engines.cublas_dir, the system, or another copy of Basalt that
// Spork installed, in that order; otherwise Spork downloads the pinned wheel.
// The folder is checked before the copy is kept, so a start uses what the
// install checked.
func (w *work) loaderLibraries(ctx context.Context, lc loaderChannel, names []string, folder string) (stepOutcome, error) {
	skip, pin, err := w.loaderPlan(lc, names)
	if err != nil {
		return stepOutcome{}, err
	}
	if skip != "" {
		return stepOutcome{note: skip, skipped: true}, nil
	}
	if strings.ContainsAny(filepath.Join(w.final, folder), ":;$") {
		return stepOutcome{}, fail(apitypes.InstallFailureLibraryCopy,
			"The home folder of Spork holds a colon, a semicolon or a dollar sign in its path, and the loader of Linux cannot take such a folder. Set SPORK_HOME to another folder, or install the cuBLAS package of the system.")
	}
	// The folder is built beside the copy, and renamed into place when it is
	// complete. A cancel or a failure leaves it in the staging folder, which the
	// cleanup removes.
	build := filepath.Join(w.staging, "cublas")
	if err := os.Mkdir(build, 0o755); err != nil {
		return stepOutcome{}, fail(apitypes.InstallFailureLibraryCopy, "Spork could not make the folder of the cuBLAS libraries: %v", err)
	}
	if err := os.Chmod(build, 0o755); err != nil {
		return stepOutcome{}, fail(apitypes.InstallFailureLibraryCopy, "Spork could not set the mode of the folder of the cuBLAS libraries: %v", err)
	}
	copied, from, err := w.lendLibraries(ctx, pin, build)
	if err != nil {
		return stepOutcome{}, err
	}
	note := "Taken from another copy of Basalt on this machine. Each file has the SHA-256 that this Spork pins."
	if from != "" {
		// The bytes are the pinned ones, so the record keeps the pin.
		w.libs, w.libsFrom = copied, from
		w.libsPackage, w.libsArchiveSHA = pin.Package+" "+pin.Version, pin.SHA256
	} else {
		out, err := w.downloadLibraries(ctx, pin, names, build, linuxLibraryHint)
		if err != nil {
			return stepOutcome{}, err
		}
		note = out.note
	}
	final := filepath.Join(w.root, folder)
	if err := os.Rename(build, final); err != nil {
		return stepOutcome{}, fail(apitypes.InstallFailureLibraryCopy, "Spork could not put the cuBLAS libraries into the copy: %v", err)
	}
	if err := basalt.CheckCublasFolder(final); err != nil {
		return stepOutcome{}, fail(apitypes.InstallFailureLibraryCopy, "The folder of the cuBLAS libraries does not pass the check of a start: %v", err)
	}
	return stepOutcome{note: note}, nil
}

// loaderPlan says what the libraries step does for a loader channel. The first
// result is the note of a skip, and it is empty when the step lends or
// downloads the libraries. The second is the pin of the platform, which the
// step uses in that case. An error is a folder of engines.cublas_dir that
// Spork cannot use.
func (w *work) loaderPlan(lc loaderChannel, names []string) (string, LibraryPin, error) {
	set, err := lc.ownFolder()
	if err != nil {
		return "", LibraryPin{}, fail(apitypes.InstallFailureCublasNotFound,
			"Spork cannot use the folder of engines.cublas_dir: %v. Correct the setting, restart Spork, then install again.", err)
	}
	if set {
		return "Basalt uses the cuBLAS libraries in the folder of engines.cublas_dir.", LibraryPin{}, nil
	}
	if major, ok := basalt.CUDAMajor(w.archive.CUDAVersion); !ok || major != basalt.CublasMajor {
		return fmt.Sprintf("This release is built for CUDA %s, and this Spork can download cuBLAS for CUDA %d only. The doctor of the engine checks the system.",
			w.archive.CUDAVersion, basalt.CublasMajor), LibraryPin{}, nil
	}
	if w.in.systemLibraries(names) {
		return "The system has the cuBLAS libraries, so Spork downloads nothing.", LibraryPin{}, nil
	}
	pin, ok := w.in.libraryPins[w.in.platform]
	if !ok {
		return fmt.Sprintf("This Spork pins no cuBLAS for %s. The doctor of the engine checks the system.", w.in.platform), LibraryPin{}, nil
	}
	return "", pin, nil
}

// uv gets the pinned uv.
func (w *work) uv(ctx context.Context) (stepOutcome, error) {
	if !w.ch.NeedsEnvironment() {
		return stepOutcome{note: "This engine needs no Python environment.", skipped: true}, nil
	}
	exe, version, err := w.in.ensureUV(ctx, func(done, total int64) { w.progress(apitypes.EngineInstallStepUV, done, total) })
	if err != nil {
		return stepOutcome{}, err
	}
	w.uvExe, w.uvVersion = exe, version
	return stepOutcome{note: "uv " + version}, nil
}

// place moves the copy to its version folder with the marker of this job
// in it. The environment is made there, because a virtual environment
// holds absolute paths and does not survive a move.
func (w *work) place(context.Context) (stepOutcome, error) {
	if err := w.in.checkContained(w.final); err != nil {
		return stepOutcome{}, err
	}
	if err := os.MkdirAll(filepath.Dir(w.final), 0o755); err != nil {
		return stepOutcome{}, fmt.Errorf("make the folder of the engine: %w", err)
	}
	if _, err := os.Lstat(w.final); err == nil {
		return stepOutcome{}, fail(apitypes.InstallFailureVersionExists, "The folder %s appeared while the install ran. Spork leaves it as it is.", w.final)
	}
	if err := os.WriteFile(filepath.Join(w.root, markerName), []byte(w.j.id), 0o600); err != nil {
		return stepOutcome{}, fmt.Errorf("mark the copy as installing: %w", err)
	}
	if err := os.Rename(w.root, w.final); err != nil {
		return stepOutcome{}, fmt.Errorf("move the copy to %s: %w", w.final, err)
	}
	w.placed = true
	return stepOutcome{note: w.final}, nil
}

// environment runs "uv sync --locked" in the version folder.
func (w *work) environment(ctx context.Context) (stepOutcome, error) {
	if !w.ch.NeedsEnvironment() {
		return stepOutcome{note: "This engine needs no Python environment.", skipped: true}, nil
	}
	if ec, ok := w.ch.(EnvironmentChannel); ok {
		return w.environmentCommands(ctx, ec)
	}
	env, err := uvEnv(w.in.environ(), w.in.layout)
	if err != nil {
		return stepOutcome{}, fmt.Errorf("build the environment of uv: %w", err)
	}
	res, err := w.in.runner.Run(ctx, Command{
		Program: w.uvExe, Args: []string{"sync", "--locked"}, Dir: w.final, Env: env,
		Timeout: envTimeout, LogFile: w.logFile(apitypes.EngineInstallStepEnvironment), OnTail: w.tail,
	})
	w.tail(res.Tail)
	switch {
	case ctx.Err() != nil:
		return stepOutcome{}, ctx.Err()
	case errors.Is(err, ErrRunTimeout):
		return stepOutcome{}, &failure{code: apitypes.InstallFailureEnvTimedOut, detail: w.in.scrub.joinTail(res.Tail),
			message: fmt.Sprintf("uv sync did not end in %d minutes. Spork ended it.", int(envTimeout.Minutes()))}
	case err != nil:
		return stepOutcome{}, fail(apitypes.InstallFailureEnvFailed, "uv could not run: %v", err)
	case res.ExitCode != 0:
		return stepOutcome{}, &failure{code: apitypes.InstallFailureEnvFailed, detail: w.in.scrub.joinTail(res.Tail),
			message: fmt.Sprintf("uv sync --locked ended with the code %d. The detail holds the end of its output.", res.ExitCode)}
	}
	return stepOutcome{note: "The Python environment is ready."}, nil
}

// doctor runs the engine's own check of the new copy. The check gets a
// port that the system gave free, so it touches no port in use.
func (w *work) doctor(ctx context.Context) (stepOutcome, error) {
	timeout := doctorTimeout
	if w.hasCheck {
		timeout = w.checkTimeout
		// The install never unloads, stops or waits for an instance to run the
		// check, so a busy machine skips it when the check needs an idle GPU.
		if w.checkIdle && w.in.host.Busy(ctx) {
			w.checkState, w.checkAt = checkNotRun, w.in.now().UTC()
			return stepOutcome{note: "Spork skipped the check: an instance runs or loads, and this check needs an idle GPU. Spork does not stop or wait for an instance.", skipped: true}, nil
		}
	}
	port, err := w.in.freePort()
	if err != nil {
		return stepOutcome{}, fmt.Errorf("find a free port for the check: %w", err)
	}
	cmd, err := w.ch.DoctorCommand(w.final, port, w.in.environ())
	if err != nil {
		return stepOutcome{}, fmt.Errorf("build the check of the copy: %w", err)
	}
	cmd.Timeout, cmd.LogFile, cmd.OnTail = timeout, w.logFile(apitypes.EngineInstallStepDoctor), w.tail
	_, answers := w.ch.(answerChannel)
	_, explains := w.ch.(doctorFailureChannel)
	if answers || explains {
		// The answer is read from standard output, which the log does not hold.
		cmd.StdoutFile = filepath.Join(w.in.layout.LogsDir(), "installs", w.j.id+"-"+apitypes.EngineInstallStepDoctor+".out")
	}
	res, err := w.in.runner.Run(ctx, cmd)
	if explains {
		// The person who reads the failure needs the lines of the check, and
		// the log holds only its standard error.
		res.Tail = append(outputLines(res.Stdout), res.Tail...)
	}
	w.tail(res.Tail)
	// The failed checks come first in the detail. The last lines of the output
	// may not reach a check that failed earlier in a long answer.
	var checks []string
	if fc, ok := w.ch.(failedChecksChannel); ok {
		checks = fc.failedChecks(res.Stdout)
	}
	detail := w.in.scrub.joinDetail(checks, res.Tail)
	switch {
	case ctx.Err() != nil:
		return stepOutcome{}, ctx.Err()
	case errors.Is(err, ErrRunTimeout):
		return stepOutcome{}, &failure{code: apitypes.InstallFailureDoctorTimedOut, detail: detail,
			message: fmt.Sprintf("The doctor of %s did not end in %s. Spork ended it.", w.ch.Engine(), durationText(timeout))}
	case err != nil:
		return stepOutcome{}, &failure{code: apitypes.InstallFailureDoctorFailed, detail: detail,
			message: fmt.Sprintf("The doctor of %s could not run: %v", w.ch.Engine(), err)}
	case res.ExitCode != 0:
		if explains {
			if err := w.ch.(doctorFailureChannel).doctorFailure(res); err != nil {
				return stepOutcome{}, err
			}
		}
		return stepOutcome{}, &failure{code: apitypes.InstallFailureDoctorFailed, detail: detail,
			message: fmt.Sprintf("The doctor of %s found a problem with the new copy (exit code %d). The detail holds its last lines.", w.ch.Engine(), res.ExitCode)}
	}
	if ac, ok := w.ch.(answerChannel); ok {
		if err := ac.checkAnswer(res.Stdout); err != nil {
			return stepOutcome{}, err
		}
	}
	w.checkState, w.checkAt = checkPassed, w.in.now().UTC()
	return stepOutcome{note: "The doctor of the engine passed."}, nil
}

// register probes the copy, records it as a managed copy, adds its folder
// to the engine folders, and removes the marker.
func (w *work) register(ctx context.Context) (stepOutcome, error) {
	inst, err := w.ch.Probe(ctx, w.final)
	if err != nil {
		return stepOutcome{}, fmt.Errorf("probe the new copy: %w", err)
	}
	if inst.Health == engine.HealthBroken {
		var problems []string
		for _, p := range inst.Problems {
			problems = append(problems, p.Message)
		}
		return stepOutcome{}, fail(apitypes.InstallFailureCopyBroken, "The new copy cannot run: %s", strings.Join(problems, " "))
	}
	inst.Managed = true
	// The hashes are the ones that the downloads computed, and the source is
	// the one that the release gave: release refuses an archive without one.
	var extras []LibraryCopy
	for i, x := range w.archive.Extras {
		extras = append(extras, LibraryCopy{Name: x.Name, SHA256: w.extraSHA[i]})
	}
	m := Managed{
		Channel: w.archive.Channel, Repo: w.repo.Name, Tag: w.archive.Tag, Commit: w.archive.Commit,
		Archive: w.archive.Name, ArchiveSHA256: w.archiveSHA,
		Checksum: w.archive.ChecksumSource, Extras: extras,
		Libraries: w.libs, LibrariesFrom: w.libsFrom, LibrariesPackage: w.libsPackage,
		LibrariesArchiveSHA256: w.libsArchiveSHA, UVVersion: w.uvVersion,
		Check: w.checkState, CheckAt: w.checkAt,
		InstalledAt: w.in.now().UTC(),
	}
	if rc, ok := w.ch.(recordChannel); ok {
		rc.recordFacts(w.archive, &m)
	}
	rec, err := w.in.host.Register(ctx, w.ch.Engine(), w.final, inst, m)
	if err != nil {
		return stepOutcome{}, fail(apitypes.InstallFailureRegister, "Spork could not record the new copy: %v", err)
	}
	w.copyID = rec.ID
	// The copy is recorded: from here on no cleanup may remove it.
	w.placed = false
	if err := os.Remove(filepath.Join(w.final, markerName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.in.log.Warn("the marker of a finished install stays", "folder", w.final, "error", err)
	}
	return stepOutcome{note: rec.ID}, nil
}

// cleanup removes the staging folder, and after a failure the version
// folder when it still holds the marker of this job.
func (w *work) cleanup(err error) {
	if rmErr := removeAllRetry(w.staging); rmErr != nil {
		w.in.log.Warn("the staging folder of an engine install stays", "folder", w.staging, "error", rmErr)
	}
	// The staging parent goes when it is empty.
	_ = os.Remove(filepath.Dir(w.staging))
	if err != nil && w.placed && markerHolds(w.final, w.j.id) {
		// A record may name the folder even when Register failed. Then the
		// copy stays, and only its marker goes.
		if w.in.recordedAt(w.ch.Engine(), w.final) {
			w.in.log.Warn("a record names the folder of a failed engine install, so the folder stays", "folder", w.final, "job", w.j.id)
			if rmErr := os.Remove(filepath.Join(w.final, markerName)); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
				w.in.log.Warn("the marker of a kept folder stays", "folder", w.final, "error", rmErr)
			}
			return
		}
		if rmErr := removeMarkedFolder(w.final); rmErr != nil {
			w.in.log.Warn("the folder of a failed engine install stays", "folder", w.final, "error", rmErr)
		}
	}
}

// callOnEnd calls the end hook. A panic in the hook is logged, and it does
// not stop the job from ending.
func (in *Installer) callOnEnd(snap apitypes.EngineInstall) {
	defer func() {
		if r := recover(); r != nil {
			in.log.Error("the end hook of an engine install panicked", "job", snap.ID, "panic", r)
		}
	}()
	in.onEnd(snap)
}

// finish switches the default when the request asked for it, records the
// end of the job, sends the last event and tells the follower.
func (in *Installer) finish(ctx context.Context, w *work, err error) {
	cancelled := err != nil && ctx.Err() != nil
	made, defaultErr := false, ""
	if err == nil && w.makeDefault {
		in.change(w.j, func(s *apitypes.EngineInstall) {
			setStepState(s, apitypes.EngineInstallStepMakeDefault, apitypes.EngineStepRunning, "")
		}, true)
		setCtx, end := context.WithTimeout(context.WithoutCancel(ctx), defaultTimeout)
		if derr := in.host.SetDefault(setCtx, w.ch.Engine(), w.copyID); derr != nil {
			defaultErr = in.scrub.scrub(cut(derr.Error(), maxMessageBytes))
		} else {
			made = true
		}
		end()
	}
	running := w.previousRoot != "" && in.host.RunsOn(w.ch.Engine(), w.previousRoot)
	ended := in.now().UTC()
	in.change(w.j, func(s *apitypes.EngineInstall) {
		s.EndedAt = &ended
		s.RunningOnPrevious = running
		switch {
		case err == nil:
			s.State = apitypes.EngineInstallDone
			s.CopyID, s.Folder = w.copyID, w.final
			s.MadeDefault, s.DefaultError = made, defaultErr
			if w.makeDefault && made {
				setStepState(s, apitypes.EngineInstallStepMakeDefault, apitypes.EngineStepDone, "")
			} else if w.makeDefault {
				setStepState(s, apitypes.EngineInstallStepMakeDefault, apitypes.EngineStepFailed, defaultErr)
			}
		case cancelled:
			step, _, _, _ := failureOf(err)
			s.State = apitypes.EngineInstallCancelled
			s.FailedStep, s.Code = step, apitypes.InstallFailureCancelled
			s.Message = "The install was cancelled. Spork removed what it had written."
			setStepState(s, step, apitypes.EngineStepFailed, "Cancelled.")
		default:
			step, code, message, detail := failureOf(err)
			s.State = apitypes.EngineInstallFailed
			s.FailedStep, s.Code, s.Message, s.Detail = step, code, in.scrub.scrub(message), detail
			setStepState(s, step, apitypes.EngineStepFailed, code)
		}
	}, true)
	snap := w.j.snapshot()
	if in.events != nil {
		in.events.Publish(apitypes.TopicEngineInstallFinished, snap)
	}
	in.log.Info("an engine install ended", "engine", snap.Engine, "version", snap.Version, "job", snap.ID,
		"state", snap.State, "step", snap.FailedStep, "code", snap.Code, "made_default", snap.MadeDefault)
	if in.onEnd != nil {
		in.callOnEnd(snap)
	}
}

// progress records the bytes of a download of a step.
func (w *work) progress(step string, done, total int64) {
	w.in.change(w.j, func(s *apitypes.EngineInstall) {
		if st := findStep(s, step); st != nil {
			st.DoneBytes, st.TotalBytes = done, total
		}
	}, false)
}

// tail records the last lines of the program that runs.
func (w *work) tail(lines []string) {
	if len(lines) == 0 {
		return
	}
	w.in.change(w.j, func(s *apitypes.EngineInstall) { s.LogTail = w.in.scrub.boundTail(lines) }, false)
}

// outputLines returns the lines of the standard output of a check. Bytes that
// are not UTF-8 become the replacement character.
func outputLines(out []byte) []string {
	text := strings.TrimSpace(strings.ToValidUTF8(string(out), "\uFFFD"))
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

// failedChecksChannel is the optional part of a channel that can name the
// failed checks in the answer of its doctor, one line for each.
type failedChecksChannel interface {
	failedChecks(answer []byte) []string
}

// failedChecks returns the failed checks in the answer of the doctor of Basalt.
func (c basaltChannel) failedChecks(answer []byte) []string { return basalt.FailedChecks(answer) }

// logFile returns the log of a program of a step.
func (w *work) logFile(step string) string {
	return filepath.Join(w.in.layout.LogsDir(), "installs", w.j.id+"-"+step+".log")
}

// sourceOrder returns the copies that can lend their libraries: the default
// copy first, then the others, each only when it can run.
func sourceOrder(records []Record, defaultID string) []Record {
	var out []Record
	for _, r := range records {
		if r.ID == defaultID && healthy(r) {
			out = append(out, r)
		}
	}
	for _, r := range records {
		if r.ID != defaultID && healthy(r) {
			out = append(out, r)
		}
	}
	return out
}

func healthy(r Record) bool { return r.Health == engine.HealthOK || r.Health == engine.HealthDegraded }

// allFiles reports whether dir holds each of the names as a plain file. A
// link is not a plain file.
func allFiles(dir string, names []string) bool {
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// sameResolvedFolder reports whether two folders are the same after their
// links are resolved. A folder that does not exist gives an error.
func sameResolvedFolder(a, b string) (bool, error) {
	ra, err := filepath.EvalSymlinks(a)
	if err != nil {
		return false, err
	}
	rb, err := filepath.EvalSymlinks(b)
	if err != nil {
		return false, err
	}
	return sameFolder(filepath.Clean(ra), filepath.Clean(rb)), nil
}

// copyFile copies src to the new file dst and returns the SHA-256 of the
// bytes. The source must be a regular file of at most limit bytes, checked
// on the open file, and the copy stops at limit+1 bytes, so a file that
// grows while it is read cannot pass the limit. It stops when ctx ends: a
// cuBLAS library has hundreds of MB.
func copyFile(ctx context.Context, src, dst string, limit int64) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", filepath.Base(src))
	}
	if info.Size() > limit {
		return "", fmt.Errorf("%s is larger than %d bytes", filepath.Base(src), limit)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	buf := make([]byte, 1<<20)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			out.Close()
			return "", err
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > limit {
				out.Close()
				return "", fmt.Errorf("%s grew beyond %d bytes while it was copied", filepath.Base(src), limit)
			}
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				return "", err
			}
			sum.Write(buf[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			return "", rerr
		}
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// hasMarker reports whether dir holds the marker of an install.
func hasMarker(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, markerName))
	return err == nil && info.Mode().IsRegular()
}

// markerHolds reports whether the marker in dir names the job.
func markerHolds(dir, jobID string) bool {
	b, err := os.ReadFile(filepath.Join(dir, markerName))
	return err == nil && string(b) == jobID
}

// unknownMarker is what a marker holds when its content cannot be read. It
// names no job, and hasMarker takes any regular file.
const unknownMarker = "unknown-job"

// removeMarkedFolder removes a version folder that holds the marker of an
// install. It removes everything else first and the marker last. A folder
// that cannot be removed, or a daemon that stops in the middle, keeps its
// marker. Then the next install or the next start of the daemon removes what
// is left (D1618).
func removeMarkedFolder(dir string) error {
	markerPath := filepath.Join(dir, markerName)
	content, err := os.ReadFile(markerPath)
	if err != nil || len(content) == 0 {
		content = []byte(unknownMarker)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read the folder %s: %w", dir, err)
	}
	var errs []error
	for _, e := range entries {
		if e.Name() == markerName {
			continue
		}
		if err := removeAllRetry(filepath.Join(dir, e.Name())); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the marker of %s: %w", dir, err)
	}
	if err := removeAllRetry(dir); err != nil {
		// The folder is empty now, so only a lock on the folder itself
		// gets here. The marker comes back, as the folder still stays.
		if rErr := restoreMarker(dir, string(content)); rErr != nil {
			return errors.Join(err, rErr)
		}
		return err
	}
	return nil
}

// restoreMarker writes the marker of the job jobID into dir. A folder that no
// longer exists is not an error: there is nothing to mark.
func restoreMarker(dir, jobID string) error {
	err := os.WriteFile(filepath.Join(dir, markerName), []byte(jobID), 0o600)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("write the marker again: %w", err)
	}
	return nil
}

// removeAllRetry removes path and everything under it. A process that was
// just ended can hold its files for a moment on Windows (FN-16), so it
// tries again a few times.
func removeAllRetry(path string) error {
	var err error
	for i := range 5 {
		if err = os.RemoveAll(path); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 200 * time.Millisecond)
	}
	return err
}

// driverBranch returns the branch of an NVIDIA driver version such as
// "621.12".
func driverBranch(version string) (int, bool) {
	branch, _, _ := strings.Cut(strings.TrimSpace(version), ".")
	n, err := strconv.Atoi(branch)
	return n, err == nil && n > 0
}

// sizeText returns a size as the command line shows it.
func sizeText(n int64) string {
	if s, ok := units.Bytes(n); ok {
		return s.String()
	}
	return strconv.FormatInt(n, 10) + " bytes"
}

// resolveExisting returns p with the links of its longest existing part
// resolved. The part that does not exist yet is added as it is.
func resolveExisting(p string) (string, error) {
	p = filepath.Clean(p)
	var rest []string
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			slices.Reverse(rest)
			return filepath.Join(append([]string{resolved}, rest...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", err
		}
		rest = append(rest, filepath.Base(p))
		p = parent
	}
}

// checkContained reports whether dir, with its links resolved, lies inside
// the home folder of Spork, with the links of the home resolved too. The
// check runs before anything is written.
func (in *Installer) checkContained(dir string) error {
	home, err := resolveExisting(in.layout.Home)
	if err != nil {
		return fmt.Errorf("resolve the home folder of Spork: %w", err)
	}
	target, err := resolveExisting(dir)
	if err != nil {
		return fmt.Errorf("resolve the folder %s: %w", dir, err)
	}
	rel, err := filepath.Rel(home, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fail(apitypes.InstallFailurePathOutsideHome,
			"The folder %s is outside the home folder of Spork, so the install stops. Remove the link that leads out of the home, then try again.", dir)
	}
	return nil
}

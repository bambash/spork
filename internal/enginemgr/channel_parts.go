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
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// The bounds of what a channel may give beyond Channel. The install reads each
// value once, before anything runs, and refuses a value outside its bound.
const (
	// minEnvTimeout and maxEnvTimeout bound the time of the environment of a
	// copy, for all its commands together.
	minEnvTimeout = time.Minute
	maxEnvTimeout = 2 * time.Hour
	// minCheckTimeout and maxCheckTimeout bound the time of the check of a copy.
	minCheckTimeout = 10 * time.Second
	maxCheckTimeout = 15 * time.Minute
	// maxEnvBytes bounds the space that a channel names for its environment.
	maxEnvBytes = 64 << 30
	// maxInnerFiles is the most files that one archive names inside it.
	maxInnerFiles = 16
	// maxInnerPathBytes bounds the relative path of a file inside an archive.
	maxInnerPathBytes = 260
	// maxInnerBytes bounds the size of a file inside an archive that the
	// install reads to check its hash.
	maxInnerBytes = 4 << 30
	// maxFactHosts is the most hosts that the facts of an engine name.
	maxFactHosts = 16
)

// hostText is a host name: labels of letters, digits and hyphens, joined by
// dots. It holds no port, no user and no path.
var hostText = regexp.MustCompile(`^(?i:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)(?:\.(?i:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?))*$`)

// EnvCommand is one run of a program in the environment of a copy. Args holds
// one element per argument, and Args[0] is the uv program that the install
// resolved. The install refuses any other first element, so a channel cannot
// make it run another program.
type EnvCommand struct {
	Args []string
	// Note is what the step shows of the command when it ends well. It may be
	// empty.
	Note string
}

// EnvironmentChannel is the optional part of Channel for a copy whose
// environment has commands of its own. A channel without it keeps "uv sync
// --locked", the default limit and the default space.
type EnvironmentChannel interface {
	// EnvironmentCommands returns the commands that make the environment of the
	// copy at root. The install runs them in order in the folder of root, with
	// the environment of uv, and uvExe is the uv program that it resolved.
	EnvironmentCommands(root, uvExe string) ([]EnvCommand, error)
	// EnvironmentBytes is the space that the environment needs. It is above 0
	// and at most 64 GiB, and the free-space check counts it before any download.
	EnvironmentBytes() int64
	// EnvironmentTimeout is the time that all the commands together may run. It
	// is at least 1 minute and at most 2 hours.
	EnvironmentTimeout() time.Duration
}

// CheckChannel is the optional part of Channel that sets the limit of the
// check of a copy, and says whether the check needs an idle GPU.
type CheckChannel interface {
	// CheckTimeout is the time that the check may run. It is at least 10
	// seconds and at most 15 minutes.
	CheckTimeout() time.Duration
	// CheckNeedsIdleGPU reports whether the check needs the GPU to itself. When
	// it does and an instance runs, loads or is queued, the step is skipped.
	CheckNeedsIdleGPU() bool
}

// InstallFacts are the facts that a channel gives for a confirmation before an
// install. The install checks them; nothing reads them yet.
type InstallFacts struct {
	// Advanced marks an engine that the owner must choose on purpose.
	Advanced bool
	// NeedsConfirm says that the owner confirms the install before it starts.
	NeedsConfirm bool
	// PackageBytes is the download of the packages, and DiskBytes the space
	// that the copy takes. Neither is negative.
	PackageBytes int64
	DiskBytes    int64
	// Minutes is the time that the install takes. It is not negative.
	Minutes int
	// Hosts are the host names that the install contacts, at most 16.
	Hosts []string
}

// InstallFactsChannel is the optional part of Channel that gives the facts of
// an install.
type InstallFactsChannel interface {
	InstallFacts() InstallFacts
}

// InnerFile is a file that an archive must hold, at a relative path inside
// the copy, with its SHA-256. The install checks it after the layout check and
// before anything from the archive is moved to its final place.
type InnerFile struct {
	Path, SHA256 string
}

// checkParts reads the limits and the facts that the channel gives, and
// refuses a value outside its bound. It runs first, before the release is read,
// so a bad channel runs nothing.
func (w *work) checkParts() error {
	if ec, ok := w.ch.(EnvironmentChannel); ok {
		if err := checkEnvLimits(ec.EnvironmentTimeout(), ec.EnvironmentBytes()); err != nil {
			return err
		}
	}
	if cc, ok := w.ch.(CheckChannel); ok {
		if err := checkCheckTimeout(cc.CheckTimeout()); err != nil {
			return err
		}
	}
	if fc, ok := w.ch.(InstallFactsChannel); ok {
		return checkInstallFacts(fc.InstallFacts())
	}
	return nil
}

// checkEnvLimits checks the time and the space of the environment of a copy.
func checkEnvLimits(timeout time.Duration, bytes int64) error {
	if timeout < minEnvTimeout || timeout > maxEnvTimeout {
		return fail(apitypes.InstallFailureInternal,
			"The environment of the engine has a time limit of %s. Spork takes a limit from 1 minute to 2 hours.", durationText(timeout))
	}
	if bytes <= 0 || bytes > maxEnvBytes {
		return fail(apitypes.InstallFailureInternal,
			"The environment of the engine names %d bytes. Spork takes a size from 1 byte to 64 GiB.", bytes)
	}
	return nil
}

// checkCheckTimeout checks the time of the check of a copy.
func checkCheckTimeout(timeout time.Duration) error {
	if timeout < minCheckTimeout || timeout > maxCheckTimeout {
		return fail(apitypes.InstallFailureInternal,
			"The check of the engine has a time limit of %s. Spork takes a limit from 10 seconds to 15 minutes.", durationText(timeout))
	}
	return nil
}

// checkInstallFacts checks the facts of an install: no negative size or time,
// at most 16 hosts, and each host a plain host name.
func checkInstallFacts(f InstallFacts) error {
	if f.PackageBytes < 0 || f.DiskBytes < 0 || f.Minutes < 0 {
		return fail(apitypes.InstallFailureInternal, "The facts of the engine name a negative size or time.")
	}
	if len(f.Hosts) > maxFactHosts {
		return fail(apitypes.InstallFailureInternal, "The facts of the engine name %d hosts. Spork takes at most %d.", len(f.Hosts), maxFactHosts)
	}
	for _, h := range f.Hosts {
		if len(h) > 253 || !hostText.MatchString(h) {
			return fail(apitypes.InstallFailureInternal, "The facts of the engine name the host %q, which is not a plain host name.", h)
		}
	}
	return nil
}

// environmentBytes returns the space that the environment of the copy needs.
func (w *work) environmentBytes() int64 {
	if ec, ok := w.ch.(EnvironmentChannel); ok {
		return ec.EnvironmentBytes()
	}
	return envBound
}

// environmentCommands runs the commands that the channel gives, one after the
// other, in the version folder, with the environment of uv. The commands are
// checked before the first one runs. The whole step has the time limit of the
// channel. A command that fails, a time limit and a cancel stop the step. The
// caller removes the version folder then.
func (w *work) environmentCommands(ctx context.Context, ec EnvironmentChannel) (stepOutcome, error) {
	cmds, err := ec.EnvironmentCommands(w.final, w.uvExe)
	if err != nil {
		return stepOutcome{}, fmt.Errorf("build the environment of %s: %w", w.ch.Engine(), err)
	}
	for i, c := range cmds {
		if len(c.Args) == 0 || c.Args[0] != w.uvExe {
			return stepOutcome{}, fail(apitypes.InstallFailureInternal,
				"The environment command %d of %s does not start with the uv that Spork installed, so Spork does not run it.", i+1, w.ch.Engine())
		}
	}
	env, err := uvEnv(w.in.environ(), w.in.layout)
	if err != nil {
		return stepOutcome{}, fmt.Errorf("build the environment of uv: %w", err)
	}
	timeout := ec.EnvironmentTimeout()
	stepCtx, end := context.WithTimeout(ctx, timeout)
	defer end()
	var notes []string
	for i, c := range cmds {
		step := fmt.Sprintf("%s-%d", apitypes.EngineInstallStepEnvironment, i+1)
		res, err := w.in.runner.Run(stepCtx, Command{
			Program: c.Args[0], Args: c.Args[1:], Dir: w.final, Env: env,
			Timeout: timeout, LogFile: w.logFile(step), OnTail: w.tail,
		})
		w.tail(res.Tail)
		switch {
		case ctx.Err() != nil:
			return stepOutcome{}, ctx.Err()
		case err != nil && (errors.Is(err, ErrRunTimeout) || stepCtx.Err() != nil):
			return stepOutcome{}, &failure{code: apitypes.InstallFailureEnvTimedOut, detail: w.in.scrub.joinTail(res.Tail),
				message: fmt.Sprintf("The environment of %s did not end in %s. Spork ended it.", w.ch.Engine(), durationText(timeout))}
		case err != nil:
			return stepOutcome{}, fail(apitypes.InstallFailureEnvFailed, "uv could not run: %v", err)
		case res.ExitCode != 0:
			return stepOutcome{}, &failure{code: apitypes.InstallFailureEnvFailed, detail: w.in.scrub.joinTail(res.Tail),
				message: fmt.Sprintf("The environment command %d of %s ended with the code %d. The detail holds the end of its output.", i+1, w.ch.Engine(), res.ExitCode)}
		}
		if c.Note != "" {
			notes = append(notes, c.Note)
		}
	}
	if len(notes) == 0 {
		notes = []string{"The Python environment is ready."}
	}
	return stepOutcome{note: strings.Join(notes, " ")}, nil
}

// checkInner checks the files that a release names inside its archive: each
// path is a plain relative path, with at most 16 files and no name twice, and
// each SHA-256 is well formed. It returns the files with the hashes in lower
// case.
func checkInner(files []InnerFile) ([]InnerFile, error) {
	if len(files) > maxInnerFiles {
		return nil, fail(apitypes.InstallFailureManifestUnreadable,
			"The release names %d files inside the archive. Spork takes at most %d.", len(files), maxInnerFiles)
	}
	seen := make(map[string]bool, len(files))
	out := make([]InnerFile, 0, len(files))
	for _, f := range files {
		if reason := plainInnerPath(f.Path); reason != "" {
			return nil, fail(apitypes.InstallFailureManifestUnreadable,
				"The release names the file %q inside the archive, which %s.", f.Path, reason)
		}
		key := strings.ToLower(f.Path)
		if seen[key] {
			return nil, fail(apitypes.InstallFailureLayoutWrong,
				"The release names the file %s inside the archive more than once, or with another letter case.", f.Path)
		}
		seen[key] = true
		sum, err := checkedHash(f.SHA256, f.Path)
		if err != nil {
			return nil, err
		}
		out = append(out, InnerFile{Path: f.Path, SHA256: sum})
	}
	return out, nil
}

// plainInnerPath returns why p cannot be the relative path of a file inside
// an archive, or "" when it can. Each part of the path follows the rule of an
// archive name, so no part is a device, a dot, or a name that Windows changes.
func plainInnerPath(p string) string {
	switch {
	case p == "":
		return "is empty"
	case len(p) > maxInnerPathBytes:
		return fmt.Sprintf("is longer than %d bytes", maxInnerPathBytes)
	case strings.HasPrefix(p, "/"):
		return "is not a relative path"
	case strings.ContainsRune(p, ':'):
		return "holds a colon"
	case strings.ContainsRune(p, '\\'):
		return "holds a backslash; write the path with forward slashes"
	}
	for _, part := range strings.Split(p, "/") {
		if reason := plainArchiveName(part); reason != "" {
			return "has a part that " + reason
		}
	}
	return ""
}

// checkInnerFiles checks the files that the archive must hold inside root. A
// missing file, a link, a file that leads out of root, and a file that is
// larger than 4 GiB stop the install with layout_wrong. A file whose SHA-256
// differs stops it with hash_mismatch. Nothing is run or moved here.
func checkInnerFiles(root string, files []InnerFile) error {
	if len(files) == 0 {
		return nil
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fail(apitypes.InstallFailureLayoutWrong, "Spork could not read the unpacked archive: %v", err)
	}
	for _, f := range files {
		p := filepath.Join(root, filepath.FromSlash(f.Path))
		info, err := os.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return fail(apitypes.InstallFailureLayoutWrong, "The archive holds no %s, which the release names.", f.Path)
		case err != nil:
			return fail(apitypes.InstallFailureLayoutWrong, "Spork could not read %s in the archive: %v", f.Path, err)
		case !info.Mode().IsRegular():
			return fail(apitypes.InstallFailureLayoutWrong, "The archive holds %s as a link or as something that is not a file. Spork reads only plain files.", f.Path)
		}
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil || !insideFolder(rootReal, resolved) {
			return fail(apitypes.InstallFailureLayoutWrong, "The archive holds %s behind a link that leads out of the archive.", f.Path)
		}
		sum, err := hashFile(resolved)
		if err != nil {
			return fail(apitypes.InstallFailureLayoutWrong, "Spork could not read %s in the archive: %v", f.Path, err)
		}
		if sum != f.SHA256 {
			return fail(apitypes.InstallFailureHashMismatch,
				"The file %s in the archive does not have the SHA-256 that the release names.", f.Path)
		}
	}
	return nil
}

// insideFolder reports whether p lies in folder. Both must be resolved already.
func insideFolder(folder, p string) bool {
	rel, err := filepath.Rel(folder, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// hashFile returns the SHA-256 of the file in lower case. The read stops at
// maxInnerBytes: a larger file is an error.
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() > maxInnerBytes {
		return "", fmt.Errorf("the file is larger than %d bytes", int64(maxInnerBytes))
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxInnerBytes+1))
	if err != nil {
		return "", err
	}
	if n > maxInnerBytes {
		return "", fmt.Errorf("the file grew beyond %d bytes while it was read", int64(maxInnerBytes))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// durationText returns a time as the messages show it, in whole minutes or in
// seconds below a minute.
func durationText(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	}
	return fmt.Sprintf("%d minutes", int(d.Minutes()))
}

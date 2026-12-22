package enginemgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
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
	// maxEnvCommands, maxEnvArgs and maxEnvArgBytes bound the commands of the
	// environment: how many, how many arguments each, and how long an argument.
	maxEnvCommands = 16
	maxEnvArgs     = 64
	maxEnvArgBytes = 8 << 10
	// checkNotRun and checkPassed are the check states that a record keeps.
	checkNotRun = "not_run"
	checkPassed = "passed"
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
// install. The releases answer and the install read them: the answer shows
// them, and the install refuses an engine that needs a confirmation without
// one. The byte and minute fields are estimates.
type InstallFacts struct {
	// Advanced marks an engine that the owner must choose on purpose.
	Advanced bool
	// NeedsConfirm says that the owner confirms the install before it starts.
	NeedsConfirm bool
	// PackageBytes is the estimated download of the packages, and DiskBytes
	// the estimated space that the copy takes. Neither is negative.
	PackageBytes int64
	DiskBytes    int64
	// Minutes is the estimated time that the install takes. It is not negative.
	Minutes int
	// Hosts are the host names that the install contacts, at most 16.
	Hosts []string
	// UnpinnedPackages is true when the install gets packages that are pinned
	// by version and not by hash. The index of each package gives its hash,
	// and uv checks that hash.
	UnpinnedPackages bool
}

// InstallFactsChannel is the optional part of Channel that gives the facts of
// an install.
type InstallFactsChannel interface {
	InstallFacts() InstallFacts
}

// readFacts reads the facts of the channel once. It reports false for a channel
// without the part.
func readFacts(ch Channel) (InstallFacts, bool) {
	fc, ok := ch.(InstallFactsChannel)
	if !ok {
		return InstallFacts{}, false
	}
	return fc.InstallFacts(), true
}

// PlatformChannel is the optional part of Channel for an engine whose
// releases cover some systems only. A channel without it covers every system.
type PlatformChannel interface {
	// CoversPlatform reports whether the engine has releases for the platform,
	// in the form that Platform returns.
	CoversPlatform(platform string) bool
}

// covers reports whether the channel has releases for the platform.
func covers(ch Channel, platform string) bool {
	pc, ok := ch.(PlatformChannel)
	return !ok || pc.CoversPlatform(platform)
}

// engineFacts returns the facts of the channel when they pass the check. A
// channel without the part has no facts: nothing needs a confirmation and no
// host is named. A channel whose facts fail the check gives the zero facts.
func engineFacts(ch Channel) InstallFacts {
	f, ok := readFacts(ch)
	if !ok || checkInstallFacts(f) != nil {
		return InstallFacts{}
	}
	return f
}

// wire returns the facts in the form of the API. The hosts are sorted, and the
// list is never null, so the answer holds an empty list for an engine without
// hosts.
func (f InstallFacts) wire() apitypes.EngineInstallFacts {
	hosts := slices.Clone(f.Hosts)
	if hosts == nil {
		hosts = []string{}
	}
	slices.Sort(hosts)
	return apitypes.EngineInstallFacts{
		Advanced: f.Advanced, NeedsConfirm: f.NeedsConfirm,
		DownloadBytes: f.PackageBytes, DiskBytes: f.DiskBytes, Minutes: f.Minutes,
		Hosts: hosts, UnpinnedPackages: f.UnpinnedPackages,
	}
}

// InnerFile is a file that an archive must hold, at a relative path inside
// the copy, with its SHA-256. The install checks it after the layout check and
// before anything from the archive is moved to its final place.
type InnerFile struct {
	Path, SHA256 string
}

// checkParts reads each value that the channel gives for the parts once,
// checks it, and keeps it on the job. The later steps use the kept values and
// never ask the channel again. It runs first, before the release is read, so a
// bad channel runs nothing.
func (w *work) checkParts() error {
	if ec, ok := w.ch.(EnvironmentChannel); ok {
		timeout, bytes := ec.EnvironmentTimeout(), ec.EnvironmentBytes()
		if err := checkEnvLimits(w.in.envMinTimeout, timeout, bytes); err != nil {
			return err
		}
		w.envTimeout, w.envBytes, w.hasEnv = timeout, bytes, true
	}
	if cc, ok := w.ch.(CheckChannel); ok {
		timeout, idle := cc.CheckTimeout(), cc.CheckNeedsIdleGPU()
		if err := checkCheckTimeout(timeout); err != nil {
			return err
		}
		w.checkTimeout, w.checkIdle, w.hasCheck = timeout, idle, true
	}
	if w.read != nil {
		if err := checkInstallFacts(*w.read); err != nil {
			return err
		}
		f := *w.read
		w.facts = &f
	}
	return nil
}

// checkEnvLimits checks the time and the space of the environment of a copy.
// The time is at least lowest and at most 2 hours. The installer passes
// minEnvTimeout as lowest; a test may pass a lower one.
func checkEnvLimits(lowest, timeout time.Duration, bytes int64) error {
	if timeout < lowest || timeout > maxEnvTimeout {
		return fail(apitypes.InstallFailureInternal,
			"The environment of the engine has a time limit of %s. Spork takes a limit from %s to 2 hours.", durationText(timeout), durationText(lowest))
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
		if len(h) > 253 || !hostText.MatchString(h) || !strings.ContainsAny(h, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") || net.ParseIP(h) != nil {
			return fail(apitypes.InstallFailureInternal, "The facts of the engine name the host %q, which is not a plain host name.", h)
		}
	}
	return nil
}

// checkEnvCommands checks the commands of the environment before the first one
// runs: at least one, at most 16; each with at most 64 arguments; each argument
// at most 8 KiB and free of NUL; and each first element is the uv that the
// install resolved. A path that names uv another way, with a ".." part or in
// another letter case, is refused, because only the exact path is the one.
func checkEnvCommands(cmds []EnvCommand, uvExe string) error {
	if len(cmds) == 0 {
		return fail(apitypes.InstallFailureInternal, "The environment of the engine has no command, so it is not ready.")
	}
	if len(cmds) > maxEnvCommands {
		return fail(apitypes.InstallFailureInternal, "The environment of the engine has %d commands. Spork takes at most %d.", len(cmds), maxEnvCommands)
	}
	for i, c := range cmds {
		if len(c.Args) > maxEnvArgs {
			return fail(apitypes.InstallFailureInternal, "The environment command %d has %d arguments. Spork takes at most %d.", i+1, len(c.Args), maxEnvArgs)
		}
		for _, a := range c.Args {
			if len(a) > maxEnvArgBytes {
				return fail(apitypes.InstallFailureInternal, "An argument of the environment command %d is longer than %d bytes.", i+1, maxEnvArgBytes)
			}
			if strings.IndexByte(a, 0) >= 0 {
				return fail(apitypes.InstallFailureInternal, "An argument of the environment command %d holds a NUL byte.", i+1)
			}
		}
		if len(c.Args) == 0 || c.Args[0] != uvExe {
			return fail(apitypes.InstallFailureInternal,
				"The environment command %d does not start with the uv that Spork installed, so Spork does not run it.", i+1)
		}
	}
	return nil
}

// uvEnvChannel is the optional part of Channel whose uv commands take an
// environment of its own. A channel without it gets uvEnv.
type uvEnvChannel interface {
	// uvEnvironment returns the environment of each uv command of the copy,
	// built from base and the folders of layout.
	uvEnvironment(base []string, layout config.Layout) ([]string, error)
}

// homeChannel is the optional part of Channel that refuses the Spork home
// before anything is downloaded, when the home holds a character that the
// channel's commands cannot take. It gets the home, and returns an error that
// names no path.
type homeChannel interface {
	checkHome(home string) error
}

// recordChannel is the optional part of Channel that adds its own facts to the
// record of a copy, after the install has checked them.
type recordChannel interface {
	recordFacts(a Archive, m *Managed)
}

// answerChannel is the optional part of Channel whose check writes its answer
// on standard output. The install calls checkAnswer after the exit code is 0,
// with the standard output of the check, bounded. The check passes only when
// checkAnswer returns nil.
type answerChannel interface {
	checkAnswer(stdout []byte) error
}

// commandEnv returns the environment of the uv commands of the environment
// step. A channel that gives its own environment takes precedence.
func (w *work) commandEnv(ec EnvironmentChannel) ([]string, error) {
	var env []string
	var err error
	if uc, ok := ec.(uvEnvChannel); ok {
		env, err = uc.uvEnvironment(w.in.environ(), w.in.layout)
	} else {
		env, err = uvEnv(w.in.environ(), w.in.layout)
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range env {
		if name, refused := refusedUVName(entry); refused {
			return nil, fail(apitypes.InstallFailureInternal,
				"The environment of uv holds %s, which Spork does not pass to uv. The install stops before uv runs.", name)
		}
	}
	return env, nil
}

// uvSetNames are the variables with the UV_ prefix that the install itself
// sets for uv. No other UV_ variable reaches a command.
var uvSetNames = []string{
	"UV_NO_CONFIG", "UV_NO_PROGRESS", "UV_PYTHON_PREFERENCE", "UV_CACHE_DIR", "UV_PYTHON_INSTALL_DIR",
}

// refusedUVName reports whether an entry of NAME=value may not reach a uv
// command: a UV_ variable that the install does not set, any PIP_, PYTHON,
// VIRTUAL_ENV or CONDA_ variable, and any name that reads like a credential.
// It returns the name, never the value.
func refusedUVName(entry string) (string, bool) {
	name, _, _ := strings.Cut(entry, "=")
	upper := strings.ToUpper(name)
	switch {
	case strings.HasPrefix(upper, "UV_"):
		return name, !slices.Contains(uvSetNames, upper)
	case strings.HasPrefix(upper, "PIP_"), strings.HasPrefix(upper, "PYTHON"),
		upper == "VIRTUAL_ENV", strings.HasPrefix(upper, "CONDA_"):
		return name, true
	case strings.Contains(upper, "TOKEN"), strings.Contains(upper, "SECRET"),
		strings.Contains(upper, "PASSWORD"), strings.Contains(upper, "_KEY"), strings.HasSuffix(upper, "KEY"):
		return name, true
	}
	return "", false
}

// environmentCommands runs the commands that the channel gives, one after the
// other, in the version folder, with the environment of uv. The commands are
// checked before the first one runs. The whole step has the time limit that
// checkParts kept. A command that fails, a time limit and a cancel stop the
// step. The caller removes the version folder then.
func (w *work) environmentCommands(ctx context.Context, ec EnvironmentChannel) (stepOutcome, error) {
	cmds, err := ec.EnvironmentCommands(w.final, w.uvExe)
	if err != nil {
		return stepOutcome{}, fmt.Errorf("build the environment of %s: %w", w.ch.Engine(), err)
	}
	if err := checkEnvCommands(cmds, w.uvExe); err != nil {
		return stepOutcome{}, err
	}
	env, err := w.commandEnv(ec)
	if err != nil {
		return stepOutcome{}, fmt.Errorf("build the environment of uv: %w", err)
	}
	timeout := w.envTimeout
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
// missing file, a link, a file that leads out of root, a folder, and a file
// that is larger than 4 GiB stop the install with layout_wrong. A file whose
// SHA-256 differs stops it with hash_mismatch. A cancel of ctx ends the check
// with the error of ctx. Nothing is run or moved here.
func checkInnerFiles(ctx context.Context, root string, files []InnerFile) error {
	if len(files) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fail(apitypes.InstallFailureLayoutWrong, "Spork could not read the unpacked archive: %v", err)
	}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := filepath.Join(root, filepath.FromSlash(f.Path))
		info, err := os.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return fail(apitypes.InstallFailureLayoutWrong, "The archive holds no %s, which the release names.", f.Path)
		case err != nil:
			return fail(apitypes.InstallFailureLayoutWrong, "Spork could not read %s in the archive: %v", f.Path, err)
		case !info.Mode().IsRegular():
			return fail(apitypes.InstallFailureLayoutWrong, "The archive holds %s as a link, a folder or something that is not a file. Spork reads only plain files.", f.Path)
		}
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil || !insideFolder(rootReal, resolved) {
			return fail(apitypes.InstallFailureLayoutWrong, "The archive holds %s behind a link that leads out of the archive.", f.Path)
		}
		sum, err := hashFile(ctx, resolved)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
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

// hashReadPiece is how much of a file one read takes. The context is checked
// between the pieces, as copyFile does.
const hashReadPiece = 1 << 20

// hashFile returns the SHA-256 of the file in lower case. The read stops at
// maxInnerBytes: a larger file is an error. It returns the error of ctx when
// ctx ends during the read.
func hashFile(ctx context.Context, path string) (string, error) {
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
	buf := make([]byte, hashReadPiece)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > maxInnerBytes {
				return "", fmt.Errorf("the file grew beyond %d bytes while it was read", int64(maxInnerBytes))
			}
			h.Write(buf[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// durationText returns a time as the messages show it: whole minutes, or
// seconds below a minute. One unit of one is singular.
func durationText(d time.Duration) string {
	if d < time.Minute {
		return countText(int(d.Seconds()), "second")
	}
	return countText(int(d.Minutes()), "minute")
}

// countText returns n and the unit, singular for one.
func countText(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

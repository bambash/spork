package enginemgr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/winsys"
)

const (
	// maxJobs is the most jobs that the list keeps. The oldest ended job
	// leaves first.
	maxJobs = 20
	// maxReleases is the most releases that a list of releases holds.
	maxReleases = 30
	// maxNotesBytes bounds the release notes of one release.
	maxNotesBytes = 16 << 10
	// cancelWait is how long Cancel waits for a job to end.
	cancelWait = 15 * time.Second
	// stagingName is the folder of the running installs in the engines
	// folder. It is on the volume of the version folders, so the last move
	// is one rename.
	stagingName = ".staging"
	// markerName is the file in a version folder while its install runs. A
	// start of the daemon removes a version folder that still holds it and
	// has no record.
	markerName = ".spork-installing"
)

// reservedPorts are the ports that Spork itself uses by default and that
// common local servers use. The doctor of an engine never gets one to
// check.
var reservedPorts = []int{7775, 7776, 8000, 8001, 8765}

// versionPattern is the text of a release version without its "v".
var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z]+(?:\.[0-9A-Za-z]+)*)?$`)

// buildPattern is the text of a build tag: the letter b, a build number and up
// to four parts of letters and digits, as in "b13559" or "b13171-mix-ed41b12".
var buildPattern = regexp.MustCompile(`^b\d+(?:-[0-9A-Za-z]+){0,4}$`)

// maxVersionBytes bounds the length of a version, which is a folder name.
const maxVersionBytes = 64

// isSemver reports whether v is a version of three numbers, such as "1.2.3" or
// "1.2.3-rc.1".
func isSemver(v string) bool { return len(v) <= maxVersionBytes && versionPattern.MatchString(v) }

// ValidVersion reports whether v is a version that a channel may name: a
// version of three numbers, such as "1.2.3" or "1.2.3-rc.1", or a build tag,
// such as "b13559". Only the characters of these forms appear in a folder
// name, so the version is safe as a path part of the install folder. A channel
// still decides which of these forms it accepts, through ReleaseVersion.
func ValidVersion(v string) bool {
	return isSemver(v) || (len(v) <= maxVersionBytes && buildPattern.MatchString(v))
}

// Platform returns the name of this system in the form of the release
// manifests: windows-arm64, windows-x64, linux-arm64 or linux-x64, or
// GOOS-GOARCH for another system.
func Platform() string {
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	return runtime.GOOS + "-" + arch
}

// Host is what an install job asks of the daemon. The daemon implements
// it over the record of the copies, the engine folders and the fleet. The
// job never stops, starts or probes an engine instance through it.
type Host interface {
	// Copies returns the records of the copies of the engine in the
	// folders of engines.dirs, and the ID of the default copy or "".
	Copies(id engine.ID) (records []Record, defaultID string)
	// RecordsKnown returns nil when the records of the copies are known, and
	// the *store.NotReadError of the record file when they are not. An
	// install that cannot be recorded is refused before it downloads, and a
	// cleanup keeps every version folder while the records are unknown.
	RecordsKnown() error
	// Register adds dir to engines.dirs and records the copy as a managed
	// copy. Register either records the copy and returns nil, or returns an
	// error. After an error the copy may or may not be recorded, so the
	// caller asks Copies before it removes the folder.
	Register(ctx context.Context, id engine.ID, dir string, inst engine.Installation, m Managed) (Record, error)
	// SetDefault makes the copy the default copy of its engine, as the
	// route of the default does. It stops nothing.
	SetDefault(ctx context.Context, id engine.ID, copyID string) error
	// RunsOn reports whether an instance of the engine runs from root.
	RunsOn(id engine.ID, root string) bool
	// DriverVersion returns the NVIDIA driver version that the machine
	// profile reports, or "" when it is not known.
	DriverVersion(ctx context.Context) string
	// Busy reports whether an instance of any engine runs, loads or is queued.
	// It only reads: the job calls it before a check that needs an idle GPU,
	// and it never waits for the instances.
	Busy(ctx context.Context) bool
}

// InstallOptions are the dependencies of an Installer.
type InstallOptions struct {
	// Layout gives the engines, tools, cache and logs folders of the home.
	Layout config.Layout
	// Channels are the release channels, one for each engine that Spork
	// can install.
	Channels []Channel
	// Host is the daemon side.
	Host Host
	// Fetch reads the feeds, the manifests and the archives. Its cache
	// folder keeps the answers of the feeds.
	Fetch *fetch.Client
	// Cached reads the feeds from the cache only: a Client with the same
	// cache folder and Offline set.
	Cached *fetch.Client
	// Runner runs uv and the doctor of an engine. Nil means
	// NewProcRunner(Procs).
	Runner Runner
	// Procs starts the processes when Runner is nil.
	Procs *proc.Manager
	// Platform is the name of this system in the manifests. Empty means
	// Platform().
	Platform string
	// UVPins are the pinned uv archives by platform. Nil means
	// DefaultUVPins().
	UVPins map[string]UVPin
	// LibraryPins are the pinned archives of the libraries that a channel
	// needs beside its program, by platform. The install downloads one only
	// when no known copy has the libraries. Nil means DefaultLibraryPins().
	LibraryPins map[string]LibraryPin
	// SystemLibraries reports whether the loader of the system finds each of
	// the names for the platform. Nil reads the loader cache of the system.
	// A test sets it, so no test reads the real cache.
	SystemLibraries func(names []string) bool
	// FreeSpace returns the free bytes of the volume of a folder. Nil asks
	// the system. An error skips the check.
	FreeSpace func(dir string) (uint64, error)
	// FreePort returns a TCP port that is free on 127.0.0.1. Nil asks the
	// system.
	FreePort func() (int, error)
	// Environ returns the environment of Spork. Nil means os.Environ.
	Environ func() []string
	// Events gets the events of the jobs. Nil sends none.
	Events events.Publisher
	// OnEnd, when set, gets each job when it ends, after its last event. It
	// runs on the goroutine of the job and must not block. A follower, such
	// as the notices of the daemon, uses it.
	OnEnd func(apitypes.EngineInstall)
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Logger takes the messages. Nil drops them.
	Logger *slog.Logger
}

// Installer runs the install jobs of the engines that have a channel: one
// job of an engine at a time, each in a goroutine of its own. It keeps the
// jobs in memory only. It satisfies api.EngineInstalls, which package api
// defines.
type Installer struct {
	layout   config.Layout
	channels map[engine.ID]Channel
	// uncovered holds the engines whose channel has no release for the platform.
	uncovered map[engine.ID]bool
	host      Host
	// scrub removes the home and profile folders from the texts that a job
	// keeps or publishes.
	scrub scrubber
	// libraryLimit is the largest size of a library file that the install
	// copies. NewInstaller sets maxLibraryBytes; a test may lower it.
	libraryLimit int64
	// unpackLimits is the budget of one install for the unpack of all its
	// archives together. NewInstaller sets archiveLimits.
	unpackLimits fetch.Limits
	// envMinTimeout is the lowest time limit that a channel may give for its
	// environment. NewInstaller sets minEnvTimeout; a test may lower it.
	envMinTimeout time.Duration
	fetch         *fetch.Client
	cached        *fetch.Client
	runner        Runner
	platform      string
	uvPins        map[string]UVPin
	libraryPins   map[string]LibraryPin
	// systemLibraries reports whether the loader of the system finds the names.
	systemLibraries func(names []string) bool
	freeSpace       func(string) (uint64, error)
	freePort        func() (int, error)
	environ         func() []string
	events          events.Publisher
	onEnd           func(apitypes.EngineInstall)
	now             func() time.Time
	log             *slog.Logger

	// base is the parent of every job; Close ends it.
	base context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup
	// uvMu lets one job at a time get uv.
	uvMu sync.Mutex

	// mu guards jobs and the start of a job.
	mu   sync.Mutex
	jobs []*job
}

// NewInstaller returns an Installer. It starts nothing.
func NewInstaller(opts InstallOptions) (*Installer, error) {
	if !filepath.IsAbs(opts.Layout.Home) {
		return nil, fmt.Errorf("build the engine installs: the home %q is not a full path", opts.Layout.Home)
	}
	if opts.Host == nil || opts.Fetch == nil || opts.Cached == nil {
		return nil, errors.New("build the engine installs: Host, Fetch and Cached are required")
	}
	runner := opts.Runner
	if runner == nil {
		if opts.Procs == nil {
			return nil, errors.New("build the engine installs: Runner or Procs is required")
		}
		runner = NewProcRunner(opts.Procs)
	}
	in := &Installer{
		scrub: newScrubber(opts.Layout.Home), libraryLimit: maxLibraryBytes, unpackLimits: archiveLimits,
		envMinTimeout: minEnvTimeout,
		layout:        opts.Layout, channels: make(map[engine.ID]Channel), uncovered: make(map[engine.ID]bool), host: opts.Host,
		fetch: opts.Fetch, cached: opts.Cached, runner: runner, platform: opts.Platform,
		uvPins: opts.UVPins, libraryPins: opts.LibraryPins, freeSpace: opts.FreeSpace, freePort: opts.FreePort,
		environ: opts.Environ, events: opts.Events, onEnd: opts.OnEnd, now: opts.Now, log: opts.Logger,
	}
	if in.platform == "" {
		in.platform = Platform()
	}
	for _, c := range opts.Channels {
		if bc, ok := c.(basaltChannel); ok {
			c = bc.withPlatform(in.platform)
		}
		if !covers(c, in.platform) {
			in.uncovered[c.Engine()] = true
			continue
		}
		in.channels[c.Engine()] = c
	}
	if in.uvPins == nil {
		in.uvPins = DefaultUVPins()
	}
	if in.libraryPins == nil {
		in.libraryPins = DefaultLibraryPins()
	}
	in.systemLibraries = opts.SystemLibraries
	if in.systemLibraries == nil {
		in.systemLibraries = func(names []string) bool { return systemHasLibraries(in.platform, names) }
	}
	if in.freeSpace == nil {
		in.freeSpace = systemFreeSpace
	}
	if in.freePort == nil {
		in.freePort = systemFreePort
	}
	if in.environ == nil {
		in.environ = os.Environ
	}
	if in.now == nil {
		in.now = time.Now
	}
	if in.log == nil {
		in.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	in.base, in.stop = context.WithCancel(context.Background())
	return in, nil
}

// systemFreeSpace returns the free bytes of the volume of dir.
func systemFreeSpace(dir string) (uint64, error) {
	space, err := winsys.DiskFreeSpace(dir)
	if err != nil {
		return 0, err
	}
	return space.FreeBytes, nil
}

// systemFreePort returns a port that the system gives free on 127.0.0.1
// now, never one of reservedPorts.
func systemFreePort() (int, error) {
	var lc net.ListenConfig
	for range 5 {
		l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		port := l.Addr().(*net.TCPAddr).Port
		_ = l.Close()
		if !slices.Contains(reservedPorts, port) {
			return port, nil
		}
	}
	return 0, errors.New("the system gave no free port")
}

// channel returns the channel of the engine, or the refusal
// engine_channel_not_found.
func (in *Installer) channel(engineID string) (Channel, error) {
	ch, ok := in.channels[engine.ID(engineID)]
	if !ok {
		if in.uncovered[engine.ID(engineID)] {
			return nil, &Error{Code: apitypes.CodeEngineChannelNotFound, Message: fmt.Sprintf(
				"Spork does not install the engine %s on this system (%s) yet.", engineID, in.platform)}
		}
		return nil, &Error{Code: apitypes.CodeEngineChannelNotFound, Message: fmt.Sprintf(
			"Spork cannot install the engine %s. Install it by hand and add its folder on the Engines tab of the Models page.", engineID)}
	}
	return ch, nil
}

// finalDir returns the version folder of a copy.
func (in *Installer) finalDir(id engine.ID, version string) string {
	return filepath.Join(in.layout.EnginesDir(), string(id), version)
}

// Releases returns the releases of the channel of the engine. The list comes
// from the repository that the engine follows at the time of the call. Without
// refresh it reads the cache of the feed only and sends no request; before the
// first check the list is empty and CheckedAt is null. With refresh it asks the
// publisher, and keeps the last good list when that fails.
func (in *Installer) Releases(ctx context.Context, engineID string, refresh bool) (apitypes.EngineReleases, error) {
	ch, err := in.channel(engineID)
	if err != nil {
		return apitypes.EngineReleases{}, err
	}
	repo, err := in.repoOf(ch.Engine())
	if err != nil {
		return apitypes.EngineReleases{}, err
	}
	client := in.cached
	if refresh {
		client = in.fetch
	}
	facts := engineFacts(ch)
	res, feedErr := client.Releases(ctx, ch.Feed(repo))
	out := apitypes.EngineReleases{
		Engine: engineID, Platform: in.platform, Repository: repo.Name, Trust: trustOf(ch, repo),
		LibrariesLicence: in.librariesLicence(ch, repo), Releases: []apitypes.EngineRelease{},
		Channel: sourceNaming(ch, repo), Install: facts.wire(),
	}
	switch {
	case feedErr == nil, errors.Is(feedErr, fetch.ErrOffline):
	case ctx.Err() != nil:
		return apitypes.EngineReleases{}, ctx.Err()
	case res.FetchedAt.IsZero():
		return apitypes.EngineReleases{}, &Error{Code: apitypes.CodeEngineFeedFailed,
			Message: fmt.Sprintf("Spork could not read the releases of %s: %v", engineID, feedErr)}
	default:
		out.CheckError = fmt.Sprintf("Spork could not check just now, so this is the list of the last check: %v", feedErr)
	}
	if !res.FetchedAt.IsZero() {
		at := res.FetchedAt.UTC()
		out.CheckedAt = &at
	}
	records, defaultID := in.host.Copies(ch.Engine())
	installed := installedVersions(records)
	def := recordByID(records, defaultID)
	out.DefaultVersion = strings.TrimPrefix(def.Version, "v")
	out.DefaultComparable = defaultComparable(def, repo)
	defRel := defaultRelease(def, res.Releases)
	required := ch.ChecksumAssets(repo)
	if repo.Default {
		// From the default repository a channel with a pinned key needs the
		// signature too: the install refuses a release without it.
		required = append(slices.Clone(required), ch.SignatureAssets(repo)...)
	}
	var latest fetch.Release
	for _, r := range res.Releases {
		if len(out.Releases) == maxReleases {
			break
		}
		version, prerelease, ok := ch.ReleaseVersion(repo, r)
		if !ok || !ValidVersion(version) {
			continue
		}
		e := apitypes.EngineRelease{
			Version: version, Tag: r.Tag, Installed: installed[version],
			Prerelease: prerelease,
		}
		if !r.PublishedAt.IsZero() {
			at := r.PublishedAt.UTC()
			e.PublishedAt = &at
		}
		e.Notes = cut(r.Notes, maxNotesBytes)
		e.NotesCut = len(e.Notes) < len(r.Notes)
		signatures := ch.SignatureAssets(repo)
		e.Signed = len(signatures) > 0 && hasAll(r.Assets, ch.ChecksumAssets(repo)) && hasAll(r.Assets, signatures)
		e.Verified = e.Signed && repo.Default
		if archive, ok := ch.PickArchive(repo, r, in.platform); ok {
			e.ArchiveBytes = archive.Size
		}
		hasChecksums := hasAll(r.Assets, required)
		if e.ArchiveBytes > 0 && hasChecksums {
			e.Checksum = ch.ChecksumSource(repo)
		}
		e.Installable, e.Blocked = installability(e.ArchiveBytes, hasChecksums, e.Verified, repo.Accepted)
		e.Newer = out.DefaultComparable && newerThanDefault(r, def, defRel)
		if !e.Prerelease && (e.Installable || e.Blocked == apitypes.EngineReleaseBlockedNotAccepted) &&
			(out.Latest == "" || compareInRepo(r, latest) > 0) {
			out.Latest, latest = version, r
		}
		out.Releases = append(out.Releases, e)
	}
	return out, nil
}

// Install starts a job that installs the version of the engine, and
// returns the job as it starts. An empty version means the newest release
// that is not a pre-release. The job takes the repository that the engine
// follows when it starts. The refusals: engine_channel_not_found,
// engine_repo_invalid, repository_changed, engine_install_unconfirmed,
// engine_version_invalid, engine_release_not_found, engine_feed_failed,
// engine_install_running (with the job in the detail) and
// engine_version_installed. A version folder that holds the marker of an
// install that did not end is removed first.
//
// The repository check comes right after the repository is read, and the
// confirmation is checked before the feed is read: a refused install sends no
// request and starts no job. The acceptance of an unverified repository is
// checked by the job, so an install that lacks both gets the confirmation
// refusal first.
func (in *Installer) Install(ctx context.Context, engineID string, req apitypes.EngineInstallRequest) (apitypes.EngineInstall, error) {
	ch, err := in.channel(engineID)
	if err != nil {
		return apitypes.EngineInstall{}, err
	}
	// An install that cannot be recorded is refused before anything is
	// downloaded.
	if err := in.host.RecordsKnown(); err != nil {
		return apitypes.EngineInstall{}, err
	}
	repo, err := in.repoOf(ch.Engine())
	if err != nil {
		return apitypes.EngineInstall{}, err
	}
	// The repository is compared with the one that the job takes: repo is the
	// value that the job starts from, so a change after this read does not
	// reach the job. An absent repository skips the check.
	if req.Repository != "" && req.Repository != repo.Name {
		in.log.InfoContext(ctx, "an engine install refused", "engine", ch.Engine(), "code", apitypes.CodeEngineRepositoryChanged)
		return apitypes.EngineInstall{}, &Error{Code: apitypes.CodeEngineRepositoryChanged,
			Message: fmt.Sprintf("The repository of %s changed since this page read it. Read the page again.", ch.Engine())}
	}
	// The facts are read once, here, and the job checks this copy. A channel
	// whose facts fail the check gets no refusal here: its job stops at that
	// check before anything is downloaded.
	var read *InstallFacts
	if f, ok := readFacts(ch); ok {
		read = &f
	}
	if read != nil && checkInstallFacts(*read) == nil && read.NeedsConfirm && !req.Confirm {
		return apitypes.EngineInstall{}, &Error{Code: apitypes.CodeEngineInstallUnconfirmed,
			Message: "This install needs a confirmation. Read what it does, then confirm it."}
	}
	version := strings.TrimPrefix(strings.TrimSpace(req.Version), "v")
	if version == "" {
		if version, err = in.newestVersion(ctx, ch, repo); err != nil {
			return apitypes.EngineInstall{}, err
		}
	}
	// The channel decides which versions it has, and ValidVersion keeps the
	// version safe as a folder name.
	if got, _, ok := ch.ReleaseVersion(repo, fetch.Release{Tag: version}); !ok || got != version || !ValidVersion(version) {
		return apitypes.EngineInstall{}, &Error{Code: apitypes.CodeEngineVersionInvalid,
			Message: fmt.Sprintf("%q is not a version such as 1.2.3.", req.Version)}
	}
	final := in.finalDir(ch.Engine(), version)

	in.mu.Lock()
	defer in.mu.Unlock()
	if in.base.Err() != nil {
		return apitypes.EngineInstall{}, errors.New("the engine installs are shutting down")
	}
	for _, j := range in.jobs {
		if j.engine == ch.Engine() && !j.ended() {
			return apitypes.EngineInstall{}, &Error{Code: apitypes.CodeEngineInstallRunning,
				Message: fmt.Sprintf("An install of %s runs already. Wait for it, or cancel it.", ch.Engine()),
				Detail:  map[string]any{"job": j.id}}
		}
	}
	// An empty version folder holds no copy. A removal that failed earlier can
	// leave one with no marker, so it is removed here and the install goes on.
	if emptyFolder(final) {
		if err := os.Remove(final); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return apitypes.EngineInstall{}, fmt.Errorf("remove what an earlier install left in %s: %w", final, err)
		}
	}
	if _, err := os.Lstat(final); err == nil {
		if !hasMarker(final) {
			return apitypes.EngineInstall{}, &Error{Code: apitypes.CodeEngineVersionInstalled, Message: fmt.Sprintf(
				"The folder %s holds %s %s already. Make that copy the default, or remove it to install it again.", final, ch.Engine(), version)}
		}
		// A folder that a record names, or that an instance runs from, is an
		// installed copy. Only its marker goes; the copy stays.
		if in.installedAt(ch.Engine(), final) {
			if err := os.Remove(filepath.Join(final, markerName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				in.log.Warn("the marker of an installed copy stays", "folder", final, "error", err)
			}
			return apitypes.EngineInstall{}, &Error{Code: apitypes.CodeEngineVersionInstalled, Message: fmt.Sprintf(
				"The folder %s holds %s %s already. Make that copy the default, or remove it to install it again.", final, ch.Engine(), version)}
		}
		// An install that did not end left this folder: no record names it
		// and nothing runs from it.
		if err := removeMarkedFolder(final); err != nil {
			return apitypes.EngineInstall{}, fmt.Errorf("remove what an earlier install left in %s: %w", final, err)
		}
	}
	records, defaultID := in.host.Copies(ch.Engine())
	prev := recordByID(records, defaultID)
	jobCtx, cancel := context.WithCancel(in.base)
	j := &job{id: newJobID(), engine: ch.Engine(), cancel: cancel, done: make(chan struct{})}
	j.state = apitypes.EngineInstall{
		ID: j.id, Engine: string(ch.Engine()), Version: version, MakeDefault: req.MakeDefault,
		State: apitypes.EngineInstallRunning, Steps: initialSteps(req.MakeDefault),
		LogTail: []string{}, Warnings: []string{},
		PreviousDefaultVersion: prev.Version, StartedAt: in.now().UTC(),
	}
	in.jobs = append(in.jobs, j)
	in.trimJobsLocked()
	snap := cloneInstall(j.state)
	w := &work{
		in: in, j: j, ch: ch, repo: repo, version: version, makeDefault: req.MakeDefault, final: final, read: read,
		staging: filepath.Join(in.layout.EnginesDir(), stagingName, j.id), previousRoot: prev.Root,
	}
	in.wg.Add(1)
	go in.run(jobCtx, w)
	if in.events != nil {
		in.events.Publish(apitypes.TopicEngineInstall, snap)
	}
	in.log.InfoContext(ctx, "an engine install started", "engine", ch.Engine(), "version", version, "job", j.id, "make_default", req.MakeDefault)
	return snap, nil
}

// newestVersion asks the feed of the repository for the newest release that
// the channel names a version for and that is not a pre-release.
func (in *Installer) newestVersion(ctx context.Context, ch Channel, repo Repo) (string, error) {
	res, err := in.fetch.Releases(ctx, ch.Feed(repo))
	if err != nil && len(res.Releases) == 0 {
		return "", &Error{Code: apitypes.CodeEngineFeedFailed, Message: fmt.Sprintf("Spork could not read the releases of %s: %v", ch.Engine(), err)}
	}
	var newest fetch.Release
	var version string
	for _, r := range res.Releases {
		v, prerelease, ok := ch.ReleaseVersion(repo, r)
		if !ok || prerelease || !ValidVersion(v) {
			continue
		}
		// Of two releases that name one version, the later publication is the
		// newer one.
		if version != "" {
			c := compareInRepo(r, newest)
			if c < 0 || (c == 0 && !r.PublishedAt.After(newest.PublishedAt)) {
				continue
			}
		}
		newest, version = r, v
	}
	if version == "" {
		return "", &Error{Code: apitypes.CodeEngineReleaseNotFound, Message: fmt.Sprintf("The repository %s of %s has no release to install.", repo.Name, ch.Engine())}
	}
	return version, nil
}

// installedVersions returns the versions that the records of a copy name as
// installed. A copy that Spork installed is named by the tag of its release,
// because the version that the copy reports can differ from the tag. An
// adopted copy is named by the version that it reports.
func installedVersions(records []Record) map[string]bool {
	out := make(map[string]bool)
	for _, r := range records {
		v := r.Version
		if r.Managed != nil && r.Managed.Tag != "" {
			v = r.Managed.Tag
		}
		if v != "" {
			out[strings.TrimPrefix(v, "v")] = true
		}
	}
	return out
}

// Installs returns the jobs of the engine since the start, oldest first.
func (in *Installer) Installs(_ context.Context, engineID string) (apitypes.EngineInstallList, error) {
	if _, err := in.channel(engineID); err != nil {
		return apitypes.EngineInstallList{}, err
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	out := apitypes.EngineInstallList{Installs: []apitypes.EngineInstall{}}
	for _, j := range in.jobs {
		if string(j.engine) == engineID {
			out.Installs = append(out.Installs, j.snapshot())
		}
	}
	return out, nil
}

// Cancel ends a running job, waits up to 15 seconds for its end, and
// returns the job. The job removes what it wrote. The refusals:
// engine_install_not_found and engine_install_ended.
func (in *Installer) Cancel(ctx context.Context, engineID, jobID string) (apitypes.EngineInstall, error) {
	in.mu.Lock()
	var j *job
	for _, each := range in.jobs {
		if each.id == jobID && string(each.engine) == engineID {
			j = each
		}
	}
	in.mu.Unlock()
	if j == nil {
		return apitypes.EngineInstall{}, &Error{Code: apitypes.CodeEngineInstallNotFound, Message: fmt.Sprintf(
			"This daemon has no install %s of %s. A restart of the daemon ends every install.", jobID, engineID)}
	}
	if j.ended() {
		return j.snapshot(), &Error{Code: apitypes.CodeEngineInstallEnded, Message: "This install has ended already."}
	}
	j.cancel()
	timer := time.NewTimer(cancelWait)
	defer timer.Stop()
	select {
	case <-j.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	return j.snapshot(), nil
}

// Close cancels every running job and waits for their end. A job that a
// stop cancels removes what it wrote, as a cancel does.
func (in *Installer) Close(ctx context.Context) error {
	in.mu.Lock()
	in.stop()
	in.mu.Unlock()
	done := make(chan struct{})
	go func() {
		in.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for the engine installs: %w", ctx.Err())
	}
}

// Cleanup removes what an install that did not end left: the folder of each
// job in the staging folder, the download and the unpack of uv, and each
// version folder of an engine with a channel that still holds the marker. A
// version folder that keep names (one with a record) only loses its marker.
// While the records are not read, no version folder and no marker is touched.
// A file that a lock of package fetch guards stays while another process
// holds the lock. The daemon calls it once at its start, before the first
// Install.
func (in *Installer) Cleanup(keep func(dir string) bool) error {
	var errs []error
	if err := in.removeStaging(filepath.Join(in.layout.EnginesDir(), stagingName)); err != nil {
		errs = append(errs, briefError(err))
	}
	if err := in.removeUVFolders(filepath.Join(in.layout.ToolsDir(), "uv")); err != nil {
		errs = append(errs, briefError(err))
	}
	// A version folder is kept with its marker while the records are not
	// read: the record may name it, and the next start decides.
	if err := in.host.RecordsKnown(); err != nil {
		in.log.Warn("the version folders of the engine installs stay until the record of the engine copies can be read", "error", err.Error())
		return errors.Join(errs...)
	}
	for id := range in.channels {
		parent := filepath.Join(in.layout.EnginesDir(), string(id))
		entries, err := os.ReadDir(parent)
		if err != nil {
			continue
		}
		for _, e := range entries {
			dir := filepath.Join(parent, e.Name())
			if !e.IsDir() || !hasMarker(dir) {
				continue
			}
			if keep != nil && keep(dir) {
				if err := os.Remove(filepath.Join(dir, markerName)); err != nil {
					errs = append(errs, err)
				}
				continue
			}
			in.log.Info("removing the folder of an engine install that did not end", "folder", dir)
			if err := removeMarkedFolder(dir); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// removeStaging removes the folder of each job in staging, and then staging
// itself when nothing stayed. A job folder stays when a lock file in it is
// held or cannot be taken. Only the process that ran a job writes into its
// folder.
func (in *Installer) removeStaging(staging string) error {
	entries, err := os.ReadDir(staging)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the staging folder: %w", err)
	}
	var errs []error
	stayed := false
	for _, e := range entries {
		err := removeJob(filepath.Join(staging, e.Name()), e.IsDir())
		switch {
		case err == nil:
		case errors.Is(err, errLockNotTaken):
			in.log.Warn("a lock file of an engine install is held or could not be taken, so it stays", "job", e.Name())
			stayed = true
		default:
			errs = append(errs, briefError(err))
			stayed = true
		}
	}
	if !stayed {
		if err := os.Remove(staging); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, briefError(err))
		}
	}
	return errors.Join(errs...)
}

// removeJob removes an entry of the staging folder. A folder goes only when
// each lock file in it is free: the clean-up takes the locks, releases them,
// which removes the lock files, and then removes the folder. The gap between
// the release and the removal is safe because only the process that ran the
// job writes into its folder. Any other entry goes through removeIfFree.
func removeJob(path string, dir bool) error {
	if !dir {
		return removeIfFree(path)
	}
	locks, err := findLockFiles(path)
	if err != nil {
		return err
	}
	release, err := holdLocks(locks)
	if err != nil {
		return err
	}
	return errors.Join(release(), removeAllRetry(path))
}

// removeUVFolders removes the download and the unpack of each version of uv
// in root, with removeUVLeftovers. The files of a version whose lock another
// process holds stay. An entry whose name begins as a download or an unpack
// and carries no valid version is removed with removeIfFree.
func (in *Installer) removeUVFolders(root string) error {
	versions, other, err := uvLeftovers(root)
	if err != nil {
		return err
	}
	var errs []error
	for _, v := range versions {
		err := removeUVLeftovers(root, v)
		switch {
		case errors.Is(err, errLockNotTaken):
			in.log.Warn("a lock file of a uv download is held or could not be taken, so its files stay", "version", v)
		case err != nil:
			errs = append(errs, briefError(err))
		}
	}
	for _, p := range other {
		err := removeIfFree(p)
		switch {
		case errors.Is(err, errLockNotTaken):
			in.log.Warn("a lock file of a uv download is held or could not be taken, so it stays", "name", filepath.Base(p))
		case err != nil:
			errs = append(errs, briefError(err))
		}
	}
	return errors.Join(errs...)
}

// trimJobsLocked drops the oldest ended jobs beyond maxJobs. The caller
// holds in.mu.
func (in *Installer) trimJobsLocked() {
	for len(in.jobs) > maxJobs {
		i := slices.IndexFunc(in.jobs, func(j *job) bool { return j.ended() })
		if i < 0 {
			return
		}
		in.jobs = slices.Delete(in.jobs, i, i+1)
	}
}

// recordByID returns the record with the ID, or the zero record.
func recordByID(records []Record, id string) Record {
	for _, r := range records {
		if id != "" && r.ID == id {
			return r
		}
	}
	return Record{}
}

// newJobID returns a new job ID, such as "j-0a1b2c3d4e5f".
func newJobID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "j-" + hex.EncodeToString(b[:])
}

// cut returns the first n bytes of s, without a broken character at the end.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// recordedAt reports whether a record of the engine names the folder dir as
// its folder or as the root of its copy. A failure of the read counts as a
// record, so that nothing is removed on a doubt.
func (in *Installer) recordedAt(id engine.ID, dir string) (found bool) {
	defer func() {
		if r := recover(); r != nil {
			in.log.Error("the records of the engine copies could not be read", "engine", id, "panic", r)
			found = true
		}
	}()
	records, _ := in.host.Copies(id)
	for _, r := range records {
		if sameFolder(filepath.Clean(r.Dir), dir) || (r.Root != "" && sameFolder(filepath.Clean(r.Root), dir)) {
			return true
		}
	}
	return false
}

// installedAt reports whether the folder dir holds an installed copy: a
// record names it, or an instance runs from it.
func (in *Installer) installedAt(id engine.ID, dir string) bool {
	return in.recordedAt(id, dir) || in.host.RunsOn(id, dir)
}

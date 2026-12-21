package notify

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
)

const (
	// FirstCheckAfter is the wait before the first check after the start of
	// the daemon. A start is busy, and a model may be loading.
	FirstCheckAfter = 2 * time.Minute
	// CheckEvery is the time between two checks.
	CheckEvery = 24 * time.Hour
)

// EngineRelease is one release of an engine, as the checker reads it.
type EngineRelease struct {
	// Version is the version of the release, such as "0.10.0". A tag with a
	// leading "v" also compares.
	Version string
	// Prerelease is true when the publisher marked the release as one.
	Prerelease bool
	// Installable is true when the release can be installed here: it is
	// signed and has an archive for this platform.
	Installable bool
}

// EngineInfo is one engine that has a release channel.
type EngineInfo struct {
	// ID names the engine, such as "basalt".
	ID string
	// Name is the name that people read.
	Name string
	// DefaultVersion is the version of the default copy, or empty when the
	// engine has no copy.
	DefaultVersion string
	// Versions are the versions of every copy of the engine.
	Versions []string
}

// UpdateSource is what the checker asks of the engines and their release
// feeds.
type UpdateSource interface {
	// Engines returns the engines that have a release channel. It sends no
	// request to the network.
	Engines(ctx context.Context) ([]EngineInfo, error)
	// Releases reads the releases of one engine from its feed. It is the
	// one call of the checker that sends a request.
	Releases(ctx context.Context, engine string) ([]EngineRelease, error)
}

// CheckerOptions is what NewChecker needs.
type CheckerOptions struct {
	Center *Center
	Source UpdateSource
	// Enabled reports whether the check may run: updates.check as the
	// config file holds it at the time of the check.
	Enabled func() bool
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Sleep waits for d or until ctx ends, and returns the error of ctx
	// when ctx ended first.
	Sleep func(ctx context.Context, d time.Duration) error
	// Logger takes the warnings. Nil means slog.Default.
	Logger *slog.Logger
	// Spork reads the release list of Spork. Nil checks no release of Spork.
	Spork SporkSource
	// Running is the version of this daemon, such as "0.1.0". A version that
	// IsReleaseVersion refuses checks no release of Spork, and sends no
	// request for it.
	Running string
}

// Checker raises "Update <engine> to <version>" when an engine has a newer
// release than its default copy, and spork_update when Spork has a newer
// release than the running daemon. It is safe for use by several goroutines.
type Checker struct {
	center  *Center
	source  UpdateSource
	spork   SporkSource
	running string
	enabled func() bool
	now     func() time.Time
	sleep   func(ctx context.Context, d time.Duration) error
	log     *slog.Logger

	// wake ends a wait of Run. It holds one wake at most.
	wake chan struct{}

	mu          sync.Mutex
	checkedAt   time.Time
	failed      bool
	sporkFailed bool
}

// NewChecker returns a checker. It does nothing until Run or Check.
func NewChecker(opts CheckerOptions) *Checker {
	k := &Checker{center: opts.Center, source: opts.Source, spork: opts.Spork, running: opts.Running,
		enabled: opts.Enabled, now: opts.Now, sleep: opts.Sleep, log: opts.Logger, wake: make(chan struct{}, 1)}
	if k.now == nil {
		k.now = time.Now
	}
	if k.log == nil {
		k.log = slog.Default()
	}
	return k
}

// Run checks FirstCheckAfter after its start and then every CheckEvery,
// until ctx ends. A Wake ends a wait early.
func (k *Checker) Run(ctx context.Context) {
	if k.wait(ctx, FirstCheckAfter) != nil {
		return
	}
	for {
		k.Check(ctx)
		if k.wait(ctx, CheckEvery) != nil {
			return
		}
	}
}

// Wake ends the current wait, so a check runs now. It never blocks. A wake
// that comes while a check runs ends the next wait.
func (k *Checker) Wake() {
	select {
	case k.wake <- struct{}{}:
	default:
	}
}

// wait sleeps for d, or until a Wake. A wake ends the wait with nil. Any other
// end of the sleep is returned, so Run stops when its sleep fails.
func (k *Checker) wait(ctx context.Context, d time.Duration) error {
	wctx, end := context.WithCancel(ctx)
	defer end()
	var woken atomic.Bool
	go func() {
		select {
		case <-k.wake:
			woken.Store(true)
			end()
		case <-wctx.Done():
		}
	}()
	err := k.sleep(wctx, d)
	if woken.Load() {
		return nil
	}
	return err
}

// LastCheck returns when the last check ended, the zero time before the
// first one, and whether a part of it failed.
func (k *Checker) LastCheck() (time.Time, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.checkedAt, k.failed || k.sporkFailed
}

// Check reads the releases of every engine with a channel, and the releases
// of Spork, once, and raises or resolves the update notices. With Enabled
// false it calls nothing. A failure raises nothing. The first failure of each
// part after a check that worked is logged, and the next ones are not.
func (k *Checker) Check(ctx context.Context) {
	if !k.enabled() {
		return
	}
	err := k.checkEngines(ctx)
	sporkErr := k.checkSpork(ctx)
	k.mu.Lock()
	wasFailing, sporkWasFailing := k.failed, k.sporkFailed
	k.checkedAt, k.failed, k.sporkFailed = k.now().UTC(), err != nil, sporkErr != nil
	k.mu.Unlock()
	if err != nil && !wasFailing {
		k.log.WarnContext(ctx, "the check for engine updates failed; Spork tries again in a day", "error", err.Error())
	}
	if sporkErr != nil && !sporkWasFailing {
		k.log.WarnContext(ctx, "the check for a new release of Spork failed; Spork tries again in a day", "error", sporkErr.Error())
	}
}

// checkSpork reads the release list of Spork once and notes it. It sends no
// request without a source, or for a running version that is not a release
// version. A panic ends the check as a failure.
func (k *Checker) checkSpork(ctx context.Context) (err error) {
	if k.spork == nil || !IsReleaseVersion(k.running) {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the check of the Spork releases panicked: %v", r)
		}
	}()
	releases, err := k.spork.SporkReleases(ctx)
	if err != nil {
		return err
	}
	k.center.NoteSporkReleases(ctx, k.running, releases)
	return nil
}

// checkEngines reads each engine once. A panic ends the check as a failure:
// the error holds the value of the panic, and no stack.
func (k *Checker) checkEngines(ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the update check panicked: %v", r)
		}
	}()
	engines, lerr := k.source.Engines(ctx)
	if lerr != nil {
		return lerr
	}
	for _, e := range engines {
		releases, rerr := k.source.Releases(ctx, e.ID)
		if rerr != nil {
			if err == nil {
				err = rerr
			}
			continue
		}
		k.noteEngine(ctx, e, releases)
	}
	return err
}

// engineUpdatePrefix returns the start of the keys of the update notices
// of an engine.
func engineUpdatePrefix(engine string) string {
	return apitypes.NotifyKindEngineUpdate + "|" + engine + "|"
}

// ResolveEngineUpdates removes the update notices of the engine and forgets
// their dismissals. The daemon calls it when the owner changes the repository
// that the engine follows: the versions of those notices belong to the old
// repository. It sends no request. The next check raises the notice of the
// new repository. An empty engine changes nothing.
func (c *Center) ResolveEngineUpdates(ctx context.Context, engine string) {
	if engine == "" {
		return
	}
	c.ResolvePrefix(ctx, engineUpdatePrefix(engine))
}

// noteEngine raises or resolves the update notice of one engine.
func (k *Checker) noteEngine(ctx context.Context, e EngineInfo, releases []EngineRelease) {
	prefix := engineUpdatePrefix(e.ID)
	newest, ok := NewestInstallable(releases)
	if ok && e.DefaultVersion != "" && fetch.CompareTags(fetch.VersionTags, newest, e.DefaultVersion) > 0 && !hasVersion(e.Versions, newest) {
		k.offer(ctx, prefix, e, newest)
		return
	}
	// Nothing to offer. A notice stays, with its dismissal, while its version
	// is newer than the default copy and not installed. Any other notice of
	// the engine leaves.
	k.center.resolve(ctx, func(key string) bool {
		if !strings.HasPrefix(key, prefix) {
			return false
		}
		v := strings.TrimPrefix(key, prefix)
		return e.DefaultVersion == "" || hasVersion(e.Versions, v) || fetch.CompareTags(fetch.VersionTags, v, e.DefaultVersion) <= 0
	})
}

// offer raises the notice of the newest release and resolves the notices of
// the other releases of the engine.
func (k *Checker) offer(ctx context.Context, prefix string, e EngineInfo, newest string) {
	key := prefix + newest
	// A notice of an older release is no longer the update to make.
	k.center.resolve(ctx, func(other string) bool { return strings.HasPrefix(other, prefix) && other != key })
	k.center.raiseLogged(ctx, Notice{
		Kind: apitypes.NotifyKindEngineUpdate,
		Key:  key,
		Params: map[string]string{
			apitypes.NotifyParamEngine:         Clip(e.ID),
			apitypes.NotifyParamEngineName:     Clip(e.Name),
			apitypes.NotifyParamVersion:        Clip(newest),
			apitypes.NotifyParamCurrentVersion: Clip(e.DefaultVersion),
		},
	})
}

// NewestInstallable returns the version of the newest release that is not
// a pre-release, has a tag of the form of a version, and can be installed
// here. ok is false when there is none.
func NewestInstallable(releases []EngineRelease) (string, bool) {
	var feed []fetch.Release
	for _, r := range releases {
		if r.Installable {
			feed = append(feed, fetch.Release{Tag: r.Version, Prerelease: r.Prerelease})
		}
	}
	newest, ok := fetch.Newest(feed, fetch.VersionTags, false)
	return newest.Tag, ok
}

// hasVersion reports whether one of the versions names the same release
// as v. "v0.10.0" and "0.10.0" are the same.
func hasVersion(versions []string, v string) bool {
	for _, have := range versions {
		if have != "" && fetch.CompareTags(fetch.VersionTags, have, v) == 0 {
			return true
		}
	}
	return false
}

// InstallJob is an install of an engine version, as the follower reads it
// from the finished events of the installs.
type InstallJob struct {
	ID         string
	Engine     string
	EngineName string
	Version    string
	// State is one of the EngineInstall states. NoteInstall acts on done
	// and failed only.
	State string
	// FailedStep and Code say where and why a job failed.
	FailedStep string
	Code       string
	// Message says what went wrong, as the installer wrote it, or is empty.
	Message string
	// MadeDefault is true when the job made the new copy the default.
	MadeDefault bool
	// DefaultError says why the switch of the default did not happen.
	DefaultError string
	// PreviousVersion is the version of the default copy before the job.
	PreviousVersion string
	// RunningOnPrevious is true while an instance of the engine runs on the
	// copy before.
	RunningOnPrevious bool
}

// NoteInstall updates the notifications for an install job that ended,
// whichever page started it. A job that made a new version the default
// resolves the update and failure notices of the engine and raises
// engine_updated. A job that ends well but could not make the default
// raises engine_update_failed with the reason. A job that failed raises
// engine_update_failed and keeps the update notice.
func (c *Center) NoteInstall(ctx context.Context, job InstallJob) {
	switch job.State {
	case apitypes.EngineInstallDone:
		c.ResolvePrefix(ctx, engineUpdatePrefix(job.Engine))
		c.ResolvePrefix(ctx, apitypes.NotifyKindEngineUpdateFailed+"|"+job.Engine+"|")
		if job.MadeDefault {
			c.raiseLogged(ctx, Notice{
				Kind: apitypes.NotifyKindEngineUpdated,
				Key:  apitypes.NotifyKindEngineUpdated + "|" + job.Engine + "|" + job.Version + "|" + job.ID,
				Params: map[string]string{
					apitypes.NotifyParamEngine:            Clip(job.Engine),
					apitypes.NotifyParamEngineName:        Clip(job.EngineName),
					apitypes.NotifyParamVersion:           Clip(job.Version),
					apitypes.NotifyParamPreviousVersion:   Clip(job.PreviousVersion),
					apitypes.NotifyParamRunningOnPrevious: strconv.FormatBool(job.RunningOnPrevious),
				},
			})
			return
		}
		if job.DefaultError != "" {
			c.raiseFailed(ctx, job, apitypes.EngineInstallStepMakeDefault, "default_error", job.DefaultError)
		}
	case apitypes.EngineInstallFailed:
		c.raiseFailed(ctx, job, job.FailedStep, job.Code, job.Message)
	}
}

// raiseFailed raises engine_update_failed for a job with the step, the code
// and the message of the job. The message is text that the installer has
// scrubbed. Clip keeps it within a parameter.
func (c *Center) raiseFailed(ctx context.Context, job InstallJob, step, code, message string) {
	c.raiseLogged(ctx, Notice{
		Kind: apitypes.NotifyKindEngineUpdateFailed,
		Key:  apitypes.NotifyKindEngineUpdateFailed + "|" + job.Engine + "|" + job.Version + "|" + job.ID,
		Params: map[string]string{
			apitypes.NotifyParamEngine:     Clip(job.Engine),
			apitypes.NotifyParamEngineName: Clip(job.EngineName),
			apitypes.NotifyParamVersion:    Clip(job.Version),
			apitypes.NotifyParamStep:       Clip(step),
			apitypes.NotifyParamCode:       Clip(code),
			apitypes.NotifyParamMessage:    Clip(message),
		},
	})
}

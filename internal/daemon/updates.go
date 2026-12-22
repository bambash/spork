package daemon

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/notify"
	"github.com/bambash/spork/internal/version"
)

// installReleases is what the update check needs of the installs: the
// releases of an engine. *enginemgr.Installer has this method. Without
// refresh it reads the cache and sends no request.
type installReleases interface {
	Releases(ctx context.Context, engineID string, refresh bool) (apitypes.EngineReleases, error)
}

// feedFloor is the least time between two requests to a release feed. A
// saved answer younger than this serves a check, so a daemon that starts
// often asks the feed once a day.
const feedFloor = 24 * time.Hour

// engineUpdateSource gives the checker the engines that have a release
// channel, from the engine list, and reads their releases through the
// installs. The read with refresh sends a request, and only when the saved
// answer is older than feedFloor.
type engineUpdateSource struct {
	engines  *engineList
	installs installReleases
	// now is the clock. Nil means time.Now.
	now func() time.Time
	// known returns the error of the record file while it is not read. Nil
	// means that the records are always known.
	known func() error
}

var _ notify.UpdateSource = engineUpdateSource{}

// unknownRecords returns the error of the record file while it is not read.
// The records of the copies decide which engines are listed, so a list that
// is read without them would raise or resolve notices from partial data.
func (s engineUpdateSource) unknownRecords() error {
	if s.known == nil {
		return nil
	}
	return s.known()
}

// newEngineUpdateSource returns the source of the engine releases for the
// wiring. The source asks the records of the copies before it lists the
// engines, so a record that is not read raises and resolves nothing.
func newEngineUpdateSource(w *wiring, installs installReleases) engineUpdateSource {
	return engineUpdateSource{engines: w.engines, installs: installs, now: w.clock.Now, known: w.installs.records.Known}
}

// Engines returns each engine of the list that has a release channel, with
// the version of its default copy and of every copy. An engine without a
// channel is left out. The read is the cache only, so no request leaves. It
// returns an error while the records are not read, so the checker raises and
// resolves nothing.
func (s engineUpdateSource) Engines(ctx context.Context) ([]notify.EngineInfo, error) {
	if err := s.unknownRecords(); err != nil {
		return nil, fmt.Errorf("read the engine records: %w", err)
	}
	list, err := s.engines.Engines(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the engines: %w", err)
	}
	var out []notify.EngineInfo
	for _, e := range list.Engines {
		res, err := s.installs.Releases(ctx, e.ID, false)
		if hasNoChannel(err) {
			continue
		}
		info := notify.EngineInfo{ID: e.ID, Name: e.Name}
		for _, c := range e.Installations {
			info.Versions = append(info.Versions, c.Version)
			if c.Default {
				info.DefaultVersion = c.Version
			}
		}
		if info.DefaultVersion == "" {
			info.DefaultVersion = e.Version
		}
		// A default copy from another repository does not order against these
		// releases: the check offers nothing, and the notices of the engine
		// leave.
		if err == nil && !res.DefaultComparable {
			info.DefaultVersion = ""
		}
		out = append(out, info)
	}
	return out, nil
}

// hasNoChannel reports whether err is the refusal that an engine has no
// release channel.
func hasNoChannel(err error) bool {
	var ie *enginemgr.Error
	return errors.As(err, &ie) && ie.Code == apitypes.CodeEngineChannelNotFound
}

// repositoryNotices is the engine installs as the API sees them, with one
// addition: a save that changes the repository in effect resolves the update
// notices of the engine at once. Those notices name releases of the old
// repository. The next check may be a day away, or switched off by
// updates.check, so the checker cannot be the one that removes them. The
// save and the resolve send no request.
type repositoryNotices struct {
	api.EngineInstalls
	center *notify.Center
}

var _ api.EngineInstalls = repositoryNotices{}

// SetRepository saves the repository of the engine through the installs.
// When the repository in effect after the save is another one, or could not
// be read before it, the update notices of the engine leave.
func (r repositoryNotices) SetRepository(ctx context.Context, engineID string, req apitypes.EngineRepositoryRequest) (apitypes.EngineRepository, error) {
	before, beforeErr := r.Repository(ctx, engineID)
	out, err := r.EngineInstalls.SetRepository(ctx, engineID, req)
	if err != nil {
		return apitypes.EngineRepository{}, err
	}
	if beforeErr != nil || !strings.EqualFold(before.Effective, out.Effective) {
		r.center.ResolveEngineUpdates(ctx, engineID)
	}
	return out, nil
}

// savedAnswer reads the saved answer of the feed of an engine, which sends
// nothing. It reports true when the answer was asked less than feedFloor
// ago and has no error. Otherwise the caller asks the feed.
func (s engineUpdateSource) savedAnswer(ctx context.Context, id string) (apitypes.EngineReleases, bool) {
	res, err := s.installs.Releases(ctx, id, false)
	if err != nil || res.CheckedAt == nil || res.CheckError != "" {
		return apitypes.EngineReleases{}, false
	}
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	age := now().Sub(*res.CheckedAt)
	return res, age >= 0 && age < feedFloor
}

// Releases reads the releases of one engine from its feed. A feed that
// could not be read is an error, so the checker raises nothing. A release
// counts when it has an archive for this platform and the files that hold
// its checksums. A release of a repository that is not accepted counts too:
// its notice opens the Engines tab of the Models page, which says why it cannot install yet.
func (s engineUpdateSource) Releases(ctx context.Context, id string) ([]notify.EngineRelease, error) {
	res, saved := s.savedAnswer(ctx, id)
	if !saved {
		var err error
		res, err = s.installs.Releases(ctx, id, true)
		if err != nil {
			return nil, fmt.Errorf("read the releases of %s: %w", id, err)
		}
	}
	if res.CheckError != "" {
		return nil, fmt.Errorf("read the releases of %s: %s", id, res.CheckError)
	}
	out := make([]notify.EngineRelease, 0, len(res.Releases))
	for _, r := range res.Releases {
		out = append(out, notify.EngineRelease{
			Version:     r.Version,
			Prerelease:  r.Prerelease,
			Installable: r.Installable || r.Blocked == apitypes.EngineReleaseBlockedNotAccepted,
		})
	}
	return out, nil
}

// sporkUpdateSource reads the release list of Spork through the cache of the
// release feeds, as engineUpdateSource reads the feed of an engine. It asks
// the feed only when the saved answer is older than feedFloor. The request has
// no token and nothing about the machine.
type sporkUpdateSource struct {
	feed           fetch.Feed
	online, cached *fetch.Client
	// now is the clock. Nil means time.Now.
	now func() time.Time
}

var _ notify.SporkSource = sporkUpdateSource{}

// newSporkUpdateSource returns the source of the releases of Spork. The
// options are those of the engine feeds, so the cache and the user agent are
// the same. The source reads Offline from a second client.
func newSporkUpdateSource(opts fetch.Options, now func() time.Time) sporkUpdateSource {
	online := fetch.New(opts)
	opts.Offline = true
	if now == nil {
		now = time.Now
	}
	return sporkUpdateSource{
		feed:   fetch.Feed{Owner: version.ReleaseOwner, Repo: version.ReleaseRepo},
		online: online,
		cached: fetch.New(opts),
		now:    now,
	}
}

// SporkReleases returns the releases of Spork. A saved answer younger than
// feedFloor serves without a request. A feed that could not be read is an
// error, so the checker raises nothing.
func (s sporkUpdateSource) SporkReleases(ctx context.Context) ([]fetch.Release, error) {
	if res, err := s.cached.Releases(ctx, s.feed); err == nil && !res.FetchedAt.IsZero() {
		if age := s.now().Sub(res.FetchedAt); age >= 0 && age < feedFloor {
			return res.Releases, nil
		}
	}
	res, err := s.online.Releases(ctx, s.feed)
	if err != nil {
		return nil, fmt.Errorf("read the releases of Spork: %w", err)
	}
	return res.Releases, nil
}

// startUpdateCheck runs the daily check of the engine releases and of the
// releases of Spork until the shutdown. It reads updates.check from the config
// file at each check, so the Settings switch takes effect without a restart.
// It returns the checker for the settings route.
func startUpdateCheck(ctx context.Context, w *wiring, center *notify.Center, source notify.UpdateSource) *notify.Checker {
	// A notice of a release that this daemon runs, or runs past, is no longer
	// true. This sends no request, and it runs with updates.check off too.
	center.ResolveSporkUpdates(ctx, w.version.Version)
	checker := notify.NewChecker(notify.CheckerOptions{
		Center: center,
		Source: source,
		Enabled: func() bool {
			cfg, err := config.Load(w.layout.ConfigFile())
			return err == nil && cfg.Updates.Check
		},
		Now:    w.clock.Now,
		Sleep:  w.clock.Sleep,
		Logger: w.log,
		Spork: newSporkUpdateSource(fetch.Options{
			UserAgent:   "spork/" + w.version.Version,
			Logger:      w.log,
			CacheDir:    filepath.Join(w.layout.CacheDir(), "releases"),
			ReadTimeout: 30 * time.Second,
		}, w.clock.Now),
		Running: w.version.Version,
	})
	runCtx, end := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		checker.Run(runCtx)
	}()
	w.onShutdown("update check", func(stopCtx context.Context) error {
		end()
		select {
		case <-done:
			return nil
		case <-stopCtx.Done():
			return fmt.Errorf("wait for the update check: %w", stopCtx.Err())
		}
	})
	return checker
}

// followInstalls notes each install job that ends, from the finished events
// of the installs, until the shutdown. It takes the events of the job
// whichever page started it.
func followInstalls(ctx context.Context, w *wiring, center *notify.Center, engines *engineList) {
	sub := w.hub.Subscribe([]string{apitypes.TopicEngineInstallFinished}, notifyBuffer)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range sub.Events() {
			job, ok := ev.Data.(apitypes.EngineInstall)
			if !ok {
				continue
			}
			center.NoteInstall(ctx, notify.InstallJob{
				ID:                job.ID,
				Engine:            job.Engine,
				EngineName:        engineNameOf(ctx, engines, job.Engine),
				Version:           job.Version,
				State:             job.State,
				FailedStep:        job.FailedStep,
				Code:              job.Code,
				MadeDefault:       job.MadeDefault,
				DefaultError:      job.DefaultError,
				PreviousVersion:   job.PreviousDefaultVersion,
				RunningOnPrevious: job.RunningOnPrevious,
				Message:           job.Message,
			})
		}
	}()
	w.onShutdown("install follower", func(stopCtx context.Context) error {
		sub.Close()
		select {
		case <-done:
			return nil
		case <-stopCtx.Done():
			return fmt.Errorf("wait for the install follower: %w", stopCtx.Err())
		}
	})
}

// engineNameOf returns the name of the engine that people read, or the ID
// when the list has no such engine.
func engineNameOf(ctx context.Context, engines *engineList, id string) string {
	list, err := engines.Engines(ctx)
	if err != nil {
		return id
	}
	if i := slices.IndexFunc(list.Engines, func(e apitypes.Engine) bool { return e.ID == id }); i >= 0 {
		return list.Engines[i].Name
	}
	return id
}

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/notify"
)

// forbiddenReleases fails the test on any call: the check must not read.
type forbiddenReleases struct {
	t *testing.T
}

func (f forbiddenReleases) Releases(_ context.Context, id string, refresh bool) (apitypes.EngineReleases, error) {
	f.t.Fatalf("the check read the releases of %s (refresh %v) with the switch off", id, refresh)
	return apitypes.EngineReleases{}, nil
}

// fixedCopies is a copy lister with the copies that the test gives.
type fixedCopies struct {
	c engineCopies
}

func (f fixedCopies) listCopies(context.Context, engine.Engine) (engineCopies, error) {
	return f.c, nil
}

// channelReleases answers the releases of the engines that have a channel,
// and refuses an engine without one, as the installer does.
type channelReleases struct {
	versions map[string][]string
	// otherRepo names the engines whose default copy comes from another
	// repository, so the releases do not order against it.
	otherRepo map[string]bool
}

func (c channelReleases) Releases(_ context.Context, id string, _ bool) (apitypes.EngineReleases, error) {
	versions, ok := c.versions[id]
	if !ok {
		return apitypes.EngineReleases{}, &enginemgr.Error{Code: apitypes.CodeEngineChannelNotFound, Message: "no channel"}
	}
	out := apitypes.EngineReleases{Engine: id, DefaultComparable: !c.otherRepo[id]}
	for _, v := range versions {
		out.Releases = append(out.Releases, apitypes.EngineRelease{Version: v, Tag: "v" + v, Signed: true, ArchiveBytes: 1, Installable: true})
	}
	return out, nil
}

// answerReleases answers the same list for every engine.
type answerReleases struct {
	out apitypes.EngineReleases
}

func (a answerReleases) Releases(context.Context, string, bool) (apitypes.EngineReleases, error) {
	return a.out, nil
}

func TestTheUpdateCheckOffSendsNoRequest(t *testing.T) {
	tests := []struct {
		name   string
		config string
	}{
		{"the switch alone", "[updates]\ncheck = false\n"},
		{"the switch with a fork saved", "[updates]\ncheck = false\n\n[engines.repos.basalt]\n" +
			"repo = \"https://forge.example/team/basalt-fork\"\n" +
			"accepted = \"https://forge.example/team/basalt-fork\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := config.Layout{Home: t.TempDir()}
			if err := os.MkdirAll(filepath.Dir(layout.ConfigFile()), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(layout.ConfigFile(), []byte(tt.config), 0o600); err != nil {
				t.Fatal(err)
			}
			clk := newFakeClock()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			clk.onSleep = func(n int) {
				if n == 3 {
					cancel()
				}
			}
			w := &wiring{layout: layout, clock: clk, log: testLogger(&syncBuffer{})}
			source := engineUpdateSource{
				engines:  newEngineList([]engine.Engine{listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, nil)}, fixedCopies{}),
				installs: forbiddenReleases{t: t},
			}
			center := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
			checker := startUpdateCheck(ctx, w, center, source)
			for _, s := range w.stops {
				if err := s.stop(t.Context()); err != nil {
					t.Fatalf("stop %s: %v", s.name, err)
				}
			}
			if at, _ := checker.LastCheck(); !at.IsZero() {
				t.Errorf("last check = %v, want none with the switch off", at)
			}
		})
	}
}

// TestADefaultCopyOfAnotherRepositoryRaisesNothing: a default copy from
// another repository does not order against the releases, so the check
// raises no notice for the engine.
func TestADefaultCopyOfAnotherRepositoryRaisesNothing(t *testing.T) {
	source := engineUpdateSource{
		engines:  newEngineList([]engine.Engine{listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, nil)}, fixedCopies{c: basaltCopies()}),
		installs: channelReleases{versions: map[string][]string{"basalt": {"0.10.0"}}, otherRepo: map[string]bool{"basalt": true}},
	}
	got, err := source.Engines(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].DefaultVersion != "" {
		t.Fatalf("engines = %+v, want basalt with no default version", got)
	}
	center := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
	checker := notify.NewChecker(notify.CheckerOptions{
		Center: center, Source: source, Enabled: func() bool { return true },
		Now: time.Now, Sleep: func(context.Context, time.Duration) error { return nil },
		Logger: testLogger(&syncBuffer{}),
	})
	checker.Check(t.Context())
	if n := len(center.List(t.Context()).Notifications); n != 0 {
		t.Errorf("notifications = %d, want none", n)
	}
}

// TestAReleaseOfARepositoryThatIsNotAcceptedStillCounts: the notice of such a
// release opens the Engines page, so the release counts for the source, and
// the releases that cannot install do not.
func TestAReleaseOfARepositoryThatIsNotAcceptedStillCounts(t *testing.T) {
	source := engineUpdateSource{
		installs: answerReleases{out: apitypes.EngineReleases{Releases: []apitypes.EngineRelease{
			{Version: "0.10.0", Tag: "v0.10.0", Installable: false, Blocked: apitypes.EngineReleaseBlockedNotAccepted},
			{Version: "0.11.0", Tag: "v0.11.0", Installable: false, Blocked: apitypes.EngineReleaseBlockedNoArchive},
		}}},
	}
	got, err := source.Releases(t.Context(), "basalt")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].Installable || got[1].Installable {
		t.Errorf("releases = %+v, want the not-accepted release installable and the one without an archive not", got)
	}
}

func TestTheUpdateSourceReadsTheDefaultCopy(t *testing.T) {
	basalt := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, nil)
	vllm := listed(engine.VLLM, "vLLM", engine.FormatSafetensors, nil)
	copies := fixedCopies{c: engineCopies{
		found:     true,
		defaultID: "c-new",
		records: []enginemgr.Record{
			{ID: "c-old", Engine: engine.Basalt, Dir: "/x/old", Version: "0.8.0"},
			{ID: "c-new", Engine: engine.Basalt, Dir: "/x/new", Version: "0.9.0"},
		},
	}}
	source := engineUpdateSource{
		engines:  newEngineList([]engine.Engine{basalt, vllm}, copies),
		installs: channelReleases{versions: map[string][]string{"basalt": {"0.9.0"}}},
	}
	got, err := source.Engines(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "basalt" {
		t.Fatalf("engines = %+v, want only basalt: vLLM has no channel", got)
	}
	if got[0].DefaultVersion != "0.9.0" {
		t.Errorf("default version = %q, want 0.9.0", got[0].DefaultVersion)
	}
	if len(got[0].Versions) != 2 {
		t.Errorf("versions = %v, want both copies", got[0].Versions)
	}
}

func TestTheInstallFollowerRaisesTheNewDefault(t *testing.T) {
	w := &wiring{
		layout: config.Layout{Home: t.TempDir()},
		log:    testLogger(&syncBuffer{}),
		clock:  &fakeClock{now: time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)},
		hub:    events.NewHub(),
	}
	if err := os.MkdirAll(w.layout.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	center := startNotifications(t.Context(), w)
	engines := newEngineList([]engine.Engine{listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, nil)}, fixedCopies{})
	followInstalls(t.Context(), w, center, engines)
	w.hub.Publish(apitypes.TopicEngineInstallFinished, apitypes.EngineInstall{
		ID: "j-1", Engine: "basalt", Version: "0.10.0", State: apitypes.EngineInstallDone,
		MadeDefault: true, RunningOnPrevious: true, PreviousDefaultVersion: "0.9.0",
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		list := center.List(t.Context()).Notifications
		if len(list) == 1 {
			n := list[0]
			if n.Kind != apitypes.NotifyKindEngineUpdated || n.Params[apitypes.NotifyParamRunningOnPrevious] != "true" ||
				n.Params[apitypes.NotifyParamEngineName] != "Basalt" {
				t.Fatalf("notification = %+v, want engine_updated for Basalt, running on the previous copy", n)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("notifications = %+v, want one engine_updated", list)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// savedFeed is an installs fake for the once-a-day floor. Without refresh it
// answers the saved answer; with refresh it counts the request.
type savedFeed struct {
	saved     apitypes.EngineReleases
	hasSaved  bool
	releases  []apitypes.EngineRelease
	refreshes int
}

func (f *savedFeed) Releases(_ context.Context, id string, refresh bool) (apitypes.EngineReleases, error) {
	if refresh {
		f.refreshes++
		out := f.saved
		out.Releases = f.releases
		return out, nil
	}
	if !f.hasSaved {
		return apitypes.EngineReleases{}, &enginemgr.Error{Code: apitypes.CodeEngineFeedFailed, Message: "no answer yet"}
	}
	return f.saved, nil
}

func TestTheFeedIsAskedAtMostOncePerDay(t *testing.T) {
	now := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	offered := []apitypes.EngineRelease{{Version: "0.10.0", Tag: "v0.10.0", Signed: true, ArchiveBytes: 1, Installable: true}}
	cases := []struct {
		name          string
		checkedAt     time.Time
		hasSaved      bool
		wantRefreshes int
	}{
		{"a saved answer younger than a day is used", now.Add(-time.Hour), true, 0},
		{"a saved answer older than a day is refreshed", now.Add(-25 * time.Hour), true, 1},
		{"no saved answer is refreshed", time.Time{}, false, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			feed := &savedFeed{hasSaved: tc.hasSaved, releases: offered}
			if !tc.checkedAt.IsZero() {
				at := tc.checkedAt
				feed.saved.CheckedAt = &at
			}
			feed.saved.Releases = offered
			feed.saved.DefaultComparable = true
			center := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
			source := engineUpdateSource{
				engines:  newEngineList([]engine.Engine{listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, nil)}, fixedCopies{c: basaltCopies()}),
				installs: feed,
				now:      func() time.Time { return now },
			}
			checker := notify.NewChecker(notify.CheckerOptions{
				Center: center, Source: source, Enabled: func() bool { return true },
				Now: func() time.Time { return now }, Sleep: func(context.Context, time.Duration) error { return nil },
				Logger: testLogger(&syncBuffer{}),
			})
			checker.Check(t.Context())
			if feed.refreshes != tc.wantRefreshes {
				t.Errorf("refreshes = %d, want %d", feed.refreshes, tc.wantRefreshes)
			}
			if n := len(center.List(t.Context()).Notifications); n != 1 {
				t.Errorf("notifications = %d, want the update raised from the answer", n)
			}
		})
	}
}

// basaltCopies is one copy of Basalt, 0.9.0, that is the default.
func basaltCopies() engineCopies {
	return engineCopies{
		found:     true,
		defaultID: "c1",
		records:   []enginemgr.Record{{ID: "c1", Engine: engine.Basalt, Dir: "/x/old", Version: "0.9.0"}},
	}
}

// repoInstalls keeps the repository of the engine installs in memory. A read
// of the releases fails the test: a change of the repository sends no
// request. The other methods are not used.
type repoInstalls struct {
	api.EngineInstalls
	t         *testing.T
	effective string
}

func (r *repoInstalls) Releases(_ context.Context, id string, refresh bool) (apitypes.EngineReleases, error) {
	r.t.Fatalf("the save read the releases of %s (refresh %v)", id, refresh)
	return apitypes.EngineReleases{}, nil
}

func (r *repoInstalls) Repository(_ context.Context, id string) (apitypes.EngineRepository, error) {
	return apitypes.EngineRepository{Engine: id, Effective: r.effective}, nil
}

func (r *repoInstalls) SetRepository(_ context.Context, id string, req apitypes.EngineRepositoryRequest) (apitypes.EngineRepository, error) {
	r.effective = "example/basalt"
	if req.Repo != "" {
		r.effective = req.Repo
	}
	return apitypes.EngineRepository{Engine: id, Effective: r.effective}, nil
}

// TestAChangeOfTheRepositoryResolvesItsUpdateNotices: the notices of the old
// repository leave at once, with no check and no request, whatever
// updates.check says. An acceptance of the same repository keeps them, and
// the notices of another engine stay.
func TestAChangeOfTheRepositoryResolvesItsUpdateNotices(t *testing.T) {
	tests := []struct {
		name       string
		req        apitypes.EngineRepositoryRequest
		keepBasalt bool
	}{
		{"another repository", apitypes.EngineRepositoryRequest{Repo: "https://forge.example/team/basalt-fork"}, false},
		{"the same repository, accepted", apitypes.EngineRepositoryRequest{Accept: true}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			center := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
			for _, e := range []struct{ id, name string }{{"basalt", "Basalt"}, {"llamacpp", "llama.cpp"}} {
				_, _, err := center.Raise(t.Context(), notify.Notice{
					Kind: apitypes.NotifyKindEngineUpdate,
					Key:  apitypes.NotifyKindEngineUpdate + "|" + e.id + "|0.10.0",
					Params: map[string]string{
						apitypes.NotifyParamEngine:         e.id,
						apitypes.NotifyParamEngineName:     e.name,
						apitypes.NotifyParamVersion:        "0.10.0",
						apitypes.NotifyParamCurrentVersion: "0.9.0",
					},
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			installs := repositoryNotices{EngineInstalls: &repoInstalls{t: t, effective: "example/basalt"}, center: center}
			if _, err := installs.SetRepository(t.Context(), "basalt", tt.req); err != nil {
				t.Fatal(err)
			}
			left := map[string]bool{}
			for _, n := range center.List(t.Context()).Notifications {
				left[n.Params[apitypes.NotifyParamEngine]] = true
			}
			if left["basalt"] != tt.keepBasalt || !left["llamacpp"] {
				t.Errorf("notices left = %v, want basalt %v and llamacpp true", left, tt.keepBasalt)
			}
		})
	}
}

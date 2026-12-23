package daemon

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/notify"
	"github.com/bambash/spork/internal/store"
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
// release opens the Engines tab of the Models page, so the release counts for the source, and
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
	// The followers write the notices to the state folder. They must end
	// before the temporary folder is removed, also when the test fails. The
	// folder was made first, so its removal comes after this cleanup.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
		defer cancel()
		if err := w.shutdownServices(ctx); err != nil {
			t.Errorf("shut the followers down: %v", err)
		}
	})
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
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("notifications = %+v, want one engine_updated", list)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// A notice is in the list before it is in the file. The shutdown waits for
	// the write.
	if err := w.shutdownServices(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved := notify.Open(notify.Options{Path: filepath.Join(w.layout.StateDir(), notify.FileName)}).List(t.Context()).Notifications
	if len(saved) != 1 || saved[0].Kind != apitypes.NotifyKindEngineUpdated {
		t.Errorf("saved notifications = %+v, want the one engine_updated", saved)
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

// errRecordsUnread stands for the error of a record file that is not read.
var errRecordsUnread = errors.New("the record file is not read")

// copiesByEngine lists the copies of each engine. The test changes them
// between two checks.
type copiesByEngine map[engine.ID]*engineCopies

func (m copiesByEngine) listCopies(_ context.Context, adapter engine.Engine) (engineCopies, error) {
	return *m[adapter.ID()], nil
}

// noticeOf returns the ID of the update notice of the engine in the list.
func noticeOf(list []apitypes.NotificationEntry, engineID string) (string, bool) {
	for _, n := range list {
		if n.Params[apitypes.NotifyParamEngine] == engineID {
			return n.ID, true
		}
	}
	return "", false
}

// TestUnreadRecordsRaiseAndResolveNoNotice: while the records are not read, the
// check neither raises nor resolves a notice. The notice that the person
// dismissed stays dismissed, though the default copy would resolve it.
func TestUnreadRecordsRaiseAndResolveNoNotice(t *testing.T) {
	ctx := t.Context()
	basalt, llama := basaltCopies(), engineCopies{
		found:     true,
		defaultID: "l1",
		records:   []enginemgr.Record{{ID: "l1", Engine: engine.LlamaCpp, Dir: "/x/llama", Version: "0.9.0"}},
	}
	copies := copiesByEngine{engine.Basalt: &basalt, engine.LlamaCpp: &llama}
	unread := false
	releases := channelReleases{versions: map[string][]string{"basalt": {"0.10.0"}, "llamacpp": {"0.10.0"}}}
	source := engineUpdateSource{
		engines: newEngineList([]engine.Engine{
			listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, nil),
			listed(engine.LlamaCpp, "llama.cpp", engine.FormatGGUF, nil),
		}, copies),
		installs: releases,
		known: func() error {
			if unread {
				return errRecordsUnread
			}
			return nil
		},
	}
	center := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
	checker := notify.NewChecker(notify.CheckerOptions{
		Center: center, Source: source, Enabled: func() bool { return true },
		Now: time.Now, Sleep: func(context.Context, time.Duration) error { return nil },
		Logger: testLogger(&syncBuffer{}),
	})

	// With the records known, the check raises the notice of 0.10.0 for both
	// engines. The person dismisses the notice of Basalt. The notice of
	// llama.cpp stays.
	checker.Check(ctx)
	raised := center.List(ctx).Notifications
	basaltNotice, okB := noticeOf(raised, string(engine.Basalt))
	llamaNotice, okL := noticeOf(raised, string(engine.LlamaCpp))
	if len(raised) != 2 || !okB || !okL {
		t.Fatalf("notices = %+v, want the notices of Basalt and llama.cpp", raised)
	}
	if _, err := center.Dismiss(ctx, basaltNotice); err != nil {
		t.Fatalf("dismiss: %v", err)
	}

	// The records are not read, and the default copy of Basalt is now 0.10.0,
	// which would resolve and forget the dismissed notice. The check changes
	// nothing: the llama.cpp notice stays, and Basalt has no notice.
	unread = true
	copies[engine.Basalt].records[0].Version = "0.10.0"
	checker.Check(ctx)
	if got := center.List(ctx).Notifications; len(got) != 1 || got[0].ID != llamaNotice {
		t.Errorf("notices while the records are unread = %+v, want only the llama.cpp notice", got)
	}

	// The records are read again, and the default copy is 0.9.0 with the
	// releases unchanged. The dismissed notice stays dismissed, so no notice of
	// 0.10.0 comes back for Basalt.
	unread = false
	copies[engine.Basalt].records[0].Version = "0.9.0"
	checker.Check(ctx)
	if got := center.List(ctx).Notifications; len(got) != 1 || got[0].ID != llamaNotice {
		t.Errorf("notices after the records are read = %+v, want only the llama.cpp notice", got)
	}

	// A newer release of Basalt is raised as usual.
	releases.versions["basalt"] = []string{"0.10.0", "0.11.0"}
	checker.Check(ctx)
	got := center.List(ctx).Notifications
	newest, ok := noticeOf(got, string(engine.Basalt))
	if len(got) != 2 || !ok || newest == basaltNotice {
		t.Fatalf("notices = %+v, want a new notice of Basalt and the llama.cpp notice", got)
	}
	for _, n := range got {
		if n.ID == newest && n.Params[apitypes.NotifyParamVersion] != "0.11.0" {
			t.Errorf("Basalt notice version = %q, want 0.11.0", n.Params[apitypes.NotifyParamVersion])
		}
	}
}

// TestUnreadRecordsGiveNoEngines: the records are checked before the list, so
// an unread record gives an error and no engine, and the list is not read.
func TestUnreadRecordsGiveNoEngines(t *testing.T) {
	copies := basaltCopies()
	source := engineUpdateSource{
		engines:  newEngineList([]engine.Engine{listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, nil)}, copiesByEngine{engine.Basalt: &copies}),
		installs: forbiddenReleases{t: t},
		known:    func() error { return errRecordsUnread },
	}
	got, err := source.Engines(t.Context())
	if !errors.Is(err, errRecordsUnread) {
		t.Errorf("Engines error = %v, want the unread records", err)
	}
	if len(got) != 0 {
		t.Errorf("engines = %+v, want none", got)
	}
}

// TestTheWiringAsksTheRecordsBeforeTheList: the update source that the daemon
// builds reads the records of the copies, so an unread record gives an error
// and no list.
func TestTheWiringAsksTheRecordsBeforeTheList(t *testing.T) {
	installs, _, _, _, _, _ := unreadInstalls(t)
	w := &wiring{clock: newFakeClock(), engines: newEngineList(nil, installs), installs: installs}
	source := newEngineUpdateSource(w, forbiddenReleases{t: t})
	_, err := source.Engines(t.Context())
	var unread *store.NotReadError
	if !errors.As(err, &unread) {
		t.Fatalf("Engines error = %v, want a *store.NotReadError", err)
	}
}

// sporkTransport is a RoundTripper that answers every request with the body
// and the status, and records each request. It opens no socket.
type sporkTransport struct {
	mu       sync.Mutex
	requests []*http.Request
	// status is the answer's status. Zero means 200.
	status int
	body   string
}

func (s *sporkTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r)
	status := s.status
	if status == 0 {
		status = http.StatusOK
	}
	header := http.Header{"Content-Type": {"application/json"}, "Etag": {`"e1"`}}
	return &http.Response{
		StatusCode:    status,
		Status:        http.StatusText(status),
		Header:        header,
		Body:          io.NopCloser(strings.NewReader(s.body)),
		ContentLength: int64(len(s.body)),
		Request:       r,
	}, nil
}

// count returns the number of requests so far.
func (s *sporkTransport) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// sporkList is the release list of Spork with one published release.
const sporkList = `[{"tag_name":"v0.2.0","prerelease":false,"draft":false,` +
	`"published_at":"2031-03-01T00:00:00Z","assets":[]}]`

// noEngines is an update source with no engine, so no feed of an engine is read.
type noEngines struct{}

func (noEngines) Engines(context.Context) ([]notify.EngineInfo, error) { return nil, nil }

func (noEngines) Releases(context.Context, string) ([]notify.EngineRelease, error) { return nil, nil }

// sporkOptions returns the options of the Spork feed over the transport, with
// the clock now and a cache folder of the test.
func sporkOptions(t *testing.T, tr http.RoundTripper, now func() time.Time) fetch.Options {
	t.Helper()
	return fetch.Options{
		HTTPClient:  &http.Client{Transport: tr},
		CacheDir:    t.TempDir(),
		UserAgent:   "spork/0.1.0",
		ReadTimeout: 5 * time.Second,
		Now:         now,
	}
}

func TestTheSporkFeedIsAskedAtMostOncePerDay(t *testing.T) {
	start := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	cur := start
	now := func() time.Time { return cur }
	tr := &sporkTransport{body: sporkList}
	src := newSporkUpdateSource(sporkOptions(t, tr, now), now)
	ctx := t.Context()

	releases, err := src.SporkReleases(ctx)
	if err != nil || len(releases) != 1 || releases[0].Tag != "v0.2.0" {
		t.Fatalf("first read = %v, %v; want the release v0.2.0", releases, err)
	}
	if n := tr.count(); n != 1 {
		t.Fatalf("requests after the first read = %d, want 1", n)
	}
	cur = start.Add(time.Hour)
	if _, err := src.SporkReleases(ctx); err != nil || tr.count() != 1 {
		t.Errorf("read an hour later: err %v, requests %d; want the saved answer, 1 request", err, tr.count())
	}
	cur = start.Add(25 * time.Hour)
	if _, err := src.SporkReleases(ctx); err != nil || tr.count() != 2 {
		t.Errorf("read a day later: err %v, requests %d; want 2 requests", err, tr.count())
	}
}

func TestTheSporkRequestCarriesNothingAboutTheMachine(t *testing.T) {
	start := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	cur := start
	now := func() time.Time { return cur }
	tr := &sporkTransport{body: sporkList}
	src := newSporkUpdateSource(sporkOptions(t, tr, now), now)
	if _, err := src.SporkReleases(t.Context()); err != nil {
		t.Fatal(err)
	}
	cur = start.Add(25 * time.Hour)
	if _, err := src.SporkReleases(t.Context()); err != nil {
		t.Fatal(err)
	}
	if tr.count() != 2 {
		t.Fatalf("requests = %d, want 2", tr.count())
	}
	first := tr.requests[0]
	if first.Method != http.MethodGet {
		t.Errorf("method = %s, want GET", first.Method)
	}
	if got := first.URL.String(); got != "https://api.github.com/repos/bambash/spork/releases" {
		t.Errorf("URL = %s", got)
	}
	if first.URL.RawQuery != "" {
		t.Errorf("query = %q, want none", first.URL.RawQuery)
	}
	allowed := map[string]bool{"Accept": true, "User-Agent": true, "If-None-Match": true, "Accept-Encoding": true}
	for name := range first.Header {
		if !allowed[name] {
			t.Errorf("header %s is sent, want only Accept and User-Agent", name)
		}
	}
	if got := first.Header.Get("User-Agent"); got != "spork/0.1.0" {
		t.Errorf("User-Agent = %q, want spork/0.1.0", got)
	}
	if first.Header.Get("If-None-Match") != "" {
		t.Error("the first request holds If-None-Match, but no answer is saved yet")
	}
	second := tr.requests[1]
	if second.Header.Get("If-None-Match") == "" {
		t.Error("the second request has no If-None-Match, so the saved answer is not reused")
	}
	for _, name := range []string{"Authorization", "Cookie"} {
		if second.Header.Get(name) != "" {
			t.Errorf("header %s is sent", name)
		}
	}
}

func TestTheUpdateCheckOffAsksNoSporkFeed(t *testing.T) {
	tr := &sporkTransport{body: sporkList}
	now := func() time.Time { return time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC) }
	center := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
	checker := notify.NewChecker(notify.CheckerOptions{
		Center:  center,
		Source:  noEngines{},
		Spork:   newSporkUpdateSource(sporkOptions(t, tr, now), now),
		Running: "0.1.0",
		Enabled: func() bool { return false },
		Now:     now,
		Sleep:   func(context.Context, time.Duration) error { return nil },
		Logger:  testLogger(&syncBuffer{}),
	})
	checker.Check(t.Context())
	if n := tr.count(); n != 0 {
		t.Errorf("requests with the switch off = %d, want 0", n)
	}
	if n := len(center.List(t.Context()).Notifications); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
}

func TestAFailedSporkFeedRaisesNothing(t *testing.T) {
	tr := &sporkTransport{status: http.StatusInternalServerError, body: "the body of the answer"}
	now := func() time.Time { return time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC) }
	center := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
	logs := &syncBuffer{}
	checker := notify.NewChecker(notify.CheckerOptions{
		Center:  center,
		Source:  noEngines{},
		Spork:   newSporkUpdateSource(sporkOptions(t, tr, now), now),
		Running: "0.1.0",
		Enabled: func() bool { return true },
		Now:     now,
		Sleep:   func(context.Context, time.Duration) error { return nil },
		Logger:  testLogger(logs),
	})
	checker.Check(t.Context())
	checker.Check(t.Context())
	if n := len(center.List(t.Context()).Notifications); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
	if n := strings.Count(logs.String(), "the check for a new release of Spork failed"); n != 1 {
		t.Errorf("warnings = %d, want 1; log:\n%s", n, logs.String())
	}
	if strings.Contains(logs.String(), "the body of the answer") {
		t.Errorf("the log holds the body of the answer:\n%s", logs.String())
	}
}

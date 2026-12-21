package notify

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
)

// fakeSpork is a SporkSource. It fails the test on any call when forbid is
// set: the switch is off.
type fakeSpork struct {
	t        *testing.T
	releases []fetch.Release
	err      error
	panics   bool
	calls    int
	forbid   bool
}

func (s *fakeSpork) SporkReleases(context.Context) ([]fetch.Release, error) {
	if s.forbid {
		s.t.Fatal("the checker read the releases of Spork with the switch off")
	}
	s.calls++
	if s.panics {
		panic("feed")
	}
	return s.releases, s.err
}

// tag returns a release with the tag, and no other field.
func tag(t string) fetch.Release { return fetch.Release{Tag: t} }

// sporkFixture returns a checker over a fresh center. It reads the engines
// from engines and the releases of Spork from src, for a daemon that runs
// the version running.
func sporkFixture(t *testing.T, engines *fakeSource, src *fakeSpork, enabled bool, running string) (*Checker, *Center, *fixture, *bytes.Buffer) {
	t.Helper()
	f := newFixture(t)
	c := f.open()
	engines.t = t
	src.t = t
	logs := &bytes.Buffer{}
	k := NewChecker(CheckerOptions{
		Center:  c,
		Source:  engines,
		Spork:   src,
		Running: running,
		Enabled: func() bool { return enabled },
		Now:     f.clock.Now,
		Sleep:   func(context.Context, time.Duration) error { return nil },
		Logger:  slog.New(slog.NewTextHandler(logs, nil)),
	})
	return k, c, f, logs
}

// noEngines is an engine source with no engine that has a release channel.
func noEngines() *fakeSource {
	return &fakeSource{releases: map[string][]EngineRelease{}}
}

func TestANewerSporkReleaseRaisesOneNotice(t *testing.T) {
	src := &fakeSpork{releases: []fetch.Release{tag("v0.2.0"), tag("v0.1.0")}}
	k, c, _, _ := sporkFixture(t, noEngines(), src, true, "0.1.0")
	ctx := context.Background()
	k.Check(ctx)
	k.Check(ctx)
	got := listed(c)
	if len(got) != 1 {
		t.Fatalf("notifications = %d, want 1", len(got))
	}
	n := got[0]
	if n.Kind != apitypes.NotifyKindSporkUpdate || n.Severity != apitypes.NotifySeverityInfo {
		t.Errorf("kind, severity = %q, %q", n.Kind, n.Severity)
	}
	if n.Action != apitypes.NotifyActionSporkRelease || n.Target != "" {
		t.Errorf("action, target = %q, %q, want %q and no target", n.Action, n.Target, apitypes.NotifyActionSporkRelease)
	}
	want := map[string]string{
		apitypes.NotifyParamVersion:        "0.2.0",
		apitypes.NotifyParamCurrentVersion: "0.1.0",
		apitypes.NotifyParamURL:            "https://github.com/bambash/spork/releases/tag/v0.2.0",
	}
	if len(n.Params) != len(want) {
		t.Errorf("params = %v, want %v", n.Params, want)
	}
	for name, v := range want {
		if n.Params[name] != v {
			t.Errorf("param %s = %q, want %q", name, n.Params[name], v)
		}
	}
}

func TestTheNewestSporkReleaseGoesByVersionNotDate(t *testing.T) {
	day := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	src := &fakeSpork{releases: []fetch.Release{
		{Tag: "v0.10.0", PublishedAt: day},
		{Tag: "v0.9.5", PublishedAt: day.AddDate(0, 0, 1)},
	}}
	k, c, _, _ := sporkFixture(t, noEngines(), src, true, "0.9.0")
	k.Check(context.Background())
	got := listed(c)
	if len(got) != 1 || got[0].Params[apitypes.NotifyParamVersion] != "0.10.0" {
		t.Errorf("notifications = %v, want one for 0.10.0", got)
	}
}

func TestNoSporkNoticeWithoutANewerRelease(t *testing.T) {
	tests := []struct {
		name     string
		running  string
		releases []fetch.Release
		// calls is how many times the checker reads the release list.
		calls int
	}{
		{"same version", "0.1.0", []fetch.Release{tag("v0.1.0")}, 1},
		{"older release", "0.2.0", []fetch.Release{tag("v0.1.0")}, 1},
		{"prerelease", "0.1.0", []fetch.Release{{Tag: "v0.2.0", Prerelease: true}}, 1},
		{"suffixed tag", "0.1.0", []fetch.Release{tag("v0.2.0-rc.1")}, 1},
		{"tags that are not versions", "0.1.0", []fetch.Release{tag("latest"), tag("nightly-2031")}, 1},
		{"no release", "0.1.0", nil, 1},
		{"build from source", "0.0.0-dev", []fetch.Release{tag("v0.2.0")}, 0},
		{"development word", "dev", []fetch.Release{tag("v0.2.0")}, 0},
		{"no version", "", []fetch.Release{tag("v0.2.0")}, 0},
		{"running prerelease", "0.1.0-rc.1", []fetch.Release{tag("v0.2.0")}, 0},
		{"running with build suffix", "0.1.0+dirty", []fetch.Release{tag("v0.2.0")}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := &fakeSpork{releases: tt.releases}
			k, c, _, _ := sporkFixture(t, noEngines(), src, true, tt.running)
			k.Check(context.Background())
			if n := len(listed(c)); n != 0 {
				t.Errorf("notifications = %d, want 0", n)
			}
			if src.calls != tt.calls {
				t.Errorf("release list reads = %d, want %d", src.calls, tt.calls)
			}
		})
	}
}

func TestTheSporkCheckOffSendsNoRequest(t *testing.T) {
	src := &fakeSpork{forbid: true, releases: []fetch.Release{tag("v0.2.0")}}
	k, c, _, _ := sporkFixture(t, noEngines(), src, false, "0.1.0")
	k.Check(context.Background())
	if src.calls != 0 {
		t.Errorf("release list reads = %d, want 0", src.calls)
	}
	if n := len(listed(c)); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
}

func TestADismissedSporkReleaseStaysAwayButANewerOneComes(t *testing.T) {
	ctx := context.Background()
	src := &fakeSpork{releases: []fetch.Release{tag("v0.2.0")}}
	k, c, _, _ := sporkFixture(t, noEngines(), src, true, "0.1.0")
	k.Check(ctx)
	first := listed(c)
	if len(first) != 1 {
		t.Fatalf("notifications = %d, want 1", len(first))
	}
	if _, err := c.Dismiss(ctx, first[0].ID); err != nil {
		t.Fatal(err)
	}
	k.Check(ctx)
	if n := len(listed(c)); n != 0 {
		t.Errorf("after a dismissal, notifications = %d, want 0", n)
	}
	// The dismissed release still counts for the meta answer and the status.
	if u, ok := c.SporkUpdate(ctx, "0.1.0"); !ok || u.Version != "0.2.0" {
		t.Errorf("SporkUpdate after a dismissal = %+v, %t; want 0.2.0", u, ok)
	}
	src.releases = []fetch.Release{tag("v0.3.0"), tag("v0.2.0")}
	k.Check(ctx)
	got := listed(c)
	if len(got) != 1 || got[0].Params[apitypes.NotifyParamVersion] != "0.3.0" {
		t.Errorf("notifications = %v, want one for 0.3.0", got)
	}
}

func TestANewerSporkReleaseReplacesTheOlderNotice(t *testing.T) {
	ctx := context.Background()
	src := &fakeSpork{releases: []fetch.Release{tag("v0.2.0")}}
	k, c, _, _ := sporkFixture(t, noEngines(), src, true, "0.1.0")
	k.Check(ctx)
	src.releases = []fetch.Release{tag("v0.3.0"), tag("v0.2.0")}
	k.Check(ctx)
	got := listed(c)
	if len(got) != 1 || got[0].Params[apitypes.NotifyParamVersion] != "0.3.0" {
		t.Errorf("notifications = %v, want exactly one for 0.3.0", got)
	}
}

func TestAFailedSporkReadRaisesNothingAndLogsOneLine(t *testing.T) {
	ctx := context.Background()
	src := &fakeSpork{err: errors.New("offline")}
	k, c, _, logs := sporkFixture(t, noEngines(), src, true, "0.1.0")
	k.Check(ctx)
	k.Check(ctx)
	if n := len(listed(c)); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
	if n := strings.Count(logs.String(), "the check for a new release of Spork failed"); n != 1 {
		t.Errorf("warnings = %d, want 1", n)
	}
	if _, failed := k.LastCheck(); !failed {
		t.Error("last check does not report the failure")
	}
	src.err = nil
	k.Check(ctx)
	if _, failed := k.LastCheck(); failed {
		t.Error("a check that works still reports a failure")
	}
}

func TestAFailedSporkReadKeepsTheEngineCheck(t *testing.T) {
	engines := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{
		"basalt": {rel("v0.10.0")},
	}}
	src := &fakeSpork{err: errors.New("offline")}
	k, c, _, _ := sporkFixture(t, engines, src, true, "0.1.0")
	k.Check(context.Background())
	got := listed(c)
	if len(got) != 1 || got[0].Kind != apitypes.NotifyKindEngineUpdate {
		t.Errorf("notifications = %v, want one engine update", got)
	}
}

func TestAPanickingSporkReadIsAFailure(t *testing.T) {
	src := &fakeSpork{panics: true}
	k, _, _, logs := sporkFixture(t, noEngines(), src, true, "0.1.0")
	k.Check(context.Background())
	if _, failed := k.LastCheck(); !failed {
		t.Error("last check does not report the panic as a failure")
	}
	if n := strings.Count(logs.String(), "the check for a new release of Spork failed"); n != 1 {
		t.Errorf("warnings = %d, want 1", n)
	}
}

func TestTheSporkNoticeLeavesWhenTheDaemonRunsItsVersion(t *testing.T) {
	ctx := context.Background()
	src := &fakeSpork{releases: []fetch.Release{tag("v0.2.0")}}
	k, c, _, _ := sporkFixture(t, noEngines(), src, true, "0.1.0")
	k.Check(ctx)
	c.ResolveSporkUpdates(ctx, "0.1.0")
	if n := len(listed(c)); n != 1 {
		t.Fatalf("notifications after a resolve at the old version = %d, want 1", n)
	}
	c.ResolveSporkUpdates(ctx, "0.2.0")
	if n := len(listed(c)); n != 0 {
		t.Fatalf("notifications after the daemon runs 0.2.0 = %d, want 0", n)
	}

	// A dismissal that the daemon outgrows is forgotten too, so the same
	// release counts again if the daemon falls back to an older version.
	k.Check(ctx)
	first := listed(c)
	if len(first) != 1 {
		t.Fatalf("notifications = %d, want 1", len(first))
	}
	if _, err := c.Dismiss(ctx, first[0].ID); err != nil {
		t.Fatal(err)
	}
	c.ResolveSporkUpdates(ctx, "0.2.0")
	k.Check(ctx)
	if n := len(listed(c)); n != 1 {
		t.Errorf("notifications after the dismissal was forgotten = %d, want 1", n)
	}
}

func TestSporkUpdateReportsTheNewestKnownRelease(t *testing.T) {
	ctx := context.Background()
	src := &fakeSpork{releases: []fetch.Release{tag("v0.2.0")}}
	k, c, f, _ := sporkFixture(t, noEngines(), src, true, "0.1.0")
	k.Check(ctx)
	want := apitypes.SporkUpdate{Version: "0.2.0", URL: "https://github.com/bambash/spork/releases/tag/v0.2.0"}
	if u, ok := c.SporkUpdate(ctx, "0.1.0"); !ok || u != want {
		t.Errorf("SporkUpdate = %+v, %t; want %+v", u, ok, want)
	}
	if _, ok := c.SporkUpdate(ctx, "0.2.0"); ok {
		t.Error("SporkUpdate for the version that is run = found, want none")
	}
	if _, ok := c.SporkUpdate(ctx, "0.0.0-dev"); ok {
		t.Error("SporkUpdate for a build from source = found, want none")
	}
	first := listed(c)
	if _, err := c.Dismiss(ctx, first[0].ID); err != nil {
		t.Fatal(err)
	}
	f.clock.add(DismissedFor + time.Hour)
	if _, ok := c.SporkUpdate(ctx, "0.1.0"); ok {
		t.Error("SporkUpdate for a dismissal older than DismissedFor = found, want none")
	}
}

// TestANonVersionTagInTheFeedRaisesNothing: a tag that is not a release version
// is not offered, whatever the feed says about it, and the checker reads the
// list once.
func TestANonVersionTagInTheFeedRaisesNothing(t *testing.T) {
	tags := []string{
		"1.2.3 ",
		"1.2 .3",
		"1.2.3\x01",
		"<b>1.2.3</b>",
		strings.Repeat("1", 65),
	}
	for _, tag := range tags {
		t.Run(tag, func(t *testing.T) {
			src := &fakeSpork{releases: []fetch.Release{{Tag: tag}}}
			k, c, _, _ := sporkFixture(t, noEngines(), src, true, "0.1.0")
			k.Check(context.Background())
			if n := len(listed(c)); n != 0 {
				t.Errorf("notifications = %d, want 0", n)
			}
			if src.calls != 1 {
				t.Errorf("release list reads = %d, want 1", src.calls)
			}
		})
	}
}

// TestAFailedReadKeepsTheNoticeOfANewerRelease: a read that fails after a
// notice is raised leaves the notice in the list and resolves nothing.
func TestAFailedReadKeepsTheNoticeOfANewerRelease(t *testing.T) {
	ctx := context.Background()
	src := &fakeSpork{releases: []fetch.Release{tag("v0.2.0")}}
	k, c, _, _ := sporkFixture(t, noEngines(), src, true, "0.1.0")
	k.Check(ctx)
	before := listed(c)
	if len(before) != 1 {
		t.Fatalf("notifications before the failure = %d, want 1", len(before))
	}
	src.err = errors.New("offline")
	k.Check(ctx)
	after := listed(c)
	if len(after) != 1 || after[0].ID != before[0].ID || after[0].Params[apitypes.NotifyParamVersion] != "0.2.0" {
		t.Errorf("notifications after the failed read = %v, want the same notice for 0.2.0", after)
	}
	if _, failed := k.LastCheck(); !failed {
		t.Error("last check does not report the failure")
	}
	if u, ok := c.SporkUpdate(ctx, "0.1.0"); !ok || u.Version != "0.2.0" {
		t.Errorf("SporkUpdate after the failed read = %+v, %t; want 0.2.0", u, ok)
	}
}

func TestIsReleaseVersion(t *testing.T) {
	tests := []struct {
		v    string
		want bool
	}{
		{"0.1.0", true},
		{"v0.1.0", true},
		{"1", true},
		{"1.2.3.4", true},
		{"", false},
		{"v", false},
		{"0.0.0-dev", false},
		{"dev", false},
		{"0.1.0-rc.1", false},
		{"0.1.0+dirty", false},
		{"1..2", false},
		{"1.2.3.4.5", false},
		{"abc1234", false},
		{" 1.0", false},
		{"1.2.3 ", false},
		{"1.2 .3", false},
		{"1.2.3\x01", false},
		{"1.2.3\n", false},
		{"<b>1.2.3</b>", false},
		{strings.Repeat("1", 65), false},
		{"1." + strings.Repeat("1", 63), false},
	}
	for _, tt := range tests {
		if got := IsReleaseVersion(tt.v); got != tt.want {
			t.Errorf("IsReleaseVersion(%q) = %t, want %t", tt.v, got, tt.want)
		}
	}
}

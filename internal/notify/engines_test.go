package notify

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fakeSource is an UpdateSource. It fails the test on any call when forbid
// is set: the switch is off.
type fakeSource struct {
	t        *testing.T
	engines  []EngineInfo
	releases map[string][]EngineRelease
	err      error
	calls    int
	forbid   bool
}

func (s *fakeSource) Engines(context.Context) ([]EngineInfo, error) {
	if s.forbid {
		s.t.Fatal("the checker asked for the engines with the switch off")
	}
	s.calls++
	return s.engines, nil
}

func (s *fakeSource) Releases(_ context.Context, engine string) ([]EngineRelease, error) {
	if s.forbid {
		s.t.Fatal("the checker read a feed with the switch off")
	}
	s.calls++
	return s.releases[engine], s.err
}

var basalt = EngineInfo{ID: "basalt", Name: "Basalt", DefaultVersion: "0.9.0", Versions: []string{"0.9.0"}}

func rel(v string) EngineRelease { return EngineRelease{Version: v, Installable: true} }

// checkerFixture returns a checker over a fresh center and the source.
func checkerFixture(t *testing.T, src *fakeSource, enabled bool) (*Checker, *Center, *fixture, *bytes.Buffer) {
	t.Helper()
	f := newFixture(t)
	c := f.open()
	src.t = t
	logs := &bytes.Buffer{}
	k := NewChecker(CheckerOptions{
		Center:  c,
		Source:  src,
		Enabled: func() bool { return enabled },
		Now:     f.clock.Now,
		Sleep:   func(context.Context, time.Duration) error { return nil },
		Logger:  slog.New(slog.NewTextHandler(logs, nil)),
	})
	return k, c, f, logs
}

func listed(c *Center) []apitypes.NotificationEntry {
	return c.List(context.Background()).Notifications
}

func TestCheckRaisesTheNewerRelease(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{
		"basalt": {rel("v0.10.0"), rel("v0.9.0")},
	}}
	k, c, _, _ := checkerFixture(t, src, true)
	k.Check(context.Background())
	got := listed(c)
	if len(got) != 1 {
		t.Fatalf("notifications = %d, want 1", len(got))
	}
	n := got[0]
	if n.Kind != apitypes.NotifyKindEngineUpdate || n.Action != apitypes.NotifyActionEngineInstall || n.Target != apitypes.NotifyTargetEngines {
		t.Errorf("kind, action, target = %q, %q, %q", n.Kind, n.Action, n.Target)
	}
	want := map[string]string{
		apitypes.NotifyParamEngine: "basalt", apitypes.NotifyParamEngineName: "Basalt",
		apitypes.NotifyParamVersion: "v0.10.0", apitypes.NotifyParamCurrentVersion: "0.9.0",
	}
	for k, v := range want {
		if n.Params[k] != v {
			t.Errorf("param %s = %q, want %q", k, n.Params[k], v)
		}
	}
}

func TestCheckRaisesNothingForTheSameOrAnOlderRelease(t *testing.T) {
	for _, v := range []string{"0.9.0", "0.8.0"} {
		src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel(v)}}}
		k, c, _, _ := checkerFixture(t, src, true)
		k.Check(context.Background())
		if n := len(listed(c)); n != 0 {
			t.Errorf("release %s: notifications = %d, want 0", v, n)
		}
	}
}

func TestCheckPassesOverPrereleasesAndReleasesItCannotInstall(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{
		"basalt": {
			{Version: "v0.10.0", Prerelease: true, Installable: true},
			{Version: "v0.11.0-rc.1", Installable: true},
			{Version: "v0.12.0", Installable: false},
		},
	}}
	k, c, _, _ := checkerFixture(t, src, true)
	k.Check(context.Background())
	if n := len(listed(c)); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
}

func TestCheckRaisesNothingForAVersionThatIsInstalled(t *testing.T) {
	engine := basalt
	engine.Versions = []string{"0.9.0", "0.10.0"}
	src := &fakeSource{engines: []EngineInfo{engine}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	k.Check(context.Background())
	if n := len(listed(c)); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
}

func TestCheckRaisesOneNoticePerVersion(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, f, _ := checkerFixture(t, src, true)
	k.Check(context.Background())
	k.Check(context.Background())
	if n := len(listed(c)); n != 1 {
		t.Errorf("notifications = %d, want 1", n)
	}
	raised := 0
	for _, ch := range f.events.changes() {
		if strings.HasPrefix(ch, apitypes.NotifyChangeRaised+":") {
			raised++
		}
	}
	if raised != 1 {
		t.Errorf("raised events = %d, want 1", raised)
	}
}

func TestANewerReleaseReplacesTheOlderNotice(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	k.Check(context.Background())
	src.releases["basalt"] = []EngineRelease{rel("v0.11.0"), rel("v0.10.0")}
	k.Check(context.Background())
	got := listed(c)
	if len(got) != 1 || got[0].Params[apitypes.NotifyParamVersion] != "v0.11.0" {
		t.Errorf("notifications = %+v, want one notice of v0.11.0", got)
	}
}

func TestADismissedUpdateStaysAwayButANewVersionComes(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	if _, err := c.Dismiss(ctx, listed(c)[0].ID); err != nil {
		t.Fatal(err)
	}
	k.Check(ctx)
	if n := len(listed(c)); n != 0 {
		t.Fatalf("after a dismissal: notifications = %d, want 0", n)
	}
	src.releases["basalt"] = []EngineRelease{rel("v0.11.0"), rel("v0.10.0")}
	k.Check(ctx)
	if n := len(listed(c)); n != 1 {
		t.Errorf("after v0.11.0: notifications = %d, want 1", n)
	}
}

func TestTheUpdateLeavesWhenItIsInstalled(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	k.Check(context.Background())
	src.engines = []EngineInfo{{ID: "basalt", Name: "Basalt", DefaultVersion: "0.10.0", Versions: []string{"0.9.0", "0.10.0"}}}
	k.Check(context.Background())
	if n := len(listed(c)); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
}

func TestTheSwitchOffSendsNoRequest(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, forbid: true}
	k, _, _, _ := checkerFixture(t, src, false)
	ctx := context.Background()
	k.Check(ctx)
	sleeps := 0
	k.sleep = func(context.Context, time.Duration) error {
		sleeps++
		if sleeps > 2 {
			return context.Canceled
		}
		return nil
	}
	k.Run(ctx)
	if src.calls != 0 {
		t.Errorf("source calls = %d, want 0", src.calls)
	}
	if at, _ := k.LastCheck(); !at.IsZero() {
		t.Errorf("last check = %v, want the zero time", at)
	}
}

func TestAFailedCheckRaisesNothingAndLogsOnce(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}, err: errors.New("offline")}
	k, c, _, logs := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	k.Check(ctx)
	if n := len(listed(c)); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
	if n := strings.Count(logs.String(), "the check for engine updates failed"); n != 1 {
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
	src.err = errors.New("offline again")
	k.Check(ctx)
	if n := strings.Count(logs.String(), "the check for engine updates failed"); n != 2 {
		t.Errorf("warnings after a new failure = %d, want 2", n)
	}
}

func TestRunWaitsTwoMinutesThenADay(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{}}
	k, _, _, _ := checkerFixture(t, src, true)
	var durations []time.Duration
	k.sleep = func(_ context.Context, d time.Duration) error {
		durations = append(durations, d)
		if len(durations) == 3 {
			return context.Canceled
		}
		return nil
	}
	k.Run(context.Background())
	want := []time.Duration{FirstCheckAfter, CheckEvery, CheckEvery}
	if len(durations) != 3 || durations[0] != want[0] || durations[1] != want[1] || durations[2] != want[2] {
		t.Errorf("sleeps = %v, want %v", durations, want)
	}
	// Two checks, each reads the engine list and one feed.
	if src.calls != 4 {
		t.Errorf("source calls = %d, want 4", src.calls)
	}
}

func installDone(id string, made bool) InstallJob {
	return InstallJob{
		ID: id, Engine: "basalt", EngineName: "Basalt", Version: "0.10.0", State: apitypes.EngineInstallDone,
		MadeDefault: made, PreviousVersion: "0.9.0", RunningOnPrevious: true,
	}
}

func TestADoneInstallResolvesTheUpdateAndSaysWhatRuns(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	job := installDone("j-1", true)
	c.NoteInstall(ctx, job)
	c.NoteInstall(ctx, job)
	got := listed(c)
	if len(got) != 1 || got[0].Kind != apitypes.NotifyKindEngineUpdated {
		t.Fatalf("notifications = %+v, want one engine_updated", got)
	}
	if got[0].Params[apitypes.NotifyParamRunningOnPrevious] != "true" {
		t.Errorf("running_on_previous = %q, want true", got[0].Params[apitypes.NotifyParamRunningOnPrevious])
	}
}

func TestAFailedInstallKeepsTheUpdate(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	c.NoteInstall(ctx, InstallJob{
		ID: "j-1", Engine: "basalt", EngineName: "Basalt", Version: "0.10.0",
		State: apitypes.EngineInstallFailed, FailedStep: "verify", Code: "checksum_mismatch",
	})
	got := listed(c)
	if len(got) != 2 {
		t.Fatalf("notifications = %d, want 2", len(got))
	}
	var failure apitypes.NotificationEntry
	for _, n := range got {
		if n.Kind == apitypes.NotifyKindEngineUpdateFailed {
			failure = n
		}
	}
	if failure.Severity != apitypes.NotifySeverityProblem || failure.Action != apitypes.NotifyActionEngineInstall {
		t.Errorf("failure = severity %q, action %q", failure.Severity, failure.Action)
	}
	c.NoteInstall(ctx, installDone("j-2", true))
	if got := listed(c); len(got) != 1 || got[0].Kind != apitypes.NotifyKindEngineUpdated {
		t.Errorf("after a done job: notifications = %+v, want one engine_updated", got)
	}
}

func TestAnInstallWithoutTheDefaultSaysNothing(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	c.NoteInstall(ctx, installDone("j-1", false))
	if n := len(listed(c)); n != 0 {
		t.Errorf("notifications = %d, want 0", n)
	}
}

func TestADoneInstallThatCouldNotMakeTheDefaultRaisesTheFailure(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	job := installDone("j-1", false)
	job.DefaultError = "the copy is locked"
	c.NoteInstall(ctx, job)
	got := listed(c)
	if len(got) != 1 || got[0].Kind != apitypes.NotifyKindEngineUpdateFailed {
		t.Fatalf("notifications = %+v, want one engine_update_failed", got)
	}
}

// panicOnce is a source that panics on its first engine list, and then works.
type panicOnce struct {
	fakeSource
	panicked bool
}

func (p *panicOnce) Engines(ctx context.Context) ([]EngineInfo, error) {
	if !p.panicked {
		p.panicked = true
		panic("a feed of the test panicked")
	}
	return p.fakeSource.Engines(ctx)
}

func TestAPanickingCheckEndsAsAFailureAndTheLoopGoesOn(t *testing.T) {
	src := &panicOnce{fakeSource: fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}}
	f := newFixture(t)
	c := f.open()
	src.t = t
	logs := &bytes.Buffer{}
	k := NewChecker(CheckerOptions{
		Center: c, Source: src, Enabled: func() bool { return true }, Now: f.clock.Now,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	sleeps := 0
	k.sleep = func(context.Context, time.Duration) error {
		sleeps++
		if sleeps > 2 {
			return context.Canceled
		}
		return nil
	}
	k.Run(context.Background())
	if _, failed := k.LastCheck(); failed {
		t.Error("the second check worked, but the last check reports a failure")
	}
	if n := len(listed(c)); n != 1 {
		t.Errorf("notifications = %d, want the notice of the second check", n)
	}
	if !strings.Contains(logs.String(), "the update check panicked") {
		t.Errorf("the log does not name the panic: %s", logs.String())
	}
}

func TestAWakeRunsTheCheckNow(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, false)
	var on atomic.Bool
	k.enabled = on.Load
	// The wait models a day: it ends only when Run ends or a Wake comes.
	k.sleep = func(ctx context.Context, _ time.Duration) error {
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		k.Run(ctx)
		close(done)
	}()
	on.Store(true)
	k.Wake()
	deadline := time.Now().Add(5 * time.Second)
	for len(listed(c)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the woken check raised nothing")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestADismissedNoticeStaysDismissedWhenNothingIsOffered(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	if _, err := c.Dismiss(ctx, listed(c)[0].ID); err != nil {
		t.Fatal(err)
	}
	src.releases["basalt"] = nil
	k.Check(ctx)
	src.releases["basalt"] = []EngineRelease{rel("v0.10.0")}
	k.Check(ctx)
	if n := len(listed(c)); n != 0 {
		t.Errorf("after a check with nothing to offer: notifications = %d, want the dismissed one to stay away", n)
	}
}

func TestANoticeLeavesWhenItsVersionIsInstalledEvenWithNothingOffered(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	src.engines = []EngineInfo{{ID: "basalt", Name: "Basalt", DefaultVersion: "0.9.0", Versions: []string{"0.9.0", "0.10.0"}}}
	src.releases["basalt"] = nil
	k.Check(ctx)
	if n := len(listed(c)); n != 0 {
		t.Errorf("notifications = %d, want 0 after the version was installed", n)
	}
}

func TestTwoEnginesEachGetTheirOwnNotice(t *testing.T) {
	llama := EngineInfo{ID: "llama", Name: "llama.cpp", DefaultVersion: "1.0.0", Versions: []string{"1.0.0"}}
	src := &fakeSource{engines: []EngineInfo{basalt, llama}, releases: map[string][]EngineRelease{
		"basalt": {rel("v0.10.0")},
		"llama":  {rel("v1.1.0")},
	}}
	k, c, _, _ := checkerFixture(t, src, true)
	k.Check(context.Background())
	got := listed(c)
	keys := map[string]string{}
	for _, n := range got {
		keys[n.Params[apitypes.NotifyParamEngine]] = n.Params[apitypes.NotifyParamVersion]
	}
	if len(got) != 2 || keys["basalt"] != "v0.10.0" || keys["llama"] != "v1.1.0" {
		t.Errorf("notifications = %+v, want one notice per engine", got)
	}
}

func TestACancelledJobRaisesNothingAndLeavesTheUpdate(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	c.NoteInstall(ctx, InstallJob{ID: "j-1", Engine: "basalt", Version: "0.10.0", State: apitypes.EngineInstallCancelled})
	got := listed(c)
	if len(got) != 1 || got[0].Kind != apitypes.NotifyKindEngineUpdate {
		t.Errorf("notifications = %+v, want only the update", got)
	}
}

func TestTheSameFailedEventTwiceRaisesOneNotice(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	failed := InstallJob{ID: "j-1", Engine: "basalt", Version: "0.10.0", State: apitypes.EngineInstallFailed,
		FailedStep: "download", Code: "download_failed", Message: "The download stopped."}
	c.NoteInstall(ctx, failed)
	c.NoteInstall(ctx, failed)
	var failures []apitypes.NotificationEntry
	for _, n := range listed(c) {
		if n.Kind == apitypes.NotifyKindEngineUpdateFailed {
			failures = append(failures, n)
		}
	}
	if len(failures) != 1 {
		t.Fatalf("failures = %d, want 1", len(failures))
	}
	if got := failures[0].Params[apitypes.NotifyParamMessage]; got != "The download stopped." {
		t.Errorf("message = %q, want the message of the job", got)
	}
}

func TestADefaultThatCouldNotBeMadeIsAFailureWithItsReason(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	job := installDone("j-1", false)
	job.DefaultError = "The copy is in use."
	c.NoteInstall(ctx, job)
	got := listed(c)
	if len(got) != 1 || got[0].Params[apitypes.NotifyParamStep] != apitypes.EngineInstallStepMakeDefault ||
		got[0].Params[apitypes.NotifyParamMessage] != "The copy is in use." {
		t.Errorf("notifications = %+v, want a failure at the step make_default with the reason", got)
	}
}

func TestResolveEngineUpdatesLeavesTheOtherEnginesAndAsksNothing(t *testing.T) {
	llama := EngineInfo{ID: "llama", Name: "llama.cpp", DefaultVersion: "1.0.0", Versions: []string{"1.0.0"}}
	src := &fakeSource{engines: []EngineInfo{basalt, llama}, releases: map[string][]EngineRelease{
		"basalt": {rel("v0.10.0")},
		"llama":  {rel("v1.1.0")},
	}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	calls := src.calls
	c.ResolveEngineUpdates(ctx, "basalt")
	got := listed(c)
	if len(got) != 1 || got[0].Params[apitypes.NotifyParamEngine] != "llama" {
		t.Errorf("notifications = %+v, want the notice of llama only", got)
	}
	if src.calls != calls {
		t.Errorf("the resolve asked the source %d times, want none", src.calls-calls)
	}
}

func TestResolveEngineUpdatesForgetsTheDismissal(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	ctx := context.Background()
	k.Check(ctx)
	if _, err := c.Dismiss(ctx, listed(c)[0].ID); err != nil {
		t.Fatal(err)
	}
	c.ResolveEngineUpdates(ctx, "basalt")
	k.Check(ctx)
	if n := len(listed(c)); n != 1 {
		t.Errorf("after the resolve and a check: notifications = %d, want 1", n)
	}
}

func TestResolveEngineUpdatesOfNoEngineChangesNothing(t *testing.T) {
	src := &fakeSource{engines: []EngineInfo{basalt}, releases: map[string][]EngineRelease{"basalt": {rel("v0.10.0")}}}
	k, c, _, _ := checkerFixture(t, src, true)
	k.Check(context.Background())
	c.ResolveEngineUpdates(context.Background(), "")
	if n := len(listed(c)); n != 1 {
		t.Errorf("notifications = %d, want 1", n)
	}
}

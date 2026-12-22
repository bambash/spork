package notify

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// testClock is a clock that a test moves.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *testClock) add(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

// counter gives each read the next number, as big-endian bytes. It starts
// at 0x00010203, so the first ID is "n-00010203". A byte counter would repeat
// after 64 IDs, and a list of 200 notifications needs 200 IDs.
type counter struct {
	mu sync.Mutex
	n  uint32
}

func (c *counter) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.n + 0x00010203
	c.n++
	for i := range p {
		p[i] = byte(v >> (8 * (len(p) - 1 - i)))
	}
	return len(p), nil
}

// published records the events of the Center.
type published struct {
	mu     sync.Mutex
	events []apitypes.NotificationChange
}

func (p *published) Publish(topic string, data any) {
	if topic != apitypes.TopicNotification {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, data.(apitypes.NotificationChange))
}

func (p *published) changes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, len(p.events))
	for i, e := range p.events {
		out[i] = e.Change + ":" + e.ID
	}
	return out
}

type fixture struct {
	path   string
	clock  *testClock
	events *published
	logs   *bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{
		path:   filepath.Join(t.TempDir(), FileName),
		clock:  &testClock{now: time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)},
		events: &published{},
		logs:   &bytes.Buffer{},
	}
}

func (f *fixture) open() *Center {
	return Open(Options{
		Path: f.path, Events: f.events, Now: f.clock.Now, Rand: &counter{},
		Logger: slog.New(slog.NewTextHandler(f.logs, nil)),
	})
}

func failed(n int) Notice {
	return Notice{
		Kind: apitypes.NotifyKindDownloadFailed,
		Key:  fmt.Sprintf("download_failed|d-%04d", n),
		Params: map[string]string{
			apitypes.NotifyParamRepo: "example/tern-9b", apitypes.NotifyParamLabel: "Q4_K_M", apitypes.NotifyParamCode: "hub_failed",
		},
	}
}

func TestRaiseAddsANotificationAndPublishesIt(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	entry, raised, err := c.Raise(t.Context(), failed(1))
	if err != nil || !raised {
		t.Fatalf("Raise = %v, %v; want a new notification", raised, err)
	}
	if entry.ID != "n-00010203" || entry.Severity != apitypes.NotifySeverityProblem ||
		entry.Target != apitypes.NotifyTargetDiscover || entry.Action != "" {
		t.Errorf("entry = %+v", entry)
	}
	if entry.Params["repo"] != "example/tern-9b" || entry.Params["label"] != "Q4_K_M" || entry.Params["code"] != "hub_failed" {
		t.Errorf("params = %v", entry.Params)
	}
	list := c.List(t.Context())
	if len(list.Notifications) != 1 || list.Unread != 1 {
		t.Errorf("list = %+v, want one unread", list)
	}
	if got := f.events.changes(); len(got) != 1 || got[0] != "raised:n-00010203" {
		t.Errorf("events = %v, want [raised:n-00010203]", got)
	}
	if f.events.events[0].Entry == nil {
		t.Error("the raised event has no entry")
	}
}

func TestRaiseWithAListedKeyChangesNothing(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	first, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	again, raised, err := c.Raise(t.Context(), failed(1))
	if err != nil || raised {
		t.Fatalf("second Raise = %v, %v; want no new notification", raised, err)
	}
	if again.ID != first.ID {
		t.Errorf("second Raise ID = %s, want %s", again.ID, first.ID)
	}
	if n := len(c.List(t.Context()).Notifications); n != 1 {
		t.Errorf("list has %d entries, want 1", n)
	}
	if got := f.events.changes(); len(got) != 1 {
		t.Errorf("events = %v, want one", got)
	}
}

func TestADismissedKeyStaysAwayForThirtyDays(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	entry, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dismiss(t.Context(), entry.ID); err != nil {
		t.Fatal(err)
	}
	if _, raised, _ := c.Raise(t.Context(), failed(1)); raised {
		t.Error("a dismissed key raised at once")
	}
	f.clock.add(DismissedFor - time.Minute)
	if _, raised, _ := c.Raise(t.Context(), failed(1)); raised {
		t.Error("a dismissed key raised before 30 days")
	}
	f.clock.add(2 * time.Minute)
	if _, raised, _ := c.Raise(t.Context(), failed(1)); !raised {
		t.Error("a dismissed key did not raise after 30 days")
	}
	if _, raised, _ := c.Raise(t.Context(), failed(2)); !raised {
		t.Error("another key did not raise after a dismissal")
	}
}

func TestResolveRemovesTheFactWithoutRememberingIt(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	first, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	c.Resolve(t.Context(), failed(1).Key)
	if n := len(c.List(t.Context()).Notifications); n != 0 {
		t.Fatalf("list has %d entries after Resolve, want 0", n)
	}
	if got := f.events.changes(); got[len(got)-1] != "resolved:"+first.ID {
		t.Errorf("last event = %q, want resolved:%s", got[len(got)-1], first.ID)
	}
	if _, raised, _ := c.Raise(t.Context(), failed(1)); !raised {
		t.Error("a resolved fact did not raise again")
	}
	if _, _, err := c.Raise(t.Context(), failed(2)); err != nil {
		t.Fatal(err)
	}
	c.ResolvePrefix(t.Context(), "download_failed|")
	if n := len(c.List(t.Context()).Notifications); n != 0 {
		t.Errorf("list has %d entries after ResolvePrefix, want 0", n)
	}
	if _, _, err := c.Raise(t.Context(), failed(3)); err != nil {
		t.Fatal(err)
	}
	c.ResolvePrefix(t.Context(), "")
	if n := len(c.List(t.Context()).Notifications); n != 1 {
		t.Errorf("list has %d entries after ResolvePrefix with an empty prefix, want 1", n)
	}
}

func TestMarkReadAndMarkAllRead(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	first, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := c.Raise(t.Context(), failed(2))
	if err != nil {
		t.Fatal(err)
	}
	list, err := c.MarkRead(t.Context(), first.ID)
	if err != nil || list.Unread != 1 {
		t.Fatalf("MarkRead = %+v, %v; want one unread", list, err)
	}
	if _, err := c.MarkRead(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	list, err = c.MarkAllRead(t.Context())
	if err != nil || list.Unread != 0 {
		t.Fatalf("MarkAllRead = %+v, %v; want none unread", list, err)
	}
	if _, err := c.MarkRead(t.Context(), "n-ffffffff"); !errors.Is(err, ErrNotFound) {
		t.Errorf("MarkRead of an unknown ID = %v, want ErrNotFound", err)
	}
	want := []string{"raised:" + first.ID, "raised:" + second.ID, "read:" + first.ID, "read:"}
	if got := f.events.changes(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("events = %v, want %v", got, want)
	}
}

func TestDismissAllRemembersEveryKey(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	for i := 1; i <= 3; i++ {
		if _, _, err := c.Raise(t.Context(), failed(i)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := c.DismissAll(t.Context())
	if err != nil || len(list.Notifications) != 0 {
		t.Fatalf("DismissAll = %+v, %v; want an empty list", list, err)
	}
	if got := f.events.changes(); got[len(got)-1] != "dismissed:" {
		t.Errorf("last event = %q, want dismissed:", got[len(got)-1])
	}
	for i := 1; i <= 3; i++ {
		if _, raised, _ := c.Raise(t.Context(), failed(i)); raised {
			t.Errorf("dismissed key %d raised again", i)
		}
	}
	if _, err := c.Dismiss(t.Context(), "n-ffffffff"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Dismiss of an unknown ID = %v, want ErrNotFound", err)
	}
}

func TestTheListKeepsTwoHundredAndTheOldestReadLeavesFirst(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	var ids []string
	for i := range MaxNotifications {
		entry, _, err := c.Raise(t.Context(), failed(i))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, entry.ID)
		f.clock.add(time.Second)
	}
	tenth := ids[9]
	if _, err := c.MarkRead(t.Context(), tenth); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Raise(t.Context(), failed(MaxNotifications)); err != nil {
		t.Fatal(err)
	}
	list := c.List(t.Context())
	if len(list.Notifications) != MaxNotifications {
		t.Fatalf("list has %d entries, want %d", len(list.Notifications), MaxNotifications)
	}
	for _, e := range list.Notifications {
		if e.ID == tenth {
			t.Error("the oldest read notification stayed")
		}
	}
	if !hasID(list, ids[0]) {
		t.Error("the oldest unread notification left before the read one")
	}
	if _, _, err := c.Raise(t.Context(), failed(MaxNotifications+1)); err != nil {
		t.Fatal(err)
	}
	if hasID(c.List(t.Context()), ids[0]) {
		t.Error("with no read notification, the oldest one stayed")
	}
}

// hasID reports whether the list holds a notification with the ID.
func hasID(list apitypes.NotificationList, id string) bool {
	for _, e := range list.Notifications {
		if e.ID == id {
			return true
		}
	}
	return false
}

func TestRaiseRefusesParamsThatDoNotFit(t *testing.T) {
	withParam := func(name, value string) Notice {
		n := failed(1)
		n.Params[name] = value
		return n
	}
	noCode := failed(1)
	delete(noCode.Params, apitypes.NotifyParamCode)
	cases := []struct {
		name string
		n    Notice
	}{
		{"an unknown kind", Notice{Kind: "mystery", Key: "mystery|1", Params: map[string]string{}}},
		{"an empty key", func() Notice { n := failed(1); n.Key = ""; return n }()},
		{"a key that is too long", func() Notice { n := failed(1); n.Key = strings.Repeat("k", MaxKeyBytes+1); return n }()},
		{"a missing parameter", noCode},
		{"an extra parameter", withParam("path", "/an/invented/path")},
		{"a value that is too long", withParam(apitypes.NotifyParamLabel, strings.Repeat("x", MaxParamBytes+1))},
		{"a value with a line break", withParam(apitypes.NotifyParamRepo, "example/tern\n9b")},
		{"a value that is not UTF-8", withParam(apitypes.NotifyParamLabel, "\xff")},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.open()
			_, raised, err := c.Raise(t.Context(), tt.n)
			if !errors.Is(err, ErrInvalid) || raised {
				t.Fatalf("Raise = %v, %v; want ErrInvalid and no notification", raised, err)
			}
			if n := len(c.List(t.Context()).Notifications); n != 0 {
				t.Errorf("list has %d entries, want 0", n)
			}
			if _, err := os.Stat(f.path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the file exists after a refused raise: %v", err)
			}
		})
	}
}

func TestClipMakesANameFit(t *testing.T) {
	long := Clip(strings.Repeat("é", 150))
	if len(long) > MaxParamBytes || !validUTF8(long) {
		t.Errorf("Clip of a long name has %d bytes, want at most %d and valid UTF-8", len(long), MaxParamBytes)
	}
	if got := Clip("a\nb"); got != "a b" {
		t.Errorf("Clip(a line break) = %q, want %q", got, "a b")
	}
	if got := Clip("\xffx"); got != " x" {
		t.Errorf("Clip(invalid UTF-8) = %q, want %q", got, " x")
	}
}

func validUTF8(s string) bool {
	return strings.ToValidUTF8(s, "\uFFFD") == s
}

func TestTheFileRoundTrips(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	one, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	two, _, err := c.Raise(t.Context(), failed(2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.MarkRead(t.Context(), one.ID); err != nil {
		t.Fatal(err)
	}
	three, _, err := c.Raise(t.Context(), failed(3))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dismiss(t.Context(), three.ID); err != nil {
		t.Fatal(err)
	}

	again := f.open()
	list := again.List(t.Context())
	if len(list.Notifications) != 2 || list.Unread != 1 {
		t.Fatalf("reopened list = %+v, want two entries and one unread", list)
	}
	if list.Notifications[0].ID != two.ID || list.Notifications[1].ID != one.ID || !list.Notifications[1].Read {
		t.Errorf("reopened list = %+v, want %s then the read %s", list.Notifications, two.ID, one.ID)
	}
	if _, raised, _ := again.Raise(t.Context(), failed(3)); raised {
		t.Error("the dismissed key was forgotten by the file")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(f.path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("file mode = %v, want 0600", info.Mode().Perm())
		}
	}
}

func TestADamagedFileStartsEmpty(t *testing.T) {
	cases := map[string]string{
		"not JSON":        "{",
		"another version": `{"version":2,"notifications":[]}`,
		"too large":       strings.Repeat(" ", maxFileBytes+1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if err := os.WriteFile(f.path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			c := f.open()
			if n := len(c.List(t.Context()).Notifications); n != 0 {
				t.Errorf("list has %d entries, want 0", n)
			}
			if !strings.Contains(f.logs.String(), "the notification file is damaged") {
				t.Errorf("log = %q, want the warning", f.logs.String())
			}
			if _, err := os.Stat(f.path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the damaged file is still in place: %v", err)
			}
			if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(f.path), "notifications.unreadable-*.json")); len(matches) != 1 {
				t.Errorf("the files moved aside = %v, want one", matches)
			}
			if _, _, err := c.Raise(t.Context(), failed(1)); err != nil {
				t.Fatal(err)
			}
			if n := len(f.open().List(t.Context()).Notifications); n != 1 {
				t.Errorf("after a raise, the reopened list has %d entries, want 1", n)
			}
		})
	}
}

func TestOpenDropsRecordsThatDoNotFit(t *testing.T) {
	f := newFixture(t)
	const file = `{"version":1,"notifications":[
		{"id":"n-00000001","key":"download_failed|d-1","kind":"download_failed",
		 "params":{"repo":"example/tern-9b","label":"Q4_K_M","code":"hub_failed"},"created":"2031-03-04T05:06:07Z","read":false},
		{"id":"n-00000002","key":"x|1","kind":"mystery","params":{},"created":"2031-03-04T05:06:08Z","read":false},
		{"id":"n-00000001","key":"download_failed|d-2","kind":"download_failed",
		 "params":{"repo":"example/tern-9b","label":"Q4_K_M","code":"hub_failed"},"created":"2031-03-04T05:06:09Z","read":false}
	],"dismissed":{}}`
	if err := os.WriteFile(f.path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	c := f.open()
	if n := len(c.List(t.Context()).Notifications); n != 1 {
		t.Errorf("list has %d entries, want 1", n)
	}
	if !strings.Contains(f.logs.String(), "dropped=2") {
		t.Errorf("log = %q, want dropped=2", f.logs.String())
	}
}

func TestConcurrentRaisesKeepOneNotificationPerKey(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				if _, _, err := c.Raise(t.Context(), failed(g%4)); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if n := len(c.List(t.Context()).Notifications); n != 4 {
		t.Errorf("list has %d entries, want 4", n)
	}
	raised := 0
	for _, ch := range f.events.changes() {
		if strings.HasPrefix(ch, "raised:") {
			raised++
		}
	}
	if raised != 4 {
		t.Errorf("raised events = %d, want 4", raised)
	}
}

func TestAResolvedFailureShowsAgainAfterADismissal(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	entry, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dismiss(t.Context(), entry.ID); err != nil {
		t.Fatal(err)
	}
	// Without a Resolve, the dismissed key still raises nothing.
	if _, raised, _ := c.Raise(t.Context(), failed(1)); raised {
		t.Fatal("a dismissed key raised without a Resolve")
	}
	c.Resolve(t.Context(), failed(1).Key)
	again, raised, err := c.Raise(t.Context(), failed(1))
	if err != nil || !raised {
		t.Fatalf("Raise after Resolve = %v, %v; want a new notice", raised, err)
	}
	list := c.List(t.Context())
	if len(list.Notifications) != 1 || list.Unread != 1 || list.Notifications[0].ID != again.ID {
		t.Errorf("list = %+v, want the new notice, unread", list)
	}
	if got := f.events.changes(); got[len(got)-1] != "raised:"+again.ID {
		t.Errorf("last event = %q, want raised:%s", got[len(got)-1], again.ID)
	}
}

func TestResolvePrefixForgetsDismissedKeysWithThePrefix(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	for i := 1; i <= 2; i++ {
		entry, _, err := c.Raise(t.Context(), failed(i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Dismiss(t.Context(), entry.ID); err != nil {
			t.Fatal(err)
		}
	}
	c.ResolvePrefix(t.Context(), "download_failed|")
	for i := 1; i <= 2; i++ {
		if _, raised, _ := c.Raise(t.Context(), failed(i)); !raised {
			t.Errorf("dismissed key %d did not raise after ResolvePrefix", i)
		}
	}
}

func TestAForgottenDismissalIsSavedToTheFile(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	entry, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dismiss(t.Context(), entry.ID); err != nil {
		t.Fatal(err)
	}
	// Resolve removes no notification here, but it forgets the dismissal,
	// and that must survive a restart.
	c.Resolve(t.Context(), failed(1).Key)
	if _, raised, _ := f.open().Raise(t.Context(), failed(1)); !raised {
		t.Error("the forgotten dismissal came back after a restart")
	}
}

func TestADismissalInTheFutureCountsFromNow(t *testing.T) {
	f := newFixture(t)
	// The file says the key was dismissed one year after the clock's now.
	const file = `{"version":1,"notifications":[],"dismissed":{"download_failed|d-0001":"2032-03-04T05:06:07Z"}}`
	if err := os.WriteFile(f.path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	c := f.open()
	f.clock.add(DismissedFor + time.Second)
	if _, raised, _ := c.Raise(t.Context(), failed(1)); !raised {
		t.Error("a dismissal dated in the future kept the key away for more than DismissedFor")
	}
}

func TestTheDismissedKeysKeepTheNewest(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	for i := 0; i <= maxDismissed; i++ {
		entry, _, err := c.Raise(t.Context(), failed(i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Dismiss(t.Context(), entry.ID); err != nil {
			t.Fatal(err)
		}
		f.clock.add(time.Second)
	}
	// One more than the bound: the oldest dismissal (failed(0)) left, the
	// newest (failed(maxDismissed)) stayed.
	if _, raised, _ := c.Raise(t.Context(), failed(maxDismissed)); raised {
		t.Error("the newest dismissed key was dropped by the bound")
	}
	if _, raised, _ := c.Raise(t.Context(), failed(0)); !raised {
		t.Error("the oldest dismissed key was kept beyond the bound")
	}
}

// workbenchHTTPS is the notice of the first start with HTTPS on the network.
func workbenchHTTPS(kind string) Notice {
	return Notice{
		Kind:   kind,
		Key:    "workbench_https",
		Params: map[string]string{apitypes.NotifyParamFingerprint: "AB:CD:EF"},
	}
}

// TestTheHTTPSFailedNoticeTakesNoParameter: the notice that HTTPS could not
// start has no parameter, and a parameter is refused.
func TestTheHTTPSFailedNoticeTakesNoParameter(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	entry, raised, err := c.Raise(t.Context(), Notice{Kind: apitypes.NotifyKindHTTPSFailed, Key: "https_failed"})
	if err != nil || !raised {
		t.Fatalf("Raise = %v, %v; want a new notification", raised, err)
	}
	if entry.Severity != apitypes.NotifySeverityProblem || len(entry.Params) != 0 {
		t.Errorf("entry = %+v", entry)
	}
	extra := Notice{Kind: apitypes.NotifyKindHTTPSFailed, Key: "https_failed2", Params: map[string]string{"x": "y"}}
	if _, _, err := c.Raise(t.Context(), extra); !errors.Is(err, ErrInvalid) {
		t.Errorf("a parameter: err = %v, want ErrInvalid", err)
	}
}

// TestTheWorkbenchHTTPSNoticeHasItsRule: both kinds take the fingerprint and
// nothing else, and a notice without it is refused.
func TestTheWorkbenchHTTPSNoticeHasItsRule(t *testing.T) {
	for _, kind := range []string{apitypes.NotifyKindWorkbenchHTTPS, apitypes.NotifyKindWorkbenchHTTPSReplaced} {
		f := newFixture(t)
		c := f.open()
		entry, raised, err := c.Raise(t.Context(), workbenchHTTPS(kind))
		if err != nil || !raised {
			t.Fatalf("%s: Raise = %v, %v; want a new notification", kind, raised, err)
		}
		if entry.Kind != kind || entry.Params[apitypes.NotifyParamFingerprint] != "AB:CD:EF" {
			t.Errorf("%s: entry = %+v", kind, entry)
		}
		missing := Notice{Kind: kind, Key: "workbench_https", Params: map[string]string{}}
		if _, _, err := c.Raise(t.Context(), missing); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s without a fingerprint: err = %v, want ErrInvalid", kind, err)
		}
	}
}

// heldReader returns a reader that fails while *held is true, as a file that
// another program holds fails.
func heldReader(held *bool) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if *held {
			return nil, &fs.PathError{Op: "open", Path: p, Err: errors.New("held by another program")}
		}
		return os.ReadFile(p)
	}
}

// openHeld opens the list on the fixture's file, with a read that fails while
// held is true.
func (f *fixture) openHeld(held *bool) *Center {
	file := store.NewFile(f.path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: maxFileBytes,
		Now: f.clock.Now, ReadFile: heldReader(held)})
	c := openWith(file, Options{Events: f.events, Now: f.clock.Now, Rand: &counter{n: 0x1000},
		Logger: slog.New(slog.NewTextHandler(f.logs, nil))})
	return c
}

// TestNotificationsThatCannotBeReadAreKept proves that a file which cannot be
// read is not written, that the changes stay in memory, and that they join the
// file when a read succeeds.
func TestNotificationsThatCannotBeReadAreKept(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	one, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}

	held := true
	h := f.openHeld(&held)
	if n := len(h.List(t.Context()).Notifications); n != 0 {
		t.Fatalf("the list shows %d entries of a file that was not read, want 0", n)
	}
	if _, raised, err := h.Raise(t.Context(), failed(2)); err != nil || !raised {
		t.Fatalf("raise while the file is not read = %v, %v; want a new notification", raised, err)
	}
	if got, _ := os.ReadFile(f.path); !bytes.Equal(got, before) {
		t.Error("the file changed while it could not be read")
	}
	if !strings.Contains(f.logs.String(), "the notification file cannot be read") {
		t.Errorf("log = %q, want the warning", f.logs.String())
	}

	held = false
	f.clock.add(2 * time.Second)
	list := h.List(t.Context())
	if len(list.Notifications) != 2 || !hasID(list, one.ID) {
		t.Fatalf("after the read, the list = %+v, want the file's notice and the new one", list)
	}
	if n := len(f.open().List(t.Context()).Notifications); n != 2 {
		t.Errorf("the file holds %d entries after the read, want 2", n)
	}
}

// TestOldNotificationsJoinTheNewOnes proves that a dismissed key stays
// dismissed when the file joins the list, and that no key repeats.
func TestOldNotificationsJoinTheNewOnes(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	one, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Raise(t.Context(), failed(2)); err != nil {
		t.Fatal(err)
	}

	held := true
	h := f.openHeld(&held)
	again, raised, err := h.Raise(t.Context(), failed(2))
	if err != nil || !raised {
		t.Fatalf("raise of the key of the file = %v, %v; want a new notification in memory", raised, err)
	}
	if _, err := h.Dismiss(t.Context(), again.ID); err != nil {
		t.Fatal(err)
	}

	held = false
	f.clock.add(2 * time.Second)
	list := h.List(t.Context())
	if len(list.Notifications) != 1 || !hasID(list, one.ID) {
		t.Fatalf("after the join, the list = %+v, want only the notice of key 1", list)
	}
	if _, raised, _ := h.Raise(t.Context(), failed(2)); raised {
		t.Error("the dismissed key came back when the file joined")
	}
	if n := len(f.open().List(t.Context()).Notifications); n != 1 {
		t.Errorf("the file holds %d entries, want 1", n)
	}
}

// TestTheNoticesOfTheFileJoinBeforeTheReadReturns proves the order of the join:
// when the read of the file returns, the list in memory holds the file's notices.
// It calls the read with the decode function of the list, and it checks at once.
func TestTheNoticesOfTheFileJoinBeforeTheReadReturns(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	one, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	held := true
	h := f.openHeld(&held)
	held = false
	f.clock.add(2 * time.Second)
	settled, err := h.file.Retry(h.adopt)
	if !settled || err != nil {
		t.Fatalf("Retry = %v, %v; want the file read", settled, err)
	}
	h.mu.Lock()
	list := h.listLocked()
	h.mu.Unlock()
	if !hasID(list, one.ID) {
		t.Errorf("the list when the read returns = %+v, want the notice of the file", list)
	}
}

// TestADismissalOfTheFileStopsAHeldRaise proves that a notice raised while the
// file was not read does not stay when the file dismissed its key. The dismissal
// is still remembered after the join.
func TestADismissalOfTheFileStopsAHeldRaise(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	entry, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dismiss(t.Context(), entry.ID); err != nil {
		t.Fatal(err)
	}
	held := true
	h := f.openHeld(&held)
	if _, raised, err := h.Raise(t.Context(), failed(1)); err != nil || !raised {
		t.Fatalf("raise during the hold = %v, %v; want a notice in memory", raised, err)
	}
	held = false
	f.clock.add(2 * time.Second)
	if n := len(h.List(t.Context()).Notifications); n != 0 {
		t.Errorf("after the join the list has %d notices, want 0: the file dismissed the key", n)
	}
	if _, raised, _ := h.Raise(t.Context(), failed(1)); raised {
		t.Error("the dismissal of the file was forgotten")
	}
}

// TestAResolveDuringTheHoldRemovesTheFilesNotice proves that a fact that ends
// while the file is not read leaves the file's notice when the file reads.
func TestAResolveDuringTheHoldRemovesTheFilesNotice(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	if _, _, err := c.Raise(t.Context(), failed(1)); err != nil {
		t.Fatal(err)
	}
	held := true
	h := f.openHeld(&held)
	h.Resolve(t.Context(), failed(1).Key)
	held = false
	f.clock.add(2 * time.Second)
	if n := len(h.List(t.Context()).Notifications); n != 0 {
		t.Errorf("after the read the list has %d notices, want 0: the fact ended during the hold", n)
	}
	if n := len(f.open().List(t.Context()).Notifications); n != 0 {
		t.Errorf("the file holds %d notices after the read, want 0", n)
	}
}

// TestAResolveDuringTheHoldForgetsTheFilesDismissal proves that a fact that ends
// while the file is not read forgets the file's dismissal of its key, so a later
// failure shows.
func TestAResolveDuringTheHoldForgetsTheFilesDismissal(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	entry, _, err := c.Raise(t.Context(), failed(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dismiss(t.Context(), entry.ID); err != nil {
		t.Fatal(err)
	}
	held := true
	h := f.openHeld(&held)
	h.Resolve(t.Context(), failed(1).Key)
	held = false
	f.clock.add(2 * time.Second)
	if _, raised, err := h.Raise(t.Context(), failed(1)); err != nil || !raised {
		t.Errorf("a later failure after the read = %v, %v; want a notice", raised, err)
	}
}

// TestARaiseAfterAResolveDuringTheHoldStays proves that a notice raised after the
// resolve, during the hold, is in the list after the join.
func TestARaiseAfterAResolveDuringTheHoldStays(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	if _, _, err := c.Raise(t.Context(), failed(1)); err != nil {
		t.Fatal(err)
	}
	held := true
	h := f.openHeld(&held)
	h.Resolve(t.Context(), failed(1).Key)
	again, raised, err := h.Raise(t.Context(), failed(1))
	if err != nil || !raised {
		t.Fatalf("raise after the resolve = %v, %v; want a notice", raised, err)
	}
	held = false
	f.clock.add(2 * time.Second)
	list := h.List(t.Context())
	if len(list.Notifications) != 1 || !hasID(list, again.ID) {
		t.Errorf("after the join the list = %+v, want only the notice raised after the resolve", list)
	}
}

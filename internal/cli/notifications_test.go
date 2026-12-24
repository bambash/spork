package cli

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// The notifications of the fixtures. The IDs and the names are invented.
const (
	nLoad     = "n-1a2b3c4d"
	nFinished = "n-2b3c4d5e"
	nFailed   = "n-5e6f7a8b"
)

// fixtureTime is the time of the first fixture notification.
var fixtureTime = time.Date(2026, 12, 24, 11, 42, 10, 0, time.UTC)

// fixtureNotifications returns three notifications, the newest first. Two are
// unread, and one of them is a download that failed.
func fixtureNotifications() apitypes.NotificationList {
	return apitypes.NotificationList{Unread: 2, Notifications: []apitypes.NotificationEntry{
		{ID: nLoad, Kind: apitypes.NotifyKindLoadFailed, Severity: apitypes.NotifySeverityProblem,
			Params:    map[string]string{apitypes.NotifyParamModelName: "Sourdough 7B", apitypes.NotifyParamClass: "exited"},
			CreatedAt: fixtureTime, Target: apitypes.NotifyTargetServe},
		{ID: nFinished, Kind: apitypes.NotifyKindDownloadFinished, Severity: apitypes.NotifySeverityInfo,
			Params:    map[string]string{apitypes.NotifyParamRepo: "example/Plover-3B", apitypes.NotifyParamLabel: "Basalt"},
			CreatedAt: fixtureTime.Add(-time.Hour), Read: true, Target: apitypes.NotifyTargetModels},
		{ID: nFailed, Kind: apitypes.NotifyKindDownloadFailed, Severity: apitypes.NotifySeverityProblem,
			Params:    map[string]string{apitypes.NotifyParamRepo: "example/Plover-3B", apitypes.NotifyParamCode: "network"},
			CreatedAt: fixtureTime.Add(-2 * time.Hour), Target: apitypes.NotifyTargetDiscover},
	}}
}

// fakeNotifications is the daemon of the notifications commands. It answers
// the list that the test sets, and keeps each change in sent.
type fakeNotifications struct {
	mu        sync.Mutex
	list      apitypes.NotificationList
	listErr   error
	changeErr error
	sent      []string
}

func (f *fakeNotifications) Notifications(context.Context) (apitypes.NotificationList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.list, f.listErr
}

// change keeps one change and returns the list, or the error that the test set.
func (f *fakeNotifications) change(what string) (apitypes.NotificationList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, what)
	if f.changeErr != nil {
		return apitypes.NotificationList{}, f.changeErr
	}
	return f.list, nil
}

func (f *fakeNotifications) ReadNotification(_ context.Context, id string) (apitypes.NotificationList, error) {
	return f.change("read " + id)
}

func (f *fakeNotifications) ReadAllNotifications(context.Context) (apitypes.NotificationList, error) {
	return f.change("read all")
}

func (f *fakeNotifications) DismissNotification(_ context.Context, id string) (apitypes.NotificationList, error) {
	return f.change("dismiss " + id)
}

func (f *fakeNotifications) Close() {}

// sentChanges returns the changes that the fake got, in order.
func (f *fakeNotifications) sentChanges() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent)
}

// fakeNotificationsDeps returns the dependencies of a notifications command
// with the fake. Nothing waits on a real clock, and no daemon starts.
func fakeNotificationsDeps(f *fakeNotifications) *notificationsDeps {
	return &notificationsDeps{
		serveDeps: &serveDeps{
			layout:       func() (config.Layout, error) { return config.Layout{Home: "fake-home"}, nil },
			api:          func(config.Layout) (fleetAPI, error) { return nil, errors.New("the fleet is not used here") },
			now:          func() time.Time { return testNow },
			poll:         time.Millisecond,
			interrupts:   func() (<-chan struct{}, func()) { return make(chan struct{}), func() {} },
			isTerminal:   func(any) bool { return false },
			completeWait: time.Second,
		},
		notifications: func(config.Layout) (notificationsAPI, error) { return f, nil },
	}
}

// camelKind is the name of a kind in the keys of the string table: load_failed
// becomes loadFailed.
func camelKind(kind string) string {
	parts := strings.Split(kind, "_")
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return strings.Join(parts, "")
}

// notifyPlaceholder matches one mark of a title, such as {model_name}.
var notifyPlaceholder = regexp.MustCompile(`\{(\w+)\}`)

// TestNotificationTitlesMatchTheWorkbench checks that each title is the text of
// the string table of the workbench, word for word, and that the title of an
// unknown kind is the general one.
func TestNotificationTitlesMatchTheWorkbench(t *testing.T) {
	main, _ := readFitTable(t)
	for kind, title := range notifyTitles {
		key := "notify." + camelKind(kind) + ".title"
		want, ok := main[key]
		if !ok {
			t.Errorf("kind %s: the string table has no %s", kind, key)
			continue
		}
		if title != want {
			t.Errorf("kind %s: title = %q, want the table's %q", kind, title, want)
		}
	}
	if want := main["notify.unknown.title"]; notifyUnknownTitle != want {
		t.Errorf("unknown title = %q, want the table's %q", notifyUnknownTitle, want)
	}
}

// TestNotificationTitlesCoverTheWorkbench checks that each kind title of the
// workbench has a kind here, so that a new kind cannot show the general title
// without a test that fails.
func TestNotificationTitlesCoverTheWorkbench(t *testing.T) {
	main, linux := readFitTable(t)
	keyOf := regexp.MustCompile(`^notify\.(\w+)\.title$`)
	known := map[string]bool{}
	for kind := range notifyTitles {
		known[camelKind(kind)] = true
	}
	notKinds := map[string]bool{"panel": true, "empty": true, "unknown": true}
	for key := range main {
		m := keyOf.FindStringSubmatch(key)
		if m == nil || notKinds[m[1]] {
			continue
		}
		if !known[m[1]] {
			t.Errorf("the string table has %s, and the command has no title for its kind", key)
		}
	}
	for key := range linux {
		if keyOf.MatchString(key) {
			t.Errorf("the Linux table has %s, which the title tests do not read", key)
		}
	}
}

// TestNotifyTitle checks the marks of the titles: each one is filled in once,
// a value that holds a mark is not filled in again, and an unknown kind shows
// no parameter.
func TestNotifyTitle(t *testing.T) {
	tests := []struct {
		name string
		n    apitypes.NotificationEntry
		want string
	}{
		{"load failed", apitypes.NotificationEntry{Kind: apitypes.NotifyKindLoadFailed,
			Params: map[string]string{apitypes.NotifyParamModelName: "Brioche 27B"}}, "Brioche 27B did not load"},
		{"update of an engine", apitypes.NotificationEntry{Kind: apitypes.NotifyKindEngineUpdate,
			Params: map[string]string{apitypes.NotifyParamEngineName: "Fake engine", apitypes.NotifyParamVersion: "1.2.3"}},
			"Update Fake engine to 1.2.3"},
		{"a value with a mark is not filled in again", apitypes.NotificationEntry{Kind: apitypes.NotifyKindEngineUpdate,
			Params: map[string]string{apitypes.NotifyParamEngineName: "{version}", apitypes.NotifyParamVersion: "9.9"}},
			"Update {version} to 9.9"},
		{"an unknown kind shows no parameter", apitypes.NotificationEntry{Kind: "from_a_newer_daemon",
			Params: map[string]string{apitypes.NotifyParamModelName: "Brioche 27B"}}, notifyUnknownTitle},
		{"a missing parameter gives the general title", apitypes.NotificationEntry{Kind: apitypes.NotifyKindLoadFailed,
			Params: map[string]string{apitypes.NotifyParamClass: "exited"}}, notifyUnknownTitle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := notifyTitle(tt.n); got != tt.want {
				t.Errorf("notifyTitle = %q, want %q", got, tt.want)
			}
		})
	}

	// Each known kind, with every mark of its title filled in, shows no mark.
	for kind, text := range notifyTitles {
		params := map[string]string{}
		for _, m := range notifyPlaceholder.FindAllStringSubmatch(text, -1) {
			params[m[1]] = "x"
		}
		got := notifyTitle(apitypes.NotificationEntry{Kind: kind, Params: params})
		if strings.Contains(got, "{") {
			t.Errorf("kind %s: title %q still holds a mark", kind, got)
		}
	}
}

// TestNotificationsList checks the table of the unread notifications in the
// order of the daemon, and the table with --all, which adds the read one and
// the READ column.
func TestNotificationsList(t *testing.T) {
	f := &fakeNotifications{list: fixtureNotifications()}
	got := runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)))
	got.wantCode(t, ExitOK)
	lines := strings.Split(strings.TrimSpace(got.stdout), "\n")
	if len(lines) != 3 {
		t.Fatalf("unread list has %d lines, want a header and two rows:\n%s", len(lines), got.stdout)
	}
	if want := []string{"ID", "TIME", "KIND", "TITLE"}; !slices.Equal(strings.Fields(lines[0]), want) {
		t.Errorf("header = %q, want %q", strings.Fields(lines[0]), want)
	}
	wantRows := []struct {
		id, kind, title string
		at              time.Time
	}{
		{nLoad, "load_failed", "Sourdough 7B did not load", fixtureTime},
		{nFailed, "download_failed", "Download failed: example/Plover-3B", fixtureTime.Add(-2 * time.Hour)},
	}
	for i, want := range wantRows {
		fields := strings.Fields(lines[i+1])
		when := want.at.Local().Format(time.DateTime)
		if len(fields) < 5 || fields[0] != want.id || fields[1]+" "+fields[2] != when || fields[3] != want.kind ||
			strings.Join(fields[4:], " ") != want.title {
			t.Errorf("row %d = %q, want %s %s %s %s", i, lines[i+1], want.id, when, want.kind, want.title)
		}
	}

	got = runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), "--all")
	got.wantCode(t, ExitOK)
	if sent := f.sentChanges(); len(sent) != 0 {
		t.Errorf("the list sent changes %q, want none: it marks nothing as read", sent)
	}
	lines = strings.Split(strings.TrimSpace(got.stdout), "\n")
	if len(lines) != 4 {
		t.Fatalf("--all list has %d lines, want a header and three rows:\n%s", len(lines), got.stdout)
	}
	if want := []string{"ID", "TIME", "KIND", "READ", "TITLE"}; !slices.Equal(strings.Fields(lines[0]), want) {
		t.Errorf("--all header = %q, want %q", strings.Fields(lines[0]), want)
	}
	if fields := strings.Fields(lines[2]); len(fields) < 5 || fields[0] != nFinished || fields[4] != "yes" {
		t.Errorf("the read row = %q, want %s with yes", lines[2], nFinished)
	}
	if fields := strings.Fields(lines[1]); len(fields) < 5 || fields[4] != "no" {
		t.Errorf("the unread row = %q, want no", lines[1])
	}
}

// TestNotificationsEmpty checks the two sentences of an empty list, and the
// empty array of the JSON.
func TestNotificationsEmpty(t *testing.T) {
	f := &fakeNotifications{list: apitypes.NotificationList{Notifications: []apitypes.NotificationEntry{}}}
	got := runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)))
	got.wantCode(t, ExitOK)
	if got.stdout != "No unread notifications.\n" {
		t.Errorf("stdout = %q, want the sentence of no unread notifications", got.stdout)
	}
	got = runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), "--all")
	if got.stdout != "No notifications.\n" {
		t.Errorf("--all stdout = %q, want the sentence of no notifications", got.stdout)
	}
	got = runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), "--json")
	if !regexp.MustCompile(`"notifications":\s*\[\]`).MatchString(got.stdout) {
		t.Errorf("--json = %q, want an empty array", got.stdout)
	}
}

// TestNotificationsJSON checks the exact keys of the document and of an entry,
// and that the entry leaves out the parameters.
func TestNotificationsJSON(t *testing.T) {
	f := &fakeNotifications{list: fixtureNotifications()}
	got := runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), "--json")
	got.wantCode(t, ExitOK)
	var doc map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("--json: %v\n%s", err, got.stdout)
	}
	if !slices.Equal(notifKeys(doc), []string{"notifications", "unread"}) {
		t.Errorf("document keys = %v, want notifications and unread", notifKeys(doc))
	}
	if doc["unread"] != float64(2) {
		t.Errorf("unread = %v, want 2", doc["unread"])
	}
	entries, _ := doc["notifications"].([]any)
	if len(entries) != 2 {
		t.Fatalf("unread entries = %d, want 2", len(entries))
	}
	entry, _ := entries[0].(map[string]any)
	if !slices.Equal(notifKeys(entry), []string{"created_at", "id", "kind", "read", "severity", "title"}) {
		t.Errorf("entry keys = %v", notifKeys(entry))
	}
	if entry["id"] != nLoad || entry["title"] != "Sourdough 7B did not load" || entry["read"] != false {
		t.Errorf("entry = %v", entry)
	}
	if entry["created_at"] != fixtureTime.Format(time.RFC3339) {
		t.Errorf("created_at = %v, want %s", entry["created_at"], fixtureTime.Format(time.RFC3339))
	}
	all := runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), "--all", "--json")
	if !strings.Contains(all.stdout, nFinished) {
		t.Errorf("--all --json lacks the read notification:\n%s", all.stdout)
	}
}

// notifKeys returns the keys of a JSON object, sorted. Its name says that it is
// for the notification tests.
func notifKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// TestNotificationsPrintNoPrivateValue checks that no parameter with a private
// value reaches an output: the message of a failed install or conversion, the
// fingerprint, the code, the class, the step, and the URL. Each sentinel is in
// one of them. The values are letters and spaces only, so that a completion
// description keeps them, and one value holds a folder for the table and the
// JSON. The sentinels must not reach any output.
func TestNotificationsPrintNoPrivateValue(t *testing.T) {
	const folder = "SENTINEL-/invented/folder"
	list := apitypes.NotificationList{Unread: 5, Notifications: []apitypes.NotificationEntry{
		{ID: "n-1a2b3c4d", Kind: apitypes.NotifyKindEngineUpdateFailed, Severity: apitypes.NotifySeverityProblem,
			Params: map[string]string{apitypes.NotifyParamEngineName: "Fake engine", apitypes.NotifyParamVersion: "1.2.3",
				apitypes.NotifyParamMessage: folder, apitypes.NotifyParamStep: "SENTINEL step",
				apitypes.NotifyParamCode: "SENTINEL code", apitypes.NotifyParamURL: "SENTINEL url"},
			CreatedAt: fixtureTime},
		{ID: "n-2b3c4d5e", Kind: apitypes.NotifyKindPrepFailed, Severity: apitypes.NotifySeverityProblem,
			Params: map[string]string{apitypes.NotifyParamSource: "example Plover", apitypes.NotifyParamMessage: "SENTINEL message",
				apitypes.NotifyParamCode: "SENTINEL code"}, CreatedAt: fixtureTime.Add(-time.Minute)},
		{ID: "n-3c4d5e6f", Kind: apitypes.NotifyKindWorkbenchHTTPS, Severity: apitypes.NotifySeverityWarning,
			Params: map[string]string{apitypes.NotifyParamFingerprint: "SENTINEL fingerprint"}, CreatedAt: fixtureTime.Add(-2 * time.Minute)},
		{ID: "n-4d5e6f7a", Kind: apitypes.NotifyKindLoadFailed, Severity: apitypes.NotifySeverityProblem,
			Params:    map[string]string{apitypes.NotifyParamModelName: "Sourdough 7B", apitypes.NotifyParamClass: "SENTINEL class"},
			CreatedAt: fixtureTime.Add(-3 * time.Minute)},
		{ID: "n-5e6f7a8b", Kind: apitypes.NotifyKindEngineUpdate, Severity: apitypes.NotifySeverityInfo,
			Params: map[string]string{apitypes.NotifyParamEngineName: "Fake engine", apitypes.NotifyParamVersion: "1.2.4",
				apitypes.NotifyParamURL: "SENTINEL url"}, CreatedAt: fixtureTime.Add(-4 * time.Minute)},
	}}
	f := &fakeNotifications{list: list}
	deps := fakeNotificationsDeps(f)
	for _, args := range [][]string{nil, {"--all"}, {"--json"}, {"--all", "--json"}} {
		got := runCmd(t, newNotificationsCmd(deps), args...)
		got.wantCode(t, ExitOK)
		if strings.Contains(got.stdout+got.stderr, "SENTINEL") {
			t.Errorf("notifications %v print a private value:\n%s", args, got.stdout)
		}
	}
	entries := notificationEntries(context.Background(), deps, false)
	if len(entries) != len(list.Notifications) {
		t.Fatalf("completion entries = %q, want one for each notification", entries)
	}
	if strings.Contains(strings.Join(entries, "\n"), "SENTINEL") {
		t.Errorf("completion prints a private value: %q", entries)
	}
}

// TestNotificationsPrintEscapesAsPlainText checks that a name with a control
// character or a bidirectional mark is written as a plain escape in the table,
// and that the JSON holds the value itself, with the mark escaped by the JSON
// encoder once.
func TestNotificationsPrintEscapesAsPlainText(t *testing.T) {
	const mark = '\u202e'
	f := &fakeNotifications{list: apitypes.NotificationList{Unread: 1, Notifications: []apitypes.NotificationEntry{
		{ID: nLoad, Kind: apitypes.NotifyKindLoadFailed, Severity: apitypes.NotifySeverityProblem,
			Params: map[string]string{apitypes.NotifyParamModelName: "Bad\x1b[31mName" + string(mark) + "Model"}, CreatedAt: fixtureTime},
	}}}
	got := runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)))
	got.wantCode(t, ExitOK)
	assertNoEscape(t, got.stdout)
	if !strings.Contains(got.stdout, `Bad\u001b[31mName\u202eModel did not load`) {
		t.Errorf("stdout = %q, want the plain escapes of the control character and the mark", got.stdout)
	}

	got = runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), "--json")
	got.wantCode(t, ExitOK)
	if strings.ContainsRune(got.stdout, mark) {
		t.Errorf("--json holds the raw mark:\n%q", got.stdout)
	}
	var doc notificationsDoc
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil || len(doc.Notifications) != 1 {
		t.Fatalf("--json = %q: %v", got.stdout, err)
	}
	if want := "Bad\x1b[31mName" + string(mark) + "Model did not load"; doc.Notifications[0].Title != want {
		t.Errorf("--json title = %q, want %q", doc.Notifications[0].Title, want)
	}
}

// TestNotificationsChanges checks that each change sends one request, and
// prints its sentence.
func TestNotificationsChanges(t *testing.T) {
	tests := []struct {
		args []string
		sent string
		want string
	}{
		{[]string{"read", nLoad}, "read " + nLoad, "Marked " + nLoad + " as read.\n"},
		{[]string{"read", "--all"}, "read all", "Marked every notification as read.\n"},
		{[]string{"dismiss", nLoad}, "dismiss " + nLoad, "Dismissed " + nLoad + ".\n"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			f := &fakeNotifications{list: fixtureNotifications()}
			got := runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), tt.args...)
			got.wantCode(t, ExitOK)
			if got.stdout != tt.want {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.want)
			}
			if sent := f.sentChanges(); !slices.Equal(sent, []string{tt.sent}) {
				t.Errorf("changes = %q, want %q", sent, tt.sent)
			}
		})
	}
}

// TestNotificationsChangeErrors checks the exit codes of a change: an ID that
// names no notification exits with 5, and a late change with 4 and the next
// step.
func TestNotificationsChangeErrors(t *testing.T) {
	f := &fakeNotifications{list: fixtureNotifications(), changeErr: &client.Error{
		Status: 404, Code: apitypes.CodeNotificationNotFound,
		Message: "Spork has no notification with this ID. It may have been dismissed.",
	}}
	got := runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), "dismiss", "n-missing")
	got.wantCode(t, exitNotFound)
	if !strings.Contains(got.stderr, "["+apitypes.CodeNotificationNotFound+"]") {
		t.Errorf("stderr lacks the code: %q", got.stderr)
	}

	f.changeErr = context.DeadlineExceeded
	got = runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), "read", nLoad)
	got.wantCode(t, exitNoAnswer)
	if !strings.Contains(got.stderr, "spork notifications --all") {
		t.Errorf("stderr = %q, want the next step", got.stderr)
	}
}

// TestNotificationsUsage checks the wrong uses: they exit with 2 and send no
// request.
func TestNotificationsUsage(t *testing.T) {
	cases := [][]string{
		{"read"},
		{"read", nLoad, "--all"},
		{"read", nLoad, nFailed},
		{"read", " "},
		{"dismiss"},
		{"dismiss", nLoad, nFailed},
		{"dismiss", " "},
		{"extra"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := &fakeNotifications{list: fixtureNotifications()}
			got := runCmd(t, newNotificationsCmd(fakeNotificationsDeps(f)), args...)
			got.wantCode(t, ExitUsage)
			if sent := f.sentChanges(); len(sent) != 0 {
				t.Errorf("changes = %q, want none", sent)
			}
		})
	}
}

// TestNotificationsNotRunning checks that the commands exit with 3 and the code
// not_running when Spork does not run, with the real dependencies.
func TestNotificationsNotRunning(t *testing.T) {
	configHome(t)
	for _, args := range [][]string{nil, {"read", nLoad}, {"read", "--all"}, {"dismiss", nLoad}} {
		got := runCmd(t, newNotificationsCmd(nil), args...)
		got.wantCode(t, exitNotRunning)
		if !strings.Contains(got.stderr, "["+codeNotRunning+"]") {
			t.Errorf("notifications %v: stderr = %q, want the code %s", args, got.stderr, codeNotRunning)
		}
	}
}

// TestNotificationsCompletion checks the IDs that the shell offers: the unread
// ones for read, all of them for dismiss, nothing after the first ID, and
// nothing when Spork does not answer.
func TestNotificationsCompletion(t *testing.T) {
	f := &fakeNotifications{list: fixtureNotifications()}
	cmd := newNotificationsCmd(fakeNotificationsDeps(f))
	tests := []struct {
		verb string
		want []string
	}{
		{"read", []string{nLoad, nFailed}},
		{"dismiss", []string{nLoad, nFinished, nFailed}},
	}
	for _, tt := range tests {
		t.Run(tt.verb, func(t *testing.T) {
			sub := subcommand(t, cmd, tt.verb)
			got, directive := sub.ValidArgsFunction(sub, nil, "")
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("directive = %v, want no file completion", directive)
			}
			var ids []string
			for _, e := range got {
				ids = append(ids, strings.SplitN(e, "\t", 2)[0])
			}
			if !slices.Equal(ids, tt.want) {
				t.Errorf("IDs = %v, want %v", ids, tt.want)
			}
			if rest, directive := sub.ValidArgsFunction(sub, []string{nLoad}, ""); len(rest) != 0 || directive != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("second argument offers %q, want nothing", rest)
			}
		})
	}

	down := newNotificationsCmd(fakeNotificationsDeps(&fakeNotifications{listErr: client.ErrNotRunning}))
	read := subcommand(t, down, "read")
	if none, _ := read.ValidArgsFunction(read, nil, ""); len(none) != 0 {
		t.Errorf("completion without Spork = %q, want nothing", none)
	}
}

// TestNotificationsAgainstDemoDaemon raises a notification with a load that
// fails in the demo daemon, then reads it, marks it as read, and dismisses it
// with the command.
func TestNotificationsAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-brioche-27b", map[string]any{"load-time": 0.2, "fail": "load"})
	failed := runCmd(t, newLoadCmd(fastDeps()), "demo-brioche-27b")
	failed.wantCode(t, exitFailed)

	id := waitForNotification(t, "Brioche 27B did not load")
	marked := runCmd(t, newNotificationsCmd(defaultNotificationsDeps()), "read", id)
	marked.wantCode(t, ExitOK)

	c, err := client.New(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), processWait)
	defer cancel()
	list, err := c.Notifications(ctx)
	if err != nil {
		t.Fatalf("notifications: %v", err)
	}
	if list.Unread != 0 {
		t.Errorf("unread = %d after the read, want 0", list.Unread)
	}
	for _, n := range list.Notifications {
		if n.ID == id && !n.Read {
			t.Errorf("notification %s is not read in the daemon", id)
		}
	}

	dismissed := runCmd(t, newNotificationsCmd(defaultNotificationsDeps()), "dismiss", id)
	dismissed.wantCode(t, ExitOK)
	empty := runCmd(t, newNotificationsCmd(defaultNotificationsDeps()), "--all")
	empty.wantCode(t, ExitOK)
	if empty.stdout != "No notifications.\n" {
		t.Errorf("--all after the dismiss = %q, want no notifications", empty.stdout)
	}
}

// waitForNotification returns the ID of the first unread notification with the
// title, as the command lists it. The daemon raises a notification a moment
// after the event, so the test looks again until the limit.
func waitForNotification(t *testing.T, title string) string {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(processWait)
	for {
		got := runCmd(t, newNotificationsCmd(defaultNotificationsDeps()), "--json")
		var doc notificationsDoc
		if got.code == ExitOK && json.Unmarshal([]byte(got.stdout), &doc) == nil {
			for _, n := range doc.Notifications {
				if n.Title == title {
					return n.ID
				}
			}
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("no notification %q after the limit. The last list:\n%s", title, got.stdout)
		}
	}
}

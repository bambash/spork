package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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

// gib is one gibibyte, for the fixtures of the downloads.
const gib = int64(1) << 30

// The downloads of the fixtures. Each has an invented repo and an invented
// folder. The folders are the ones that must never reach an output.
const (
	dRunning    = "d-1a2b3c4d"
	dPaused     = "d-2b3c4d5e"
	dFailed     = "d-5e6f7a8b"
	dCancelled  = "d-0a1b2c3d"
	dDone       = "d-9c8b7a6f"
	dQueued     = "d-7d6c5b4a"
	dCheckpoint = "d-4d5e6f7a"
)

// fixtureDownloads are the downloads that the fake daemon holds, one of each
// state, and one checkpoint without a label.
func fixtureDownloads() []apitypes.HubDownload {
	return []apitypes.HubDownload{
		{ID: dRunning, Repo: "example/Tern-9B-Basalt", Revision: "main", Commit: "0123456789abcdef0123456789abcdef01234567",
			Choice: "pack:tern-9b.basalt", Kind: apitypes.HubChoicePack, Label: "Tern.basalt",
			Folder: "/models/main/tern-9b-d1a2b3c4d", State: apitypes.HubDownloadRunning,
			TotalBytes: 100 * gib, DoneBytes: 42 * gib, BytesPerSecond: 93000000, CreatedAt: testNow},
		{ID: dPaused, Repo: "example/Heron-7B", Choice: "gguf:heron-7b.Q4.gguf", Kind: apitypes.HubChoiceGGUF, Label: "Heron.basalt",
			Folder: "/models/main/heron-7b-d2b3c4d5e", State: apitypes.HubDownloadPaused,
			TotalBytes: 8 * gib, DoneBytes: 2 * gib, CreatedAt: testNow},
		{ID: dFailed, Repo: "example/Plover-3B", Choice: "gguf:plover-3b.Q8.gguf", Kind: apitypes.HubChoiceGGUF, Label: "Plover.basalt",
			Folder: "/models/main/plover-3b-d5e6f7a8b", State: apitypes.HubDownloadFailed,
			Failure:    &apitypes.HubDownloadFailure{Code: apitypes.HubFailureNoSpace, Message: "The disk ran out of space in /models/main/plover-3b-d5e6f7a8b."},
			TotalBytes: 2 * gib, DoneBytes: gib, CreatedAt: testNow},
		{ID: dCancelled, Repo: "example/Plover-3B", Choice: "gguf:plover-3b.Q4.gguf", Kind: apitypes.HubChoiceGGUF, Label: "Plover.basalt",
			Folder: "/models/main/plover-3b-d0a1b2c3d", State: apitypes.HubDownloadCancelled,
			TotalBytes: 2 * gib, CreatedAt: testNow},
		{ID: dDone, Repo: "example/Tern-9B-Basalt", Choice: "pack:tern-9b.small", Kind: apitypes.HubChoicePack, Label: "Tern.small",
			Folder: "/models/main/tern-9b-d9c8b7a6f", State: apitypes.HubDownloadDone,
			TotalBytes: gib, DoneBytes: gib, CreatedAt: testNow},
		{ID: dQueued, Repo: "example/Finch-2B", Choice: "gguf:finch-2b.Q4.gguf", Kind: apitypes.HubChoiceGGUF, Label: "Finch.basalt",
			Folder: "/models/main/finch-2b-d7d6c5b4a", State: apitypes.HubDownloadQueued,
			TotalBytes: gib, CreatedAt: testNow},
		{ID: dCheckpoint, Repo: "example/Kestrel-1B", Choice: "checkpoint", Kind: apitypes.HubChoiceCheckpoint,
			Folder: "/models/main/kestrel-1b-d4d5e6f7a", State: apitypes.HubDownloadQueued,
			TotalBytes: gib, CreatedAt: testNow},
	}
}

// fakeHub answers the download calls from fixed values, and keeps what the
// command sent. The lists answer in turn, and the last one repeats.
type fakeHub struct {
	mu sync.Mutex

	lists     [][]apitypes.HubDownload
	listCalls int
	listErr   error

	adds      []apitypes.HubDownloadRequest
	addAnswer apitypes.HubDownload
	addErr    error

	// actions records each action in the form of "pause d-1a2b3c4d", and a
	// cancel as "cancel d-1a2b3c4d true" or "cancel d-1a2b3c4d false".
	actions   []string
	actionErr error

	catalog     apitypes.Catalog
	repo        apitypes.HubRepo
	repoErr     error
	storage     apitypes.LibraryStorage
	models      [][]apitypes.Model
	modelsCalls int
	modelsErr   error
}

// current returns the list that a call reads now. The caller holds the lock.
func (f *fakeHub) current() []apitypes.HubDownload {
	if len(f.lists) == 0 {
		return []apitypes.HubDownload{}
	}
	return f.lists[min(f.listCalls, len(f.lists)-1)]
}

func (f *fakeHub) HubDownloads(context.Context) ([]apitypes.HubDownload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	list := f.current()
	f.listCalls++
	return list, nil
}

func (f *fakeHub) Models(context.Context) ([]apitypes.Model, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.modelsErr != nil {
		return nil, f.modelsErr
	}
	if len(f.models) == 0 {
		return []apitypes.Model{}, nil
	}
	list := f.models[min(f.modelsCalls, len(f.models)-1)]
	f.modelsCalls++
	return list, nil
}

func (f *fakeHub) Catalog(context.Context) (apitypes.Catalog, error) {
	return f.catalog, nil
}

func (f *fakeHub) CatalogFit(context.Context) (apitypes.FitListResponse, error) {
	return apitypes.FitListResponse{Models: []apitypes.FitListEntry{}}, nil
}

func (f *fakeHub) LibraryStorage(context.Context) (apitypes.LibraryStorage, error) {
	return f.storage, nil
}

func (f *fakeHub) HubRepo(_ context.Context, _, _ string) (apitypes.HubRepo, error) {
	if f.repoErr != nil {
		return apitypes.HubRepo{}, f.repoErr
	}
	return f.repo, nil
}

func (f *fakeHub) AddHubDownload(_ context.Context, req apitypes.HubDownloadRequest) (apitypes.HubDownload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adds = append(f.adds, req)
	if f.addErr != nil {
		return apitypes.HubDownload{}, f.addErr
	}
	return f.addAnswer, nil
}

// act records one action and answers with the download of the ID as the
// current list has it.
func (f *fakeHub) act(action, id string, removeFiles bool) (apitypes.HubDownload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if action == "cancel" {
		f.actions = append(f.actions, "cancel "+id+" "+map[bool]string{true: "true", false: "false"}[removeFiles])
	} else {
		f.actions = append(f.actions, action+" "+id)
	}
	if f.actionErr != nil {
		return apitypes.HubDownload{}, f.actionErr
	}
	for _, job := range f.current() {
		if job.ID == id {
			return job, nil
		}
	}
	return apitypes.HubDownload{}, &client.Error{Status: http.StatusNotFound,
		Code: apitypes.CodeHubDownloadNotFound, Message: "Spork has no such download."}
}

func (f *fakeHub) PauseHubDownload(_ context.Context, id string) (apitypes.HubDownload, error) {
	return f.act("pause", id, false)
}

func (f *fakeHub) ResumeHubDownload(_ context.Context, id string) (apitypes.HubDownload, error) {
	return f.act("resume", id, false)
}

func (f *fakeHub) RetryHubDownload(_ context.Context, id string) (apitypes.HubDownload, error) {
	return f.act("retry", id, false)
}

func (f *fakeHub) CancelHubDownload(_ context.Context, id string, removeFiles bool) (apitypes.HubDownload, error) {
	return f.act("cancel", id, removeFiles)
}

// sentActions returns the actions that the fake got, in order.
func (f *fakeHub) sentActions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.actions...)
}

func (f *fakeHub) Close() {}

// fakeHubDeps returns the dependencies of a download command with the fake.
// Nothing waits on a real clock, and the command never starts a daemon.
func fakeHubDeps(h *fakeHub) *hubDeps {
	return hubDepsWith(func(config.Layout) (hubAPI, error) { return h, nil })
}

// hubDepsWith returns the dependencies of a download command with a function
// for the client.
func hubDepsWith(hub func(config.Layout) (hubAPI, error)) *hubDeps {
	return &hubDeps{
		serveDeps: &serveDeps{
			layout:       func() (config.Layout, error) { return config.Layout{Home: "fake-home"}, nil },
			api:          func(config.Layout) (fleetAPI, error) { return nil, errors.New("the fleet is not used here") },
			now:          func() time.Time { return testNow },
			poll:         time.Millisecond,
			interrupts:   func() (<-chan struct{}, func()) { return make(chan struct{}), func() {} },
			isTerminal:   func(any) bool { return false },
			completeWait: time.Second,
		},
		hub: hub,
	}
}

// runDownloads runs spork downloads with the arguments on the fake.
func runDownloadsCmd(t *testing.T, deps *hubDeps, args ...string) result {
	t.Helper()
	return runCmd(t, newDownloadsCmd(deps), args...)
}

// subcommand returns the subcommand of cmd with the name.
func subcommand(t *testing.T, cmd *cobra.Command, name string) *cobra.Command {
	t.Helper()
	for _, sub := range cmd.Commands() {
		if sub.Name() == name {
			return sub
		}
	}
	t.Fatalf("no subcommand %q", name)
	return nil
}

// TestDownloadsList checks that the list hides the finished and the cancelled
// downloads, that --all shows them, and that a row shows the percent, the
// speed, and the code of a failure, with one line under the table for it.
func TestDownloadsList(t *testing.T) {
	h := &fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}}
	got := runDownloadsCmd(t, fakeHubDeps(h))
	got.wantCode(t, ExitOK)

	for _, id := range []string{dRunning, dPaused, dFailed, dQueued, dCheckpoint} {
		if !strings.Contains(got.stdout, id) {
			t.Errorf("list lacks %s:\n%s", id, got.stdout)
		}
	}
	for _, id := range []string{dDone, dCancelled} {
		if strings.Contains(got.stdout, id) {
			t.Errorf("list without --all shows %s:\n%s", id, got.stdout)
		}
	}
	if !strings.Contains(got.stdout, "42%") {
		t.Errorf("list lacks the percent of the running download:\n%s", got.stdout)
	}
	if want := bytesText(93000000) + "/s"; !strings.Contains(got.stdout, want) {
		t.Errorf("list lacks the speed %q:\n%s", want, got.stdout)
	}
	if !strings.Contains(got.stdout, "failed (no_space)") {
		t.Errorf("list lacks the code of the failure:\n%s", got.stdout)
	}
	wantLine := dFailed + ": The disk ran out of space in the download folder. Go on with spork downloads retry " + dFailed + "."
	if !strings.Contains(got.stdout, wantLine+"\n") {
		t.Errorf("list lacks the failure line %q:\n%s", wantLine, got.stdout)
	}
	assertNoEscape(t, got.stdout)

	all := runDownloadsCmd(t, fakeHubDeps(h), "--all")
	all.wantCode(t, ExitOK)
	for _, id := range []string{dDone, dCancelled} {
		if !strings.Contains(all.stdout, id) {
			t.Errorf("list --all lacks %s:\n%s", id, all.stdout)
		}
	}
}

// TestDownloadsEmpty checks the sentence of an empty list, with and without
// --all, and the JSON of an empty list.
func TestDownloadsEmpty(t *testing.T) {
	h := &fakeHub{lists: [][]apitypes.HubDownload{{}}}
	runDownloadsCmd(t, fakeHubDeps(h)).wantCode(t, ExitOK)

	text := runDownloadsCmd(t, fakeHubDeps(h))
	if text.stdout != "No download runs or waits.\n" {
		t.Errorf("stdout = %q", text.stdout)
	}
	all := runDownloadsCmd(t, fakeHubDeps(h), "--all")
	if all.stdout != "Spork has no downloads.\n" {
		t.Errorf("--all stdout = %q", all.stdout)
	}
	js := runDownloadsCmd(t, fakeHubDeps(h), "--json")
	js.wantCode(t, ExitOK)
	var obj struct {
		Downloads []any `json:"downloads"`
	}
	if err := json.Unmarshal([]byte(js.stdout), &obj); err != nil {
		t.Fatalf("--json: %v\n%s", err, js.stdout)
	}
	if obj.Downloads == nil || len(obj.Downloads) != 0 {
		t.Errorf("--json downloads = %v, want an empty list", obj.Downloads)
	}
}

// TestDownloadsJSON checks the exact keys of an entry, and that no output
// holds the folder of a download, also in the text of a failure.
func TestDownloadsJSON(t *testing.T) {
	h := &fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}}
	got := runDownloadsCmd(t, fakeHubDeps(h), "--json")
	got.wantCode(t, ExitOK)

	var obj struct {
		Downloads []map[string]any `json:"downloads"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("--json: %v\n%s", err, got.stdout)
	}
	if len(obj.Downloads) != 5 {
		t.Fatalf("--json holds %d downloads, want 5 that are not over", len(obj.Downloads))
	}
	wantKeys := []string{"id", "repo", "revision", "commit", "choice", "kind", "label", "state",
		"total_bytes", "done_bytes", "bytes_per_second", "failure", "created_at", "ended_at"}
	var keys []string
	for k := range obj.Downloads[0] {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	want := slices.Clone(wantKeys)
	slices.Sort(want)
	if !slices.Equal(keys, want) {
		t.Errorf("keys = %v, want %v", keys, want)
	}
	for _, folder := range []string{"/models/main", "tern-9b-d1a2b3c4d", "plover-3b-d5e6f7a8b"} {
		if strings.Contains(got.stdout, folder) {
			t.Errorf("--json holds the folder text %q:\n%s", folder, got.stdout)
		}
	}
	if !strings.Contains(got.stdout, "The disk ran out of space in the download folder.") {
		t.Errorf("--json lacks the failure message without the folder:\n%s", got.stdout)
	}
}

// TestDownloadsActions checks that each action sends one request with the ID,
// and prints its sentence. A cancel sends false, and --remove-files sends true.
func TestDownloadsActions(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		action string
		want   string
	}{
		{
			name: "pause", args: []string{"pause", dRunning}, action: "pause " + dRunning,
			want: "Paused example/Tern-9B-Basalt, Tern.basalt. Resume it with spork downloads resume " + dRunning + ".",
		},
		{
			name: "resume", args: []string{"resume", dPaused}, action: "resume " + dPaused,
			want: "Resumed example/Heron-7B, Heron.basalt. See it with spork downloads.",
		},
		{
			name: "retry", args: []string{"retry", dCancelled}, action: "retry " + dCancelled,
			want: "Started example/Plover-3B, Plover.basalt again. See it with spork downloads.",
		},
		{
			name: "cancel keeps the files", args: []string{"cancel", dRunning}, action: "cancel " + dRunning + " false",
			want: "Canceled example/Tern-9B-Basalt, Tern.basalt. The files that arrived stay. Go on with spork downloads retry " +
				dRunning + ", or remove them with spork downloads cancel " + dRunning + " --remove-files.",
		},
		{
			name: "cancel removes the files", args: []string{"cancel", dRunning, "--remove-files"}, action: "cancel " + dRunning + " true",
			want: "Canceled example/Tern-9B-Basalt, Tern.basalt and removed its files.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}}
			got := runDownloadsCmd(t, fakeHubDeps(h), tt.args...)
			got.wantCode(t, ExitOK)
			if got.stdout != tt.want+"\n" {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.want+"\n")
			}
			if sent := h.sentActions(); !slices.Equal(sent, []string{tt.action}) {
				t.Errorf("actions = %v, want [%s]", sent, tt.action)
			}
		})
	}
}

// TestDownloadsActionErrors checks the exit codes of a failed action: a
// download that is not there ends with 5, a download that is not in the state
// for the action with 6, and a stopped Spork with 3. Nothing else is sent.
func TestDownloadsActionErrors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantExit int
		wantCode string
	}{
		{
			name: "not found", err: &client.Error{Status: http.StatusNotFound, Code: apitypes.CodeHubDownloadNotFound, Message: "no such download"},
			wantExit: exitNotFound, wantCode: apitypes.CodeHubDownloadNotFound,
		},
		{
			name: "wrong state", err: &client.Error{Status: http.StatusConflict, Code: apitypes.CodeHubDownloadState, Message: "not paused"},
			wantExit: exitRefused, wantCode: apitypes.CodeHubDownloadState,
		},
		{
			name: "not running", err: client.ErrNotRunning, wantExit: exitNotRunning, wantCode: codeNotRunning,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}, actionErr: tt.err}
			got := runDownloadsCmd(t, fakeHubDeps(h), "resume", dRunning)
			got.wantCode(t, tt.wantExit)
			if !strings.Contains(got.stderr, "["+tt.wantCode+"]") {
				t.Errorf("stderr lacks the code %s:\n%s", tt.wantCode, got.stderr)
			}
			if got.stdout != "" {
				t.Errorf("stdout = %q, want none", got.stdout)
			}
		})
	}
}

// TestDownloadsUsage checks that an action with no ID, with two IDs, or with a
// blank ID, and an unknown subcommand, end with 2, and send nothing.
func TestDownloadsUsage(t *testing.T) {
	for _, args := range [][]string{
		{"pause"},
		{"pause", dRunning, dPaused},
		{"cancel", " "},
		{"frob"},
		{"downloads", "extra"},
	} {
		h := &fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}}
		runDownloadsCmd(t, fakeHubDeps(h), args...).wantCode(t, ExitUsage)
		if sent := h.sentActions(); len(sent) != 0 {
			t.Errorf("%v sent %v, want nothing", args, sent)
		}
	}
}

// TestDownloadsCompletion checks the IDs that each action offers, the text of
// an entry, and that nothing is offered when Spork does not run or the
// argument is already given.
func TestDownloadsCompletion(t *testing.T) {
	cmd := newDownloadsCmd(fakeHubDeps(&fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}}))
	tests := []struct {
		verb string
		want []string
	}{
		{"pause", []string{dRunning, dQueued, dCheckpoint}},
		{"resume", []string{dPaused}},
		{"retry", []string{dFailed, dCancelled}},
		{"cancel", []string{dRunning, dPaused, dFailed, dCancelled, dQueued, dCheckpoint}},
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
			if _, rest := sub.ValidArgsFunction(sub, []string{dRunning}, ""); rest != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("second argument directive = %v", rest)
			}
		})
	}

	cmd = newDownloadsCmd(fakeHubDeps(&fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}}))
	pause := subcommand(t, cmd, "pause")
	entries, _ := pause.ValidArgsFunction(pause, nil, "")
	if !slices.Contains(entries, dRunning+"\tTern-9B-Basalt Tern.basalt") {
		t.Errorf("entries = %q, want the name of the running download", entries)
	}
	if !slices.Contains(entries, dCheckpoint+"\tKestrel-1B") {
		t.Errorf("entries = %q, want a checkpoint without a label", entries)
	}

	down := newDownloadsCmd(hubDepsWith(func(config.Layout) (hubAPI, error) { return nil, client.ErrNotRunning }))
	cancel := subcommand(t, down, "cancel")
	none, _ := cancel.ValidArgsFunction(cancel, nil, "")
	if len(none) != 0 {
		t.Errorf("completion without Spork = %q, want nothing", none)
	}
}

// TestPercentOf checks the share of a download in whole percent.
func TestPercentOf(t *testing.T) {
	tests := []struct {
		name  string
		state apitypes.HubDownloadState
		total int64
		done  int64
		want  int
	}{
		{"no total", apitypes.HubDownloadRunning, 0, 0, 0},
		{"a total that is not known yet", apitypes.HubDownloadQueued, 0, 5, 0},
		{"a part of a percent rounds down", apitypes.HubDownloadRunning, 1000, 1, 0},
		{"999 of 1000 is 99", apitypes.HubDownloadRunning, 1000, 999, 99},
		{"a full download that is not done stays at 99", apitypes.HubDownloadRunning, 1000, 1000, 99},
		{"half", apitypes.HubDownloadPaused, 1000, 500, 50},
		{"done is 100 whatever the bytes say", apitypes.HubDownloadDone, 0, 0, 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := percentOf(apitypes.HubDownload{State: tt.state, TotalBytes: tt.total, DoneBytes: tt.done})
			if got != tt.want {
				t.Errorf("percentOf = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestDownloadsAgainstDemoDaemon checks that the demo daemon has no downloads:
// its routes answer that the feature is not available, with exit 1.
func TestDownloadsAgainstDemoDaemon(t *testing.T) {
	startTestDaemon(t)
	got := runCmd(t, newDownloadsCmd(nil))
	got.wantCode(t, ExitError)
	if !strings.Contains(got.stderr, "["+apitypes.CodeNotAvailable+"]") {
		t.Errorf("stderr lacks the code %s:\n%s", apitypes.CodeNotAvailable, got.stderr)
	}
}

// TestDownloadsFolderRefusedPrintsNoPath checks that a refusal whose message
// names the folder of a download prints no path, and says what to look at.
func TestDownloadsFolderRefusedPrintsNoPath(t *testing.T) {
	h := &fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}, actionErr: &client.Error{
		Status: http.StatusConflict, Code: apitypes.CodeHubFolderRefused,
		Message: "The folder /models/main/tern-9b-d1a2b3c4d exists already."}}
	got := runDownloadsCmd(t, fakeHubDeps(h), "resume", dPaused)
	got.wantCode(t, exitRefused)
	for _, text := range []string{got.stdout, got.stderr} {
		if strings.Contains(text, "/models/main") || strings.Contains(text, "tern-9b-d1a2b3c4d") {
			t.Errorf("output holds a path:\n%s", text)
		}
	}
	if !strings.Contains(got.stderr, "["+apitypes.CodeHubFolderRefused+"]") {
		t.Errorf("stderr lacks the code:\n%s", got.stderr)
	}
	if !strings.Contains(got.stderr, "See spork models list and spork downloads --all.") {
		t.Errorf("stderr lacks the next step:\n%s", got.stderr)
	}
}

// TestDownloadsPrintEscapesAsPlainText checks that a control character in a
// repo name, a label, or a failure message reaches the terminal as its plain
// escape, and never as the character itself.
func TestDownloadsPrintEscapesAsPlainText(t *testing.T) {
	const folder = "/models/main/tern-9b-esc"
	esc := apitypes.HubDownload{ID: "d-6f7a8b9c", Repo: "example/Tern\x1b[31m-9B", Choice: "gguf:tern-9b.Q4.gguf",
		Kind: apitypes.HubChoiceGGUF, Label: "Tern\x07.basalt", Folder: folder, State: apitypes.HubDownloadFailed,
		Failure:    &apitypes.HubDownloadFailure{Code: apitypes.HubFailureNoSpace, Message: "bad\x1b]0;title\x07 disk"},
		TotalBytes: gib, CreatedAt: testNow}
	h := &fakeHub{lists: [][]apitypes.HubDownload{{esc}}}

	got := runDownloadsCmd(t, fakeHubDeps(h))
	got.wantCode(t, ExitOK)
	assertNoEscape(t, got.stdout)
	assertNoEscape(t, got.stderr)
	for _, want := range []string{`example/Tern\u001b[31m-9B`, `Tern\u0007.basalt`, `bad\u001b]0;title\u0007 disk`} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("list lacks the plain form %q:\n%s", want, got.stdout)
		}
	}

	cmd := newDownloadsCmd(fakeHubDeps(h))
	retry := subcommand(t, cmd, "retry")
	entries, _ := retry.ValidArgsFunction(retry, nil, "")
	for _, e := range entries {
		if strings.ContainsRune(e, '\x1b') || strings.ContainsRune(e, '\x07') {
			t.Errorf("completion entry holds a control character: %q", e)
		}
	}
}

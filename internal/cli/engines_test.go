package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// fakeEngines is an enginesAPI that answers from fixed values, and keeps the
// refresh flag of each read of the releases. The copies and the folders are
// invented.
type fakeEngines struct {
	mu sync.Mutex

	engines     []apitypes.Engine
	enginesErr  error
	releases    map[string]apitypes.EngineReleases
	releaseErr  map[string]error
	installs    map[string][]apitypes.EngineInstall
	installsErr map[string]error
	refreshes   []bool
}

func (f *fakeEngines) Engines(context.Context) ([]apitypes.Engine, error) {
	if f.enginesErr != nil {
		return nil, f.enginesErr
	}
	return f.engines, nil
}

func (f *fakeEngines) EngineReleases(_ context.Context, engine string, refresh bool) (apitypes.EngineReleases, error) {
	f.mu.Lock()
	f.refreshes = append(f.refreshes, refresh)
	f.mu.Unlock()
	if err := f.releaseErr[engine]; err != nil {
		return apitypes.EngineReleases{}, err
	}
	rel, ok := f.releases[engine]
	if !ok {
		return apitypes.EngineReleases{}, &client.Error{Status: 503, Code: apitypes.CodeNotAvailable, Message: "No such service."}
	}
	return rel, nil
}

func (f *fakeEngines) EngineInstalls(_ context.Context, engine string) ([]apitypes.EngineInstall, error) {
	if err := f.installsErr[engine]; err != nil {
		return nil, err
	}
	return f.installs[engine], nil
}

func (f *fakeEngines) InstallEngine(context.Context, string, apitypes.EngineInstallRequest) (apitypes.EngineInstall, error) {
	return apitypes.EngineInstall{}, errors.New("the fake does not install")
}

func (f *fakeEngines) CancelEngineInstall(context.Context, string, string) (apitypes.EngineInstall, error) {
	return apitypes.EngineInstall{}, errors.New("the fake does not cancel")
}

func (f *fakeEngines) SetDefaultEngineCopy(context.Context, string, string) error {
	return errors.New("the fake does not change the default")
}

func (f *fakeEngines) CheckEngineCopy(context.Context, string, string) (apitypes.EngineInstallation, error) {
	return apitypes.EngineInstallation{}, errors.New("the fake does not check")
}

func (f *fakeEngines) RemoveEngineCopy(context.Context, string, string) error {
	return errors.New("the fake does not remove")
}

func (f *fakeEngines) Close() {}

// fakeEnginesDeps returns the dependencies of the engine commands with the
// fake as the daemon.
func fakeEnginesDeps(f *fakeEngines) *enginesDeps {
	return &enginesDeps{
		layout: func() (config.Layout, error) { return config.Layout{Home: "fake-home"}, nil },
		api:    func(config.Layout) (enginesAPI, error) { return f, nil },
	}
}

// inventedCopies are the copies of Basalt in the fixtures: a default copy that
// Spork installed, an added copy, a copy with a problem, and a broken copy.
func inventedCopies() []apitypes.EngineInstallation {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	return []apitypes.EngineInstallation{
		{ID: "c-1a2b3c", Folder: "/engines/basalt/0.10.0", Version: "0.10.0", Health: apitypes.EngineHealthOK, Default: true, CheckedAt: &now},
		{ID: "c-4d5e6f", Folder: "/tools/basalt", Version: "0.9.0", Adopted: true, Health: apitypes.EngineHealthOK, CheckedAt: &now},
		{ID: "c-7g8h9i", Folder: "/engines/basalt/0.7.0", Version: "0.7.0", Health: apitypes.EngineHealthDegraded,
			Problems: []apitypes.EngineProblem{{Code: "driver_old", Message: "The engine warns about a driver."}}},
		{ID: "c-0j1k2l", Folder: "/engines/basalt/0.8.0", Version: "0.8.0", Health: apitypes.EngineHealthBroken,
			Problems: []apitypes.EngineProblem{{Code: "library_missing", Message: "A library is missing."}}},
	}
}

// inventedEngines are the engines of the fixtures: Basalt with its copies, a
// llama.cpp that the search path finds, and a vLLM that no folder holds.
func inventedEngines() []apitypes.Engine {
	return []apitypes.Engine{
		{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking, Installations: inventedCopies()},
		{ID: "llamacpp", Name: "llama.cpp", State: apitypes.EngineStateWorking, Folder: "/tools/llama", Version: "b4242"},
		{ID: "vllm", Name: "vLLM", State: apitypes.EngineStateNotFound},
	}
}

// fixedReleases is a release list of Basalt whose newest release is newer than
// the default copy.
func fixedReleases() apitypes.EngineReleases {
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	return apitypes.EngineReleases{
		Engine: "basalt", Platform: "windows-arm64", CheckedAt: &now,
		DefaultVersion: "0.10.0", Repository: "example/basalt", Trust: apitypes.EngineRepoVerified,
		DefaultComparable: true, Latest: "0.11.0", CanInstall: true,
		Releases: []apitypes.EngineRelease{
			{Version: "0.11.0", Newer: true, Verified: true, Installable: true},
			{Version: "0.10.0", Installed: true},
		},
	}
}

// fields joins the words of a line with one space, so a test does not depend
// on the widths of the columns.
func fields(line string) string {
	return strings.Join(strings.Fields(line), " ")
}

// fieldLines returns the lines of a text, with the words of each line joined.
func fieldLines(text string) []string {
	var out []string
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		out = append(out, fields(line))
	}
	return out
}

// assertNoControlText fails when text holds a control character of a terminal.
func assertNoControlText(t *testing.T, text string) {
	t.Helper()
	if strings.ContainsAny(text, "\x1b\x07\x00") {
		t.Errorf("output holds a control character: %q", text)
	}
}

func TestEnginesListRows(t *testing.T) {
	f := &fakeEngines{engines: inventedEngines()}
	got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
	got.wantCode(t, ExitOK)
	rows := fieldLines(got.stdout)
	want := []string{
		"ENGINE VERSION DEFAULT STATE SOURCE ID FOLDER",
		"Basalt 0.10.0 yes can run Spork c-1a2b3c /engines/basalt/0.10.0",
		"Basalt 0.9.0 - can run added c-4d5e6f /tools/basalt",
		"Basalt 0.7.0 - can run, with a problem Spork c-7g8h9i /engines/basalt/0.7.0",
		"Basalt 0.8.0 - cannot run Spork c-0j1k2l /engines/basalt/0.8.0",
		"llama.cpp b4242 - can run Path - /tools/llama",
		"vLLM - - not found - - -",
	}
	for _, row := range want {
		if !hasEngineLine(rows, row) {
			t.Errorf("table has no row %q:\n%s", row, got.stdout)
		}
	}
	for _, line := range []string{
		"Basalt 0.7.0: The engine warns about a driver.",
		"Basalt 0.8.0: A library is missing.",
	} {
		if !hasEngineLine(rows, line) {
			t.Errorf("output has no line %q:\n%s", line, got.stdout)
		}
	}
}

// hasEngineLine reports whether a line of the output is the wanted line.
func hasEngineLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}

func TestEnginesListNeverAsksThePublisher(t *testing.T) {
	f := &fakeEngines{engines: inventedEngines(), releases: map[string]apitypes.EngineReleases{"basalt": fixedReleases()}}
	got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
	got.wantCode(t, ExitOK)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.refreshes) == 0 {
		t.Fatal("the list read no releases")
	}
	for _, refresh := range f.refreshes {
		if refresh {
			t.Errorf("a list asked the publisher: refreshes = %v", f.refreshes)
			break
		}
	}
}

func TestEnginesListNamesANewerRelease(t *testing.T) {
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		engines []apitypes.Engine
		rel     map[string]apitypes.EngineReleases
		want    string // the line that must be there, or "" for none
		notWant string // the line that must not be there, or ""
	}{
		{
			name: "a newer release", engines: inventedEngines(),
			rel:  map[string]apitypes.EngineReleases{"basalt": fixedReleases()},
			want: "Basalt 0.11.0 is available. The default copy is 0.10.0. Install it with spork engines update basalt.",
		},
		{
			name: "the newest release is not newer", engines: inventedEngines(),
			rel: func() map[string]apitypes.EngineReleases {
				r := fixedReleases()
				r.Releases[0].Newer = false
				return map[string]apitypes.EngineReleases{"basalt": r}
			}(),
			notWant: "Basalt 0.11.0 is available. The default copy is 0.10.0. Install it with spork engines update basalt.",
		},
		{
			name: "no default copy and no release installed", engines: []apitypes.Engine{{ID: "llamacpp", Name: "llama.cpp", State: apitypes.EngineStateNotFound}},
			rel: map[string]apitypes.EngineReleases{"llamacpp": {
				Engine: "llamacpp", CheckedAt: &now, Latest: "b4300", DefaultComparable: false,
				Releases: []apitypes.EngineRelease{{Version: "b4300"}},
			}},
			want: "llama.cpp b4300 can be installed.",
		},
		{
			name: "the releases were never checked", engines: inventedEngines(),
			rel: func() map[string]apitypes.EngineReleases {
				r := fixedReleases()
				r.CheckedAt = nil
				r.Releases[0].Newer = false
				return map[string]apitypes.EngineReleases{"basalt": r}
			}(),
			want: "Spork has not checked the releases of Basalt yet.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeEngines{engines: tt.engines, releases: tt.rel}
			got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
			got.wantCode(t, ExitOK)
			rows := fieldLines(got.stdout)
			if tt.want != "" && !hasEngineLine(rows, tt.want) {
				t.Errorf("output has no line %q:\n%s", tt.want, got.stdout)
			}
			if tt.notWant != "" && hasEngineLine(rows, tt.notWant) {
				t.Errorf("output has the line %q:\n%s", tt.notWant, got.stdout)
			}
		})
	}
}

func TestEnginesListWithoutReleases(t *testing.T) {
	f := &fakeEngines{
		engines: inventedEngines(),
		releaseErr: map[string]error{
			"basalt":   &client.Error{Status: 503, Code: apitypes.CodeNotAvailable, Message: "No such service."},
			"llamacpp": &client.Error{Status: 404, Code: apitypes.CodeEngineChannelNotFound, Message: "No channel."},
			"vllm":     &client.Error{Status: 400, Code: apitypes.CodeEngineRepoInvalid, Message: "The repository is not valid."},
		},
	}
	got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
	got.wantCode(t, ExitOK)
	if strings.Contains(got.stdout, "could not read") || strings.Contains(got.stdout, "No such service") {
		t.Errorf("a list without releases printed a message on standard output:\n%s", got.stdout)
	}
	if strings.Contains(got.stderr, "Basalt") || strings.Contains(got.stderr, "llama.cpp") {
		t.Errorf("a missing service or channel printed a line on standard error:\n%s", got.stderr)
	}
	want := "Spork could not read the releases of vLLM: The repository is not valid. [engine_repo_invalid]\n"
	if got.stderr != want {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

func TestEnginesListJSON(t *testing.T) {
	f := &fakeEngines{
		engines:  inventedEngines(),
		releases: map[string]apitypes.EngineReleases{"basalt": fixedReleases()},
		installs: map[string][]apitypes.EngineInstall{"basalt": {
			{ID: "j-1", Engine: "basalt", Version: "0.11.0", State: apitypes.EngineInstallRunning,
				Steps: []apitypes.EngineInstallStep{{Name: apitypes.EngineInstallStepDownload, State: apitypes.EngineStepRunning, DoneBytes: 50, TotalBytes: 100}}},
			{ID: "j-0", Engine: "basalt", Version: "0.9.5", State: apitypes.EngineInstallDone},
		}},
	}
	got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list", "--json")
	got.wantCode(t, ExitOK)
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, got.stdout)
	}
	if len(doc) != 3 {
		t.Errorf("document has %d keys, want 3: engines, updates, installs", len(doc))
	}
	for _, key := range []string{"engines", "updates", "installs"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("document has no key %q", key)
		}
	}
	if strings.Contains(got.stdout, "notes") {
		t.Error("document holds the notes of the releases")
	}
	// A time that is not known is null by design. A list is never null.
	for _, line := range strings.Split(got.stdout, "\n") {
		if strings.Contains(line, ": null") && !strings.Contains(line, "_at\"") {
			t.Errorf("document holds a null list: %s", line)
		}
	}
	var out enginesOutput
	if err := json.Unmarshal([]byte(got.stdout), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Updates) != 1 || out.Updates[0].Engine != "basalt" || !out.Updates[0].Newer || out.Updates[0].Latest != "0.11.0" {
		t.Errorf("updates = %+v, want the newer Basalt release", out.Updates)
	}
	if len(out.Installs) != 1 || out.Installs[0].ID != "j-1" {
		t.Errorf("installs = %+v, want the running install only", out.Installs)
	}
}

func TestEnginesListWithoutADaemon(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantExit int
		wantCode string
	}{
		{name: "not running", err: client.ErrNotRunning, wantExit: exitNotRunning, wantCode: "not_running"},
		{name: "no answer", err: client.ErrNoAnswer, wantExit: exitNoAnswer, wantCode: "no_answer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeEngines{enginesErr: tt.err}
			got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
			got.wantCode(t, tt.wantExit)
			if !strings.Contains(got.stderr, "["+tt.wantCode+"]") {
				t.Errorf("stderr = %q, want the code %s", got.stderr, tt.wantCode)
			}
		})
	}
	t.Run("no run file", func(t *testing.T) {
		deps := fakeEnginesDeps(&fakeEngines{})
		deps.api = func(config.Layout) (enginesAPI, error) { return nil, client.ErrNotRunning }
		got := runCmd(t, newEnginesCmd(deps), "list")
		got.wantCode(t, exitNotRunning)
		if !strings.Contains(got.stderr, "[not_running]") {
			t.Errorf("stderr = %q, want [not_running]", got.stderr)
		}
	})
}

func TestEnginesListEscapesTheTextOfACopy(t *testing.T) {
	engines := inventedEngines()
	engines[0].Installations[0].Version = "0.10.0\x1b[2J"
	engines[0].Installations[0].Problems = []apitypes.EngineProblem{{Code: "x", Message: "bad\x1b]0;title\x07"}}
	engines[0].Name = "Bas\x1b[2Jalt"
	engines[0].Installations[0].Folder = "/engines/\x07bad/0.10.0"
	engines[0].Installations[0].ID = "c-\x1bx"
	f := &fakeEngines{engines: engines}
	got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
	got.wantCode(t, ExitOK)
	assertNoControlText(t, got.stdout)
	assertNoControlText(t, got.stderr)
	for _, want := range []string{`0.10.0\u001b[2J`, `Bas\u001b[2Jalt`, `/engines/\u0007bad/0.10.0`, `c-\u001bx`} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("the output has no plain escape %q:\n%s", want, got.stdout)
		}
	}
}

func TestEnginesListAgainstTheDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	deps := defaultEnginesDeps()
	deps.layout = func() (config.Layout, error) { return d.layout, nil }
	got := runCmd(t, newEnginesCmd(deps), "list")
	got.wantCode(t, ExitOK)
	if !strings.Contains(strings.ToLower(got.stdout), "fake") {
		t.Errorf("the table has no row of the fake engine:\n%s", got.stdout)
	}
}

func TestEnginesCompletion(t *testing.T) {
	cmd := &cobra.Command{Use: "engines"}
	directive := cobra.ShellCompDirectiveNoFileComp

	t.Run("the engines for the first word", func(t *testing.T) {
		f := &fakeEngines{engines: inventedEngines()}
		entries, got := completeEngines(fakeEnginesDeps(f))(cmd, nil, "")
		if got != directive {
			t.Errorf("directive = %d, want %d", got, directive)
		}
		want := []string{"basalt\tBasalt", "llamacpp\tllama.cpp", "vllm\tvLLM"}
		if strings.Join(entries, "|") != strings.Join(want, "|") {
			t.Errorf("entries = %q, want %q", entries, want)
		}
	})
	t.Run("nothing for a second word", func(t *testing.T) {
		f := &fakeEngines{engines: inventedEngines()}
		entries, got := completeEngines(fakeEnginesDeps(f))(cmd, []string{"basalt"}, "")
		if len(entries) != 0 || got != directive {
			t.Errorf("entries = %q, directive = %d; want none", entries, got)
		}
	})
	t.Run("nothing without a daemon", func(t *testing.T) {
		deps := fakeEnginesDeps(&fakeEngines{})
		deps.api = func(config.Layout) (enginesAPI, error) { return nil, client.ErrNotRunning }
		entries, got := completeEngines(deps)(cmd, nil, "")
		if len(entries) != 0 || got != directive {
			t.Errorf("entries = %q, directive = %d; want none", entries, got)
		}
	})
	t.Run("the versions of the copies for the second word", func(t *testing.T) {
		f := &fakeEngines{engines: inventedEngines()}
		entries, got := completeCopies(fakeEnginesDeps(f))(cmd, []string{"basalt"}, "")
		if got != directive {
			t.Errorf("directive = %d, want %d", got, directive)
		}
		want := []string{"0.10.0", "0.9.0", "0.7.0", "0.8.0"}
		if strings.Join(entries, "|") != strings.Join(want, "|") {
			t.Errorf("entries = %q, want %q", entries, want)
		}
	})
	t.Run("the IDs of copies that share a version", func(t *testing.T) {
		engines := inventedEngines()
		engines[0].Installations = append(engines[0].Installations,
			apitypes.EngineInstallation{ID: "c-9z", Version: "0.10.0", Health: apitypes.EngineHealthOK})
		f := &fakeEngines{engines: engines}
		entries, _ := completeCopies(fakeEnginesDeps(f))(cmd, []string{"Basalt"}, "")
		for _, id := range []string{"c-1a2b3c\t0.10.0", "c-9z\t0.10.0"} {
			if !hasEngineLine(entries, id) {
				t.Errorf("entries = %q, want %q", entries, id)
			}
		}
	})
	t.Run("nothing for an unknown engine or a third word", func(t *testing.T) {
		f := &fakeEngines{engines: inventedEngines()}
		if entries, _ := completeCopies(fakeEnginesDeps(f))(cmd, []string{"nope"}, ""); len(entries) != 0 {
			t.Errorf("entries for an unknown engine = %q", entries)
		}
		if entries, _ := completeCopies(fakeEnginesDeps(f))(cmd, []string{"basalt", "0.9.0"}, ""); len(entries) != 0 {
			t.Errorf("entries for a third word = %q", entries)
		}
	})
	t.Run("nothing without a daemon", func(t *testing.T) {
		deps := fakeEnginesDeps(&fakeEngines{})
		deps.api = func(config.Layout) (enginesAPI, error) { return nil, client.ErrNotRunning }
		entries, got := completeCopies(deps)(cmd, []string{"basalt"}, "")
		if len(entries) != 0 || got != directive {
			t.Errorf("entries = %q, directive = %d; want none", entries, got)
		}
	})
}

func TestEnginesListShowsARunningInstall(t *testing.T) {
	f := &fakeEngines{
		engines: inventedEngines(),
		installs: map[string][]apitypes.EngineInstall{"basalt": {
			{ID: "j-1", Engine: "basalt", Version: "0.11.0", State: apitypes.EngineInstallRunning,
				Steps: []apitypes.EngineInstallStep{
					{Name: apitypes.EngineInstallStepRelease, State: apitypes.EngineStepDone},
					{Name: apitypes.EngineInstallStepDownload, State: apitypes.EngineStepRunning, DoneBytes: 50, TotalBytes: 100},
				}},
		}},
	}
	got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
	got.wantCode(t, ExitOK)
	if !hasEngineLine(fieldLines(got.stdout), "Installing Basalt 0.11.0: Download the archive 50%") {
		t.Errorf("output has no line for the running install:\n%s", got.stdout)
	}
}

func TestEnginesListWithoutAnAnswerInTime(t *testing.T) {
	f := &fakeEngines{enginesErr: context.DeadlineExceeded}
	got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
	got.wantCode(t, exitNoAnswer)
	if !strings.Contains(got.stderr, "[no_answer]") {
		t.Errorf("stderr = %q, want [no_answer]", got.stderr)
	}
	if !strings.Contains(got.stderr, "did not answer within 60 seconds, the time limit of this command. Try again") {
		t.Errorf("stderr = %q, want the words of the other commands", got.stderr)
	}
	if strings.Contains(got.stderr, "spork engines list") {
		t.Errorf("stderr = %q, the time limit must not send the person to spork engines list", got.stderr)
	}
}

// TestEnginesListReadFailures checks the failed reads of the installs and the
// releases: a service that is missing prints nothing, a refusal prints one line
// with its code, and a read that ran out of time has the words of the other
// commands, not the words of Go.
func TestEnginesListReadFailures(t *testing.T) {
	timeoutWords := "did not answer within 60 seconds, the time limit of this command. Try again"
	tests := []struct {
		name         string
		releaseErr   error
		installsErr  error
		wantStderr   string // a line that must be there, or "" for none
		wantNoStderr bool   // true when standard error must stay empty
	}{
		{name: "installs not available", installsErr: &client.Error{Status: 503, Code: apitypes.CodeNotAvailable, Message: "No such service."}, wantNoStderr: true},
		{name: "installs refused", installsErr: &client.Error{Status: 400, Code: apitypes.CodeEngineRepoInvalid, Message: "The repository is not valid."},
			wantStderr: "Spork could not read the installs of Basalt: The repository is not valid. [engine_repo_invalid]"},
		{name: "installs ran out of time", installsErr: context.DeadlineExceeded, wantStderr: "Spork could not read the installs of Basalt: the Spork daemon " + timeoutWords},
		{name: "releases ran out of time", releaseErr: client.ErrNoAnswer, wantStderr: "Spork could not read the releases of Basalt: the Spork daemon " + timeoutWords},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engines := []apitypes.Engine{{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking}}
			f := &fakeEngines{engines: engines}
			if tt.releaseErr != nil {
				f.releaseErr = map[string]error{"basalt": tt.releaseErr}
			}
			if tt.installsErr != nil {
				f.installsErr = map[string]error{"basalt": tt.installsErr}
			}
			got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
			got.wantCode(t, ExitOK)
			if tt.wantNoStderr && got.stderr != "" {
				t.Errorf("stderr = %q, want none", got.stderr)
			}
			if tt.wantStderr != "" && !hasEngineLine(fieldLines(got.stderr), tt.wantStderr) {
				t.Errorf("stderr = %q, want the line %q", got.stderr, tt.wantStderr)
			}
			if strings.Contains(got.stderr, "context deadline") {
				t.Errorf("stderr = %q, names the Go error", got.stderr)
			}
		})
	}
}

// TestEnginesListWithoutADaemonInARead checks that a read that finds no daemon
// ends the list with exit 3, as the first read does.
func TestEnginesListWithoutADaemonInARead(t *testing.T) {
	tests := []struct {
		name string
		f    *fakeEngines
	}{
		{name: "releases", f: &fakeEngines{releaseErr: map[string]error{"basalt": client.ErrNotRunning}}},
		{name: "installs", f: &fakeEngines{installsErr: map[string]error{"basalt": client.ErrNotRunning}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.f.engines = []apitypes.Engine{{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking}}
			got := runCmd(t, newEnginesCmd(fakeEnginesDeps(tt.f)), "list")
			got.wantCode(t, exitNotRunning)
			if !strings.Contains(got.stderr, "[not_running]") {
				t.Errorf("stderr = %q, want [not_running]", got.stderr)
			}
		})
	}
}

// TestEnginesListShowsACheckError checks that the error of the last check of
// the releases is shown as it is.
func TestEnginesListShowsACheckError(t *testing.T) {
	rel := fixedReleases()
	rel.CheckError = "The last check failed: the publisher did not answer."
	f := &fakeEngines{engines: inventedEngines(), releases: map[string]apitypes.EngineReleases{"basalt": rel}}
	got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
	got.wantCode(t, ExitOK)
	if !hasEngineLine(fieldLines(got.stdout), "The last check failed: the publisher did not answer.") {
		t.Errorf("output has no check error line:\n%s", got.stdout)
	}
}

func TestFindEngine(t *testing.T) {
	list := []apitypes.Engine{
		{ID: "x-engine", Name: "Basalt"},
		{ID: "basalt", Name: "Other"},
		{ID: "llamacpp", Name: "llama.cpp"},
	}
	tests := []struct {
		arg    string
		wantID string // "" when no engine is wanted
	}{
		{arg: "basalt", wantID: "basalt"},      // the ID wins over a name that is the same word
		{arg: "BASALT", wantID: "x-engine"},    // without regard to case, the name matches
		{arg: "llama.cpp", wantID: "llamacpp"}, // the name
		{arg: "LLAMACPP", wantID: "llamacpp"},  // the ID, in capitals
		{arg: "vllm", wantID: ""},
	}
	for _, tt := range tests {
		got, ok := findEngine(list, tt.arg)
		if (tt.wantID != "") != ok || got.ID != tt.wantID {
			t.Errorf("findEngine(%q) = %q, %v; want %q", tt.arg, got.ID, ok, tt.wantID)
		}
	}
}

// TestEngineVersionsHaveOneForm: a copy shows its version as the releases do,
// without the v of a tag, in the list and in the completion. A word that only
// starts with a v stays as it is.
func TestEngineVersionsHaveOneForm(t *testing.T) {
	cmd := &cobra.Command{Use: "engines"}
	engines := []apitypes.Engine{{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking,
		Installations: []apitypes.EngineInstallation{
			{ID: "c-tag", Folder: "/engines/basalt/a", Version: "v0.10.0", Health: apitypes.EngineHealthOK},
			{ID: "c-word", Folder: "/engines/basalt/b", Version: "vnext", Health: apitypes.EngineHealthOK},
			{ID: "c-id", Folder: "/engines/basalt/c", Version: "b4242", Health: apitypes.EngineHealthOK},
		}}}

	t.Run("the list", func(t *testing.T) {
		f := &fakeEngines{engines: engines}
		got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list")
		got.wantCode(t, ExitOK)
		rows := fieldLines(got.stdout)
		for _, row := range []string{
			"Basalt 0.10.0 - can run Spork c-tag /engines/basalt/a",
			"Basalt vnext - can run Spork c-word /engines/basalt/b",
			"Basalt b4242 - can run Spork c-id /engines/basalt/c",
		} {
			if !hasEngineLine(rows, row) {
				t.Errorf("rows lack %q:\n%s", row, got.stdout)
			}
		}
		if strings.Contains(got.stdout, "v0.10.0") {
			t.Errorf("stdout shows the v of the tag:\n%s", got.stdout)
		}
	})
	t.Run("the completion", func(t *testing.T) {
		f := &fakeEngines{engines: engines}
		entries, _ := completeCopies(fakeEnginesDeps(f))(cmd, []string{"basalt"}, "")
		if want := []string{"0.10.0", "vnext", "b4242"}; strings.Join(entries, "|") != strings.Join(want, "|") {
			t.Errorf("entries = %q, want %q", entries, want)
		}
	})
	t.Run("copies of one version with and without the v", func(t *testing.T) {
		shared := []apitypes.EngineInstallation{
			{ID: "c-tag", Version: "v0.10.0", Health: apitypes.EngineHealthOK},
			{ID: "c-bare", Version: "0.10.0", Health: apitypes.EngineHealthOK},
		}
		f := &fakeEngines{engines: []apitypes.Engine{{ID: "basalt", Name: "Basalt", Installations: shared}}}
		entries, _ := completeCopies(fakeEnginesDeps(f))(cmd, []string{"basalt"}, "")
		for _, want := range []string{"c-tag\t0.10.0", "c-bare\t0.10.0"} {
			if !hasEngineLine(entries, want) {
				t.Errorf("entries = %q, want %q", entries, want)
			}
		}
	})
}

// TestEnginesListJSONKeepsTheVersionAsSent: the JSON of the list holds the
// version of a copy as the daemon sends it, with the v of a tag.
func TestEnginesListJSONKeepsTheVersionAsSent(t *testing.T) {
	engines := []apitypes.Engine{{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking,
		Installations: []apitypes.EngineInstallation{
			{ID: "c-tag", Folder: "/tools/basalt", Version: "v0.10.0", Health: apitypes.EngineHealthOK},
		}}}
	f := &fakeEngines{engines: engines}
	got := runCmd(t, newEnginesCmd(fakeEnginesDeps(f)), "list", "--json")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stdout, `"version": "v0.10.0"`) {
		t.Errorf("stdout = %s, want the version as the daemon sent it", got.stdout)
	}
}

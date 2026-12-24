package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// copyFake is the daemon of the copy commands. It answers the reads from
// fakeEngines, and it records each call, so that a test can see what was sent.
// The answers of a check come from checkAns, by the ID of the copy.
type copyFake struct {
	*fakeEngines

	mu       sync.Mutex
	calls    int
	defaults []string
	checks   []string
	removes  []string

	defaultErr error
	removeErr  error
	checkAns   map[string]apitypes.EngineInstallation
}

func newCopyFake(engines []apitypes.Engine) *copyFake {
	return &copyFake{fakeEngines: &fakeEngines{engines: engines}, checkAns: map[string]apitypes.EngineInstallation{}}
}

func (f *copyFake) Engines(ctx context.Context) ([]apitypes.Engine, error) {
	f.note()
	return f.fakeEngines.Engines(ctx)
}

func (f *copyFake) SetDefaultEngineCopy(_ context.Context, _, copyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.defaults = append(f.defaults, copyID)
	return f.defaultErr
}

func (f *copyFake) CheckEngineCopy(_ context.Context, _, copyID string) (apitypes.EngineInstallation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.checks = append(f.checks, copyID)
	ans, ok := f.checkAns[copyID]
	if !ok {
		return apitypes.EngineInstallation{}, errors.New("the fake has no check for this copy")
	}
	return ans, nil
}

func (f *copyFake) RemoveEngineCopy(_ context.Context, _, copyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.removes = append(f.removes, copyID)
	return f.removeErr
}

// note counts a call that the copy commands may make.
func (f *copyFake) note() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
}

// copyDeps returns the dependencies of the engine commands with the fake as
// the daemon.
func copyDeps(f *copyFake) *enginesDeps {
	return &enginesDeps{
		layout: func() (config.Layout, error) { return config.Layout{Home: "fake-home"}, nil },
		api:    func(config.Layout) (enginesAPI, error) { return f, nil },
	}
}

// wantServeError checks that err is a refusal with the exit code and the code.
func wantServeError(t *testing.T, err error, exit int, code string) serveError {
	t.Helper()
	var se serveError
	if !errors.As(err, &se) {
		t.Fatalf("error = %v, want a refusal with exit %d and code %s", err, exit, code)
	}
	if se.exit != exit || se.code != code {
		t.Fatalf("refusal = exit %d code %s, want exit %d code %s", se.exit, se.code, exit, code)
	}
	return se
}

// TestEnginesCopyCommandsNeedTheirArguments checks that a copy command with
// the wrong arguments is a wrong use, with exit 2, and sends no request.
func TestEnginesCopyCommandsNeedTheirArguments(t *testing.T) {
	for _, args := range [][]string{
		{"default", "basalt"},
		{"check", "basalt", "0.10.0", "extra"},
		{"rm", "", "0.7.0"},
	} {
		f := newCopyFake(inventedEngines())
		got := runCmd(t, newEnginesCmd(copyDeps(f)), args...)
		got.wantCode(t, ExitUsage)
		if f.calls != 0 {
			t.Errorf("%v sent %d requests, want none", args, f.calls)
		}
	}
}

func TestEnginesRmAsksFirst(t *testing.T) {
	const preview = "Spork installed this copy, version 0.7.0, so it also deletes its folder /engines/basalt/0.7.0 from the disk."
	f := newCopyFake(inventedEngines())

	// Both streams go to one buffer, so the order of the preview, the question
	// and the answer is the order of the text.
	var both bytes.Buffer
	err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "0.7.0",
		rmOptions{terminal: true}, strings.NewReader("n\n"), &both, &both)
	if err != nil {
		t.Fatalf("a no: error = %v", err)
	}
	if len(f.removes) != 0 {
		t.Errorf("a no sent DELETE for %v", f.removes)
	}
	at := strings.Index(both.String(), preview)
	asked := strings.Index(both.String(), "Remove this copy of Basalt from Spork? [y/N]")
	answered := strings.Index(both.String(), "Nothing was removed.")
	if at < 0 || asked < 0 || answered < 0 || at >= asked || asked >= answered {
		t.Errorf("a no: output = %q, want the preview, then the question, then the answer", both.String())
	}

	var out, errOut bytes.Buffer
	err = runEnginesRm(context.Background(), copyDeps(f), "basalt", "0.7.0",
		rmOptions{yes: true}, strings.NewReader(""), &out, &errOut)
	if err != nil {
		t.Fatalf("--yes: error = %v", err)
	}
	if len(f.removes) != 1 || f.removes[0] != "c-7g8h9i" {
		t.Errorf("--yes sent DELETE for %v, want one for c-7g8h9i", f.removes)
	}
	if !strings.Contains(out.String(), preview) || !strings.Contains(out.String(), "Removed Basalt 0.7.0 from Spork.") {
		t.Errorf("--yes: stdout = %q, want the preview and the removal", out.String())
	}
	if !strings.Contains(out.String(), "The other copies stay.") {
		t.Errorf("--yes: stdout = %q, want the line about the other copies", out.String())
	}
	if strings.Contains(errOut.String(), "[y/N]") {
		t.Errorf("--yes asked a question: %q", errOut.String())
	}
}

func TestEnginesRmNeedsYesWithoutATerminal(t *testing.T) {
	f := newCopyFake(inventedEngines())
	cmd := newEnginesCmd(copyDeps(f))
	cmd.SetIn(strings.NewReader("y\n"))
	got := runCmd(t, cmd, "rm", "basalt", "0.7.0")
	got.wantCode(t, ExitError)
	if !strings.Contains(got.stderr, "[confirm_needed]") || !strings.Contains(got.stderr, "Nothing was removed.") {
		t.Errorf("stderr = %q, want the refusal with its code", got.stderr)
	}
	if f.calls != 0 {
		t.Errorf("the command sent %d requests, want none", f.calls)
	}
}

func TestEnginesRmRefusesTheInstalledDefault(t *testing.T) {
	f := newCopyFake(inventedEngines())
	err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "0.10.0",
		rmOptions{yes: true}, strings.NewReader(""), new(bytes.Buffer), new(bytes.Buffer))
	wantServeError(t, err, exitRefused, apitypes.CodeEngineCopyDefault)
	if len(f.removes) != 0 {
		t.Errorf("the installed default was sent for removal: %v", f.removes)
	}
}

func TestEnginesRmRemovesAnAddedDefault(t *testing.T) {
	engines := inventedEngines()
	engines[0].Installations[1].Default = true // c-4d5e6f, added by the person
	f := newCopyFake(engines)
	var out bytes.Buffer
	err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "0.9.0",
		rmOptions{yes: true}, strings.NewReader(""), &out, new(bytes.Buffer))
	if err != nil {
		t.Fatalf("an added default: error = %v", err)
	}
	if len(f.removes) != 1 || f.removes[0] != "c-4d5e6f" {
		t.Errorf("DELETE for %v, want one for c-4d5e6f", f.removes)
	}
	if !strings.Contains(out.String(), "Spork forgets the copy in /tools/basalt") {
		t.Errorf("the preview of an added copy is missing: %q", out.String())
	}
}

func TestEnginesRmPrintsTheRefusalOfTheDaemon(t *testing.T) {
	inUse := &client.Error{Status: 409, Code: apitypes.CodeEngineCopyInUse, Message: "A model runs the copy."}
	running := &client.Error{Status: 409, Code: apitypes.CodeEngineInstallRunning, Message: "An install still writes into the folder."}
	// A daemon that answers 500 where 409 is meant: the message and the code
	// are printed as the daemon sent them.
	fault := &client.Error{Status: 500, Code: apitypes.CodeEngineCopyInUse, Message: "Spork could not delete the folder."}
	for _, tc := range []struct {
		name   string
		answer *client.Error
		detail string
	}{
		{"in use", inUse, "See the loaded models with spork ps."},
		{"install running", running, ""},
		{"500 for 409", fault, "See the loaded models with spork ps."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCopyFake(inventedEngines())
			f.removeErr = tc.answer
			err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "0.7.0",
				rmOptions{yes: true}, strings.NewReader(""), new(bytes.Buffer), new(bytes.Buffer))
			se := wantServeError(t, err, exitRefused, tc.answer.Code)
			if se.message != tc.answer.Message {
				t.Errorf("message = %q, want the daemon's %q", se.message, tc.answer.Message)
			}
			if !strings.Contains(se.detail, tc.detail) || (tc.detail == "" && se.detail != "") {
				t.Errorf("detail = %q, want %q", se.detail, tc.detail)
			}
		})
	}
}

func TestEnginesRmEscapesTheTextOfACopy(t *testing.T) {
	engines := inventedEngines()
	engines[0].Installations[2].Folder = "/engines/basalt/\x1b[2J0.7.0" // c-7g8h9i
	f := newCopyFake(engines)
	var out, errOut bytes.Buffer
	err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "0.7.0",
		rmOptions{yes: true}, strings.NewReader(""), &out, &errOut)
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	assertNoControlText(t, out.String())
	assertNoControlText(t, errOut.String())
}

func TestFindCopy(t *testing.T) {
	e := inventedEngines()[0]
	e.Installations = append(e.Installations,
		// A copy whose version the check could not read. Its folder names it.
		apitypes.EngineInstallation{ID: "c-5m6n7o", Folder: `\engines\basalt\nightly-7`},
		apitypes.EngineInstallation{ID: "c-8p9q0r", Folder: "/engines/basalt/nightly-8", Version: "0.12.0-dev"},
		// An added copy is named by its version only, never by its folder.
		apitypes.EngineInstallation{ID: "c-9s0t1u", Folder: "/tools/nightly-9", Adopted: true},
		apitypes.EngineInstallation{ID: "c-2v3w4x", Folder: "/engines/basalt/a", Version: "0.11.0"},
		apitypes.EngineInstallation{ID: "c-3y4z5a", Folder: "/engines/basalt/b", Version: "0.11.0"},
	)
	for _, tc := range []struct {
		arg, wantID, wantCode string
	}{
		{arg: "c-4d5e6f", wantID: "c-4d5e6f"},
		{arg: "0.10.0", wantID: "c-1a2b3c"},
		{arg: "v0.10.0", wantID: "c-1a2b3c"},
		{arg: "v0.9.0", wantID: "c-4d5e6f"},
		{arg: "nightly-7", wantID: "c-5m6n7o"},
		{arg: "nightly-8", wantID: "c-8p9q0r"},
		{arg: "nightly-9", wantCode: apitypes.CodeEngineCopyNotFound},
		{arg: "0.11.0", wantCode: codeEngineCopyAmbiguous},
		{arg: "v0.11.0", wantCode: codeEngineCopyAmbiguous},
		{arg: "0.5.0", wantCode: apitypes.CodeEngineCopyNotFound},
		{arg: "c-none", wantCode: apitypes.CodeEngineCopyNotFound},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			got, err := findCopy(e, tc.arg)
			if tc.wantCode != "" {
				wantServeError(t, err, exitNotFound, tc.wantCode)
				return
			}
			if err != nil {
				t.Fatalf("findCopy(%q) error = %v", tc.arg, err)
			}
			if got.ID != tc.wantID {
				t.Errorf("findCopy(%q) = %s, want %s", tc.arg, got.ID, tc.wantID)
			}
		})
	}
}

func TestEnginesDefault(t *testing.T) {
	for _, tc := range []struct {
		name, engine, version string
		wantDefaults          []string
		wantOut               string
		wantExit              int
		wantCode              string
		defaultErr            *client.Error
	}{
		{name: "a copy", engine: "basalt", version: "0.7.0", wantDefaults: []string{"c-7g8h9i"},
			wantOut: "Basalt 0.7.0 is the default now. A model that runs keeps its engine until it is loaded again."},
		{name: "with a leading v", engine: "Basalt", version: "v0.7.0", wantDefaults: []string{"c-7g8h9i"},
			wantOut: "Basalt 0.7.0 is the default now. A model that runs keeps its engine until it is loaded again."},
		{name: "the default already", engine: "basalt", version: "0.10.0",
			wantOut: "Basalt 0.10.0 is the default already."},
		{name: "an unknown engine", engine: "nope", version: "0.7.0", wantExit: exitNotFound, wantCode: codeEngineUnknown},
		{name: "a broken copy", engine: "basalt", version: "0.8.0", wantDefaults: []string{"c-0j1k2l"},
			wantExit: exitRefused, wantCode: apitypes.CodeEngineCopyBroken,
			defaultErr: &client.Error{Status: 409, Code: apitypes.CodeEngineCopyBroken, Message: "The copy cannot run."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCopyFake(inventedEngines())
			if tc.defaultErr != nil {
				f.defaultErr = tc.defaultErr
			}
			var out bytes.Buffer
			err := runEnginesDefault(context.Background(), f, tc.engine, tc.version, &out)
			if tc.wantCode != "" {
				wantServeError(t, err, tc.wantExit, tc.wantCode)
			} else if err != nil {
				t.Fatalf("error = %v", err)
			}
			if strings.Join(f.defaults, ",") != strings.Join(tc.wantDefaults, ",") {
				t.Errorf("default requests = %v, want %v", f.defaults, tc.wantDefaults)
			}
			if tc.wantOut != "" && strings.TrimSpace(out.String()) != tc.wantOut {
				t.Errorf("stdout = %q, want %q", out.String(), tc.wantOut)
			}
		})
	}
}

func TestEnginesDefaultRequestHoldsTheID(t *testing.T) {
	f := newCopyFake(inventedEngines())
	got := runCmd(t, newEnginesCmd(copyDeps(f)), "default", "basalt", "c-7g8h9i")
	got.wantCode(t, ExitOK)
	if len(f.defaults) != 1 || f.defaults[0] != "c-7g8h9i" {
		t.Errorf("default requests = %v, want one for c-7g8h9i", f.defaults)
	}
}

func TestEnginesCheck(t *testing.T) {
	copies := inventedCopies()
	for _, tc := range []struct {
		name, version string
		answer        apitypes.EngineInstallation
		wantExit      int
		wantOut       string
		wantCode      string
	}{
		{name: "ok", version: "0.10.0", answer: copies[0], wantExit: ExitOK, wantOut: "Basalt 0.10.0 can run."},
		{name: "degraded", version: "0.7.0", answer: copies[2], wantExit: ExitOK,
			wantOut: "Basalt 0.7.0 can run, with a problem.\n  The engine warns about a driver."},
		{name: "broken", version: "0.8.0", answer: copies[3], wantExit: exitFailed, wantCode: apitypes.CodeEngineCopyBroken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCopyFake(inventedEngines())
			f.checkAns[tc.answer.ID] = tc.answer
			got := runCmd(t, newEnginesCmd(copyDeps(f)), "check", "basalt", tc.version, "--json")
			got.wantCode(t, tc.wantExit)
			var doc apitypes.EngineInstallation
			if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
				t.Fatalf("--json stdout is not one document: %v\n%s", err, got.stdout)
			}
			if doc.ID != tc.answer.ID || doc.Health != tc.answer.Health {
				t.Errorf("--json document = %+v, want the copy as the daemon sent it", doc)
			}
			if !strings.Contains(got.stderr, "Checking the copy. This can take some seconds.") {
				t.Errorf("the notice of the check is not on standard error: %q", got.stderr)
			}
			if tc.wantCode != "" && !strings.Contains(got.stderr, "["+tc.wantCode+"]") {
				t.Errorf("stderr = %q, want the code %s", got.stderr, tc.wantCode)
			}

			text := runCmd(t, newEnginesCmd(copyDeps(f)), "check", "basalt", tc.version)
			text.wantCode(t, tc.wantExit)
			if tc.wantOut != "" && strings.TrimSpace(text.stdout) != tc.wantOut {
				t.Errorf("stdout = %q, want %q", text.stdout, tc.wantOut)
			}
		})
	}
}

func TestEnginesRmRemovesABrokenDefaultThatIsTheOnlyCopy(t *testing.T) {
	// Spork installed the only copy and it cannot run. A start takes it as the
	// default, but no other copy can take its place, so the removal must go on.
	engines := []apitypes.Engine{{
		ID: "basalt", Name: "Basalt", State: apitypes.EngineStateFailed,
		Installations: []apitypes.EngineInstallation{{
			ID: "c-b1r0k3", Folder: "/engines/basalt/0.10.0", Version: "0.10.0",
			Health: apitypes.EngineHealthBroken, Default: true,
		}},
	}}
	f := newCopyFake(engines)
	var out bytes.Buffer
	err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "0.10.0",
		rmOptions{yes: true}, strings.NewReader(""), &out, new(bytes.Buffer))
	if err != nil {
		t.Fatalf("a broken default: error = %v", err)
	}
	if len(f.removes) != 1 || f.removes[0] != "c-b1r0k3" {
		t.Errorf("DELETE for %v, want exactly one for c-b1r0k3", f.removes)
	}
	if !strings.Contains(out.String(), "It is the only copy of Basalt that Spork knows.") {
		t.Errorf("the preview does not say that it is the only copy: %q", out.String())
	}
	if strings.Contains(out.String(), "The other copies stay.") {
		t.Errorf("the preview of the only copy says that the other copies stay: %q", out.String())
	}
	if !strings.Contains(out.String(), "The engine then has no default copy that can run.") {
		t.Errorf("the preview does not say that no default copy can run: %q", out.String())
	}
}

func TestEnginesRmPreviewWithoutAVersion(t *testing.T) {
	// A copy that reports no version is named by its folder alone.
	engines := []apitypes.Engine{{
		ID: "basalt", Name: "Basalt", State: apitypes.EngineStateFailed,
		Installations: []apitypes.EngineInstallation{{
			ID: "c-n0v3r5i0", Folder: "/engines/basalt/unknown", Health: apitypes.EngineHealthBroken,
		}},
	}}
	f := newCopyFake(engines)
	var out bytes.Buffer
	err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "c-n0v3r5i0",
		rmOptions{yes: true}, strings.NewReader(""), &out, new(bytes.Buffer))
	if err != nil {
		t.Fatalf("a copy without a version: error = %v", err)
	}
	if !strings.Contains(out.String(), "Spork installed this copy, so it also deletes its folder /engines/basalt/unknown from the disk.") {
		t.Errorf("the preview = %q, want the wording without a version", out.String())
	}
	if strings.Contains(out.String(), "version ?") {
		t.Errorf("the preview names a version for a copy with none: %q", out.String())
	}
}

func TestEnginesDefaultSendsToABrokenDefault(t *testing.T) {
	// The list marks a broken copy as the default when no copy can run. The
	// command must not answer "already the default" for it: the daemon decides.
	engines := []apitypes.Engine{{
		ID: "basalt", Name: "Basalt", State: apitypes.EngineStateFailed,
		Installations: []apitypes.EngineInstallation{{
			ID: "c-b1r0k3", Folder: "/engines/basalt/0.10.0", Version: "0.10.0",
			Health: apitypes.EngineHealthBroken, Default: true,
		}},
	}}
	f := newCopyFake(engines)
	f.defaultErr = &client.Error{Status: 409, Code: apitypes.CodeEngineCopyBroken, Message: "The copy cannot run."}
	var out bytes.Buffer
	err := runEnginesDefault(context.Background(), f, "basalt", "0.10.0", &out)
	wantServeError(t, err, exitRefused, apitypes.CodeEngineCopyBroken)
	if len(f.defaults) != 1 || f.defaults[0] != "c-b1r0k3" {
		t.Errorf("default requests = %v, want one for c-b1r0k3", f.defaults)
	}
	if strings.Contains(out.String(), "already") {
		t.Errorf("stdout = %q, want no answer that the copy is the default already", out.String())
	}
}

func TestEnginesCopyCommandsExitWhenSparkIsNotRunningOrDoesNotAnswer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		answer   error
		wantExit int
		wantCode string
	}{
		{"not running", client.ErrNotRunning, exitNotRunning, codeNotRunning},
		{"no answer", client.ErrNoAnswer, exitNoAnswer, codeNoAnswer},
	} {
		for _, args := range [][]string{
			{"default", "basalt", "0.7.0"},
			{"check", "basalt", "0.7.0"},
			{"rm", "basalt", "0.7.0", "--yes"},
		} {
			t.Run(tc.name+" "+args[0], func(t *testing.T) {
				f := newCopyFake(inventedEngines())
				f.enginesErr = tc.answer
				got := runCmd(t, newEnginesCmd(copyDeps(f)), args...)
				got.wantCode(t, tc.wantExit)
				if !strings.Contains(got.stderr, "["+tc.wantCode+"]") {
					t.Errorf("stderr = %q, want the code %s", got.stderr, tc.wantCode)
				}
				if len(f.defaults)+len(f.checks)+len(f.removes) != 0 {
					t.Errorf("a request changed or checked a copy with no daemon: %v %v %v", f.defaults, f.checks, f.removes)
				}
			})
		}
	}
}

func TestEnginesRmRefusalSaysWhatToDo(t *testing.T) {
	ok := apitypes.EngineInstallation{ID: "c-ok0001", Folder: "/engines/basalt/0.9.0", Version: "0.9.0",
		Health: apitypes.EngineHealthOK, Default: true}
	broken := apitypes.EngineInstallation{ID: "c-br0001", Folder: "/engines/basalt/0.10.0", Version: "0.10.0",
		Health: apitypes.EngineHealthBroken}
	tests := []struct {
		name string
		list []apitypes.EngineInstallation
		want string
		not  string
	}{
		{"another copy can run", []apitypes.EngineInstallation{ok, {ID: "c-ok0002", Folder: "/engines/basalt/0.8.0",
			Version: "0.8.0", Health: apitypes.EngineHealthOK}}, "Make another copy the default first", "the only copy"},
		{"no other copy can run", []apitypes.EngineInstallation{ok, broken}, "Spork does not remove the only copy that can run. To remove it, install or add another copy, and make that copy the default first.", "Make another copy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCopyFake([]apitypes.Engine{{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking, Installations: tt.list}})
			err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "0.9.0",
				rmOptions{yes: true}, strings.NewReader(""), new(bytes.Buffer), new(bytes.Buffer))
			se := wantServeError(t, err, exitRefused, apitypes.CodeEngineCopyDefault)
			if !strings.Contains(se.message, tt.want) {
				t.Errorf("refusal = %q, want it to contain %q", se.message, tt.want)
			}
			if tt.not != "" && strings.Contains(se.message, tt.not) {
				t.Errorf("refusal = %q, must not contain %q", se.message, tt.not)
			}
		})
	}
}

func TestEnginesRmNoPreviewSentenceForACopyThatIsNotTheDefault(t *testing.T) {
	// A broken copy that is not the default: the removal says nothing about a default.
	engines := []apitypes.Engine{{
		ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking,
		Installations: []apitypes.EngineInstallation{
			{ID: "c-ok0001", Folder: "/engines/basalt/0.9.0", Version: "0.9.0", Health: apitypes.EngineHealthOK, Default: true},
			{ID: "c-br0001", Folder: "/engines/basalt/0.10.0", Version: "0.10.0", Health: apitypes.EngineHealthBroken},
		},
	}}
	f := newCopyFake(engines)
	var out bytes.Buffer
	err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "c-br0001",
		rmOptions{yes: true}, strings.NewReader(""), &out, new(bytes.Buffer))
	if err != nil {
		t.Fatalf("a broken copy that is not the default: error = %v", err)
	}
	if strings.Contains(out.String(), "no default copy that can run") {
		t.Errorf("the preview of a copy that is not the default says there is no default: %q", out.String())
	}
}

func TestEnginesRmRemovedLineForACopyWithNoVersion(t *testing.T) {
	engines := []apitypes.Engine{{
		ID: "basalt", Name: "Basalt", State: apitypes.EngineStateFailed,
		Installations: []apitypes.EngineInstallation{{
			ID: "c-n0v3r5i0", Folder: "/engines/basalt/unknown", Health: apitypes.EngineHealthBroken,
		}},
	}}
	f := newCopyFake(engines)
	var out bytes.Buffer
	err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "c-n0v3r5i0",
		rmOptions{yes: true}, strings.NewReader(""), &out, new(bytes.Buffer))
	if err != nil {
		t.Fatalf("a copy without a version: error = %v", err)
	}
	if !strings.Contains(out.String(), "Removed this copy of Basalt from Spork.") {
		t.Errorf("the line after the removal = %q, want the wording without a version", out.String())
	}
	if strings.Contains(out.String(), "?") {
		t.Errorf("the output shows a placeholder: %q", out.String())
	}
}

// TestEnginesChangesThatRunOutOfTimeSayTheyMayStillHappen: a removal and a
// new default that ran out of time end with 4, and say that the change may
// still happen and where to look.
func TestEnginesChangesThatRunOutOfTimeSayTheyMayStillHappen(t *testing.T) {
	const see = " See spork engines list. [no_answer]"
	t.Run("removal", func(t *testing.T) {
		f := newCopyFake(inventedEngines())
		f.removeErr = context.DeadlineExceeded
		var out, errOut bytes.Buffer
		err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "0.9.0",
			rmOptions{yes: true}, strings.NewReader(""), &out, &errOut)
		checkLateChange(t, err, "Spork did not answer in time. The removal may still happen."+see)
	})
	t.Run("default", func(t *testing.T) {
		f := newCopyFake(inventedEngines())
		f.defaultErr = context.DeadlineExceeded
		var out bytes.Buffer
		err := runEnginesDefault(context.Background(), f, "basalt", "0.9.0", &out)
		checkLateChange(t, err, "Spork did not answer in time. The change of the default may still happen."+see)
	})
}

// checkLateChange checks that err ends with exit 4 and the text, and that no
// output holds the Go text of the deadline.
func checkLateChange(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil, want the late text")
	}
	if exitOf(err) != exitNoAnswer {
		t.Errorf("exit = %d, want %d: %v", exitOf(err), exitNoAnswer, err)
	}
	if err.Error() != text {
		t.Errorf("error = %q, want %q", err.Error(), text)
	}
	if strings.Contains(err.Error(), "context deadline exceeded") {
		t.Errorf("error holds the Go text of the deadline: %q", err)
	}
}

// TestEnginesRemovedLineWordsTheVersionWithoutTheV: the preview and the
// "Removed" line of a removal show the version without the v of a tag.
func TestEnginesRemovedLineWordsTheVersionWithoutTheV(t *testing.T) {
	engines := []apitypes.Engine{{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking,
		Installations: []apitypes.EngineInstallation{
			{ID: "c-tag", Folder: "/tools/basalt", Version: "v0.9.0", Health: apitypes.EngineHealthOK},
		}}}
	f := newCopyFake(engines)
	var out bytes.Buffer
	err := runEnginesRm(context.Background(), copyDeps(f), "basalt", "c-tag",
		rmOptions{yes: true}, strings.NewReader(""), &out, new(bytes.Buffer))
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(out.String(), "version 0.9.0, so it also deletes") {
		t.Errorf("the preview = %q, want the version without the v", out.String())
	}
	if !strings.Contains(out.String(), "Removed Basalt 0.9.0 from Spork.") {
		t.Errorf("the removed line = %q, want the version without the v", out.String())
	}
	if strings.Contains(out.String(), "v0.9.0") {
		t.Errorf("output shows the v of the tag: %q", out.String())
	}
}

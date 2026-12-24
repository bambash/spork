package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// installLook is one answer of the daemon to a read of the installs of an engine.
type installLook struct {
	jobs []apitypes.EngineInstall
	err  error
}

// installFake is an enginesAPI for the install commands. The first read of the
// installs is the one that the start makes; each later read takes the next look
// of looks, and the last look stays. Every request that changes something is
// kept, so that a test can count it.
type installFake struct {
	fakeEngines
	installCalls int
	looks        []installLook
	posts        []apitypes.EngineInstallRequest
	deletes      []string
	postErr      error
	// atPost runs when a request to start an install arrives.
	atPost      func()
	cancelReply *apitypes.EngineInstall
}

// EngineInstalls answers the start with the fixed installs, and the wait with
// the looks.
func (f *installFake) EngineInstalls(ctx context.Context, engine string) ([]apitypes.EngineInstall, error) {
	f.mu.Lock()
	f.installCalls++
	if f.installCalls > 1 && len(f.looks) > 0 {
		look := f.looks[0]
		if len(f.looks) > 1 {
			f.looks = f.looks[1:]
		}
		f.mu.Unlock()
		return look.jobs, look.err
	}
	f.mu.Unlock()
	return f.fakeEngines.EngineInstalls(ctx, engine)
}

// InstallEngine keeps the request and answers with a job that runs.
func (f *installFake) InstallEngine(_ context.Context, engine string, req apitypes.EngineInstallRequest) (apitypes.EngineInstall, error) {
	f.mu.Lock()
	f.posts = append(f.posts, req)
	hook := f.atPost
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if f.postErr != nil {
		return apitypes.EngineInstall{}, f.postErr
	}
	return installJob("j-0a1b2c3d4e5f", engine, req.Version, apitypes.EngineInstallRunning), nil
}

// CancelEngineInstall keeps the ID of the job and answers with the reply of the
// test, or with a cancelled job.
func (f *installFake) CancelEngineInstall(_ context.Context, engine, job string) (apitypes.EngineInstall, error) {
	f.mu.Lock()
	f.deletes = append(f.deletes, job)
	f.mu.Unlock()
	if f.cancelReply != nil {
		return *f.cancelReply, nil
	}
	return installJob(job, engine, "0.11.0", apitypes.EngineInstallCancelled), nil
}

// installJob returns a job of an engine with the state and the steps of a job
// that has just started.
func installJob(id, engine, version, state string) apitypes.EngineInstall {
	return apitypes.EngineInstall{ID: id, Engine: engine, Version: version, State: state,
		Steps: []apitypes.EngineInstallStep{{Name: apitypes.EngineInstallStepRelease, State: apitypes.EngineStepRunning}}}
}

// doneJob is a job that ended well, with its previous default copy named.
func doneJob(version string) apitypes.EngineInstall {
	job := installJob("j-0a1b2c3d4e5f", "basalt", version, apitypes.EngineInstallDone)
	job.Steps = []apitypes.EngineInstallStep{{Name: apitypes.EngineInstallStepRelease, State: apitypes.EngineStepDone}}
	job.PreviousDefaultVersion = "0.10.0"
	job.CopyID = "c-9z8y7x"
	job.Folder = "/engines/basalt/0.11.0"
	return job
}

// verifiedRelease is a release that Spork verifies and can install.
func verifiedRelease(version string) apitypes.EngineRelease {
	return apitypes.EngineRelease{Version: version, Tag: "v" + version, Checksum: apitypes.EngineChecksumSigned,
		Signed: true, Installable: true, Verified: true, Newer: true, ArchiveBytes: 280 << 20}
}

// listingOf is the list of the releases of Basalt, from example/basalt.
func listingOf(rels ...apitypes.EngineRelease) apitypes.EngineReleases {
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	return apitypes.EngineReleases{
		Engine: "basalt", Platform: "windows-arm64", CheckedAt: &now,
		DefaultVersion: "0.10.0", Repository: "example/basalt", Trust: apitypes.EngineRepoVerified,
		DefaultComparable: true, Latest: "0.11.0", CanInstall: true, Releases: rels,
	}
}

// newInstallFake returns a daemon with the invented engines and the releases of
// Basalt. The list of the releases of llama.cpp is the same, from its own
// repository, so a test can ask for it.
func newInstallFake(basalt apitypes.EngineReleases) *installFake {
	llama := basalt
	llama.Engine, llama.Repository, llama.Trust = "llamacpp", "ggml-org/llama.cpp", apitypes.EngineRepoNotAccepted
	return &installFake{fakeEngines: fakeEngines{
		engines:  inventedEngines(),
		releases: map[string]apitypes.EngineReleases{"basalt": basalt, "llamacpp": llama},
	}}
}

// installDeps returns the dependencies of the install commands with the fake as
// the daemon. tty is the one reader that is a terminal, or nil when none is.
// Ctrl+C never comes.
func installDeps(f *installFake, tty io.Reader) *enginesDeps {
	return &enginesDeps{
		layout:     func() (config.Layout, error) { return config.Layout{Home: "fake-home"}, nil },
		api:        func(config.Layout) (enginesAPI, error) { return f, nil },
		poll:       time.Millisecond,
		interrupts: func() (<-chan struct{}, func()) { return make(chan struct{}), func() {} },
		isTerminal: func(v any) bool { return tty != nil && v == any(tty) },
	}
}

// runWith runs the engine commands with the buffers of the test, and returns
// the exit code.
func runWith(t *testing.T, deps *enginesDeps, in io.Reader, out, errOut *bytes.Buffer, args ...string) int {
	t.Helper()
	cmd := newEnginesCmd(deps)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetOut(out)
	cmd.SetErr(errOut)
	cmd.SetIn(in)
	cmd.SetArgs(args)
	return exitCodeOf(cmd.ExecuteContext(context.Background()), errOut)
}

// wantExit fails the test when the code is not the wanted one.
func wantExit(t *testing.T, got, want int, out, errOut *bytes.Buffer) {
	t.Helper()
	if got != want {
		t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", got, want, out.String(), errOut.String())
	}
}

// wantContains fails when the text has no wanted part.
func wantContains(t *testing.T, name, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s has no %q:\n%s", name, part, text)
		}
	}
}

func TestInstallPrintsTheLicenceBeforeTheRequest(t *testing.T) {
	all := listingOf(verifiedRelease("0.11.0"))
	all.LibrariesLicence = "https://licence.example.invalid/cublas"
	f := newInstallFake(all)
	f.looks = []installLook{{jobs: []apitypes.EngineInstall{doneJob("0.11.0")}}}
	var out, errOut bytes.Buffer
	var atPost string
	f.atPost = func() { atPost = errOut.String() }
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0", "--json")
	wantExit(t, code, ExitOK, &out, &errOut)
	wantContains(t, "the notice before the request", atPost,
		"NVIDIA's package of them", "Read the licence: https://licence.example.invalid/cublas")
	var doc installOutput
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out.String())
	}
	if doc.Outcome != outcomeInstalled {
		t.Errorf("outcome = %q, want %q", doc.Outcome, outcomeInstalled)
	}
}

func TestInstallOfAVerifiedReleaseAsksNothing(t *testing.T) {
	f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
	f.looks = []installLook{{jobs: []apitypes.EngineInstall{doneJob("0.11.0")}}}
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0")
	wantExit(t, code, ExitOK, &out, &errOut)
	if len(f.posts) != 1 {
		t.Fatalf("requests to start an install = %d, want 1", len(f.posts))
	}
	if strings.Contains(errOut.String(), "[y/N]") {
		t.Errorf("a verified release asked a question:\n%s", errOut.String())
	}
}

func TestInstallAsksForAnUnverifiedRelease(t *testing.T) {
	unverified := verifiedRelease("0.11.0")
	unverified.Verified = false
	unverified.Checksum = apitypes.EngineChecksumForge
	llama := listingOf(unverified)
	llama.Engine, llama.Repository = "llamacpp", "ggml-org/llama.cpp"

	t.Run("a no sends no request", func(t *testing.T) {
		f := newInstallFake(listingOf(verifiedRelease("0.1.0")))
		f.releases["llamacpp"] = llama
		in := strings.NewReader("n\n")
		var out, errOut bytes.Buffer
		code := runWith(t, installDeps(f, in), in, &out, &errOut, "install", "llamacpp", "0.11.0")
		wantExit(t, code, ExitOK, &out, &errOut)
		if len(f.posts) != 0 {
			t.Errorf("a no sent %d requests", len(f.posts))
		}
		wantContains(t, "the answer", out.String(), "Nothing was installed.")
		wantContains(t, "the question", errOut.String(), "Install llama.cpp 0.11.0? [y/N]")
	})
	t.Run("no terminal gives confirm_needed and no request", func(t *testing.T) {
		f := newInstallFake(listingOf(verifiedRelease("0.1.0")))
		f.releases["llamacpp"] = llama
		var out, errOut bytes.Buffer
		code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "llamacpp", "0.11.0")
		wantExit(t, code, ExitError, &out, &errOut)
		wantContains(t, "the refusal", errOut.String(), "[confirm_needed]", "Nothing was installed.")
		if len(f.posts) != 0 {
			t.Errorf("no terminal sent %d requests", len(f.posts))
		}
	})
	t.Run("yes sends the request", func(t *testing.T) {
		f := newInstallFake(listingOf(verifiedRelease("0.1.0")))
		f.releases["llamacpp"] = llama
		f.looks = []installLook{{jobs: []apitypes.EngineInstall{doneJob("0.11.0")}}}
		var out, errOut bytes.Buffer
		code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "llamacpp", "0.11.0", "--yes")
		wantExit(t, code, ExitOK, &out, &errOut)
		if len(f.posts) != 1 {
			t.Errorf("--yes sent %d requests, want 1", len(f.posts))
		}
	})
}

func TestInstallConfirmsOnlyWhenTheFactsNeedIt(t *testing.T) {
	t.Run("no facts, no confirm", func(t *testing.T) {
		f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
		f.looks = []installLook{{jobs: []apitypes.EngineInstall{doneJob("0.11.0")}}}
		var out, errOut bytes.Buffer
		wantExit(t, runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0"), ExitOK, &out, &errOut)
		if len(f.posts) != 1 || f.posts[0].Confirm || f.posts[0].Repository != "example/basalt" {
			t.Errorf("request = %+v, want no confirm and the repository of the list", f.posts)
		}
	})
	t.Run("facts need confirm", func(t *testing.T) {
		all := listingOf(verifiedRelease("0.11.0"))
		all.Install.NeedsConfirm = true
		all.Install.DownloadBytes = 120 << 20
		f := newInstallFake(all)
		f.looks = []installLook{{jobs: []apitypes.EngineInstall{doneJob("0.11.0")}}}
		var out, errOut bytes.Buffer
		wantExit(t, runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0", "--yes"), ExitOK, &out, &errOut)
		if len(f.posts) != 1 || !f.posts[0].Confirm {
			t.Errorf("request = %+v, want confirm set", f.posts)
		}
		wantContains(t, "the facts", errOut.String(), "Download: about 120 MB.")
	})
}

func TestInstallRefusesABlockedRelease(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*apitypes.EngineRelease)
		code   string
		engine string
	}{
		{"no archive", func(r *apitypes.EngineRelease) {
			r.Installable, r.Blocked = false, apitypes.EngineReleaseBlockedNoArchive
		}, apitypes.InstallFailureNoAsset, "basalt"},
		{"no checksum file", func(r *apitypes.EngineRelease) {
			r.Installable, r.Blocked = false, apitypes.EngineReleaseBlockedNoChecksum
		}, apitypes.InstallFailureChecksumMissing, "basalt"},
		{"empty checksum", func(r *apitypes.EngineRelease) { r.Checksum = "" }, apitypes.InstallFailureChecksumMissing, "basalt"},
		{"repository not accepted", func(r *apitypes.EngineRelease) {
			r.Verified, r.Checksum, r.Installable, r.Blocked = false, apitypes.EngineChecksumForge, false, apitypes.EngineReleaseBlockedNotAccepted
		}, apitypes.InstallFailureRepoNotAccepted, "llamacpp"},
		{"other block", func(r *apitypes.EngineRelease) { r.Installable = false }, codeEngineReleaseBlocked, "basalt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rel := verifiedRelease("0.11.0")
			c.mutate(&rel)
			f := newInstallFake(listingOf(rel))
			if c.engine == "llamacpp" {
				f.releases["llamacpp"] = f.releases["basalt"]
				all := f.releases["llamacpp"]
				all.Engine, all.Repository, all.Trust = "llamacpp", "ggml-org/llama.cpp", apitypes.EngineRepoNotAccepted
				f.releases["llamacpp"] = all
			}
			var out, errOut bytes.Buffer
			// --yes never accepts a repository, so the refusal holds with it too.
			code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", c.engine, "0.11.0", "--yes")
			wantExit(t, code, exitRefused, &out, &errOut)
			wantContains(t, "the refusal", errOut.String(), "["+c.code+"]")
			if len(f.posts) != 0 {
				t.Errorf("a blocked release sent %d requests", len(f.posts))
			}
		})
	}
}

func TestInstallNamesTheCommandThatAcceptsARepository(t *testing.T) {
	rel := verifiedRelease("0.11.0")
	rel.Verified, rel.Checksum, rel.Installable, rel.Blocked = false, apitypes.EngineChecksumForge, false, apitypes.EngineReleaseBlockedNotAccepted
	f := newInstallFake(listingOf(rel))
	f.releases["llamacpp"] = listingOf(rel)
	all := f.releases["llamacpp"]
	all.Engine, all.Repository = "llamacpp", "ggml-org/llama.cpp"
	f.releases["llamacpp"] = all
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "llamacpp", "0.11.0", "--yes")
	wantExit(t, code, exitRefused, &out, &errOut)
	wantContains(t, "the refusal", errOut.String(),
		"the repository ggml-org/llama.cpp is not accepted. [repository_not_accepted]",
		"spork config set engines.repos.llamacpp.accepted ggml-org/llama.cpp")
}

func TestInstallRefusesAVersionThatIsNotListed(t *testing.T) {
	f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.8.0", "--yes")
	wantExit(t, code, exitNotFound, &out, &errOut)
	wantContains(t, "the refusal", errOut.String(), "Spork found no release 0.8.0 of Basalt that it can install.")
	if len(f.posts) != 0 {
		t.Errorf("a release that is not listed sent %d requests", len(f.posts))
	}
}

// stepsAt returns the steps of one look: the release, the preflight and the
// download, each with its state.
func stepsAt(release, preflight, download apitypes.EngineInstallStep) []apitypes.EngineInstallStep {
	return []apitypes.EngineInstallStep{release, preflight, download}
}

func TestInstallShowsEachStepOnce(t *testing.T) {
	f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
	running := func(steps []apitypes.EngineInstallStep) apitypes.EngineInstall {
		job := installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallRunning)
		job.Steps = steps
		return job
	}
	release := func(state string) apitypes.EngineInstallStep {
		return apitypes.EngineInstallStep{Name: apitypes.EngineInstallStepRelease, State: state}
	}
	preflight := func(state string) apitypes.EngineInstallStep {
		return apitypes.EngineInstallStep{Name: apitypes.EngineInstallStepPreflight, State: state}
	}
	download := func(state string, done, total int64) apitypes.EngineInstallStep {
		return apitypes.EngineInstallStep{Name: apitypes.EngineInstallStepDownload, State: state, DoneBytes: done, TotalBytes: total}
	}
	// Each look skips steps that the look before it did not show.
	f.looks = []installLook{
		{jobs: []apitypes.EngineInstall{running(stepsAt(release(apitypes.EngineStepRunning), preflight(apitypes.EngineStepWaiting), download(apitypes.EngineStepWaiting, 0, 0)))}},
		{jobs: []apitypes.EngineInstall{running(stepsAt(release(apitypes.EngineStepDone), preflight(apitypes.EngineStepDone), download(apitypes.EngineStepRunning, 50, 100)))}},
		{jobs: []apitypes.EngineInstall{running(append(stepsAt(release(apitypes.EngineStepDone), preflight(apitypes.EngineStepDone), download(apitypes.EngineStepDone, 100, 100)),
			apitypes.EngineInstallStep{Name: apitypes.EngineInstallStepUnpack, State: apitypes.EngineStepSkipped, Note: "Not needed for this copy."}))}},
		{jobs: []apitypes.EngineInstall{doneJob("0.11.0")}},
	}
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0")
	wantExit(t, code, ExitOK, &out, &errOut)
	log := errOut.String()
	for _, line := range []string{
		"  done     Read and verify the release",
		"  done     Check the disk and the driver",
		"  done     Download the archive",
		"  skipped  Unpack and check the files: Not needed for this copy.",
	} {
		if n := strings.Count(log, line+"\n"); n != 1 {
			t.Errorf("line %q appears %d times, want once:\n%s", line, n, log)
		}
	}
}

func TestInstallProgressInALog(t *testing.T) {
	f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
	const total = 1000
	var looks []installLook
	for i := 0; i < 100; i++ {
		job := installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallRunning)
		job.Steps = stepsAt(
			apitypes.EngineInstallStep{Name: apitypes.EngineInstallStepRelease, State: apitypes.EngineStepDone},
			apitypes.EngineInstallStep{Name: apitypes.EngineInstallStepPreflight, State: apitypes.EngineStepDone},
			apitypes.EngineInstallStep{Name: apitypes.EngineInstallStepDownload, State: apitypes.EngineStepRunning, DoneBytes: int64(i * 10), TotalBytes: total})
		looks = append(looks, installLook{jobs: []apitypes.EngineInstall{job}})
	}
	looks = append(looks, installLook{jobs: []apitypes.EngineInstall{doneJob("0.11.0")}})
	f.looks = looks
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0")
	wantExit(t, code, ExitOK, &out, &errOut)
	if strings.Contains(errOut.String(), "\r") {
		t.Errorf("a log holds a rewrite of a line")
	}
	lines := 0
	for _, line := range strings.Split(errOut.String(), "\n") {
		if strings.Contains(line, "Download the archive") {
			lines++
		}
	}
	if lines == 0 || lines > 11 {
		t.Errorf("the download has %d lines in the log, want 1 to 11:\n%s", lines, errOut.String())
	}
}

func TestInstallEnds(t *testing.T) {
	running := installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallRunning)
	made := doneJob("0.11.0")
	made.MadeDefault, made.RunningOnPrevious = true, true
	notMade := doneJob("0.11.0")
	notMade.DefaultError = "The copy did not become the default."
	failed := installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallFailed)
	failed.FailedStep, failed.Code, failed.Message = apitypes.EngineInstallStepDownload, apitypes.InstallFailureHashMismatch, "The download does not match its checksum."
	failed.Detail = "the archive is 42 bytes\nthe hash is wrong\n"
	cancelled := installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallCancelled)
	cases := []struct {
		name        string
		looks       []installLook
		makeDefault bool
		wantCode    int
		wantOutcome string
		wantText    []string
	}{
		{"installed, not the default", []installLook{{jobs: []apitypes.EngineInstall{doneJob("0.11.0")}}}, false, ExitOK, outcomeInstalled,
			[]string{"Basalt 0.11.0 is installed.", "Make it the default with spork engines default basalt 0.11.0."}},
		{"installed and made the default", []installLook{{jobs: []apitypes.EngineInstall{made}}}, true, ExitOK, outcomeInstalled,
			[]string{"is installed, and it is the default now.", "keeps its engine until it is loaded again."}},
		{"default asked, not made", []installLook{{jobs: []apitypes.EngineInstall{notMade}}}, true, exitFailed, outcomeInstalled,
			[]string{"[engine_default_failed]", "The copy did not become the default."}},
		{"failed", []installLook{{jobs: []apitypes.EngineInstall{failed}}}, false, exitFailed, outcomeFailed,
			[]string{"was not installed. [hash_mismatch]", "Step: Download the archive", "the hash is wrong", "Spork removed what it had written."}},
		{"cancelled", []installLook{{jobs: []apitypes.EngineInstall{cancelled}}}, false, exitFailed, outcomeCancelled,
			[]string{"was cancelled. [cancelled]"}},
		{"daemon stopped", []installLook{{err: client.ErrNotRunning}}, false, exitNotRunning, outcomeDaemonStopped,
			[]string{"[not_running]"}},
		{"still running at the end of the wait", []installLook{{jobs: []apitypes.EngineInstall{running}}}, false, exitInterrupted, outcomeInterrupted,
			[]string{"[interrupted]", "spork engines cancel basalt"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
			f.looks = c.looks
			deps := installDeps(f, nil)
			if c.wantOutcome == outcomeInterrupted {
				deps.interrupts = func() (<-chan struct{}, func()) {
					ch := make(chan struct{}, 1)
					ch <- struct{}{}
					return ch, func() {}
				}
			}
			var out, errOut bytes.Buffer
			opts := installOptions{json: true, makeDefault: c.makeDefault}
			err := runEngineInstall(context.Background(), deps, "basalt", "0.11.0", opts, strings.NewReader(""), &out, &errOut)
			if got := exitCodeOf(err, &errOut); got != c.wantCode {
				t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", got, c.wantCode, out.String(), errOut.String())
			}
			wantContains(t, "the words", errOut.String()+out.String(), c.wantText...)
			var doc installOutput
			if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
				t.Fatalf("stdout is not one JSON document: %v\n%s", err, out.String())
			}
			if doc.Outcome != c.wantOutcome {
				t.Errorf("outcome = %q, want %q", doc.Outcome, c.wantOutcome)
			}
			if doc.Install == nil || doc.Install.Steps == nil {
				t.Errorf("the document has no install or a null list: %+v", doc.Install)
			}
		})
	}
}

func TestInstallInterruptCancelsNothing(t *testing.T) {
	f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
	f.looks = []installLook{{jobs: []apitypes.EngineInstall{installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallRunning)}}}
	deps := installDeps(f, nil)
	deps.interrupts = func() (<-chan struct{}, func()) {
		ch := make(chan struct{}, 1)
		ch <- struct{}{}
		return ch, func() {}
	}
	var out, errOut bytes.Buffer
	code := runWith(t, deps, strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0")
	wantExit(t, code, exitInterrupted, &out, &errOut)
	wantContains(t, "the text", errOut.String(), "Spork goes on installing Basalt 0.11.0", "spork engines cancel basalt")
	if len(f.deletes) != 0 {
		t.Errorf("a Ctrl+C sent %d cancels, want none", len(f.deletes))
	}
}

func TestInstallWaitsForARunningInstall(t *testing.T) {
	t.Run("the same version attaches", func(t *testing.T) {
		f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
		f.installs = map[string][]apitypes.EngineInstall{"basalt": {installJob("j-run", "basalt", "0.11.0", apitypes.EngineInstallRunning)}}
		ended := doneJob("0.11.0")
		ended.ID = "j-run"
		f.looks = []installLook{{jobs: []apitypes.EngineInstall{ended}}}
		var out, errOut bytes.Buffer
		code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0")
		wantExit(t, code, ExitOK, &out, &errOut)
		wantContains(t, "the notice", out.String()+errOut.String(), "An install of Basalt 0.11.0 runs already.")
		if len(f.posts) != 0 {
			t.Errorf("an attach sent %d requests, want none", len(f.posts))
		}
	})
	t.Run("another version is refused", func(t *testing.T) {
		f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
		f.installs = map[string][]apitypes.EngineInstall{"basalt": {installJob("j-run", "basalt", "0.11.0", apitypes.EngineInstallRunning)}}
		var out, errOut bytes.Buffer
		code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.12.0", "--yes")
		wantExit(t, code, exitRefused, &out, &errOut)
		wantContains(t, "the refusal", errOut.String(), "[engine_install_running]", "spork engines cancel basalt")
		if len(f.posts) != 0 {
			t.Errorf("a refused install sent %d requests", len(f.posts))
		}
	})
}

func TestInstallNoWaitStartsAndReturns(t *testing.T) {
	f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0", "--no-wait", "--json")
	wantExit(t, code, ExitOK, &out, &errOut)
	if f.installCalls != 1 {
		t.Errorf("reads of the installs = %d, want 1: the command must not wait", f.installCalls)
	}
	var doc installOutput
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out.String())
	}
	if doc.Outcome != outcomeStarted {
		t.Errorf("outcome = %q, want %q", doc.Outcome, outcomeStarted)
	}
}

func TestInstallNoAnswerToThePostSaysItMayHaveStarted(t *testing.T) {
	f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
	f.postErr = client.ErrNoAnswer
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0", "--yes")
	wantExit(t, code, exitNoAnswer, &out, &errOut)
	wantContains(t, "the message", errOut.String(), "The install may have started. See spork engines list.")
}

func TestEnginesCancel(t *testing.T) {
	t.Run("none runs", func(t *testing.T) {
		f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
		f.installs = map[string][]apitypes.EngineInstall{"basalt": {doneJob("0.11.0")}}
		var out, errOut bytes.Buffer
		code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "cancel", "basalt")
		wantExit(t, code, exitNotFound, &out, &errOut)
		wantContains(t, "the refusal", errOut.String(), "No install of Basalt runs. [engine_install_not_found]")
		if len(f.deletes) != 0 {
			t.Errorf("a cancel with nothing running sent %d requests", len(f.deletes))
		}
	})
	t.Run("one runs", func(t *testing.T) {
		f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
		f.installs = map[string][]apitypes.EngineInstall{"basalt": {installJob("j-run", "basalt", "0.11.0", apitypes.EngineInstallRunning)}}
		var out, errOut bytes.Buffer
		code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "cancel", "basalt")
		wantExit(t, code, ExitOK, &out, &errOut)
		if len(f.deletes) != 1 || f.deletes[0] != "j-run" {
			t.Errorf("cancels = %v, want one for j-run", f.deletes)
		}
		wantContains(t, "the answer", out.String(), "Cancelled the install of Basalt 0.11.0.")
	})
}

func TestInstallRefusesAnInstalledVersion(t *testing.T) {
	rel := verifiedRelease("0.10.0")
	rel.Installed = true
	all := listingOf(rel)
	all.DefaultVersion = "0.9.0"
	f := newInstallFake(all)
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.10.0", "--yes")
	wantExit(t, code, exitRefused, &out, &errOut)
	wantContains(t, "the refusal", errOut.String(),
		"Basalt 0.10.0 is installed already. Make it the default with spork engines default basalt 0.10.0. [engine_version_installed]")
	if len(f.posts) != 0 {
		t.Errorf("an installed version sent %d requests", len(f.posts))
	}
}

func TestInstallVersionThatIsEmptyAfterItsPrefixSendsNothing(t *testing.T) {
	cases := []struct {
		arg      string
		wantCode int
	}{
		{"v", exitNotFound},
		{"v ", exitNotFound},
		{"  ", ExitUsage},
	}
	for _, c := range cases {
		t.Run(strings.TrimSpace(c.arg)+"|"+c.arg, func(t *testing.T) {
			f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
			var out, errOut bytes.Buffer
			code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", c.arg, "--yes")
			wantExit(t, code, c.wantCode, &out, &errOut)
			if len(f.posts) != 0 {
				t.Errorf("VERSION %q sent %d requests, want none", c.arg, len(f.posts))
			}
		})
	}
	t.Run("the message names the argument as typed", func(t *testing.T) {
		f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
		var out, errOut bytes.Buffer
		runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "v", "--yes")
		wantContains(t, "the refusal", errOut.String(), "Spork found no release v of Basalt that it can install. [engine_release_not_found]")
	})
}

func TestInstallOfTheDefaultWithoutVersionSaysOnlyWhatItIs(t *testing.T) {
	rel := verifiedRelease("0.11.0")
	rel.Installed = true
	all := listingOf(rel)
	all.DefaultVersion = "0.11.0"
	f := newInstallFake(all)
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "--yes")
	wantExit(t, code, exitRefused, &out, &errOut)
	wantContains(t, "the refusal", errOut.String(), "Basalt 0.11.0 is installed, and it is the default. [engine_version_installed]")
	if strings.Contains(errOut.String(), "Make it the default") {
		t.Errorf("the default copy is told to be made the default:\n%s", errOut.String())
	}
	if len(f.posts) != 0 {
		t.Errorf("an installed default sent %d requests", len(f.posts))
	}
}

func TestInstallReadErrorDuringTheWaitSaysTheStateIsNotKnown(t *testing.T) {
	f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
	f.looks = []installLook{{err: errors.New("the connection broke")}}
	var out, errOut bytes.Buffer
	err := runEngineInstall(context.Background(), installDeps(f, nil), "basalt", "0.11.0",
		installOptions{json: true}, strings.NewReader(""), &out, &errOut)
	if got := exitCodeOf(err, &errOut); got != ExitError {
		t.Fatalf("exit code = %d, want %d\nstderr:\n%s", got, ExitError, errOut.String())
	}
	wantContains(t, "the message", errOut.String(),
		"The state of the install is not known. See it with spork engines list.")
	var doc installOutput
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out.String())
	}
	if doc.Outcome != outcomeUnknown {
		t.Errorf("outcome = %q, want %q", doc.Outcome, outcomeUnknown)
	}
}

func TestInstallRepositoryChangedIsRefusedWithItsMessage(t *testing.T) {
	f := newInstallFake(listingOf(verifiedRelease("0.11.0")))
	f.postErr = &client.Error{Status: 409, Code: apitypes.CodeEngineRepositoryChanged, Message: "The page is out of date."}
	var out, errOut bytes.Buffer
	code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0", "--yes")
	wantExit(t, code, exitRefused, &out, &errOut)
	wantContains(t, "the refusal", errOut.String(),
		"The repository of Basalt changed while the command ran. Run the command again. [repository_changed]")
	if strings.Contains(errOut.String(), "page") {
		t.Errorf("the message of the daemon, which speaks of a page, is shown:\n%s", errOut.String())
	}
}

// TestInstallPrintsNoControlCharacter puts an escape character into each text
// that the daemon or the publisher sends. Each text must reach the person as an
// escape, on standard output or standard error, and never as the character.
func TestInstallPrintsNoControlCharacter(t *testing.T) {
	const esc = "\x1b[2J"
	t.Run("a notice and a failed job", func(t *testing.T) {
		all := listingOf(verifiedRelease("0.11.0"))
		all.Repository = "example/basalt" + esc
		all.Install = apitypes.EngineInstallFacts{NeedsConfirm: true, Hosts: []string{"downloads.example.invalid" + esc}}
		f := newInstallFake(all)

		running := installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallRunning)
		running.Warnings = []string{"the driver is old" + esc}
		running.Steps = []apitypes.EngineInstallStep{
			{Name: apitypes.EngineInstallStepRelease, State: apitypes.EngineStepDone},
			{Name: apitypes.EngineInstallStepPreflight, State: apitypes.EngineStepSkipped, Note: "not needed" + esc},
			{Name: apitypes.EngineInstallStepDownload, State: apitypes.EngineStepRunning, DoneBytes: 50, TotalBytes: 100},
		}
		failed := installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallFailed)
		failed.FailedStep = apitypes.EngineInstallStepDownload
		failed.Code = "hash_mismatch" + esc
		failed.Message = "the archive is bad" + esc
		failed.Detail = "the last line" + esc + "\n"
		f.looks = []installLook{{jobs: []apitypes.EngineInstall{running}}, {jobs: []apitypes.EngineInstall{failed}}}

		var out, errOut bytes.Buffer
		code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "basalt", "0.11.0", "--yes")
		wantExit(t, code, exitFailed, &out, &errOut)
		assertNoControlText(t, out.String())
		assertNoControlText(t, errOut.String())
		wantContains(t, "the output", out.String()+errOut.String(),
			`downloads.example.invalid\u001b[2J`, `example/basalt\u001b[2J`, `not needed\u001b[2J`,
			`the driver is old\u001b[2J`, `the archive is bad\u001b[2J`, `the last line\u001b[2J`, `hash_mismatch\u001b[2J`)
	})
	t.Run("the refusal for a repository that is not accepted", func(t *testing.T) {
		rel := verifiedRelease("0.11.0")
		rel.Verified, rel.Checksum, rel.Installable, rel.Blocked = false, apitypes.EngineChecksumForge, false, apitypes.EngineReleaseBlockedNotAccepted
		all := listingOf(rel)
		all.Engine, all.Repository = "llamacpp", "ggml-org/llama.cpp"+esc
		f := newInstallFake(all)
		f.releases["llamacpp"] = all
		var out, errOut bytes.Buffer
		code := runWith(t, installDeps(f, nil), strings.NewReader(""), &out, &errOut, "install", "llamacpp", "0.11.0", "--yes")
		wantExit(t, code, exitRefused, &out, &errOut)
		assertNoControlText(t, errOut.String())
		wantContains(t, "the refusal", errOut.String(), `ggml-org/llama.cpp\u001b[2J`)
	})
}

// TestInstallCompletesTheVersions checks that the second word of spork engines
// install offers the versions that Spork can install and has no copy of, and
// that the completion never asks the publisher (D1635).
func TestInstallCompletesTheVersions(t *testing.T) {
	directive := cobra.ShellCompDirectiveNoFileComp
	complete := func(f *fakeEngines, args ...string) ([]string, cobra.ShellCompDirective) {
		cmd := newEnginesInstallCmd(fakeEnginesDeps(f))
		return cmd.ValidArgsFunction(cmd, args, "")
	}

	t.Run("the versions that can be installed", func(t *testing.T) {
		f := &fakeEngines{engines: inventedEngines(), releases: map[string]apitypes.EngineReleases{"basalt": fixedReleases()}}
		entries, got := complete(f, "basalt")
		if got != directive {
			t.Errorf("directive = %d, want %d", got, directive)
		}
		if strings.Join(entries, "|") != "0.11.0" {
			t.Errorf("entries = %q, want only 0.11.0", entries)
		}
		for _, refresh := range f.refreshes {
			if refresh {
				t.Errorf("the completion asked the publisher: refreshes = %v", f.refreshes)
				break
			}
		}
	})
	t.Run("nothing for a third word, an unknown engine, or no daemon", func(t *testing.T) {
		f := &fakeEngines{engines: inventedEngines(), releases: map[string]apitypes.EngineReleases{"basalt": fixedReleases()}}
		if entries, _ := complete(f, "basalt", "0.11.0"); len(entries) != 0 {
			t.Errorf("entries for a third word = %q", entries)
		}
		if entries, _ := complete(f, "nope"); len(entries) != 0 {
			t.Errorf("entries for an unknown engine = %q", entries)
		}
		deps := fakeEnginesDeps(f)
		deps.api = func(config.Layout) (enginesAPI, error) { return nil, client.ErrNotRunning }
		cmd := newEnginesInstallCmd(deps)
		if entries, _ := cmd.ValidArgsFunction(cmd, []string{"basalt"}, ""); len(entries) != 0 {
			t.Errorf("entries without a daemon = %q", entries)
		}
	})
	t.Run("the engine IDs for the first word", func(t *testing.T) {
		f := &fakeEngines{engines: inventedEngines()}
		entries, _ := complete(f)
		if strings.Join(entries, "|") != "basalt\tBasalt|llamacpp\tllama.cpp|vllm\tvLLM" {
			t.Errorf("entries = %q, want the engine IDs", entries)
		}
	})
}

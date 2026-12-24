package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// updateFake is the daemon of the update tests. It keeps the copies that the
// command makes the default, in the order of the requests.
type updateFake struct {
	*installFake
	defaults []string
}

// SetDefaultEngineCopy keeps the ID of the copy that the command makes the default.
func (f *updateFake) SetDefaultEngineCopy(_ context.Context, _, copyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.defaults = append(f.defaults, copyID)
	return nil
}

// updateDeps returns the dependencies of the update command with the fake as the
// daemon. tty is the one reader that is a terminal, or nil when none is.
func updateDeps(f *updateFake, tty io.Reader) *enginesDeps {
	d := installDeps(f.installFake, tty)
	d.api = func(config.Layout) (enginesAPI, error) { return f, nil }
	return d
}

// newUpdateFake returns the daemon of the update tests with the copies of
// Basalt that the copies argument names, and the releases of Basalt. A nil
// copies argument keeps the copies of the fixtures.
func newUpdateFake(all apitypes.EngineReleases, copies []apitypes.EngineInstallation) *updateFake {
	f := &updateFake{installFake: newInstallFake(all)}
	engines := inventedEngines()
	if copies != nil {
		engines[0].Installations = copies
	}
	f.engines = engines
	return f
}

// copyOf returns an invented copy of Basalt in the folder of its version.
func copyOf(id, version string, adopted, isDefault bool, health string) apitypes.EngineInstallation {
	return apitypes.EngineInstallation{ID: id, Folder: "/engines/basalt/" + version, Version: version,
		Adopted: adopted, Default: isDefault, Health: health}
}

// installedRelease is a release that Spork has a copy of. newer says whether it
// is newer than the default copy, as the daemon computes it.
func installedRelease(version string, newer bool) apitypes.EngineRelease {
	rel := verifiedRelease(version)
	rel.Installed, rel.Newer = true, newer
	return rel
}

// TestUpdateDecidesByTheNewestRelease runs each case of the update command and
// checks its exit code, the requests that change a copy, and the default that
// the command sets.
func TestUpdateDecidesByTheNewestRelease(t *testing.T) {
	ok := apitypes.EngineHealthOK
	tests := []struct {
		name            string
		all             func() apitypes.EngineReleases
		copies          []apitypes.EngineInstallation
		wantExit        int
		wantCode        string
		wantPosts       int
		wantMakeDefault bool
		wantDefaults    []string
		wantOut         string
	}{
		{
			name: "no newest release",
			all: func() apitypes.EngineReleases {
				a := listingOf()
				a.Latest = ""
				return a
			},
			wantExit: exitNotFound, wantCode: apitypes.CodeEngineReleaseNotFound,
		},
		{
			name: "the newest release is installed and is the default",
			all: func() apitypes.EngineReleases {
				a := listingOf(installedRelease("0.11.0", false))
				a.DefaultVersion = "0.11.0"
				return a
			},
			copies:   []apitypes.EngineInstallation{copyOf("c-2b3c4d", "0.11.0", false, true, ok)},
			wantExit: ExitOK, wantOut: "Basalt 0.11.0 is the newest release, and it is the default.",
		},
		{
			name: "the newest release is installed and is not the default",
			all: func() apitypes.EngineReleases {
				return listingOf(installedRelease("0.11.0", true))
			},
			copies: []apitypes.EngineInstallation{
				copyOf("c-1a2b3c", "0.10.0", false, true, ok),
				copyOf("c-2b3c4d", "0.11.0", false, false, ok),
			},
			wantExit: ExitOK, wantDefaults: []string{"c-2b3c4d"},
			wantOut: "Basalt 0.11.0 was installed already. It is the default now.",
		},
		{
			name: "two copies of the newest release: the one that Spork installed",
			all: func() apitypes.EngineReleases {
				return listingOf(installedRelease("0.11.0", true))
			},
			copies: []apitypes.EngineInstallation{
				copyOf("c-1a2b3c", "0.10.0", false, true, ok),
				copyOf("c-2b3c4d", "0.11.0", true, false, ok),
				copyOf("c-3c4d5e", "0.11.0", false, false, ok),
			},
			wantExit: ExitOK, wantDefaults: []string{"c-3c4d5e"},
			wantOut: "It is the default now.",
		},
		{
			name: "two copies of the newest release that Spork did not install",
			all: func() apitypes.EngineReleases {
				return listingOf(installedRelease("0.11.0", true))
			},
			copies: []apitypes.EngineInstallation{
				copyOf("c-1a2b3c", "0.10.0", false, true, ok),
				copyOf("c-2b3c4d", "0.11.0", true, false, ok),
				copyOf("c-3c4d5e", "0.11.0", true, false, ok),
			},
			wantExit: exitNotFound, wantCode: codeEngineCopyAmbiguous,
		},
		{
			name: "the copy of the newest release cannot run",
			all: func() apitypes.EngineReleases {
				return listingOf(installedRelease("0.11.0", true))
			},
			copies: []apitypes.EngineInstallation{
				copyOf("c-1a2b3c", "0.10.0", false, true, ok),
				copyOf("c-2b3c4d", "0.11.0", false, false, apitypes.EngineHealthBroken),
			},
			wantExit: exitRefused, wantCode: apitypes.CodeEngineCopyBroken,
			wantOut: "spork engines rm basalt 0.11.0",
		},
		{
			name: "the default copy is the newest release and cannot run",
			all: func() apitypes.EngineReleases {
				a := listingOf(installedRelease("0.11.0", false))
				a.DefaultVersion = "0.11.0"
				return a
			},
			copies:   []apitypes.EngineInstallation{copyOf("c-2b3c4d", "0.11.0", false, true, apitypes.EngineHealthBroken)},
			wantExit: exitRefused, wantCode: apitypes.CodeEngineCopyBroken,
			wantOut: "spork engines rm basalt 0.11.0, then run spork engines update basalt",
		},
		{
			name: "the newest release is installed and is older than the default copy",
			all: func() apitypes.EngineReleases {
				a := listingOf(installedRelease("0.11.0", false))
				a.DefaultVersion = "0.12.0"
				return a
			},
			copies: []apitypes.EngineInstallation{
				copyOf("c-1a2b3c", "0.12.0", false, true, ok),
				copyOf("c-2b3c4d", "0.11.0", false, false, ok),
			},
			wantExit: ExitOK, wantOut: "The default copy is 0.12.0, and the newest release is 0.11.0. Nothing was changed.",
		},
		{
			name: "the newest release is installed and is older than a pre-release default",
			all: func() apitypes.EngineReleases {
				a := listingOf(installedRelease("0.11.0", false))
				a.DefaultVersion = "0.12.0-rc1"
				return a
			},
			copies: []apitypes.EngineInstallation{
				copyOf("c-1a2b3c", "0.12.0-rc1", false, true, ok),
				copyOf("c-2b3c4d", "0.11.0", false, false, ok),
			},
			wantExit: ExitOK, wantOut: "The default copy is 0.12.0-rc1, and the newest release is 0.11.0. Nothing was changed.",
		},
		{
			name: "the newest release is installed and an added copy newer than it is the default",
			all: func() apitypes.EngineReleases {
				a := listingOf(installedRelease("0.11.0", false))
				a.DefaultVersion = "0.12.0"
				return a
			},
			copies: []apitypes.EngineInstallation{
				copyOf("c-1a2b3c", "0.12.0", true, true, ok),
				copyOf("c-2b3c4d", "0.11.0", false, false, ok),
			},
			wantExit: ExitOK, wantOut: "The default copy is 0.12.0, and the newest release is 0.11.0. Nothing was changed.",
		},
		{
			name: "the newest release is installed and the default copy cannot be compared",
			all: func() apitypes.EngineReleases {
				a := listingOf(installedRelease("0.11.0", false))
				a.DefaultComparable = false
				return a
			},
			copies: []apitypes.EngineInstallation{
				copyOf("c-1a2b3c", "0.10.0", false, true, ok),
				copyOf("c-2b3c4d", "0.11.0", false, false, ok),
			},
			wantExit: exitRefused, wantCode: codeEngineNotComparable,
			wantOut: "spork engines default basalt 0.11.0",
		},
		{
			name: "the newest release is installed under another version text than its tag",
			all: func() apitypes.EngineReleases {
				a := listingOf(installedRelease("2.5.0", true))
				a.DefaultVersion = "0.10.0"
				a.Latest = "2.5.0"
				return a
			},
			copies: []apitypes.EngineInstallation{
				copyOf("c-1a2b3c", "0.10.0", false, true, ok),
				{ID: "c-5e6f7a", Folder: "/engines/basalt/2.5.0", Version: "2.5.0-a1b2c3d4", Health: ok},
			},
			wantExit: ExitOK, wantDefaults: []string{"c-5e6f7a"},
			wantOut: "Basalt 2.5.0 was installed already. It is the default now.",
		},
		{
			name: "the newest release is the default under another version text than its tag",
			all: func() apitypes.EngineReleases {
				a := listingOf(installedRelease("2.5.0", false))
				a.DefaultVersion = "2.5.0-a1b2c3d4"
				a.Latest = "2.5.0"
				return a
			},
			copies: []apitypes.EngineInstallation{
				{ID: "c-5e6f7a", Folder: "/engines/basalt/2.5.0", Version: "2.5.0-a1b2c3d4", Default: true, Health: ok},
			},
			wantExit: ExitOK, wantOut: "Basalt 2.5.0 is the newest release, and it is the default.",
		},
		{
			name: "no default copy: the newest release is installed with make_default",
			all: func() apitypes.EngineReleases {
				a := listingOf(verifiedRelease("0.11.0"))
				a.DefaultVersion = ""
				a.DefaultComparable = false
				return a
			},
			copies:   nil,
			wantExit: ExitOK, wantPosts: 1, wantMakeDefault: true,
		},
		{
			name: "the newest release cannot be compared with the default copy",
			all: func() apitypes.EngineReleases {
				a := listingOf(verifiedRelease("0.11.0"))
				a.DefaultComparable = false
				return a
			},
			wantExit: exitRefused, wantCode: codeEngineNotComparable,
			wantOut: "spork engines install basalt",
		},
		{
			name: "the newest release is not newer than the default copy",
			all: func() apitypes.EngineReleases {
				rel := verifiedRelease("0.11.0")
				rel.Newer = false
				a := listingOf(rel)
				a.DefaultVersion = "0.12.0"
				return a
			},
			wantExit: ExitOK, wantOut: "The default copy is 0.12.0, and the newest release is 0.11.0. Nothing was changed.",
		},
		{
			name: "a newer release is installed with make_default",
			all: func() apitypes.EngineReleases {
				return listingOf(verifiedRelease("0.11.0"))
			},
			wantExit: ExitOK, wantPosts: 1, wantMakeDefault: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUpdateFake(tt.all(), tt.copies)
			f.looks = []installLook{{jobs: []apitypes.EngineInstall{doneJob("0.11.0")}}}
			var out, errOut bytes.Buffer
			code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut,
				"update", "basalt", "--yes", "--no-wait")
			if code != tt.wantExit {
				t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", code, tt.wantExit, out.String(), errOut.String())
			}
			if tt.wantCode != "" && !strings.Contains(errOut.String(), "["+tt.wantCode+"]") {
				t.Errorf("stderr has no code %q:\n%s", tt.wantCode, errOut.String())
			}
			if len(f.posts) != tt.wantPosts {
				t.Fatalf("requests to start an install = %d, want %d", len(f.posts), tt.wantPosts)
			}
			if tt.wantPosts == 1 && f.posts[0].MakeDefault != tt.wantMakeDefault {
				t.Errorf("make_default = %v, want %v", f.posts[0].MakeDefault, tt.wantMakeDefault)
			}
			if strings.Join(f.defaults, ",") != strings.Join(tt.wantDefaults, ",") {
				t.Errorf("defaults set = %v, want %v", f.defaults, tt.wantDefaults)
			}
			if tt.wantOut != "" && !strings.Contains(out.String()+errOut.String(), tt.wantOut) {
				t.Errorf("output has no %q:\nstdout:\n%s\nstderr:\n%s", tt.wantOut, out.String(), errOut.String())
			}
			if len(f.refreshes) == 0 || !f.refreshes[len(f.refreshes)-1] {
				t.Errorf("update read the releases without a refresh: %v", f.refreshes)
			}
		})
	}
}

// TestUpdateAsksForAnUnverifiedRelease proves that update asks as install does:
// a no sends no request, no terminal refuses, and --yes sends one.
func TestUpdateAsksForAnUnverifiedRelease(t *testing.T) {
	unverified := func() apitypes.EngineReleases {
		rel := verifiedRelease("0.11.0")
		rel.Verified = false
		return listingOf(rel)
	}
	t.Run("a no sends no request", func(t *testing.T) {
		f := newUpdateFake(unverified(), nil)
		var out, errOut bytes.Buffer
		in := strings.NewReader("n\n")
		code := runWith(t, updateDeps(f, in), in, &out, &errOut, "update", "basalt")
		wantExit(t, code, ExitOK, &out, &errOut)
		if len(f.posts) != 0 {
			t.Errorf("a no sent %d requests", len(f.posts))
		}
		wantContains(t, "the question", errOut.String(), "Install Basalt 0.11.0? [y/N]")
	})
	t.Run("no terminal sends no request", func(t *testing.T) {
		f := newUpdateFake(unverified(), nil)
		var out, errOut bytes.Buffer
		code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt")
		wantExit(t, code, ExitError, &out, &errOut)
		if !strings.Contains(errOut.String(), "[confirm_needed]") {
			t.Errorf("no terminal did not say confirm_needed:\n%s", errOut.String())
		}
		if len(f.posts) != 0 {
			t.Errorf("no terminal sent %d requests", len(f.posts))
		}
	})
	t.Run("--yes sends the request with make_default", func(t *testing.T) {
		f := newUpdateFake(unverified(), nil)
		var out, errOut bytes.Buffer
		code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--yes", "--no-wait")
		wantExit(t, code, ExitOK, &out, &errOut)
		if len(f.posts) != 1 || !f.posts[0].MakeDefault {
			t.Fatalf("requests = %+v, want one with make_default", f.posts)
		}
	})
}

// TestUpdateConfirmsOnlyWhenTheFactsNeedIt proves that confirm is sent as true
// only for an engine whose facts need a confirmation, and that the repository
// of the list is sent.
func TestUpdateConfirmsOnlyWhenTheFactsNeedIt(t *testing.T) {
	all := listingOf(verifiedRelease("0.11.0"))
	all.Install.NeedsConfirm = true
	f := newUpdateFake(all, nil)
	var out, errOut bytes.Buffer
	code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--yes", "--no-wait")
	wantExit(t, code, ExitOK, &out, &errOut)
	if len(f.posts) != 1 {
		t.Fatalf("requests = %d, want 1", len(f.posts))
	}
	if !f.posts[0].Confirm || f.posts[0].Repository != "example/basalt" {
		t.Errorf("request = %+v, want confirm and the repository of the list", f.posts[0])
	}
}

// TestUpdateRefusesARunningInstallThatDoesNotMakeTheDefault proves that update
// attaches only to an install that makes the default too.
func TestUpdateRefusesARunningInstallThatDoesNotMakeTheDefault(t *testing.T) {
	f := newUpdateFake(listingOf(verifiedRelease("0.11.0")), nil)
	f.installs = map[string][]apitypes.EngineInstall{
		"basalt": {installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallRunning)},
	}
	var out, errOut bytes.Buffer
	code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--yes")
	wantExit(t, code, exitRefused, &out, &errOut)
	wantContains(t, "the refusal", errOut.String(), "[engine_install_running]")
	if len(f.posts) != 0 {
		t.Errorf("a refused update sent %d requests", len(f.posts))
	}
}

// TestUpdateJSONNamesTheOutcome proves that --json prints one document on
// standard output for an outcome without a job, with a null install.
func TestUpdateJSONNamesTheOutcome(t *testing.T) {
	ok := apitypes.EngineHealthOK
	f := newUpdateFake(listingOf(installedRelease("0.11.0", true)), []apitypes.EngineInstallation{
		copyOf("c-1a2b3c", "0.10.0", false, true, ok),
		copyOf("c-2b3c4d", "0.11.0", false, false, ok),
	})
	var out, errOut bytes.Buffer
	code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--json")
	wantExit(t, code, ExitOK, &out, &errOut)
	var doc map[string]any
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("standard output is not one JSON document: %v\n%s", err, out.String())
	}
	if doc["outcome"] != outcomeDefaultChanged || doc["version"] != "0.11.0" {
		t.Errorf("document = %v, want outcome %q and version 0.11.0", doc, outcomeDefaultChanged)
	}
	if v, present := doc["install"]; !present || v != nil {
		t.Errorf("install = %v, want null", v)
	}
	if strings.Contains(out.String(), "It is the default now.") || !strings.Contains(errOut.String(), "It is the default now.") {
		t.Errorf("the words did not go to standard error:\nstdout:\n%s\nstderr:\n%s", out.String(), errOut.String())
	}
}

// TestUpdateRefusesAnUnknownEngine proves that an unknown engine ends with 5 and
// sends nothing.
func TestUpdateRefusesAnUnknownEngine(t *testing.T) {
	f := newUpdateFake(listingOf(verifiedRelease("0.11.0")), nil)
	var out, errOut bytes.Buffer
	code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "nosuch", "--yes")
	wantExit(t, code, exitNotFound, &out, &errOut)
	if len(f.posts) != 0 || len(f.defaults) != 0 {
		t.Errorf("an unknown engine sent requests: posts %d, defaults %v", len(f.posts), f.defaults)
	}
}

// TestUpdateSaysWhenTheReleasesCouldNotBeRefreshed proves that a failed check
// is said on standard error, and that update acts on the list of the last check.
func TestUpdateSaysWhenTheReleasesCouldNotBeRefreshed(t *testing.T) {
	all := listingOf(verifiedRelease("0.11.0"))
	all.CheckError = "Spork could not check just now, so this is the list of the last check: no network."
	f := newUpdateFake(all, nil)
	var out, errOut bytes.Buffer
	code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--yes", "--no-wait")
	wantExit(t, code, ExitOK, &out, &errOut)
	wantContains(t, "stderr", errOut.String(),
		"Spork could not refresh the releases of Basalt. It acts on the list of the last check.",
		"no network.")
	if len(f.posts) != 1 {
		t.Errorf("update of the list of the last check sent %d requests, want 1", len(f.posts))
	}
}

// TestUpdateEndsWhenTheInstallEnds proves that a wait that reaches the end of the
// install prints the end, with its exit code.
func TestUpdateEndsWhenTheInstallEnds(t *testing.T) {
	f := newUpdateFake(listingOf(verifiedRelease("0.11.0")), nil)
	job := doneJob("0.11.0")
	job.MadeDefault = true
	f.looks = []installLook{{jobs: []apitypes.EngineInstall{job}}}
	var out, errOut bytes.Buffer
	code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--yes")
	wantExit(t, code, ExitOK, &out, &errOut)
	wantContains(t, "stdout", out.String(), "Basalt 0.11.0 is installed, and it is the default now.")
	if len(f.posts) != 1 || !f.posts[0].MakeDefault {
		t.Errorf("requests = %+v, want one with make_default", f.posts)
	}
}

// TestUpdateInterruptCancelsNothing proves that Ctrl+C ends the wait only: exit
// 130, no DELETE, and the text names spork engines cancel.
func TestUpdateInterruptCancelsNothing(t *testing.T) {
	f := newUpdateFake(listingOf(verifiedRelease("0.11.0")), nil)
	f.looks = []installLook{{jobs: []apitypes.EngineInstall{installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallRunning)}}}
	deps := updateDeps(f, nil)
	interrupt := make(chan struct{})
	close(interrupt)
	deps.interrupts = func() (<-chan struct{}, func()) { return interrupt, func() {} }
	var out, errOut bytes.Buffer
	code := runWith(t, deps, strings.NewReader(""), &out, &errOut, "update", "basalt", "--yes")
	wantExit(t, code, exitInterrupted, &out, &errOut)
	if len(f.deletes) != 0 {
		t.Errorf("Ctrl+C sent %d DELETE requests", len(f.deletes))
	}
	wantContains(t, "stderr", errOut.String(), "spork engines cancel basalt")
}

// TestUpdatePrintsNoControlCharacter proves that a version or a folder with a
// control character reaches the output without it.
func TestUpdatePrintsNoControlCharacter(t *testing.T) {
	ok := apitypes.EngineHealthOK
	t.Run("the version of the release and of the copy", func(t *testing.T) {
		version := "2.5.0\x1b[2J"
		all := listingOf(installedRelease(version, true))
		all.DefaultVersion = "0.10.0"
		all.Latest = version
		f := newUpdateFake(all, []apitypes.EngineInstallation{
			copyOf("c-1a2b3c", "0.10.0", false, true, ok),
			{ID: "c-5e6f7a", Folder: "/engines/basalt/2.5.0", Version: version, Health: ok},
		})
		var out, errOut bytes.Buffer
		code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--yes")
		wantExit(t, code, ExitOK, &out, &errOut)
		assertNoControlText(t, out.String())
		assertNoControlText(t, errOut.String())
	})
	t.Run("the folder of two copies", func(t *testing.T) {
		folder := "/engines/basalt/2.5.0\x07"
		all := listingOf(installedRelease("2.5.0", true))
		all.DefaultVersion = "0.10.0"
		all.Latest = "2.5.0"
		f := newUpdateFake(all, []apitypes.EngineInstallation{
			copyOf("c-1a2b3c", "0.10.0", false, true, ok),
			{ID: "c-5e6f7a", Folder: folder, Version: "2.5.0", Adopted: true, Health: ok},
			{ID: "c-6f7a8b", Folder: folder, Version: "2.5.0", Adopted: true, Health: ok},
		})
		var out, errOut bytes.Buffer
		code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--yes")
		wantExit(t, code, exitNotFound, &out, &errOut)
		assertNoControlText(t, errOut.String())
	})
}

// TestUpdateSaysWhenItJoinsAnOlderInstall proves that update, when it joins an
// install of another version than the newest release that Spork knows, says
// so on standard error and sends no request (D1635).
func TestUpdateSaysWhenItJoinsAnOlderInstall(t *testing.T) {
	tests := []struct {
		name, latest string
		wantLine     bool
	}{
		{name: "a newer release is known", latest: "0.12.0", wantLine: true},
		{name: "the install is of the newest release", latest: "0.11.0", wantLine: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			all := listingOf(verifiedRelease("0.11.0"))
			all.Latest = tt.latest
			f := newUpdateFake(all, nil)
			job := installJob("j-0a1b2c3d4e5f", "basalt", "0.11.0", apitypes.EngineInstallRunning)
			job.MakeDefault = true
			f.installs = map[string][]apitypes.EngineInstall{"basalt": {job}}
			var out, errOut bytes.Buffer
			code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--no-wait")
			wantExit(t, code, ExitOK, &out, &errOut)
			want := "The newest release that Spork knows is 0.12.0. After this install, run spork engines update basalt again."
			if got := strings.Contains(errOut.String(), want); got != tt.wantLine {
				t.Errorf("stderr holds the line = %v, want %v:\n%s", got, tt.wantLine, errOut.String())
			}
			if len(f.posts) != 0 {
				t.Errorf("joining an install sent %d requests", len(f.posts))
			}
		})
	}
}

// TestUpdateSaysNothingForAJoinedPrerelease proves that update does not say a
// newest release is known when the install it joins is a pre-release that the
// list of the newest releases skips.
func TestUpdateSaysNothingForAJoinedPrerelease(t *testing.T) {
	all := listingOf(verifiedRelease("0.11.0"), apitypes.EngineRelease{Version: "0.12.0-rc.1", Prerelease: true, Installable: true})
	all.Latest = "0.11.0"
	f := newUpdateFake(all, nil)
	job := installJob("j-0a1b2c3d4e5f", "basalt", "0.12.0-rc.1", apitypes.EngineInstallRunning)
	job.MakeDefault = true
	f.installs = map[string][]apitypes.EngineInstall{"basalt": {job}}
	var out, errOut bytes.Buffer
	code := runWith(t, updateDeps(f, nil), strings.NewReader(""), &out, &errOut, "update", "basalt", "--no-wait")
	wantExit(t, code, ExitOK, &out, &errOut)
	if strings.Contains(errOut.String(), "The newest release that Spork knows") {
		t.Errorf("stderr names a newest release for a pre-release install:\n%s", errOut.String())
	}
}

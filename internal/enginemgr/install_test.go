package enginemgr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/store"
	"github.com/bambash/spork/internal/winsys"
)

// envValue returns the value of key in env, and whether env holds it.
func envValue(env []string, key string) (string, bool) {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// hasEnvPrefix reports whether an entry of env starts with prefix.
func hasEnvPrefix(env []string, prefix string) bool {
	return slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, prefix) })
}

// publishEdited serves the test manifest after the edit, signed with the
// comment.
func (fx *fixture) publishEdited(edit func(m map[string]any), comment string, signer testSigner) {
	fx.t.Helper()
	m := fx.manifest()
	edit(m)
	fx.publish(m, comment, signer)
}

// assertNothingWritten checks that a refused or cancelled install left no
// version folder, no staging folder and no record, and that the default
// copy is the one that was there before.
func (fx *fixture) assertNothingWritten(defaultID string) {
	fx.t.Helper()
	for _, dir := range []string{fx.finalDir(), filepath.Join(fx.layout.EnginesDir(), stagingName)} {
		if _, err := os.Lstat(dir); err == nil {
			fx.t.Errorf("%s exists after the install ended", dir)
		}
	}
	fx.host.mu.Lock()
	defer fx.host.mu.Unlock()
	if len(fx.host.registered) != 0 || fx.host.defaultID != defaultID {
		fx.t.Errorf("registered %d copies and the default is %q; want none and %q", len(fx.host.registered), fx.host.defaultID, defaultID)
	}
}

// readBasaltTestdata returns a fixture of the Basalt adapter. The answers of
// the doctor are real output, so the install tests read the same files.
func readBasaltTestdata(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "engine", "basalt", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func newLinuxFixture(t *testing.T) *fixture {
	t.Helper()
	return newLinuxFixtureOn(t, "linux-x64", "uv-x86_64-unknown-linux-gnu")
}

// newLinuxFixtureOn is newLinuxFixture for the platform. uvDir is the top
// folder of the uv archive of that platform.
func newLinuxFixtureOn(t *testing.T, platform, uvDir string) *fixture {
	t.Helper()
	fx := newFixture(t)
	fx.opts.Platform = platform
	fx.runner.python = ".venv/bin/python"
	channel := fx.opts.Channels[0].(basaltChannel)
	channel.adapter = basalt.New(basalt.Options{GOOS: "linux", Runner: versionRunner{version: testVersion}, Environ: func() []string { return nil }})
	fx.opts.Channels[0] = channel
	top := "basalt-v" + testVersion + "-" + platform + "/"
	archive := tarOf(t, map[string]string{
		top + "bin/basalt":        "invented launcher",
		top + "bin/basalt-vision": "invented vision",
		top + "pyproject.toml":    "[project]\n",
		top + "uv.lock":           "version = 1\n",
	})
	uv := tarOf(t, map[string]string{
		uvDir + "/uv":  "invented uv",
		uvDir + "/uvx": "invented uvx",
	})
	fx.files[assetPath(testVersion, basalt.ArchiveName(testVersion, platform))] = archive
	fx.files["/uv/uv-test.tar.gz"] = uv
	fx.publish(map[string]any{
		"schema": 1, "version": testVersion, "tag": "v" + testVersion,
		"commit": strings.Repeat("ab", 20), "min_driver": 580,
		"assets": []map[string]any{{
			"name": basalt.ArchiveName(testVersion, platform), "platform": platform,
			"size": len(archive), "sha256": sumHex(archive), "cuda_version": "13.0.2",
		}},
	}, "basalt v"+testVersion, fx.signer)
	fx.opts.UVPins = map[string]UVPin{
		platform: {
			Version: "0.0.1", URL: fx.srv.URL + "/uv/uv-test.tar.gz",
			Size: int64(len(uv)), SHA256: sumHex(uv), Exe: "uv", Dir: uvDir, Format: "tar.gz",
		},
	}
	return fx
}

func TestInstallLinuxBasalt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux executable bits are not available on Windows")
	}
	for _, tt := range []struct{ platform, uvDir string }{
		{"linux-x64", "uv-x86_64-unknown-linux-gnu"},
		{"linux-arm64", "uv-aarch64-unknown-linux-gnu"},
	} {
		t.Run(tt.platform, func(t *testing.T) { testInstallLinuxBasalt(t, tt.platform, tt.uvDir) })
	}
}

func testInstallLinuxBasalt(t *testing.T, platform, uvDir string) {
	fx := newLinuxFixtureOn(t, platform, uvDir)
	in := fx.installer()
	_, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	final := fx.finalDir()
	for _, name := range []string{"bin/basalt", ".venv/bin/python"} {
		if _, err := os.Stat(filepath.Join(final, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(final, ".venv", "Scripts")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Linux install made the Windows Python folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(final, "bin", "libcublas.so.13")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Linux install copied a cuBLAS library: %v", err)
	}
	if step := findStep(&end, apitypes.EngineInstallStepLibraries); step == nil || step.State != apitypes.EngineStepSkipped {
		t.Errorf("libraries step = %+v, want skipped", step)
	}
	commands := fx.runner.commands()
	if len(commands) != 2 {
		t.Fatalf("runs = %d, want uv sync and doctor", len(commands))
	}
	if want := filepath.Join(fx.layout.ToolsDir(), "uv", "0.0.1", uvDir, "uv"); commands[0].Program != want {
		t.Errorf("uv program = %q, want %q", commands[0].Program, want)
	}
	if want := filepath.Join(final, "bin", "basalt"); commands[1].Program != want {
		t.Errorf("doctor program = %q, want %q", commands[1].Program, want)
	}
	fx.host.mu.Lock()
	registered := slices.Clone(fx.host.registered)
	fx.host.mu.Unlock()
	if len(registered) != 1 || registered[0].Managed == nil {
		t.Fatalf("registered = %+v, want one managed copy", registered)
	}
	if got := registered[0].Managed.Archive; got != basalt.ArchiveName(testVersion, platform) {
		t.Errorf("managed archive = %q, want the Linux tar.gz asset", got)
	}
	if len(registered[0].Managed.Libraries) != 0 {
		t.Errorf("Linux install copied Windows libraries: %+v", registered[0].Managed.Libraries)
	}
}

func TestInstallLinuxReportsDoctorFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux executable bits are not available on Windows")
	}
	fx := newLinuxFixture(t)
	fx.runner.doctorExit = 1
	// The cuBLAS check is fine here, so the failure is not the cuBLAS one.
	fx.runner.doctorStdout = []byte(`{"checks":[{"id":"gpu","status":"fail","message":"invented: GPU not found"},` +
		`{"id":"cublas","status":"ok","message":"invented: cuBLAS loaded"}]}` + "\n")
	in := fx.installer()
	_, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureDoctorFailed {
		t.Fatalf("state = %s, code = %s, want the doctor failure", end.State, end.Code)
	}
	fx.assertNothingWritten("c-old")
}

func TestInstallLinuxReportsMissingCublas(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux executable bits are not available on Windows")
	}
	for _, tt := range []struct{ platform, uvDir string }{
		{"linux-x64", "uv-x86_64-unknown-linux-gnu"},
		{"linux-arm64", "uv-aarch64-unknown-linux-gnu"},
	} {
		t.Run(tt.platform, func(t *testing.T) { testInstallLinuxReportsMissingCublas(t, tt.platform, tt.uvDir) })
	}
}

func testInstallLinuxReportsMissingCublas(t *testing.T, platform, uvDir string) {
	fx := newLinuxFixtureOn(t, platform, uvDir)
	fx.runner.doctorExit = 1
	// The answer is the real output of the doctor with cuBLAS missing.
	fx.runner.doctorStdout = []byte(readBasaltTestdata(t, "doctor-cublas-fail.json"))
	in := fx.installer()
	_, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureCublasNotFound {
		t.Fatalf("state = %s, code = %s, want cublas_not_found", end.State, end.Code)
	}
	if !strings.Contains(end.Message, "libcublas.so.13") || !strings.Contains(end.Message, "ldconfig") {
		t.Errorf("message = %q, want the Linux loader fix", end.Message)
	}
	fx.assertNothingWritten("c-old")
}

// TestInstallLinuxRefusesTheWindowsPython makes "sync" leave only the Windows
// Python. The copy on Linux has no Python of its own, so the install refuses
// it before the copy is kept.
func TestInstallLinuxRefusesTheWindowsPython(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux executable bits are not available on Windows")
	}
	fx := newLinuxFixture(t)
	fx.runner.python = ".venv/Scripts/python.exe"
	in := fx.installer()
	_, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.FailedStep != apitypes.EngineInstallStepRegister || end.Code != apitypes.InstallFailureCopyBroken {
		t.Fatalf("state %s, step %s, code %s (%s); want copy_broken at register", end.State, end.FailedStep, end.Code, end.Message)
	}
	if !strings.Contains(end.Message, "Python environment") {
		t.Errorf("message = %q, want the Python environment", end.Message)
	}
	fx.assertNothingWritten("c-old")
}

func TestInstallPutsAVerifiedCopyBesideTheOldOne(t *testing.T) {
	fx := newFixture(t)
	in := fx.installer()
	job, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	if job.State != apitypes.EngineInstallRunning || len(job.Steps) != 10 || job.PreviousDefaultVersion != "1.0.0" {
		t.Errorf("job at start = state %s, %d steps, previous %q", job.State, len(job.Steps), job.PreviousDefaultVersion)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	for _, s := range end.Steps {
		if s.State != apitypes.EngineStepDone {
			t.Errorf("step %s is %s, want done", s.Name, s.State)
		}
	}
	final := fx.finalDir()
	if end.Folder != final || end.CopyID != RecordID(engine.Basalt, final) || end.MadeDefault || end.EndedAt == nil {
		t.Errorf("end = folder %q, copy %q, made default %v, ended %v", end.Folder, end.CopyID, end.MadeDefault, end.EndedAt)
	}

	// The files of the copy, and no mark of the install.
	if _, err := os.Stat(filepath.Join(final, "bin", "basalt.exe")); err != nil {
		t.Errorf("the launcher: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(final, "bin", "cublas64_13.dll")); err != nil || string(data) != "invented cublas" {
		t.Errorf("the cuBLAS copy = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(final, ".venv", "Scripts", "python.exe")); err != nil {
		t.Errorf("the Python environment: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(final, markerName)); err == nil {
		t.Error("the marker of the install stays in the finished copy")
	}
	if _, err := os.Lstat(filepath.Join(fx.layout.EnginesDir(), stagingName)); err == nil {
		t.Error("the staging folder stays")
	}
	for _, name := range []string{"uv.exe", uvRecordName} {
		if _, err := os.Stat(filepath.Join(fx.layout.ToolsDir(), "uv", "0.0.1", name)); err != nil {
			t.Errorf("uv file %s: %v", name, err)
		}
	}

	// The record of the copy keeps the facts of the install.
	fx.host.mu.Lock()
	registered := slices.Clone(fx.host.registered)
	defaultID := fx.host.defaultID
	fx.host.mu.Unlock()
	if len(registered) != 1 {
		t.Fatalf("registered %d copies, want 1", len(registered))
	}
	r := registered[0]
	if r.Managed == nil {
		t.Fatal("the copy is not managed")
	}
	m := r.Managed
	if m.Repo != "jesdga95/basalt" {
		t.Errorf("managed repository = %q, want the default repository", m.Repo)
	}
	if m.Tag != "v1.2.0" || m.Commit != strings.Repeat("ab", 20) || m.ArchiveSHA256 != sumHex(fx.archive) ||
		m.LibrariesFrom != filepath.Join(fx.oldRoot, "bin") || len(m.Libraries) != 2 ||
		m.Libraries[0].SHA256 != sumHex([]byte("invented cublas")) || m.UVVersion != "0.0.1" {
		t.Errorf("managed facts = %+v", m)
	}
	if r.Version != testVersion || r.Health != engine.HealthOK {
		t.Errorf("registered version %q, health %s", r.Version, r.Health)
	}
	if defaultID != "c-old" {
		t.Errorf("the default is %q, want c-old", defaultID)
	}

	// Two runs: uv, then the doctor on a free port.
	cmds := fx.runner.commands()
	if len(cmds) != 2 {
		t.Fatalf("runs = %d, want 2 (uv sync, doctor)", len(cmds))
	}
	uvCmd := cmds[0]
	if uvCmd.Program != filepath.Join(fx.layout.ToolsDir(), "uv", "0.0.1", "uv.exe") ||
		!slices.Equal(uvCmd.Args, []string{"sync", "--locked"}) || uvCmd.Dir != final {
		t.Errorf("uv run = %s %q in %s", uvCmd.Program, uvCmd.Args, uvCmd.Dir)
	}
	if v, ok := envValue(uvCmd.Env, "UV_CACHE_DIR"); !ok || v != filepath.Join(fx.layout.CacheDir(), "uv") {
		t.Errorf("UV_CACHE_DIR = %q, %v", v, ok)
	}
	if v, ok := envValue(uvCmd.Env, "UV_PYTHON_PREFERENCE"); !ok || v != "only-managed" {
		t.Errorf("UV_PYTHON_PREFERENCE = %q, %v", v, ok)
	}
	if hasEnvPrefix(uvCmd.Env, "EXAMPLE_TOKEN") || hasEnvPrefix(uvCmd.Env, "UV_INDEX_URL") {
		t.Errorf("the uv environment holds a variable it must not: %q", uvCmd.Env)
	}
	doctor := cmds[1]
	if doctor.Program != filepath.Join(final, "bin", basalt.ExecutableName) ||
		!slices.Equal(doctor.Args, []string{"doctor", "--json", "--port", "45678"}) || doctor.Dir != final {
		t.Errorf("doctor run = %s %q in %s", doctor.Program, doctor.Args, doctor.Dir)
	}
	if hasEnvPrefix(doctor.Env, "EXAMPLE_TOKEN") {
		t.Error("the doctor environment holds EXAMPLE_TOKEN")
	}

	// The events: the steps, then one last event.
	fx.events.mu.Lock()
	topics := slices.Clone(fx.events.topics)
	data := slices.Clone(fx.events.data)
	fx.events.mu.Unlock()
	if n := count(topics, apitypes.TopicEngineInstall); n < 10 {
		t.Errorf("engine.install events = %d, want at least 10", n)
	}
	if n := count(topics, apitypes.TopicEngineInstallFinished); n != 1 || topics[len(topics)-1] != apitypes.TopicEngineInstallFinished {
		t.Errorf("finished events = %d, and the last topic is %q", n, topics[len(topics)-1])
	}
	last, ok := data[len(data)-1].(apitypes.EngineInstall)
	if !ok || last.State != apitypes.EngineInstallDone {
		t.Errorf("the last event = %+v", data[len(data)-1])
	}
}

// count returns how many of the topics equal topic.
func count(topics []string, topic string) int {
	n := 0
	for _, t := range topics {
		if t == topic {
			n++
		}
	}
	return n
}

func TestInstallWithMakeDefaultSwitchesTheDefaultAndStopsNothing(t *testing.T) {
	fx := newFixture(t)
	fx.host.runsOn[fx.oldRoot] = true
	in := fx.installer()
	job, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion, MakeDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(job.Steps) != 11 || job.Steps[10].Name != apitypes.EngineInstallStepMakeDefault {
		t.Fatalf("steps = %+v, want the last step make_default", job.Steps)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone || !end.MadeDefault || !end.RunningOnPrevious || end.PreviousDefaultVersion != "1.0.0" {
		t.Errorf("end = state %s, made default %v, running on previous %v, previous %q",
			end.State, end.MadeDefault, end.RunningOnPrevious, end.PreviousDefaultVersion)
	}
	fx.host.mu.Lock()
	defaultID := fx.host.defaultID
	fx.host.mu.Unlock()
	if defaultID != end.CopyID {
		t.Errorf("the default is %q, want the new copy %q", defaultID, end.CopyID)
	}
	if last := end.Steps[len(end.Steps)-1]; last.Name != apitypes.EngineInstallStepMakeDefault || last.State != apitypes.EngineStepDone {
		t.Errorf("make_default step = %+v, want done", last)
	}
	// The host has no method that stops anything, so only the two runs
	// of the install happened.
	if cmds := fx.runner.commands(); len(cmds) != 2 || cmds[0].Args[0] != "sync" || cmds[1].Args[0] != "doctor" {
		t.Errorf("runs = %d, want uv sync and the doctor only", len(cmds))
	}
}

func TestInstallCountsAsDoneWhenTheSwitchFails(t *testing.T) {
	fx := newFixture(t)
	fx.host.defaultErr = errors.New("example refusal")
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion, MakeDefault: true}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone || end.MadeDefault || !strings.Contains(end.DefaultError, "example refusal") {
		t.Errorf("end = state %s, made default %v, default error %q", end.State, end.MadeDefault, end.DefaultError)
	}
	if step := findStep(&end, apitypes.EngineInstallStepMakeDefault); step == nil || step.State != apitypes.EngineStepFailed {
		t.Errorf("make_default step = %+v, want failed", step)
	}
	fx.host.mu.Lock()
	defer fx.host.mu.Unlock()
	if fx.host.defaultID != "c-old" || len(fx.host.registered) != 1 {
		t.Errorf("the default is %q and %d copies are registered; want c-old and 1", fx.host.defaultID, len(fx.host.registered))
	}
}

func TestInstallWithoutAVersionTakesTheNewestRelease(t *testing.T) {
	fx := newFixture(t)
	feed := []map[string]any{
		{"tag_name": "v1.2.0", "published_at": "2026-02-02T00:00:00Z", "prerelease": false, "draft": false, "assets": []map[string]any{}},
		{"tag_name": "v1.3.0-rc.1", "published_at": "2026-03-03T00:00:00Z", "prerelease": true, "draft": false, "assets": []map[string]any{}},
		{"tag_name": "v1.0.0", "published_at": "2026-01-01T00:00:00Z", "prerelease": false, "draft": false, "assets": []map[string]any{}},
	}
	body, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	fx.setFile(feedPath, body)
	in := fx.installer()
	job, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if job.Version != testVersion {
		t.Errorf("version = %q, want %s: the pre-release is not the newest stable release", job.Version, testVersion)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallDone {
		t.Errorf("state = %s, code %s", end.State, end.Code)
	}
}

func TestInstallFailuresStopAndLeaveNothing(t *testing.T) {
	type row struct {
		name, step, code string
		makeDefault      bool
		// noCopies drops the copies that the cuBLAS libraries come from.
		noCopies bool
		setup    func(fx *fixture)
		// wantDetail is a text that the detail of the failure holds.
		wantDetail string
	}
	cases := []row{
		{name: "bad signature", step: "release", code: "signature_bad", setup: func(fx *fixture) {
			fx.publish(fx.manifest(), "basalt v1.2.0", newTestSigner(fx.t))
		}},
		{name: "a replayed manifest of another release", step: "release", code: "manifest_mismatch", setup: func(fx *fixture) {
			fx.publishEdited(func(m map[string]any) { m["version"] = "1.1.0"; m["tag"] = "v1.1.0" }, "basalt v1.1.0", fx.signer)
		}},
		{name: "another version under the right comment", step: "release", code: "manifest_mismatch", setup: func(fx *fixture) {
			fx.publishEdited(func(m map[string]any) { m["version"] = "1.1.0" }, "basalt v1.2.0", fx.signer)
		}},
		{name: "unknown schema", step: "release", code: "manifest_schema", setup: func(fx *fixture) {
			fx.publishEdited(func(m map[string]any) { m["schema"] = 2 }, "basalt v1.2.0", fx.signer)
		}},
		{name: "no archive for the platform", step: "release", code: "no_asset_for_platform", setup: func(fx *fixture) {
			fx.publishEdited(func(m map[string]any) {
				firstAsset(m)["platform"] = "linux-x64"
				firstAsset(m)["name"] = basalt.ArchiveName(testVersion, "linux-x64")
			}, "basalt v1.2.0", fx.signer)
		}},
		{name: "no such release", step: "release", code: "release_not_found", setup: func(fx *fixture) {
			fx.removeFile(assetPath(testVersion, basalt.ManifestName))
		}},
		{name: "wrong size", step: "download", code: "size_mismatch", setup: func(fx *fixture) {
			fx.publishEdited(func(m map[string]any) { firstAsset(m)["size"] = len(fx.archive) + 1 }, "basalt v1.2.0", fx.signer)
		}},
		{name: "wrong SHA-256", step: "download", code: "hash_mismatch", setup: func(fx *fixture) {
			fx.publishEdited(func(m map[string]any) { firstAsset(m)["sha256"] = strings.Repeat("ab", 32) }, "basalt v1.2.0", fx.signer)
		}},
		{name: "an entry that leaves the folder", step: "unpack", code: "archive_refused", setup: func(fx *fixture) {
			fx.setArchive(zipOf(fx.t, map[string]string{"../evil.txt": "x", topFolder() + "bin/basalt.exe": "x",
				topFolder() + "pyproject.toml": "x", topFolder() + "uv.lock": "x"}))
		}},
		{name: "a wrong layout", step: "unpack", code: "layout_wrong", setup: func(fx *fixture) {
			fx.setArchive(zipOf(fx.t, map[string]string{topFolder() + "bin/basalt.exe": "x", topFolder() + "pyproject.toml": "x",
				topFolder() + "uv.lock": "x", "extra/readme.txt": "x"}))
		}},
		{name: "no cuBLAS source", step: "libraries", code: "cublas_not_found", noCopies: true, setup: func(fx *fixture) {
			fx.host.records = nil
			fx.host.defaultID = ""
		}},
		{name: "a uv archive with another hash", step: "uv", code: "uv_verify_failed", setup: func(fx *fixture) {
			pin := fx.opts.UVPins[testPlatform]
			pin.SHA256 = strings.Repeat("cd", 32)
			fx.opts.UVPins[testPlatform] = pin
		}},
		{name: "no pinned uv", step: "uv", code: "uv_not_pinned", setup: func(fx *fixture) {
			fx.opts.UVPins = map[string]UVPin{}
		}},
		{name: "uv sync fails", step: "environment", code: "env_failed", wantDetail: "Installed 12 packages", setup: func(fx *fixture) {
			fx.runner.syncExit = 2
		}},
		{name: "the doctor fails", step: "doctor", code: "doctor_failed", makeDefault: true, wantDetail: "an invented problem line", setup: func(fx *fixture) {
			fx.runner.doctorExit = 1
		}},
		{name: "an old driver", step: "preflight", code: "driver_too_old", setup: func(fx *fixture) {
			fx.host.driver = "590.10"
		}},
		{name: "too little space", step: "preflight", code: "no_space", setup: func(fx *fixture) {
			fx.opts.FreeSpace = func(string) (uint64, error) { return 1 << 20, nil }
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			tc.setup(fx)
			in := fx.installer()
			wantDefault := "c-old"
			if tc.noCopies {
				wantDefault = ""
			}
			if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion, MakeDefault: tc.makeDefault}); err != nil {
				t.Fatal(err)
			}
			end := fx.wait()
			if end.State != apitypes.EngineInstallFailed || end.FailedStep != tc.step || end.Code != tc.code || end.Message == "" {
				t.Errorf("end = state %s, step %q, code %q (%s); want failed, step %s, code %s",
					end.State, end.FailedStep, end.Code, end.Message, tc.step, tc.code)
			}
			if tc.wantDetail != "" && !strings.Contains(end.Detail, tc.wantDetail) {
				t.Errorf("detail = %q, want it to hold %q", end.Detail, tc.wantDetail)
			}
			fx.assertNothingWritten(wantDefault)
		})
	}
}

func TestInstallGoesOnWhenTheDriverIsNotKnown(t *testing.T) {
	fx := newFixture(t)
	fx.host.driver = ""
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	if len(end.Warnings) != 1 || !strings.Contains(end.Warnings[0], "R616") {
		t.Errorf("warnings = %q, want one that names R616", end.Warnings)
	}
}

func TestCancelAtEachStepLeavesNothing(t *testing.T) {
	cases := []struct {
		step string
		hold func(fx *fixture)
	}{
		{"release", func(fx *fixture) { fx.hold(assetPath(testVersion, basalt.ManifestName)) }},
		{"download", func(fx *fixture) { fx.hold(assetPath(testVersion, basalt.ArchiveName(testVersion, testPlatform))) }},
		{"environment", func(fx *fixture) { fx.runner.holds["sync"] = make(chan struct{}) }},
		{"doctor", func(fx *fixture) { fx.runner.holds["doctor"] = make(chan struct{}) }},
	}
	for _, tc := range cases {
		t.Run(tc.step, func(t *testing.T) {
			fx := newFixture(t)
			tc.hold(fx)
			in := fx.installer()
			job, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
			if err != nil {
				t.Fatal(err)
			}
			fx.waitStarted()
			got, err := in.Cancel(t.Context(), "basalt", job.ID)
			if err != nil {
				t.Fatal(err)
			}
			end := fx.wait()
			if end.State != apitypes.EngineInstallCancelled || end.Code != "cancelled" || end.FailedStep != tc.step {
				t.Errorf("end = state %s, code %s, step %s; want cancelled at %s", end.State, end.Code, end.FailedStep, tc.step)
			}
			if got.State != apitypes.EngineInstallCancelled {
				t.Errorf("the cancel answer = state %s", got.State)
			}
			fx.assertNothingLeft()
		})
	}
}

func TestASecondInstallOfTheEngineWaits(t *testing.T) {
	fx := newFixture(t)
	fx.runner.holds["sync"] = make(chan struct{})
	in := fx.installer()
	first, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	fx.waitStarted()
	_, err = in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: "1.3.0"})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != apitypes.CodeEngineInstallRunning || ce.Detail["job"] != first.ID {
		t.Fatalf("second install err = %v, want engine_install_running with the job %s", err, first.ID)
	}
	if _, err := in.Cancel(t.Context(), "basalt", first.ID); err != nil {
		t.Fatal(err)
	}
	fx.wait()
}

func TestAVersionThatExistsIsRefused(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.finalDir(), map[string]string{"bin/basalt.exe": "a copy that is not Spork's"})
	in := fx.installer()
	_, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != apitypes.CodeEngineVersionInstalled {
		t.Fatalf("err = %v, want engine_version_installed", err)
	}
	data, err := os.ReadFile(filepath.Join(fx.finalDir(), "bin", "basalt.exe"))
	if err != nil || string(data) != "a copy that is not Spork's" {
		t.Errorf("the folder was touched: %q, %v", data, err)
	}
	if n := fx.hitsOf(assetPath(testVersion, basalt.ManifestName)); n != 0 {
		t.Errorf("the manifest was asked %d times, want none", n)
	}
}

func TestALeftoverVersionFolderIsReplaced(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.finalDir(), map[string]string{markerName: "j-old", "bin/basalt.exe": "left over"})
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallDone {
		t.Errorf("state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
}

// unknownRecords is the answer of a host whose record file cannot be read.
func unknownRecords() error {
	return &store.NotReadError{File: `state\engines.json`, Err: errors.New("held by another program")}
}

// TestCleanupKeepsVersionFoldersWhileTheRecordsAreUnknown: a version folder with
// its marker stays, because the record may name it. The staging folder goes.
func TestCleanupKeepsVersionFoldersWhileTheRecordsAreUnknown(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.layout.Home, map[string]string{
		"engines/.staging/j-1/file":              "left",
		"engines/basalt/1.0.0/.spork-installing": "j-1",
		"engines/basalt/1.0.0/bin/basalt.exe":    "half installed",
	})
	fx.host.recordsUnknown = unknownRecords()
	if err := fx.installer().Cleanup(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(fx.layout.EnginesDir(), ".staging")); err == nil {
		t.Error("the staging folder stays")
	}
	folder := filepath.Join(fx.layout.EnginesDir(), "basalt", "1.0.0")
	if _, err := os.Stat(filepath.Join(folder, markerName)); err != nil {
		t.Errorf("the marker of the version folder was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(folder, "bin", "basalt.exe")); err != nil {
		t.Errorf("the version folder was removed: %v", err)
	}
}

// TestInstallIsRefusedWhileTheRecordsAreUnknown: an install that cannot be
// recorded is refused before anything is downloaded, so no request reaches the
// test server.
func TestInstallIsRefusedWhileTheRecordsAreUnknown(t *testing.T) {
	fx := newFixture(t)
	fx.host.recordsUnknown = unknownRecords()
	_, err := fx.installer().Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	var nr *store.NotReadError
	if !errors.As(err, &nr) {
		t.Fatalf("Install = %v, want a *store.NotReadError", err)
	}
	fx.mu.Lock()
	n := len(fx.hits)
	fx.mu.Unlock()
	if n != 0 {
		t.Errorf("%d requests reached the test server, want none", n)
	}
	if _, err := os.Stat(fx.finalDir()); err == nil {
		t.Error("a version folder was made")
	}
}

func TestCleanupAtStartRemovesWhatAnInstallLeft(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.layout.Home, map[string]string{
		"engines/.staging/j-1/file":              "left",
		"engines/basalt/1.0.0/.spork-installing": "j-1",
		"engines/basalt/1.1.0/.spork-installing": "j-2",
		"engines/basalt/1.1.0/bin/basalt.exe":    "kept",
		"engines/basalt/0.9.0/bin/basalt.exe":    "no marker",
		"tools/uv/.unpack-0.0.1/uv.exe":          "left",
	})
	in := fx.installer()
	kept := filepath.Join(fx.layout.EnginesDir(), "basalt", "1.1.0")
	if err := in.Cleanup(func(dir string) bool { return dir == kept }); err != nil {
		t.Fatal(err)
	}
	gone := []string{
		filepath.Join(fx.layout.EnginesDir(), ".staging"),
		filepath.Join(fx.layout.EnginesDir(), "basalt", "1.0.0"),
		filepath.Join(fx.layout.ToolsDir(), "uv", ".unpack-0.0.1"),
	}
	for _, dir := range gone {
		if _, err := os.Lstat(dir); err == nil {
			t.Errorf("%s stays", dir)
		}
	}
	if _, err := os.Lstat(filepath.Join(kept, markerName)); err == nil {
		t.Error("the marker of the kept copy stays")
	}
	for _, dir := range []string{kept, filepath.Join(fx.layout.EnginesDir(), "basalt", "0.9.0")} {
		if _, err := os.Stat(filepath.Join(dir, "bin", "basalt.exe")); err != nil {
			t.Errorf("%s was removed: %v", dir, err)
		}
	}
}

func TestReleasesReadTheCacheUntilACheck(t *testing.T) {
	fx := newFixture(t)
	asset := func(name string, size int64) map[string]any {
		return map[string]any{"name": name, "size": size, "browser_download_url": "https://example.invalid/" + name}
	}
	feed := []map[string]any{
		{"tag_name": "v1.2.0", "published_at": "2026-02-02T00:00:00Z", "body": "## Changes\n- invented",
			"assets": []map[string]any{asset("release.json", 10), asset("release.json.minisig", 10), asset("basalt-v1.2.0-windows-arm64.zip", 1234)}},
		{"tag_name": "v1.3.0-rc.1", "published_at": "2026-03-03T00:00:00Z", "prerelease": true,
			"assets": []map[string]any{asset("release.json", 10), asset("release.json.minisig", 10)}},
		{"tag_name": "v1.0.0", "published_at": "2026-01-01T00:00:00Z", "body": strings.Repeat("a", 20000),
			"assets": []map[string]any{}},
	}
	body, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	fx.setFile(feedPath, body)
	in := fx.installer()
	ctx := t.Context()

	// Without a check: the cache of the feed only, and no request.
	out, err := in.Releases(ctx, "basalt", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Releases) != 0 || out.CheckedAt != nil || out.Platform != testPlatform || out.DefaultVersion != "1.0.0" {
		t.Errorf("before a check = %+v", out)
	}
	if n := fx.hitsOf(feedPath); n != 0 {
		t.Errorf("requests before a check = %d, want 0", n)
	}

	// With a check: one request, and the list of the feed.
	out, err = in.Releases(ctx, "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	if n := fx.hitsOf(feedPath); n != 1 || out.CheckedAt == nil || len(out.Releases) != 3 {
		t.Fatalf("after a check: requests %d, checked %v, releases %d", n, out.CheckedAt, len(out.Releases))
	}
	order := []string{out.Releases[0].Version, out.Releases[1].Version, out.Releases[2].Version}
	if !slices.Equal(order, []string{"1.3.0-rc.1", "1.2.0", "1.0.0"}) {
		t.Errorf("order = %q", order)
	}
	stable, rc, old := out.Releases[1], out.Releases[0], out.Releases[2]
	if !stable.Signed || stable.ArchiveBytes != 1234 || !stable.Newer || stable.Installed {
		t.Errorf("v1.2.0 = %+v", stable)
	}
	if !rc.Prerelease {
		t.Errorf("v1.3.0-rc.1 is not a pre-release: %+v", rc)
	}
	if !old.Installed || old.Newer || !old.NotesCut || len(old.Notes) != 16384 {
		t.Errorf("v1.0.0 = %+v", old)
	}
	if out.Repository != "jesdga95/basalt" || out.Trust != "verified" || !out.DefaultComparable || out.Latest != "1.2.0" {
		t.Errorf("repository = %q, trust %q, comparable %t, latest %q", out.Repository, out.Trust, out.DefaultComparable, out.Latest)
	}
	if !stable.Verified || !stable.Installable || stable.Blocked != "" {
		t.Errorf("v1.2.0 install state = verified %t, installable %t, blocked %q", stable.Verified, stable.Installable, stable.Blocked)
	}
	if old.Blocked != "no_archive" {
		t.Errorf("v1.0.0 blocked = %q, want no_archive", old.Blocked)
	}

	// The cache answers the next read without a request.
	out, err = in.Releases(ctx, "basalt", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Releases) != 3 || fx.hitsOf(feedPath) != 1 {
		t.Errorf("the cache answer = %d releases, requests %d", len(out.Releases), fx.hitsOf(feedPath))
	}

	// A failed check keeps the last list and says why.
	fx.removeFile(feedPath)
	out, err = in.Releases(ctx, "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Releases) != 3 || out.CheckError == "" {
		t.Errorf("after a failed check = %d releases, check error %q", len(out.Releases), out.CheckError)
	}

	var ce *Error
	if _, err := in.Releases(ctx, "vllm", false); !errors.As(err, &ce) || ce.Code != apitypes.CodeEngineChannelNotFound {
		t.Errorf("an engine without a channel: err = %v", err)
	}
}

func TestInstallsAndCancelRefusals(t *testing.T) {
	fx := newFixture(t)
	in := fx.installer()
	job, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	fx.wait()
	list, err := in.Installs(t.Context(), "basalt")
	if err != nil || len(list.Installs) != 1 || list.Installs[0].ID != job.ID {
		t.Errorf("installs = %+v, %v; want the one job", list, err)
	}
	var ce *Error
	if _, err := in.Cancel(t.Context(), "basalt", "j-000000000000"); !errors.As(err, &ce) || ce.Code != apitypes.CodeEngineInstallNotFound {
		t.Errorf("cancel of an unknown job: err = %v", err)
	}
	if _, err := in.Cancel(t.Context(), "basalt", job.ID); !errors.As(err, &ce) || ce.Code != apitypes.CodeEngineInstallEnded {
		t.Errorf("cancel of an ended job: err = %v", err)
	}
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: "1.2"}); !errors.As(err, &ce) || ce.Code != apitypes.CodeEngineVersionInvalid {
		t.Errorf("install of a bad version: err = %v", err)
	}
}

func TestCloseCancelsARunningInstall(t *testing.T) {
	fx := newFixture(t)
	fx.runner.holds["sync"] = make(chan struct{})
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	fx.waitStarted()
	if err := in.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallCancelled {
		t.Errorf("state = %s, want cancelled", end.State)
	}
	fx.assertNothingLeft()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err == nil {
		t.Error("an install after Close started")
	}
}

func TestCleanupRemovesLeftoverLockFiles(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.layout.Home, map[string]string{
		"tools/uv/.download-0.0.1.zip.part.lock":               "",
		"tools/uv/.download-0.0.1.zip.part":                    "x",
		"tools/uv/.unpack-0.0.1.unpack.lock":                   "",
		"tools/uv/.download-junk":                              "x",
		"engines/.staging/j-1/archive.zip.part.lock":           "",
		"engines/.staging/j-1/libraries/archive.zip.part.lock": "",
		"engines/.staging/j-1/unpacked.unpack.lock":            "",
	})
	if err := fx.installer().Cleanup(nil); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(fx.layout.ToolsDir(), "uv")); len(entries) != 0 {
		t.Errorf("tools/uv holds %d entries after the clean-up, want none", len(entries))
	}
	if _, err := os.Lstat(filepath.Join(fx.layout.EnginesDir(), stagingName)); err == nil {
		t.Error("the staging folder stays")
	}
}

func TestCleanupLeavesAHeldLockFile(t *testing.T) {
	fx := newFixture(t)
	uvHeld := filepath.Join(fx.layout.ToolsDir(), "uv", ".download-0.0.2.zip.part.lock")
	jobHeld := filepath.Join(fx.layout.EnginesDir(), stagingName, "j-2", "archive.zip.part.lock")
	writeFiles(t, fx.layout.Home, map[string]string{
		"tools/uv/.download-0.0.2.zip.part":          "x",
		"engines/.staging/j-2/archive.zip.part":      "x",
		"tools/uv/.download-0.0.1.zip.part.lock":     "",
		"engines/.staging/j-1/archive.zip.part.lock": "",
	})
	for _, lock := range []string{uvHeld, jobHeld} {
		unlock, err := winsys.LockTransientFile(lock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = unlock() })
	}
	if err := fx.installer().Cleanup(nil); err != nil {
		t.Fatalf("Cleanup with a held lock: %v, want no error", err)
	}
	for _, p := range []string{
		uvHeld,
		jobHeld,
		filepath.Join(fx.layout.ToolsDir(), "uv", ".download-0.0.2.zip.part"),
		filepath.Join(fx.layout.EnginesDir(), stagingName, "j-2", "archive.zip.part"),
		filepath.Join(fx.layout.EnginesDir(), stagingName),
	} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s: %v, want it to stay", p, err)
		}
	}
	for _, p := range []string{
		filepath.Join(fx.layout.ToolsDir(), "uv", ".download-0.0.1.zip.part.lock"),
		filepath.Join(fx.layout.EnginesDir(), stagingName, "j-1"),
	} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s stays", p)
		}
	}
}

// warningsIn returns the number of warnings in buf.
func warningsIn(buf *bytes.Buffer) int {
	return strings.Count(buf.String(), "level=WARN")
}

func TestCleanupKeepsAJobFolderWithALinkAtALockName(t *testing.T) {
	fx := newFixture(t)
	job := filepath.Join(fx.layout.EnginesDir(), stagingName, "j-3")
	writeFiles(t, fx.layout.Home, map[string]string{
		"engines/.staging/j-3/archive.zip.part": "x",
	})
	outside := filepath.Join(t.TempDir(), "keep.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(job, "archive.zip.part.lock")); err != nil {
		t.Skipf("no symbolic link on this system: %v", err)
	}
	in := fx.installer()
	var buf bytes.Buffer
	in.log = slog.New(slog.NewTextHandler(&buf, nil))
	if err := in.Cleanup(nil); err != nil {
		t.Fatalf("Cleanup with a link at a lock name: %v, want no error", err)
	}
	if _, err := os.Lstat(filepath.Join(job, "archive.zip.part")); err != nil {
		t.Errorf("the job folder does not stay whole: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(job, "archive.zip.part.lock")); err != nil {
		t.Errorf("the link at the lock name: %v, want it to stay", err)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
		t.Errorf("the target of the link = %q, %v; want it unchanged", data, err)
	}
	if n := warningsIn(&buf); n != 1 {
		t.Errorf("warnings = %d, want 1", n)
	}
	if strings.Contains(buf.String(), job) || strings.Contains(buf.String(), fx.layout.Home) {
		t.Errorf("the warning names a folder: %s", buf.String())
	}
}

func TestCleanupKeepsAJobFolderWithAHeldLock(t *testing.T) {
	fx := newFixture(t)
	job := filepath.Join(fx.layout.EnginesDir(), stagingName, "j-4")
	writeFiles(t, fx.layout.Home, map[string]string{
		"engines/.staging/j-4/archive.zip.part": "x",
		"engines/.staging/j-4/a.unpack.lock":    "",
		"engines/.staging/j-4/b.zip.part.lock":  "",
	})
	held := filepath.Join(job, "b.zip.part.lock")
	unlock, err := winsys.LockTransientFile(held)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unlock() })
	in := fx.installer()
	var buf bytes.Buffer
	in.log = slog.New(slog.NewTextHandler(&buf, nil))
	if err := in.Cleanup(nil); err != nil {
		t.Fatalf("Cleanup with a held lock: %v, want no error", err)
	}
	for _, p := range []string{filepath.Join(job, "archive.zip.part"), held} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s: %v, want the job folder to stay whole", filepath.Base(p), err)
		}
	}
	if _, err := os.Lstat(filepath.Join(job, "a.unpack.lock")); err == nil {
		t.Error("the free lock file stays: it was taken and should be released")
	}
	if n := warningsIn(&buf); n != 1 {
		t.Errorf("warnings = %d, want 1", n)
	}
}

// requestsOf returns the number of requests that the release server got.
func requestsOf(s *lcServer) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, h := range s.hits {
		n += h
	}
	return n
}

// refusedWith checks that err is a refusal with the code.
func refusedWith(t *testing.T, err error, code string) {
	t.Helper()
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != code {
		t.Fatalf("err = %v, want the refusal %s", err, code)
	}
}

// vlJSONFacts is the wire form of the facts of the vLLM channel.
const vlJSONFacts = `{"advanced":true,"needs_confirm":true,"download_bytes":5368709120,"disk_bytes":10737418240,` +
	`"minutes":30,"hosts":["files.pythonhosted.org","github.com","pypi.nvidia.com","pypi.org"],"unpinned_packages":true}`

// TestInstallUnconfirmedRefused: an install of an engine that needs a
// confirmation is refused without one, before the feed is read, a download, a
// file or a job.
func TestInstallUnconfirmedRefused(t *testing.T) {
	fx := newVLFixture(t, nil)
	in := fx.installer()
	for _, req := range []apitypes.EngineInstallRequest{
		{Version: vlVersion},
		{Version: vlVersion, MakeDefault: true},
		{Version: vlVersion, Confirm: false},
		{},
	} {
		_, err := in.Install(t.Context(), string(engine.VLLM), req)
		refusedWith(t, err, apitypes.CodeEngineInstallUnconfirmed)
	}
	if n := requestsOf(fx.srv); n != 0 {
		t.Errorf("the release server got %d requests, want none", n)
	}
	if n := len(vlCommands(fx.runner)); n != 0 {
		t.Errorf("the runner ran %d commands, want none", n)
	}
	list, err := in.Installs(t.Context(), string(engine.VLLM))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Installs) != 0 {
		t.Errorf("the installs hold %d jobs, want none", len(list.Installs))
	}
	fx.assertNothingLeft()
}

// TestOneClickUpdateIsRefusedWithoutConfirm: the one-click update of a notice
// (D48) sends the version and make_default, and no confirmation. For an engine
// that needs one it ends in the refusal, not in an install.
func TestOneClickUpdateIsRefusedWithoutConfirm(t *testing.T) {
	fx := newVLFixture(t, nil)
	in := fx.installer()
	_, err := in.Install(t.Context(), string(engine.VLLM), apitypes.EngineInstallRequest{Version: vlVersion, MakeDefault: true})
	refusedWith(t, err, apitypes.CodeEngineInstallUnconfirmed)
	if n := requestsOf(fx.srv); n != 0 {
		t.Errorf("the release server got %d requests, want none", n)
	}
	if list, _ := in.Installs(t.Context(), string(engine.VLLM)); len(list.Installs) != 0 {
		t.Errorf("the installs hold %d jobs, want none", len(list.Installs))
	}
	fx.assertNothingLeft()
}

// TestInstallConfirmedStarts: the same install with confirm: true starts and
// ends well.
func TestInstallConfirmedStarts(t *testing.T) {
	fx := newVLFixture(t, nil)
	job, err := fx.installer().Install(t.Context(), string(engine.VLLM), apitypes.EngineInstallRequest{Version: vlVersion, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if job.State != apitypes.EngineInstallRunning {
		t.Errorf("state = %s, want running", job.State)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallDone {
		t.Errorf("state = %s, step %s, code %s: %s", end.State, end.FailedStep, end.Code, end.Message)
	}
}

// TestBasaltNeedsNoConfirm: Basalt installs without confirm, as it did before
// the facts, and a confirm on it changes nothing: both requests end the same.
func TestBasaltNeedsNoConfirm(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		t.Run(fmt.Sprintf("confirm=%t", confirm), func(t *testing.T) {
			fx := newFixture(t)
			req := apitypes.EngineInstallRequest{Version: testVersion, Confirm: confirm}
			if _, err := fx.installer().Install(t.Context(), "basalt", req); err != nil {
				t.Fatalf("Install with confirm %t: %v", confirm, err)
			}
			if end := fx.wait(); end.State != apitypes.EngineInstallDone {
				t.Errorf("state = %s, code %s", end.State, end.Code)
			}
		})
	}
}

// TestReleasesCarryInstallFacts: the vLLM releases answer carries the facts of
// the channel, with the hosts as names only. Basalt carries the zero facts and
// an empty list of hosts, which is not null on the wire.
func TestReleasesCarryInstallFacts(t *testing.T) {
	t.Run("vllm", func(t *testing.T) {
		fx := newVLFixture(t, nil)
		list, err := fx.installer().Releases(t.Context(), string(engine.VLLM), true)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(list.Install)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != vlJSONFacts {
			t.Errorf("install facts = %s, want %s", got, vlJSONFacts)
		}
	})
	t.Run("basalt", func(t *testing.T) {
		fx := newFixture(t)
		fx.setFile(feedPath, []byte("[]"))
		list, err := fx.installer().Releases(t.Context(), "basalt", true)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(list.Install)
		if err != nil {
			t.Fatal(err)
		}
		const want = `{"advanced":false,"needs_confirm":false,"download_bytes":0,"disk_bytes":0,"minutes":0,"hosts":[],"unpinned_packages":false}`
		if string(got) != want {
			t.Errorf("install facts = %s, want %s", got, want)
		}
	})
}

// TestInstallConfirmationComesBeforeAcceptance: an install that lacks both the
// confirmation and the acceptance of its repository gets the confirmation
// refusal, because the job checks the acceptance and no job starts. With the
// confirmation the job refuses the acceptance, as before.
func TestInstallConfirmationComesBeforeAcceptance(t *testing.T) {
	fx := newVLFixture(t, func(s *vlSetup) { s.accepted = false })
	in := fx.installer()
	_, err := in.Install(t.Context(), string(engine.VLLM), apitypes.EngineInstallRequest{Version: vlVersion})
	refusedWith(t, err, apitypes.CodeEngineInstallUnconfirmed)
	if n := requestsOf(fx.srv); n != 0 {
		t.Errorf("the release server got %d requests, want none", n)
	}
	fx.start(in)
	wantInstallStop(t, fx.wait(), "release", apitypes.InstallFailureRepoNotAccepted)
}

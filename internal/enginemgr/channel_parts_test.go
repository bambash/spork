package enginemgr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
)

// envPartsChannel is the Basalt channel with commands for its environment.
type envPartsChannel struct {
	basaltChannel
	cmds    func(root, uvExe string) ([]EnvCommand, error)
	bytes   int64
	timeout time.Duration
}

func (c envPartsChannel) EnvironmentCommands(root, uvExe string) ([]EnvCommand, error) {
	return c.cmds(root, uvExe)
}

func (c envPartsChannel) EnvironmentBytes() int64           { return c.bytes }
func (c envPartsChannel) EnvironmentTimeout() time.Duration { return c.timeout }

// checkPartsChannel is the Basalt channel with its own limit for the check.
type checkPartsChannel struct {
	basaltChannel
	timeout time.Duration
	idleGPU bool
}

func (c checkPartsChannel) CheckTimeout() time.Duration { return c.timeout }
func (c checkPartsChannel) CheckNeedsIdleGPU() bool     { return c.idleGPU }

// factsPartsChannel is the Basalt channel with facts for a confirmation.
type factsPartsChannel struct {
	basaltChannel
	facts InstallFacts
}

func (c factsPartsChannel) InstallFacts() InstallFacts { return c.facts }

// innerPartsChannel is the Basalt channel whose archive names files inside it.
type innerPartsChannel struct {
	basaltChannel
	inner []InnerFile
}

func (c innerPartsChannel) Resolve(ctx context.Context, client *fetch.Client, repo Repo, version, platform string) (Archive, error) {
	a, err := c.basaltChannel.Resolve(ctx, client, repo, version, platform)
	if err != nil {
		return Archive{}, err
	}
	a.Inner = c.inner
	return a, nil
}

// partsRunner records each run and answers it with answer. The answer gets the
// context of the run, so a test can hold a run until a cancel.
type partsRunner struct {
	mu     sync.Mutex
	cmds   []Command
	answer func(ctx context.Context, c Command) (RunResult, error)
}

func (r *partsRunner) Run(ctx context.Context, c Command) (RunResult, error) {
	r.mu.Lock()
	r.cmds = append(r.cmds, c)
	r.mu.Unlock()
	if r.answer == nil {
		// The sync of uv makes the Python of the copy, as the probe needs it.
		if len(c.Args) > 0 && c.Args[0] == "sync" {
			path := filepath.Join(c.Dir, ".venv", "Scripts", "python.exe")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return RunResult{}, err
			}
			if err := os.WriteFile(path, []byte("invented python"), 0o755); err != nil {
				return RunResult{}, err
			}
		}
		return RunResult{}, nil
	}
	return r.answer(ctx, c)
}

// commands returns the runs, in order.
func (r *partsRunner) commands() []Command {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Command(nil), r.cmds...)
}

// uvSync returns the command that the environment of the tests runs first.
func uvSync(uvExe string) EnvCommand {
	return EnvCommand{Args: []string{uvExe, "sync", "--locked"}}
}

// stepNamed returns the step of the job with the name.
func stepNamed(t *testing.T, end apitypes.EngineInstall, name string) apitypes.EngineInstallStep {
	t.Helper()
	for _, s := range end.Steps {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("the job has no step %s", name)
	return apitypes.EngineInstallStep{}
}

// usePartsRunner makes the installer of the fixture run its commands on r.
func usePartsRunner(fx *fixture, r *partsRunner) {
	fx.opts.Runner = r
}

func TestBasaltStepsUnchanged(t *testing.T) {
	fx := newFixture(t)
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallDone {
		t.Fatalf("state %s, code %s: %s", end.State, end.Code, end.Message)
	}
	cmds := fx.runner.commands()
	if len(cmds) != 2 {
		t.Fatalf("the runs = %d, want 2: uv sync and the doctor", len(cmds))
	}
	syncCmd, doctor := cmds[0], cmds[1]
	if strings.Join(syncCmd.Args, " ") != "sync --locked" || syncCmd.Dir != fx.finalDir() || syncCmd.Timeout != envTimeout {
		t.Errorf("sync = args %q, dir %q, limit %v; want sync --locked in the copy, %v", syncCmd.Args, syncCmd.Dir, syncCmd.Timeout, envTimeout)
	}
	if doctor.Timeout != doctorTimeout {
		t.Errorf("doctor limit = %v, want %v", doctor.Timeout, doctorTimeout)
	}
}

func TestBasaltFreeSpaceNeedIsTheSameAsBefore(t *testing.T) {
	need := uint64(2*len(goodArchive(t))) + envBound
	for _, tc := range []struct {
		name string
		free uint64
		want string
	}{
		{"one byte short", need - 1, apitypes.InstallFailureNoSpace},
		{"exactly enough", need, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.opts.FreeSpace = func(string) (uint64, error) { return tc.free, nil }
			in := fx.installer()
			if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
				t.Fatal(err)
			}
			end := fx.wait()
			if tc.want == "" {
				if end.State != apitypes.EngineInstallDone {
					t.Errorf("state %s, code %s: want done", end.State, end.Code)
				}
				return
			}
			wantStop(t, end, apitypes.EngineInstallStepPreflight, tc.want)
		})
	}
}

func TestEnvironmentCommandsRunInOrder(t *testing.T) {
	fx := newFixture(t)
	ch := envPartsChannel{
		basaltChannel: fx.basaltOf(), bytes: envBound, timeout: 30 * time.Minute,
		cmds: func(root, uvExe string) ([]EnvCommand, error) {
			return []EnvCommand{uvSync(uvExe), {Args: []string{uvExe, "pip", "install", "invented-package"}, Note: "pip done"}}, nil
		},
	}
	r := &partsRunner{}
	usePartsRunner(fx, r)
	end := runInstall(t, fx, ch)
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state %s, code %s: %s", end.State, end.Code, end.Message)
	}
	cmds := r.commands()
	if len(cmds) != 3 {
		t.Fatalf("the runs = %d, want 3: two commands and the doctor", len(cmds))
	}
	if strings.Join(cmds[0].Args, " ") != "sync --locked" || strings.Join(cmds[1].Args, " ") != "pip install invented-package" {
		t.Errorf("the arguments = %q, %q; want the commands in order", cmds[0].Args, cmds[1].Args)
	}
	for _, c := range cmds[:2] {
		if c.Dir != fx.finalDir() || c.Timeout != 30*time.Minute {
			t.Errorf("command dir %q, limit %v; want the copy and 30 minutes", c.Dir, c.Timeout)
		}
		if !hasEnvPrefix(c.Env, "UV_CACHE_DIR=") || hasEnvPrefix(c.Env, "EXAMPLE_TOKEN=") || hasEnvPrefix(c.Env, "UV_INDEX_URL=") {
			t.Errorf("the environment of uv = %q; want the uv set of Spork and no token or index of the caller", c.Env)
		}
	}
	if note := stepNamed(t, end, apitypes.EngineInstallStepEnvironment).Note; note != "pip done" {
		t.Errorf("environment note = %q, want the note of the command", note)
	}
}

func TestEnvironmentCommandMustStartWithUV(t *testing.T) {
	fx := newFixture(t)
	ch := envPartsChannel{
		basaltChannel: fx.basaltOf(), bytes: envBound, timeout: 30 * time.Minute,
		cmds: func(string, string) ([]EnvCommand, error) {
			return []EnvCommand{{Args: []string{"cmd.exe", "/c", "invented"}}}, nil
		},
	}
	r := &partsRunner{}
	usePartsRunner(fx, r)
	end := runInstall(t, fx, ch)
	wantStop(t, end, apitypes.EngineInstallStepEnvironment, apitypes.InstallFailureInternal)
	if n := len(r.commands()); n != 0 {
		t.Errorf("the runs = %d, want none: a command of another program never runs", n)
	}
	fx.assertNothingLeft()
}

func TestEnvironmentCommandFailureRemovesTheCopy(t *testing.T) {
	fx := newFixture(t)
	ch := envPartsChannel{
		basaltChannel: fx.basaltOf(), bytes: envBound, timeout: 30 * time.Minute,
		cmds: func(_, uvExe string) ([]EnvCommand, error) {
			return []EnvCommand{uvSync(uvExe), {Args: []string{uvExe, "pip", "install", "invented"}}, {Args: []string{uvExe, "sync"}}}, nil
		},
	}
	r := &partsRunner{answer: func(_ context.Context, c Command) (RunResult, error) {
		if len(c.Args) > 0 && c.Args[0] == "pip" {
			return RunResult{ExitCode: 1, Tail: []string{"invented failure"}}, nil
		}
		return RunResult{}, nil
	}}
	usePartsRunner(fx, r)
	end := runInstall(t, fx, ch)
	wantStop(t, end, apitypes.EngineInstallStepEnvironment, apitypes.InstallFailureEnvFailed)
	if n := len(r.commands()); n != 2 {
		t.Errorf("the runs = %d, want 2: the command after the failure does not run", n)
	}
	fx.assertNothingLeft()
}

func TestEnvironmentTimeoutRemovesTheCopy(t *testing.T) {
	fx := newFixture(t)
	ch := envPartsChannel{
		basaltChannel: fx.basaltOf(), bytes: envBound, timeout: 30 * time.Minute,
		cmds: func(_, uvExe string) ([]EnvCommand, error) { return []EnvCommand{uvSync(uvExe)}, nil },
	}
	r := &partsRunner{answer: func(context.Context, Command) (RunResult, error) {
		return RunResult{}, ErrRunTimeout
	}}
	usePartsRunner(fx, r)
	end := runInstall(t, fx, ch)
	wantStop(t, end, apitypes.EngineInstallStepEnvironment, apitypes.InstallFailureEnvTimedOut)
	fx.assertNothingLeft()
}

func TestEnvironmentCancelRemovesTheCopy(t *testing.T) {
	fx := newFixture(t)
	ch := envPartsChannel{
		basaltChannel: fx.basaltOf(), bytes: envBound, timeout: 30 * time.Minute,
		cmds: func(_, uvExe string) ([]EnvCommand, error) { return []EnvCommand{uvSync(uvExe)}, nil },
	}
	started := make(chan struct{}, 1)
	r := &partsRunner{answer: func(ctx context.Context, _ Command) (RunResult, error) {
		started <- struct{}{}
		<-ctx.Done()
		return RunResult{}, ctx.Err()
	}}
	usePartsRunner(fx, r)
	fx.opts.Channels = []Channel{ch}
	in := fx.installer()
	job, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := in.Cancel(t.Context(), "basalt", job.ID); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallCancelled || end.FailedStep != apitypes.EngineInstallStepEnvironment {
		t.Errorf("state %s at %s; want cancelled at environment", end.State, end.FailedStep)
	}
	fx.assertNothingLeft()
}

func TestEnvironmentLimitsAreCheckedBeforeAnything(t *testing.T) {
	cases := []struct {
		name    string
		timeout time.Duration
		bytes   int64
	}{
		{"time under one minute", 30 * time.Second, envBound},
		{"time over two hours", 3 * time.Hour, envBound},
		{"no space", 30 * time.Minute, 0},
		{"space over 64 GiB", 30 * time.Minute, 64<<30 + 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			ch := envPartsChannel{
				basaltChannel: fx.basaltOf(), bytes: tc.bytes, timeout: tc.timeout,
				cmds: func(_, uvExe string) ([]EnvCommand, error) { return []EnvCommand{uvSync(uvExe)}, nil },
			}
			r := &partsRunner{}
			usePartsRunner(fx, r)
			end := runInstall(t, fx, ch)
			wantStop(t, end, apitypes.EngineInstallStepRelease, apitypes.InstallFailureInternal)
			if n := len(r.commands()) + fx.hitsOf(assetPath(testVersion, basalt.ManifestName)); n != 0 {
				t.Errorf("the job ran %d things, want none", n)
			}
			fx.assertNothingLeft()
		})
	}
}

func TestEnvironmentBytesCountInPreflight(t *testing.T) {
	fx := newFixture(t)
	const bytes = 1 << 30
	need := uint64(2*len(fx.archive)) + bytes
	fx.opts.FreeSpace = func(string) (uint64, error) { return need - 1, nil }
	ch := envPartsChannel{
		basaltChannel: fx.basaltOf(), bytes: bytes, timeout: 30 * time.Minute,
		cmds: func(_, uvExe string) ([]EnvCommand, error) { return []EnvCommand{uvSync(uvExe)}, nil },
	}
	end := runInstall(t, fx, ch)
	wantStop(t, end, apitypes.EngineInstallStepPreflight, apitypes.InstallFailureNoSpace)
	if got := fx.hitsOf(assetPath(testVersion, basalt.ArchiveName(testVersion, testPlatform))); got != 0 {
		t.Errorf("the archive was requested %d times, want none before the space check", got)
	}
}

func TestCheckTimeoutComesFromTheChannel(t *testing.T) {
	fx := newFixture(t)
	r := &partsRunner{}
	usePartsRunner(fx, r)
	ch := checkPartsChannel{basaltChannel: fx.basaltOf(), timeout: 30 * time.Second}
	end := runInstall(t, fx, ch)
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state %s, code %s: %s", end.State, end.Code, end.Message)
	}
	cmds := r.commands()
	if n := len(cmds); n != 2 {
		t.Fatalf("the runs = %d, want 2", n)
	}
	if cmds[1].Timeout != 30*time.Second {
		t.Errorf("doctor limit = %v, want 30s from the channel", cmds[1].Timeout)
	}
}

func TestCheckIsSkippedWhileAnInstanceRuns(t *testing.T) {
	for _, tc := range []struct {
		name     string
		busy     bool
		wantRuns int
		wantSkip bool
	}{
		{"idle machine runs the check", false, 2, false},
		{"busy machine skips the check", true, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.host.busy = tc.busy
			r := &partsRunner{}
			usePartsRunner(fx, r)
			ch := checkPartsChannel{basaltChannel: fx.basaltOf(), timeout: 2 * time.Minute, idleGPU: true}
			end := runInstall(t, fx, ch)
			if end.State != apitypes.EngineInstallDone {
				t.Fatalf("state %s, code %s: %s", end.State, end.Code, end.Message)
			}
			if n := len(r.commands()); n != tc.wantRuns {
				t.Errorf("the runs = %d, want %d", n, tc.wantRuns)
			}
			doctor := stepNamed(t, end, apitypes.EngineInstallStepDoctor)
			if (doctor.State == apitypes.EngineStepSkipped) != tc.wantSkip {
				t.Errorf("doctor step = %s, skipped want %v", doctor.State, tc.wantSkip)
			}
			if tc.wantSkip && doctor.Note == "" {
				t.Error("the skipped check has no note")
			}
			if len(fx.host.registered) != 1 {
				t.Errorf("registered %d copies, want the copy to be kept", len(fx.host.registered))
			}
		})
	}
}

func TestCheckLimitsAreChecked(t *testing.T) {
	for _, timeout := range []time.Duration{9 * time.Second, 16 * time.Minute} {
		fx := newFixture(t)
		r := &partsRunner{}
		usePartsRunner(fx, r)
		ch := checkPartsChannel{basaltChannel: fx.basaltOf(), timeout: timeout}
		end := runInstall(t, fx, ch)
		wantStop(t, end, apitypes.EngineInstallStepRelease, apitypes.InstallFailureInternal)
		if n := len(r.commands()); n != 0 {
			t.Errorf("timeout %v: the runs = %d, want none", timeout, n)
		}
	}
}

func TestInstallFactsAreChecked(t *testing.T) {
	cases := []struct {
		name  string
		facts InstallFacts
		ok    bool
	}{
		{"plain facts", InstallFacts{PackageBytes: 1 << 30, DiskBytes: 2 << 30, Minutes: 30, Hosts: []string{"pypi.org", "pypi.nvidia.com", "localhost"}}, true},
		{"no hosts", InstallFacts{}, true},
		{"negative package bytes", InstallFacts{PackageBytes: -1}, false},
		{"negative disk bytes", InstallFacts{DiskBytes: -1}, false},
		{"negative minutes", InstallFacts{Minutes: -1}, false},
		{"more than 16 hosts", InstallFacts{Hosts: make([]string, 17)}, false},
		{"a host with a path", InstallFacts{Hosts: []string{"pypi.org/simple"}}, false},
		{"a host with a port", InstallFacts{Hosts: []string{"pypi.org:443"}}, false},
		{"an empty host", InstallFacts{Hosts: []string{""}}, false},
		{"a host with a space", InstallFacts{Hosts: []string{"pypi .org"}}, false},
		{"a label too long", InstallFacts{Hosts: []string{strings.Repeat("a", 64) + ".org"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkInstallFacts(tc.facts)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok %v", err, tc.ok)
			}
			if err != nil {
				wantInstallCode(t, err, apitypes.InstallFailureInternal)
			}
		})
	}
}

func TestInstallFactsBoundsStopTheInstall(t *testing.T) {
	fx := newFixture(t)
	r := &partsRunner{}
	usePartsRunner(fx, r)
	ch := factsPartsChannel{basaltChannel: fx.basaltOf(), facts: InstallFacts{Hosts: []string{"bad host"}}}
	end := runInstall(t, fx, ch)
	wantStop(t, end, apitypes.EngineInstallStepRelease, apitypes.InstallFailureInternal)
	fx.assertNothingLeft()
}

func TestPlainInnerPath(t *testing.T) {
	for _, tc := range []struct {
		path string
		ok   bool
	}{
		{"bin/cudart64_13.dll", true},
		{"lib/x/y.dll", true},
		{"", false},
		{"/bin/x.dll", false},
		{"C:bin/x.dll", false},
		{"bin:stream/x.dll", false},
		{`bin\x.dll`, false},
		{"bin/../x.dll", false},
		{"../x.dll", false},
		{"bin//x.dll", false},
		{"bin/", false},
		{"bin/CON", false},
		{"bin/nul.dll", false},
		{"bin/x.", false},
		{"bin/x ", false},
		{"bin/a|b.dll", false},
		{"bin/" + strings.Repeat("a", 300), false},
	} {
		reason := plainInnerPath(tc.path)
		if (reason == "") != tc.ok {
			t.Errorf("plainInnerPath(%q) = %q, want ok %v", tc.path, reason, tc.ok)
		}
	}
}

func TestCheckInnerRefusesABadList(t *testing.T) {
	good := sumHex([]byte("x"))
	many := make([]InnerFile, maxInnerFiles+1)
	for i := range many {
		many[i] = InnerFile{Path: "bin/f" + string(rune('a'+i)) + ".dll", SHA256: good}
	}
	for _, tc := range []struct {
		name  string
		files []InnerFile
		code  string
	}{
		{"seventeen files", many, apitypes.InstallFailureManifestUnreadable},
		{"a name twice in another case", []InnerFile{{Path: "bin/A.dll", SHA256: good}, {Path: "BIN/a.dll", SHA256: good}}, apitypes.InstallFailureLayoutWrong},
		{"a missing hash", []InnerFile{{Path: "bin/a.dll"}}, apitypes.InstallFailureChecksumMissing},
		{"a short hash", []InnerFile{{Path: "bin/a.dll", SHA256: "abc"}}, apitypes.InstallFailureManifestUnreadable},
		{"a name that escapes", []InnerFile{{Path: "../a.dll", SHA256: good}}, apitypes.InstallFailureManifestUnreadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := checkInner(tc.files)
			wantInstallCode(t, err, tc.code)
		})
	}
}

func TestInnerFileWithTheRightHashInstalls(t *testing.T) {
	fx := newFixture(t)
	ch := innerPartsChannel{basaltChannel: fx.basaltOf(), inner: []InnerFile{
		{Path: "bin/basalt-vision.exe", SHA256: sumHex([]byte("invented sidecar"))},
	}}
	end := runInstall(t, fx, ch)
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state %s, code %s: %s", end.State, end.Code, end.Message)
	}
}

func TestInnerFileMismatchStopsTheUnpack(t *testing.T) {
	fx := newFixture(t)
	ch := innerPartsChannel{basaltChannel: fx.basaltOf(), inner: []InnerFile{
		{Path: "bin/basalt-vision.exe", SHA256: sumHex([]byte("other bytes"))},
	}}
	end := runInstall(t, fx, ch)
	wantStop(t, end, apitypes.EngineInstallStepUnpack, apitypes.InstallFailureHashMismatch)
	fx.assertNothingLeft()
}

func TestInnerFileMissingStopsTheUnpack(t *testing.T) {
	fx := newFixture(t)
	ch := innerPartsChannel{basaltChannel: fx.basaltOf(), inner: []InnerFile{
		{Path: "bin/absent.dll", SHA256: sumHex([]byte("x"))},
	}}
	end := runInstall(t, fx, ch)
	wantStop(t, end, apitypes.EngineInstallStepUnpack, apitypes.InstallFailureLayoutWrong)
	fx.assertNothingLeft()
}

func TestInnerFileLinkIsRefused(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"bin/real.dll": "invented"})
	if err := os.Symlink(filepath.Join(root, "bin", "real.dll"), filepath.Join(root, "bin", "link.dll")); err != nil {
		t.Skipf("this system does not make links: %v", err)
	}
	err := checkInnerFiles(root, []InnerFile{{Path: "bin/link.dll", SHA256: sumHex([]byte("invented"))}})
	wantInstallCode(t, err, apitypes.InstallFailureLayoutWrong)
}

func TestInnerFileOutsideTheArchiveIsRefused(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFiles(t, outside, map[string]string{"secret.dll": "invented"})
	if err := os.Symlink(outside, filepath.Join(root, "bin")); err != nil {
		t.Skipf("this system does not make links: %v", err)
	}
	err := checkInnerFiles(root, []InnerFile{{Path: "bin/secret.dll", SHA256: sumHex([]byte("invented"))}})
	wantInstallCode(t, err, apitypes.InstallFailureLayoutWrong)
}

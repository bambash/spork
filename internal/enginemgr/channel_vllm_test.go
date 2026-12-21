package enginemgr

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/vllm"
	"github.com/bambash/spork/internal/fetch"
)

// The tests of the vLLM channel run a release server of their own, the one of
// the llama.cpp tests. The release, its archive, its wheel and its requirement
// files are invented: the names follow the port's naming scheme, and the sizes
// and digests come from the bytes that the test makes. No test downloads a
// release or runs a program that a download gave: uv and the check are fakes.

const (
	vlVersion     = "0.2.2"
	vlTag         = "v0.2.2"
	vlPortVersion = "0.32.0"
	vlArchiveName = "vllm-for-rtx-spark-0.2.2-win_arm64.zip"
	vlWheelName   = "vllm-0.32.0+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl"
	vlUVVersion   = "0.14.0"
	vlUVPath      = "/uv/uv.zip"
	vlOwner       = "invented-owner"
	vlRepoName    = "vllm-port"
	vlPlatform    = "windows-arm64"
)

// vlGoodRequirements are the three requirement files of a good release.
func vlGoodRequirements() map[string]string {
	return map[string]string{
		vllm.ConstraintsFile:   "torch==2.14.0+cu134\nnumpy==2.2.0\n",
		vllm.RuntimeVendorFile: "torch==2.14.0+cu134\nflash-attn @ https://github.com/NVIDIA/pytorch-windows-ci/releases/download/v2.14.0/flash_attn-2.8.0-cp313-cp313-win_arm64.whl#sha256=" + strings.Repeat("a", 64) + "\n",
		vllm.RuntimeFile:       "numpy==2.2.0\nrequests==2.33.0\n",
	}
}

// vlManifest is a manifest of a good release.
func vlManifest() string {
	return fmt.Sprintf(`{"platform":{"python":"3.13"},"vllm":{"version":%q},`+
		`"requirements":{"constraints":%q,"runtime_vendor":%q,"runtime":%q}}`,
		vlPortVersion, vllm.ConstraintsFile, vllm.RuntimeVendorFile, vllm.RuntimeFile)
}

// vlWheelAsset is the invented wheel of the release, as the feed names it.
var vlWheelAsset = []byte("invented wheel of the release")

// vlSetup holds what a test changes of a good release.
type vlSetup struct {
	accepted bool
	// archiveDigest and wheelDigest are the digests that the feed gives. ""
	// means the digest of the bytes; "none" means no digest.
	archiveDigest, wheelDigest string
	// wheelInside is the wheel in the archive. Nil means the wheel asset.
	wheelInside []byte
	// noWheel leaves wheels/ out of the archive.
	noWheel bool
	// requirements replace the good requirement files, by path.
	requirements map[string]string
	// manifest replaces the good manifest when it is not "".
	manifest string
}

// vlFixture is a release server, the options of an Installer over it, and the
// records of its host.
type vlFixture struct {
	t       *testing.T
	srv     *lcServer
	layout  config.Layout
	host    *fakeHost
	runner  *vlRunner
	ended   chan apitypes.EngineInstall
	opts    InstallOptions
	archive []byte
	free    uint64
}

// newVLFixture makes a fixture with one release, v0.2.2, that the mutate
// function changes. Nil keeps the good release.
func newVLFixture(t *testing.T, mutate func(*vlSetup)) *vlFixture {
	t.Helper()
	s := vlSetup{accepted: true}
	if mutate != nil {
		mutate(&s)
	}
	srv := newLCServer(t)
	layout := config.Layout{Home: filepath.Join(t.TempDir(), "home")}
	fx := &vlFixture{
		t: t, srv: srv, layout: layout,
		host:   &fakeHost{driver: "621.12", runsOn: map[string]bool{}},
		runner: &vlRunner{started: make(chan struct{}, 4), release: make(chan struct{}), home: layout.Home, answer: vlGoodAnswer},
		ended:  make(chan apitypes.EngineInstall, 8),
		free:   1 << 40,
	}
	repo := srv.url("/" + vlOwner + "/" + vlRepoName)
	set := config.EngineRepo{Repo: repo}
	if s.accepted {
		set.Accepted = repo
	}
	cfg := config.Config{}
	cfg.Engines.Repos.VLLM = set
	if err := os.MkdirAll(filepath.Dir(layout.ConfigFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}

	inside := s.wheelInside
	if inside == nil {
		inside = vlWheelAsset
	}
	manifest := s.manifest
	if manifest == "" {
		manifest = vlManifest()
	}
	files := map[string]string{vllm.ManifestName: manifest}
	for path, text := range vlGoodRequirements() {
		files[path] = text
	}
	for path, text := range s.requirements {
		files[path] = text
	}
	if !s.noWheel {
		files["wheels/"+vlWheelName] = string(inside)
	}
	fx.archive = zipOf(t, files)
	srv.publishRelease(vlTag, false, false,
		lcFile{name: vlArchiveName, data: fx.archive, digest: s.archiveDigest},
		lcFile{name: vlWheelName, data: vlWheelAsset, digest: s.wheelDigest})

	uvZip := zipOf(t, map[string]string{"uv.exe": "invented uv"})
	srv.mu.Lock()
	srv.files[vlUVPath] = uvZip
	srv.mu.Unlock()

	space := func(string) (uint64, error) { return fx.free, nil }
	fopts := fetch.Options{HTTPClient: srv.srv.Client(), CacheDir: filepath.Join(layout.CacheDir(), "releases"), FreeSpace: space}
	online := fetch.New(fopts)
	fopts.Offline = true
	cached := fetch.New(fopts)
	fx.opts = InstallOptions{
		Layout: layout, Channels: []Channel{NewVLLMChannel(vllm.New(vllm.Options{BaseEnv: func() []string { return nil }}))},
		Host: fx.host, Fetch: online, Cached: cached, Runner: fx.runner, Platform: vlPlatform,
		UVPins: map[string]UVPin{vlPlatform: {Version: vlUVVersion, URL: srv.url(vlUVPath),
			Size: int64(len(uvZip)), SHA256: lcSum(uvZip), Exe: "uv.exe"}},
		LibraryPins: map[string]LibraryPin{},
		FreeSpace:   space,
		FreePort:    func() (int, error) { return testPort, nil },
		Environ:     vlEnviron,
		OnEnd:       func(j apitypes.EngineInstall) { fx.ended <- j },
	}
	return fx
}

// vlEnviron is the environment of the test process. It holds secrets, an
// index, a Python variable and the proxy settings, which only the proxy
// settings may reach a command.
func vlEnviron() []string {
	return []string{
		"PATH=invented-path", "HTTPS_PROXY=http://proxy.invalid:3128",
		"HF_TOKEN=invented-hf-token", "GITHUB_TOKEN=invented-github-token",
		"PYTHONPATH=invented-python-path", "UV_INDEX_URL=https://example.invalid/simple",
		"UV_EXTRA_INDEX_URL=https://example.invalid/extra", "PIP_INDEX_URL=https://example.invalid/pip",
		"VIRTUAL_ENV=invented-venv", "CONDA_PREFIX=invented-conda",
	}
}

// installer returns an Installer over the fixture, closed at the end of the test.
func (fx *vlFixture) installer() *Installer {
	fx.t.Helper()
	in, err := NewInstaller(fx.opts)
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.t.Cleanup(func() { _ = in.Close(context.Background()) })
	return in
}

// start starts an install of vlVersion, confirmed as the owner confirms it in
// the dialog, and returns the job as it starts. The tests of the refusal
// without a confirmation are in install_test.go.
func (fx *vlFixture) start(in *Installer) apitypes.EngineInstall {
	fx.t.Helper()
	job, err := in.Install(context.Background(), string(engine.VLLM), apitypes.EngineInstallRequest{Version: vlVersion, Confirm: true})
	if err != nil {
		fx.t.Fatalf("Install(%s): %v", vlVersion, err)
	}
	return job
}

// install starts an install of vlVersion and waits for it to end.
func (fx *vlFixture) install() apitypes.EngineInstall {
	fx.t.Helper()
	fx.start(fx.installer())
	return fx.wait()
}

// wait returns the next install that ended.
func (fx *vlFixture) wait() apitypes.EngineInstall {
	fx.t.Helper()
	select {
	case j := <-fx.ended:
		return j
	case <-time.After(60 * time.Second):
		fx.t.Fatal("the install did not end")
	}
	return apitypes.EngineInstall{}
}

// versionFolder is the version folder of the test release.
func (fx *vlFixture) versionFolder() string {
	return filepath.Join(fx.layout.EnginesDir(), string(engine.VLLM), vlVersion)
}

// assertNothingLeft fails when the install left the version folder, the
// staging folder or a copy in the record.
func (fx *vlFixture) assertNothingLeft() {
	fx.t.Helper()
	if _, err := os.Lstat(fx.versionFolder()); err == nil {
		fx.t.Errorf("the version folder %s stays", vlVersion)
	}
	entries, err := os.ReadDir(filepath.Join(fx.layout.EnginesDir(), stagingName))
	if err == nil && len(entries) > 0 {
		fx.t.Errorf("the staging folder holds %d entries", len(entries))
	}
	if len(fx.host.registered) != 0 {
		fx.t.Errorf("a failed install registered %d copies", len(fx.host.registered))
	}
}

// vlRunner stands in for uv and for the port's check. The uv commands are
// numbered in the order they run. The failAt-th one exits 1, and the hold-th
// one waits until the test releases it or its context ends. The check is the
// last program, and it exits with doctorExit.
type vlRunner struct {
	mu         sync.Mutex
	cmds       []Command
	uvRuns     int
	failAt     int
	hold       int
	doctorExit int
	// answer is the standard output of the check.
	answer  string
	started chan struct{}
	release chan struct{}
	// home is the folder that the fake environment names in pyvenv.cfg.
	home string
	// noPyvenv leaves pyvenv.cfg out of the environment, so the probe is broken.
	noPyvenv bool
}

// Run answers the fake commands. A uv command creates the files of the
// environment when it is the venv command and ends well.
func (r *vlRunner) Run(ctx context.Context, c Command) (RunResult, error) {
	r.mu.Lock()
	r.cmds = append(r.cmds, c)
	isUV := filepath.Base(c.Program) == "uv.exe"
	if !isUV {
		exit := r.doctorExit
		r.mu.Unlock()
		return RunResult{ExitCode: exit, Tail: []string{"invented check output"}, Stdout: []byte(r.answer)}, nil
	}
	r.uvRuns++
	n := r.uvRuns
	r.mu.Unlock()
	if r.hold > 0 && n == r.hold {
		r.started <- struct{}{}
		select {
		case <-r.release:
		case <-ctx.Done():
			return RunResult{}, ctx.Err()
		}
	}
	if n == r.failAt {
		return RunResult{ExitCode: 1, Tail: []string{"invented failure of uv"}}, nil
	}
	if c.Args[0] == "venv" {
		if err := vlMakeVenv(c.Args[len(c.Args)-1], r.home, !r.noPyvenv); err != nil {
			return RunResult{}, err
		}
	}
	return RunResult{ExitCode: 0, Tail: []string{"invented uv output"}}, nil
}

// vlMakeVenv writes the files that the port's probe reads: the Python with an
// Arm64 header, pyvenv.cfg, the vllm record and the torch libraries. The home
// is the folder that pyvenv.cfg names, and it exists.
func vlMakeVenv(venv, home string, pyvenv bool) error {
	scripts := filepath.Join(venv, "Scripts")
	site := filepath.Join(venv, "Lib", "site-packages")
	files := map[string][]byte{
		filepath.Join(scripts, "python.exe"):                                vlArm64Exe(),
		filepath.Join(scripts, "vllm.exe"):                                  []byte("invented program"),
		filepath.Join(venv, "pyvenv.cfg"):                                   []byte("home = " + home + "\nversion = 3.13.4\n"),
		filepath.Join(site, "vllm-"+vlPortVersion+".dist-info", "METADATA"): []byte("Metadata-Version: 2.1\nName: vllm\nVersion: " + vlPortVersion + "\n\n"),
		filepath.Join(site, "torch", "lib", "cudart64_13.dll"):              []byte("invented"),
		filepath.Join(site, "torch", "lib", "cublas64_13.dll"):              []byte("invented"),
		filepath.Join(site, "vllm", "__init__.py"):                          []byte("invented"),
	}
	if !pyvenv {
		delete(files, filepath.Join(venv, "pyvenv.cfg"))
	}
	for p, data := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// vlArm64Exe returns the first bytes of a PE file for Arm64: the DOS header,
// the PE signature at 64 and the machine field 0xAA64.
func vlArm64Exe() []byte {
	b := make([]byte, 128)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[60:64], 64)
	copy(b[64:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[68:70], 0xAA64)
	return b
}

// vlCommands returns the commands that the runner saw, in order.
func vlCommands(r *vlRunner) []Command {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.cmds)
}

func TestVLLMInstallSteps(t *testing.T) {
	fx := newVLFixture(t, nil)
	job := fx.install()
	if job.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, step %s, code %s: %s", job.State, job.FailedStep, job.Code, job.Message)
	}
	cmds := vlCommands(fx.runner)
	if len(cmds) != 4 {
		t.Fatalf("the runner saw %d commands, want 4 (venv, vendor, dependencies, check)", len(cmds))
	}
	venv := filepath.Join(fx.versionFolder(), ".venv")
	py := filepath.Join(venv, "Scripts", "python.exe")
	uvExe := cmds[0].Program
	want := [][]string{
		{"venv", "--no-project", "--no-config", "--python", vllm.PythonRequest, venv},
		{"pip", "install", "--python", py, "--no-config", "--only-binary=:all:",
			"-c", filepath.FromSlash(vllm.ConstraintsFile), "--default-index", vllm.NvidiaIndex, "--index-strategy", "first-index",
			"--no-deps", "-r", filepath.FromSlash(vllm.RuntimeVendorFile)},
		{"pip", "install", "--python", py, "--no-config", "--only-binary=:all:",
			"-c", filepath.FromSlash(vllm.ConstraintsFile), "-c", filepath.FromSlash(vllm.RuntimeFile),
			"--default-index", vllm.PyPIIndex, "--index-strategy", "first-index",
			filepath.Join("wheels", vlWheelName)},
	}
	for i, w := range want {
		if !slices.Equal(cmds[i].Args, w) {
			t.Errorf("command %d args = %q, want %q", i+1, cmds[i].Args, w)
		}
		if cmds[i].Program != uvExe || cmds[i].Dir != fx.versionFolder() {
			t.Errorf("command %d runs %q in %q, want uv in the version folder", i+1, cmds[i].Program, cmds[i].Dir)
		}
	}
	check := cmds[3]
	if check.Program != py || !slices.Equal(check.Args, vllm.CheckArgs()) {
		t.Errorf("check = %q %q, want the Python of the environment with %q", check.Program, check.Args, vllm.CheckArgs())
	}
	if len(fx.host.registered) != 1 {
		t.Fatalf("registered %d copies, want 1", len(fx.host.registered))
	}
	m := fx.host.registered[0].Managed
	if m.Archive != vlArchiveName || m.ArchiveSHA256 != lcSum(fx.archive) {
		t.Errorf("archive = %q %q, want %q and its digest", m.Archive, m.ArchiveSHA256, vlArchiveName)
	}
	if m.Wheel != vlWheelName || m.WheelSHA256 != lcSum(vlWheelAsset) {
		t.Errorf("wheel = %q %q, want %q and its digest", m.Wheel, m.WheelSHA256, vlWheelName)
	}
	if !slices.Equal(m.Indexes, []string{vllm.NvidiaIndex, vllm.PyPIIndex}) {
		t.Errorf("indexes = %q", m.Indexes)
	}
	if m.UVVersion != vlUVVersion || m.Check != checkPassed || m.Checksum != apitypes.EngineChecksumForge || m.Channel != vllmSource {
		t.Errorf("record = uv %q, check %q, checksum %q, channel %q", m.UVVersion, m.Check, m.Checksum, m.Channel)
	}
}

func TestVLLMInstallEnvHasNoSecrets(t *testing.T) {
	fx := newVLFixture(t, nil)
	if job := fx.install(); job.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s", job.State, job.Code)
	}
	banned := []string{"HF_TOKEN", "GITHUB_TOKEN", "PYTHONPATH", "UV_INDEX_URL", "UV_EXTRA_INDEX_URL", "PIP_INDEX_URL", "VIRTUAL_ENV", "CONDA_PREFIX"}
	cmds := vlCommands(fx.runner)
	if len(cmds) == 0 {
		t.Fatal("no command ran")
	}
	for i, c := range cmds {
		// The check is the port's own program, so only uv is held to the rule.
		uvCommand := filepath.Base(c.Program) == "uv.exe"
		for _, entry := range c.Env {
			name, _, _ := strings.Cut(entry, "=")
			if slices.Contains(banned, name) || (uvCommand && (strings.HasPrefix(name, "PYTHON") || strings.HasPrefix(name, "PIP_") || strings.HasPrefix(name, "CONDA_"))) {
				t.Errorf("command %d has %s", i+1, name)
			}
		}
	}
	if v, ok := envValue(cmds[0].Env, "HTTPS_PROXY"); !ok || v != "http://proxy.invalid:3128" {
		t.Errorf("the proxy setting does not reach uv")
	}
}

func TestVLLMNotAcceptedStopsBeforeDownload(t *testing.T) {
	fx := newVLFixture(t, func(s *vlSetup) { s.accepted = false })
	job := fx.install()
	wantInstallStop(t, job, "release", apitypes.InstallFailureRepoNotAccepted)
	if hits := fx.srv.hitsOf("/dl/" + vlTag + "/" + vlArchiveName); hits != 0 {
		t.Errorf("the archive was requested %d times", hits)
	}
	fx.assertNothingLeft()
}

func TestVLLMNoDigestStops(t *testing.T) {
	cases := []struct {
		name string
		set  func(*vlSetup)
	}{
		{"archive", func(s *vlSetup) { s.archiveDigest = "none" }},
		{"wheel", func(s *vlSetup) { s.wheelDigest = "none" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newVLFixture(t, c.set)
			job := fx.install()
			wantInstallStop(t, job, "release", apitypes.InstallFailureChecksumMissing)
			if hits := fx.srv.hitsOf("/dl/" + vlTag + "/" + vlArchiveName); hits != 0 {
				t.Errorf("the archive was requested %d times", hits)
			}
			fx.assertNothingLeft()
		})
	}
}

func TestVLLMWheelDigestMismatch(t *testing.T) {
	fx := newVLFixture(t, func(s *vlSetup) { s.wheelInside = []byte("another wheel") })
	job := fx.install()
	wantInstallStop(t, job, "unpack", apitypes.InstallFailureHashMismatch)
	if n := len(vlCommands(fx.runner)); n != 0 {
		t.Errorf("the runner ran %d times, want none", n)
	}
	fx.assertNothingLeft()
}

func TestVLLMRequirementRefused(t *testing.T) {
	fx := newVLFixture(t, func(s *vlSetup) {
		s.requirements = map[string]string{
			vllm.RuntimeFile: "numpy==2.2.0\n--extra-index-url https://example.invalid/simple\n",
		}
	})
	job := fx.install()
	wantInstallStop(t, job, "unpack", apitypes.InstallFailureRequirementsRefused)
	if n := len(vlCommands(fx.runner)); n != 0 {
		t.Errorf("the runner ran %d times, want none", n)
	}
	fx.assertNothingLeft()
}

func TestVLLMEachStepFailureLeavesNoFolder(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*vlSetup)
		fx    func(*vlFixture)
		step  string
		code  string
	}{
		{name: "layout", setup: func(s *vlSetup) { s.noWheel = true }, step: "unpack", code: apitypes.InstallFailureLayoutWrong},
		{name: "space", fx: func(fx *vlFixture) { fx.free = 1 }, step: "preflight", code: apitypes.InstallFailureNoSpace},
		{name: "venv", fx: func(fx *vlFixture) { fx.runner.failAt = 1 }, step: "environment", code: apitypes.InstallFailureEnvFailed},
		{name: "packages", fx: func(fx *vlFixture) { fx.runner.failAt = 3 }, step: "environment", code: apitypes.InstallFailureEnvFailed},
		{name: "check", fx: func(fx *vlFixture) { fx.runner.doctorExit = 1 }, step: "doctor", code: apitypes.InstallFailureDoctorFailed},
		{name: "download", fx: func(fx *vlFixture) { fx.srv.unpublish("/dl/" + vlTag + "/" + vlArchiveName) }, step: "download", code: apitypes.InstallFailureDownload},
		{name: "uv", fx: func(fx *vlFixture) {
			pin := fx.opts.UVPins[vlPlatform]
			pin.SHA256 = strings.Repeat("0", 64)
			fx.opts.UVPins[vlPlatform] = pin
		}, step: "uv", code: apitypes.InstallFailureUVVerify},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newVLFixture(t, c.setup)
			if c.fx != nil {
				c.fx(fx)
			}
			job := fx.install()
			wantInstallStop(t, job, c.step, c.code)
			fx.assertNothingLeft()
		})
	}
}

func TestVLLMCancelDuringEnvironment(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.runner.hold = 2
	in := fx.installer()
	job := fx.start(in)
	select {
	case <-fx.runner.started:
	case <-time.After(60 * time.Second):
		t.Fatal("the environment did not start")
	}
	if _, err := in.Cancel(context.Background(), string(engine.VLLM), job.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallCancelled {
		t.Fatalf("state = %s, code %s", end.State, end.Code)
	}
	fx.assertNothingLeft()
}

func TestVLLMResumeKeepsCache(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.runner.failAt = 2
	cache := filepath.Join(fx.layout.CacheDir(), "uv", "kept.txt")
	python := filepath.Join(fx.layout.ToolsDir(), "python", "kept.txt")
	for _, p := range []string{cache, python} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("kept"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	job := fx.install()
	wantInstallStop(t, job, "environment", apitypes.InstallFailureEnvFailed)
	for _, p := range []string{cache, python} {
		if data, err := os.ReadFile(p); err != nil || string(data) != "kept" {
			t.Errorf("%s changed: %q, %v", p, data, err)
		}
	}
	// A second try of the same version keeps the same folders and the files in
	// them, and then it ends well.
	cacheDir, pythonDir := filepath.Dir(cache), filepath.Dir(python)
	beforeCache, err := os.Stat(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	beforePython, err := os.Stat(pythonDir)
	if err != nil {
		t.Fatal(err)
	}
	fx.runner.failAt = 0
	if again := fx.install(); again.State != apitypes.EngineInstallDone {
		t.Fatalf("the second try: state %s, code %s (%s)", again.State, again.Code, again.Message)
	}
	if after, err := os.Stat(cacheDir); err != nil || !os.SameFile(beforeCache, after) {
		t.Error("the uv cache folder is not the same folder after the second try")
	}
	if after, err := os.Stat(pythonDir); err != nil || !os.SameFile(beforePython, after) {
		t.Error("the managed Python folder is not the same folder after the second try")
	}
	if data, err := os.ReadFile(cache); err != nil || string(data) != "kept" {
		t.Errorf("the uv cache file changed after the second try: %q, %v", data, err)
	}
}

func TestVLLMNoSpace(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.free = 1 << 30
	job := fx.install()
	wantInstallStop(t, job, "preflight", apitypes.InstallFailureNoSpace)
	if !strings.Contains(job.Message, "about 10 GB") {
		t.Errorf("message %q does not name the 10 GB of the environment", job.Message)
	}
	if hits := fx.srv.hitsOf("/dl/" + vlTag + "/" + vlArchiveName); hits != 0 {
		t.Errorf("the archive was requested %d times", hits)
	}
}

func TestVLLMCheckSkippedWhileBusy(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.host.busy = true
	job := fx.install()
	if job.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s", job.State, job.Code)
	}
	var skipped bool
	for _, s := range job.Steps {
		if s.Name == apitypes.EngineInstallStepDoctor && s.State == apitypes.EngineStepSkipped {
			skipped = true
		}
	}
	if !skipped {
		t.Error("the check step is not skipped")
	}
	for _, c := range vlCommands(fx.runner) {
		if strings.HasSuffix(c.Program, "python.exe") {
			t.Errorf("the check ran: %q", c.Program)
		}
	}
	if len(fx.host.registered) != 1 || fx.host.registered[0].Managed.Check != checkNotRun {
		t.Errorf("the record does not say that the check did not run")
	}
}

func TestVLLMCheckFailedFailsInstall(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.runner.doctorExit = 3
	job := fx.install()
	wantInstallStop(t, job, "doctor", apitypes.InstallFailureDoctorFailed)
	fx.assertNothingLeft()
}

func TestVLLMProbeAfterInstall(t *testing.T) {
	fx := newVLFixture(t, nil)
	if job := fx.install(); job.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s", job.State, job.Code)
	}
	if len(fx.host.registered) != 1 {
		t.Fatalf("registered %d copies, want 1", len(fx.host.registered))
	}
	got := fx.host.registered[0]
	want := filepath.Join(fx.versionFolder(), ".venv", "Scripts", "vllm.exe")
	if got.Executable != want || got.Root != fx.versionFolder() || got.Health != engine.HealthOK {
		t.Errorf("probe = %q in %q, health %q; want %q in the version folder, healthy", got.Executable, got.Root, got.Health, want)
	}
}

func TestVLLMHomeWithQuoteStopsBeforeDownload(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.layout = config.Layout{Home: filepath.Join(t.TempDir(), "it's home")}
	fx.opts.Layout = fx.layout
	if err := os.MkdirAll(filepath.Dir(fx.layout.ConfigFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(fx.layout.ConfigFile(), vlRepoConfig(fx.srv)); err != nil {
		t.Fatal(err)
	}
	job := fx.install()
	wantInstallStop(t, job, "preflight", apitypes.InstallFailurePreflight)
	if strings.Contains(job.Message, fx.layout.Home) || !strings.Contains(job.Message, "character") {
		t.Errorf("message %q names the path or does not name the character", job.Message)
	}
	if hits := fx.srv.hitsOf("/dl/" + vlTag + "/" + vlArchiveName); hits != 0 {
		t.Errorf("the archive was requested %d times", hits)
	}
}

// wantInstallStop checks that an install ended failed at the step with the code.
func wantInstallStop(t *testing.T, job apitypes.EngineInstall, step, code string) {
	t.Helper()
	if job.State != apitypes.EngineInstallFailed || job.FailedStep != step || job.Code != code {
		t.Fatalf("state %s, step %s, code %s (%s); want failed at %s with %s",
			job.State, job.FailedStep, job.Code, job.Message, step, code)
	}
}

// vlRepoConfig returns a config that follows the release server as the vLLM
// repository, accepted, so no test reads the default repository.
func vlRepoConfig(srv *lcServer) config.Config {
	repo := srv.url("/" + vlOwner + "/" + vlRepoName)
	cfg := config.Config{}
	cfg.Engines.Repos.VLLM = config.EngineRepo{Repo: repo, Accepted: repo}
	return cfg
}

// TestVLLMUVEnvKeepsTheSharedNames checks that the environment of the generic
// uv step keeps the proxy and certificate names of the port's install, and
// nothing else of the base environment that the port refuses.
func TestVLLMUVEnvKeepsTheSharedNames(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	var base []string
	for _, name := range engine.InstallInheritedNames() {
		base = append(base, name+"=invented")
	}
	base = append(base, "HF_TOKEN=invented", "UV_INDEX_URL=invented", "PIP_INDEX_URL=invented")
	env, err := uvEnv(base, layout)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range engine.InstallInheritedNames() {
		if _, ok := envValue(env, name); !ok {
			t.Errorf("uvEnv drops %s, which the port's install keeps", name)
		}
	}
	for _, name := range []string{"HF_TOKEN", "UV_INDEX_URL", "PIP_INDEX_URL"} {
		if _, ok := envValue(env, name); ok {
			t.Errorf("uvEnv keeps %s", name)
		}
	}
}

// TestVLLMReleaseWithoutDigestIsNotListed checks that a release whose wheel
// has no digest is neither listed nor the newest, so "newest" never picks it.
func TestVLLMReleaseWithoutDigestIsNotListed(t *testing.T) {
	fx := newVLFixture(t, func(s *vlSetup) { s.wheelDigest = "none" })
	list, err := fx.installer().Releases(context.Background(), string(engine.VLLM), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Releases) != 0 || list.Latest != "" {
		t.Errorf("listed %d releases, newest %q; want none", len(list.Releases), list.Latest)
	}
}

// TestVLLMReleaseWithDigestsIsListedAsNewest checks the list of a good release.
func TestVLLMReleaseWithDigestsIsListedAsNewest(t *testing.T) {
	fx := newVLFixture(t, nil)
	list, err := fx.installer().Releases(context.Background(), string(engine.VLLM), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Releases) != 1 || list.Latest != vlVersion {
		t.Fatalf("listed %d releases, newest %q; want one release, %s", len(list.Releases), list.Latest, vlVersion)
	}
	if e := list.Releases[0]; !e.Installable || e.Blocked != "" || e.ArchiveBytes <= 0 {
		t.Errorf("release = %+v, want installable with its archive size", e)
	}
}

// vlGoodAnswer is the answer of a check that passed, in the form the port gives.
const vlGoodAnswer = `{"ok": true, "checks": [{"name": "python", "ok": true, "detail": "invented"}]}`

// TestVLLMCheckAnswerNotOKFailsTheInstall checks that an answer that says not
// ok fails the install, even when the exit code is 0, and leaves no folder.
func TestVLLMCheckAnswerNotOKFailsTheInstall(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.runner.answer = `{"ok": false, "checks": [{"name": "python", "ok": false, "detail": "invented"}]}`
	job := fx.install()
	wantInstallStop(t, job, "doctor", apitypes.InstallFailureDoctorFailed)
	if !strings.Contains(job.Detail, "self_check_python") {
		t.Errorf("detail %q does not name the failed check", job.Detail)
	}
	fx.assertNothingLeft()
}

// TestVLLMCheckAnswerUnreadableFailsTheInstall checks that an exit code 0 with
// text that is not the answer fails the install, and leaves no folder.
func TestVLLMCheckAnswerUnreadableFailsTheInstall(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.runner.answer = "the check printed something else"
	job := fx.install()
	wantInstallStop(t, job, "doctor", apitypes.InstallFailureDoctorFailed)
	fx.assertNothingLeft()
}

// TestVLLMCheckAnswerOKRecordsPassed checks that an answer that says ok records
// the check as passed.
func TestVLLMCheckAnswerOKRecordsPassed(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.runner.answer = vlGoodAnswer
	job := fx.install()
	if job.State != apitypes.EngineInstallDone {
		t.Fatalf("state %s, code %s (%s)", job.State, job.Code, job.Message)
	}
	if len(fx.host.registered) != 1 || fx.host.registered[0].Managed.Check != checkPassed {
		t.Errorf("the record does not say that the check passed")
	}
}

// TestVLLMExactNamesReachEachCommand checks the names of the environment that
// reach each uv command and the check of the port: no other name reaches them.
func TestVLLMExactNamesReachEachCommand(t *testing.T) {
	fx := newVLFixture(t, nil)
	if job := fx.install(); job.State != apitypes.EngineInstallDone {
		t.Fatalf("state %s, code %s (%s)", job.State, job.Code, job.Message)
	}
	cmds := vlCommands(fx.runner)
	if len(cmds) != 4 {
		t.Fatalf("the runner saw %d commands, want 4", len(cmds))
	}
	wantUV := []string{"HTTPS_PROXY", "NO_COLOR", "PATH", "UV_CACHE_DIR", "UV_NO_CONFIG",
		"UV_NO_PROGRESS", "UV_PYTHON_INSTALL_DIR", "UV_PYTHON_PREFERENCE"}
	wantCheck := []string{"HF_HUB_OFFLINE", "PATH", "PYTHONIOENCODING", "PYTHONUNBUFFERED",
		"VLLM_ENGINE_READY_TIMEOUT_S", "VLLM_NO_USAGE_STATS"}
	for i, c := range cmds {
		want := wantUV
		if i == 3 {
			want = wantCheck
		}
		if got := envNames(c.Env); !slices.Equal(got, want) {
			t.Errorf("command %d names = %q, want %q", i+1, got, want)
		}
	}
}

// envNames returns the sorted names of NAME=value entries.
func envNames(env []string) []string {
	var names []string
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// badUVEnvChannel is the vLLM channel with an environment for uv that names
// an index, which the install must refuse.
type badUVEnvChannel struct{ vllmChannel }

func (c badUVEnvChannel) uvEnvironment(base []string, layout config.Layout) ([]string, error) {
	env, err := c.vllmChannel.uvEnvironment(base, layout)
	return append(env, "UV_INDEX_URL=https://example.invalid/simple"), err
}

// TestCommandEnvRefusesANameOutsideTheList checks that an environment of uv
// that a channel gives with a name outside the list stops the install before uv
// runs, and that the message names the variable and no value.
func TestCommandEnvRefusesANameOutsideTheList(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	in := &Installer{environ: vlEnviron, layout: layout}
	w := &work{in: in}
	_, err := w.commandEnv(badUVEnvChannel{})
	if err == nil {
		t.Fatal("the environment with UV_INDEX_URL was accepted")
	}
	if !strings.Contains(err.Error(), "UV_INDEX_URL") || strings.Contains(err.Error(), "example.invalid") {
		t.Errorf("message %q does not name the variable alone", err)
	}
	var coded interface{ InstallCode() string }
	if !errors.As(err, &coded) || coded.InstallCode() != apitypes.InstallFailureInternal {
		t.Errorf("error %v has no internal code", err)
	}
}

// TestVLLMBrokenProbeLeavesNoFolder checks that a copy that the probe reports
// as broken fails the install at register, and leaves no version folder.
func TestVLLMBrokenProbeLeavesNoFolder(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.runner.noPyvenv = true
	job := fx.install()
	wantInstallStop(t, job, "register", apitypes.InstallFailureCopyBroken)
	fx.assertNothingLeft()
}

// TestVLLMFailedRegisterLeavesNoFolder checks that a register that fails before
// it records the copy leaves no version folder.
func TestVLLMFailedRegisterLeavesNoFolder(t *testing.T) {
	fx := newVLFixture(t, nil)
	fx.host.registerFails = true
	job := fx.install()
	wantInstallStop(t, job, "register", apitypes.InstallFailureRegister)
	fx.assertNothingLeft()
}

package enginemgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/fetch"
)

// The tests of the llama.cpp channel run a release server of their own. Its
// releases, archives and checksum files are invented: the names follow the
// publishers' naming scheme, and the sizes and digests are made up by the
// test. No test reaches the network or runs a program that a download gave.

const (
	lcUpstreamBuild = "b13504"
	lcUnslothBuild  = "b13171-mix-ed41b12"
	lcUnslothCommit = "ed41b12a0c3d4e5f60718293a4b5c6d7e8f90a1b"
	lcUpstreamText  = "version: 1.2.0-dev (build 13504, commit 53e4a1aa6)"
	lcUnslothText   = "version: 1.2.0-dev (build 13171, commit ed41b12a0)"
	lcProgramName   = "llama-server.exe"
)

// lcFile is a file of a release. An empty digest means the digest of data; the
// text "none" means that the release gives no digest.
type lcFile struct {
	name   string
	data   []byte
	digest string
	// url, when set, is the address the feed gives instead of the server path.
	url string
}

// lcServer serves a release feed and the files of its releases over TLS.
type lcServer struct {
	t   *testing.T
	srv *httptest.Server

	mu      sync.Mutex
	feed    []map[string]any
	files   map[string][]byte
	hits    map[string]int
	holds   map[string]chan struct{}
	started chan string
}

func newLCServer(t *testing.T) *lcServer {
	t.Helper()
	s := &lcServer{t: t, files: map[string][]byte{}, hits: map[string]int{},
		holds: map[string]chan struct{}{}, started: make(chan string, 8)}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(s.serve))
	// Cleanups run last first: a held answer ends before the server closes.
	t.Cleanup(s.srv.Close)
	t.Cleanup(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for path, hold := range s.holds {
			close(hold)
			delete(s.holds, path)
		}
	})
	return s
}

// serve answers the release feed and the files. A held path waits until the
// request ends.
func (s *lcServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.hits[r.URL.Path]++
	hold := s.holds[r.URL.Path]
	data, ok := s.files[r.URL.Path]
	feed := s.feed
	s.mu.Unlock()
	if feed == nil {
		feed = []map[string]any{}
	}
	if strings.HasSuffix(r.URL.Path, "/releases") {
		body, err := json.Marshal(feed)
		if err != nil {
			s.t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	if hold != nil {
		s.started <- r.URL.Path
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(data)))
}

// hold makes each request for path wait until the test lets it go.
func (s *lcServer) hold(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holds[path] = make(chan struct{})
}

// hitsOf returns the number of requests for path.
func (s *lcServer) hitsOf(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// publish adds a release to the feed and serves its files. A file of a
// release is served at /dl/<tag>/<name>.
func (s *lcServer) publish(tag string, prerelease bool, files ...lcFile) {
	s.t.Helper()
	s.publishRelease(tag, prerelease, false, files...)
}

// publishRelease is publish with the draft mark that the feed may give.
func (s *lcServer) publishRelease(tag string, prerelease, draft bool, files ...lcFile) {
	var assets []map[string]any
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range files {
		path := "/dl/" + tag + "/" + f.name
		s.files[path] = f.data
		asset := map[string]any{
			"name": f.name, "size": len(f.data), "browser_download_url": s.srv.URL + path,
		}
		if f.url != "" {
			asset["browser_download_url"] = f.url
		}
		switch f.digest {
		case "none":
		case "":
			asset["digest"] = "sha256:" + lcSum(f.data)
		default:
			asset["digest"] = f.digest
		}
		assets = append(assets, asset)
	}
	s.feed = append(s.feed, map[string]any{
		"tag_name": tag, "name": tag, "draft": draft, "prerelease": prerelease,
		"published_at": time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
		"body":         "invented notes", "assets": assets,
	})
}

// unpublish removes the file at path from the server, and keeps it in the feed.
func (s *lcServer) unpublish(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, path)
}

// url returns the address of a path of the server.
func (s *lcServer) url(path string) string { return s.srv.URL + path }

// lcSum returns the SHA-256 of data in lower-case hexadecimal.
func lcSum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// lcProgramFiles are the files of a program archive, invented.
func lcProgramFiles() map[string]string {
	return map[string]string{lcProgramName: "invented program", "llama-server-impl.dll": "invented", "ggml-cuda.dll": "invented"}
}

// lcRuntimeFiles are the CUDA runtime files, invented.
func lcRuntimeFiles() map[string]string {
	return map[string]string{"cudart64_13.dll": "invented", "cublas64_13.dll": "invented", "cublasLt64_13.dll": "invented"}
}

// lcUpstreamFiles returns the release files of an upstream build: a program
// archive and the runtime archive of the same CUDA version.
func lcUpstreamFiles(t *testing.T, tag string) []lcFile {
	return []lcFile{
		{name: "llama-" + tag + "-bin-win-cuda-13.5-arm64.zip", data: zipOf(t, lcProgramFiles())},
		{name: "cudart-llama-bin-win-cuda-13.5-arm64.zip", data: zipOf(t, lcRuntimeFiles())},
	}
}

// lcFixture is a release server, the options of an Installer over it, and the
// records of its host.
type lcFixture struct {
	t      *testing.T
	srv    *lcServer
	layout config.Layout
	host   *fakeHost
	runner *lcRunner
	ended  chan apitypes.EngineInstall
	opts   InstallOptions
	repo   string
}

// newLCFixture makes a fixture for the repository of owner. The repository is
// on the release server, so it is a repository of a forge; accepted says
// whether the owner accepted it.
func newLCFixture(t *testing.T, owner string, accepted bool, text string) *lcFixture {
	t.Helper()
	srv := newLCServer(t)
	layout := config.Layout{Home: filepath.Join(t.TempDir(), "home")}
	repo := srv.url("/" + owner + "/llama.cpp")
	cfg := config.Config{}
	set := config.EngineRepo{Repo: repo}
	if accepted {
		set.Accepted = repo
	}
	cfg.Engines.Repos.LlamaCpp = set
	if err := os.MkdirAll(filepath.Dir(layout.ConfigFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	fx := &lcFixture{
		t: t, srv: srv, layout: layout, repo: repo,
		host:   &fakeHost{driver: "621.12", runsOn: map[string]bool{}},
		runner: &lcRunner{text: text},
		ended:  make(chan apitypes.EngineInstall, 8),
	}
	space := func(string) (uint64, error) { return 1 << 40, nil }
	fopts := fetch.Options{HTTPClient: srv.srv.Client(), CacheDir: filepath.Join(layout.CacheDir(), "releases"), FreeSpace: space}
	online := fetch.New(fopts)
	fopts.Offline = true
	cached := fetch.New(fopts)
	adapter := llamacpp.New(llamacpp.Deps{Runner: lcProgram{text: text}, Environ: func() []string { return nil }})
	fx.opts = InstallOptions{
		Layout: layout, Channels: []Channel{NewLlamaCppChannel(adapter)}, Host: fx.host,
		Fetch: online, Cached: cached, Runner: fx.runner, Platform: "windows-arm64",
		FreeSpace: space, FreePort: func() (int, error) { return testPort, nil },
		Environ: func() []string { return []string{"PATH=search-folders", "LLAMA_API_KEY=invented-key"} },
		OnEnd:   func(j apitypes.EngineInstall) { fx.ended <- j },
	}
	return fx
}

// installer returns an Installer over the fixture, closed at the end of the test.
func (fx *lcFixture) installer() *Installer {
	fx.t.Helper()
	in, err := NewInstaller(fx.opts)
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.t.Cleanup(func() { _ = in.Close(context.Background()) })
	return in
}

// install starts an install of version and waits for it to end.
func (fx *lcFixture) install(version string) apitypes.EngineInstall {
	fx.t.Helper()
	in := fx.installer()
	if _, err := in.Install(context.Background(), string(engine.LlamaCpp), apitypes.EngineInstallRequest{Version: version}); err != nil {
		fx.t.Fatalf("Install(%s): %v", version, err)
	}
	return fx.wait()
}

// wait returns the next install that ended.
func (fx *lcFixture) wait() apitypes.EngineInstall {
	fx.t.Helper()
	select {
	case j := <-fx.ended:
		return j
	case <-time.After(60 * time.Second):
		fx.t.Fatal("the install did not end")
	}
	return apitypes.EngineInstall{}
}

// assertNothingLeft fails when the install left a version folder or staging
// files behind.
func (fx *lcFixture) assertNothingLeft(version string) {
	fx.t.Helper()
	if _, err := os.Lstat(filepath.Join(fx.layout.EnginesDir(), string(engine.LlamaCpp), version)); err == nil {
		fx.t.Errorf("the version folder of %s stays", version)
	}
	entries, err := os.ReadDir(filepath.Join(fx.layout.EnginesDir(), stagingName))
	if err == nil && len(entries) > 0 {
		fx.t.Errorf("the staging folder holds %d entries", len(entries))
	}
	if len(fx.host.registered) != 0 {
		fx.t.Errorf("a failed install registered %d copies", len(fx.host.registered))
	}
}

// lcRunner is the doctor of the installs. It answers --version and records
// each run.
type lcRunner struct {
	mu   sync.Mutex
	cmds []Command
	text string
}

func (r *lcRunner) Run(_ context.Context, c Command) (RunResult, error) {
	r.mu.Lock()
	r.cmds = append(r.cmds, c)
	r.mu.Unlock()
	if len(c.Args) != 1 || c.Args[0] != "--version" {
		return RunResult{}, fmt.Errorf("the test runner does not run %q", c.Args)
	}
	return RunResult{ExitCode: 0, Tail: []string{r.text}}, nil
}

// lcProgram answers the probe the way a recorded build does: --version on
// standard error, and nothing else.
type lcProgram struct{ text string }

func (p lcProgram) Run(_ context.Context, c llamacpp.Command) (llamacpp.Output, error) {
	if len(c.Args) != 1 || c.Args[0] != "--version" {
		return llamacpp.Output{}, fmt.Errorf("the test program does not answer %q", c.Args)
	}
	return llamacpp.Output{Stderr: []byte(p.text + "\nbuilt with an invented compiler\n")}, nil
}

func TestLlamaCppUpstreamInstallFromAnEmptyHome(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	files := lcUpstreamFiles(t, lcUpstreamBuild)
	fx.srv.publish(lcUpstreamBuild, true, files...)
	program, runtime := files[0], files[1]

	job := fx.install(lcUpstreamBuild)
	if job.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s, message %s", job.State, job.Code, job.Message)
	}
	final := filepath.Join(fx.layout.EnginesDir(), string(engine.LlamaCpp), lcUpstreamBuild)
	for _, name := range []string{lcProgramName, "llama-server-impl.dll", "ggml-cuda.dll", "cudart64_13.dll", "cublasLt64_13.dll"} {
		if _, err := os.Stat(filepath.Join(final, name)); err != nil {
			t.Errorf("the copy holds no %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(final, ".spork-installing")); err == nil {
		t.Errorf("the marker of the finished install stays")
	}
	if len(fx.host.registered) != 1 {
		t.Fatalf("registered %d copies, want 1", len(fx.host.registered))
	}
	m := fx.host.registered[0].Managed
	if m.Channel != "upstream" || m.Checksum != apitypes.EngineChecksumForge || m.Tag != lcUpstreamBuild || m.Repo != fx.repo {
		t.Errorf("record = channel %q, checksum %q, tag %q, repo %q", m.Channel, m.Checksum, m.Tag, m.Repo)
	}
	if m.Archive != program.name || m.ArchiveSHA256 != lcSum(program.data) {
		t.Errorf("archive = %q, sha %q", m.Archive, m.ArchiveSHA256)
	}
	if len(m.Extras) != 1 || m.Extras[0].Name != runtime.name || m.Extras[0].SHA256 != lcSum(runtime.data) {
		t.Errorf("extras = %+v", m.Extras)
	}
	if got := fx.host.registered[0].Version; got != "b13504-53e4a1aa6" {
		t.Errorf("version = %q, want b13504-53e4a1aa6", got)
	}
	if cmds := fx.runner.cmds; len(cmds) != 1 || cmds[0].Program != filepath.Join(final, lcProgramName) || !sameArgs(cmds[0].Args, "--version") {
		t.Errorf("the doctor ran %+v, want llama-server.exe --version only", cmds)
	}
}

func TestLlamaCppUnslothInstallFromAnEmptyHome(t *testing.T) {
	fx := newLCFixture(t, "unslothai", true, lcUnslothText)
	program := lcFile{name: "app-" + lcUnslothBuild + "-windows-arm64-cuda13-portable.zip",
		data: zipOf(t, mergeFiles(lcProgramFiles(), lcRuntimeFiles()))}
	manifest := lcManifest(t, lcUnslothBuild, "unslothai/llama.cpp", lcUnslothCommit, program)
	fx.srv.publish(lcUnslothBuild, false, program, lcFile{name: llamacpp.UnslothChecksumFile, data: manifest})

	job := fx.install(lcUnslothBuild)
	if job.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s, message %s", job.State, job.Code, job.Message)
	}
	if len(fx.host.registered) != 1 {
		t.Fatalf("registered %d copies, want 1", len(fx.host.registered))
	}
	m := fx.host.registered[0].Managed
	if m.Channel != "unsloth" || m.Checksum != apitypes.EngineChecksumPublisher || m.Commit != lcUnslothCommit {
		t.Errorf("record = channel %q, checksum %q, commit %q", m.Channel, m.Checksum, m.Commit)
	}
	if m.ArchiveSHA256 != lcSum(program.data) || len(m.Extras) != 0 {
		t.Errorf("archive sha %q, extras %+v", m.ArchiveSHA256, m.Extras)
	}
	if got := fx.host.registered[0].Version; got != "b13171-ed41b12a0" {
		t.Errorf("version = %q", got)
	}
}

func TestLlamaCppInstallNeedsAcceptance(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", false, lcUpstreamText)
	files := lcUpstreamFiles(t, lcUpstreamBuild)
	fx.srv.publish(lcUpstreamBuild, true, files...)

	job := fx.install(lcUpstreamBuild)
	if job.Code != apitypes.InstallFailureRepoNotAccepted {
		t.Fatalf("code = %q, message %q", job.Code, job.Message)
	}
	if n := fx.srv.hitsOf(files[0].name); n != 0 {
		t.Errorf("the archive was requested %d times", n)
	}
	fx.assertNothingLeft(lcUpstreamBuild)
}

func TestLlamaCppUpstreamWithoutDigestIsRefused(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	files := lcUpstreamFiles(t, lcUpstreamBuild)
	files[0].digest = "none"
	fx.srv.publish(lcUpstreamBuild, true, files...)

	job := fx.install(lcUpstreamBuild)
	if job.Code != apitypes.InstallFailureChecksumMissing {
		t.Fatalf("code = %q, message %q", job.Code, job.Message)
	}
	if n := fx.srv.hitsOf("/dl/" + lcUpstreamBuild + "/" + files[0].name); n != 0 {
		t.Errorf("the archive was requested %d times", n)
	}
	fx.assertNothingLeft(lcUpstreamBuild)
}

func TestLlamaCppUnslothManifestAndDigestMustAgree(t *testing.T) {
	fx := newLCFixture(t, "unslothai", true, lcUnslothText)
	program := lcFile{name: "app-" + lcUnslothBuild + "-windows-arm64-cuda13-portable.zip",
		data: zipOf(t, mergeFiles(lcProgramFiles(), lcRuntimeFiles()))}
	// The release gives a digest of other bytes than the checksum file.
	program.digest = "sha256:" + strings.Repeat("0", 64)
	manifest := lcManifest(t, lcUnslothBuild, "unslothai/llama.cpp", lcUnslothCommit, program)
	fx.srv.publish(lcUnslothBuild, false, program, lcFile{name: llamacpp.UnslothChecksumFile, data: manifest})

	job := fx.install(lcUnslothBuild)
	if job.Code != apitypes.InstallFailureManifestMismatch {
		t.Fatalf("code = %q, message %q", job.Code, job.Message)
	}
	if n := fx.srv.hitsOf("/dl/" + lcUnslothBuild + "/" + program.name); n != 0 {
		t.Errorf("the archive was requested %d times", n)
	}
	fx.assertNothingLeft(lcUnslothBuild)
}

func TestLlamaCppMissingRuntimeFailsClearly(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	runtime := map[string]string{"cudart64_13.dll": "invented", "cublas64_13.dll": "invented"}
	files := []lcFile{
		{name: "llama-" + lcUpstreamBuild + "-bin-win-cuda-13.5-arm64.zip", data: zipOf(t, lcProgramFiles())},
		{name: "cudart-llama-bin-win-cuda-13.5-arm64.zip", data: zipOf(t, runtime)},
	}
	fx.srv.publish(lcUpstreamBuild, true, files...)

	job := fx.install(lcUpstreamBuild)
	if job.Code != apitypes.InstallFailureRuntimeMissing {
		t.Fatalf("code = %q, message %q", job.Code, job.Message)
	}
	if !strings.Contains(job.Message, "cublasLt64_*.dll") {
		t.Errorf("the message %q does not name the missing file", job.Message)
	}
	if job.FailedStep != apitypes.EngineInstallStepUnpack {
		t.Errorf("failed step = %q, want unpack", job.FailedStep)
	}
	fx.assertNothingLeft(lcUpstreamBuild)
}

func TestLlamaCppCancelDuringDownloadLeavesNothing(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	files := lcUpstreamFiles(t, lcUpstreamBuild)
	fx.srv.publish(lcUpstreamBuild, true, files...)
	path := "/dl/" + lcUpstreamBuild + "/" + files[0].name
	fx.srv.hold(path)

	in := fx.installer()
	started, err := in.Install(context.Background(), string(engine.LlamaCpp), apitypes.EngineInstallRequest{Version: lcUpstreamBuild})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	select {
	case <-fx.srv.started:
	case <-time.After(60 * time.Second):
		t.Fatal("the download did not start")
	}
	if _, err := in.Cancel(context.Background(), string(engine.LlamaCpp), started.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	job := fx.wait()
	if job.State != apitypes.EngineInstallCancelled {
		t.Fatalf("state = %s, code %s", job.State, job.Code)
	}
	fx.assertNothingLeft(lcUpstreamBuild)
}

func TestLlamaCppReleaseNotInTheFeedIsNotFound(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	fx.srv.publish(lcUpstreamBuild, true, lcUpstreamFiles(t, lcUpstreamBuild)...)

	job := fx.install("b99999")
	if job.Code != apitypes.InstallFailureReleaseNotFound {
		t.Fatalf("code = %q, message %q", job.Code, job.Message)
	}
	fx.assertNothingLeft("b99999")
}

func TestLlamaCppInstallRefusesAVersionOfAnotherRule(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	in := fx.installer()
	_, err := in.Install(context.Background(), string(engine.LlamaCpp), apitypes.EngineInstallRequest{Version: "1.2.3"})
	var refusal *Error
	if err == nil || !errors.As(err, &refusal) || refusal.Code != apitypes.CodeEngineVersionInvalid {
		t.Errorf("Install(1.2.3) = %v, want %s", err, apitypes.CodeEngineVersionInvalid)
	}
}

func TestLlamaCppReleasesList(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	listFiles := lcUpstreamFiles(t, lcUpstreamBuild)
	fx.srv.publish(lcUpstreamBuild, true, listFiles...)
	fx.srv.publish("v1.2.0", false, lcFile{name: "llama-v1.2.0-source.zip", data: []byte("invented")})
	in := fx.installer()

	out, err := in.Releases(context.Background(), string(engine.LlamaCpp), true)
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	if len(out.Releases) != 1 || out.Releases[0].Version != lcUpstreamBuild {
		t.Fatalf("releases = %+v, want only %s", out.Releases, lcUpstreamBuild)
	}
	got := out.Releases[0]
	if want := int64(len(listFiles[0].data) + len(listFiles[1].data)); got.ArchiveBytes != want {
		t.Errorf("listed size = %d, want the program and the runtime: %d", got.ArchiveBytes, want)
	}
	if got.Prerelease || !got.Installable || got.Blocked != "" {
		t.Errorf("release = %+v, want installable and not a pre-release", got)
	}
	if out.Latest != lcUpstreamBuild || out.Trust != apitypes.EngineRepoAccepted {
		t.Errorf("latest %q, trust %q", out.Latest, out.Trust)
	}
	const nvidia = "https://docs.nvidia.com/cuda/eula/index.html"
	if out.LibrariesLicence != nvidia {
		t.Errorf("licence = %q, want %q", out.LibrariesLicence, nvidia)
	}
}

func TestLlamaCppUnslothReleaseWithoutChecksumFileIsBlocked(t *testing.T) {
	fx := newLCFixture(t, "unslothai", true, lcUnslothText)
	program := lcFile{name: "app-" + lcUnslothBuild + "-windows-arm64-cuda13-portable.zip", data: zipOf(t, lcProgramFiles())}
	fx.srv.publish(lcUnslothBuild, false, program)
	in := fx.installer()

	out, err := in.Releases(context.Background(), string(engine.LlamaCpp), true)
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	if len(out.Releases) != 1 || out.Releases[0].Blocked != apitypes.EngineReleaseBlockedNoChecksum {
		t.Fatalf("releases = %+v, want one blocked for no checksum", out.Releases)
	}
	if out.LibrariesLicence != "" {
		t.Errorf("the Unsloth list names the licence %q; it downloads no runtime", out.LibrariesLicence)
	}
	if out.Latest != "" {
		t.Errorf("latest = %q, want none", out.Latest)
	}
}

func TestLlamaCppRemovableFolderName(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   bool
	}{
		{lcUpstreamBuild, true},
		{lcUnslothBuild, true},
		{"b13171-mix-ed41b12-x-y", true},
		{"b13171-mix-ed41b12-a-b-c", false},
		{"b13504/../../x", false},
		{"b" + strings.Repeat("1", 64), false},
		{"b13504 ", false},
	} {
		if got := ValidVersion(tc.name); got != tc.ok {
			t.Errorf("ValidVersion(%q) = %t, want %t", tc.name, got, tc.ok)
		}
	}
}

// lcManifest returns the checksum file of an Unsloth release that names the
// program with its SHA-256.
func lcManifest(t *testing.T, tag, source, commit string, program lcFile) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"schema": 1, "release_tag": tag, "source_repo": source, "source_commit": commit,
		"artifacts": map[string]any{program.name: map[string]any{"sha256": lcSum(program.data), "kind": "archive"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// mergeFiles returns the files of both maps in one map.
func mergeFiles(a, b map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// sameArgs reports whether the arguments are exactly want.
func sameArgs(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestLlamaCppUnslothTakesTheManifestWhenTheReleaseHasNoDigest(t *testing.T) {
	fx := newLCFixture(t, "unslothai", true, lcUnslothText)
	program := lcFile{name: "app-" + lcUnslothBuild + "-windows-arm64-cuda13-portable.zip",
		data: zipOf(t, mergeFiles(lcProgramFiles(), lcRuntimeFiles())), digest: "none"}
	manifest := lcManifest(t, lcUnslothBuild, "unslothai/llama.cpp", lcUnslothCommit, program)
	fx.srv.publish(lcUnslothBuild, false, program, lcFile{name: llamacpp.UnslothChecksumFile, data: manifest})

	job := fx.install(lcUnslothBuild)
	if job.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s, message %s", job.State, job.Code, job.Message)
	}
	if m := fx.host.registered[0].Managed; m.Checksum != apitypes.EngineChecksumPublisher || m.ArchiveSHA256 != lcSum(program.data) {
		t.Errorf("record checksum %q, archive sha %q", m.Checksum, m.ArchiveSHA256)
	}
}

// lcUnslothFixture is an Unsloth fixture with its portable archive, and the
// archive's file name.
func lcUnslothFixture(t *testing.T) (*lcFixture, lcFile) {
	t.Helper()
	fx := newLCFixture(t, "unslothai", true, lcUnslothText)
	program := lcFile{name: "app-" + lcUnslothBuild + "-windows-arm64-cuda13-portable.zip",
		data: zipOf(t, mergeFiles(lcProgramFiles(), lcRuntimeFiles()))}
	return fx, program
}

// lcProgramPath is the server path of a file of a release.
func lcProgramPath(tag string, f lcFile) string { return "/dl/" + tag + "/" + f.name }

func TestLlamaCppUpstreamRuntimeWithoutDigestIsRefused(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	files := lcUpstreamFiles(t, lcUpstreamBuild)
	files[1].digest = "none"
	fx.srv.publish(lcUpstreamBuild, true, files...)

	job := fx.install(lcUpstreamBuild)
	if job.Code != apitypes.InstallFailureChecksumMissing {
		t.Fatalf("code = %q, message %q", job.Code, job.Message)
	}
	if n := fx.srv.hitsOf(lcProgramPath(lcUpstreamBuild, files[0])); n != 0 {
		t.Errorf("the program archive was requested %d times", n)
	}
	if n := fx.srv.hitsOf(lcProgramPath(lcUpstreamBuild, files[1])); n != 0 {
		t.Errorf("the runtime archive was requested %d times", n)
	}
	fx.assertNothingLeft(lcUpstreamBuild)
}

func TestLlamaCppUpstreamBytesThatDifferFromTheDigestAreRefused(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	files := lcUpstreamFiles(t, lcUpstreamBuild)
	// The feed gives the digest of other bytes, so the download must fail its check.
	files[0].digest = "sha256:" + lcSum([]byte("other bytes of the same kind"))
	fx.srv.publish(lcUpstreamBuild, true, files...)

	job := fx.install(lcUpstreamBuild)
	if job.Code != apitypes.InstallFailureHashMismatch {
		t.Fatalf("code = %q, message %q", job.Code, job.Message)
	}
	fx.assertNothingLeft(lcUpstreamBuild)
}

func TestLlamaCppUnslothChecksumFileProblemsAreRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(fx *lcFixture, program lcFile)
		code  string
	}{
		{"absent", func(fx *lcFixture, program lcFile) {
			fx.srv.publish(lcUnslothBuild, false, program)
		}, apitypes.InstallFailureChecksumMissing},
		{"not served", func(fx *lcFixture, program lcFile) {
			fx.srv.publish(lcUnslothBuild, false, program, lcFile{name: llamacpp.UnslothChecksumFile, data: []byte("{}")})
			fx.srv.unpublish("/dl/" + lcUnslothBuild + "/" + llamacpp.UnslothChecksumFile)
		}, apitypes.InstallFailureManifestUnreadable},
		{"too large", func(fx *lcFixture, program lcFile) {
			fx.srv.publish(lcUnslothBuild, false, program, lcFile{name: llamacpp.UnslothChecksumFile, data: []byte(strings.Repeat(" ", 1<<20+1))})
		}, apitypes.InstallFailureManifestUnreadable},
		{"not JSON", func(fx *lcFixture, program lcFile) {
			fx.srv.publish(lcUnslothBuild, false, program, lcFile{name: llamacpp.UnslothChecksumFile, data: []byte("<html>")})
		}, apitypes.InstallFailureManifestUnreadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, program := lcUnslothFixture(t)
			tc.setup(fx, program)
			job := fx.install(lcUnslothBuild)
			if job.Code != tc.code {
				t.Fatalf("code = %q, message %q, want %q", job.Code, job.Message, tc.code)
			}
			if n := fx.srv.hitsOf(lcProgramPath(lcUnslothBuild, program)); n != 0 {
				t.Errorf("the archive was requested %d times", n)
			}
			fx.assertNothingLeft(lcUnslothBuild)
		})
	}
}

func TestLlamaCppUnslothManifestProblemsAreRefused(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(m map[string]any)
		code   string
	}{
		{"another tag", func(m map[string]any) { m["release_tag"] = "b13170-mix-ed41b12" }, apitypes.InstallFailureManifestMismatch},
		{"another repository", func(m map[string]any) { m["source_repo"] = "someone/llama.cpp" }, apitypes.InstallFailureManifestMismatch},
		{"another schema", func(m map[string]any) { m["schema"] = 2 }, apitypes.InstallFailureManifestSchema},
		{"no entry for the program", func(m map[string]any) { m["artifacts"] = map[string]any{} }, apitypes.InstallFailureChecksumMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, program := lcUnslothFixture(t)
			manifest := map[string]any{
				"schema": 1, "release_tag": lcUnslothBuild, "source_repo": "unslothai/llama.cpp", "source_commit": lcUnslothCommit,
				"artifacts": map[string]any{program.name: map[string]any{"sha256": lcSum(program.data), "kind": "archive"}},
			}
			tc.mutate(manifest)
			body, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			fx.srv.publish(lcUnslothBuild, false, program, lcFile{name: llamacpp.UnslothChecksumFile, data: body})
			job := fx.install(lcUnslothBuild)
			if job.Code != tc.code {
				t.Fatalf("code = %q, message %q, want %q", job.Code, job.Message, tc.code)
			}
			if n := fx.srv.hitsOf(lcProgramPath(lcUnslothBuild, program)); n != 0 {
				t.Errorf("the archive was requested %d times", n)
			}
			fx.assertNothingLeft(lcUnslothBuild)
		})
	}
}

func TestLlamaCppAssetAddressOnAnotherHostOrOverPlainHTTPIsRefused(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	files := lcUpstreamFiles(t, lcUpstreamBuild)
	path := lcProgramPath(lcUpstreamBuild, files[0])
	files[0].url = "https://files.example.invalid" + path
	fx.srv.publish(lcUpstreamBuild, true, files...)
	if job := fx.install(lcUpstreamBuild); job.Code != apitypes.InstallFailureManifestUnreadable {
		t.Fatalf("another host: code = %q, message %q", job.Code, job.Message)
	}
	fx.assertNothingLeft(lcUpstreamBuild)

	plain := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	files = lcUpstreamFiles(t, lcUpstreamBuild)
	files[0].url = "http://" + strings.TrimPrefix(plain.srv.srv.URL, "https://") + lcProgramPath(lcUpstreamBuild, files[0])
	plain.srv.publish(lcUpstreamBuild, true, files...)
	if job := plain.install(lcUpstreamBuild); job.Code != apitypes.InstallFailureManifestUnreadable {
		t.Fatalf("plain http: code = %q, message %q", job.Code, job.Message)
	}
	if n := plain.srv.hitsOf(lcProgramPath(lcUpstreamBuild, files[0])); n != 0 {
		t.Errorf("the plain http address was requested %d times", n)
	}
	plain.assertNothingLeft(lcUpstreamBuild)
}

func TestLlamaCppDraftReleaseIsNotOfferedOrInstalled(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	fx.srv.publishRelease(lcUpstreamBuild, true, true, lcUpstreamFiles(t, lcUpstreamBuild)...)
	in := fx.installer()
	out, err := in.Releases(context.Background(), string(engine.LlamaCpp), true)
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	if len(out.Releases) != 0 {
		t.Errorf("the list holds %d releases, want none for a draft", len(out.Releases))
	}
	if job := fx.install(lcUpstreamBuild); job.Code != apitypes.InstallFailureReleaseNotFound {
		t.Fatalf("code = %q, message %q", job.Code, job.Message)
	}
}

func TestLlamaCppUpstreamReleaseWithoutDigestIsNotListedOrNewest(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
	fx.srv.publish("b13503", true, lcUpstreamFiles(t, "b13503")...)
	without := lcUpstreamFiles(t, lcUpstreamBuild)
	without[0].digest = "none"
	fx.srv.publish(lcUpstreamBuild, true, without...)
	in := fx.installer()

	out, err := in.Releases(context.Background(), string(engine.LlamaCpp), true)
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	if len(out.Releases) != 1 || out.Releases[0].Version != "b13503" || out.Latest != "b13503" {
		t.Fatalf("list = %+v, latest %q; want only b13503", out.Releases, out.Latest)
	}

	// The install of the tag without a digest is still refused with its code,
	// and nothing is requested.
	job := fx.install(lcUpstreamBuild)
	if job.Code != apitypes.InstallFailureChecksumMissing {
		t.Fatalf("code = %q, message %q", job.Code, job.Message)
	}
	if n := fx.srv.hitsOf(lcProgramPath(lcUpstreamBuild, without[0])); n != 0 {
		t.Errorf("the archive was requested %d times", n)
	}
	// An install of the newest release takes the digested one.
	if job := fx.install(""); job.State != apitypes.EngineInstallDone || job.Version != "b13503" {
		t.Errorf("newest install = state %s, version %q, code %q; want b13503", job.State, job.Version, job.Code)
	}
}

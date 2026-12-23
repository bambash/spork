package enginemgr

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/blake2b"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
)

const (
	testVersion  = "1.2.0"
	testPlatform = "windows-arm64"
	testOwner    = "test-owner"
	testRepo     = "basalt-test"
	testPort     = 45678
	uvPath       = "/uv/uv-test.zip"
	feedPath     = "/repos/" + testOwner + "/" + testRepo + "/releases"
)

// testSigner signs as the minisign tool does, with a key of the test.
type testSigner struct {
	private ed25519.PrivateKey
	keyID   uint64
}

func newTestSigner(t *testing.T) testSigner {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	return testSigner{private: private, keyID: binary.LittleEndian.Uint64(id[:])}
}

// publicKey returns the public key as a caller pins it.
func (s testSigner) publicKey() string {
	raw := binary.LittleEndian.AppendUint64([]byte("Ed"), s.keyID)
	return base64.StdEncoding.EncodeToString(append(raw, s.private.Public().(ed25519.PublicKey)...))
}

// sign returns the .minisig file of message with the trusted comment.
func (s testSigner) sign(message []byte, trusted string) []byte {
	digest := blake2b.Sum512(message)
	signature := ed25519.Sign(s.private, digest[:])
	global := ed25519.Sign(s.private, append(bytes.Clone(signature), trusted...))
	line := base64.StdEncoding.EncodeToString(append(binary.LittleEndian.AppendUint64([]byte("ED"), s.keyID), signature...))
	return []byte("untrusted comment: signature from a test key\n" + line + "\ntrusted comment: " + trusted + "\n" +
		base64.StdEncoding.EncodeToString(global) + "\n")
}

// zipOf returns a zip archive of the files, in name order.
func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// tarOf returns a gzip-compressed tar archive of the files, in name order.
func tarOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	compressed := gzip.NewWriter(&buf)
	writer := tar.NewWriter(compressed)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		mode := int64(0o644)
		if strings.HasSuffix(name, "/basalt") || strings.HasSuffix(name, "/basalt-vision") || name == "uv" || strings.HasSuffix(name, "/uv") {
			mode = 0o755
		}
		header := &tar.Header{Name: name, Mode: mode, Size: int64(len(files[name])), Typeflag: tar.TypeReg}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if len(files[name]) > 0 {
			if _, err := writer.Write([]byte(files[name])); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sumHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// writeFiles writes the files under root.
func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// topFolder is the top folder of the test archive.
func topFolder() string { return "basalt-v" + testVersion + "-" + testPlatform + "/" }

// goodArchive is an archive with the layout of a release. Invented content.
func goodArchive(t *testing.T) []byte {
	top := topFolder()
	return zipOf(t, map[string]string{
		top + "bin/basalt.exe":        "invented launcher",
		top + "bin/basalt-vision.exe": "invented sidecar",
		top + "pyproject.toml":        "[project]\nname = \"invented\"\n",
		top + "uv.lock":               "version = 1\n",
		top + "serve/app.py":          "# invented\n",
	})
}

// fakeHost is the daemon side of a test.
type fakeHost struct {
	mu         sync.Mutex
	records    []Record
	defaultID  string
	driver     string
	runsOn     map[string]bool
	registered []Record
	defaultErr error
	// registerWritesThenFails makes Register record the copy and then fail.
	registerWritesThenFails bool
	// registerFails makes Register return an error before it records the copy.
	registerFails bool
	// panicDriver makes DriverVersion panic.
	panicDriver bool
	// busy is the answer of Busy.
	busy bool
	// recordsUnknown is the answer of RecordsKnown when it is not nil: the
	// record file is not read.
	recordsUnknown error
	// recordsChecks counts the calls of RecordsKnown.
	recordsChecks int
}

var _ Host = (*fakeHost)(nil)

func (h *fakeHost) Copies(engine.ID) ([]Record, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.records), h.defaultID
}

func (h *fakeHost) RecordsKnown() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recordsChecks++
	return h.recordsUnknown
}

func (h *fakeHost) Register(_ context.Context, id engine.ID, dir string, inst engine.Installation, m Managed) (Record, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.registerFails {
		return Record{}, errors.New("invented refusal before the record")
	}
	r := Record{ID: RecordID(id, dir), Engine: id, Dir: dir, Root: inst.Root, Executable: inst.Executable,
		Version: inst.Version, Health: inst.Health, Managed: &m}
	h.records = append(h.records, r)
	if h.registerWritesThenFails {
		return r, errors.New("invented refusal after the record was written")
	}
	h.registered = append(h.registered, r)
	return r, nil
}

func (h *fakeHost) SetDefault(_ context.Context, _ engine.ID, copyID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.defaultErr != nil {
		return h.defaultErr
	}
	h.defaultID = copyID
	return nil
}

func (h *fakeHost) RunsOn(_ engine.ID, root string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.runsOn[root]
}

func (h *fakeHost) DriverVersion(context.Context) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.panicDriver {
		panic("invented fault in the driver probe")
	}
	return h.driver
}

// Busy returns the answer that the test set.
func (h *fakeHost) Busy(context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.busy
}

// fakeRunner stands in for uv and the doctor. "sync" makes the Python of the
// environment when it ends well. A hold makes a run wait until the test
// cancels it.
type fakeRunner struct {
	mu         sync.Mutex
	cmds       []Command
	syncExit   int
	doctorExit int
	// extraTail is printed before the doctor's own lines.
	extraTail []string
	// python is the path of the Python that "sync" makes, relative to the
	// copy, with slashes. Only this path exists, as on a real system.
	python string
	// doctorStdout is the standard output of the doctor.
	doctorStdout []byte
	// doctorErr is the error of the doctor's run, such as ErrRunTimeout. Its
	// zero value is no error.
	doctorErr error
	holds     map[string]chan struct{}
	started   chan string
}

func (r *fakeRunner) Run(ctx context.Context, c Command) (RunResult, error) {
	r.mu.Lock()
	r.cmds = append(r.cmds, c)
	hold := r.holds[c.Args[0]]
	r.mu.Unlock()
	if hold != nil {
		r.started <- c.Args[0]
		select {
		case <-hold:
		case <-ctx.Done():
			return RunResult{}, ctx.Err()
		}
	}
	switch c.Args[0] {
	case "sync":
		if r.syncExit == 0 {
			path := filepath.Join(c.Dir, filepath.FromSlash(r.python))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return RunResult{}, err
			}
			if err := os.WriteFile(path, []byte("invented python"), 0o755); err != nil {
				return RunResult{}, err
			}
		}
		return RunResult{ExitCode: r.syncExit, Tail: []string{"Resolved 12 packages", "Installed 12 packages"}}, nil
	case "doctor":
		tail := append(slices.Clone(r.extraTail), "driver: ok", "cuBLAS: an invented problem line")
		return RunResult{ExitCode: r.doctorExit, Tail: tail, Stdout: r.doctorStdout}, r.doctorErr
	}
	return RunResult{}, fmt.Errorf("the test runner does not run %q", c.Args)
}

// commands returns the runs, in order.
func (r *fakeRunner) commands() []Command {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.cmds)
}

// versionRunner answers "--version" for the probe of the Basalt adapter.
type versionRunner struct{ version string }

func (v versionRunner) Run(_ context.Context, c basalt.Command) (basalt.Result, error) {
	if len(c.Args) == 1 && c.Args[0] == "--version" {
		return basalt.Result{Stdout: []byte(v.version + "\n")}, nil
	}
	return basalt.Result{}, fmt.Errorf("the test runner does not answer %q", c.Args)
}

// eventLog records the events.
type eventLog struct {
	mu     sync.Mutex
	topics []string
	data   []any
}

func (e *eventLog) Publish(topic string, data any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.topics = append(e.topics, topic)
	e.data = append(e.data, data)
}

// fixture is a release server, an old copy of the engine, and the options
// of an Installer. A test changes them before installer().
type fixture struct {
	t       *testing.T
	layout  config.Layout
	signer  testSigner
	archive []byte
	uvZip   []byte
	oldRoot string
	host    *fakeHost
	runner  *fakeRunner
	events  *eventLog
	ended   chan apitypes.EngineInstall
	started chan string
	srv     *httptest.Server
	opts    InstallOptions

	mu        sync.Mutex
	files     map[string][]byte
	hits      map[string]int
	holds     map[string]chan struct{}
	redirects map[string]string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	fx := &fixture{
		t: t, layout: config.Layout{Home: filepath.Join(t.TempDir(), "home")}, signer: newTestSigner(t),
		events: &eventLog{}, ended: make(chan apitypes.EngineInstall, 8), started: make(chan string, 8),
		files: make(map[string][]byte), hits: make(map[string]int), holds: make(map[string]chan struct{}),
		redirects: make(map[string]string),
	}
	fx.archive = goodArchive(t)
	fx.uvZip = zipOf(t, map[string]string{"uv.exe": "invented uv", "uvx.exe": "invented uvx"})
	fx.oldRoot = filepath.Join(t.TempDir(), "old-copy")
	writeFiles(t, fx.oldRoot, map[string]string{
		"bin/basalt.exe": "old", "bin/cublas64_13.dll": "invented cublas", "bin/cublasLt64_13.dll": "invented cublasLt",
	})
	fx.host = &fakeHost{
		records: []Record{{ID: "c-old", Engine: engine.Basalt, Dir: fx.oldRoot, Root: fx.oldRoot,
			Executable: filepath.Join(fx.oldRoot, "bin", "basalt.exe"), Version: "1.0.0", Adopted: true, Health: engine.HealthOK}},
		defaultID: "c-old", driver: "621.12", runsOn: make(map[string]bool),
	}
	fx.runner = &fakeRunner{python: ".venv/Scripts/python.exe", holds: make(map[string]chan struct{}), started: fx.started}
	fx.publish(fx.manifest(), "basalt v"+testVersion, fx.signer)
	fx.files[assetPath(testVersion, basalt.ArchiveName(testVersion, testPlatform))] = fx.archive
	fx.files[uvPath] = fx.uvZip
	fx.srv = httptest.NewTLSServer(http.HandlerFunc(fx.serve))
	t.Cleanup(fx.srv.Close)
	// Cleanups run last first: the held answers end before Close waits for them.
	t.Cleanup(func() {
		fx.mu.Lock()
		defer fx.mu.Unlock()
		for path, hold := range fx.holds {
			close(hold)
			delete(fx.holds, path)
		}
	})

	space := func(string) (uint64, error) { return 1 << 40, nil }
	fopts := fetch.Options{HTTPClient: fx.srv.Client(), CacheDir: filepath.Join(fx.layout.CacheDir(), "releases"), FreeSpace: space}
	online := fetch.New(fopts)
	fopts.Offline = true
	cached := fetch.New(fopts)
	adapter := basalt.New(basalt.Options{GOOS: "windows", Runner: versionRunner{version: testVersion}, Environ: func() []string { return nil }})
	spec := basalt.InstallSpec{
		Feed:         fetch.Feed{BaseURL: fx.srv.URL, Owner: testOwner, Repo: testRepo},
		DownloadBase: fx.srv.URL + "/download",
		PublicKey:    fx.signer.publicKey(),
	}
	fx.opts = InstallOptions{
		Layout: fx.layout, Channels: []Channel{NewBasaltChannel(spec, adapter)}, Host: fx.host,
		Fetch: online, Cached: cached, Runner: fx.runner, Platform: testPlatform,
		UVPins: map[string]UVPin{testPlatform: {Version: "0.0.1", URL: fx.srv.URL + uvPath,
			Size: int64(len(fx.uvZip)), SHA256: sumHex(fx.uvZip), Exe: "uv.exe"}},
		// No test reaches the real source: a test that needs the download
		// serves it with serveLibraries.
		LibraryPins: map[string]LibraryPin{},
		// The system has the libraries unless a test says otherwise, so no
		// test reads the loader cache of the machine.
		SystemLibraries: func([]string) bool { return true },
		FreeSpace:       space,
		FreePort:        func() (int, error) { return testPort, nil },
		Environ: func() []string {
			return []string{"PATH=/usr/bin", "EXAMPLE_TOKEN=invented-secret", "UV_INDEX_URL=https://example.invalid/simple"}
		},
		Events: fx.events,
		OnEnd:  func(j apitypes.EngineInstall) { fx.ended <- j },
	}
	return fx
}

func assetPath(version, name string) string { return "/download/v" + version + "/" + name }

// serve answers the files of the fixture. A held path waits until the
// request ends.
func (fx *fixture) serve(w http.ResponseWriter, r *http.Request) {
	fx.mu.Lock()
	fx.hits[r.URL.Path]++
	data, ok := fx.files[r.URL.Path]
	hold := fx.holds[r.URL.Path]
	to, moved := fx.redirects[r.URL.Path]
	fx.mu.Unlock()
	if moved {
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	if hold != nil {
		fx.started <- r.URL.Path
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
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (fx *fixture) setFile(path string, data []byte) {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	fx.files[path] = data
}

func (fx *fixture) removeFile(path string) {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	delete(fx.files, path)
}

func (fx *fixture) hold(path string) {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	fx.holds[path] = make(chan struct{})
}

// redirect answers each request for path with a redirect to the address to.
func (fx *fixture) redirect(path, to string) {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	fx.redirects[path] = to
}

func (fx *fixture) hitsOf(path string) int {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return fx.hits[path]
}

// manifest returns release.json of the test release for the archive of the
// fixture.
func (fx *fixture) manifest() map[string]any {
	return map[string]any{
		"schema": 1, "version": testVersion, "tag": "v" + testVersion,
		"commit": strings.Repeat("ab", 20), "min_driver": 580,
		"assets": []map[string]any{{
			"name": basalt.ArchiveName(testVersion, testPlatform), "platform": testPlatform,
			"size": len(fx.archive), "sha256": sumHex(fx.archive), "cuda_version": "13.0.0",
		}},
	}
}

// firstAsset returns the first asset of a manifest of manifest().
func firstAsset(m map[string]any) map[string]any { return m["assets"].([]map[string]any)[0] }

// publish serves the manifest and its signature at the test release.
func (fx *fixture) publish(m map[string]any, comment string, signer testSigner) {
	body, err := json.Marshal(m)
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.setFile(assetPath(testVersion, basalt.ManifestName), body)
	fx.setFile(assetPath(testVersion, basalt.SignatureName), signer.sign(body, comment))
}

// setArchive serves another archive under a manifest that names it.
func (fx *fixture) setArchive(data []byte) {
	fx.archive = data
	fx.setFile(assetPath(testVersion, basalt.ArchiveName(testVersion, testPlatform)), data)
	fx.publish(fx.manifest(), "basalt v"+testVersion, fx.signer)
}

func (fx *fixture) installer() *Installer {
	fx.t.Helper()
	in, err := NewInstaller(fx.opts)
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.t.Cleanup(func() { _ = in.Close(context.Background()) })
	return in
}

// wait returns the next job that ended.
func (fx *fixture) wait() apitypes.EngineInstall {
	fx.t.Helper()
	select {
	case j := <-fx.ended:
		return j
	case <-time.After(30 * time.Second):
		fx.t.Fatal("the install did not end")
		return apitypes.EngineInstall{}
	}
}

// waitStarted waits until a held request or run has started.
func (fx *fixture) waitStarted() {
	fx.t.Helper()
	select {
	case <-fx.started:
	case <-time.After(30 * time.Second):
		fx.t.Fatal("the held step did not start")
	}
}

// finalDir is the version folder of the test release.
func (fx *fixture) finalDir() string {
	return filepath.Join(fx.layout.EnginesDir(), "basalt", testVersion)
}

// assertNothingLeft checks that a failed or cancelled install left no
// version folder, no staging folder, no record and the old default.
func (fx *fixture) assertNothingLeft() {
	fx.t.Helper()
	for _, dir := range []string{fx.finalDir(), filepath.Join(fx.layout.EnginesDir(), stagingName)} {
		if _, err := os.Lstat(dir); err == nil {
			fx.t.Errorf("%s exists after the install ended", dir)
		}
	}
	fx.host.mu.Lock()
	defer fx.host.mu.Unlock()
	if len(fx.host.registered) != 0 || fx.host.defaultID != "c-old" {
		fx.t.Errorf("registered %d copies and the default is %q; want none and c-old", len(fx.host.registered), fx.host.defaultID)
	}
}

// wantInstallCode checks that err carries the install code.
func wantInstallCode(t *testing.T, err error, code string) {
	t.Helper()
	var coded interface{ InstallCode() string }
	if !errors.As(err, &coded) {
		t.Fatalf("err = %v, want an error with the install code %s", err, code)
	}
	if got := coded.InstallCode(); got != code {
		t.Errorf("code = %s, want %s (%v)", got, code, err)
	}
}

package prep

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

// testFiles are the two files of the test pin. The contents are invented.
var testFiles = map[string]string{
	"tools/convert/convert.py": "print('example')\n",
	"tools/model_file.py":      "# example\n",
}

// testSum returns the SHA-256 of data as hexadecimal text.
func testSum(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

// testPin returns a pin of testFiles for version 0.10.0.
func testPin() ConverterPin {
	pin := ConverterPin{Version: "0.10.0", Commit: testCommit}
	for _, p := range []string{"tools/convert/convert.py", "tools/model_file.py"} {
		pin.Files = append(pin.Files, PinnedFile{Path: p, Size: int64(len(testFiles[p])), SHA256: testSum(testFiles[p])})
	}
	return pin
}

// fakeRepo is a TLS server that serves the files of a commit and counts the requests.
type fakeRepo struct {
	srv      *httptest.Server
	requests atomic.Int32
	files    map[string]string
	status   int
}

func newFakeRepo(t *testing.T) *fakeRepo {
	t.Helper()
	r := &fakeRepo{files: map[string]string{}}
	for k, v := range testFiles {
		r.files[k] = v
	}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.requests.Add(1)
		if r.status != 0 {
			http.Error(w, "refused", r.status)
			return
		}
		name := strings.TrimPrefix(req.URL.Path, "/"+testCommit+"/")
		body, ok := r.files[name]
		if req.Method != http.MethodGet || !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// converters returns PinnedConverters that read from the fake repository.
func (r *fakeRepo) converters(t *testing.T, dir string, pins map[string]ConverterPin) *PinnedConverters {
	t.Helper()
	client := fetch.New(fetch.Options{
		HTTPClient: r.srv.Client(),
		Sleep:      func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	pc, err := NewPinnedConverters(PinnedOptions{
		Dir:      dir,
		Pins:     pins,
		BaseURL:  r.srv.URL,
		Download: client.Download,
	})
	if err != nil {
		t.Fatalf("NewPinnedConverters: %v", err)
	}
	return pc
}

// defaultEngine is a copy that follows the default repository.
var defaultEngine = Engine{Version: "0.10.0", Healthy: true, Default: true}

// wantCode asserts that err is an *Error with the code.
func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var pe *Error
	if !errors.As(err, &pe) {
		t.Fatalf("error = %v, want an *Error with code %s", err, code)
	}
	if pe.Code != code {
		t.Fatalf("code = %s, want %s", pe.Code, code)
	}
}

// noStaging asserts that the converter folder holds no staging folder.
func noStaging(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, en := range entries {
		if strings.HasPrefix(en.Name(), stagingPrefix) {
			t.Errorf("a staging folder is left: %s", en.Name())
		}
	}
}

func TestEnsureDownloadsAndChecksEveryFile(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	var last [2]int64
	conv, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, func(done, total int64) {
		last = [2]int64{done, total}
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	wantScript := filepath.Join(dir, "0.10.0", "tools", "convert", "convert.py")
	if conv.Script != wantScript || conv.Version != "0.10.0" || conv.Commit != testCommit {
		t.Errorf("converter = %+v, want script %s", conv, wantScript)
	}
	if got := repo.requests.Load(); got != 2 {
		t.Errorf("requests = %d, want 2", got)
	}
	for p, body := range testFiles {
		data, err := os.ReadFile(filepath.Join(dir, "0.10.0", filepath.FromSlash(p)))
		if err != nil || string(data) != body {
			t.Errorf("file %s = %q, %v; want %q", p, data, err, body)
		}
	}
	want := int64(len(testFiles["tools/convert/convert.py"]) + len(testFiles["tools/model_file.py"]))
	if last[0] != want || last[1] != want {
		t.Errorf("last progress = %v, want done == total == %d", last, want)
	}
	noStaging(t, dir)
}

func TestEnsureUsesAReadyFolderWithoutARequest(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	if state := pc.State("0.10.0", defaultEngine); state != apitypes.PrepConverterReady {
		t.Fatalf("State = %s, want ready", state)
	}
	before := repo.requests.Load()
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if got := repo.requests.Load() - before; got != 0 {
		t.Errorf("requests on a ready folder = %d, want 0", got)
	}
}

func TestStateNeedsADownloadUntilTheFolderIsReady(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	if state := pc.State("0.10.0", defaultEngine); state != apitypes.PrepConverterDownload {
		t.Fatalf("State before any download = %s, want download", state)
	}
	if got := repo.requests.Load(); got != 0 {
		t.Errorf("State sent %d requests, want 0", got)
	}
}

func TestEnsureDownloadsAgainWhenAFileChanged(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	// Same size, other bytes: only the hash shows the change.
	changed := strings.Repeat("x", len(testFiles["tools/convert/convert.py"]))
	path := filepath.Join(dir, "0.10.0", "tools", "convert", "convert.py")
	if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	before := repo.requests.Load()
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("Ensure after a change: %v", err)
	}
	if got := repo.requests.Load() - before; got != 2 {
		t.Errorf("requests after a change = %d, want 2", got)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != testFiles["tools/convert/convert.py"] {
		t.Errorf("convert.py after the download = %q, %v", data, err)
	}
}

func TestEnsureReplacesAFolderWithAnExtraFile(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	// A Python file that the pin does not name could be imported by the converter.
	extra := filepath.Join(dir, "0.10.0", "tools", "convert", "json.py")
	if err := os.WriteFile(extra, []byte("raise SystemExit(1)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if state := pc.State("0.10.0", defaultEngine); state != apitypes.PrepConverterDownload {
		t.Fatalf("State with an extra file = %s, want download", state)
	}
	before := repo.requests.Load()
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("Ensure with an extra file: %v", err)
	}
	if got := repo.requests.Load() - before; got != 2 {
		t.Errorf("requests with an extra file = %d, want 2", got)
	}
	if _, err := os.Stat(extra); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the extra file is still there: %v", err)
	}
}

func TestEnsureFailsOnAWrongHashAndLeavesNoStaging(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	repo.files["tools/model_file.py"] = strings.Repeat("y", len(testFiles["tools/model_file.py"]))
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	_, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil)
	wantCode(t, err, apitypes.PrepFailureConverterVerify)
	noStaging(t, dir)
	if _, statErr := os.Stat(filepath.Join(dir, "0.10.0")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the version folder exists after a failed check: %v", statErr)
	}
}

func TestEnsureFailsWhenTheServerFails(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	repo.status = http.StatusNotFound
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	_, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil)
	wantCode(t, err, apitypes.PrepFailureConverterDownload)
	noStaging(t, dir)
}

func TestEnsureRemovesALeftoverStagingFolder(t *testing.T) {
	dir := t.TempDir()
	leftover := filepath.Join(dir, stagingPrefix+"0011223344556677")
	if err := os.MkdirAll(filepath.Join(leftover, "tools"), 0o700); err != nil {
		t.Fatal(err)
	}
	repo := newFakeRepo(t)
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if _, err := os.Stat(leftover); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the leftover staging folder is still there: %v", err)
	}
}

func TestEnsureRefusesWithoutAPinOrForAFork(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	fork := Engine{Version: "0.10.0", Healthy: true, Default: false}
	cases := []struct {
		name    string
		version string
		engine  Engine
	}{
		{"no pin", "0.9.0", defaultEngine},
		{"fork", "0.10.0", fork},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if state := pc.State(tc.version, tc.engine); state != apitypes.PrepConverterNotSupported {
				t.Errorf("State = %s, want not_supported", state)
			}
			_, err := pc.Ensure(context.Background(), tc.version, tc.engine, nil)
			wantCode(t, err, apitypes.PrepFailureConverterMissing)
		})
	}
	if got := repo.requests.Load(); got != 0 {
		t.Errorf("requests for an unsupported version = %d, want 0", got)
	}
}

func TestStateWithoutAPinIsNotSupported(t *testing.T) {
	pc, err := NewPinnedConverters(PinnedOptions{Dir: t.TempDir(), Pins: map[string]ConverterPin{}})
	if err != nil {
		t.Fatalf("NewPinnedConverters with no pins: %v", err)
	}
	if state := pc.State("0.10.0", defaultEngine); state != apitypes.PrepConverterNotSupported {
		t.Errorf("State = %s, want not_supported", state)
	}
}

func TestStateForAForkIsNotSupported(t *testing.T) {
	pc, err := NewPinnedConverters(PinnedOptions{Dir: t.TempDir(), Pins: map[string]ConverterPin{"0.10.0": testPin()}})
	if err != nil {
		t.Fatalf("NewPinnedConverters: %v", err)
	}
	if state := pc.State("0.10.0", Engine{Version: "0.10.0", Healthy: true}); state != apitypes.PrepConverterNotSupported {
		t.Errorf("State for a fork = %s, want not_supported", state)
	}
}

func TestNewRefusesAnUnsafePinPath(t *testing.T) {
	cases := []struct {
		name string
		path string
	}{
		{"absolute", "/etc/convert.py"},
		{"colon at the start", ":convert.py"},
		{"colon", "tools/a:b.py"},
		{"dot dot", "tools/../convert.py"},
		{"backslash", `tools\convert.py`},
		{"empty", ""},
		{"empty element", "tools//convert.py"},
		{"dot element", "tools/./convert.py"},
		{"leading space", "tools/ convert.py"},
		{"trailing space", "tools/convert.py "},
		{"leading dot", "tools/.convert.py"},
		{"trailing dot", "tools/convert."},
		{"control character", "tools/conv\x01ert.py"},
		{"DEL character", "tools/conv\x7fert.py"},
		{"CON", "CON"},
		{"con lower case", "tools/con.py"},
		{"NUL before extension", "tools/NUL.txt"},
		{"COM1", "tools/COM1"},
		{"lpt9 with extension", "tools/lpt9.log"},
		{"hash sign", "tools/a#b.py"},
		{"question mark", "tools/a?b.py"},
		{"percent sign", "tools/a%20b.py"},
		{"star", "tools/*.py"},
		{"angle brackets", "tools/<a>.py"},
		{"double quote", `tools/"a".py`},
		{"pipe", "tools/a|b.py"},
		{"non-ASCII letter", "tools/\u00e9.py"},
		{"tilde", "tools/~a.py"},
		{"plus", "tools/a+b.py"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pin := testPin()
			pin.Files[0].Path = tc.path
			_, err := NewPinnedConverters(PinnedOptions{Dir: t.TempDir(), Pins: map[string]ConverterPin{"0.10.0": pin}})
			if err == nil {
				t.Fatalf("NewPinnedConverters accepted the path %q", tc.path)
			}
		})
	}
}

func TestNewRefusesAFileThatIsAFolderOfAnother(t *testing.T) {
	pin := testPin()
	pin.Files = append(pin.Files, PinnedFile{Path: "tools/model_file.py/inner.py", Size: 1, SHA256: testSum("x")})
	_, err := NewPinnedConverters(PinnedOptions{Dir: t.TempDir(), Pins: map[string]ConverterPin{"0.10.0": pin}})
	if err == nil {
		t.Fatal("NewPinnedConverters accepted a file that is also a folder")
	}
}

func TestNewRefusesABadPin(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ConverterPin)
	}{
		{"version folder with a letter", func(p *ConverterPin) { p.Version = "0.10.0-rc"; p.Commit = testCommit }},
		{"key differs from version", func(p *ConverterPin) { p.Version = "0.9.0" }},
		{"short commit", func(p *ConverterPin) { p.Commit = "abc" }},
		{"no files", func(p *ConverterPin) { p.Files = nil }},
		{"zero size", func(p *ConverterPin) { p.Files[0].Size = 0 }},
		{"short hash", func(p *ConverterPin) { p.Files[0].SHA256 = "abc" }},
		{"upper-case hash", func(p *ConverterPin) { p.Files[0].SHA256 = strings.ToUpper(p.Files[0].SHA256) }},
		{"path named twice", func(p *ConverterPin) { p.Files[1].Path = strings.ToUpper(p.Files[0].Path) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pin := testPin()
			tc.mutate(&pin)
			_, err := NewPinnedConverters(PinnedOptions{Dir: t.TempDir(), Pins: map[string]ConverterPin{"0.10.0": pin}})
			if err == nil {
				t.Fatal("NewPinnedConverters accepted the pin")
			}
		})
	}
}

func TestNewRefusesARelativeFolderOrAPlainSource(t *testing.T) {
	if _, err := NewPinnedConverters(PinnedOptions{Dir: "tools-relative"}); err == nil {
		t.Error("a relative folder was accepted")
	}
	if _, err := NewPinnedConverters(PinnedOptions{Dir: t.TempDir(), BaseURL: "http://example.invalid/basalt"}); err == nil {
		t.Error("a plain http source was accepted")
	}
}

func TestDefaultPinsAreWellFormed(t *testing.T) {
	pins := DefaultConverterPins()
	if _, err := NewPinnedConverters(PinnedOptions{Dir: t.TempDir(), Pins: pins}); err != nil {
		t.Fatalf("the default pins are refused: %v", err)
	}
	required := map[string]bool{
		"tools/convert/convert.py": false,
		"tools/model_file.py":      false,
		"tools/gguf_reader.py":     false,
	}
	for version, pin := range pins {
		if pin.Version != version || pin.Commit == "" {
			t.Errorf("pin %s has version %q and commit %q", version, pin.Version, pin.Commit)
		}
		for _, f := range pin.Files {
			if err := checkPinPath(f.Path); err != nil {
				t.Errorf("file %q: %v", f.Path, err)
			}
			if f.Size <= 0 || !sha256Pattern.MatchString(f.SHA256) {
				t.Errorf("file %q has size %d and hash %q", f.Path, f.Size, f.SHA256)
			}
			if _, ok := required[f.Path]; ok {
				required[f.Path] = true
			}
		}
	}
	for p, found := range required {
		if !found {
			t.Errorf("the default pins do not name %s", p)
		}
	}
}

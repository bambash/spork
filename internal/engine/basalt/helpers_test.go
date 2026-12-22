package basalt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// testKey is the engine key of the tests. It is not a real key.
const testKey = "basalt-test-key-not-a-real-one-0123456789"

// readTestdata returns a recorded text of the build.
func readTestdata(t testing.TB, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mainHelp(t testing.TB) string  { return readTestdata(t, "help-main-0.8.0.txt") }
func serveHelp(t testing.TB) string { return readTestdata(t, "help-serve-0.8.0.txt") }

// call is one run that a fake runner saw.
type call struct {
	Path string
	Args []string
	Dir  string
	Env  []string
}

// answer is what a fake runner gives for one run.
type answer struct {
	res Result
	err error
}

// fakeRunner answers a run from a function of its arguments. It never starts
// a process.
type fakeRunner struct {
	mu    sync.Mutex
	calls []call
	fn    func(c Command) answer
}

func (f *fakeRunner) Run(ctx context.Context, c Command) (Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call{Path: c.Path, Args: append([]string(nil), c.Args...), Dir: c.Dir, Env: append([]string(nil), c.Env...)})
	f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	a := f.fn(c)
	return a.res, a.err
}

func (f *fakeRunner) seen() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

// stdout is an answer of a program that printed text and ended well.
func stdout(text string) answer { return answer{res: Result{Stdout: []byte(text)}} }

// buildRunner plays a build of Basalt: it prints the version and the two help
// texts and refuses every other question, so a test that makes the adapter
// run something else fails.
func buildRunner(t testing.TB, version, mainText, serveText string) *fakeRunner {
	t.Helper()
	return &fakeRunner{fn: func(c Command) answer {
		switch strings.Join(c.Args, " ") {
		case "--version":
			return stdout(version + "\n")
		case "--help":
			// The engine prints its help to the standard error, as the real
			// build does.
			return answer{res: Result{Stderr: []byte(mainText)}}
		case "serve --help":
			return stdout(serveText)
		}
		t.Errorf("the adapter ran a question that it must not ask: %q", c.Args)
		return answer{err: os.ErrInvalid}
	}}
}

// fakeFiles looks at a set of files that a test names. It holds regular files.
type fakeFiles map[string]bool

func (f fakeFiles) Stat(path string) (os.FileInfo, error) {
	if f[filepath.Clean(path)] {
		return fakeInfo{name: filepath.Base(path)}, nil
	}
	return nil, os.ErrNotExist
}

type fakeInfo struct {
	os.FileInfo
	name string
}

func (i fakeInfo) Name() string       { return i.name }
func (i fakeInfo) Mode() os.FileMode  { return 0o644 }
func (i fakeInfo) IsDir() bool        { return false }
func (i fakeInfo) Size() int64        { return 1 }
func (i fakeInfo) ModTime() time.Time { return time.Time{} }
func (i fakeInfo) Sys() any           { return nil }

// testRoot returns an absolute path that works on every system.
func testRoot(t testing.TB) string {
	t.Helper()
	return t.TempDir()
}

// wholeCopy returns the files of a whole copy under root.
func wholeCopy(root string) fakeFiles {
	files := fakeFiles{}
	for _, p := range [][]string{
		{"bin", "basalt.exe"}, {"bin", "basalt-vision.exe"}, {"bin", "cublas64_13.dll"}, {"bin", "cublasLt64_13.dll"},
		{".venv", "Scripts", "python.exe"},
	} {
		files[filepath.Join(append([]string{root}, p...)...)] = true
	}
	return files
}

// buildAdapter returns an adapter whose runner plays the recorded build of
// the tests, and whose environment holds only a search path.
func buildAdapter(t testing.TB, files Files) (*Adapter, *fakeRunner) {
	t.Helper()
	runner := buildRunner(t, "v0.8.0", mainHelp(t), serveHelp(t))
	return New(Options{
		GOOS: "windows", Runner: runner, Files: files,
		Environ: func() []string { return []string{"PATH=" + filepath.Join(os.TempDir(), "enginetest-path")} },
	}), runner
}

// installationOf returns a healthy installation under root.
func installationOf(root string) engine.Installation {
	return engine.Installation{
		Engine: engine.Basalt, Version: "v0.8.0", Root: root,
		Executable: filepath.Join(root, "bin", ExecutableName), Health: engine.HealthOK,
	}
}

// capsOf returns the capabilities of the recorded build.
func capsOf(t testing.TB) engine.Capabilities {
	t.Helper()
	a, _ := buildAdapter(t, wholeCopy("/"))
	caps, err := a.Capabilities(context.Background(), installationOf(testRoot(t)))
	if err != nil {
		t.Fatal(err)
	}
	return caps
}

// validRequest returns a launch request that the adapter accepts. Its
// folders are absolute, and nothing is created in them.
func validRequest(t testing.TB) engine.LaunchRequest {
	t.Helper()
	root := testRoot(t)
	dir := t.TempDir()
	return engine.LaunchRequest{
		Installation: installationOf(root),
		Capabilities: capsOf(t),
		Model: engine.ModelRef{
			ID: "mirepoix-9b", Name: "mirepoix-9b", Format: engine.FormatBasaltPack,
			Path: filepath.Join(dir, "models", "Mirepoix-9B-NVFP4.basalt"),
		},
		Options: engine.Options{"max-context": engine.Int(32768), "kv": engine.String("int8")},
		BaseEnv: []string{"PATH=" + filepath.Join(dir, "path"), "SystemRoot=" + filepath.Join(dir, "windows"), "TEMP=" + dir, "USERPROFILE=" + dir},
		Host:    "127.0.0.1",
		Port:    49152,
		Key:     engine.NewSecret(testKey),
		// Plan writes nothing, so the folder is never created.
		InstanceDir: filepath.Join(dir, "instance"),
	}
}

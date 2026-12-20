package llamacpp

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// copyLayout says which files a fake copy of llama.cpp holds.
type copyLayout struct {
	// release puts the program in build/bin/Release below the root.
	release bool
	// missing names files to leave out.
	missing []string
	// behavior and build steer the fake program.
	behavior string
	build    string
	// extra maps a name, relative to the root, to the text of a file.
	extra map[string]string
}

// makeCopy builds a folder that looks like a copy of llama.cpp, with the test
// binary as the program. It returns the root and the folder of the program.
func makeCopy(t *testing.T, l copyLayout) (rootDir, exeDir string) {
	t.Helper()
	rootDir = t.TempDir()
	exeDir = rootDir
	if l.release {
		exeDir = filepath.Join(rootDir, "build", "bin", "Release")
	}
	if err := os.MkdirAll(exeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	self := fakeProgram(t)
	for _, name := range []string{ExecutableName, "llama-server-impl.dll", "ggml-cuda.dll", "cudart64_13.dll", "cublas64_13.dll", "cublasLt64_13.dll", "ggml.dll"} {
		if slices.Contains(l.missing, name) {
			continue
		}
		path := filepath.Join(exeDir, name)
		if name == ExecutableName {
			linkOrCopy(t, self, path)
		} else if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	build := l.build
	if build == "" {
		build = upstreamDir
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(exeDir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(fakeBehaviorFile, l.behavior)
	write(fakeVersionFile, recorded(t, build, "version.stderr.txt"))
	for name, text := range l.extra {
		path := filepath.Join(rootDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return rootDir, exeDir
}

var (
	fakeOnce sync.Once
	fakePath string
	fakeErr  error
)

// fakeProgram returns a copy of the test binary that no process runs, and
// that lives until the test binary ends. A running program cannot be deleted
// on Windows, and the copies in the folders of the tests are links to this
// one.
func fakeProgram(t *testing.T) string {
	t.Helper()
	fakeOnce.Do(func() {
		self, err := os.Executable()
		if err != nil {
			fakeErr = err
			return
		}
		dir, err := os.MkdirTemp("", "spork-llamacpp-fake-")
		if err != nil {
			fakeErr = err
			return
		}
		fakeDirs = append(fakeDirs, dir)
		fakePath = filepath.Join(dir, "master.exe")
		fakeErr = copyFile(self, fakePath)
	})
	if fakeErr != nil {
		t.Fatalf("make the fake program: %v", fakeErr)
	}
	return fakePath
}

func copyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

func linkOrCopy(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Link(from, to); err == nil {
		return
	}
	if err := copyFile(from, to); err != nil {
		t.Fatal(err)
	}
}

func problemCodes(inst engine.Installation) []string {
	var out []string
	for _, p := range inst.Problems {
		out = append(out, p.Code)
	}
	return out
}

// probeAdapter returns an adapter with the real runner. The PATH that it sees
// is the one given.
func probeAdapter(path string) *Adapter { return probeAdapterWithin(path, 30*time.Second) }

// probeAdapterWithin is probeAdapter with a time limit for --version. The
// first run of a new program can take seconds on a busy machine, so only a test
// that waits for the limit sets a short one.
func probeAdapterWithin(path string, limit time.Duration) *Adapter {
	return New(Deps{
		Environ:        func() []string { return []string{"PATH=" + path, "SystemRoot=" + os.Getenv("SystemRoot")} },
		VersionTimeout: limit,
	})
}

func TestProbeLayouts(t *testing.T) {
	tests := []struct {
		name        string
		layout      copyLayout
		wantVersion string
		wantChannel string
	}{
		{"flat copy of the upstream build", copyLayout{}, "b13504-53e4a1aa6", ChannelUpstream},
		{"flat copy that prints the version to standard output", copyLayout{behavior: "stdout"}, "b13504-53e4a1aa6", ChannelUpstream},
		{"release layout of the Unsloth build, channel from the build line",
			copyLayout{release: true, build: unslothDir}, "b13171-d967bd480", ChannelUnsloth},
		{"release layout with a file that states the source",
			copyLayout{release: true, build: upstreamDir, extra: map[string]string{sourceFile: `{"published_repo": "unslothai/llama.cpp"}`}},
			"b13504-53e4a1aa6", ChannelUnsloth},
		{"a file that states another source beats the build line",
			copyLayout{build: unslothDir, extra: map[string]string{sourceFile: `{"binary_repo": "ggml-org/llama.cpp"}`}},
			"b13171-d967bd480", ChannelUpstream},
		{"a file that holds no source falls back to the build line",
			copyLayout{build: unslothDir, extra: map[string]string{sourceFile: `not json`}}, "b13171-d967bd480", ChannelUnsloth},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rootDir, exeDir := makeCopy(t, tt.layout)
			inst, err := probeAdapter("").Probe(context.Background(), rootDir)
			if err != nil {
				t.Fatal(err)
			}
			if inst.Health != engine.HealthOK || len(inst.Problems) != 0 {
				t.Errorf("health = %s, problems = %v", inst.Health, inst.Problems)
			}
			if inst.Version != tt.wantVersion || inst.Channel != tt.wantChannel {
				t.Errorf("version = %q, channel = %q, want %q and %q", inst.Version, inst.Channel, tt.wantVersion, tt.wantChannel)
			}
			if inst.Engine != engine.LlamaCpp || inst.Managed {
				t.Errorf("engine = %q, managed = %v", inst.Engine, inst.Managed)
			}
			if inst.Root != rootDir || inst.Executable != filepath.Join(exeDir, ExecutableName) {
				t.Errorf("root = %q, executable = %q", inst.Root, inst.Executable)
			}
			// The probe runs --version and nothing else, and starts no server.
			args, _ := os.ReadFile(filepath.Join(exeDir, fakeArgsFile))
			if strings.TrimSpace(string(args)) != "--version" {
				t.Errorf("the program ran with %q, want --version once", args)
			}
		})
	}
}

func TestProbeAcceptsTheFolderOfTheProgramInsideARoot(t *testing.T) {
	rootDir, exeDir := makeCopy(t, copyLayout{release: true})
	inst, err := probeAdapter("").Probe(context.Background(), exeDir)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Root != exeDir || inst.Executable != filepath.Join(exeDir, ExecutableName) {
		t.Errorf("root = %q, executable = %q (root of the copy: %q)", inst.Root, inst.Executable, rootDir)
	}
}

func TestProbeHealth(t *testing.T) {
	cudaRuntimeFiles := []string{"cudart64_13.dll", "cublas64_13.dll", "cublasLt64_13.dll"}
	tests := []struct {
		name   string
		layout copyLayout
		path   func(t *testing.T) string
		health engine.Health
		codes  []string
		// ran is true when the program is expected to run.
		ran bool
	}{
		{"no CUDA backend runs on the CPU", copyLayout{missing: []string{"ggml-cuda.dll"}}, nil,
			engine.HealthDegraded, []string{ProblemCUDABackendMissing}, true},
		{"no CUDA backend and no runtime says the backend only", copyLayout{missing: append([]string{"ggml-cuda.dll"}, cudaRuntimeFiles...)}, nil,
			engine.HealthDegraded, []string{ProblemCUDABackendMissing}, true},
		{"runtime libraries missing", copyLayout{missing: cudaRuntimeFiles}, nil,
			engine.HealthDegraded, []string{ProblemCUDARuntimeMissing}, true},
		{"one runtime library missing", copyLayout{missing: []string{"cublasLt64_13.dll"}}, nil,
			engine.HealthDegraded, []string{ProblemCUDARuntimeMissing}, true},
		{"runtime libraries in a folder of PATH, with another number", copyLayout{missing: cudaRuntimeFiles},
			func(t *testing.T) string {
				dir := t.TempDir()
				for _, name := range []string{"CUDART64_12.dll", "cublas64_12.dll", "cublasLt64_12.dll"} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return "relative" + string(os.PathListSeparator) + dir
			}, engine.HealthOK, nil, true},
		{"runtime libraries on PATH, one still missing", copyLayout{missing: cudaRuntimeFiles},
			func(t *testing.T) string {
				dir := t.TempDir()
				for _, name := range []string{"cudart64_13.dll", "cublas64_13.dll"} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return dir
			}, engine.HealthDegraded, []string{ProblemCUDARuntimeMissing}, true},
		{"server library missing", copyLayout{missing: []string{"llama-server-impl.dll"}}, nil,
			engine.HealthBroken, []string{ProblemServerLibMissing}, false},
		{"nonsense answer", copyLayout{behavior: "nonsense"}, nil, engine.HealthBroken, []string{ProblemVersionUnreadable}, true},
		{"ends with an error", copyLayout{behavior: "fail"}, nil, engine.HealthBroken, []string{ProblemNotRunnable}, true},
		{"hangs past the limit", copyLayout{behavior: "hang"}, nil, engine.HealthBroken, []string{ProblemNoAnswer}, true},
		{"broken and without the CUDA backend", copyLayout{behavior: "nonsense", missing: []string{"ggml-cuda.dll"}}, nil,
			engine.HealthBroken, []string{ProblemVersionUnreadable, ProblemCUDABackendMissing}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rootDir, exeDir := makeCopy(t, tt.layout)
			path := ""
			if tt.path != nil {
				path = tt.path(t)
			}
			limit := 30 * time.Second
			if tt.layout.behavior == "hang" {
				limit = time.Second
			}
			inst, err := probeAdapterWithin(path, limit).Probe(context.Background(), rootDir)
			if err != nil {
				t.Fatal(err)
			}
			if inst.Health != tt.health || !slices.Equal(problemCodes(inst), tt.codes) {
				t.Errorf("health = %s, problems = %v, want %s and %v", inst.Health, inst.Problems, tt.health, tt.codes)
			}
			for _, p := range inst.Problems {
				if strings.TrimSpace(p.Message) == "" || strings.Contains(p.Message, rootDir) {
					t.Errorf("problem %s has a message that is empty or holds a path: %q", p.Code, p.Message)
				}
			}
			_, statErr := os.Stat(filepath.Join(exeDir, fakeArgsFile))
			if ran := statErr == nil; ran != tt.ran {
				t.Errorf("the program ran = %v, want %v", ran, tt.ran)
			}
			if inst.Health != engine.HealthOK && tt.codes == nil {
				t.Errorf("health %s with no problem", inst.Health)
			}
		})
	}
}

func TestProbeRefusesAFolderWithoutACopy(t *testing.T) {
	empty := t.TempDir()
	file := filepath.Join(empty, "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A folder named like the program is no program.
	if err := os.MkdirAll(filepath.Join(empty, "dir", ExecutableName), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"empty":         empty,
		"missing":       filepath.Join(empty, "nothing"),
		"a file":        file,
		"a folder name": filepath.Join(empty, "dir"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := probeAdapter("").Probe(context.Background(), dir)
			if !engine.HasCode(err, engine.CodeNotAnInstall) {
				t.Fatalf("error = %v, want the code %q", err, engine.CodeNotAnInstall)
			}
			if strings.Contains(err.Error(), dir) {
				t.Errorf("the error holds the path: %v", err)
			}
		})
	}
}

func TestProbeStopsWhenTheCallerStops(t *testing.T) {
	rootDir, _ := makeCopy(t, copyLayout{behavior: "hang"})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	a := New(Deps{VersionTimeout: time.Minute})
	_, err := a.Probe(ctx, rootDir)
	if err == nil {
		t.Fatal("Probe gave no error after its context ended")
	}
	if engine.HasCode(err, engine.CodeNotAnInstall) {
		t.Errorf("error = %v", err)
	}
}

func TestProbeIsTheSameTwice(t *testing.T) {
	rootDir, _ := makeCopy(t, copyLayout{release: true, build: unslothDir})
	a := probeAdapter("")
	first, err1 := a.Probe(context.Background(), rootDir)
	second, err2 := a.Probe(context.Background(), rootDir)
	if err1 != nil || err2 != nil || first.Version != second.Version || first.Health != second.Health || first.Root != second.Root {
		t.Errorf("two probes differ: %+v %v / %+v %v", first, err1, second, err2)
	}
}

func TestBuildNumber(t *testing.T) {
	for version, want := range map[string]int{"b13504-53e4a1aa6": 13504, "b1-x": 1} {
		if got, ok := BuildNumber(version); !ok || got != want {
			t.Errorf("BuildNumber(%q) = %d, %v", version, got, ok)
		}
	}
	for _, version := range []string{"", "13504", "b-x", "bx-y", "b0-x", "v1"} {
		if _, ok := BuildNumber(version); ok {
			t.Errorf("BuildNumber(%q) is ok", version)
		}
	}
}

func TestParseVersion(t *testing.T) {
	for text, want := range map[string]string{
		"version: 1.2.0-dev (build 13504, commit 53E4A1AA6)\nbuilt with Clang": "b13504-53e4a1aa6",
		"version: 4567 (abcdef0)\nbuilt with gcc":                              "b4567-abcdef0",
		"\n\nversion: 1.0 (build 7, commit a1)":                                "b7-a1",
	} {
		if got, ok := parseVersion(text); !ok || got != want {
			t.Errorf("parseVersion(%q) = %q, %v, want %q", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "version:", "version: x (build y, commit z)", "a version: 1.0 (build 7, commit a1)", "usage: llama-server"} {
		if v, ok := parseVersion(text); ok {
			t.Errorf("parseVersion(%q) = %q", text, v)
		}
	}
}

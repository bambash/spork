package basalt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func problemCodes(inst engine.Installation) []string {
	var codes []string
	for _, p := range inst.Problems {
		codes = append(codes, p.Code)
	}
	return codes
}

// probeWith probes a folder with a runner that answers --version and nothing
// else.
func probeWith(t *testing.T, files Files, dir string, answerOf func(Command) answer, environ ...string) (engine.Installation, error) {
	t.Helper()
	return probeWithGOOS(t, "windows", files, dir, answerOf, environ...)
}

func probeWithGOOS(t *testing.T, goos string, files Files, dir string, answerOf func(Command) answer, environ ...string) (engine.Installation, error) {
	t.Helper()
	runner := &fakeRunner{fn: func(c Command) answer {
		if !slices.Equal(c.Args, []string{"--version"}) {
			t.Errorf("Probe ran %q: it may run --version only", c.Args)
		}
		return answerOf(c)
	}}
	a := New(Options{GOOS: goos, Runner: runner, Files: files, Environ: func() []string { return environ }})
	return a.Probe(context.Background(), dir)
}

func version(v string) func(Command) answer { return func(Command) answer { return stdout(v) } }

func TestProbeWholeCopy(t *testing.T) {
	root := testRoot(t)
	inst, err := probeWith(t, wholeCopy(root), root, version("v0.8.0\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := engine.Installation{
		Engine: engine.Basalt, Version: "v0.8.0", Root: root,
		Executable: filepath.Join(root, "bin", "basalt.exe"), Health: engine.HealthOK,
	}
	if inst.Engine != want.Engine || inst.Version != want.Version || inst.Root != want.Root || inst.Executable != want.Executable ||
		inst.Health != want.Health || len(inst.Problems) != 0 || inst.Managed {
		t.Errorf("Probe = %+v, want %+v", inst, want)
	}
}

func TestProbeTheBinFolderGivesTheRoot(t *testing.T) {
	root := testRoot(t)
	for _, dir := range []string{filepath.Join(root, "bin"), filepath.Join(root, "bin") + string(os.PathSeparator), root + string(os.PathSeparator)} {
		inst, err := probeWith(t, wholeCopy(root), dir, version("v0.8.0"))
		if err != nil {
			t.Fatalf("%q: %v", dir, err)
		}
		if inst.Root != root || inst.Executable != filepath.Join(root, "bin", "basalt.exe") {
			t.Errorf("%q: root %q, program %q", dir, inst.Root, inst.Executable)
		}
	}
	// The folder "BIN" of a root works as well on Windows, and a folder called
	// bin that holds no program is no copy.
	empty := filepath.Join(testRoot(t), "bin")
	if _, err := probeWith(t, fakeFiles{}, empty, version("v0.8.0")); !engine.HasCode(err, engine.CodeNotAnInstall) {
		t.Errorf("an empty bin folder: %v", err)
	}
}

func TestProbeFolderWithoutAnInstall(t *testing.T) {
	root := testRoot(t)
	files := wholeCopy(root)
	delete(files, filepath.Join(root, "bin", "basalt.exe"))
	for name, dir := range map[string]string{
		"no program":        root,
		"an empty path":     "",
		"a relative path":   filepath.Join("some", "folder"),
		"a missing folder":  filepath.Join(root, "missing"),
		"a folder in a bin": filepath.Join(root, "bin", "inner"),
	} {
		inst, err := probeWith(t, files, dir, version("v0.8.0"))
		if !engine.HasCode(err, engine.CodeNotAnInstall) {
			t.Errorf("%s: error %v, want %q", name, err, engine.CodeNotAnInstall)
		}
		if inst.Executable != "" {
			t.Errorf("%s: an installation with an error", name)
		}
	}
}

func TestProbeProblems(t *testing.T) {
	root := testRoot(t)
	libDir := filepath.Join(testRoot(t), "cuda", "bin")
	without := func(parts ...string) fakeFiles {
		files := wholeCopy(root)
		delete(files, filepath.Join(append([]string{root}, parts...)...))
		return files
	}
	cases := []struct {
		name       string
		files      fakeFiles
		answer     func(Command) answer
		environ    []string
		wantHealth engine.Health
		wantCodes  []string
		wantVer    string
		inMessage  string
	}{
		{"no Python environment", without(".venv", "Scripts", "python.exe"), version("v0.8.0"), nil,
			engine.HealthBroken, []string{ProblemPythonMissing}, "v0.8.0", "uv sync"},
		{"one library missing", without("bin", "cublasLt64_13.dll"), version("v0.8.0"), nil,
			engine.HealthBroken, []string{ProblemCublasMissing}, "v0.8.0", "cublasLt64_13.dll"},
		{"both libraries missing", func() fakeFiles {
			f := without("bin", "cublasLt64_13.dll")
			delete(f, filepath.Join(root, "bin", "cublas64_13.dll"))
			return f
		}(), version("v0.8.0"), nil, engine.HealthBroken, []string{ProblemCublasMissing, ProblemCublasMissing}, "v0.8.0", "cublas64_13.dll"},
		{"the libraries are in a folder of the search path", func() fakeFiles {
			f := without("bin", "cublasLt64_13.dll")
			delete(f, filepath.Join(root, "bin", "cublas64_13.dll"))
			f[filepath.Join(libDir, "cublas64_13.dll")] = true
			f[filepath.Join(libDir, "cublasLt64_13.dll")] = true
			return f
		}(), version("v0.8.0"), []string{"PATH=" + filepath.Join(testRoot(t), "other") + string(os.PathListSeparator) + libDir}, engine.HealthOK, nil, "v0.8.0", ""},
		{"a library in a relative folder of the search path does not count", func() fakeFiles {
			f := without("bin", "cublasLt64_13.dll")
			f[filepath.Join("lib", "cublasLt64_13.dll")] = true
			return f
		}(), version("v0.8.0"), []string{"PATH=lib"}, engine.HealthBroken, []string{ProblemCublasMissing}, "v0.8.0", ""},
		{"no vision sidecar", without("bin", "basalt-vision.exe"), version("v0.8.0"), nil,
			engine.HealthDegraded, []string{ProblemVisionMissing}, "v0.8.0", "dynamic"},
		{"every part missing", fakeFiles{filepath.Join(root, "bin", "basalt.exe"): true}, version("v0.8.0"), nil,
			engine.HealthBroken, []string{ProblemPythonMissing, ProblemCublasMissing, ProblemCublasMissing, ProblemVisionMissing}, "v0.8.0", ""},
		{"an executable that prints nonsense", wholeCopy(root), version("Hello, world!\n"), nil,
			engine.HealthBroken, []string{ProblemVersion}, "", "not a version"},
		{"an executable that prints two lines", wholeCopy(root), version("v0.8.0\nv0.9.0\n"), nil,
			engine.HealthBroken, []string{ProblemVersion}, "", ""},
		{"an executable that prints nothing", wholeCopy(root), version(""), nil,
			engine.HealthBroken, []string{ProblemVersion}, "", ""},
		{"an executable that hangs past the limit", wholeCopy(root), func(Command) answer { return answer{err: ErrTimeout} }, nil,
			engine.HealthBroken, []string{ProblemNoAnswer}, "", "did not answer"},
		{"an executable that does not start", wholeCopy(root), func(Command) answer { return answer{err: errors.New("exec format error")} }, nil,
			engine.HealthBroken, []string{ProblemNotRunning}, "", "does not start"},
		{"an executable that ends with an error", wholeCopy(root), func(Command) answer { return answer{res: Result{ExitCode: 3, Stdout: []byte("v0.8.0")}} }, nil,
			engine.HealthBroken, []string{ProblemExit}, "", ""},
		{"a version of a fork", wholeCopy(root), version("v0.8.0-n1x-opt.2\n"), nil, engine.HealthOK, nil, "v0.8.0-n1x-opt.2", ""},
		{"a version with a build identifier", wholeCopy(root), version("v0.11.0 (14a54d7236)\r\n"), nil, engine.HealthOK, nil, "v0.11.0", ""},
		{"a fork version with a build identifier", wholeCopy(root), version("v0.8.0-n1x-opt.2 (abc1234)\n"), nil, engine.HealthOK, nil, "v0.8.0-n1x-opt.2", ""},
		{"a word before the version", wholeCopy(root), version("Basalt v0.11.0 (14a54d7236)"), nil,
			engine.HealthBroken, []string{ProblemVersion}, "", "not a version"},
		{"text after the build identifier", wholeCopy(root), version("v0.11.0 (14a54d7236) extra"), nil,
			engine.HealthBroken, []string{ProblemVersion}, "", "not a version"},
		{"an empty build identifier", wholeCopy(root), version("v0.11.0 ()"), nil,
			engine.HealthBroken, []string{ProblemVersion}, "", "not a version"},
		{"two spaces before the build identifier", wholeCopy(root), version("v0.11.0  (14a54d7236)"), nil,
			engine.HealthBroken, []string{ProblemVersion}, "", "not a version"},
		{"a version of a newer build", wholeCopy(root), version("0.10.12\n"), nil, engine.HealthOK, nil, "0.10.12", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inst, err := probeWith(t, tc.files, root, tc.answer, tc.environ...)
			if err != nil {
				t.Fatal(err)
			}
			if inst.Health != tc.wantHealth {
				t.Errorf("health = %q, want %q (problems %v)", inst.Health, tc.wantHealth, problemCodes(inst))
			}
			if got := problemCodes(inst); !slices.Equal(got, tc.wantCodes) {
				t.Errorf("problems = %v, want %v", got, tc.wantCodes)
			}
			if inst.Version != tc.wantVer {
				t.Errorf("version = %q, want %q", inst.Version, tc.wantVer)
			}
			var messages []string
			for _, p := range inst.Problems {
				if strings.TrimSpace(p.Message) == "" {
					t.Errorf("the problem %q has no message", p.Code)
				}
				if strings.Contains(p.Message, root) {
					t.Errorf("the message holds a path: %q", p.Message)
				}
				messages = append(messages, p.Message)
			}
			if tc.inMessage != "" && !strings.Contains(strings.Join(messages, "\n"), tc.inMessage) {
				t.Errorf("no message holds %q: %q", tc.inMessage, messages)
			}
		})
	}
}

func TestProbeRunsOnlyTheVersionInTheRootWithAScrubbedEnvironment(t *testing.T) {
	root := testRoot(t)
	var got Command
	runner := &fakeRunner{fn: func(c Command) answer { got = c; return stdout("v0.8.0") }}
	a := New(Options{GOOS: "windows", Runner: runner, Files: wholeCopy(root), Environ: func() []string {
		return []string{"PATH=" + filepath.Join(root, "bin"), "SystemRoot=x", "HF_TOKEN=leak", "PYTHONPATH=leak", "OPENAI_API_KEY=leak"}
	}})
	if _, err := a.Probe(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if got.Path != filepath.Join(root, "bin", "basalt.exe") || got.Dir != root || !slices.Equal(got.Args, []string{"--version"}) {
		t.Errorf("run = %+v", got)
	}
	if got.Timeout <= 0 || got.Timeout > 10*1e9 {
		t.Errorf("time limit = %v, want a few seconds", got.Timeout)
	}
	for _, entry := range got.Env {
		if strings.Contains(entry, "leak") {
			t.Errorf("the environment holds %q", entry)
		}
	}
	if !slices.Contains(got.Env, "PYTHONUTF8=1") {
		t.Error("no UTF-8 for Python")
	}
}

func TestProbeStopsWhenTheCallerGivesUp(t *testing.T) {
	root := testRoot(t)
	ctx, cancel := context.WithCancel(context.Background())
	runner := &fakeRunner{fn: func(Command) answer { cancel(); return answer{err: ErrTimeout} }}
	a := New(Options{GOOS: "windows", Runner: runner, Files: wholeCopy(root), Environ: func() []string { return nil }})
	if _, err := a.Probe(ctx, root); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want a canceled context", err)
	}
}

func TestProbeIsRepeatable(t *testing.T) {
	root := testRoot(t)
	files := wholeCopy(root)
	delete(files, filepath.Join(root, ".venv", "Scripts", "python.exe"))
	first, err := probeWith(t, files, root, version("v0.8.0"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := probeWith(t, files, root, version("v0.8.0"))
	if err != nil || !slices.Equal(problemCodes(first), problemCodes(second)) || first.Version != second.Version {
		t.Error("two probes of one folder differ")
	}
}

func linuxCopy(root string) fakeFiles {
	files := fakeFiles{}
	for _, path := range []string{
		filepath.Join(root, "bin", "basalt"),
		filepath.Join(root, "bin", "basalt-vision"),
		filepath.Join(root, "bin", "libcublas.so.13"),
		filepath.Join(root, "bin", "libcublasLt.so.13"),
		filepath.Join(root, ".venv", "bin", "python"),
	} {
		files[path] = true
	}
	return files
}

func TestProbeLinuxCopy(t *testing.T) {
	root := testRoot(t)
	inst, err := probeWithGOOS(t, "linux", linuxCopy(root), root, version("v0.10.0"))
	if err != nil {
		t.Fatal(err)
	}
	if inst.Executable != filepath.Join(root, "bin", "basalt") || inst.Health != engine.HealthOK || len(inst.Problems) != 0 {
		t.Errorf("Probe = %+v, want a healthy Linux copy", inst)
	}
}

func TestProbeLinuxProblems(t *testing.T) {
	root := testRoot(t)
	t.Run("missing Python", func(t *testing.T) {
		files := linuxCopy(root)
		delete(files, filepath.Join(root, ".venv", "bin", "python"))
		inst, err := probeWithGOOS(t, "linux", files, root, version("v0.10.0"))
		if err != nil {
			t.Fatal(err)
		}
		if inst.Health != engine.HealthBroken || !slices.Contains(problemCodes(inst), ProblemPythonMissing) {
			t.Errorf("Probe = %+v, want missing Python", inst)
		}
	})
	t.Run("doctor owns the cuBLAS check", func(t *testing.T) {
		files := linuxCopy(root)
		delete(files, filepath.Join(root, "bin", "libcublas.so.13"))
		delete(files, filepath.Join(root, "bin", "libcublasLt.so.13"))
		inst, err := probeWithGOOS(t, "linux", files, root, version("v0.10.0"))
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(problemCodes(inst), ProblemCublasMissing) {
			t.Errorf("Probe duplicated the doctor's loader check: %+v", inst.Problems)
		}
	})
}

func TestCandidatesLinux(t *testing.T) {
	root := testRoot(t)
	files := fakeFiles{filepath.Join(root, "bin", "basalt"): true}
	a := New(Options{GOOS: "linux", Files: files})
	got := a.Candidates(func(name string) string {
		if name == "PATH" {
			return filepath.Join(root, "bin")
		}
		return ""
	})
	if !slices.Equal(got, []string{root}) {
		t.Errorf("Candidates = %q, want %q", got, []string{root})
	}
}

func TestOtherPlatformLauncherIsNotAnInstall(t *testing.T) {
	for _, tt := range []struct{ goos, name string }{{"windows", "basalt"}, {"linux", "basalt.exe"}} {
		t.Run(tt.goos, func(t *testing.T) {
			root := testRoot(t)
			files := fakeFiles{filepath.Join(root, "bin", tt.name): true}
			runner := &fakeRunner{fn: func(Command) answer {
				t.Error("Probe ran a launcher of another platform")
				return answer{}
			}}
			a := New(Options{GOOS: tt.goos, Files: files, Runner: runner})
			if got := a.Candidates(func(name string) string {
				if name == "PATH" {
					return filepath.Join(root, "bin")
				}
				return ""
			}); len(got) != 0 {
				t.Errorf("Candidates = %q, want none", got)
			}
			if _, err := a.Probe(context.Background(), root); !engine.HasCode(err, engine.CodeNotAnInstall) {
				t.Errorf("Probe error = %v, want CodeNotAnInstall", err)
			}
		})
	}
}

func TestCandidates(t *testing.T) {
	base := testRoot(t)
	one, two, three := filepath.Join(base, "one"), filepath.Join(base, "two"), filepath.Join(base, "three")
	files := fakeFiles{
		filepath.Join(one, "bin", "basalt.exe"):  true,
		filepath.Join(two, "basalt.exe"):         true, // not a bin folder
		filepath.Join(three, "bin", "other.exe"): true,
	}
	list := strings.Join([]string{
		filepath.Join(one, "bin"), "", "relative" + string(os.PathSeparator) + "bin", filepath.Join(three, "bin"),
		two, filepath.Join(one, "bin") + string(os.PathSeparator), filepath.Join(base, "missing", "bin"),
	}, string(os.PathListSeparator))
	a := New(Options{GOOS: "windows", Files: files})
	for _, name := range []string{"PATH", "Path"} {
		got := a.Candidates(func(n string) string {
			if n == name {
				return list
			}
			return ""
		})
		if !slices.Equal(got, []string{one}) {
			t.Errorf("with %s: candidates = %q, want %q", name, got, []string{one})
		}
	}
	if got := a.Candidates(func(string) string { return "" }); len(got) != 0 {
		t.Errorf("an empty search path gives %q", got)
	}
}

// TestFileNamesFollowOneRule checks the names of the files of each system.
// Windows has its own names. Every other system has the Unix names.
func TestFileNamesFollowOneRule(t *testing.T) {
	cases := []struct {
		goos, launcher, vision, python string
	}{
		{"windows", "basalt.exe", "basalt-vision.exe", filepath.Join("root", ".venv", "Scripts", "python.exe")},
		{"linux", "basalt", "basalt-vision", filepath.Join("root", ".venv", "bin", "python")},
		{"darwin", "basalt", "basalt-vision", filepath.Join("root", ".venv", "bin", "python")},
	}
	for _, tc := range cases {
		t.Run(tc.goos, func(t *testing.T) {
			if got := executableNameForGOOS(tc.goos); got != tc.launcher {
				t.Errorf("launcher = %q, want %q", got, tc.launcher)
			}
			if got := visionExecutable(tc.goos); got != tc.vision {
				t.Errorf("vision sidecar = %q, want %q", got, tc.vision)
			}
			if got := pythonExecutable("root", tc.goos); got != tc.python {
				t.Errorf("Python = %q, want %q", got, tc.python)
			}
		})
	}
}

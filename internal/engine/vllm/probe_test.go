package vllm

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func probeAdapter(t *testing.T) *Adapter {
	t.Helper()
	// The probe starts no process: the runner fails the test when it is
	// called.
	return New(Options{Runner: failRunner(t)})
}

func TestProbeWholeCopy(t *testing.T) {
	root := buildCopy(t, filepath.Join(t.TempDir(), "copy"), copyShape{})
	inst, err := probeAdapter(t).Probe(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	want := engine.Installation{
		Engine: engine.VLLM, Version: testVersion, Root: root,
		Executable: filepath.Join(root, ".venv", "Scripts", "vllm.exe"), Health: engine.HealthOK,
	}
	if !reflect.DeepEqual(inst, want) {
		t.Fatalf("got %+v\nwant %+v", inst, want)
	}
}

func TestProbeAcceptsTheVenvAndItsScriptsFolder(t *testing.T) {
	root := buildCopy(t, filepath.Join(t.TempDir(), "copy"), copyShape{})
	a := probeAdapter(t)
	for _, dir := range []string{
		filepath.Join(root, ".venv"),
		filepath.Join(root, ".venv", "Scripts"),
		root + string(filepath.Separator),
		filepath.Join(root, ".venv") + string(filepath.Separator),
		filepath.Join(root, "x", ".."),
	} {
		inst, err := a.Probe(t.Context(), dir)
		if err != nil {
			t.Errorf("%s: %v", dir, err)
			continue
		}
		if inst.Root != root {
			t.Errorf("%s: root %q, want %q", dir, inst.Root, root)
		}
	}
}

func TestProbeNotAnInstall(t *testing.T) {
	tmp := t.TempDir()
	empty := filepath.Join(tmp, "empty")
	if err := os.MkdirAll(filepath.Join(empty, ".venv", "Scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(tmp, "file.txt")
	write(t, file, []byte("x"))
	// A folder named vllm.exe is no program.
	asDir := filepath.Join(tmp, "asdir")
	if err := os.MkdirAll(filepath.Join(asDir, ".venv", "Scripts", "vllm.exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := probeAdapter(t)
	for _, dir := range []string{"", tmp, empty, filepath.Join(tmp, "missing"), file, asDir, filepath.Join(empty, ".venv"), filepath.Join(empty, ".venv", "Scripts")} {
		if _, err := a.Probe(t.Context(), dir); !engine.HasCode(err, engine.CodeNotAnInstall) {
			t.Errorf("%q: got %v", dir, err)
		}
	}
}

func TestProbeProblems(t *testing.T) {
	tests := []struct {
		name   string
		shape  copyShape
		health engine.Health
		codes  []string
	}{
		{"no package record", copyShape{noRecord: true}, engine.HealthBroken, []string{ProblemPackageRecord}},
		{"two package records", copyShape{twoRecords: true}, engine.HealthBroken, []string{ProblemPackageTwice}},
		{"no version line", copyShape{badMetadata: "Metadata-Version: 2.1\nName: vllm\n\nVersion: 1.0\n"}, engine.HealthBroken, []string{ProblemPackageRead}},
		{"a version that is no version", copyShape{badMetadata: "Version: not a version!\n"}, engine.HealthBroken, []string{ProblemPackageRead}},
		{"no package folder", copyShape{noPackage: true}, engine.HealthBroken, []string{ProblemPackageMissing}},
		{"the python is gone", copyShape{noHome: true}, engine.HealthBroken, []string{ProblemPythonGone}},
		{"no pyvenv.cfg", copyShape{noConfig: true}, engine.HealthBroken, []string{ProblemVenvConfig}},
		{"python 3.12", copyShape{pyVersion: "3.12.4"}, engine.HealthBroken, []string{ProblemPythonVersion}},
		{"python 3.130", copyShape{pyVersion: "3.130.1"}, engine.HealthBroken, []string{ProblemPythonVersion}},
		{"python for x64", copyShape{x64: true}, engine.HealthBroken, []string{ProblemPythonArch}},
		{"python that is no PE file", copyShape{notPE: true}, engine.HealthDegraded, []string{ProblemPythonUnchecked}},
		{"no python.exe", copyShape{noPython: true}, engine.HealthBroken, []string{ProblemPythonMissing, ProblemPythonUnchecked}},
		{"no torch", copyShape{noTorch: true}, engine.HealthBroken, []string{ProblemTorchMissing}},
		{"torch without a library folder", copyShape{noTorchLib: true}, engine.HealthBroken, []string{ProblemCUDAMissing}},
		{"torch without cudart", copyShape{noCUDA: true}, engine.HealthBroken, []string{ProblemCUDAMissing}},
		{"torch without cublas", copyShape{noCuBLAS: true}, engine.HealthBroken, []string{ProblemCUDAMissing}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := buildCopy(t, filepath.Join(t.TempDir(), "copy"), tt.shape)
			inst, err := probeAdapter(t).Probe(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			if inst.Health != tt.health || !slices.Equal(problemCodes(inst), tt.codes) {
				t.Fatalf("health %q problems %v", inst.Health, inst.Problems)
			}
			for _, p := range inst.Problems {
				if strings.TrimSpace(p.Message) == "" || !strings.HasSuffix(p.Message, ".") {
					t.Errorf("the message of %s is %q", p.Code, p.Message)
				}
				if strings.Contains(p.Message, root) {
					t.Errorf("the message of %s holds a path", p.Code)
				}
			}
		})
	}
}

func TestProbeCUDALibraryNamesMatchByPattern(t *testing.T) {
	root := buildCopy(t, filepath.Join(t.TempDir(), "copy"), copyShape{noCUDA: true, noCuBLAS: true})
	lib := filepath.Join(root, ".venv", "Lib", "site-packages", "torch", "lib")
	// The number in a name changes with the version of CUDA.
	write(t, filepath.Join(lib, "CUDART64_14.dll"), []byte("x"))
	write(t, filepath.Join(lib, "cublas64_14.dll"), []byte("x"))
	inst, err := probeAdapter(t).Probe(t.Context(), root)
	if err != nil || inst.Health != engine.HealthOK {
		t.Fatalf("got %+v %v", inst, err)
	}
}

func TestProbeIsDeterministic(t *testing.T) {
	root := buildCopy(t, filepath.Join(t.TempDir(), "copy"), copyShape{twoRecords: true, noTorch: true})
	a := probeAdapter(t)
	first, _ := a.Probe(t.Context(), root)
	for range 5 {
		again, _ := a.Probe(t.Context(), root)
		if !reflect.DeepEqual(first, again) {
			t.Fatal("two probes differ")
		}
	}
}

func TestMetadataVersion(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Version: 1.2.3\n", "1.2.3"},
		{"Name: x\r\nVersion:   1.2.3+local  \r\n\r\nbody", "1.2.3+local"},
		{"Name: x\n\nVersion: 1\n", ""},
		{"", ""},
		{"Version:\n", ""},
	}
	for _, tt := range tests {
		if got := metadataVersion([]byte(tt.in)); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestPEMachine(t *testing.T) {
	if m, ok := peMachine(peHead(machineARM64)); !ok || m != machineARM64 {
		t.Errorf("got %x %v", m, ok)
	}
	for _, head := range [][]byte{nil, []byte("MZ"), []byte("hello"), make([]byte, 100)} {
		if _, ok := peMachine(head); ok {
			t.Errorf("%q read as a PE file", head)
		}
	}
	bad := peHead(machineARM64)
	bad[60] = 0xff // a header offset beyond the bytes read
	if _, ok := peMachine(bad); ok {
		t.Error("an offset beyond the file")
	}
}

// TestProbeRealCopy is the one test that needs hardware. It looks at the copy
// that SPORK_TEST_VLLM_DIR names, with files only, and logs the version, the
// health and the codes of the problems. It logs no path. CI does not set the
// variable. It does not call Capabilities or SelfCheck.
func TestProbeRealCopy(t *testing.T) {
	dir := os.Getenv("SPORK_TEST_VLLM_DIR")
	if dir == "" {
		t.Skip("SPORK_TEST_VLLM_DIR is not set")
	}
	inst, err := New(Options{Runner: failRunner(t)}).Probe(t.Context(), dir)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	t.Logf("version %s, health %s, problems %v", inst.Version, inst.Health, problemCodes(inst))
	if inst.Version == "" {
		t.Error("no version")
	}
}

package vllm

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// testKey is a key for the tests. It is not a real key.
const testKey = "vllm-adapter-test-not-a-real-key-01"

// fakeRunner answers a run from a function and records the calls.
type fakeRunner struct {
	mu    sync.Mutex
	calls []RunSpec
	fn    func(spec RunSpec) (RunResult, error)
}

func (f *fakeRunner) Run(_ context.Context, spec RunSpec) (RunResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, spec)
	f.mu.Unlock()
	return f.fn(spec)
}

// failRunner fails the test when it is called: Probe must run no program.
func failRunner(t *testing.T) Runner {
	t.Helper()
	return &fakeRunner{fn: func(spec RunSpec) (RunResult, error) {
		t.Errorf("a program was run: %s", spec.Path)
		return RunResult{}, os.ErrInvalid
	}}
}

// recordedRunner answers "serve --help=all" with the recorded text and
// "serve --help" with the recorded plain text.
func recordedRunner(t *testing.T) *fakeRunner {
	t.Helper()
	full, err := os.ReadFile("testdata/serve-help-all.txt")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile("testdata/serve-help.txt")
	if err != nil {
		t.Fatal(err)
	}
	return &fakeRunner{fn: func(spec RunSpec) (RunResult, error) {
		if len(spec.Args) == 2 && spec.Args[1] == "--help=all" {
			return RunResult{Stdout: full}, nil
		}
		return RunResult{Stdout: plain}, nil
	}}
}

// copyShape says what a test copy of the port lacks or has wrong.
type copyShape struct {
	noRecord    bool
	twoRecords  bool
	badMetadata string // text of METADATA when set
	noPackage   bool
	noHome      bool
	noConfig    bool
	pyVersion   string // "3.13.15" when empty
	x64         bool
	notPE       bool
	noPython    bool
	noTorch     bool
	noTorchLib  bool
	noCUDA      bool
	noCuBLAS    bool
}

const testVersion = "9.9.9+test.1"

// peHead returns the first bytes of a PE file with the machine field.
func peHead(machine uint16) []byte {
	head := make([]byte, 512)
	copy(head, "MZ")
	binary.LittleEndian.PutUint32(head[60:], 0x80)
	copy(head[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(head[0x84:], machine)
	return head
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// buildCopy makes a copy of the port with invented content under root and
// returns root.
func buildCopy(t *testing.T, root string, shape copyShape) string {
	t.Helper()
	venv := filepath.Join(root, ".venv")
	write(t, filepath.Join(venv, "Scripts", "vllm.exe"), []byte("not a program"))
	if !shape.noPython {
		head := peHead(machineARM64)
		if shape.x64 {
			head = peHead(0x8664)
		}
		if shape.notPE {
			head = []byte("not a PE file")
		}
		write(t, filepath.Join(venv, "Scripts", "python.exe"), head)
	}
	home := filepath.Join(filepath.Dir(root), "python-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if shape.noHome {
		home = filepath.Join(filepath.Dir(root), "python-home-gone")
	}
	version := shape.pyVersion
	if version == "" {
		version = "3.13.15"
	}
	if !shape.noConfig {
		write(t, filepath.Join(venv, "pyvenv.cfg"), []byte("home = "+home+"\ninclude-system-site-packages = false\nversion = "+version+"\n"))
	}
	site := filepath.Join(venv, "Lib", "site-packages")
	if err := os.MkdirAll(site, 0o755); err != nil {
		t.Fatal(err)
	}
	metadata := "Metadata-Version: 2.1\nName: vllm\nVersion: " + testVersion + "\n\nA description that mentions Version: 0.0.0\n"
	if shape.badMetadata != "" {
		metadata = shape.badMetadata
	}
	if !shape.noRecord {
		write(t, filepath.Join(site, "vllm-"+testVersion+".dist-info", "METADATA"), []byte(metadata))
	}
	if shape.twoRecords {
		write(t, filepath.Join(site, "vllm-9.9.8.dist-info", "METADATA"), []byte("Version: 9.9.8\n"))
	}
	if !shape.noPackage {
		write(t, filepath.Join(site, "vllm", "__init__.py"), []byte(""))
	}
	if !shape.noTorch {
		lib := filepath.Join(site, "torch", "lib")
		if err := os.MkdirAll(lib, 0o755); err != nil {
			t.Fatal(err)
		}
		if shape.noTorchLib {
			if err := os.Remove(lib); err != nil {
				t.Fatal(err)
			}
		}
		if !shape.noTorchLib && !shape.noCUDA {
			write(t, filepath.Join(lib, "cudart64_99.dll"), []byte("x"))
		}
		if !shape.noTorchLib && !shape.noCuBLAS {
			write(t, filepath.Join(lib, "cublas64_99.dll"), []byte("x"))
		}
		write(t, filepath.Join(lib, "torch_cpu.dll"), []byte("x"))
	}
	return root
}

// testInstallation returns a healthy installation for a copy built by
// buildCopy.
func testInstallation(root string) engine.Installation {
	return engine.Installation{
		Engine:     engine.VLLM,
		Version:    testVersion,
		Root:       root,
		Executable: filepath.Join(root, ".venv", "Scripts", "vllm.exe"),
		Health:     engine.HealthOK,
	}
}

func problemCodes(inst engine.Installation) []string {
	var out []string
	for _, p := range inst.Problems {
		out = append(out, p.Code)
	}
	return out
}

// osExecutable returns the path of the test binary.
func osExecutable() (string, error) { return os.Executable() }

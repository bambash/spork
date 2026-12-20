package vllm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// checkAnswer writes an answer of the port's check to a file and returns an
// adapter that runs the test binary to print it.
func checkAnswer(t *testing.T, answer string, timeout time.Duration, role string) (*Adapter, engine.Installation) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "answer.json")
	if err := os.WriteFile(file, []byte(answer), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New(Options{Runner: roleRunner{role: role, file: file}, SelfCheckTimeout: timeout})
	return a, testInstallation(t.TempDir())
}

func TestSelfCheckOK(t *testing.T) {
	a, inst := checkAnswer(t, `{"ok": true, "checks": [{"name": "platform", "ok": true, "detail": "win32/ARM64"}, {"name": "python", "ok": true, "detail": "3.13.15"}]}`, 0, "check")
	problems, err := a.SelfCheck(t.Context(), inst)
	if err != nil || len(problems) != 0 {
		t.Fatalf("got %v %v", problems, err)
	}
}

func TestSelfCheckRunsPythonIsolated(t *testing.T) {
	var seen []RunSpec
	file := filepath.Join(t.TempDir(), "answer.json")
	if err := os.WriteFile(file, []byte(`{"ok": true, "checks": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New(Options{Runner: roleRunner{role: "check", file: file, seen: &seen}, BaseEnv: func() []string { return []string{"PATH=p", "PYTHONPATH=leak", "HF_TOKEN=leak"} }})
	inst := testInstallation(t.TempDir())
	if _, err := a.SelfCheck(t.Context(), inst); err != nil {
		t.Fatal(err)
	}
	spec := seen[0]
	if spec.Path != filepath.Join(inst.Root, ".venv", "Scripts", "python.exe") && !strings.HasSuffix(spec.Path, "python.exe") {
		t.Errorf("program %q", spec.Path)
	}
	if spec.Args[0] != "-I" || spec.Timeout != selfCheckTimeout || spec.Dir != inst.Root {
		t.Errorf("args %v timeout %v", spec.Args, spec.Timeout)
	}
	if env := strings.Join(spec.Env, "\n"); strings.Contains(env, "leak") {
		t.Errorf("the environment holds %q", env)
	}
}

func TestSelfCheckProblems(t *testing.T) {
	answer := `{"ok": false, "checks": [
		{"name": "platform", "ok": true, "detail": "win32/ARM64"},
		{"name": "python", "ok": false, "detail": "3.12.1\u0000"},
		{"name": "torch", "ok": false, "detail": "missing"},
		{"name": "flash-attn", "ok": false, "detail": "missing"},
		{"name": "native libraries", "ok": true, "detail": "3"},
		{"name": "kernels/demo.dll", "ok": false, "detail": "0x8664"},
		{"name": "kernels/other.dll", "ok": false, "detail": "0x0"}]}`
	a, inst := checkAnswer(t, answer, 0, "check")
	problems, err := a.SelfCheck(t.Context(), inst)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, p := range problems {
		codes = append(codes, p.Code)
		if strings.Contains(p.Message, "demo.dll") || strings.Contains(p.Message, "kernels") {
			t.Errorf("the message of %s names a file: %q", p.Code, p.Message)
		}
	}
	want := "self_check_python self_check_torch self_check_flash_attn self_check_native_libraries"
	if got := strings.Join(codes, " "); got != want {
		t.Fatalf("codes %q, want %q", got, want)
	}
}

func TestSelfCheckNonsense(t *testing.T) {
	for _, answer := range []string{"this is not JSON", `{"checks": []}`, `[1]`} {
		a, inst := checkAnswer(t, answer, 0, "check")
		problems, err := a.SelfCheck(t.Context(), inst)
		if err != nil || len(problems) != 1 || problems[0].Code != ProblemSelfCheckUnreadable {
			t.Errorf("%q: got %v %v", answer, problems, err)
		}
	}
	// "ok" is false and no check says why.
	a, inst := checkAnswer(t, `{"ok": false, "checks": []}`, 0, "check")
	problems, err := a.SelfCheck(t.Context(), inst)
	if err != nil || len(problems) != 1 || problems[0].Code != ProblemSelfCheckUnreadable {
		t.Errorf("got %v %v", problems, err)
	}
}

func TestSelfCheckDoesNotRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	a, inst := checkAnswer(t, "", 300*time.Millisecond, "sleep")
	if _, err := a.SelfCheck(ctx, inst); !engine.HasCode(err, CodeSelfCheckFailed) {
		t.Errorf("no answer in time: got %v", err)
	}
	a, inst = checkAnswer(t, "", 0, "fail")
	problems, err := a.SelfCheck(ctx, inst)
	if err != nil || len(problems) != 1 || problems[0].Code != ProblemSelfCheckUnreadable {
		t.Errorf("a program that fails and prints nothing: got %v %v", problems, err)
	}
	inst.Engine = engine.LlamaCpp
	if _, err := a.SelfCheck(ctx, inst); !engine.HasCode(err, engine.CodeRequestInvalid) {
		t.Errorf("another engine: got %v", err)
	}
}

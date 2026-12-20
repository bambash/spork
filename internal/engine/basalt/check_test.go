package basalt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// checkRequest returns a request whose installation runs this test binary,
// which plays "basalt config check" in the mode that the test names.
func checkRequest(t *testing.T, mode string, options engine.Options) (engine.LaunchRequest, engine.Installation, string) {
	t.Helper()
	req := validRequest(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inst := req.Installation
	inst.Executable, inst.Root = exe, filepath.Dir(exe)
	copyTo := filepath.Join(t.TempDir(), "copy.json")
	req.BaseEnv = os.Environ()
	req.Env = map[string]string{roleEnv: "config-check", modeEnv: mode, copyEnv: copyTo, keyEnv: testKey}
	req.Options = options
	return req, inst, copyTo
}

func TestCheckSettingsOK(t *testing.T) {
	req, inst, copyTo := checkRequest(t, "ok", engine.Options{
		"max-context": engine.Int(32768), "kv": engine.String("int8"), "grammar": engine.Bool(false),
		"prefill-cpu-share": engine.Float(0.25), "max-queue": engine.Int(8), "fit-max-tokens": engine.Bool(true),
		"temperature": engine.Float(1),
	})
	problems, err := New(Options{}).CheckSettings(context.Background(), inst, req)
	if err != nil || len(problems) != 0 {
		t.Fatalf("CheckSettings = %v, %v", problems, err)
	}
	// The file is version 2, holds the model and the settings in the right
	// blocks, and never the key or the path of the key file.
	data, err := os.ReadFile(copyTo)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, testKey) || strings.Contains(text, engine.KeyFileName) || strings.Contains(text, "api-key") {
		t.Errorf("the settings file holds the key or its file:\n%s", text)
	}
	var doc struct {
		Version int `json:"version"`
		Server  map[string]any
		Models  []map[string]any
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%v:\n%s", err, text)
	}
	if doc.Version != 2 || len(doc.Models) != 1 {
		t.Fatalf("document = %+v", doc)
	}
	entry := doc.Models[0]
	if entry["model"] != req.Model.Path || entry["alias"] != req.Model.Name || entry["kv"] != "int8" || entry["max-context"] != float64(32768) ||
		entry["grammar"] != false || entry["fit-max-tokens"] != true || entry["prefill-cpu-share"] != 0.25 || entry["temperature"] != float64(1) {
		t.Errorf("model entry = %v", entry)
	}
	if doc.Server["max-queue"] != float64(8) || doc.Server["host"] != "127.0.0.1" || doc.Server["image-remote-only"] != true || doc.Server["health-loading"] != float64(503) {
		t.Errorf("server block = %v", doc.Server)
	}
	if _, ok := entry["max-queue"]; ok {
		t.Error("a server setting is in the model entry")
	}
	// The whole numbers are written as whole numbers.
	if strings.Contains(text, "32768.0") || strings.Contains(text, `"temperature": 1.0`) {
		t.Errorf("a whole number has a fraction:\n%s", text)
	}
	// The file is gone after the check.
	if _, err := os.Stat(filepath.Join(req.InstanceDir, checkFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the settings file stays: %v", err)
	}
}

func TestCheckSettingsProblemsNameTheRecipeKey(t *testing.T) {
	req, inst, _ := checkRequest(t, "two-errors", engine.Options{"kv": engine.String("int8"), "max-queue": engine.Int(2)})
	problems, err := New(Options{}).CheckSettings(context.Background(), inst, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 2 {
		t.Fatalf("%d problems: %v", len(problems), problems)
	}
	for i, want := range []string{"kv", "max-queue"} {
		if problems[i].Key != want || problems[i].Code != CodeSettingRefused {
			t.Errorf("problem %d = %+v, want the key %q", i, problems[i], want)
		}
		if strings.ContainsAny(problems[i].Message, "\n\r") || strings.TrimSpace(problems[i].Message) == "" {
			t.Errorf("message %q", problems[i].Message)
		}
	}
}

func TestCheckSettingsOtherPaths(t *testing.T) {
	req, inst, _ := checkRequest(t, "other-errors", engine.Options{"kv": engine.String("int8")})
	problems, err := New(Options{}).CheckSettings(context.Background(), inst, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 4 {
		t.Fatalf("%d problems: %v", len(problems), problems)
	}
	// A path that names no recipe option gives no key. A path that is a flag
	// of the engine names the flag only when the recipe sets it.
	for i, p := range problems {
		if p.Key != "" {
			t.Errorf("problem %d has the key %q", i, p.Key)
		}
		if strings.Contains(p.Message, req.Model.Path) {
			t.Errorf("problem %d holds the path of the pack: %q", i, p.Message)
		}
	}
	if !strings.Contains(problems[3].Message, "<path>") {
		t.Errorf("the path of the pack is not replaced: %q", problems[3].Message)
	}
	req.Options = engine.Options{"kv": engine.String("int8"), "pilora": engine.String("x")}
	// The option is not in the schema, so the request is refused before the
	// check runs.
	if _, err := New(Options{}).CheckSettings(context.Background(), inst, req); err == nil {
		t.Error("a request with a setting that is not in the schema was checked")
	}
}

func TestCheckSettingsFailedWithoutErrorsStillRefuses(t *testing.T) {
	req, inst, _ := checkRequest(t, "failed-without-errors", engine.Options{"kv": engine.String("int8")})
	problems, err := New(Options{}).CheckSettings(context.Background(), inst, req)
	if err != nil || len(problems) != 1 || problems[0].Code != CodeSettingRefused {
		t.Errorf("CheckSettings = %v, %v", problems, err)
	}
}

func TestCheckSettingsCouldNotCheck(t *testing.T) {
	cases := []struct {
		name    string
		mode    string
		timeout time.Duration
	}{
		{"exit code 2 means that it could not check", "exit2", 0},
		{"an answer that is not JSON", "not-json", 0},
		{"an answer with no ok field", "no-ok-field", 0},
		{"no answer in time", "hang", 300 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, inst, _ := checkRequest(t, tc.mode, engine.Options{"kv": engine.String("int8")})
			problems, err := New(Options{CheckTimeout: tc.timeout}).CheckSettings(context.Background(), inst, req)
			if !errors.Is(err, ErrCheckFailed) {
				t.Errorf("error = %v, want ErrCheckFailed", err)
			}
			if len(problems) != 0 {
				t.Errorf("a refusal with a check that did not run: %v", problems)
			}
		})
	}
}

func TestCheckSettingsGuards(t *testing.T) {
	req, inst, _ := checkRequest(t, "ok", engine.Options{"kv": engine.String("int8")})
	a := New(Options{})

	noCheck := req
	noCheck.Capabilities = engine.NewCapabilities(req.Capabilities.Options, nil, req.Capabilities.APIs)
	if _, err := a.CheckSettings(context.Background(), inst, noCheck); !errors.Is(err, ErrCheckUnavailable) {
		t.Errorf("a build without the command: %v", err)
	}
	managed := req
	managed.Options = engine.Options{"port": engine.Int(1)}
	// A managed key never reaches the file: the request is refused first.
	if problems, err := a.CheckSettings(context.Background(), inst, managed); err == nil && len(problems) == 0 {
		t.Error("a request with a managed option was written to a file")
	}
	other := inst
	other.Engine = engine.LlamaCpp
	if _, err := a.CheckSettings(context.Background(), other, req); err == nil {
		t.Error("another engine was accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.CheckSettings(ctx, inst, req); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled context: %v", err)
	}
}

func TestRenderConfigOnlyHoldsPlainValues(t *testing.T) {
	req := validRequest(t)
	req.Options = engine.Options{"kv-pool": engine.String("300k"), "max-running": engine.Int(2)}
	text, err := renderConfig(req)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(text)) || strings.Contains(text, testKey) {
		t.Errorf("config = %s", text)
	}
	if _, err := renderConfig(func() engine.LaunchRequest { r := req; r.Options = engine.Options{"x": {}}; return r }()); err == nil {
		t.Error("a value that was never set was written")
	}
	if got := recipeKey("models[0].kv", engine.Options{"kv": engine.String("x")}); got != "kv" {
		t.Errorf("recipeKey = %q", got)
	}
	for _, path := range []string{"", "models[0]", "engine", "server.port", "models[0].Kv", "x y"} {
		if got := recipeKey(path, engine.Options{"kv": engine.String("x")}); got != "" {
			t.Errorf("recipeKey(%q) = %q", path, got)
		}
	}
	if !slices.Contains(New(Options{}).ManagedKeys(), "port") {
		t.Error("port is not managed")
	}
}

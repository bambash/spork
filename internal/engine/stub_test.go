package engine

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// testKey is the engine key of the tests. It is not a real key.
const testKey = "test-key-not-a-real-one-0123456789"

// stubEngine is the smallest adapter that the checks of this package need.
type stubEngine struct {
	id      ID
	name    string
	formats []Format
	managed []string
	refused []string
	schema  Schema
}

func (s stubEngine) ID() ID            { return s.id }
func (s stubEngine) Name() string      { return s.name }
func (s stubEngine) Formats() []Format { return s.formats }

func (s stubEngine) Probe(context.Context, string) (Installation, error) {
	return Installation{}, nil
}

func (s stubEngine) Capabilities(context.Context, Installation) (Capabilities, error) {
	return Capabilities{}, nil
}

func (s stubEngine) Schema(Capabilities) Schema { return s.schema }
func (s stubEngine) ManagedKeys() []string      { return s.managed }
func (s stubEngine) RefusedKeys() []string      { return s.refused }

func (s stubEngine) Plan(context.Context, LaunchRequest) (LaunchPlan, error) {
	return LaunchPlan{}, nil
}

func (s stubEngine) Ready(context.Context, Endpoint) (Readiness, error) {
	return Readiness{}, nil
}

func (s stubEngine) Metrics(context.Context, Endpoint) (Metrics, error) {
	return Metrics{}, nil
}

func (s stubEngine) ClassifyExit(code int, logTail string) ExitClass {
	return ClassifyExit(code, logTail)
}

// newStub returns an adapter with the keys of a typical engine.
func newStub() stubEngine {
	return stubEngine{
		id:      "stub",
		name:    "Stub engine",
		formats: []Format{FormatGGUF},
		managed: []string{"host", "port", "model", "api-key-file"},
		refused: []string{"api-key", "config"},
		schema: Schema{Settings: []Setting{
			{Key: "ctx-size", Type: TypeInt, Group: GroupSimple, Min: Known(256.0), Unit: "tokens"},
			// Off by default.
			{Key: "flash-attn", Type: TypeBool, Group: GroupAdvanced},
			// On by default, with an option that turns it off.
			{Key: "mmap", Type: TypeBool, Group: GroupAdvanced, Default: Bool(true), Off: "no-mmap"},
			// On by default, and the engine has no option that turns it off.
			{Key: "warmup", Type: TypeBool, Group: GroupAdvanced, Default: Bool(true)},
		}},
	}
}

// validRequest returns a request that passes CheckRequest for newStub. Every
// path is below a temporary folder, so the test holds no path of a machine.
func validRequest(t *testing.T) LaunchRequest {
	t.Helper()
	dir := t.TempDir()
	return LaunchRequest{
		Installation: Installation{
			Engine:     "stub",
			Version:    "1.2.3",
			Root:       filepath.Join(dir, "engine"),
			Executable: filepath.Join(dir, "engine", "stub-server"),
			Health:     HealthOK,
		},
		Capabilities: NewCapabilities([]string{"ctx-size", "flash-attn", "mmap", "no-mmap", "warmup", "jinja", "threads", "alias"}, nil, []API{APIOpenAIChat}),
		Model: ModelRef{
			ID:     "demo-mirepoix-9b",
			Name:   "mirepoix-9b",
			Format: FormatGGUF,
			Path:   filepath.Join(dir, "models", "mirepoix-9b.gguf"),
		},
		Options:     Options{"ctx-size": Int(4096), "flash-attn": Bool(true), "threads": Int(8)},
		Env:         map[string]string{"STUB_LOG": "quiet"},
		BaseEnv:     []string{"PATH=" + filepath.Join(dir, "bin"), "STUB_TOKEN=base-env-value-that-must-not-leak"},
		Host:        "127.0.0.1",
		Port:        49152,
		Key:         NewSecret(testKey),
		InstanceDir: filepath.Join(dir, "instance"),
	}
}

// validPlan returns a plan for the request that passes CheckPlan. The key
// travels in a file.
func validPlan(t *testing.T, req LaunchRequest) LaunchPlan {
	t.Helper()
	keyFile, err := KeyFile(req.InstanceDir, req.Key)
	if err != nil {
		t.Fatalf("KeyFile: %v", err)
	}
	managed := []string{"--api-key-file", keyFile.Path, "--host", req.Host, "--port", strconv.Itoa(req.Port)}
	return LaunchPlan{
		Executable:   req.Installation.Executable,
		Args:         Args([]string{"serve", "--model", req.Model.Path}, req.Options, newStub().schema, managed),
		ManagedArgs:  len(managed),
		Env:          []string{"PATH=" + filepath.Dir(req.Installation.Executable), "STUB_LOG=quiet"},
		Dir:          req.Installation.Root,
		Files:        []PlanFile{keyFile},
		KeyDelivery:  KeyByFile,
		Secrets:      []Secret{req.Key},
		ReadyTimeout: time.Minute,
		Stop:         StopRule{Grace: 5 * time.Second},
	}
}

// validPlanByEnv returns a plan for the request that passes CheckPlan. The
// key travels in the environment.
func validPlanByEnv(t *testing.T, req LaunchRequest) LaunchPlan {
	t.Helper()
	plan := validPlan(t, req)
	managed := []string{"--host", req.Host, "--port", strconv.Itoa(req.Port)}
	plan.Args = Args([]string{"serve", "--model", req.Model.Path}, req.Options, newStub().schema, managed)
	plan.ManagedArgs = len(managed)
	plan.Files = nil
	plan.KeyDelivery = KeyByEnv
	plan.Env = append(plan.Env, "STUB_API_KEY="+req.Key.Reveal())
	return plan
}

package vllm

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// planRequest returns a valid launch request for the recorded build.
func planRequest(t *testing.T) (*Adapter, engine.LaunchRequest) {
	t.Helper()
	a := New(Options{})
	tmp := t.TempDir()
	root := filepath.Join(tmp, "copy")
	return a, engine.LaunchRequest{
		Installation: testInstallation(root),
		Capabilities: a.survey(recordedTable(t), false).Capabilities,
		Model: engine.ModelRef{
			ID: "demo", Name: "demo-model", Format: engine.FormatSafetensors,
			Path: filepath.Join(tmp, "checkpoints", "demo model"),
		},
		Options: engine.Options{
			"max-model-len":         engine.Int(4096),
			"enable-prefix-caching": engine.Bool(true),
			"kv-cache-dtype":        engine.String("fp8"),
		},
		BaseEnv:     []string{"PATH=p", "SystemRoot=r", "TEMP=t", "USERPROFILE=u"},
		Host:        "127.0.0.1",
		Port:        49200,
		Key:         engine.NewSecret(testKey),
		InstanceDir: filepath.Join(tmp, "instance"),
	}
}

func TestPlanShape(t *testing.T) {
	a, req := planRequest(t)
	req.Options["enable-chunked-prefill"] = engine.Bool(true)
	req.Options["engram-config"] = engine.String(`{"cpu_offload": false}`)
	req.Options["enable-auto-tool-choice"] = engine.Bool(false)
	plan, err := a.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(req.InstanceDir, "config.yaml")
	want := []string{
		"serve", req.Model.Path, "--config", cfg,
		"--no-enable-auto-tool-choice", "--enable-chunked-prefill", "--enable-prefix-caching",
		"--api-server-count", "1", "--shutdown-timeout", "0", "--served-model-name", "demo-model",
		"--host", "127.0.0.1", "--port", "49200",
	}
	if !slices.Equal(plan.Args, want) {
		t.Fatalf("args\n got %q\nwant %q", plan.Args, want)
	}
	if plan.ManagedArgs != 10 {
		t.Errorf("managed args %d", plan.ManagedArgs)
	}
	if plan.Executable != req.Installation.Executable || plan.Dir != req.Installation.Root {
		t.Errorf("executable %q dir %q", plan.Executable, plan.Dir)
	}
	if plan.KeyDelivery != engine.KeyByEnv || len(plan.Files) != 1 || plan.Files[0].Path != cfg {
		t.Errorf("delivery %q files %v", plan.KeyDelivery, plan.Files)
	}
	file := plan.Files[0]
	if !file.Secret.IsZero() || file.Mode != 0o600 {
		t.Errorf("config file: secret %v mode %o", !file.Secret.IsZero(), file.Mode)
	}
	wantFile := configHeader + "\"attention-backend\": \"TRITON_ATTN\"\n\"engram-config\": \"{\\\"cpu_offload\\\": false}\"\n\"kv-cache-dtype\": \"fp8\"\n\"max-model-len\": 4096\n"
	if file.Content != wantFile {
		t.Errorf("config file %q, want %q", file.Content, wantFile)
	}
	if strings.Contains(file.Content, testKey) || strings.Contains(strings.Join(plan.Args, " "), testKey) {
		t.Error("the key is in an argument or in the file")
	}
	env := strings.Join(plan.Env, "\n")
	if !strings.Contains(env, "VLLM_API_KEY="+testKey) || strings.Count(env, testKey) != 1 {
		t.Error("the key is not in the environment exactly once")
	}
	if plan.Env[len(plan.Env)-1] != "VLLM_NO_USAGE_STATS=1" && !strings.Contains(env, "VLLM_API_KEY") {
		t.Error("unexpected environment")
	}
	if strings.Contains(plan.String(), testKey) {
		t.Error("the printed plan shows the key")
	}
}

func TestPlanTimes(t *testing.T) {
	a, req := planRequest(t)
	plan, err := a.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	// The plan waits longer than the engine does, and both numbers come from
	// one value.
	if plan.ReadyTimeout != EngineReadyTimeout+ReadyMargin || plan.ReadyTimeout <= EngineReadyTimeout {
		t.Errorf("ready timeout %v", plan.ReadyTimeout)
	}
	want := "VLLM_ENGINE_READY_TIMEOUT_S=" + strconv.Itoa(int(EngineReadyTimeout.Seconds()))
	if !slices.Contains(plan.Env, want) {
		t.Errorf("the environment lacks %s", want)
	}
	if plan.Stop.Grace != StopGrace || StopGrace < 30*1e9 {
		t.Errorf("stop grace %v", plan.Stop.Grace)
	}
}

func TestPlanNoOptions(t *testing.T) {
	a, req := planRequest(t)
	req.Options = engine.Options{}
	plan, err := a.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Files[0].Content != configHeader+"\"attention-backend\": \"TRITON_ATTN\"\n" {
		t.Errorf("config %q", plan.Files[0].Content)
	}
	if len(plan.Args) != 4+plan.ManagedArgs {
		t.Errorf("args %q", plan.Args)
	}
}

// TestPlanSetsTheAttentionBackend: a recipe with no attention backend gets
// the default of the schema, which works for most models on this port
// (field note FN-61). A recipe that names one keeps it. A build without the
// option gets nothing. The options of the request stay as they were, so the
// instance shows no changed setting for the default.
func TestPlanSetsTheAttentionBackend(t *testing.T) {
	a, req := planRequest(t)
	st, ok := a.Schema(req.Capabilities).Lookup("attention-backend")
	if !ok || st.Default != engine.String("TRITON_ATTN") {
		t.Fatalf("the setting = %+v, %v, want the default TRITON_ATTN", st, ok)
	}
	tests := []struct {
		name    string
		options engine.Options
		drop    bool
		want    string
	}{
		{"no backend", engine.Options{}, false, "\"attention-backend\": \"TRITON_ATTN\"\n"},
		{"a named backend", engine.Options{"attention-backend": engine.String("FLASHINFER")}, false, "\"attention-backend\": \"FLASHINFER\"\n"},
		{"a build without the option", engine.Options{}, true, "{}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, req := planRequest(t)
			req.Options = tt.options
			if tt.drop {
				req.Capabilities.Options = slices.DeleteFunc(slices.Clone(req.Capabilities.Options), func(o string) bool { return o == "attention-backend" })
			}
			plan, err := a.Plan(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if got := plan.Files[0].Content; got != configHeader+tt.want {
				t.Errorf("config %q, want %q", got, configHeader+tt.want)
			}
			if len(tt.options) == 0 && len(req.Options) != 0 {
				t.Errorf("the plan changed the options of the request: %v", req.Options)
			}
		})
	}
}

func TestPlanIPv6(t *testing.T) {
	a, req := planRequest(t)
	req.Host = "::1"
	plan, err := a.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(plan.Args, "::1") {
		t.Errorf("args %q", plan.Args)
	}
}

func TestPlanSwitchesOff(t *testing.T) {
	a, req := planRequest(t)
	req.Options = engine.Options{"enable-prefix-caching": engine.Bool(false), "language-model-only": engine.Bool(false)}
	plan, err := a.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	head := plan.Args[4 : len(plan.Args)-plan.ManagedArgs]
	if !slices.Equal(head, []string{"--no-language-model-only", "--no-enable-prefix-caching"}) &&
		!slices.Equal(head, []string{"--no-enable-prefix-caching", "--no-language-model-only"}) {
		t.Errorf("switches %q", head)
	}
	// A free switch cannot be false.
	req.Options = engine.Options{"enable-chunked-prefill": engine.Bool(false)}
	if _, err := a.Plan(t.Context(), req); !engine.HasCode(err, engine.CodeOptionValueInvalid) {
		t.Errorf("got %v", err)
	}
	// A switch and the option that turns it off.
	req.Options = engine.Options{"enable-prefix-caching": engine.Bool(true), "no-enable-prefix-caching": engine.Bool(true)}
	if _, err := a.Plan(t.Context(), req); !engine.HasCode(err, engine.CodeOptionValueInvalid) {
		t.Errorf("got %v", err)
	}
}

// TestManagedKeysInEverySpelling: every spelling of a managed option, as the
// recorded text prints it and as the list holds it, is refused as managed.
func TestManagedKeysInEverySpelling(t *testing.T) {
	a, req := planRequest(t)
	for _, key := range a.ManagedKeys() {
		req.Options = engine.Options{key: engine.String("demo")}
		if _, err := a.Plan(t.Context(), req); !engine.HasCode(err, engine.CodeOptionManaged) {
			t.Errorf("managed key %q: got %v", key, err)
		}
	}
	for _, key := range []string{"model", "served-model-name", "host", "port", "api-key", "api-server-count", "asc", "shutdown-timeout"} {
		if !slices.Contains(a.ManagedKeys(), key) {
			t.Errorf("the managed keys lack %q", key)
		}
	}
}

func TestRefusedKeysInEverySpelling(t *testing.T) {
	a, req := planRequest(t)
	for _, key := range a.RefusedKeys() {
		req.Options = engine.Options{key: engine.String("demo")}
		if _, err := a.Plan(t.Context(), req); !engine.HasCode(err, engine.CodeOptionRefused) {
			t.Errorf("refused key %q: got %v", key, err)
		}
	}
	must := []string{
		"uds", "grpc", "grpc-port", "headless", "root-path", "ssl-keyfile", "ssl-certfile", "enable-ssl-refresh", "no-enable-ssl-refresh",
		"allowed-origins", "allow-credentials", "no-allow-credentials", "h11-max-header-count", "middleware",
		"tool-parser-plugin", "reasoning-parser-plugin", "logits-processors", "worker-cls", "worker-extension-cls",
		"scheduler-cls", "trust-remote-code", "no-trust-remote-code", "config", "monitor", "hf-token",
		"allowed-local-media-path", "allowed-media-domains", "download-dir", "revision", "lora-modules",
		"log-config-file", "otlp-traces-endpoint", "kv-transfer-config", "kv-events-config", "chat-template",
		"enable-log-requests", "no-enable-log-requests", "enable-log-outputs", "data-parallel-size", "dp",
		"compilation-config", "cc", "speculative-config", "sc", "tokenizer", "hf-config-path",
	}
	for _, key := range must {
		if !slices.Contains(a.RefusedKeys(), key) {
			t.Errorf("the refused keys lack %q", key)
		}
	}
}

// TestRecipeCannotReachClosedOptions: with the capabilities of the recorded
// build, an option that is closed is unknown to a recipe.
func TestRecipeCannotReachClosedOptions(t *testing.T) {
	a, req := planRequest(t)
	for _, key := range []string{"tensor-parallel-size", "warm-start-plugin", "enable-lora", "device-memory-utilization", "cudagraph-capture-sizes", "hf-overrides"} {
		req.Options = engine.Options{key: engine.String("demo")}
		if _, err := a.Plan(t.Context(), req); !engine.HasCode(err, engine.CodeOptionUnknown) {
			t.Errorf("closed key %q: got %v", key, err)
		}
	}
	// Python's dotted spelling of a JSON option is no plain name.
	for _, key := range []string{"max-model-len.x", "engram-config.cpu_offload", "max_model_len"} {
		req.Options = engine.Options{key: engine.String("1")}
		if _, err := a.Plan(t.Context(), req); !engine.HasCode(err, engine.CodeOptionKeyInvalid) {
			t.Errorf("key %q: got %v", key, err)
		}
	}
}

func TestPlanRefusesNegativeFractions(t *testing.T) {
	a, req := planRequest(t)
	req.Options = engine.Options{"watermark": engine.Float(-0.5)}
	if _, err := a.Plan(t.Context(), req); !engine.HasCode(err, engine.CodeOptionValueInvalid) {
		t.Errorf("got %v", err)
	}
	req.Options = engine.Options{"seed": engine.Int(-1), "watermark": engine.Float(0.5)}
	if _, err := a.Plan(t.Context(), req); err != nil {
		t.Errorf("a negative whole number is fine: %v", err)
	}
}

func TestPlanJSONOptions(t *testing.T) {
	a, req := planRequest(t)
	good := []string{`{"cpu_offload": false}`, `{"cpu_offload":true,"use_thp":false}`, `{}`}
	for _, v := range good {
		req.Options = engine.Options{"engram-config": engine.String(v)}
		if _, err := a.Plan(t.Context(), req); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
	bad := []string{``, `cpu_offload`, `[1]`, `null`, `{"cpu_offload": "no"}`, `{"cpu_offload": false, "path": true}`, `{"cpu_offload": {"a": 1}}`, `{"cpu_offload": false`, `{"storage_path": "x"}`}
	for _, v := range bad {
		req.Options = engine.Options{"engram-config": engine.String(v)}
		if _, err := a.Plan(t.Context(), req); !engine.HasCode(err, CodeJSONOption) {
			t.Errorf("%q: got %v", v, err)
		}
	}
}

func TestPlanEnvironmentOfTheRecipe(t *testing.T) {
	a, req := planRequest(t)
	req.Env = map[string]string{"VLLM_DISABLED_KERNELS": "K1,K2", "vllm_allow_long_max_model_len": "1"}
	plan, err := a.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"VLLM_DISABLED_KERNELS=K1,K2", "VLLM_ALLOW_LONG_MAX_MODEL_LEN=1"} {
		if !slices.Contains(plan.Env, want) {
			t.Errorf("the environment lacks %q", want)
		}
	}
	for _, name := range []string{"VLLM_API_KEY", "vllm_api_key", "VLLM_PLUGINS", "VLLM_ENGINE_READY_TIMEOUT_S", "VLLM_NO_USAGE_STATS", "HF_HUB_OFFLINE", "PYTHONPATH", "PYTHONSTARTUP", "PYTHONIOENCODING", "PATH", "HF_ENDPOINT", "VLLM_CACHE_ROOT", "VLLM_SERVER_DEV_MODE", "VLLM_ALLOW_INSECURE_SERIALIZATION", "LD_PRELOAD", "CUDA_INJECTION64_PATH"} {
		req.Env = map[string]string{name: "x"}
		_, err := a.Plan(t.Context(), req)
		if !engine.HasCode(err, engine.CodeEnvRefused) {
			t.Errorf("%s: got %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), testKey) {
			t.Errorf("%s: the error shows the key", name)
		}
	}
	req.Env = map[string]string{"SOMETHING_ELSE": "x"}
	if _, err := a.Plan(t.Context(), req); !engine.HasCode(err, CodeEnvUnlisted) {
		t.Errorf("got %v", err)
	}
}

func TestKeyIsLastInTheEnvironmentAndNowhereElse(t *testing.T) {
	a, req := planRequest(t)
	req.BaseEnv = append(req.BaseEnv, "VLLM_API_KEY=a-different-key-from-the-shell-0000")
	plan, err := a.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, e := range plan.Env {
		if strings.HasPrefix(strings.ToUpper(e), "VLLM_API_KEY=") {
			keys = append(keys, e)
		}
	}
	if len(keys) != 1 || keys[0] != "VLLM_API_KEY="+testKey {
		t.Fatalf("key entries %d", len(keys))
	}
	for _, f := range plan.Files {
		if strings.Contains(f.Content, testKey) || !f.Secret.IsZero() {
			t.Error("a file holds the key")
		}
	}
	if len(plan.Secrets) != 1 || plan.Secrets[0].Reveal() != testKey {
		t.Error("the key is not the one secret of the plan")
	}
}

func TestPlanRefusals(t *testing.T) {
	a, req := planRequest(t)
	noPath := req
	noPath.Model.Path = ""
	if _, err := a.Plan(t.Context(), noPath); !engine.HasCode(err, engine.CodeRequestInvalid) {
		t.Errorf("no path: %v", err)
	}
	noRoot := req
	noRoot.Installation.Root = ""
	if _, err := a.Plan(t.Context(), noRoot); !engine.HasCode(err, engine.CodeRequestInvalid) {
		t.Errorf("no root: %v", err)
	}
	gguf := req
	gguf.Model.Format = engine.FormatGGUF
	if _, err := a.Plan(t.Context(), gguf); !engine.HasCode(err, engine.CodeFormatUnsupported) {
		t.Errorf("gguf: %v", err)
	}
}

// serverArgs models how the server places the arguments of the config file
// (FlexibleArgumentParser._pull_args_from_config): after the model, ahead of
// the rest of the command line.
func serverArgs(t *testing.T, args []string, file string) []string {
	t.Helper()
	i := slices.Index(args, "--config")
	if i < 0 || args[0] != "serve" {
		t.Fatalf("args %q", args)
	}
	out := slices.Clone(args[:2])
	out = append(out, readConfig(t, file)...)
	out = append(out, args[2:i]...)
	return append(out, args[i+2:]...)
}

// lastValue returns the value of the last occurrence of a flag, which is the
// one that argparse keeps for an option that takes one value.
func lastValue(args []string, flag string) (string, bool) {
	for i := len(args) - 2; i >= 2; i-- {
		if args[i] == flag {
			return args[i+1], true
		}
	}
	return "", false
}

// TestCommandLineWinsOverTheFile: whatever a file holds, the managed
// arguments are the last occurrence of their flags once the server has put
// the arguments of the file in place.
func TestCommandLineWinsOverTheFile(t *testing.T) {
	a, req := planRequest(t)
	plan, err := a.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	hostile := configHeader +
		"\"host\": \"0.0.0.0\"\n\"port\": 1\n\"served-model-name\": \"other\"\n\"api-server-count\": 4\n\"shutdown-timeout\": 600\n\"api-key\": \"x\"\n"
	got := serverArgs(t, plan.Args, hostile)
	want := map[string]string{
		"--host": req.Host, "--port": strconv.Itoa(req.Port), "--served-model-name": "demo-model",
		"--api-server-count": "1", "--shutdown-timeout": "0",
	}
	for flag, value := range want {
		if v, ok := lastValue(got, flag); !ok || v != value {
			t.Errorf("%s = %q, want %q", flag, v, value)
		}
	}
	// The model stays first, and a line of the file cannot move it.
	if got[1] != req.Model.Path {
		t.Errorf("model argument %q", got[1])
	}
}

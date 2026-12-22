package vllm

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/enginetest"
)

func TestImplementsEngine(t *testing.T) {
	var _ engine.Engine = New(Options{})
}

func TestIdentity(t *testing.T) {
	a := New(Options{})
	if a.ID() != engine.VLLM || a.Name() != "vLLM" {
		t.Fatalf("got %q %q", a.ID(), a.Name())
	}
	if f := a.Formats(); len(f) != 1 || f[0] != engine.FormatSafetensors {
		t.Fatalf("formats %v", f)
	}
}

// metricsText is a metrics page with invented numbers.
const metricsText = `# HELP vllm:num_requests_running Number of requests in model execution batches.
# TYPE vllm:num_requests_running gauge
vllm:num_requests_running{engine="0",model_name="demo-model"} 2.0
vllm:num_requests_waiting{engine="0",model_name="demo-model"} 1.0
vllm:kv_cache_usage_perc{engine="0",model_name="demo-model"} 0.25
vllm:prompt_tokens_total{engine="0",model_name="demo-model"} 1000.0
vllm:prompt_tokens_cached_total{engine="0",model_name="demo-model"} 200.0
vllm:generation_tokens_total{engine="0",model_name="demo-model"} 500.0
vllm:e2e_request_latency_seconds_count{engine="0",model_name="demo-model"} 10.0
vllm:request_prefill_time_seconds_sum{engine="0",model_name="demo-model"} 4.0
vllm:request_decode_time_seconds_sum{engine="0",model_name="demo-model"} 8.0
vllm:request_prefill_time_seconds_bucket{engine="0",le="+Inf",model_name="demo-model"} 10.0
`

func text(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) })
}

// engineHandler answers as the server does: /health with no key, the rest
// with the key.
func engineHandler(health int, models http.Handler, metrics string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(health) })
	mux.Handle("/v1/models", enginetest.RequireKey(models))
	mux.Handle("/metrics", text(metrics))
	return mux
}

func modelsReplyHandler(body string) http.Handler { return text(body) }

func TestEnginetest(t *testing.T) {
	tmp := t.TempDir()
	root := buildCopy(t, filepath.Join(tmp, "copy"), copyShape{})
	runner := recordedRunner(t)
	a := New(Options{Runner: runner, HTTP: nil})

	inst := testInstallation(root)
	caps, err := a.Capabilities(t.Context(), inst)
	if err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(tmp, "checkpoints", "demo-model")
	const full = `{"object":"list","data":[{"id":"demo-model","object":"model","max_model_len":4096}]}`
	enginetest.Run(t, a, enginetest.Fixtures{
		Installation: inst,
		Capabilities: caps,
		Model: engine.ModelRef{
			ID: "demo", Name: "demo-model", Format: engine.FormatSafetensors, Path: model, ContextLength: 8192,
		},
		Options: engine.Options{
			"max-model-len":          engine.Int(4096),
			"gpu-memory-utilization": engine.Float(0.9),
			"enable-prefix-caching":  engine.Bool(true),
			"attention-backend":      engine.String("TRITON_ATTN"),
			"seed":                   engine.Int(7),
		},
		Env:        map[string]string{"VLLM_DISABLED_KERNELS": "DemoKernel"},
		RefusedEnv: refusedEnv(),
		ProbeDir:   root,
		Ready: []enginetest.ReadyCase{
			{
				Name:    "ready with the context length",
				Handler: engineHandler(200, modelsReplyHandler(full), ""),
				Want:    engine.Readiness{State: engine.StateReady, ContextLength: 4096},
			},
			{
				Name:    "ready without the field",
				Handler: engineHandler(200, modelsReplyHandler(`{"object":"list","data":[{"id":"demo-model"}]}`), ""),
				Want:    engine.Readiness{State: engine.StateReady},
			},
			{
				Name:    "engine core stopped",
				Handler: engineHandler(503, modelsReplyHandler(full), ""),
				Want:    engine.Readiness{State: engine.StateFailed},
			},
			{
				Name:    "another program answers /health",
				Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) }),
				WantErr: true,
			},
			{
				Name:    "a body that is not JSON",
				Handler: engineHandler(200, modelsReplyHandler("<html>hello</html>"), ""),
				WantErr: true,
			},
		},
		Metrics: []enginetest.MetricsCase{
			{
				Name:    "every number",
				Handler: engineHandler(200, nil, metricsText),
				Want: engine.Metrics{
					RequestsRunning:    engine.Known[int64](2),
					RequestsWaiting:    engine.Known[int64](1),
					RequestsTotal:      engine.Known[int64](10),
					PromptTokens:       engine.Known[int64](1000),
					CachedPromptTokens: engine.Known[int64](200),
					GeneratedTokens:    engine.Known[int64](500),
					PromptSeconds:      engine.Known(4.0),
					DecodeSeconds:      engine.Known(8.0),
					PromptSpeed:        engine.Known(200.0),
					DecodeSpeed:        engine.Known(61.25),
					KVCacheUse:         engine.Known(0.25),
				},
			},
			{
				Name:    "a page that is not a metrics page",
				Handler: engineHandler(200, nil, "<html>nope</html>\n<body>no</body>\n"),
				WantErr: true,
			},
		},
		Exits: []enginetest.ExitCase{
			{Name: "argparse refuses an option", Code: 2, LogTail: "usage: vllm serve [model_tag] [options]\nvllm serve: error: unrecognized arguments: --nope", Want: engine.ExitRefusedSetting},
			{Name: "out of GPU memory", Code: 1, LogTail: "torch.OutOfMemoryError: CUDA out of memory. Tried to allocate 2.00 GiB", Want: engine.ExitOutOfMemory},
			{Name: "missing module", Code: 1, LogTail: "ModuleNotFoundError: No module named 'demo_kernel'", Want: engine.ExitMissingLibrary},
			{Name: "port taken", Code: 1, LogTail: "[Errno 10048] error while attempting to bind on address", Want: engine.ExitPortInUse},
		},
	})
}

func TestRecordedSurvey(t *testing.T) {
	a := New(Options{Runner: recordedRunner(t)})
	s, err := a.Survey(t.Context(), testInstallation(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if s.Printed != 318 || s.Skipped != 0 || s.Plain || len(s.Unsorted) != 0 {
		t.Fatalf("got printed %d skipped %d plain %v unsorted %v", s.Printed, s.Skipped, s.Plain, s.Unsorted)
	}
	if s.Offered+s.Closed != s.Printed {
		t.Fatalf("offered %d and closed %d do not add up to %d", s.Offered, s.Closed, s.Printed)
	}
	for _, name := range []string{"max-model-len", "enable-prefix-caching", "no-enable-prefix-caching", "seed"} {
		if !s.Capabilities.HasOption(name) {
			t.Errorf("the capabilities lack %q", name)
		}
	}
	for _, name := range []string{
		"host", "port", "api-key", "config", "monitor", "middleware", "tool-parser-plugin", "trust-remote-code",
		"worker-cls", "uds", "ssl-keyfile", "allowed-local-media-path", "hf-token", "enable-log-requests",
		"lora-modules", "chat-template", "pipeline-parallel-size", "additional-config", "no-trust-remote-code",
	} {
		if s.Capabilities.HasOption(name) {
			t.Errorf("the capabilities offer %q", name)
		}
	}
	if !s.Capabilities.HasFeature(FeatureToolCalls) || !s.Capabilities.HasFeature(FeatureFixedKVCache) {
		t.Errorf("features %v", s.Capabilities.Features)
	}
	// No report of the prompt was found in the port, so the build does not
	// claim it.
	if s.Capabilities.HasFeature(engine.FeaturePromptProgress) {
		t.Errorf("features %v hold %q, want none", s.Capabilities.Features, engine.FeaturePromptProgress)
	}
	for _, api := range apis() {
		if !s.Capabilities.Speaks(api) {
			t.Errorf("the capabilities lack the API %q", api)
		}
	}
	if s.Capabilities.Speaks(engine.APIOpenAIEmbeddings) {
		t.Error("the capabilities name the embeddings API, which the server registers for pooling models only")
	}
}

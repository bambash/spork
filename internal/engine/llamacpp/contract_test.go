package llamacpp

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/enginetest"
)

// staticCopy writes the files of a copy that Probe reads, with no program that
// runs: the contract test gives the adapter a runner that answers.
func staticCopy(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{ExecutableName, "llama-server-impl.dll", "ggml-cuda.dll", "cudart64_13.dll", "cublas64_13.dll", "cublasLt64_13.dll"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestContract(t *testing.T) {
	copyDir := staticCopy(t)
	a := New(Deps{Runner: serving(t, upstreamDir)})
	inst := testInstallation(filepath.Join(copyDir, ExecutableName))
	caps, err := a.Capabilities(t.Context(), inst)
	if err != nil {
		t.Fatal(err)
	}
	models := t.TempDir()
	gguf := func(name string) string { return filepath.Join(models, name) }

	status := func(code int, body string) http.Handler { return route(map[string]reply{"/health": {code, body}}) }
	readyHandler := func(models string) http.Handler {
		return route(map[string]reply{"/health": ok(`{"status":"ok"}`), "/v1/models": ok(models)})
	}

	enginetest.Run(t, a, enginetest.Fixtures{
		Installation: inst,
		Capabilities: caps,
		Model: engine.ModelRef{
			ID: "fixture-model", Name: "Fixture-Model", Format: engine.FormatGGUF,
			Path:  gguf("Fixture-Model-Q4-00001-of-00002.gguf"),
			Extra: []engine.ModelFile{{Role: engine.RoleSplit, Path: gguf("Fixture-Model-Q4-00002-of-00002.gguf")}},
		},
		Options: engine.Options{
			"ctx-size":                engine.Int(8192),
			"flash-attn":              engine.String("on"),
			"cpu-moe":                 engine.Bool(true),
			SettingExpertCacheReserve: engine.Int(15000),
		},
		Env:        map[string]string{"CUDA_VISIBLE_DEVICES": "0"},
		RefusedEnv: refusedEnv(),
		Machine:    engine.Machine{GPUShareMiB: 90000},
		ProbeDir:   copyDir,
		Ready: []enginetest.ReadyCase{
			{Name: "loading", Handler: status(http.StatusServiceUnavailable, loadingBody),
				Want: engine.Readiness{State: engine.StateLoading}},
			{Name: "ready", Handler: readyHandler(modelsWithContext),
				Want: engine.Readiness{State: engine.StateReady, ContextLength: 8192}},
			{Name: "ready, no meta", Handler: readyHandler(modelsWithoutMeta),
				Want: engine.Readiness{State: engine.StateReady}},
			{Name: "another program", Handler: status(http.StatusOK, ""), WantErr: true},
			{Name: "not JSON", Handler: status(http.StatusOK, "<html>hello</html>"), WantErr: true},
		},
		Metrics: []enginetest.MetricsCase{
			{Name: "everything", Handler: route(map[string]reply{"/metrics": ok(fullMetrics)}), Want: engine.Metrics{
				RequestsRunning: engine.Known[int64](1), RequestsWaiting: engine.Known[int64](2),
				PromptTokens: engine.Known[int64](1200), GeneratedTokens: engine.Known[int64](300),
				PromptSeconds: engine.Known(4.8), DecodeSeconds: engine.Known(20.5),
				PromptSpeed: engine.Known(250.0), KVCacheUse: engine.Known(0.25),
			}},
			{Name: "wrong key", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, `{"error":{"code":401,"message":"Invalid API Key","type":"authentication_error"}}`, http.StatusUnauthorized)
			}), WantErr: true},
		},
		Exits: []enginetest.ExitCase{
			{Name: "out of memory at load", Code: 1, LogTail: "llama_model_load: error loading model: unable to allocate CUDA0 buffer", Want: engine.ExitOutOfMemory},
			{Name: "port taken", Code: 1, LogTail: "couldn't bind HTTP server socket, hostname: 127.0.0.1, port: 49200", Want: engine.ExitPortInUse},
			{Name: "option refused", Code: 1, LogTail: "error: invalid argument: --nothing", Want: engine.ExitRefusedSetting},
			{Name: "crash", Code: -1073741819, LogTail: "", Want: engine.ExitCrash},
			{Name: "nothing known", Code: 1, LogTail: "a line that means nothing", Want: engine.ExitUnknown},
		},
	})
}

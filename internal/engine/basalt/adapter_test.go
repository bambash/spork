package basalt

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/enginetest"
)

// page returns a handler that answers every request with a fixed text.
func page(status int, text string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, text)
	})
}

// routes answers /health without a key and /metrics with the key, as the
// server does.
func routes(health, metrics http.Handler, key string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/health", health)
	mux.Handle("/metrics", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, `{"error":{"type":"invalid_api_key","message":"the key is wrong"}}`, http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("format") != "prometheus" {
			http.Error(w, "the form is not asked for", http.StatusBadRequest)
			return
		}
		metrics.ServeHTTP(w, r)
	}))
	return mux
}

// healthBody returns the body of GET /health.
func healthBody(loaded, loading bool, percent string, extra string) string {
	return fmt.Sprintf(`{"status":"ok","max_context":262144,"model":"x","images":false,"api_key":true,"loaded":%t,"loading":%t,"service":"basalt","percent":%s,"swap":null%s}`,
		loaded, loading, percent, extra)
}

// writeCopy makes a whole copy of Basalt in a folder of the test.
func writeCopy(t testing.TB, root string) {
	t.Helper()
	for path := range wholeCopy(root) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// The adapter passes the shared contract test. The replies of the fixtures
// are recorded bodies with invented numbers.
func TestContract(t *testing.T) {
	probeRoot := filepath.Join(t.TempDir(), "basalt")
	writeCopy(t, probeRoot)
	runner := buildRunner(t, "v0.8.0", mainHelp(t), serveHelp(t))
	adapter := New(Options{GOOS: "windows", Runner: runner, Environ: func() []string { return []string{"PATH=" + filepath.Join(probeRoot, "bin")} }})

	loaded := page(http.StatusOK, healthBody(true, false, "null", ""))
	enginetest.Run(t, adapter, enginetest.Fixtures{
		Installation: installationOf(filepath.Join(t.TempDir(), "engine")),
		Capabilities: capsOf(t),
		Model: engine.ModelRef{
			ID: "mirepoix-9b", Name: "mirepoix-9b", Format: engine.FormatBasaltPack,
			Path: filepath.Join(t.TempDir(), "Mirepoix-9B-NVFP4.basalt"), ContextLength: 262144,
		},
		Options:    engine.Options{"max-context": engine.Int(32768), "kv": engine.String("int8"), "grammar": engine.Bool(true)},
		Env:        map[string]string{"ENGINE_NOTE": "a plain value"},
		RefusedEnv: refusedEnv(),
		ProbeDir:   probeRoot,
		Ready: []enginetest.ReadyCase{
			{
				Name:    "the server listens and the load has not begun",
				Handler: page(http.StatusOK, healthBody(false, false, "null", "")),
				Want:    engine.Readiness{State: engine.StateStarting},
			},
			{
				Name:    "the server registers its models",
				Handler: page(http.StatusServiceUnavailable, `{"status":"starting","service":"basalt","api_key":true,"startup":{"state":"checking"}}`),
				Want:    engine.Readiness{State: engine.StateStarting},
			},
			{
				Name:    "the load is at 40 percent, status 200",
				Handler: page(http.StatusOK, healthBody(false, true, "40", "")),
				Want:    engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.4)},
			},
			{
				Name: "the load is at half, status 503",
				Handler: page(http.StatusServiceUnavailable,
					healthBody(false, true, "50", `,"progress":0.5,"message":"loading the model's weights"`)),
				Want: engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.5), Detail: "loading the model's weights"},
			},
			{
				Name:    "the model is loaded",
				Handler: loaded,
				Want:    engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0), ContextLength: 262144},
			},
			{Name: "another program answers", Handler: page(http.StatusOK, `{"status":"ok","service":"something-else"}`), WantErr: true},
			{Name: "an answer that is not JSON", Handler: page(http.StatusOK, "<html>hello</html>"), WantErr: true},
			{Name: "a progress above 100 percent", Handler: page(http.StatusOK, healthBody(false, true, "700", "")), WantErr: true},
		},
		Metrics: []enginetest.MetricsCase{
			{
				Name:    "a server that has served requests",
				Handler: routes(loaded, page(http.StatusOK, metricsPage), enginetest.Key),
				Want:    metricsWant(),
			},
			{
				Name:    "a page with one number",
				Handler: routes(loaded, page(http.StatusOK, "basalt_requests_running{model_name=\"m\"} 2\n"), enginetest.Key),
				Want:    engine.Metrics{RequestsRunning: engine.Known(int64(2))},
			},
			{
				Name:    "a page with a line that cannot be read",
				Handler: routes(loaded, page(http.StatusOK, "basalt_requests_running 3\nbasalt_requests_waiting many\nbasalt_weird{ 1\n"), enginetest.Key),
				Want:    engine.Metrics{RequestsRunning: engine.Known(int64(3)), SkippedLines: 2},
			},
			{Name: "a server with another key", Handler: routes(loaded, page(http.StatusOK, metricsPage), "another-key-that-is-not-real-0123"), WantErr: true},
			{Name: "a page that is not a metrics page", Handler: routes(loaded, page(http.StatusOK, "<html>metrics</html>"), enginetest.Key), WantErr: true},
		},
		Exits: []enginetest.ExitCase{
			{Name: "a refused setting", Code: 78, Want: engine.ExitRefusedSetting},
			{Name: "a refused setting with a log that names memory", Code: 78, LogTail: "out of memory", Want: engine.ExitRefusedSetting},
			{Name: "no model passed the checks", Code: 2, Want: engine.ExitRefusedSetting},
			{Name: "memory at the load", Code: 1, LogTail: "cudaDeviceSynchronize: out of memory", Want: engine.ExitOutOfMemory},
			{Name: "a port that is taken", Code: 1, LogTail: "OSError: [WinError 10048] only one usage of each socket address", Want: engine.ExitPortInUse},
			{Name: "a crash", Code: int(int32(-1073741819)), Want: engine.ExitCrash},
			{Name: "a failure with no reason", Code: 1, Want: engine.ExitUnknown},
		},
	})
}

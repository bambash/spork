package llamacpp

import (
	"net/http"
	"strings"

	"github.com/bambash/spork/internal/engine/enginetest"
)

// A server that answers as llama-server does in each state. Every handler
// asks for the engine key, as a server that was started with a key does.

const modelsWithContext = `{"object":"list","data":[{"id":"Fixture-Model","object":"model","owned_by":"llamacpp",` +
	`"meta":{"n_vocab":32000,"n_ctx_train":131072,"n_ctx":8192,"n_embd":4096,"n_params":7000000000,"size":4000000000}}]}`

const modelsWithoutMeta = `{"object":"list","data":[{"id":"Fixture-Model","object":"model","owned_by":"llamacpp"}]}`

const loadingBody = `{"error":{"code":503,"message":"Loading model","type":"unavailable_error"}}`

// route answers each path of the server with a status and a body.
func route(routes map[string]reply) http.Handler {
	return enginetest.RequireKey(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := routes[r.URL.Path]
		if !ok {
			http.Error(w, `{"error":{"code":404,"message":"File Not Found","type":"not_found_error"}}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(got.status)
		_, _ = w.Write([]byte(got.body))
	}))
}

type reply struct {
	status int
	body   string
}

func ok(body string) reply { return reply{http.StatusOK, body} }

// metricsText is a page of /metrics with invented numbers.
func metricsText(lines ...string) string {
	return strings.Join(lines, "\n") + "\n"
}

var fullMetrics = metricsText(
	"# HELP llamacpp:prompt_tokens_total Number of prompt tokens processed.",
	"# TYPE llamacpp:prompt_tokens_total counter",
	"llamacpp:prompt_tokens_total 1200",
	"# HELP llamacpp:prompt_seconds_total Prompt process time",
	"# TYPE llamacpp:prompt_seconds_total counter",
	"llamacpp:prompt_seconds_total 4.8",
	"# TYPE llamacpp:tokens_predicted_total counter",
	"llamacpp:tokens_predicted_total 300",
	"llamacpp:tokens_predicted_seconds_total 20.5",
	"llamacpp:n_decode_total 77",
	"llamacpp:n_tokens_max 512",
	"llamacpp:prompt_tokens_seconds 250.0",
	"llamacpp:predicted_tokens_seconds 14.6",
	"# TYPE llamacpp:kv_cache_usage_ratio gauge",
	"llamacpp:kv_cache_usage_ratio 0.25",
	"llamacpp:requests_processing 1",
	"llamacpp:requests_deferred 2",
)

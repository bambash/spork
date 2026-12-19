package engine

import (
	"encoding/json"
	"math"
	"testing"
)

func TestEndpoint(t *testing.T) {
	ep := NewEndpoint("127.0.0.1", 49152, NewSecret(testKey))
	if ep.BaseURL != "http://127.0.0.1:49152" {
		t.Errorf("BaseURL = %q", ep.BaseURL)
	}
	if ep.Key.Reveal() != testKey {
		t.Error("the endpoint lost its key")
	}
	if got := ep.URL("/health"); got != "http://127.0.0.1:49152/health" {
		t.Errorf("URL = %q", got)
	}
	if got := ep.URL("/metrics?format=prometheus"); got != "http://127.0.0.1:49152/metrics?format=prometheus" {
		t.Errorf("URL with a query = %q", got)
	}
	if got := NewEndpoint("::1", 49152, Secret{}).BaseURL; got != "http://[::1]:49152" {
		t.Errorf("BaseURL of a version-six host = %q", got)
	}
	if got := (Endpoint{BaseURL: "http://127.0.0.1:49152/"}).URL("/health"); got != "http://127.0.0.1:49152/health" {
		t.Errorf("URL with a slash at the end of the base = %q", got)
	}
}

func TestTokensPerSecond(t *testing.T) {
	tests := []struct {
		name     string
		tokens   int64
		requests int64
		seconds  float64
		want     float64 // negative when the speed is unknown
	}{
		{"one request, timer from the first token", 101, 1, 2.5, 40},
		{"several requests", 405, 5, 10, 40},
		{"timer that covers every token", 3000, 0, 1.5, 2000},
		{"timer did not run", 100, 1, 0, -1},
		{"negative timer", 100, 1, -1, -1},
		{"no tokens", 0, 0, 1, -1},
		{"one token for each request", 5, 5, 1, -1},
		{"timer that is not a number", 100, 1, math.NaN(), -1},
		{"timer without end", 100, 1, math.Inf(1), -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := TokensPerSecond(tt.tokens, tt.requests, tt.seconds).Get()
			if tt.want < 0 {
				if ok {
					t.Errorf("speed = %v, want unknown", got)
				}
				return
			}
			if !ok || math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("speed = %v, %v, want %v", got, ok, tt.want)
			}
		})
	}
}

func TestSpeedsSince(t *testing.T) {
	prev := Metrics{
		RequestsTotal:      Known(int64(5)),
		PromptTokens:       Known(int64(1000)),
		CachedPromptTokens: Known(int64(200)),
		GeneratedTokens:    Known(int64(500)),
		PromptSeconds:      Known(1.0),
		DecodeSeconds:      Known(10.0),
	}
	cur := Metrics{
		RequestsTotal:      Known(int64(10)),
		PromptTokens:       Known(int64(3000)),
		CachedPromptTokens: Known(int64(1200)),
		GeneratedTokens:    Known(int64(905)),
		PromptSeconds:      Known(1.5),
		DecodeSeconds:      Known(20.0),
	}
	near := func(o Opt[float64], want float64) bool {
		v, ok := o.Get()
		return ok && math.Abs(v-want) < 1e-9
	}

	prompt, decode := cur.SpeedsSince(prev)
	// 2000 prompt tokens came in, 1000 of them from the cache, in 0.5 s.
	if !near(prompt, 2000) {
		t.Errorf("prompt speed = %v, want 2000", prompt)
	}
	// 405 tokens in 5 requests: 400 tokens inside the timer, in 10 s.
	if !near(decode, 40) {
		t.Errorf("decode speed = %v, want 40", decode)
	}

	t.Run("nothing finished", func(t *testing.T) {
		prompt, decode := cur.SpeedsSince(cur)
		if prompt.IsKnown() || decode.IsKnown() {
			t.Errorf("speeds = %v and %v, want unknown: an idle engine has no speed, not a speed of 0", prompt, decode)
		}
	})
	t.Run("engine started again", func(t *testing.T) {
		prompt, decode := prev.SpeedsSince(cur)
		if prompt.IsKnown() || decode.IsKnown() {
			t.Errorf("speeds = %v and %v, want unknown when the totals went back", prompt, decode)
		}
	})
	t.Run("no first snapshot", func(t *testing.T) {
		prompt, decode := cur.SpeedsSince(Metrics{})
		if prompt.IsKnown() || decode.IsKnown() {
			t.Errorf("speeds = %v and %v, want unknown without a first snapshot", prompt, decode)
		}
	})
	t.Run("engine reports no cached count", func(t *testing.T) {
		p, c := prev, cur
		p.CachedPromptTokens, c.CachedPromptTokens = Opt[int64]{}, Opt[int64]{}
		prompt, _ := c.SpeedsSince(p)
		if !near(prompt, 4000) {
			t.Errorf("prompt speed = %v, want 4000", prompt)
		}
	})
	t.Run("engine reports no request count", func(t *testing.T) {
		p, c := prev, cur
		p.RequestsTotal, c.RequestsTotal = Opt[int64]{}, Opt[int64]{}
		_, decode := c.SpeedsSince(p)
		if !near(decode, 40.5) {
			t.Errorf("decode speed = %v, want 40.5", decode)
		}
	})
	t.Run("engine reports no timers", func(t *testing.T) {
		p, c := prev, cur
		c.PromptSeconds, c.DecodeSeconds = Opt[float64]{}, Opt[float64]{}
		prompt, decode := c.SpeedsSince(p)
		if prompt.IsKnown() || decode.IsKnown() {
			t.Errorf("speeds = %v and %v, want unknown without the engine's timers", prompt, decode)
		}
	})
}

// status returns a Windows exit status the way the os package reports it.
func status(code uint32) int { return int(code) }

func TestClassifyExit(t *testing.T) {
	tests := []struct {
		name    string
		code    int
		logTail string
		want    ExitClass
	}{
		{"asked to stop", 0, "", ExitClean},
		{"clean exit with an old warning in the log", 0, "warning: out of memory, using a smaller batch", ExitClean},
		{"ended by a console break", status(0xC000013A), "", ExitClean},

		{"failure with no reason", 1, "", ExitUnknown},
		{"failure with an unrelated log", 1, "loading the model\nsomething went wrong", ExitUnknown},
		{"usage error", 2, "", ExitUnknown},
		{"code that only one engine uses", 78, "", ExitUnknown},

		{"GPU memory", 1, "CUDA error: out of memory", ExitOutOfMemory},
		{"GPU memory, upper case", 1, "CUDA OUT OF MEMORY", ExitOutOfMemory},
		{"Python memory error", 1, "torch.OutOfMemoryError: tried to allocate 2.00 GiB", ExitOutOfMemory},
		{"allocation failed", status(0xC0000409), "terminate called after throwing an instance of 'std::bad_alloc'", ExitOutOfMemory},
		{"buffer allocation failed", 1, "failed to allocate buffer of size 1073741824", ExitOutOfMemory},
		{"commit limit", 1, "The paging file is too small for this operation to complete.", ExitOutOfMemory},
		{"killed with a memory message", 137, "Cannot allocate memory", ExitOutOfMemory},

		{"port taken", 1, "bind: address already in use", ExitPortInUse},
		{"port taken on Windows", 1, "Only one usage of each socket address (protocol/network address/port) is normally permitted.", ExitPortInUse},
		{"port taken, error name", 1, "listen EADDRINUSE", ExitPortInUse},

		{"shared object missing", 127, "error while loading shared libraries: libexample.so.1: cannot open shared object file", ExitMissingLibrary},
		{"import of a library failed", 1, "ImportError: DLL load failed while importing example", ExitMissingLibrary},
		{"library not found", 1, "The code execution cannot proceed because example.dll was not found.", ExitMissingLibrary},
		{"library not found, by status", status(0xC0000135), "", ExitMissingLibrary},
		{"entry point not found, by status", status(0xC0000139), "", ExitMissingLibrary},
		{"library for another processor, by status", status(0xC000007B), "", ExitMissingLibrary},

		{"access violation", status(0xC0000005), "", ExitCrash},
		{"stack buffer overrun", status(0xC0000409), "", ExitCrash},
		{"illegal instruction", status(0xC000001D), "", ExitCrash},
		{"ended by a signal", -1, "", ExitCrash},
		{"abort, as a shell reports it", 134, "", ExitCrash},
		{"segmentation fault, as a shell reports it", 139, "", ExitCrash},

		{"the last cause wins", 1, "bind: address already in use\nretrying\nCUDA error: out of memory", ExitOutOfMemory},
		{"the last cause wins, other order", 1, "warning: out of memory, using a smaller batch\nbind: address already in use", ExitPortInUse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyExit(tt.code, tt.logTail); got != tt.want {
				t.Errorf("ClassifyExit(%d, %q) = %q, want %q", tt.code, tt.logTail, got, tt.want)
			}
		})
	}
}

func TestReadinessJSON(t *testing.T) {
	tests := []struct {
		in   Readiness
		want string
	}{
		{Readiness{State: StateStarting}, `{"state":"starting"}`},
		{Readiness{State: StateLoading, Progress: Known(0.0)}, `{"state":"loading","progress":0}`},
		{Readiness{State: StateLoading, Progress: Known(0.5), Detail: "reading the weights"}, `{"state":"loading","progress":0.5,"detail":"reading the weights"}`},
		{Readiness{State: StateReady, Progress: Known(1.0), ContextLength: 32768}, `{"state":"ready","progress":1,"context_length":32768}`},
	}
	for _, tt := range tests {
		data, err := json.Marshal(tt.in)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != tt.want {
			t.Errorf("JSON = %s, want %s", data, tt.want)
		}
		var back Readiness
		if err := json.Unmarshal(data, &back); err != nil {
			t.Fatal(err)
		}
		if back != tt.in {
			t.Errorf("after a round trip the readiness is %+v, want %+v", back, tt.in)
		}
	}
}

func TestMetricsJSONKeepsUnknownApartFromZero(t *testing.T) {
	data, err := json.Marshal(Metrics{})
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{}` {
		t.Errorf("metrics with nothing known = %s, want an empty object", data)
	}

	m := Metrics{
		RequestsRunning: Known(int64(0)),
		RequestsTotal:   Known(int64(12)),
		GeneratedTokens: Known(int64(480)),
		DecodeSeconds:   Known(11.7),
		DecodeSpeed:     Known(40.0),
		KVCacheUse:      Known(0.25),
		SkippedLines:    2,
	}
	data, err = json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"requests_running":0,"requests_total":12,"generated_tokens":480,"decode_seconds":11.7,"decode_speed":40,"kv_cache_use":0.25,"skipped_lines":2}`
	if string(data) != want {
		t.Errorf("JSON = %s\nwant   %s", data, want)
	}
	var back Metrics
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back != m {
		t.Errorf("after a round trip the metrics are %+v, want %+v", back, m)
	}
	if back.RequestsWaiting.IsKnown() || back.PromptTokens.IsKnown() {
		t.Error("a number that the engine did not report became known")
	}
}

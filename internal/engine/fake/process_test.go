package fake

import (
	"context"
	"flag"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// writeKeyFile writes a key file for a test and returns its path.
func writeKeyFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), engine.KeyFileName)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// processConfig returns the settings of an engine process that listens on a
// port that the system chooses and is ready at once. The engine ends by
// itself after testLifetime.
func processConfig(t *testing.T) ProcessConfig {
	t.Helper()
	return ProcessConfig{
		Host: "127.0.0.1", Port: 0, Model: testModel, KeyFile: writeKeyFile(t, testKey+"\n"),
		LoadTime: 0, Speed: 400, Context: 4096, Fail: string(FailNone), CrashAfter: 1,
		MaxLifetime: testLifetime.Seconds(),
	}
}

// waitExit returns the exit code of an engine process. No process of a test
// runs longer than a second or two.
func waitExit(t *testing.T, exit <-chan int) int {
	t.Helper()
	select {
	case code := <-exit:
		return code
	case <-time.After(30 * time.Second):
		t.Fatal("the fake engine did not end")
		return -1
	}
}

// awaitListening waits for the log line that says where the engine listens,
// and returns the address. When the process ends and never listened, it
// returns the exit code and false. exit must have room for one value.
func awaitListening(t *testing.T, log *logSink, exit chan int) (addr string, code int, listening bool) {
	t.Helper()
	pattern := regexp.MustCompile(`msg=listening addr=(\S+)`)
	deadline := time.Now().Add(30 * time.Second)
	for {
		if m := pattern.FindStringSubmatch(log.String()); m != nil {
			return m[1], 0, true
		}
		select {
		case code := <-exit:
			// The log is complete when the process has ended. An engine that
			// listened and ended between two looks did listen: the exit
			// code goes back for the caller to read.
			if m := pattern.FindStringSubmatch(log.String()); m != nil {
				exit <- code
				return m[1], 0, true
			}
			return "", code, false
		case <-time.After(2 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("the fake engine did not listen and did not end:\n%s", log.String())
		}
	}
}

// listeningAddr returns the address that the engine listens on. It fails
// the test when the process ends first. A test sends requests only to this
// address, so no request can reach a program that the test did not start.
func listeningAddr(t *testing.T, log *logSink, exit chan int) string {
	t.Helper()
	addr, code, listening := awaitListening(t, log, exit)
	if !listening {
		t.Fatalf("the fake engine ended with the code %d before it listened:\n%s", code, log.String())
	}
	return addr
}

func TestRunRefusesBadSettings(t *testing.T) {
	adapter := New(AdapterOptions{Executable: t.TempDir()})
	tests := map[string]func(c *ProcessConfig){
		"a host on every interface": func(c *ProcessConfig) { c.Host = "0.0.0.0" },
		"a host on the network":     func(c *ProcessConfig) { c.Host = "192.0.2.7" },
		"a host name":               func(c *ProcessConfig) { c.Host = "localhost" },
		"no host":                   func(c *ProcessConfig) { c.Host = "" },
		// Only the two spellings that Spork uses are loopback hosts.
		"version four inside version six": func(c *ProcessConfig) { c.Host = "::ffff:127.0.0.1" },
		"another address of the loopback": func(c *ProcessConfig) { c.Host = "127.0.0.2" },
		"a negative maximum lifetime":     func(c *ProcessConfig) { c.MaxLifetime = -1 },
		"a maximum lifetime above a day":  func(c *ProcessConfig) { c.MaxLifetime = maxSeconds + 1 },
		"a maximum lifetime of no number": func(c *ProcessConfig) { c.MaxLifetime = math.NaN() },
		"a maximum lifetime without end":  func(c *ProcessConfig) { c.MaxLifetime = math.Inf(1) },
		"a port below 0":                  func(c *ProcessConfig) { c.Port = -1 },
		"a port above 65535":              func(c *ProcessConfig) { c.Port = 65536 },
		"no model":                        func(c *ProcessConfig) { c.Model = "" },
		"no key file":                     func(c *ProcessConfig) { c.KeyFile = "" },
		"a key file that is not there": func(c *ProcessConfig) {
			c.KeyFile = filepath.Join(t.TempDir(), "no-such-file")
		},
		"an empty key file": func(c *ProcessConfig) { c.KeyFile = writeKeyFile(t, " \n") },
		// The mask is what a plan shows in the place of the key. It is not a
		// key: it is printed in the source code.
		"a key file that holds the mask": func(c *ProcessConfig) {
			c.KeyFile = writeKeyFile(t, engine.Mask+"\n")
		},
		"a speed of 0":         func(c *ProcessConfig) { c.Speed = 0 },
		"a negative load time": func(c *ProcessConfig) { c.LoadTime = -1 },
		"a negative crash time": func(c *ProcessConfig) {
			c.CrashAfter = -1
		},
		"a context of one token": func(c *ProcessConfig) { c.Context = 1 },
		"an unknown failure":     func(c *ProcessConfig) { c.Fail = "explode" },
		"the failure refuse":     func(c *ProcessConfig) { c.Fail = string(FailRefuse) },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := processConfig(t)
			change(&cfg)
			var log logSink
			code := Run(t.Context(), cfg, &log)
			if code != ExitRefused {
				t.Errorf("exit code = %d, want %d", code, ExitRefused)
			}
			text := log.String()
			if !strings.Contains(text, "refused setting") || strings.Contains(text, "msg=listening") {
				t.Errorf("the log does not say that a setting was refused before the engine listened:\n%s", text)
			}
			if strings.Contains(text, testKey) {
				t.Error("the log holds the key")
			}
			if got := adapter.ClassifyExit(code, text); got != engine.ExitRefusedSetting {
				t.Errorf("the adapter reads the exit as %q, want %q", got, engine.ExitRefusedSetting)
			}
		})
	}
}

// The log says why a key file was refused. A key file with the mask has a
// reason of its own, so it does not pass for an empty one.
func TestRunSaysWhyItRefusesAKeyFile(t *testing.T) {
	tests := map[string]struct {
		content string
		want    string
	}{
		"an empty key file":              {" \n", "the key file is empty"},
		"a key file that holds the mask": {engine.Mask + "\n", "the key file holds the mask in the place of a key"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := processConfig(t)
			cfg.KeyFile = writeKeyFile(t, tt.content)
			var log logSink
			if code := Run(t.Context(), cfg, &log); code != ExitRefused {
				t.Errorf("exit code = %d, want %d", code, ExitRefused)
			}
			if text := log.String(); !strings.Contains(text, tt.want) {
				t.Errorf("the log does not say %q:\n%s", tt.want, text)
			}
		})
	}
}

func TestMainReadsTheCommandLine(t *testing.T) {
	keyFile := writeKeyFile(t, testKey)
	tests := []struct {
		name string
		args []string
		want int
		log  string
	}{
		{"an unknown option", []string{"--no-such-option"}, ExitUsage, "no-such-option"},
		{"a port that is not a number", []string{"--port", "http"}, ExitUsage, "port"},
		{"a maximum lifetime that is not a number", []string{"--key-file", keyFile, "--max-lifetime", "long"}, ExitUsage, "max-lifetime"},
		{"an argument that is not an option", []string{"--key-file", keyFile, "serve"}, ExitUsage, "takes options only"},
		{"help", []string{"-h"}, ExitOK, "-key-file"},
		{"a setting that the engine refuses", []string{"--key-file", keyFile, "--fail", "refuse"}, ExitRefused, "refused setting"},
		{"no key file", nil, ExitRefused, "--key-file is required"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var log logSink
			if got := Main(t.Context(), tc.args, &log); got != tc.want {
				t.Errorf("exit code = %d, want %d", got, tc.want)
			}
			if !strings.Contains(log.String(), tc.log) {
				t.Errorf("the output does not hold %q:\n%s", tc.log, log.String())
			}
		})
	}
}

func TestRunServesAndStops(t *testing.T) {
	cfg := processConfig(t)
	cfg.LoadTime = 0.2
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var log logSink
	exit := make(chan int, 1)
	go func() { exit <- Run(ctx, cfg, &log) }()

	addr := listeningAddr(t, &log, exit)
	if host, _, err := net.SplitHostPort(addr); err != nil || host != "127.0.0.1" {
		t.Fatalf("the engine listens on %q, want a port on 127.0.0.1", addr)
	}
	ep := engine.Endpoint{BaseURL: "http://" + addr, Key: engine.NewSecret(testKey)}
	adapter := New(AdapterOptions{Executable: t.TempDir()})

	// The state only moves forward, and ends at ready.
	order := map[engine.State]int{engine.StateStarting: 0, engine.StateLoading: 1, engine.StateReady: 2}
	last := engine.StateStarting
	eventually(t, "the engine to become ready", func() bool {
		r, err := adapter.Ready(ctx, ep)
		if err != nil {
			t.Fatalf("Ready: %v", err)
		}
		if order[r.State] < order[last] {
			t.Fatalf("the state went back from %q to %q", last, r.State)
		}
		last = r.State
		return r.State == engine.StateReady && r.ContextLength == 4096
	})

	const prompt = "zzyzx-marker for the process test"
	body := `{"max_tokens":8,"messages":[{"role":"user","content":"` + prompt + `"}]}`
	client := engine.NewClient(10 * time.Second)
	defer client.CloseIdleConnections()
	send := func(key string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.URL("/v1/chat/completions"), strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("chat: %v", err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read the answer to the chat: %v", err)
		}
		return resp.StatusCode, data
	}
	if status, _ := send(""); status != http.StatusUnauthorized {
		t.Errorf("a chat with no key: status %d, want 401", status)
	}
	status, data := send(testKey)
	reply := into[wireOpenAI](t, data)
	if usage := reply.usage(t); status != http.StatusOK || usage == nil || usage.CompletionTokens != 8 || reply.Model != testModel {
		t.Errorf("chat: %d %s", status, data)
	}

	m, err := adapter.Metrics(ctx, ep)
	if err != nil {
		t.Fatalf("Metrics: %v", err)
	}
	if m.RequestsTotal != engine.Known(int64(1)) || m.GeneratedTokens != engine.Known(int64(8)) {
		t.Errorf("metrics = %+v, want one request and 8 generated tokens", m)
	}
	if speed, ok := m.DecodeSpeed.Get(); !ok || speed < 399 || speed > 401 {
		t.Errorf("decode speed = %v, want the set speed of 400 tokens each second", m.DecodeSpeed)
	}

	cancel()
	if code := waitExit(t, exit); code != ExitOK {
		t.Errorf("exit code after a stop = %d, want %d", code, ExitOK)
	}
	text := log.String()
	if !strings.Contains(text, "msg=stopped") || !strings.Contains(text, "route=chat") {
		t.Errorf("the log does not hold the request and the stop:\n%s", text)
	}
	for _, never := range []string{testKey, "zzyzx-marker", "pretend"} {
		if strings.Contains(text, never) {
			t.Errorf("the log holds %q:\n%s", never, text)
		}
	}
	if got := adapter.ClassifyExit(ExitOK, text); got != engine.ExitClean {
		t.Errorf("the adapter reads the exit as %q, want %q", got, engine.ExitClean)
	}
}

func TestRunEndsAfterItsMaximumLifetime(t *testing.T) {
	const lifetime = 300 * time.Millisecond
	cfg := processConfig(t)
	cfg.MaxLifetime = lifetime.Seconds()
	var log logSink
	exit := make(chan int, 1)
	started := time.Now()
	go func() { exit <- Run(t.Context(), cfg, &log) }()

	// The engine serves until its time is over. Nothing stops it.
	listeningAddr(t, &log, exit)
	code := waitExit(t, exit)
	if code != ExitExpired {
		t.Errorf("exit code = %d, want %d", code, ExitExpired)
	}
	// The time counts from the moment the engine listens, which is after
	// the start.
	if lived := time.Since(started); lived < lifetime {
		t.Errorf("the engine ended after %v, before its maximum lifetime of %v was over", lived, lifetime)
	}
	text := log.String()
	if !strings.Contains(text, "maximum lifetime") || !strings.Contains(text, "max_lifetime=300ms") {
		t.Errorf("the log does not name the maximum lifetime:\n%s", text)
	}
	if strings.Contains(text, testKey) || strings.Contains(text, "msg=stopped") {
		t.Errorf("the log holds the key, or says that the engine was stopped:\n%s", text)
	}
	// The code is the engine's own: it is no clean stop and no crash.
	adapter := New(AdapterOptions{Executable: t.TempDir()})
	if got := adapter.ClassifyExit(code, text); got != engine.ExitUnknown {
		t.Errorf("the adapter reads the exit as %q, want %q", got, engine.ExitUnknown)
	}
}

// A process has no maximum lifetime unless it is given one. The engine of
// this test runs inside the test program, and its crash ends it.
func TestRunHasNoMaximumLifetimeByDefault(t *testing.T) {
	flags := flag.NewFlagSet(Command, flag.ContinueOnError)
	var defaults ProcessConfig
	defaults.Bind(flags)
	if defaults.MaxLifetime != 0 {
		t.Fatalf("the default of --max-lifetime is %v, want 0 for no limit", defaults.MaxLifetime)
	}

	cfg := processConfig(t)
	cfg.MaxLifetime = defaults.MaxLifetime
	cfg.Fail, cfg.LoadTime, cfg.CrashAfter = string(FailCrash), 0.05, 0.2
	var log logSink
	exit := make(chan int, 1)
	go func() { exit <- Run(t.Context(), cfg, &log) }()

	// A lifetime of 0 that counted as a limit would end the engine at once,
	// before the crash.
	if code := waitExit(t, exit); code != ExitCrashed {
		t.Errorf("exit code = %d, want %d, the code of the crash:\n%s", code, ExitCrashed, log.String())
	}
	if text := log.String(); strings.Contains(text, "maximum lifetime") || !strings.Contains(text, "max_lifetime=0s") {
		t.Errorf("the log does not show an engine with no maximum lifetime:\n%s", text)
	}
}

func TestRunEndsWithTheInjectedFailure(t *testing.T) {
	adapter := New(AdapterOptions{Executable: t.TempDir()})
	tests := []struct {
		name      string
		change    func(c *ProcessConfig)
		wantCode  int
		wantLog   string
		wantClass engine.ExitClass
	}{
		{
			name:     "a load that fails",
			change:   func(c *ProcessConfig) { c.Fail = string(FailLoad); c.LoadTime = 0.1 },
			wantCode: ExitFailed, wantLog: "out of memory", wantClass: engine.ExitOutOfMemory,
		},
		{
			name: "a crash after ready",
			change: func(c *ProcessConfig) {
				c.Fail = string(FailCrash)
				c.LoadTime = 0.05
				c.CrashAfter = 0.05
			},
			wantCode: ExitCrashed, wantLog: "crashed", wantClass: engine.ExitCrash,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := processConfig(t)
			tc.change(&cfg)
			var log logSink
			exit := make(chan int, 1)
			go func() { exit <- Run(t.Context(), cfg, &log) }()

			code := waitExit(t, exit)
			text := log.String()
			if code != tc.wantCode || !strings.Contains(text, tc.wantLog) {
				t.Errorf("exit code = %d, want %d and a log with %q:\n%s", code, tc.wantCode, tc.wantLog, text)
			}
			if !strings.Contains(text, "msg=listening") {
				t.Errorf("the engine did not listen before it failed:\n%s", text)
			}
			if got := adapter.ClassifyExit(code, text); got != tc.wantClass {
				t.Errorf("the adapter reads the exit as %q, want %q", got, tc.wantClass)
			}
		})
	}
}

func TestRunFailsWhenThePortIsTaken(t *testing.T) {
	// The test holds the port itself, so nothing else is disturbed.
	var lc net.ListenConfig
	holder, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	tcp, ok := holder.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("the listener has the address %v", holder.Addr())
	}

	cfg := processConfig(t)
	cfg.Port = tcp.Port
	var log logSink
	code := Run(t.Context(), cfg, &log)
	text := log.String()
	if code != ExitFailed || !strings.Contains(text, "cannot listen") {
		t.Errorf("exit code = %d, want %d and a log that says why:\n%s", code, ExitFailed, text)
	}
	adapter := New(AdapterOptions{Executable: t.TempDir()})
	if got := adapter.ClassifyExit(code, text); got != engine.ExitPortInUse {
		t.Errorf("the adapter reads the exit as %q, want %q:\n%s", got, engine.ExitPortInUse, text)
	}
}

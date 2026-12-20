package fake

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// TestMain makes the test program the engine program of the tests. A plan
// of the adapter starts the Spork program with the hidden command as its
// first argument. With that argument the test program runs the fake engine
// and no test, as the Spork program does.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == Command {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := Main(ctx, os.Args[2:], os.Stderr)
		stop()
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// child is an engine process that a test started.
type child struct {
	cmd *exec.Cmd
	log *logSink
	// exit gets the exit code when the process has ended.
	exit chan int
}

// childAdapter returns an adapter whose program is the test program. Every
// plan of it gives its engine process a maximum lifetime.
func childAdapter(t *testing.T) *Adapter {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return New(AdapterOptions{Executable: self, MaxLifetime: testLifetime})
}

// startPlan writes the files of a plan and starts its process, as the fleet
// does. The process ends with the test at the latest.
func startPlan(t *testing.T, req engine.LaunchRequest, plan engine.LaunchPlan) *child {
	t.Helper()
	// The test ends its process when it ends itself. A test program that is
	// killed cannot do that, so the process must also end by itself.
	if !slices.Contains(plan.Args, "--"+optMaxLifetime) {
		t.Fatal("the plan gives its engine process no maximum lifetime")
	}
	if err := plan.WriteFiles(req.InstanceDir); err != nil {
		t.Fatalf("write the files of the plan: %v", err)
	}
	c := &child{log: &logSink{}, exit: make(chan int, 1)}
	c.cmd = exec.CommandContext(t.Context(), plan.Executable, plan.Args...)
	c.cmd.Env = plan.Env
	c.cmd.Dir = plan.Dir
	c.cmd.Stderr = c.log
	if err := c.cmd.Start(); err != nil {
		t.Fatalf("start the engine process: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := c.cmd.Wait()
		var exitErr *exec.ExitError
		switch {
		case err == nil:
			c.exit <- 0
		case errors.As(err, &exitErr):
			c.exit <- exitErr.ExitCode()
		default:
			c.exit <- -1
		}
	}()
	t.Cleanup(func() {
		// The test stops only the process that it started.
		_ = c.cmd.Process.Kill()
		<-done
	})
	return c
}

// freePort returns a loopback port that was free a moment ago. A test that
// uses it waits for the log line of its own engine before it sends a
// request, so a port that another program took in between gets no request.
func freePort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("the listener has the address %v", ln.Addr())
	}
	return tcp.Port
}

// childRequest returns a launch request whose program is the test program,
// on a port that was free a moment ago.
func childRequest(t *testing.T, a *Adapter, options engine.Options) engine.LaunchRequest {
	t.Helper()
	inst := a.BuiltIn()
	caps, err := a.Capabilities(t.Context(), inst)
	if err != nil {
		t.Fatal(err)
	}
	return engine.LaunchRequest{
		Installation: inst,
		Capabilities: caps,
		Model:        DemoModels()[0].Ref,
		Options:      options,
		BaseEnv:      os.Environ(),
		Host:         "127.0.0.1",
		Port:         freePort(t),
		Key:          engine.NewSecret(testKey),
		InstanceDir:  filepath.Join(t.TempDir(), "instance"),
	}
}

// startEngine plans an engine for the options of a recipe and starts it. It
// returns when the engine listens, or when its process has ended for a
// reason of its own: listening is then false and code is the exit code.
//
// Another program can take the port between the moment the test finds it
// free and the moment the engine binds it. The engine then ends before it
// listens, and startEngine tries again with another port.
func startEngine(t *testing.T, a *Adapter, options engine.Options) (req engine.LaunchRequest, c *child, code int, listening bool) {
	t.Helper()
	for range 5 {
		req = childRequest(t, a, options)
		plan, err := a.Plan(t.Context(), req)
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		c = startPlan(t, req, plan)
		var addr string
		addr, code, listening = awaitListening(t, c.log, c.exit)
		if listening {
			if want := net.JoinHostPort(req.Host, strconv.Itoa(req.Port)); addr != want {
				t.Fatalf("the engine listens on %s, and the plan said %s", addr, want)
			}
			return req, c, 0, true
		}
		if a.ClassifyExit(code, c.log.String()) != engine.ExitPortInUse {
			return req, c, code, false
		}
	}
	t.Fatal("no free port was found for the engine process")
	return req, c, code, false
}

// The whole path that the fleet will take: plan, write the files, start the
// process, wait until it is ready, use it, read its metrics, stop it.
func TestAPlanStartsAnEngineThatServes(t *testing.T) {
	adapter := childAdapter(t)
	req, c, code, listening := startEngine(t, adapter, engine.Options{"load-time": engine.Float(0.2), "speed": engine.Float(400)})
	if !listening {
		t.Fatalf("the engine ended with the code %d before it listened:\n%s", code, c.log.String())
	}
	ep := engine.NewEndpoint(req.Host, req.Port, req.Key)
	eventually(t, "the engine to become ready", func() bool {
		r, err := adapter.Ready(t.Context(), ep)
		if err != nil {
			t.Fatalf("Ready: %v", err)
		}
		if r.State == engine.StateFailed {
			t.Fatalf("the load failed: %s", r.Detail)
		}
		// The engine serves the context length of the model.
		return r.State == engine.StateReady && r.ContextLength == req.Model.ContextLength
	})

	client := engine.NewClient(10 * time.Second)
	defer client.CloseIdleConnections()
	send := func(path, key, body string) (int, []byte) {
		t.Helper()
		httpReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ep.URL(path), strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if key != "" {
			httpReq.Header.Set("x-api-key", key)
		}
		resp, err := client.Do(httpReq)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("POST %s: read the answer: %v", path, err)
		}
		return resp.StatusCode, data
	}

	const chatBody = `{"max_tokens":12,"messages":[{"role":"user","content":"zzyzx-marker for the child"}]}`
	if status, _ := send("/v1/chat/completions", "", chatBody); status != http.StatusUnauthorized {
		t.Errorf("a chat with no key: status %d, want 401", status)
	}
	if status, _ := send("/v1/chat/completions", "not-the-key-of-this-engine", chatBody); status != http.StatusUnauthorized {
		t.Errorf("a chat with a wrong key: status %d, want 401", status)
	}
	status, data := send("/v1/chat/completions", testKey, chatBody)
	reply := into[wireOpenAI](t, data)
	if usage := reply.usage(t); status != http.StatusOK || reply.Model != req.Model.Name || usage == nil || usage.CompletionTokens != 12 {
		t.Errorf("chat: %d %s", status, data)
	}

	status, data = send("/v1/messages", testKey, `{"max_tokens":12,"stream":true,"messages":[{"role":"user","content":"zzyzx-marker again"}]}`)
	events, err := readEvents(strings.NewReader(string(data)))
	if status != http.StatusOK || err != nil || len(events) != 2+12+3 || events[len(events)-1].name != "message_stop" {
		t.Errorf("a streamed message: status %d, %d events, %v", status, len(events), err)
	}

	m, err := adapter.Metrics(t.Context(), ep)
	if err != nil {
		t.Fatalf("Metrics: %v", err)
	}
	if m.RequestsTotal != engine.Known(int64(2)) || m.GeneratedTokens != engine.Known(int64(24)) {
		t.Errorf("metrics = %+v, want two requests and 24 generated tokens", m)
	}
	if speed, ok := m.DecodeSpeed.Get(); !ok || speed < 399 || speed > 401 {
		t.Errorf("decode speed = %v, want the speed of the recipe, 400 tokens each second", m.DecodeSpeed)
	}

	// Windows has no signal that asks one process to stop, so there the
	// test ends the process. Elsewhere it asks, and the engine stops cleanly.
	if runtime.GOOS == "windows" {
		if err := c.cmd.Process.Kill(); err != nil {
			t.Fatalf("end the engine process: %v", err)
		}
		waitExit(t, c.exit)
	} else {
		if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("ask the engine process to stop: %v", err)
		}
		code := waitExit(t, c.exit)
		if got := adapter.ClassifyExit(code, c.log.String()); code != ExitOK || got != engine.ExitClean {
			t.Errorf("exit code after a stop = %d, read as %q; want %d and %q", code, got, ExitOK, engine.ExitClean)
		}
		if !strings.Contains(c.log.String(), "msg=stopped") {
			t.Errorf("the log does not say that the engine stopped:\n%s", c.log.String())
		}
	}

	text := c.log.String()
	for _, never := range []string{testKey, "zzyzx-marker", "pretend"} {
		if strings.Contains(text, never) {
			t.Errorf("the log of the engine holds %q:\n%s", never, text)
		}
	}
	// The key reached the engine in its file, and in no argument.
	if strings.Contains(strings.Join(c.cmd.Args, " "), testKey) {
		t.Error("the command line of the engine process holds the key")
	}
}

// Failure injection produces each failure as a real exit of the process,
// and the adapter reads each exit as its class.
func TestInjectedFailuresEndTheProcess(t *testing.T) {
	adapter := childAdapter(t)
	tests := []struct {
		name       string
		options    engine.Options
		wantCode   int
		wantClass  engine.ExitClass
		wantListen bool
	}{
		{
			name:     "refuse",
			options:  engine.Options{"fail": engine.String("refuse")},
			wantCode: ExitRefused, wantClass: engine.ExitRefusedSetting,
		},
		{
			name:     "load",
			options:  engine.Options{"fail": engine.String("load"), "load-time": engine.Float(0.2)},
			wantCode: ExitFailed, wantClass: engine.ExitOutOfMemory, wantListen: true,
		},
		{
			name:     "crash",
			options:  engine.Options{"fail": engine.String("crash"), "load-time": engine.Float(0.1), "crash-after": engine.Float(0.1)},
			wantCode: ExitCrashed, wantClass: engine.ExitCrash, wantListen: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, c, code, listening := startEngine(t, adapter, tc.options)
			if listening {
				code = waitExit(t, c.exit)
			}
			text := c.log.String()
			if code != tc.wantCode {
				t.Errorf("exit code = %d, want %d:\n%s", code, tc.wantCode, text)
			}
			if got := adapter.ClassifyExit(code, text); got != tc.wantClass {
				t.Errorf("the adapter reads the exit as %q, want %q:\n%s", got, tc.wantClass, text)
			}
			if listening != tc.wantListen {
				t.Errorf("the engine listened = %v, want %v:\n%s", listening, tc.wantListen, text)
			}
			if strings.Contains(text, testKey) {
				t.Error("the log of the engine holds the key")
			}
		})
	}
}

// An engine process that nobody stops ends by itself when its maximum
// lifetime is over, with a code of its own.
func TestAnEngineProcessEndsAfterItsMaximumLifetime(t *testing.T) {
	adapter := childAdapter(t)
	_, c, code, listening := startEngine(t, adapter, engine.Options{"load-time": engine.Float(0), "max-lifetime": engine.Float(0.5)})
	if !listening {
		t.Fatalf("the engine ended with the code %d before it listened:\n%s", code, c.log.String())
	}
	code = waitExit(t, c.exit)
	text := c.log.String()
	if code != ExitExpired || !strings.Contains(text, "maximum lifetime") {
		t.Errorf("exit code = %d, want %d and a log that names the maximum lifetime:\n%s", code, ExitExpired, text)
	}
	if got := adapter.ClassifyExit(code, text); got != engine.ExitUnknown {
		t.Errorf("the adapter reads the exit as %q, want %q", got, engine.ExitUnknown)
	}
	if strings.Contains(text, testKey) {
		t.Error("the log of the engine holds the key")
	}
}

func TestAnEngineProcessFailsWhenThePortIsTaken(t *testing.T) {
	adapter := childAdapter(t)

	// The test holds the port itself, so the engine cannot have it and no
	// other program is disturbed.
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

	req := childRequest(t, adapter, engine.Options{"load-time": engine.Float(0)})
	req.Port = tcp.Port
	plan, err := adapter.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	c := startPlan(t, req, plan)
	code := waitExit(t, c.exit)
	text := c.log.String()
	if got := adapter.ClassifyExit(code, text); code != ExitFailed || got != engine.ExitPortInUse {
		t.Errorf("exit code = %d, read as %q; want %d and %q:\n%s", code, got, ExitFailed, engine.ExitPortInUse, text)
	}
}

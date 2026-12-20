package basalt

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
)

// packEnv names one pack file. TestLiveBasalt runs a real engine, so only
// the maintainer sets it, together with hardwareEnv.
const packEnv = "SPORK_TEST_BASALT_PACK"

// TestLiveBasalt runs one real start of Basalt through the adapter: probe,
// plan, start, readiness, one request, metrics, stop. It logs the time to
// ready and never the key.
func TestLiveBasalt(t *testing.T) {
	dir, pack := os.Getenv(hardwareEnv), os.Getenv(packEnv)
	if dir == "" || pack == "" {
		t.Skipf("%s and %s are not both set", hardwareEnv, packEnv)
	}
	a := New(Options{Logger: slog.New(slog.DiscardHandler)})
	ctx := context.Background()

	inst, err := a.Probe(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("version %q, health %q", inst.Version, inst.Health)
	if inst.Health == engine.HealthBroken {
		t.Fatalf("the copy is broken: %v", problemCodes(inst))
	}
	caps, err := a.Capabilities(ctx, inst)
	if err != nil {
		t.Fatal(err)
	}

	port := freePort(t)
	keyBytes := make([]byte, 24)
	if _, err := rand.Read(keyBytes); err != nil {
		t.Fatal(err)
	}
	key := engine.NewSecret(hex.EncodeToString(keyBytes))
	instance := t.TempDir()
	req := engine.LaunchRequest{
		Installation: inst, Capabilities: caps,
		Model:   engine.ModelRef{ID: "live", Name: "live-model", Format: engine.FormatBasaltPack, Path: pack},
		BaseEnv: os.Environ(), Host: "127.0.0.1", Port: port, Key: key, InstanceDir: instance,
	}
	plan, err := a.Plan(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.CheckPlan(req, plan); err != nil {
		t.Fatal(err)
	}
	if err := plan.WriteFiles(instance); err != nil {
		t.Fatal(err)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(t.TempDir(), "engine.log")
	mgr := proc.New(slog.New(slog.DiscardHandler))
	id, err := mgr.Start(ctx, proc.Spec{Program: plan.Executable, Args: plan.Args, Env: plan.Env, Dir: plan.Dir, LogFile: logFile})
	if err != nil {
		t.Fatal(err)
	}
	stopOpts := proc.StopOptions{Grace: plan.Stop.Grace, Helper: []string{self, "proc-signal"}, FromStart: true}
	stopped := false
	stop := func() error {
		stopped = true
		sctx, cancel := context.WithTimeout(context.Background(), plan.Stop.Grace+time.Minute)
		defer cancel()
		return mgr.Stop(sctx, id, stopOpts)
	}
	t.Cleanup(func() {
		if !stopped {
			_ = stop()
		}
	})
	logTail := func() string {
		lines, _ := proc.Tail(logFile, 40)
		return strings.ReplaceAll(strings.Join(lines, "\n"), key.Reveal(), engine.Mask)
	}

	ep := engine.NewEndpoint(req.Host, port, key)
	start := time.Now()
	deadline := start.Add(plan.ReadyTimeout)
	var last string
	for ready := false; !ready; {
		if time.Now().After(deadline) {
			t.Fatalf("not ready after %v\n%s", plan.ReadyTimeout, logTail())
		}
		r, err := a.Ready(ctx, ep)
		if err != nil {
			t.Fatalf("Ready: %v\n%s", err, logTail())
		}
		if state := string(r.State) + " " + r.Progress.String(); state != last {
			last = state
			t.Logf("%v: %s", time.Since(start).Round(time.Second), state)
		}
		ready = r.State == engine.StateReady
		if ready {
			break
		}
		wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		code, known, werr := mgr.Wait(wctx, id)
		cancel()
		if werr == nil {
			t.Fatalf("the engine ended with the code %d (known %v), %q\n%s", code, known, a.ClassifyExit(code, logTail()), logTail())
		}
	}
	t.Logf("time to ready: %v", time.Since(start).Round(time.Millisecond))

	client := engine.NewClient(2 * time.Minute)
	chat := func(withKey bool) (int, string) {
		body, _ := json.Marshal(map[string]any{
			"model": req.Model.Name, "max_tokens": 16, "stream": false,
			"messages": []map[string]string{{"role": "user", "content": "Say hello in one short sentence."}},
		})
		hr, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.URL("/v1/chat/completions"), bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		hr.Header.Set("Content-Type", "application/json")
		if withKey {
			hr.Header.Set("Authorization", "Bearer "+key.Reveal())
		}
		resp, err := client.Do(hr)
		if err != nil {
			t.Fatalf("chat request: %v", err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, string(data)
	}
	status, data := chat(true)
	if status != http.StatusOK {
		t.Fatalf("chat with the key: status %d", status)
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(data), &reply); err != nil || len(reply.Choices) == 0 || strings.TrimSpace(reply.Choices[0].Message.Content) == "" {
		t.Errorf("the answer holds no text (error %v)", err)
	}
	if status, _ := chat(false); status != http.StatusUnauthorized && status != http.StatusForbidden {
		t.Errorf("chat without the key: status %d, want a refusal", status)
	}
	m, err := a.Metrics(ctx, ep)
	if err != nil {
		t.Errorf("Metrics: %v", err)
	}
	t.Logf("metrics: %+v", m)

	if err := stop(); err != nil {
		t.Errorf("stop: %v", err)
	}
	if _, _, err := mgr.Wait(ctx, id); err != nil {
		t.Errorf("the process is not gone: %v", err)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(req.Host, strconv.Itoa(port)))
	if err != nil {
		t.Errorf("the port is not free: %v", err)
	} else {
		_ = ln.Close()
	}
}

// freePort returns a port that the system chose and that is free now.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

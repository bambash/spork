package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine/vllm"
	"github.com/bambash/spork/internal/models/checkpoint"
	"github.com/bambash/spork/internal/models/gguf"
)

// The opt-in tests start a real copy of an engine with a real model. CI never
// sets these variables. Only the maintainer sets them, on an RTX Spark. A
// load can take longer than the default limit of go test, so run them with
// -timeout.
const (
	liveLlamaDirEnv       = "SPORK_TEST_LLAMACPP_DIR"
	liveLlamaGGUFEnv      = "SPORK_TEST_LLAMACPP_GGUF"
	liveVLLMDirEnv        = "SPORK_TEST_VLLM_DIR"
	liveVLLMCheckpointEnv = "SPORK_TEST_VLLM_CHECKPOINT"
)

// TestLiveLlamaCppServesAChat starts the llama.cpp copy in the folder of
// liveLlamaDirEnv with the GGUF file of liveLlamaGGUFEnv, then sends one chat
// through the gateway and stops the instance. It is skipped unless both
// variables are set.
func TestLiveLlamaCppServesAChat(t *testing.T) {
	dir, file := os.Getenv(liveLlamaDirEnv), os.Getenv(liveLlamaGGUFEnv)
	if dir == "" || file == "" {
		t.Skipf("%s and %s are not both set", liveLlamaDirEnv, liveLlamaGGUFEnv)
	}
	if !filepath.IsAbs(dir) || !filepath.IsAbs(file) {
		t.Fatalf("%s and %s must be full paths", liveLlamaDirEnv, liveLlamaGGUFEnv)
	}
	info, err := gguf.Read(context.Background(), file)
	if err != nil || info.SplitNo != 0 || info.Kind != gguf.KindModel || !info.Complete() {
		t.Fatalf("%s must name a GGUF model in one file, or the first file of a complete split set", liveLlamaGGUFEnv)
	}
	want := ggufEntry(file, info)

	opts := testOptions(t)
	opts.Config.Models.ExtraDirs = []string{filepath.Dir(file)}
	opts.Config.Engines.Dirs = []string{dir}
	liveChat(t, opts, want.Ref.ID, time.Hour)
}

// TestLiveVLLMServesAChat starts the vLLM copy in the folder of
// liveVLLMDirEnv with the checkpoint folder of liveVLLMCheckpointEnv, then
// sends one chat through the gateway and stops the instance. It is skipped
// unless both variables are set.
func TestLiveVLLMServesAChat(t *testing.T) {
	dir, ckpt := os.Getenv(liveVLLMDirEnv), os.Getenv(liveVLLMCheckpointEnv)
	if dir == "" || ckpt == "" {
		t.Skipf("%s and %s are not both set", liveVLLMDirEnv, liveVLLMCheckpointEnv)
	}
	if !filepath.IsAbs(dir) || !filepath.IsAbs(ckpt) {
		t.Fatalf("%s and %s must be full paths", liveVLLMDirEnv, liveVLLMCheckpointEnv)
	}
	info, err := checkpoint.Read(context.Background(), ckpt)
	if err != nil || !info.Complete() {
		t.Fatalf("%s must name a checkpoint folder with whole weights", liveVLLMCheckpointEnv)
	}
	want := checkpointEntry(ckpt, info)

	opts := testOptions(t)
	opts.Config.Models.ExtraDirs = []string{filepath.Dir(ckpt)}
	opts.Config.Engines.Dirs = []string{dir}
	liveChat(t, opts, want.Ref.ID, vllm.EngineReadyTimeout+vllm.ReadyMargin+time.Minute)
}

// liveChat starts the daemon with opts, loads the model with the ID modelID,
// sends one chat through the gateway, stops the instance and stops the
// daemon. readyLimit bounds the wait for the load. It logs no name, no path
// and no reply text.
func liveChat(t *testing.T, opts Options, modelID string, readyLimit time.Duration) {
	t.Helper()
	port := freePort(t)
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = port, port
	r := start(t, opts)

	a := &control{t: t, base: "http://" + r.info.ControlAddr, host: r.info.ControlAddr, http: &http.Client{Transport: &http.Transport{Proxy: nil}}}
	tokenFile, err := os.ReadFile(opts.Layout.AdminTokenFile())
	if err != nil {
		t.Fatal(err)
	}
	a.token = strings.TrimSpace(string(tokenFile))

	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	var model *apitypes.Model
	for i := range models.Models {
		if models.Models[i].ID == modelID {
			model = &models.Models[i]
		}
	}
	if model == nil {
		t.Fatalf("the daemon lists no model with the wanted ID; it lists %d models", len(models.Models))
	}

	var started apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", liveStartBody(t, model.ID), http.StatusAccepted, &started)

	var ready apitypes.Instance
	begin := time.Now()
	limit := begin.Add(readyLimit)
	lastState := apitypes.InstanceState("")
	for {
		var list apitypes.FleetResponse
		a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
		for _, in := range list.Instances {
			if in.ID == started.ID {
				ready = in
			}
		}
		if ready.State != lastState {
			t.Logf("instance state: %s (after %v)", ready.State, time.Since(begin).Round(time.Second))
			lastState = ready.State
		}
		if ready.State == apitypes.InstanceReady {
			break
		}
		if ready.State == apitypes.InstanceFailed {
			liveDetail(t, a, ready)
			t.Fatalf("the instance failed: state %s, pid %d, port %d, after %s", ready.State, ready.PID, ready.Port, time.Since(begin).Round(time.Second))
		}
		if time.Now().After(limit) {
			t.Fatalf("the instance is not ready: state %s, pid %d, port %d, after %s", ready.State, ready.PID, ready.Port, time.Since(begin).Round(time.Second))
		}
		time.Sleep(time.Second)
	}
	t.Logf("time to ready: %v", time.Since(begin).Round(time.Millisecond))

	if ready.PID == 0 {
		t.Fatal("the instance has no process ID")
	}
	pid := ready.PID
	t.Cleanup(func() {
		// A failed test must not leave an engine: kill only the process that
		// this test started.
		if p, err := os.FindProcess(pid); err == nil && processExists(pid) {
			_ = p.Kill()
		}
	})

	body := fmt.Sprintf(`{"model":%q,"stream":false,"max_tokens":512,"messages":[{"role":"user","content":"Say hello in one short sentence."}]}`, ready.ServedName)
	status, out := chat(t, "http://"+r.info.GatewayAddr+"/v1/chat/completions", "", body)
	if status != http.StatusOK {
		t.Fatalf("chat: status = %d, want 200", status)
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
				// A model that thinks first can spend the whole token
				// limit on its thinking. Engines send that text in one
				// of these two fields.
				ReasoningContent string `json:"reasoning_content"`
				Reasoning        string `json:"reasoning"`
			} `json:"message"`
		} `json:"choices"`
	}
	// The decode error is left out: it can quote a part of the reply.
	if err := json.Unmarshal([]byte(out), &reply); err != nil || len(reply.Choices) == 0 {
		t.Fatal("chat: the answer is not JSON or has no choices")
	}
	// The reply text is not logged: its length is enough to show it is there.
	msg := reply.Choices[0].Message
	content, thinking := msg.Content, msg.ReasoningContent+msg.Reasoning
	if strings.TrimSpace(content) == "" && strings.TrimSpace(thinking) == "" {
		t.Fatal("chat: the reply is blank")
	}
	t.Logf("chat: reply of %d bytes, thinking of %d bytes", len(content), len(thinking))

	a.json(http.MethodDelete, "/api/v1/fleet/instances/"+started.ID, "", http.StatusAccepted, nil)
	stopDeadline := time.Now().Add(2 * time.Minute)
	for processExists(pid) {
		if time.Now().After(stopDeadline) {
			t.Fatal("the engine process still runs after the stop of the instance")
		}
		time.Sleep(100 * time.Millisecond)
	}
	for {
		var list apitypes.FleetResponse
		a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
		stopped := false
		for _, in := range list.Instances {
			stopped = stopped || in.ID == started.ID && in.State == apitypes.InstanceStopped
		}
		if stopped {
			break
		}
		if time.Now().After(stopDeadline) {
			t.Fatal("the instance is not stopped")
		}
		time.Sleep(100 * time.Millisecond)
	}

	a.json(http.MethodPost, "/api/v1/daemon/stop", "", http.StatusAccepted, nil)
	if err := r.wait(t); err != nil {
		t.Fatalf("Run returned %v", err)
	}
}

// liveDetailEnv makes a live test that fails print why the instance failed.
// The text holds names and paths of the machine, so it is off unless the
// person who runs the test sets the variable to 1.
const liveDetailEnv = "SPORK_TEST_LIVE_DETAIL"

// liveDetail logs the detail of a failed instance and the end of its engine
// log, when liveDetailEnv is set to 1.
func liveDetail(t *testing.T, a *control, in apitypes.Instance) {
	t.Helper()
	if os.Getenv(liveDetailEnv) != "1" {
		t.Logf("set %s=1 to see why the instance failed", liveDetailEnv)
		return
	}
	t.Logf("detail: %s", in.Detail)
	status, log := a.do(http.MethodGet, "/api/v1/fleet/instances/"+in.ID+"/log", "", a.token)
	// The cause of a failure is often far above the end of the log, so the
	// lines that name an error come first.
	var parsed struct {
		Lines []string `json:"lines"`
	}
	if err := json.Unmarshal([]byte(log), &parsed); err == nil {
		const most, width = 30, 400
		shown := 0
		for _, line := range parsed.Lines {
			if shown == most {
				break
			}
			if !strings.Contains(line, "Error") && !strings.Contains(line, "ERROR") {
				continue
			}
			if len(line) > width {
				line = line[:width]
			}
			t.Logf("engine log, error line: %s", line)
			shown++
		}
	}
	const tail = 3000
	if len(log) > tail {
		log = log[len(log)-tail:]
	}
	t.Logf("engine log (status %d), the end:\n%s", status, log)
}

// liveOptionsEnv holds the launch settings of a live start as a JSON object,
// for example {"attention-backend":"TRITON_ATTN"}. Some engines start a
// model only with a setting that the machine needs. Unset means no settings.
const liveOptionsEnv = "SPORK_TEST_LIVE_OPTIONS"

// liveStartBody returns the body of the start request for the model, with
// the launch settings of liveOptionsEnv when that variable is set.
func liveStartBody(t *testing.T, modelID string) string {
	t.Helper()
	raw := os.Getenv(liveOptionsEnv)
	if raw == "" {
		return fmt.Sprintf(`{"model":%q}`, modelID)
	}
	var options map[string]any
	if err := json.Unmarshal([]byte(raw), &options); err != nil {
		t.Fatalf("%s must hold a JSON object: %v", liveOptionsEnv, err)
	}
	body, err := json.Marshal(map[string]any{"model": modelID, "options": options})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

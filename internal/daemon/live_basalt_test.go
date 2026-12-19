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

	"spork/internal/api/apitypes"
	"spork/internal/engine/basalt"
	"spork/internal/models/basaltpack"
)

// The opt-in test starts a real copy of Basalt with a real pack. CI never sets
// these variables. Only the supervisor sets them, on an RTX Spark.
const (
	liveBasaltDirEnv  = "SPORK_TEST_BASALT_DIR"
	liveBasaltPackEnv = "SPORK_TEST_BASALT_PACK"
)

// TestLiveBasaltServesAChat starts the Basalt copy in the folder of
// liveBasaltDirEnv with the pack of liveBasaltPackEnv, then sends one chat
// through the gateway and stops the instance. It is skipped unless both
// variables are set.
func TestLiveBasaltServesAChat(t *testing.T) {
	dir, pack := os.Getenv(liveBasaltDirEnv), os.Getenv(liveBasaltPackEnv)
	if dir == "" || pack == "" {
		t.Skipf("%s and %s are not both set", liveBasaltDirEnv, liveBasaltPackEnv)
	}
	if !filepath.IsAbs(dir) || !filepath.IsAbs(pack) {
		t.Fatalf("%s and %s must be full paths", liveBasaltDirEnv, liveBasaltPackEnv)
	}
	info, err := basaltpack.Read(context.Background(), pack)
	if err != nil {
		t.Fatalf("read the pack: %v", err)
	}
	want := packEntry(pack, info)

	opts := testOptions(t)
	opts.Config.Models.ExtraDirs = []string{filepath.Dir(pack)}
	opts.Config.Engines.Dirs = []string{dir}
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
	ids := make([]string, 0, len(models.Models))
	for i := range models.Models {
		ids = append(ids, models.Models[i].ID)
		if models.Models[i].ID == want.Ref.ID {
			model = &models.Models[i]
		}
	}
	if model == nil {
		t.Fatalf("the daemon lists no model with the ID of the pack; it lists %q", ids)
	}

	var started apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", fmt.Sprintf(`{"model":%q}`, model.ID), http.StatusAccepted, &started)

	var ready apitypes.Instance
	begin := time.Now()
	limit := begin.Add(basalt.ReadyTimeout + time.Minute)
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
			t.Fatalf("the instance failed: %+v", ready)
		}
		if time.Now().After(limit) {
			t.Fatalf("the instance is not ready after %v: %+v", time.Since(begin).Round(time.Second), ready)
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

	body := fmt.Sprintf(`{"model":%q,"stream":false,"max_tokens":16,"messages":[{"role":"user","content":"Say hello in one short sentence."}]}`, ready.ServedName)
	status, out := chat(t, "http://"+r.info.GatewayAddr+"/v1/chat/completions", "", body)
	if status != http.StatusOK {
		t.Fatalf("chat: status = %d, want 200", status)
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil || len(reply.Choices) == 0 {
		t.Fatalf("chat: the answer has no choices: %v", err)
	}
	// The reply text is not logged: its length is enough to show it is there.
	content := reply.Choices[0].Message.Content
	if strings.TrimSpace(content) == "" {
		t.Fatal("chat: the reply is blank")
	}
	t.Logf("chat: reply of %d bytes", len(content))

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

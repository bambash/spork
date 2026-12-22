package daemon

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
)

// TestAUseOfAKeyBeforeAStopIsInTheFile proves that a request with an API key
// that the daemon serves before a stop is in keys-used.json after the stop, when
// the file could not be read during the request. The file is a folder during the
// run, so no read can settle it, and the stop then removes the folder.
func TestAUseOfAKeyBeforeAStopIsInTheFile(t *testing.T) {
	opts := testOptions(t)
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	state := opts.Layout.StateDir()
	usedPath := filepath.Join(state, "keys-used.json")
	if err := os.Mkdir(usedPath, 0o700); err != nil {
		t.Fatal(err)
	}

	keys := gateway.NewKeys(gateway.KeysOptions{Dir: state, Logger: slog.New(slog.DiscardHandler)})
	info, value, err := keys.Create("test", gateway.ScopeInferenceModels)
	if err != nil {
		t.Fatal(err)
	}

	r := start(t, opts)
	req, err := http.NewRequest(http.MethodGet, "http://"+r.info.GatewayAddr+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+value)
	client := &http.Client{Timeout: waitLimit}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /v1/models: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/models = %d, want 200", resp.StatusCode)
	}

	// The folder goes, so the stop can write the file.
	if err := os.Remove(usedPath); err != nil {
		t.Fatal(err)
	}
	if err := r.stop(t); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}

	data, err := os.ReadFile(usedPath)
	if err != nil {
		t.Fatalf("read keys-used.json after the stop: %v", err)
	}
	var used map[string]time.Time
	if err := json.Unmarshal(data, &used); err != nil {
		t.Fatalf("decode keys-used.json: %v", err)
	}
	if _, ok := used[info.ID]; !ok {
		t.Errorf("keys-used.json holds no use of the key %s", info.ID)
	}
}

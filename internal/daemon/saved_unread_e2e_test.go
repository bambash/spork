package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// The saved launch settings of a model survive a start that cannot read them.
// While the file cannot be read, a save for another model answers 503 with the
// code state_unreadable, and the file keeps its bytes. When the file can be
// read again, the save goes on with no restart, and the file holds both models.
func TestSavedSettingsSurviveAStartThatCannotReadThem(t *testing.T) {
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Gateway.LoadOnDemand = false

	first := start(t, opts)
	a := newControl(t, first)
	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	if len(models.Models) < 2 {
		t.Fatalf("the demo holds %d models, want two", len(models.Models))
	}
	one := "/api/v1/models/" + models.Models[0].ID + "/settings"
	two := "/api/v1/models/" + models.Models[1].ID + "/settings"
	a.json(http.MethodPut, one, `{"options":{"load-time":0.5}}`, http.StatusOK, nil)
	if err := first.stop(t); err != nil {
		t.Fatalf("the first daemon: Run returned %v", err)
	}

	statePath := filepath.Join(opts.Layout.StateDir(), "model-settings.json")
	kept := statePath + ".kept"
	saved, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(statePath, kept); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statePath, 0o700); err != nil {
		t.Fatal(err)
	}

	// The facts file is held the same way: a folder in its place.
	factsPath := filepath.Join(opts.Layout.StateDir(), "model-facts.json")
	if err := os.Mkdir(factsPath, 0o700); err != nil {
		t.Fatal(err)
	}

	second := start(t, opts)
	b := newControl(t, second)
	var refused apitypes.ErrorBody
	b.json(http.MethodPut, two, `{"options":{"load-time":0.25}}`, http.StatusServiceUnavailable, &refused)
	if refused.Error.Code != apitypes.CodeStateUnreadable {
		t.Errorf("code = %q, want %q", refused.Error.Code, apitypes.CodeStateUnreadable)
	}
	// The settings read and the facts read answer the same code.
	var readRefused apitypes.ErrorBody
	b.json(http.MethodGet, one, "", http.StatusServiceUnavailable, &readRefused)
	if readRefused.Error.Code != apitypes.CodeStateUnreadable {
		t.Errorf("settings read: code = %q, want %q", readRefused.Error.Code, apitypes.CodeStateUnreadable)
	}
	var factsRefused apitypes.ErrorBody
	b.json(http.MethodGet, "/api/v1/models/"+models.Models[0].ID+"/facts", "", http.StatusServiceUnavailable, &factsRefused)
	if factsRefused.Error.Code != apitypes.CodeStateUnreadable {
		t.Errorf("facts read: code = %q, want %q", factsRefused.Error.Code, apitypes.CodeStateUnreadable)
	}
	if got, err := os.ReadFile(kept); err != nil || !bytes.Equal(got, saved) {
		t.Errorf("the saved settings file changed while it cannot be read: %v", err)
	}

	// The file can be read again: the folder goes, and the file comes back.
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(kept, statePath); err != nil {
		t.Fatal(err)
	}
	// The next try to read the file comes at the first request after a short
	// gap. The deadline only bounds the wait; it does not decide the result.
	deadline := time.Now().Add(30 * time.Second)
	for {
		status, data := b.do(http.MethodPut, two, `{"options":{"load-time":0.25}}`, b.token)
		if status == http.StatusOK {
			break
		}
		if status != http.StatusServiceUnavailable || time.Now().After(deadline) {
			t.Fatalf("PUT %s: status %d, want 200: %s", two, status, data)
		}
		time.Sleep(100 * time.Millisecond)
	}

	if err := os.Remove(factsPath); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Models map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("decode the settings file: %v", err)
	}
	if len(file.Models) != 2 {
		t.Errorf("the settings file holds %d models, want both", len(file.Models))
	}
}

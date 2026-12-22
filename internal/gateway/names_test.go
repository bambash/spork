package gateway_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
	"github.com/bambash/spork/internal/store"
)

// modelCoder is a model whose owner set the short name "coder". Invented.
var modelCoder = gateway.Model{ID: "lib/tern-9b", Name: "tern-9b", Alias: "coder", Engine: "fake", Format: "gguf", ContextLength: 4096}

// modelClash is a model whose short name is the served name of modelBeta.
// Invented.
var modelClash = gateway.Model{ID: "lib/clash-1b", Name: "clash-1b", Alias: "beta-3b", Engine: "fake", Format: "gguf"}

// lastRequest returns the last request that the engine of the model got.
func lastRequest(t *testing.T, f *fakeFleet, modelID string) gatewaytest.Request {
	t.Helper()
	reqs := f.engines[modelID].Requests()
	if len(reqs) == 0 {
		t.Fatalf("the engine of %s got no request", modelID)
	}
	return reqs[len(reqs)-1]
}

// wantIDs checks that the answer names each of the model IDs.
func wantIDs(t *testing.T, message string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if !strings.Contains(message, id) {
			t.Errorf("the message %q does not name %s", message, id)
		}
	}
}

func TestAnAliasReachesItsModel(t *testing.T) {
	tests := []struct {
		name   string
		loaded bool
		off    bool
		keyed  bool
	}{
		{"not loaded", false, false, false},
		{"loaded", true, false, false},
		{"loaded with load on demand off", true, true, false},
		{"loaded, with a key of the scope inference", true, false, true},
	}
	for _, tt := range tests {
		for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
			for _, stream := range []bool{false, true} {
				t.Run(tt.name+" "+path+" stream "+map[bool]string{false: "no", true: "yes"}[stream], func(t *testing.T) {
					f := newFakeFleet(t, modelCoder, modelAlpha)
					f.freeAll()
					if tt.loaded {
						f.run(modelCoder.ID, "inst-coder")
					}
					var r *rig
					var headers []string
					switch {
					case tt.keyed:
						var inference string
						r, inference, _ = keyedRig(t, demandFor(t, f))
						headers = []string{"Authorization", "Bearer " + inference}
					case tt.off:
						r, _ = demandRig(t, f, func(o *gateway.DemandOptions) { o.Enabled = false })
					default:
						r, _ = demandRig(t, f)
					}
					resp, body := r.send(http.MethodPost, path, bodyFor(path, "coder", stream), headers...)
					if resp.StatusCode != http.StatusOK {
						t.Fatalf("status %d, want 200: %s", resp.StatusCode, body)
					}
					// The engine gets the served name, and nothing else of the body
					// changes.
					if got, want := lastRequest(t, f, modelCoder.ID).Body, bodyFor(path, "tern-9b", stream); string(got) != want {
						t.Errorf("the engine got %s, want %s", got, want)
					}
					swaps, _ := f.counts()
					if want := map[bool]int{false: 1, true: 0}[tt.loaded]; swaps != want {
						t.Errorf("%d swaps, want %d", swaps, want)
					}
				})
			}
		}
	}
}

func TestAServedNameAndAnIDPassUnchanged(t *testing.T) {
	f := newFakeFleet(t, modelCoder, modelAlpha)
	f.freeAll()
	f.run(modelCoder.ID, "inst-coder")
	r, _ := demandRig(t, f)
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		for _, name := range []string{"tern-9b", modelCoder.ID} {
			for _, stream := range []bool{false, true} {
				body := bodyFor(path, name, stream)
				if resp, text := r.send(http.MethodPost, path, body); resp.StatusCode != http.StatusOK {
					t.Fatalf("%s %s: status %d, want 200: %s", path, name, resp.StatusCode, text)
				}
				if got := lastRequest(t, f, modelCoder.ID).Body; string(got) != body {
					t.Errorf("%s %s: the engine got %s, want the body as it was sent", path, name, got)
				}
			}
		}
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps, want none", swaps)
	}

	// A model that is not loaded, called by its ID: the load on demand takes
	// the body as it was sent, so the engine gets the ID unchanged.
	idle := newFakeFleet(t, modelBeta)
	idle.freeAll()
	ri, _ := demandRig(t, idle)
	for _, stream := range []bool{false, true} {
		body := chatBody(modelBeta.ID, stream, 4)
		if resp, text := ri.send(http.MethodPost, "/v1/chat/completions", body); resp.StatusCode != http.StatusOK {
			t.Fatalf("the ID of a model that is not loaded: status %d, want 200: %s", resp.StatusCode, text)
		}
		if got := lastRequest(t, idle, modelBeta.ID).Body; string(got) != body {
			t.Errorf("the ID of a model that is not loaded: the engine got %s, want the body as it was sent", got)
		}
	}
}

func TestAnAliasCountsForTheSameInstance(t *testing.T) {
	f := newFakeFleet(t, modelCoder, modelAlpha)
	f.freeAll()
	f.run(modelCoder.ID, "inst-coder")
	d := demandFor(t, f)
	obs := &instanceLog{}
	r := newRig(t, nil, func(o *gateway.Options) { o.Targets = d; o.Observer = obs })
	for _, name := range []string{"coder", "tern-9b", modelCoder.ID} {
		if resp, text := r.send(http.MethodPost, "/v1/chat/completions", chatBody(name, false, 4)); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d: %s", name, resp.StatusCode, text)
		}
	}
	// The observer records a request after its reply has gone out, so the
	// test waits for the three records.
	gatewaytest.Eventually(t, "the observer records the three requests", func() bool {
		return len(obs.instances()) == 3
	})
	for _, id := range obs.instances() {
		if id != "inst-coder" {
			t.Errorf("a request counted for %q, want inst-coder", id)
		}
	}
}

// instanceLog is an observer that keeps the instance of each request.
type instanceLog struct {
	mu  sync.Mutex
	ids []string
}

func (l *instanceLog) Observe(f gateway.Finished) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ids = append(l.ids, f.InstanceID)
}

func (l *instanceLog) instances() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.ids)
}

func TestAnAmbiguousNameIsRefused(t *testing.T) {
	tests := []struct {
		name, load string
		ids        []string
	}{
		{"same", "", []string{"lib/same-a", "lib/same-b"}},
		{"beta-3b", "", []string{"lib/beta-3b", "lib/clash-1b"}},
		{"same", modelAlpha.ID, []string{"lib/same-a", "lib/same-b"}},
	}
	for _, tt := range tests {
		for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
			t.Run(tt.name+" with "+tt.load+" "+path, func(t *testing.T) {
				f := newFakeFleet(t, modelTwinA, modelTwinB, modelBeta, modelClash, modelAlpha)
				f.freeAll()
				if tt.load != "" {
					f.run(tt.load, "inst-loaded")
				}
				r, _ := demandRig(t, f)
				resp, body := r.send(http.MethodPost, path, bodyFor(path, tt.name, false))
				if resp.StatusCode != http.StatusConflict {
					t.Fatalf("status %d, want 409: %s", resp.StatusCode, body)
				}
				if ra := resp.Header.Get("Retry-After"); ra != "" {
					t.Errorf("Retry-After = %q, want none", ra)
				}
				if strings.HasPrefix(path, "/v1/messages") {
					message, typ := anthropicError(t, body)
					if typ != "invalid_request_error" {
						t.Errorf("type = %q, want invalid_request_error", typ)
					}
					wantIDs(t, message, tt.ids...)
				} else {
					message, typ, code := openAIError(t, body)
					if code != "model_ambiguous" || typ != "invalid_request_error" {
						t.Errorf("code %q, type %q; want model_ambiguous, invalid_request_error", code, typ)
					}
					wantIDs(t, message, tt.ids...)
				}
				if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
					t.Errorf("%d swaps and %d stops, want none", swaps, len(stopped))
				}
			})
		}
	}
}

func TestAnAmbiguousNameHidesTheIDsFromAnInferenceKey(t *testing.T) {
	f := newFakeFleet(t, modelTwinA, modelTwinB)
	f.freeAll()
	r, inference, models := keyedRig(t, demandFor(t, f))

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("same", false, 4), "Authorization", "Bearer "+inference)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("inference key: status %d, want 409: %s", resp.StatusCode, body)
	}
	message, _, code := openAIError(t, body)
	if code != "model_ambiguous" {
		t.Errorf("inference key: code %q, want model_ambiguous", code)
	}
	if strings.Contains(message, "lib/same") {
		t.Errorf("inference key: the message names a model ID: %q", message)
	}

	resp, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody("same", false, 4), "Authorization", "Bearer "+models)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("models key: status %d, want 409: %s", resp.StatusCode, body)
	}
	message, _, _ = openAIError(t, body)
	wantIDs(t, message, "lib/same-a", "lib/same-b")
}

func TestALoadedServedNameThatIsAnotherAliasIsRefused(t *testing.T) {
	f := newFakeFleet(t, modelBeta, modelClash)
	f.freeAll()
	f.run(modelBeta.ID, "inst-beta")
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status %d, want 409 while the other model holds the short name: %s", resp.StatusCode, body)
	}
	message, _, code := openAIError(t, body)
	if code != "model_ambiguous" {
		t.Errorf("code %q, want model_ambiguous", code)
	}
	wantIDs(t, message, modelBeta.ID, modelClash.ID)

	// The other model leaves the list: the served name answers again.
	f.change(func(f *fakeFleet) { f.models = []gateway.Model{modelBeta} })
	if st, text := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("after the other model left: status %d, want 200: %s", st.StatusCode, text)
	}
	if n := len(f.engines[modelBeta.ID].Requests()); n != 1 {
		t.Errorf("the loaded model saw %d requests, want 1", n)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps, want none", swaps)
	}
}

func TestAnUnknownNameWhileTheAliasesAreUnread(t *testing.T) {
	f := newFakeFleet(t, modelBeta, modelCoder)
	f.freeAll()
	f.change(func(f *fakeFleet) {
		f.aliasErr = &store.NotReadError{File: "model-facts.json", Err: errors.New("held by another program")}
	})
	r, _ := demandRig(t, f)

	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		resp, body := r.send(http.MethodPost, path, bodyFor(path, "nobody-1b", false))
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s: status %d, want 503: %s", path, resp.StatusCode, body)
		}
		if ra := resp.Header.Get("Retry-After"); ra != "10" {
			t.Errorf("%s: Retry-After = %q, want 10", path, ra)
		}
		if strings.HasPrefix(path, "/v1/messages") {
			if message, _ := anthropicError(t, body); !strings.Contains(message, "short names") {
				t.Errorf("%s: message %q", path, message)
			}
		} else if _, _, code := openAIError(t, body); code != "state_unreadable" {
			t.Errorf("%s: code %q, want state_unreadable", path, code)
		}
	}

	// A served name still resolves while the aliases cannot be read.
	if st, text := r.send(http.MethodPost, "/v1/chat/completions", chatBody("tern-9b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("the served name while unread: status %d, want 200: %s", st.StatusCode, text)
	}
}

func TestTheListShowsTheAlias(t *testing.T) {
	f := newFakeFleet(t, modelCoder, modelAlpha)
	f.freeAll()
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodGet, "/v1/models", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/models: status %d: %s", resp.StatusCode, body)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decode the list: %v", err)
	}
	var ids []string
	for _, e := range list.Data {
		ids = append(ids, e.ID)
	}
	if !slices.Contains(ids, "coder") || slices.Contains(ids, "tern-9b") || !slices.Contains(ids, "alpha-7b") {
		t.Errorf("the list ids = %v, want coder and alpha-7b, and no tern-9b", ids)
	}
}

// TestASharedNameWhileTheLoadedTwinDrains checks the answer to a shared
// served name while a swap drains the loaded twin. The name still goes to the
// twin, so the answer is the retry answer of the swap, not a refusal.
func TestASharedNameWhileTheLoadedTwinDrains(t *testing.T) {
	f := newFakeFleet(t, modelTwinA, modelTwinB, modelBeta)
	f.engines[modelBeta.ID].Clock.Free()
	f.run(modelTwinA.ID, "inst-twin-a")
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.DrainWait = time.Minute })

	// The twin answers a stream that stays open, so the drain waits for it.
	twinDone := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody(modelTwinA.ID, true, 4))
		twinDone <- status
	}()
	gatewaytest.Eventually(t, "the twin request is in flight", func() bool { return d.InFlight("inst-twin-a") == 1 })

	betaDone := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
		betaDone <- status
	}()
	gatewaytest.Eventually(t, "the swap drains the twin", func() bool { return gateway.Retiring(d, "inst-twin-a") })

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("same", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("the shared name while the twin drains: status %d, want 503: %s", resp.StatusCode, body)
	}
	if _, _, code := openAIError(t, body); code != "model_busy" {
		t.Errorf("code = %q, want model_busy", code)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "10" {
		t.Errorf("Retry-After = %q, want 10", ra)
	}

	f.engines[modelTwinA.ID].Clock.Free()
	if status := <-twinDone; status != http.StatusOK {
		t.Errorf("twin stream: status %d, want 200", status)
	}
	if status := <-betaDone; status != http.StatusOK {
		t.Errorf("beta request: status %d, want 200", status)
	}
}

// TestAKeptAliasOfARemovedModelStillConflicts checks that the short name of a
// model that the list no longer holds still conflicts with a listed model that
// has the name too. The loaded model has the served name, so the request must
// not go to it silently.
func TestAKeptAliasOfARemovedModelStillConflicts(t *testing.T) {
	listedOwner := gateway.Model{ID: "lib/b", Name: "beta-b", Alias: "coder", Engine: "fake", Format: "gguf"}
	loaded := gateway.Model{ID: "lib/c", Name: "coder", Engine: "fake", Format: "gguf"}
	f := newFakeFleet(t, listedOwner, loaded)
	f.change(func(f *fakeFleet) { f.kept = map[string]string{"lib/a": "coder"} })
	f.freeAll()
	f.run(loaded.ID, "inst-c")
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("coder", false, 4))
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status %d, want 409 while a listed model has the short name: %s", resp.StatusCode, body)
	}
	message, _, code := openAIError(t, body)
	if code != "model_ambiguous" {
		t.Errorf("code %q, want model_ambiguous", code)
	}
	wantIDs(t, message, loaded.ID, listedOwner.ID)
	if strings.Contains(message, "lib/a") {
		t.Errorf("the message names the removed model: %q", message)
	}
	if n := len(f.engines[loaded.ID].Requests()); n != 0 {
		t.Errorf("the loaded model saw %d requests, want none", n)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps, want none", swaps)
	}
}

package gateway_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// The models of the library in the tests of load on demand. The twins
// share a served name.
var (
	modelAlpha = gateway.Model{ID: "lib/alpha-7b", Name: "alpha-7b", Engine: "fake", Format: "fake", ContextLength: 4096}
	modelBeta  = gateway.Model{ID: "lib/beta-3b", Name: "beta-3b", Engine: "fake", Format: "fake", ContextLength: 8192}
	modelTwinA = gateway.Model{ID: "lib/same-a", Name: "same", Engine: "fake", Format: "gguf"}
	modelTwinB = gateway.Model{ID: "lib/same-b", Name: "same", Engine: "fake", Format: "gguf"}
)

// wantMet reports whether a model that is loaded with the recipe is what
// want asks for. It repeats the rule of the gateway for the fake.
func wantMet(want gateway.Want, modelID, recipe string) bool {
	return modelID == want.ModelID && (want.Recipe == "" || recipe == want.Recipe)
}

// fakeFleet is a fleet with one place. Each model has a fake engine that
// runs for the whole test; a swap changes which one is the target. A load
// ends when the gate is open.
type fakeFleet struct {
	// engines holds the engine of each model, by model ID. It is set before
	// the test runs.
	engines map[string]*gatewaytest.Engine

	mu      sync.Mutex
	models  []gateway.Model
	running *gateway.Target
	loading *gateway.Target
	// gate holds every load until it is closed. A nil gate holds none.
	gate    chan struct{}
	swapErr error
	// checkErr is the answer of CheckLoad, and readyErr the answer of Ready
	// for the instance that loads.
	checkErr, readyErr error
	// aliasErr is the answer of AliasOwners when it is set: the short names
	// cannot be read.
	aliasErr error
	// recipes lists the names of the recipes of each model, by model ID, and
	// recipesErr is the answer of HasRecipe when it is set.
	recipes    map[string][]string
	recipesErr error
	// hasRecipeCalls counts the calls of HasRecipe.
	hasRecipeCalls int
	// failRecipe limits readyErr to the loads of this recipe. failGate, when
	// set, holds every Ready answer of an instance until it is closed.
	failRecipe string
	failGate   chan struct{}
	// kept holds the short names of the models that the list no longer has,
	// by model ID: their facts stay in the file.
	kept map[string]string
	// failModel limits readyErr to the load of this model ID. Empty limits it
	// to no model: every load that becomes ready gets readyErr.
	failModel string
	// prepareErr is the answer of PrepareLoad. onPrepare, when set, runs in
	// each PrepareLoad call with the mutex released, so it can block.
	prepareErr error
	onPrepare  func()
	prepares   int
	// onLoading, when set, runs at the start of each Loading call, before
	// the mutex is taken. It lets a test change the fleet between two calls.
	onLoading func()
	swaps     int
	stopped   []string
	swapCtx   context.Context
	next      int
}

func newFakeFleet(t *testing.T, models ...gateway.Model) *fakeFleet {
	t.Helper()
	f := &fakeFleet{models: models, engines: map[string]*gatewaytest.Engine{}}
	for _, m := range models {
		f.engines[m.ID] = gatewaytest.NewEngine(t, m.Name, gatewaytest.Key)
	}
	return f
}

// freeAll lets every engine answer at once.
func (f *fakeFleet) freeAll() {
	for _, e := range f.engines {
		e.Clock.Free()
	}
}

func (f *fakeFleet) Targets() []gateway.Target {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running == nil {
		return nil
	}
	return []gateway.Target{*f.running}
}

func (f *fakeFleet) Models(context.Context) ([]gateway.Model, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Clone(f.models)
	for i := range out {
		out[i].Recipes = slices.Clone(f.recipes[out[i].ID])
	}
	return out, nil
}

func (f *fakeFleet) CheckLoad(context.Context, gateway.Want) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checkErr
}

// AliasOwners returns the IDs of every model whose short name is name: the
// listed models, and the removed ones whose facts still hold it (kept). It
// returns aliasErr when that is set.
func (f *fakeFleet) AliasOwners(name string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.aliasErr != nil {
		return nil, f.aliasErr
	}
	var owners []string
	if name == "" {
		return nil, nil
	}
	for _, m := range f.models {
		if m.Alias == name {
			owners = append(owners, m.ID)
		}
	}
	for id, alias := range f.kept {
		if alias == name {
			owners = append(owners, id)
		}
	}
	slices.Sort(owners)
	return owners, nil
}

// PrepareLoad counts the call, runs onPrepare and returns prepareErr.
func (f *fakeFleet) PrepareLoad(context.Context, gateway.Want) error {
	f.mu.Lock()
	f.prepares++
	hook, err := f.onPrepare, f.prepareErr
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return err
}

// prepared returns the number of PrepareLoad calls.
func (f *fakeFleet) prepared() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prepares
}

func (f *fakeFleet) Swap(ctx context.Context, want gateway.Want, replace string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.swaps++
	f.swapCtx = ctx
	if f.swapErr != nil {
		return "", f.swapErr
	}
	if f.running != nil && wantMet(want, f.running.ModelID, f.running.Recipe) {
		return f.running.InstanceID, nil
	}
	if f.running != nil {
		if f.running.InstanceID != replace {
			return "", errors.New("another model runs")
		}
		f.stopped = append(f.stopped, f.running.InstanceID)
		f.running = nil
	}
	f.next++
	target := f.targetLocked("inst-"+strconv.Itoa(f.next), want.ModelID, want.Recipe)
	f.loading = &target
	return target.InstanceID, nil
}

// HasRecipe reports whether the fake model has the recipe. It returns
// recipesErr when that is set.
func (f *fakeFleet) HasRecipe(modelID, recipe string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hasRecipeCalls++
	if f.recipesErr != nil {
		return false, f.recipesErr
	}
	return slices.Contains(f.recipes[modelID], recipe), nil
}

func (f *fakeFleet) Loading(want gateway.Want) string {
	f.mu.Lock()
	hook := f.onLoading
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loading != nil && wantMet(want, f.loading.ModelID, f.loading.Recipe) {
		return f.loading.InstanceID
	}
	return ""
}

// startLoad starts a load of the model as the workbench does: no swap. The
// instance is ready when the gate opens.
func (f *fakeFleet) startLoad(modelID, instanceID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	target := f.targetLocked(instanceID, modelID, "")
	f.loading = &target
}

func (f *fakeFleet) Ready(id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running != nil && f.running.InstanceID == id {
		return true, nil
	}
	if f.loading == nil || f.loading.InstanceID != id {
		return false, errors.New("the instance has ended")
	}
	if f.failGate != nil {
		select {
		case <-f.failGate:
		default:
			return false, nil
		}
	}
	if f.readyErr != nil && (f.failModel == "" || f.loading.ModelID == f.failModel) &&
		(f.failRecipe == "" || f.loading.Recipe == f.failRecipe) {
		f.loading = nil
		return false, f.readyErr
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		default:
			return false, nil
		}
	}
	f.running, f.loading = f.loading, nil
	return true, nil
}

// targetLocked makes the target of a model. The caller holds the mutex.
func (f *fakeFleet) targetLocked(instanceID, modelID, recipe string) gateway.Target {
	var m gateway.Model
	for _, candidate := range f.models {
		if candidate.ID == modelID {
			m = candidate
		}
	}
	return gateway.Target{
		InstanceID: instanceID, ModelID: modelID, Recipe: recipe, Names: []string{m.Name, m.ID},
		Endpoint: engine.Endpoint{BaseURL: f.engines[modelID].Server.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}
}

// run makes a model the one that runs, with no swap.
func (f *fakeFleet) run(modelID, instanceID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	target := f.targetLocked(instanceID, modelID, "")
	f.running = &target
}

// change changes the fields of the fleet under its mutex.
func (f *fakeFleet) change(do func(f *fakeFleet)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	do(f)
}

// counts returns the number of swaps and the instances that a swap stopped.
func (f *fakeFleet) counts() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.swaps, slices.Clone(f.stopped)
}

// demandRig starts a gateway whose targets are a Demand over the fleet. It
// waits for nothing in real time: the poll is 1 ms.
func demandRig(t *testing.T, f *fakeFleet, change ...func(*gateway.DemandOptions)) (*rig, *gateway.Demand) {
	t.Helper()
	opts := gateway.DemandOptions{
		Fleet: f, Enabled: true, Poll: time.Millisecond, KeepAlive: 20 * time.Millisecond,
		OnDemandEngines: []string{"fake"}, EngineNames: testEngineNames,
		Logger: slog.New(slog.DiscardHandler),
	}
	for _, c := range change {
		c(&opts)
	}
	d, err := gateway.NewDemand(opts)
	if err != nil {
		t.Fatalf("NewDemand: %v", err)
	}
	return newRig(t, nil, func(o *gateway.Options) { o.Targets = d }), d
}

// postWithKey is postJSON with the key of a scope as the bearer token. It
// does not fail the test, so a goroutine that is not the test can call it.
func postWithKey(ctx context.Context, url, key, body string) (int, http.Header, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return 0, nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(data), err
}

// postJSON sends a POST from any goroutine and reads the whole answer. It
// does not fail the test, so a goroutine that is not the test can call it.
func postJSON(ctx context.Context, url, body string) (int, http.Header, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return 0, nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(data), err
}

func TestARequestForAnUnloadedModelLoadsItAndIsAnswered(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	r, _ := demandRig(t, f)

	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("beta by served name: status %d, want 200", st.StatusCode)
	}
	if swaps, stopped := f.counts(); swaps != 1 || len(stopped) != 0 {
		t.Fatalf("after the first load: %d swaps, stopped %v; want 1 swap and no stop", swaps, stopped)
	}
	if n := len(f.engines[modelBeta.ID].Requests()); n != 1 {
		t.Fatalf("beta engine saw %d requests, want 1", n)
	}

	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("lib/beta-3b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("beta by model ID: status %d, want 200", st.StatusCode)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("%d swaps after a request for the loaded model, want 1", swaps)
	}
	if n := len(f.engines[modelBeta.ID].Requests()); n != 2 {
		t.Errorf("beta engine saw %d requests, want 2", n)
	}

	if st, _ := r.send(http.MethodPost, "/v1/messages", messagesBody("alpha-7b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("alpha on the Anthropic path: status %d, want 200", st.StatusCode)
	}
	swaps, stopped := f.counts()
	if swaps != 2 || !slices.Equal(stopped, []string{"inst-1"}) {
		t.Errorf("swaps %d, stopped %v; want 2 swaps and the instance inst-1 stopped", swaps, stopped)
	}
	if n := len(f.engines[modelAlpha.ID].Requests()); n != 1 {
		t.Errorf("alpha engine saw %d requests, want 1", n)
	}
}

func TestTenRequestsForOneModelCauseOneLoad(t *testing.T) {
	gate := make(chan struct{})
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.change(func(f *fakeFleet) { f.gate = gate })
	f.freeAll()
	r, d := demandRig(t, f)

	type result struct {
		status int
		err    error
	}
	results := make(chan result, 10)
	for range 10 {
		go func() {
			status, _, _, err := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
			results <- result{status, err}
		}()
	}
	gatewaytest.Eventually(t, "ten requests wait for the load", func() bool { return gateway.Waiting(d) == 10 })
	close(gate)
	for range 10 {
		got := <-results
		if got.err != nil || got.status != http.StatusOK {
			t.Errorf("request: status %d, error %v; want 200 and no error", got.status, got.err)
		}
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("%d swaps, want 1", swaps)
	}
	if n := len(f.engines[modelBeta.ID].Requests()); n != 10 {
		t.Errorf("beta engine saw %d requests, want 10", n)
	}
}

func TestAClientThatLeavesDoesNotCancelTheLoad(t *testing.T) {
	gate := make(chan struct{})
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.change(func(f *fakeFleet) { f.gate = gate })
	f.freeAll()
	r, d := demandRig(t, f)

	leaveCtx, leave := context.WithCancel(context.Background())
	leaverErr := make(chan error, 1)
	go func() {
		_, _, _, err := postJSON(leaveCtx, r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
		leaverErr <- err
	}()
	stayStatus := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
		stayStatus <- status
	}()

	gatewaytest.Eventually(t, "both requests wait for the load", func() bool { return gateway.Waiting(d) == 2 })
	leave()
	if err := <-leaverErr; err == nil {
		t.Error("the leaving request got an answer, want its context error")
	}
	gatewaytest.Eventually(t, "the leaving request stops waiting", func() bool { return gateway.Waiting(d) == 1 })
	close(gate)
	if status := <-stayStatus; status != http.StatusOK {
		t.Errorf("the staying request: status %d, want 200", status)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("%d swaps, want 1", swaps)
	}
	var swapCtx context.Context
	f.change(func(f *fakeFleet) { swapCtx = f.swapCtx })
	if err := swapCtx.Err(); err != nil {
		t.Errorf("the load ran with a cancelled context: %v", err)
	}
	_, list, _ := listModels(t, r)
	for _, e := range list {
		if e.ID == "beta-3b" && e.State != "loaded" {
			t.Errorf("beta-3b in the model list = %q, want loaded", e.State)
		}
	}
}

func TestAStreamGetsKeepAlivesWhileTheModelLoads(t *testing.T) {
	gate := make(chan struct{})
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.change(func(f *fakeFleet) { f.gate = gate })
	f.freeAll()
	r, _ := demandRig(t, f, func(o *gateway.DemandOptions) { o.KeepAlive = 10 * time.Millisecond })

	resp := r.open(context.Background(), http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200 at once", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	br := bufio.NewReader(resp.Body)
	for i := range 2 {
		if ev := readEvent(t, br); !strings.HasPrefix(ev, ": ") {
			t.Fatalf("event %d while loading = %q, want a keep-alive comment", i, ev)
		}
	}
	close(gate)

	sawChunk, sawDone := false, false
	for range 200 {
		ev := readEvent(t, br)
		if strings.HasPrefix(ev, "data: {") {
			sawChunk = true
		}
		if strings.Contains(ev, "data: [DONE]") {
			sawDone = true
			break
		}
	}
	if !sawDone || !sawChunk {
		t.Errorf("the stream ended without a chunk and [DONE]: chunk %v, done %v", sawChunk, sawDone)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("%d swaps, want 1", swaps)
	}
}

func TestAPlainRequestGetsTheRetryAnswerAfterTheWait(t *testing.T) {
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.change(func(f *fakeFleet) { f.gate = gate })
	f.freeAll()
	r, _ := demandRig(t, f, func(o *gateway.DemandOptions) { o.LoadWait = 30 * time.Millisecond })

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", resp.StatusCode)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "10" {
		t.Errorf("Retry-After = %q, want 10", ra)
	}
	if _, _, code := openAIError(t, body); code != "model_loading" {
		t.Errorf("code = %q, want model_loading", code)
	}

	resp, body = r.send(http.MethodPost, "/v1/messages", messagesBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("Anthropic status %d, want 503", resp.StatusCode)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "10" {
		t.Errorf("Anthropic Retry-After = %q, want 10", ra)
	}
	if _, typ := anthropicError(t, body); typ != "overloaded_error" {
		t.Errorf("type = %q, want overloaded_error", typ)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("%d swaps, want 1: the second request joins the load", swaps)
	}
}

func TestASwapWaitsForTheRequestsInFlight(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.engines[modelBeta.ID].Clock.Free()
	f.run(modelAlpha.ID, "inst-alpha")
	r, d := demandRig(t, f)

	alphaDone := make(chan int, 1)
	go func() {
		status, _, body, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("alpha-7b", true, 4))
		if !strings.Contains(body, "data: [DONE]") {
			status = -1
		}
		alphaDone <- status
	}()
	gatewaytest.Eventually(t, "the alpha request is in flight", func() bool { return d.InFlight("inst-alpha") == 1 })

	betaDone := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
		betaDone <- status
	}()
	gatewaytest.Eventually(t, "the beta request waits", func() bool { return gateway.Waiting(d) == 1 })
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Fatalf("while alpha is in flight: %d swaps, stopped %v; want none", swaps, stopped)
	}

	f.engines[modelAlpha.ID].Clock.Free()
	if status := <-alphaDone; status != http.StatusOK {
		t.Errorf("alpha stream: status %d, want 200 with [DONE]", status)
	}
	if status := <-betaDone; status != http.StatusOK {
		t.Errorf("beta request: status %d, want 200", status)
	}
	swaps, stopped := f.counts()
	if swaps != 1 || !slices.Equal(stopped, []string{"inst-alpha"}) {
		t.Errorf("swaps %d, stopped %v; want 1 swap and inst-alpha stopped", swaps, stopped)
	}
	if n := d.InFlight("inst-alpha"); n != 0 {
		t.Errorf("in flight for inst-alpha = %d, want 0", n)
	}
}

func TestASwapGivesUpWhenARequestStaysInFlight(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.engines[modelBeta.ID].Clock.Free()
	f.run(modelAlpha.ID, "inst-alpha")
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.DrainWait = 30 * time.Millisecond })

	alphaDone := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("alpha-7b", true, 4))
		alphaDone <- status
	}()
	gatewaytest.Eventually(t, "the alpha request is in flight", func() bool { return d.InFlight("inst-alpha") == 1 })

	status, _, body, err := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
	if err != nil {
		t.Fatalf("beta request: %v", err)
	}
	if status != http.StatusServiceUnavailable || !strings.Contains(body, `"code":"model_busy"`) {
		t.Errorf("beta request: status %d, body %s; want 503 model_busy", status, body)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("after the give-up: %d swaps, stopped %v; want none", swaps, stopped)
	}

	f.engines[modelAlpha.ID].Clock.Free()
	if status := <-alphaDone; status != http.StatusOK {
		t.Errorf("alpha stream: status %d, want 200", status)
	}
	status, _, _, err = postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
	if err != nil || status != http.StatusOK {
		t.Fatalf("beta request after the alpha stream ended: status %d, error %v; want 200", status, err)
	}
	if _, stopped := f.counts(); !slices.Equal(stopped, []string{"inst-alpha"}) {
		t.Errorf("stopped %v, want inst-alpha", stopped)
	}
}

func TestTheLoadedModelAndNoModelFieldWorkAsBefore(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, d := demandRig(t, f)

	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", `{"messages":[{"role":"user","content":"hi"}]}`); st.StatusCode != http.StatusOK {
		t.Errorf("no model field: status %d, want 200", st.StatusCode)
	}
	for _, name := range []string{"alpha-7b", "lib/alpha-7b"} {
		if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody(name, false, 4)); st.StatusCode != http.StatusOK {
			t.Errorf("model %s: status %d, want 200", name, st.StatusCode)
		}
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps for the loaded model, want none", swaps)
	}
	// The client has the whole reply before the handler of the gateway
	// returns and gives up its count.
	gatewaytest.Eventually(t, "no request is in flight after the requests", func() bool { return d.InFlight("inst-alpha") == 0 })

	f.change(func(f *fakeFleet) { f.running = nil })
	resp, body := r.send(http.MethodPost, "/v1/chat/completions", `{"messages":[{"role":"user","content":"hi"}]}`)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("nothing loaded: status %d, want 503", resp.StatusCode)
	}
	if _, _, code := openAIError(t, body); code != "no_model_running" {
		t.Errorf("code = %q, want no_model_running", code)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		t.Errorf("Retry-After = %q, want none", ra)
	}
}

func TestLoadOnDemandOff(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, _ := demandRig(t, f, func(o *gateway.DemandOptions) { o.Enabled = false })

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d, want 404 with load on demand off", resp.StatusCode)
	}
	if _, _, code := openAIError(t, body); code != "model_not_found" {
		t.Errorf("code = %q, want model_not_found", code)
	}
	_, list := r.send(http.MethodGet, "/v1/models", "")
	if !strings.Contains(list, `"id":"alpha-7b"`) || strings.Contains(list, `"id":"beta-3b"`) {
		t.Errorf("the model list = %s, want only alpha-7b", list)
	}

	f.change(func(f *fakeFleet) { f.running = nil })
	resp, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("nothing loaded: status %d, want 503", resp.StatusCode)
	}
	if _, _, code := openAIError(t, body); code != "no_model_running" {
		t.Errorf("code = %q, want no_model_running", code)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps, want none", swaps)
	}
}

// modelEntry is one entry of GET /v1/models.
type modelEntry struct {
	ID            string `json:"id"`
	Object        string `json:"object"`
	OwnedBy       string `json:"owned_by"`
	State         string `json:"state"`
	Engine        string `json:"engine"`
	Format        string `json:"format"`
	ContextLength int    `json:"context_length"`
}

// listModels reads GET /v1/models: the entries, and the raw entries of the
// answer.
func listModels(t *testing.T, r *rig) (string, []modelEntry, []map[string]any) {
	t.Helper()
	resp, body := r.send(http.MethodGet, "/v1/models", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/models: status %d", resp.StatusCode)
	}
	var list struct {
		Object string       `json:"object"`
		Data   []modelEntry `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decode the model list: %v", err)
	}
	if list.Object != "list" {
		t.Errorf("object = %q, want list", list.Object)
	}
	var raw struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode the raw model list: %v", err)
	}
	return body, list.Data, raw.Data
}

func TestTheModelListShowsEveryServableModel(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelTwinA, modelTwinB)
	f.run(modelAlpha.ID, "inst-alpha")
	r, _ := demandRig(t, f)

	_, got, raw := listModels(t, r)
	want := []modelEntry{
		{ID: "alpha-7b", Object: "model", OwnedBy: "spork", State: "loaded", Engine: "fake", Format: "fake", ContextLength: 4096},
		{ID: "beta-3b", Object: "model", OwnedBy: "spork", State: "not_loaded", Engine: "fake", Format: "fake", ContextLength: 8192},
		{ID: "lib/same-a", Object: "model", OwnedBy: "spork", State: "not_loaded", Engine: "fake", Format: "gguf"},
		{ID: "lib/same-b", Object: "model", OwnedBy: "spork", State: "not_loaded", Engine: "fake", Format: "gguf"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("model list = %+v, want %+v", got, want)
	}
	for _, entry := range raw {
		id, _ := entry["id"].(string)
		if (id == "lib/same-a" || id == "lib/same-b") && hasKey(entry, "context_length") {
			t.Errorf("entry %s holds context_length, want it left out", id)
		}
	}

	f.change(func(f *fakeFleet) { f.models = []gateway.Model{modelBeta} })
	_, got, _ = listModels(t, r)
	want = []modelEntry{
		{ID: "alpha-7b", Object: "model", OwnedBy: "spork", State: "loaded"},
		{ID: "beta-3b", Object: "model", OwnedBy: "spork", State: "not_loaded", Engine: "fake", Format: "fake", ContextLength: 8192},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("model list after the library changed = %+v, want %+v", got, want)
	}
	for id, e := range f.engines {
		if n := len(e.Requests()); n != 0 {
			t.Errorf("engine of %s saw %d requests while the list was read", id, n)
		}
	}
}

// hasKey reports whether a decoded object holds the key.
func hasKey(obj map[string]any, key string) bool {
	_, ok := obj[key]
	return ok
}

func TestASharedServedNameNeedsTheModelID(t *testing.T) {
	f := newFakeFleet(t, modelTwinA, modelTwinB)
	f.freeAll()
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("same", false, 4))
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("the shared name: status %d, want 409", resp.StatusCode)
	}
	if _, _, code := openAIError(t, body); code != "model_ambiguous" {
		t.Errorf("code = %q, want model_ambiguous", code)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		t.Errorf("Retry-After = %q, want none", ra)
	}

	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("lib/same-b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("by model ID: status %d, want 200", st.StatusCode)
	}
	if n := len(f.engines[modelTwinB.ID].Requests()); n != 1 {
		t.Errorf("twin B engine saw %d requests, want 1", n)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("same", false, 4)); st.StatusCode != http.StatusOK {
		t.Errorf("the loaded model by its served name: status %d, want 200", st.StatusCode)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("%d swaps, want 1", swaps)
	}
}

func TestAFailedLoadAnswersInTheShapeOfTheAPI(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.change(func(f *fakeFleet) { f.swapErr = errors.New("the pretend fleet refuses") })
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", resp.StatusCode)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "10" {
		t.Errorf("Retry-After = %q, want 10", ra)
	}
	if _, _, code := openAIError(t, body); code != "model_load_failed" {
		t.Errorf("code = %q, want model_load_failed", code)
	}
	if strings.Contains(body, "pretend fleet refuses") {
		t.Errorf("the answer holds the cause: %s", body)
	}

	resp, body = r.send(http.MethodPost, "/v1/messages", messagesBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("Anthropic status %d, want 503", resp.StatusCode)
	}
	if _, typ := anthropicError(t, body); typ != "overloaded_error" {
		t.Errorf("type = %q, want overloaded_error", typ)
	}

	stream := r.open(context.Background(), http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
	streamBody, err := io.ReadAll(stream.Body)
	stream.Body.Close()
	if err != nil || stream.StatusCode != http.StatusOK {
		t.Fatalf("stream: status %d, error %v; want 200", stream.StatusCode, err)
	}
	if !strings.Contains(string(streamBody), ": spork is loading the model") {
		t.Errorf("the stream has no keep-alive comment: %s", streamBody)
	}
	if !strings.Contains(string(streamBody), `data: {"error":`) || !strings.Contains(string(streamBody), "model_load_failed") {
		t.Errorf("the stream does not end with the error event: %s", streamBody)
	}

	anth := r.open(context.Background(), http.MethodPost, "/v1/messages", messagesBody("beta-3b", true, 4))
	anthBody, err := io.ReadAll(anth.Body)
	anth.Body.Close()
	if err != nil {
		t.Fatalf("read the Anthropic stream: %v", err)
	}
	if !strings.Contains(string(anthBody), "event: error\ndata: {\"type\":\"error\"") {
		t.Errorf("the Anthropic stream does not end with an error event: %s", anthBody)
	}
	if strings.Contains(string(streamBody)+string(anthBody), "pretend fleet refuses") {
		t.Error("a stream answer holds the cause")
	}
}

// failedAt is the time of the failed loads of the tests.
var failedAt = time.Date(2031, time.March, 4, 5, 6, 7, 0, time.UTC)

// refusedLoad is the failure of a load whose engine cannot run the model.
func refusedLoad(marked bool) *gateway.LoadFailure {
	return &gateway.LoadFailure{
		Class: "refused_setting", Code: "engine_exited",
		Reason: "The engine refused the model or its launch settings, so the same load fails again.",
		At:     failedAt, Marked: marked,
	}
}

// failureFieldsOf decodes the fields of a failed load from an error body of
// either shape.
func failureFieldsOf(t *testing.T, body string) (class, code, at string) {
	t.Helper()
	var shape struct {
		Error struct {
			FailureClass string `json:"failure_class"`
			FailureCode  string `json:"failure_code"`
			FailedAt     string `json:"failed_at"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &shape); err != nil {
		t.Fatalf("decode the error body %q: %v", body, err)
	}
	return shape.Error.FailureClass, shape.Error.FailureCode, shape.Error.FailedAt
}

func TestAFailedLoadNamesTheFailureClass(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.change(func(f *fakeFleet) { f.readyErr = refusedLoad(false) })
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", resp.StatusCode)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "10" {
		t.Errorf("Retry-After = %q, want 10", ra)
	}
	message, _, code := openAIError(t, body)
	if code != "model_load_failed" {
		t.Errorf("code = %q, want model_load_failed", code)
	}
	if !strings.Contains(message, "refused_setting") || !strings.Contains(message, "the same load fails again") {
		t.Errorf("message = %q, want the failure class and the reason", message)
	}
	if class, fcode, at := failureFieldsOf(t, body); class != "refused_setting" || fcode != "engine_exited" || at != "2031-03-04T05:06:07Z" {
		t.Errorf("failure fields = %q, %q, %q; want refused_setting, engine_exited and the time", class, fcode, at)
	}

	resp, body = r.send(http.MethodPost, "/v1/messages", messagesBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("Anthropic status %d, want 503", resp.StatusCode)
	}
	if message, _ := anthropicError(t, body); !strings.Contains(message, "refused_setting") {
		t.Errorf("Anthropic message = %q, want the failure class", message)
	}
	if class, _, _ := failureFieldsOf(t, body); class != "refused_setting" {
		t.Errorf("Anthropic failure_class = %q, want refused_setting", class)
	}

	stream := r.open(context.Background(), http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
	streamBody, err := io.ReadAll(stream.Body)
	stream.Body.Close()
	if err != nil {
		t.Fatalf("read the stream: %v", err)
	}
	if !strings.Contains(string(streamBody), `"failure_class":"refused_setting"`) {
		t.Errorf("the stream does not end with the failure class: %s", streamBody)
	}
}

func TestAMarkedModelIsAnsweredAtOnceWithoutASwap(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.checkErr = refusedLoad(true) })
	r, d := demandRig(t, f)

	for _, stream := range []bool{false, true} {
		resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", stream, 4))
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("stream %v: status %d, want 503", stream, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("stream %v: Content-Type = %q, want application/json: nothing waits", stream, ct)
		}
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			t.Errorf("stream %v: Retry-After = %q, want none for a load that is not tried", stream, ra)
		}
		message, _, code := openAIError(t, body)
		if code != "model_load_failed" {
			t.Errorf("stream %v: code = %q, want model_load_failed", stream, code)
		}
		for _, part := range []string{"2031-03-04T05:06:07Z", "refused_setting", "Load the model in the Spork workbench to try again."} {
			if !strings.Contains(message, part) {
				t.Errorf("stream %v: message = %q, want it to hold %q", stream, message, part)
			}
		}
		if class, fcode, at := failureFieldsOf(t, body); class != "refused_setting" || fcode != "engine_exited" || at == "" {
			t.Errorf("stream %v: failure fields = %q, %q, %q", stream, class, fcode, at)
		}
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
	if n := gateway.Waiting(d); n != 0 {
		t.Errorf("%d requests wait for a load, want none", n)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); st.StatusCode != http.StatusOK {
		t.Errorf("the loaded model: status %d, want 200", st.StatusCode)
	}
}

// TestAMarkedMemoryFailureSaysWhenTheNextTryIs: a refusal of a load that ran
// out of memory states the time of the next try, in the header and in the
// message, in both shapes of the API.
func TestAMarkedMemoryFailureSaysWhenTheNextTryIs(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) {
		f.checkErr = &gateway.LoadFailure{
			Class: "out_of_memory", Code: "engine_exited",
			Reason: "The engine ran out of memory while it loaded the model.",
			At:     failedAt, Marked: true, RetryAfter: 241500 * time.Millisecond,
		}
	})
	r, d := demandRig(t, f)

	cases := []struct {
		name, path, body string
	}{
		{"chat", "/v1/chat/completions", chatBody("beta-3b", false, 4)},
		{"chat stream", "/v1/chat/completions", chatBody("beta-3b", true, 4)},
		{"messages", "/v1/messages", messagesBody("beta-3b", false, 4)},
	}
	for _, tt := range cases {
		resp, body := r.send(http.MethodPost, tt.path, tt.body)
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s: status %d, want 503", tt.name, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s: Content-Type = %q, want application/json", tt.name, ct)
		}
		if ra := resp.Header.Get("Retry-After"); ra != "242" {
			t.Errorf("%s: Retry-After = %q, want 242: 241.5 s rounded up", tt.name, ra)
		}
		if !strings.Contains(body, `"code":"model_load_failed"`) {
			t.Errorf("%s: body = %s, want code model_load_failed", tt.name, body)
		}
		if !strings.Contains(body, "possible in 242 s") {
			t.Errorf("%s: body = %s, want the time of the next try", tt.name, body)
		}
		if strings.Contains(body, "until the model files") {
			t.Errorf("%s: body = %s, want no sentence about the files for a memory failure", tt.name, body)
		}
		if class, fcode, at := failureFieldsOf(t, body); class != "out_of_memory" || fcode != "engine_exited" || at == "" {
			t.Errorf("%s: failure fields = %q, %q, %q", tt.name, class, fcode, at)
		}
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
	if n := gateway.Waiting(d); n != 0 {
		t.Errorf("%d requests wait for a load, want none", n)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); st.StatusCode != http.StatusOK {
		t.Errorf("the loaded model: status %d, want 200", st.StatusCode)
	}

	// The edges of the header: a part of a second rounds up, and the longest
	// wait is 300 seconds.
	edges := []struct {
		left time.Duration
		want string
	}{
		{500 * time.Millisecond, "1"},
		{300 * time.Second, "300"},
	}
	for _, e := range edges {
		f.change(func(f *fakeFleet) {
			f.checkErr = &gateway.LoadFailure{
				Class: "out_of_memory", Code: "engine_exited", At: failedAt, Marked: true, RetryAfter: e.left,
			}
		})
		resp, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
		if ra := resp.Header.Get("Retry-After"); ra != e.want {
			t.Errorf("Retry-After with %v left = %q, want %q", e.left, ra, e.want)
		}
	}
}

// modelOsprey is a model whose engine copy does not know its architecture.
var modelOsprey = gateway.Model{ID: "lib/osprey-2b", Name: "osprey-2b", Engine: "fake", Format: "gguf", Unsupported: true}

// unsupportedLoad is the failure of a load whose engine copy does not know the
// architecture of the model. It is marked: nothing was started or stopped.
func unsupportedLoad() *gateway.LoadFailure {
	return &gateway.LoadFailure{
		Class: "model_not_supported", Code: "model_not_supported",
		Reason: "The installed engine does not know the architecture of this model.",
		Marked: true,
	}
}

func TestListLeavesOutAnUnsupportedModelUntilItLoads(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelOsprey)
	f.freeAll()
	r, _ := demandRig(t, f)

	_, got, _ := listModels(t, r)
	for _, e := range got {
		if e.ID == modelOsprey.Name {
			t.Fatalf("the model list holds the unsupported model: %+v", got)
		}
	}
	if len(got) != 2 {
		t.Errorf("the model list = %+v, want the two supported models", got)
	}

	f.run(modelOsprey.ID, "inst-osprey")
	_, got, _ = listModels(t, r)
	var loaded []modelEntry
	for _, e := range got {
		if e.ID == modelOsprey.Name {
			loaded = append(loaded, e)
		}
	}
	if len(loaded) != 1 || loaded[0].State != "loaded" {
		t.Errorf("with the unsupported model loaded, the list = %+v, want it as loaded", got)
	}
}

func TestUnsupportedModelAnswersAsAFailedLoadWithoutASwap(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelOsprey)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.checkErr = unsupportedLoad() })
	r, d := demandRig(t, f)

	for _, stream := range []bool{false, true} {
		resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("osprey-2b", stream, 4))
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("stream %v: status %d, want 503: %s", stream, resp.StatusCode, body)
		}
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			t.Errorf("stream %v: Retry-After = %q, want none: a retry does not change the answer", stream, ra)
		}
		message, _, code := openAIError(t, body)
		if code != "model_load_failed" {
			t.Errorf("stream %v: code = %q, want model_load_failed", stream, code)
		}
		for _, part := range []string{"Spork cannot load the model in the model field.", "The installed engine does not know the architecture of this model.", "Update the engine in the Spork workbench"} {
			if !strings.Contains(message, part) {
				t.Errorf("stream %v: message = %q, want it to hold %q", stream, message, part)
			}
		}
		if class, _, _ := failureFieldsOf(t, body); class != "model_not_supported" {
			t.Errorf("stream %v: failure class = %q, want model_not_supported", stream, class)
		}
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
	if n := gateway.Waiting(d); n != 0 {
		t.Errorf("%d requests wait for a load, want none", n)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); st.StatusCode != http.StatusOK {
		t.Errorf("the loaded model: status %d, want 200", st.StatusCode)
	}
}

// closeOnce returns a function that closes ch once. The test registers it in
// its cleanup, so a failed assertion cannot leave a goroutine blocked on ch.
func closeOnce(t *testing.T, ch chan struct{}) func() {
	t.Helper()
	var once sync.Once
	release := func() { once.Do(func() { close(ch) }) }
	t.Cleanup(release)
	return release
}

// receive returns the next value of ch, and fails the test after 10 s.
func receive[T any](t *testing.T, ch chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: nothing arrived within 10 s", what)
		panic("unreachable")
	}
}

// errPinRefused is the failure of a fleet that refuses a load for the pin of the
// running model. The daemon gives the gateway this failure, marked, with the
// class model_pinned.
var errPinRefused = &gateway.LoadFailure{Class: "model_pinned", Code: "model_pinned", Marked: true}

// pinnedMessage is the message of a refusal for a pin. It names no model.
const pinnedMessage = "The loaded model is pinned, so Spork does not unload it to load the model in the model field. " +
	"Unpin or unload the loaded model on the Models page, then send the request again."

// drainPoll is the poll of the tests that watch a drain. No other time of
// demandRig has this value, so a sleep of drainPoll is a wait of a swap.
const drainPoll = time.Millisecond

// drainClock tells a test that a swap drains, and holds the drain until the
// test releases it. The first sleep of drainPoll comes after the instance is
// marked as retiring.
type drainClock struct {
	once     sync.Once
	entered  chan struct{}
	released chan struct{}
}

// newDrainClock returns a drain clock and the function that releases its
// drain. The release is also a cleanup of the test.
func newDrainClock(t *testing.T) (*drainClock, func()) {
	t.Helper()
	c := &drainClock{entered: make(chan struct{}), released: make(chan struct{})}
	return c, closeOnce(t, c.released)
}

func (c *drainClock) Now() time.Time { return time.Now() }

// Sleep closes entered at the first drain poll and holds that poll until the
// drain is released. After the release, every sleep is a real wait of d, so
// a drain loop that still polls does not spin.
func (c *drainClock) Sleep(ctx context.Context, d time.Duration) error {
	if d == drainPoll {
		c.once.Do(func() { close(c.entered) })
		select {
		case <-c.released:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// gotAnswer is the answer of a request that a goroutine sent.
type gotAnswer struct {
	status int
	header http.Header
	body   string
}

// postAsync sends a POST with the key in a goroutine and returns the channel
// of the answer. An empty key sends no key.
func postAsync(t *testing.T, url, key, body string) chan gotAnswer {
	t.Helper()
	done := make(chan gotAnswer, 1)
	go func() {
		var status int
		var header http.Header
		var text string
		var err error
		if key == "" {
			status, header, text, err = postJSON(context.Background(), url, body)
		} else {
			status, header, text, err = postWithKey(context.Background(), url, key, body)
		}
		if err != nil {
			status = -1
		}
		done <- gotAnswer{status, header, text}
	}()
	return done
}

// TestAPinnedModelTakesRequestsWhileALoadIsRefused: the pin refuses a load
// before the wait, so the running model keeps taking requests and does not
// drain.
func TestAPinnedModelTakesRequestsWhileALoadIsRefused(t *testing.T) {
	prepEntered := make(chan struct{})
	prepRelease := make(chan struct{})
	enterPrep := closeOnce(t, prepEntered)
	unblockPrep := closeOnce(t, prepRelease)
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.engines[modelBeta.ID].Clock.Free()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) {
		f.prepareErr = errPinRefused
		f.onPrepare = func() {
			enterPrep()
			<-prepRelease
		}
	})
	clk, releaseDrain := newDrainClock(t)
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) {
		o.Clock = clk
		o.Poll = drainPoll
		o.DrainWait = time.Hour
	})
	t.Cleanup(releaseDrain)
	alphaURL := r.base + "/v1/chat/completions"

	alphaStream := postAsync(t, alphaURL, "", chatBody("alpha-7b", true, 4))
	gatewaytest.Eventually(t, "the alpha stream is in flight", func() bool { return d.InFlight("inst-alpha") == 1 })

	betaDone := postAsync(t, alphaURL, "", chatBody("beta-3b", false, 4))
	receive(t, prepEntered, "the load is being prepared")

	alphaPlain := postAsync(t, alphaURL, "", chatBody("alpha-7b", false, 4))
	gatewaytest.Eventually(t, "the alpha request is admitted during the preparation", func() bool {
		return d.InFlight("inst-alpha") == 2
	})

	unblockPrep()
	beta := receive(t, betaDone, "the answer of the refused load")
	if beta.status != http.StatusServiceUnavailable {
		t.Errorf("beta: status %d, want 503: %s", beta.status, beta.body)
	}
	if _, _, code := openAIError(t, beta.body); code != "model_load_failed" {
		t.Errorf("beta: code = %q, want model_load_failed", code)
	}
	if ra := beta.header.Get("Retry-After"); ra != "" {
		t.Errorf("beta: Retry-After = %q, want none: a pin does not end by itself", ra)
	}

	alphaLast := postAsync(t, alphaURL, "", chatBody("alpha-7b", false, 4))
	gatewaytest.Eventually(t, "the alpha request is admitted after the refusal", func() bool {
		return d.InFlight("inst-alpha") == 3
	})
	select {
	case <-clk.entered:
		t.Fatal("a swap drained the running model for a load that the pin refused")
	default:
	}

	f.engines[modelAlpha.ID].Clock.Free()
	for name, done := range map[string]chan gotAnswer{"alpha stream": alphaStream, "alpha plain": alphaPlain, "alpha last": alphaLast} {
		if got := receive(t, done, name); got.status != http.StatusOK {
			t.Errorf("%s: status %d, want 200: %s", name, got.status, got.body)
		}
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
	if n := f.prepared(); n != 1 {
		t.Errorf("%d prepares, want 1: only the beta load", n)
	}
}

// TestThePinRefusalIsTheSameBeforeAndAfterTheDrain: the pin refusal answers
// the same whether the fleet refuses it in the preparation or in the swap.
func TestThePinRefusalIsTheSameBeforeAndAfterTheDrain(t *testing.T) {
	cases := []struct {
		name string
		set  func(f *fakeFleet)
	}{
		{"the preparation", func(f *fakeFleet) { f.prepareErr = errPinRefused }},
		{"the swap", func(f *fakeFleet) { f.swapErr = errPinRefused }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.engines[modelAlpha.ID].Clock.Free()
			f.engines[modelBeta.ID].Clock.Free()
			f.run(modelAlpha.ID, "inst-alpha")
			f.change(tc.set)
			r, _ := demandRig(t, f)

			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("plain: status %d, want 503: %s", resp.StatusCode, body)
			}
			if _, _, code := openAIError(t, body); code != "model_load_failed" {
				t.Errorf("plain: code = %q, want model_load_failed", code)
			}
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				t.Errorf("plain: Retry-After = %q, want none", ra)
			}
			if class, code, at := failureFieldsOf(t, body); class != "model_pinned" || code != "model_pinned" || at != "" {
				t.Errorf("plain: failure fields = %q, %q, failed_at %q; want model_pinned, model_pinned and none", class, code, at)
			}
			if msg, _, _ := openAIError(t, body); msg != pinnedMessage {
				t.Errorf("plain: the message is %q, want %q", msg, pinnedMessage)
			}
			if strings.Contains(body, "alpha-7b") {
				t.Errorf("plain: the answer names the pinned model: %s", body)
			}

			resp, body = r.send(http.MethodPost, "/v1/messages", messagesBody("beta-3b", false, 4))
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("Anthropic: status %d, want 503: %s", resp.StatusCode, body)
			}
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				t.Errorf("Anthropic: Retry-After = %q, want none", ra)
			}
			if msg, _ := anthropicError(t, body); msg != pinnedMessage {
				t.Errorf("Anthropic: the message is %q, want %q", msg, pinnedMessage)
			}
			if class, code, at := failureFieldsOf(t, body); class != "model_pinned" || code != "model_pinned" || at != "" {
				t.Errorf("Anthropic: failure fields = %q, %q, failed_at %q; want model_pinned, model_pinned and none", class, code, at)
			}

			resp, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
			if resp.StatusCode != http.StatusOK {
				t.Errorf("stream: status %d, want 200 with the error as an event: %s", resp.StatusCode, body)
			}
			if !strings.Contains(body, `"model_load_failed"`) || !strings.Contains(body, pinnedMessage) ||
				!strings.Contains(body, `"failure_class":"model_pinned"`) {
				t.Errorf("stream: the body does not hold the refusal: %s", body)
			}

			anth := r.open(context.Background(), http.MethodPost, "/v1/messages", messagesBody("beta-3b", true, 4))
			anthBody, err := io.ReadAll(anth.Body)
			anth.Body.Close()
			if err != nil {
				t.Fatalf("read the Anthropic stream: %v", err)
			}
			for _, want := range []string{
				"event: error\ndata: {\"type\":\"error\"",
				pinnedMessage,
				`"code":"model_load_failed"`,
				`"failure_class":"model_pinned"`,
				`"failure_code":"model_pinned"`,
			} {
				if !strings.Contains(string(anthBody), want) {
					t.Errorf("Anthropic stream: the body lacks %q: %s", want, anthBody)
				}
			}
			if strings.Contains(string(anthBody), `"failed_at"`) {
				t.Errorf("Anthropic stream: the refusal has a failed_at: %s", anthBody)
			}

			if resp, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); resp.StatusCode != http.StatusOK {
				t.Errorf("the running model: status %d, want 200", resp.StatusCode)
			}
		})
	}
}

// errUnconfirmedStop is the refusal of a load while the end of an earlier
// engine is not confirmed. It is marked, and it has no time.
var errUnconfirmedStop = &gateway.LoadFailure{Class: "stop_unconfirmed", Code: "stop_failed", Marked: true}

// unconfirmedMessage is the message of that refusal. It names no model.
const unconfirmedMessage = "Spork could not confirm that the engine of an earlier model has ended, so it loads no model now. " +
	"On the machine that runs Spork, spork ps shows the model whose unload is not confirmed. " +
	"Unload that model with spork unload MODEL, then send the request again."

// TestAnUnconfirmedStopRefusesALoadAtOnce: while the end of an earlier engine is
// not confirmed, a load on demand gets the true reason at once, and no
// Retry-After. The answer is the same for the plain request, the stream, the
// OpenAI shape and the Anthropic shape. The busy answer of before is gone.
func TestAnUnconfirmedStopRefusesALoadAtOnce(t *testing.T) {
	cases := []struct {
		name string
		set  func(f *fakeFleet)
		// stream is the status of a stream: the check answers before the head
		// of the stream is sent, and the swap after it.
		stream int
	}{
		{"the check", func(f *fakeFleet) { f.checkErr = errUnconfirmedStop }, http.StatusServiceUnavailable},
		{"the swap", func(f *fakeFleet) { f.swapErr = errUnconfirmedStop }, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.engines[modelAlpha.ID].Clock.Free()
			f.engines[modelBeta.ID].Clock.Free()
			f.run(modelAlpha.ID, "inst-alpha")
			f.change(tc.set)
			r, _ := demandRig(t, f)

			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("plain: status %d, want 503: %s", resp.StatusCode, body)
			}
			if _, _, code := openAIError(t, body); code != "model_load_failed" {
				t.Errorf("plain: code = %q, want model_load_failed", code)
			}
			if strings.Contains(body, `"model_busy"`) {
				t.Errorf("plain: the answer is model_busy: %s", body)
			}
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				t.Errorf("plain: Retry-After = %q, want none", ra)
			}
			if class, code, at := failureFieldsOf(t, body); class != "stop_unconfirmed" || code != "stop_failed" || at != "" {
				t.Errorf("plain: failure fields = %q, %q, failed_at %q; want stop_unconfirmed, stop_failed and none", class, code, at)
			}
			if msg, _, _ := openAIError(t, body); msg != unconfirmedMessage {
				t.Errorf("plain: the message is %q, want %q", msg, unconfirmedMessage)
			}
			if strings.Contains(body, "alpha-7b") {
				t.Errorf("plain: the answer names the model of the stuck engine: %s", body)
			}

			resp, body = r.send(http.MethodPost, "/v1/messages", messagesBody("beta-3b", false, 4))
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("Anthropic: status %d, want 503: %s", resp.StatusCode, body)
			}
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				t.Errorf("Anthropic: Retry-After = %q, want none", ra)
			}
			if msg, _ := anthropicError(t, body); msg != unconfirmedMessage {
				t.Errorf("Anthropic: the message is %q, want %q", msg, unconfirmedMessage)
			}

			resp, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
			if resp.StatusCode != tc.stream {
				t.Errorf("stream: status %d, want %d: %s", resp.StatusCode, tc.stream, body)
			}
			if !strings.Contains(body, `"model_load_failed"`) || !strings.Contains(body, unconfirmedMessage) ||
				!strings.Contains(body, `"failure_class":"stop_unconfirmed"`) {
				t.Errorf("stream: the body does not hold the refusal: %s", body)
			}
			if strings.Contains(body, `"model_busy"`) {
				t.Errorf("stream: the answer is model_busy: %s", body)
			}

			anth := r.open(context.Background(), http.MethodPost, "/v1/messages", messagesBody("beta-3b", true, 4))
			anthBody, err := io.ReadAll(anth.Body)
			anth.Body.Close()
			if err != nil {
				t.Fatalf("read the Anthropic stream: %v", err)
			}
			if anth.StatusCode != tc.stream {
				t.Errorf("Anthropic stream: status %d, want %d: %s", anth.StatusCode, tc.stream, anthBody)
			}
			want := []string{unconfirmedMessage, `"code":"model_load_failed"`,
				`"failure_class":"stop_unconfirmed"`, `"failure_code":"stop_failed"`}
			if tc.stream == http.StatusOK {
				want = append(want, "event: error\ndata: {\"type\":\"error\"")
			}
			for _, w := range want {
				if !strings.Contains(string(anthBody), w) {
					t.Errorf("Anthropic stream: the body lacks %q: %s", w, anthBody)
				}
			}
			if strings.Contains(string(anthBody), `"failed_at"`) {
				t.Errorf("Anthropic stream: the refusal has a failed_at: %s", anthBody)
			}
		})
	}
}

// TestUnpinningThenTheSameRequestLoads: a refusal for a pin remembers nothing.
// Once the pin is gone, the same request loads the model.
func TestUnpinningThenTheSameRequestLoads(t *testing.T) {
	cases := []struct {
		name   string
		refuse func(f *fakeFleet)
		unpin  func(f *fakeFleet)
	}{
		{"the preparation", func(f *fakeFleet) { f.prepareErr = errPinRefused }, func(f *fakeFleet) { f.prepareErr = nil }},
		{"the swap", func(f *fakeFleet) { f.swapErr = errPinRefused }, func(f *fakeFleet) { f.swapErr = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.engines[modelAlpha.ID].Clock.Free()
			f.engines[modelBeta.ID].Clock.Free()
			f.run(modelAlpha.ID, "inst-alpha")
			f.change(tc.refuse)
			r, _ := demandRig(t, f)

			if resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4)); resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("refused: status %d, want 503: %s", resp.StatusCode, body)
			}
			f.change(tc.unpin)

			if resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4)); resp.StatusCode != http.StatusOK {
				t.Fatalf("after the unpin: status %d, want 200: %s", resp.StatusCode, body)
			}
			if n := len(f.engines[modelBeta.ID].Requests()); n != 1 {
				t.Errorf("beta engine saw %d requests, want 1: the load ran", n)
			}
		})
	}
}

// TestARefusedPinIsLoggedAsARefusal: a refusal for a pin logs its own line at
// the level info, and no line that a load failed.
func TestARefusedPinIsLoggedAsARefusal(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.engines[modelAlpha.ID].Clock.Free()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.prepareErr = errPinRefused })
	var logs logBuffer
	r, _ := demandRig(t, f, func(o *gateway.DemandOptions) {
		o.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	})

	if resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4)); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503: %s", resp.StatusCode, body)
	}
	got := logs.String()
	if !strings.Contains(got, "a load on demand was refused: the loaded model is pinned") {
		t.Errorf("the log lacks the line of the refusal: %s", got)
	}
	if strings.Contains(got, "a load on demand failed") {
		t.Errorf("the log says that a load failed: %s", got)
	}
}

// errWontFit is the refusal of a load whose model will not fit. It is marked,
// and it has no time: no load ran.
var errWontFit = &gateway.LoadFailure{
	Class: "model_wont_fit", Code: "model_wont_fit",
	Reason: "The GPU memory is too small for this load. Choose a smaller model.",
	Marked: true,
}

// wontFitMessage is the message of that refusal. It names no model.
const wontFitMessage = "With its launch settings, the model in the model field does not fit on the machine that runs Spork, " +
	"so Spork did not unload the loaded model. The GPU memory is too small for this load. Choose a smaller model."

// TestAModelThatWillNotFitIsRefusedAndTheLoadedModelStays: the refusal of the
// fit is the same from the preparation and from the swap, in both API shapes
// and in a stream. It logs a refusal and no failed load, and the loaded model
// answers after it.
func TestAModelThatWillNotFitIsRefusedAndTheLoadedModelStays(t *testing.T) {
	cases := []struct {
		name string
		set  func(f *fakeFleet)
	}{
		{"the preparation", func(f *fakeFleet) { f.prepareErr = errWontFit }},
		{"the swap", func(f *fakeFleet) { f.swapErr = errWontFit }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.freeAll()
			f.run(modelAlpha.ID, "inst-alpha")
			f.change(tc.set)
			var logs logBuffer
			r, _ := demandRig(t, f, func(o *gateway.DemandOptions) {
				o.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			})

			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("plain: status %d, want 503: %s", resp.StatusCode, body)
			}
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				t.Errorf("plain: Retry-After = %q, want none: a retry does not change the answer", ra)
			}
			if msg, _, code := openAIError(t, body); code != "model_load_failed" || msg != wontFitMessage {
				t.Errorf("plain: code %q and message %q, want model_load_failed and %q", code, msg, wontFitMessage)
			}
			if class, code, at := failureFieldsOf(t, body); class != "model_wont_fit" || code != "model_wont_fit" || at != "" {
				t.Errorf("plain: failure fields = %q, %q, failed_at %q; want model_wont_fit, model_wont_fit and none", class, code, at)
			}

			resp, body = r.send(http.MethodPost, "/v1/messages", messagesBody("beta-3b", false, 4))
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("Anthropic: status %d, want 503: %s", resp.StatusCode, body)
			}
			if msg, _ := anthropicError(t, body); msg != wontFitMessage {
				t.Errorf("Anthropic: message = %q, want %q", msg, wontFitMessage)
			}

			resp, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
			if resp.StatusCode != http.StatusOK || !strings.Contains(body, wontFitMessage) ||
				!strings.Contains(body, `"failure_class":"model_wont_fit"`) {
				t.Errorf("stream: status %d, want 200 with the refusal as an event: %s", resp.StatusCode, body)
			}

			if _, stopped := f.counts(); len(stopped) != 0 {
				t.Errorf("stopped %v, want none", stopped)
			}
			if resp, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); resp.StatusCode != http.StatusOK {
				t.Errorf("the loaded model: status %d, want 200", resp.StatusCode)
			}
			got := logs.String()
			if !strings.Contains(got, "a load on demand was refused: the model does not fit") || strings.Contains(got, "a load on demand failed") {
				t.Errorf("the log must hold the refusal and no failed load: %s", got)
			}
		})
	}
}

// TestAModelThatWillNotFitDrainsNothing: the refusal comes while the loaded
// model still answers a request, so the swap waited for no reply.
func TestAModelThatWillNotFitDrainsNothing(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.prepareErr = errWontFit })
	clk, releaseDrain := newDrainClock(t)
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) {
		o.Clock = clk
		o.Poll = drainPoll
		o.DrainWait = time.Hour
	})
	t.Cleanup(releaseDrain)
	url := r.base + "/v1/chat/completions"

	alpha := postAsync(t, url, "", chatBody("alpha-7b", false, 4))
	gatewaytest.Eventually(t, "the request of the loaded model is in flight", func() bool { return d.InFlight("inst-alpha") == 1 })
	beta := receive(t, postAsync(t, url, "", chatBody("beta-3b", false, 4)), "the answer of the refused load")
	if beta.status != http.StatusServiceUnavailable || !strings.Contains(beta.body, wontFitMessage) {
		t.Errorf("status %d, want 503 with the refusal: %s", beta.status, beta.body)
	}
	select {
	case <-clk.entered:
		t.Error("the swap drained the loaded model for a load that the fit refuses")
	default:
	}
	f.freeAll()
	if got := receive(t, alpha, "the reply of the loaded model"); got.status != http.StatusOK {
		t.Errorf("the loaded model: status %d, want 200: %s", got.status, got.body)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
}

// A load that the fleet refuses before the drain drains nothing. The running
// model is modelOther, of an engine that does not load on demand, so a request
// for it is answered while a load of modelOsprey waits.

func TestARefusedLoadDrainsNothing(t *testing.T) {
	f := newFakeFleet(t, modelOther, modelOsprey)
	f.run(modelOther.ID, "inst-other")
	f.change(func(f *fakeFleet) { f.prepareErr = unsupportedLoad() })
	clock := f.engines[modelOther.ID].Clock
	t.Cleanup(clock.Free)
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.DrainWait = 100 * time.Millisecond })

	streamDone := make(chan int, 1)
	go func() {
		status, _, body, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("other-9b", true, 4))
		if !strings.Contains(body, "data: [DONE]") {
			status = -1
		}
		streamDone <- status
	}()
	gatewaytest.Eventually(t, "the stream is in flight", func() bool { return d.InFlight("inst-other") == 1 })

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("osprey-2b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503: %s", resp.StatusCode, body)
	}
	if _, _, code := openAIError(t, body); code != "model_load_failed" {
		t.Errorf("code = %q, want model_load_failed", code)
	}
	if class, _, _ := failureFieldsOf(t, body); class != "model_not_supported" {
		t.Errorf("failure class = %q, want model_not_supported", class)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
	if n := d.InFlight("inst-other"); n != 1 {
		t.Errorf("in flight for inst-other = %d, want 1: the stream still runs", n)
	}

	clock.Free()
	if status := receive(t, streamDone, "the stream of the running model"); status != http.StatusOK {
		t.Errorf("stream: status %d, want 200 with [DONE]", status)
	}
}

func TestTheRunningModelAnswersWhileALoadIsPrepared(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	enter := closeOnce(t, entered)
	unblock := closeOnce(t, release)
	f := newFakeFleet(t, modelOther, modelOsprey)
	f.engines[modelOther.ID].Clock.Free()
	f.run(modelOther.ID, "inst-other")
	f.change(func(f *fakeFleet) {
		f.prepareErr = unsupportedLoad()
		f.onPrepare = func() {
			enter()
			<-release
		}
	})
	r, _ := demandRig(t, f)

	type answer struct {
		status int
		body   string
	}
	loadAnswer := make(chan answer, 1)
	go func() {
		status, _, body, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("osprey-2b", false, 4))
		loadAnswer <- answer{status, body}
	}()
	receive(t, entered, "the load is being prepared")

	if status, body := answerWithin(t, r, "other-9b"); status != http.StatusOK {
		t.Errorf("the running model: status %d, want 200 while the load is prepared: %s", status, body)
	}

	unblock()
	got := receive(t, loadAnswer, "the answer of the refused load")
	if got.status != http.StatusServiceUnavailable || !strings.Contains(got.body, `"code":"model_load_failed"`) {
		t.Errorf("refused load: status %d, body %s; want 503 model_load_failed", got.status, got.body)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
}

func TestASwapReadsThePlaceAgainAfterItIsPrepared(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, d := demandRig(t, f)
	// The running model takes a hold while the fleet prepares the load, as a
	// replacement does. The swap must see it after the preparation.
	f.change(func(f *fakeFleet) {
		f.onPrepare = func() { t.Cleanup(d.Hold("inst-alpha")) }
	})

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503: %s", resp.StatusCode, body)
	}
	if _, _, code := openAIError(t, body); code != "model_busy" {
		t.Errorf("code = %q, want model_busy", code)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
}

func TestALoadIsPreparedOnlyBesideARunningModel(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	r, _ := demandRig(t, f)

	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("load with nothing running: status %d, want 200", st.StatusCode)
	}
	if n := f.prepared(); n != 0 {
		t.Errorf("%d preparations with nothing running, want none", n)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("load beside beta-3b: status %d, want 200", st.StatusCode)
	}
	if n := f.prepared(); n != 1 {
		t.Errorf("%d preparations beside a running model, want 1", n)
	}
}

func TestTheSwapStillRefusesAfterThePreparation(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.swapErr = unsupportedLoad() })
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503: %s", resp.StatusCode, body)
	}
	if _, _, code := openAIError(t, body); code != "model_load_failed" {
		t.Errorf("code = %q, want model_load_failed", code)
	}
	if class, _, _ := failureFieldsOf(t, body); class != "model_not_supported" {
		t.Errorf("failure class = %q, want model_not_supported", class)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); st.StatusCode != http.StatusOK {
		t.Errorf("the running model after the refusal: status %d, want 200", st.StatusCode)
	}
	if n := f.prepared(); n != 1 {
		t.Errorf("%d preparations, want 1", n)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("%d swaps, want 1: the swap runs once and refuses", swaps)
	}
}

// answerWithin sends a plain chat request for the model and fails the test
// when no answer comes in 10 s, so a lock held across a load does not hang
// the test.
func answerWithin(t *testing.T, r *rig, model string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	status, _, body, err := postJSON(ctx, r.base+"/v1/chat/completions", chatBody(model, false, 4))
	if err != nil {
		t.Fatalf("request for %s: %v", model, err)
	}
	return status, body
}

// The second read of the place, after the preparation, sees a running model
// that changed during the search. The swap does not drain an instance that it
// did not check, so the client tries again.
func TestTheRunningModelChangedDuringThePreparationIsNotDrained(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelOther)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, _ := demandRig(t, f)
	f.change(func(f *fakeFleet) {
		f.onPrepare = func() { f.run(modelOther.ID, "inst-gamma") }
	})

	status, body := answerWithin(t, r, "beta-3b")
	if status != http.StatusServiceUnavailable || !strings.Contains(body, `"code":"model_busy"`) {
		t.Errorf("status %d, body %s; want 503 model_busy", status, body)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
}

// A load that starts during the preparation is awaited, not swapped in.
func TestALoadStartedDuringThePreparationIsAwaited(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	r, _ := demandRig(t, f)
	f.change(func(f *fakeFleet) {
		f.onPrepare = func() { f.startLoad(modelBeta.ID, "inst-workbench") }
	})

	if status, body := answerWithin(t, r, "beta-3b"); status != http.StatusOK {
		t.Errorf("status %d, want 200 from the awaited load: %s", status, body)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none: the load was awaited", swaps, stopped)
	}
}

// A gateway that stops during the preparation starts no swap.
// The running model keeps a stream in flight, so a swap that did not see the
// stop would drain for 100 ms and answer model_busy instead.
func TestAStopDuringThePreparationStartsNoSwap(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.engines[modelBeta.ID].Clock.Free()
	f.run(modelAlpha.ID, "inst-alpha")
	alphaClock := f.engines[modelAlpha.ID].Clock
	t.Cleanup(alphaClock.Free)
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.DrainWait = 100 * time.Millisecond })
	f.change(func(f *fakeFleet) {
		f.onPrepare = func() { d.BeginStop() }
	})

	streamDone := make(chan int, 1)
	go func() {
		status, _, _, _ := postJSON(context.Background(), r.base+"/v1/chat/completions", chatBody("alpha-7b", true, 4))
		streamDone <- status
	}()
	gatewaytest.Eventually(t, "the alpha stream is in flight", func() bool { return d.InFlight("inst-alpha") == 1 })

	status, body := answerWithin(t, r, "beta-3b")
	if status != http.StatusServiceUnavailable || !strings.Contains(body, `"code":"gateway_stopping"`) {
		t.Errorf("status %d, body %s; want 503 gateway_stopping", status, body)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}

	alphaClock.Free()
	receive(t, streamDone, "the alpha stream")
}

// The draft of the tests of draft models. Its served name is shared with
// no other model, and modelTern shares the served name of its draft.
var (
	modelDraft = gateway.Model{ID: "lib/heron-0.5b", Name: "heron-0.5b", Engine: "fake", Format: "gguf", Draft: true}
	modelTern  = gateway.Model{ID: "lib/tern-7b", Name: "tern", Engine: "fake", Format: "gguf"}
	modelTernD = gateway.Model{ID: "lib/tern-draft", Name: "tern", Engine: "fake", Format: "gguf", Draft: true}
)

// draftMessage is the message of the answer to a request that names a draft.
const draftMessage = "a draft model for speculative decoding"

// wantDraftRefusal checks the answer to a request that names a draft: the
// status, the code and the text of the OpenAI error form.
func wantDraftRefusal(t *testing.T, resp *http.Response, body string) {
	t.Helper()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d, want 404: %s", resp.StatusCode, body)
	}
	message, _, code := openAIError(t, body)
	if code != "model_not_found" {
		t.Errorf("code = %q, want model_not_found", code)
	}
	if !strings.Contains(message, draftMessage) || !strings.Contains(message, "runs only beside another model") {
		t.Errorf("message = %q, want the draft text", message)
	}
	if resp.Header.Get("Retry-After") != "" {
		t.Errorf("Retry-After set on a refusal that a retry does not change")
	}
}

func TestListLeavesOutADraft(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelDraft)
	f.freeAll()
	r, _ := demandRig(t, f)

	_, got, _ := listModels(t, r)
	for _, e := range got {
		if e.ID == "lib/heron-0.5b" || e.ID == "heron-0.5b" {
			t.Fatalf("the model list holds the draft: %+v", got)
		}
	}
	if len(got) != 2 {
		t.Errorf("the model list = %+v, want the two ordinary models", got)
	}

	f.run(modelDraft.ID, "inst-draft")
	_, got, _ = listModels(t, r)
	var loaded []modelEntry
	for _, e := range got {
		if e.ID == "lib/heron-0.5b" {
			loaded = append(loaded, e)
		}
	}
	if len(loaded) != 1 || loaded[0].State != "loaded" {
		t.Errorf("with the draft loaded, the list = %+v, want the draft as loaded", got)
	}
}

func TestAmbiguityOfADraftAndAModelOnTheList(t *testing.T) {
	f := newFakeFleet(t, modelTern, modelTernD)
	f.freeAll()
	r, _ := demandRig(t, f)

	_, got, _ := listModels(t, r)
	if len(got) != 1 || got[0].ID != "tern" {
		t.Errorf("the model list = %+v, want the ordinary model under its served name alone", got)
	}
}

func TestRequestForADraftStartsNothing(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, name := range []string{modelDraft.ID, modelDraft.Name} {
			f := newFakeFleet(t, modelAlpha, modelDraft)
			f.freeAll()
			f.run(modelAlpha.ID, "inst-alpha")
			r, _ := demandRig(t, f)

			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(name, stream, 4))
			wantDraftRefusal(t, resp, body)
			if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
				t.Errorf("stream %v, %s: %d swaps, stopped %v; want no swap and no stop", stream, name, swaps, stopped)
			}
			f.change(func(f *fakeFleet) {
				if f.loading != nil {
					t.Errorf("stream %v, %s: a load of %s started", stream, name, f.loading.ModelID)
				}
			})
			if n := len(f.engines[modelDraft.ID].Requests()); n != 0 {
				t.Errorf("stream %v, %s: the draft engine saw %d requests, want none", stream, name, n)
			}

			resp, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", stream, 4))
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("stream %v, %s: the loaded model after the refusal: status %d: %s", stream, name, resp.StatusCode, body)
			}
		}
	}
}

func TestRequestForADraftWithNothingLoadedStartsNothing(t *testing.T) {
	f := newFakeFleet(t, modelBeta, modelDraft)
	f.freeAll()
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/messages", messagesBody(modelDraft.ID, false, 4))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d, want 404: %s", resp.StatusCode, body)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps, want none", swaps)
	}
}

func TestAnOrdinaryModelBesideADraftStillLoadsOnDemand(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelDraft)
	f.freeAll()
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("alpha on demand beside a draft: status %d: %s", resp.StatusCode, body)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("%d swaps, want 1", swaps)
	}
	if n := len(f.engines[modelAlpha.ID].Requests()); n != 1 {
		t.Errorf("alpha engine saw %d requests, want 1", n)
	}
}

func TestAServedNameOfADraftAndAModelResolvesToTheModel(t *testing.T) {
	f := newFakeFleet(t, modelTern, modelTernD)
	f.freeAll()
	r, _ := demandRig(t, f)

	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("tern", false, 4))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the shared served name: status %d, want 200: %s", resp.StatusCode, body)
	}
	if n := len(f.engines[modelTern.ID].Requests()); n != 1 {
		t.Errorf("the ordinary model's engine saw %d requests, want 1", n)
	}
	if n := len(f.engines[modelTernD.ID].Requests()); n != 0 {
		t.Errorf("the draft's engine saw %d requests, want none", n)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Errorf("%d swaps, want 1", swaps)
	}

	resp, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody(modelTernD.ID, false, 4))
	wantDraftRefusal(t, resp, body)
}

func TestALoadedDraftStillAnswersByItsID(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelDraft)
	f.freeAll()
	f.run(modelDraft.ID, "inst-draft")
	r, _ := demandRig(t, f)

	if st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(modelDraft.ID, false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("the loaded draft by ID: status %d: %s", st.StatusCode, body)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Errorf("%d swaps for the loaded draft, want none", swaps)
	}
}

// wantNothingStarted checks that the fleet saw no swap, no stop and no load,
// and that no request waits for a load.
func wantNothingStarted(t *testing.T, f *fakeFleet, d *gateway.Demand) {
	t.Helper()
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
	f.change(func(f *fakeFleet) {
		if f.loading != nil {
			t.Errorf("a load of %s started", f.loading.ModelID)
		}
	})
	if n := gateway.Waiting(d); n != 0 {
		t.Errorf("%d requests wait for a load, want none", n)
	}
}

func TestRequestForADraftWithLoadOnDemandOffSaysWhy(t *testing.T) {
	offs := map[string]func(*gateway.DemandOptions){
		"load on demand is false":  func(o *gateway.DemandOptions) { o.Enabled = false },
		"the engine list is empty": func(o *gateway.DemandOptions) { o.OnDemandEngines = nil },
	}
	for off, change := range offs {
		for _, loaded := range []bool{true, false} {
			t.Run(off+", a model is loaded: "+strconv.FormatBool(loaded), func(t *testing.T) {
				f := newFakeFleet(t, modelAlpha, modelDraft)
				f.freeAll()
				if loaded {
					f.run(modelAlpha.ID, "inst-alpha")
				}
				r, d := demandRig(t, f, change)

				for _, stream := range []bool{false, true} {
					for _, name := range []string{modelDraft.ID, modelDraft.Name} {
						resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(name, stream, 4))
						wantDraftRefusal(t, resp, body)
					}
				}
				resp, body := r.send(http.MethodPost, "/v1/messages", messagesBody(modelDraft.ID, false, 4))
				if message, typ := anthropicError(t, body); resp.StatusCode != http.StatusNotFound || typ != "not_found_error" || !strings.Contains(message, draftMessage) {
					t.Errorf("Anthropic: status %d, type %q, message %q; want 404 not_found_error with the draft text", resp.StatusCode, typ, message)
				}

				wantNothingStarted(t, f, d)
				if n := len(f.engines[modelDraft.ID].Requests()); n != 0 {
					t.Errorf("the draft engine saw %d requests, want none", n)
				}
				if loaded {
					if st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); st.StatusCode != http.StatusOK {
						t.Errorf("the loaded model after the refusals: status %d, want 200: %s", st.StatusCode, body)
					}
				}
			})
		}
	}
}

func TestLoadOnDemandOffKeepsTheGeneralAnswerForOtherNames(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta, modelTern, modelTernD)
	f.freeAll()
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.Enabled = false })

	// "tern" is the served name of an ordinary model and of a draft. The
	// ordinary model wins, so the draft text would be wrong.
	names := []string{"nobody-1b", "beta-3b", "tern"}
	check := func(status int, code, text string) {
		t.Helper()
		for _, name := range names {
			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(name, false, 4))
			message, _, got := openAIError(t, body)
			if resp.StatusCode != status || got != code || !strings.HasPrefix(message, text) {
				t.Errorf("%s: status %d, code %q, message %q; want %d %s with the text %q", name, resp.StatusCode, got, message, status, code, text)
			}
		}
	}
	check(http.StatusServiceUnavailable, "no_model_running", "No model is loaded.")
	f.run(modelAlpha.ID, "inst-alpha")
	check(http.StatusNotFound, "model_not_found", "No loaded model has the name in the model field.")
	wantNothingStarted(t, f, d)
}

func TestTheDraftAnswerIsTheSameForEachScopeWithLoadOnDemandOff(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelDraft)
	f.freeAll()
	f.run(modelAlpha.ID, "inst-alpha")
	_, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.Enabled = false })
	r, inference, models := keyedRig(t, d)

	for _, key := range []string{inference, models} {
		resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(modelDraft.ID, false, 4), "Authorization", "Bearer "+key)
		wantDraftRefusal(t, resp, body)
		for _, name := range []string{modelDraft.ID, modelDraft.Name} {
			if strings.Contains(body, name) {
				t.Errorf("the answer holds the name %s: %s", name, body)
			}
		}
	}
	resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody(modelDraft.ID, false, 4))
	if resp.StatusCode != http.StatusUnauthorized || strings.Contains(body, draftMessage) {
		t.Errorf("without a key: status %d, body %s; want 401 without the draft text", resp.StatusCode, body)
	}
	_, list := r.send(http.MethodGet, "/v1/models", "", "Authorization", "Bearer "+models)
	if ids := idsIn(t, list); !slices.Equal(ids, []string{"alpha-7b"}) {
		t.Errorf("the model list = %v, want only the loaded alpha-7b", ids)
	}
}

// runRecipe makes a model with the recipe the one that runs, with no swap.
func (f *fakeFleet) runRecipe(modelID, recipe, instanceID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	target := f.targetLocked(instanceID, modelID, recipe)
	f.running = &target
}

// errKnownFailure is the refusal of a load whose model has a known failure on
// this kind of GPU memory. It is marked, and it has no time: no load ran.
var errKnownFailure = &gateway.LoadFailure{
	Class: "model_known_failure", Code: "model_known_failure",
	Reason: "The model answers short prompts, and the engine fails on a long one. This was measured with Basalt 0.10.0.",
	Marked: true,
}

// knownFailureMessage is the message of that refusal. It names no model.
const knownFailureMessage = "Spork knows a failure of the model in the model field on this kind of GPU memory, " +
	"so it did not unload the loaded model. The model answers short prompts, and the engine fails on a long one. " +
	"This was measured with Basalt 0.10.0. To use the model anyway, load it on the Models page of the Spork workbench, " +
	"then send the request again."

// TestAModelWithAKnownFailureIsRefusedAndTheLoadedModelStays: the refusal of a
// known failure is the same from the preparation and from the swap, in both API
// shapes and in a stream. It logs a refusal and no failed load, and the loaded
// model answers after it.
func TestAModelWithAKnownFailureIsRefusedAndTheLoadedModelStays(t *testing.T) {
	cases := []struct {
		name string
		set  func(f *fakeFleet)
	}{
		{"the preparation", func(f *fakeFleet) { f.prepareErr = errKnownFailure }},
		{"the swap", func(f *fakeFleet) { f.swapErr = errKnownFailure }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.freeAll()
			f.run(modelAlpha.ID, "inst-alpha")
			f.change(tc.set)
			var logs logBuffer
			r, _ := demandRig(t, f, func(o *gateway.DemandOptions) {
				o.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			})

			resp, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4))
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("plain: status %d, want 503: %s", resp.StatusCode, body)
			}
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				t.Errorf("plain: Retry-After = %q, want none: a retry does not change the answer", ra)
			}
			if msg, _, code := openAIError(t, body); code != "model_load_failed" || msg != knownFailureMessage {
				t.Errorf("plain: code %q and message %q, want model_load_failed and %q", code, msg, knownFailureMessage)
			}
			if class, code, at := failureFieldsOf(t, body); class != "model_known_failure" || code != "model_known_failure" || at != "" {
				t.Errorf("plain: failure fields = %q, %q, failed_at %q; want model_known_failure, model_known_failure and none", class, code, at)
			}

			resp, body = r.send(http.MethodPost, "/v1/messages", messagesBody("beta-3b", false, 4))
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("Anthropic: status %d, want 503: %s", resp.StatusCode, body)
			}
			if msg, _ := anthropicError(t, body); msg != knownFailureMessage {
				t.Errorf("Anthropic: message = %q, want %q", msg, knownFailureMessage)
			}

			resp, body = r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", true, 4))
			if resp.StatusCode != http.StatusOK || !strings.Contains(body, knownFailureMessage) ||
				!strings.Contains(body, `"failure_class":"model_known_failure"`) {
				t.Errorf("stream: status %d, want 200 with the refusal as an event: %s", resp.StatusCode, body)
			}

			if _, stopped := f.counts(); len(stopped) != 0 {
				t.Errorf("stopped %v, want none", stopped)
			}
			if resp, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody("alpha-7b", false, 4)); resp.StatusCode != http.StatusOK {
				t.Errorf("the loaded model: status %d, want 200", resp.StatusCode)
			}
			got := logs.String()
			if !strings.Contains(got, "a load on demand was refused: the model has a known failure") || strings.Contains(got, "a load on demand failed") {
				t.Errorf("the log must hold the refusal and no failed load: %s", got)
			}
		})
	}
}

// TestAModelWithAKnownFailureDrainsNothing: the refusal comes while the loaded
// model still answers a request, so the swap waited for no reply.
func TestAModelWithAKnownFailureDrainsNothing(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.run(modelAlpha.ID, "inst-alpha")
	f.change(func(f *fakeFleet) { f.prepareErr = errKnownFailure })
	clk, releaseDrain := newDrainClock(t)
	r, d := demandRig(t, f, func(o *gateway.DemandOptions) {
		o.Clock = clk
		o.Poll = drainPoll
		o.DrainWait = time.Hour
	})
	t.Cleanup(releaseDrain)
	url := r.base + "/v1/chat/completions"

	alpha := postAsync(t, url, "", chatBody("alpha-7b", false, 4))
	gatewaytest.Eventually(t, "the request of the loaded model is in flight", func() bool { return d.InFlight("inst-alpha") == 1 })
	beta := receive(t, postAsync(t, url, "", chatBody("beta-3b", false, 4)), "the answer of the refused load")
	if beta.status != http.StatusServiceUnavailable || !strings.Contains(beta.body, knownFailureMessage) {
		t.Errorf("status %d, want 503 with the refusal: %s", beta.status, beta.body)
	}
	select {
	case <-clk.entered:
		t.Error("the swap drained the loaded model for a load that a known failure refuses")
	default:
	}
	f.freeAll()
	if got := receive(t, alpha, "the reply of the loaded model"); got.status != http.StatusOK {
		t.Errorf("the loaded model: status %d, want 200: %s", got.status, got.body)
	}
	if swaps, stopped := f.counts(); swaps != 0 || len(stopped) != 0 {
		t.Errorf("%d swaps, stopped %v; want none", swaps, stopped)
	}
}

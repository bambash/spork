package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fetch"
)

// TestEngineRepositoryRoutesPassTheirValues: a session of this machine reads
// and changes the repository, and each call reaches the service.
func TestEngineRepositoryRoutesPassTheirValues(t *testing.T) {
	stub := &stubEngineInstalls{repo: apitypes.EngineRepository{
		Engine: "basalt", Effective: "jesdga95/basalt", Trust: apitypes.EngineRepoVerified, HasChannel: true,
	}}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = stub })
	reqs := installRequests(h)

	get := h.serve(reqs[4])
	wantStatus(t, get, http.StatusOK)
	if !strings.Contains(get.Body.String(), `"can_change":true`) {
		t.Errorf("GET body lacks can_change true: %s", get.Body.String())
	}
	wantStatus(t, h.serve(reqs[5]), http.StatusOK)
	if got := strings.Join(stub.calls, "|"); got != "repository basalt|set-repository basalt someone/basalt-fork true" {
		t.Errorf("calls = %q", got)
	}
}

// TestANetworkSessionCannotChangeTheRepository: a repository decides which
// downloaded code an install runs, so only this machine may set it. A network
// session may read it.
func TestANetworkSessionCannotChangeTheRepository(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubEngineInstalls{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.EngineInstalls = stub })
	network := h.signInFrom(testRemote)

	put := request(http.MethodPut, "/api/v1/engines/basalt/repository", withBearer(network), withRemote(testRemote),
		withJSON(`{"repo":"someone/basalt-fork","accept":true}`))
	wantError(t, h.serveBelowTransport(put), http.StatusForbidden, apitypes.CodeLocalSessionRequired)

	get := h.serveBelowTransport(request(http.MethodGet, "/api/v1/engines/basalt/repository", withBearer(network), withRemote(testRemote)))
	wantStatus(t, get, http.StatusOK)
	if !strings.Contains(get.Body.String(), `"can_change":false`) {
		t.Errorf("GET body lacks can_change false: %s", get.Body.String())
	}
	if got := strings.Join(stub.calls, "|"); got != "repository basalt" {
		t.Errorf("calls = %q, want only the read", got)
	}

	local := h.signInFrom("127.0.0.1:4000")
	wantStatus(t, h.serveBelowTransport(request(http.MethodPut, "/api/v1/engines/basalt/repository", withBearer(local),
		withRemote("127.0.0.1:4000"), withJSON(`{"repo":"","accept":false}`))), http.StatusOK)
}

// TestEngineRepositoryRefusalsKeepTheirCodes: a text that is not a repository
// names its field, and every other refusal keeps its code.
// TestEngineReleasesAnswerAnInvalidSavedRepository checks the code of a saved
// repository that Spork cannot follow on the route that the service answers
// it on: the releases, which read the repository of the engine.
func TestEngineReleasesAnswerAnInvalidSavedRepository(t *testing.T) {
	err := &enginemgr.Error{Code: apitypes.CodeEngineRepoInvalid, Message: "Example."}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = &stubEngineInstalls{err: err} })
	req := request(http.MethodGet, "/api/v1/engines/basalt/releases", withBearer(h.token), withHost(h.host))
	wantError(t, h.serve(req), http.StatusConflict, apitypes.CodeEngineRepoInvalid)
}

func TestEngineRepositoryRefusalsKeepTheirCodes(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
		field  bool
	}{
		{name: "plain HTTP", err: config.Problem{Code: config.CodeRepoNotHTTPS, Message: "Example."},
			status: http.StatusBadRequest, code: config.CodeRepoNotHTTPS, field: true},
		{name: "not a repository", err: config.Problem{Code: config.CodeRepoInvalid, Message: "Example."},
			status: http.StatusBadRequest, code: config.CodeRepoInvalid, field: true},
		{name: "unwritable file", err: config.Problem{Code: config.CodeFileUnwritable, Message: "Example."},
			status: http.StatusInternalServerError, code: config.CodeFileUnwritable},
		{name: "engine without a setting", err: &enginemgr.Error{Code: apitypes.CodeEngineChannelNotFound, Message: "Example."},
			status: http.StatusNotFound, code: apitypes.CodeEngineChannelNotFound},
		{name: "failure of the daemon", err: errors.New("example failure"),
			status: http.StatusInternalServerError, code: "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = &stubEngineInstalls{err: tt.err} })
			req := request(http.MethodPut, "/api/v1/engines/basalt/repository", withBearer(h.token), withHost(h.host),
				withJSON(`{"repo":"someone/basalt-fork","accept":false}`))
			info := wantError(t, h.serve(req), tt.status, tt.code)
			if tt.field && info.Detail["field"] != apitypes.EngineRepositoryFieldRepo {
				t.Errorf("detail = %v, want the field repo", info.Detail)
			}
		})
	}
}

// noCopies is an enginemgr.Host with no copies. The repository routes ask
// nothing of it.
type noCopies struct{}

func (noCopies) Copies(engine.ID) ([]enginemgr.Record, string) { return nil, "" }

func (noCopies) RecordsKnown() error { return nil }

func (noCopies) Register(context.Context, engine.ID, string, engine.Installation, enginemgr.Managed) (enginemgr.Record, error) {
	return enginemgr.Record{}, errors.New("this test installs nothing")
}

func (noCopies) SetDefault(context.Context, engine.ID, string) error {
	return errors.New("this test has no copies")
}

func (noCopies) RunsOn(engine.ID, string) bool { return false }

func (noCopies) DriverVersion(context.Context) string { return "" }

func (noCopies) Busy(context.Context) bool { return false }

// noRuns is an enginemgr.Runner that runs nothing.
type noRuns struct{}

func (noRuns) Run(context.Context, enginemgr.Command) (enginemgr.RunResult, error) {
	return enginemgr.RunResult{}, errors.New("this test runs no program")
}

// TestTheRepositoryRouteNeverReturnsASavedPassword: the config file can be
// edited by hand, and every session may read the route, so a saved text that
// Spork cannot follow never leaves through it.
func TestTheRepositoryRouteNeverReturnsASavedPassword(t *testing.T) {
	const user, password = "invented-user", "invented-pass-4417"
	layout := newLayout(t)
	if err := os.MkdirAll(filepath.Dir(layout.ConfigFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	text := "[engines.repos.basalt]\nrepo = \"https://" + user + ":" + password + "@forge.example/team/basalt-fork\"\n"
	if err := os.WriteFile(layout.ConfigFile(), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	installer, err := enginemgr.NewInstaller(enginemgr.InstallOptions{
		Layout: layout,
		Host:   noCopies{},
		Runner: noRuns{},
		Fetch:  fetch.New(fetch.Options{CacheDir: cache}),
		Cached: fetch.New(fetch.Options{CacheDir: cache, Offline: true}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = installer.Close(context.Background()) })
	h := newHarnessIn(t, layout, func(o *Options) { o.Services.EngineInstalls = installer })

	got := h.serve(request(http.MethodGet, "/api/v1/engines/basalt/repository", withBearer(h.token), withHost(h.host)))
	wantStatus(t, got, http.StatusOK)
	body := got.Body.String()
	for _, secret := range []string{user, password} {
		if strings.Contains(body, secret) {
			t.Errorf("the answer holds %q: %s", secret, body)
		}
	}
	var out apitypes.EngineRepository
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Saved != "" || out.Problem == "" {
		t.Errorf("answer = saved %q, problem %q; want no saved text and a problem", out.Saved, out.Problem)
	}
}

// TestEngineRepositoryCarriesItsChannels: the repository answer lists the
// sources of an engine with more than one, and an empty list otherwise.
func TestEngineRepositoryCarriesItsChannels(t *testing.T) {
	stub := &stubEngineInstalls{repo: apitypes.EngineRepository{
		Engine: "llamacpp", Effective: "ggml-org/llama.cpp", Trust: apitypes.EngineRepoNotAccepted, HasChannel: true,
		Channels: []apitypes.EngineChannelChoice{
			{ID: "upstream", Repository: "ggml-org/llama.cpp"},
			{ID: "unsloth", Repository: "unslothai/llama.cpp"},
		},
	}}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = stub })
	get := h.serve(request(http.MethodGet, "/api/v1/engines/llamacpp/repository", withBearer(h.token), withHost(h.host)))
	wantStatus(t, get, http.StatusOK)
	want := `"channels":[{"id":"upstream","repository":"ggml-org/llama.cpp"},{"id":"unsloth","repository":"unslothai/llama.cpp"}]`
	if !strings.Contains(get.Body.String(), want) {
		t.Errorf("repository body lacks %s: %s", want, get.Body.String())
	}

	// Basalt has one source, so the service answers an empty list. The key
	// stays in the body.
	stub.repo = apitypes.EngineRepository{Engine: "basalt", Channels: []apitypes.EngineChannelChoice{}}
	get = h.serve(request(http.MethodGet, "/api/v1/engines/basalt/repository", withBearer(h.token), withHost(h.host)))
	if !strings.Contains(get.Body.String(), `"channels":[]`) {
		t.Errorf("repository body lacks an empty channels list: %s", get.Body.String())
	}
}

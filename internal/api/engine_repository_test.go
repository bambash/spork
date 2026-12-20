package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"spork/internal/api/apitypes"
	"spork/internal/config"
	"spork/internal/enginemgr"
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
	wantError(t, h.serve(put), http.StatusForbidden, apitypes.CodeLocalSessionRequired)

	get := h.serve(request(http.MethodGet, "/api/v1/engines/basalt/repository", withBearer(network), withRemote(testRemote)))
	wantStatus(t, get, http.StatusOK)
	if !strings.Contains(get.Body.String(), `"can_change":false`) {
		t.Errorf("GET body lacks can_change false: %s", get.Body.String())
	}
	if got := strings.Join(stub.calls, "|"); got != "repository basalt" {
		t.Errorf("calls = %q, want only the read", got)
	}

	local := h.signInFrom("127.0.0.1:4000")
	wantStatus(t, h.serve(request(http.MethodPut, "/api/v1/engines/basalt/repository", withBearer(local),
		withRemote("127.0.0.1:4000"), withJSON(`{"repo":"","accept":false}`))), http.StatusOK)
}

// TestEngineRepositoryRefusalsKeepTheirCodes: a text that is not a repository
// names its field, and every other refusal keeps its code.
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
		{name: "saved repository that is invalid", err: &enginemgr.Error{Code: apitypes.CodeEngineRepoInvalid, Message: "Example."},
			status: http.StatusConflict, code: apitypes.CodeEngineRepoInvalid},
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

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/enginemgr"
)

// stubEngineInstalls is the install service of a test. It records each call.
type stubEngineInstalls struct {
	calls    []string
	releases apitypes.EngineReleases
	job      apitypes.EngineInstall
	list     apitypes.EngineInstallList
	repo     apitypes.EngineRepository
	err      error
}

var _ EngineInstalls = (*stubEngineInstalls)(nil)

func (s *stubEngineInstalls) Releases(_ context.Context, engineID string, refresh bool) (apitypes.EngineReleases, error) {
	s.calls = append(s.calls, fmt.Sprintf("releases %s %t", engineID, refresh))
	return s.releases, s.err
}

func (s *stubEngineInstalls) Install(_ context.Context, engineID string, req apitypes.EngineInstallRequest) (apitypes.EngineInstall, error) {
	s.calls = append(s.calls, fmt.Sprintf("install %s %s %t", engineID, req.Version, req.MakeDefault))
	return s.job, s.err
}

func (s *stubEngineInstalls) Installs(_ context.Context, engineID string) (apitypes.EngineInstallList, error) {
	s.calls = append(s.calls, "installs "+engineID)
	return s.list, s.err
}

func (s *stubEngineInstalls) Cancel(_ context.Context, engineID, jobID string) (apitypes.EngineInstall, error) {
	s.calls = append(s.calls, "cancel "+engineID+" "+jobID)
	return s.job, s.err
}

func (s *stubEngineInstalls) Repository(_ context.Context, engineID string) (apitypes.EngineRepository, error) {
	s.calls = append(s.calls, "repository "+engineID)
	return s.repo, s.err
}

func (s *stubEngineInstalls) SetRepository(_ context.Context, engineID string, req apitypes.EngineRepositoryRequest) (apitypes.EngineRepository, error) {
	s.calls = append(s.calls, fmt.Sprintf("set-repository %s %s %t", engineID, req.Repo, req.Accept))
	return s.repo, s.err
}

// testJobID is an invented job ID.
const testJobID = "j-0a0b0c0d0e0f"

// installRequests are a request of each install route, with the admin token.
func installRequests(h *harness) []*http.Request {
	return []*http.Request{
		request(http.MethodGet, "/api/v1/engines/basalt/releases?refresh=true", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/engines/basalt/installs", withBearer(h.token), withHost(h.host), withJSON(`{"version":"0.10.0","make_default":true}`)),
		request(http.MethodGet, "/api/v1/engines/basalt/installs", withBearer(h.token), withHost(h.host)),
		request(http.MethodDelete, "/api/v1/engines/basalt/installs/"+testJobID, withBearer(h.token), withHost(h.host)),
		request(http.MethodGet, "/api/v1/engines/basalt/repository", withBearer(h.token), withHost(h.host)),
		request(http.MethodPut, "/api/v1/engines/basalt/repository", withBearer(h.token), withHost(h.host), withJSON(`{"repo":"someone/basalt-fork","accept":true}`)),
	}
}

func TestEngineInstallRoutesWithoutTheServiceAreNotAvailable(t *testing.T) {
	h := newHarness(t)
	for _, req := range installRequests(h) {
		t.Run(req.Method+" "+req.URL.Path, func(t *testing.T) {
			info := wantError(t, h.serve(req), http.StatusServiceUnavailable, "not_available")
			if info.Detail["feature"] != "engine_install" {
				t.Errorf("detail = %v, want the feature engine_install", info.Detail)
			}
		})
	}
}

func TestEngineInstallRoutesPassTheirValues(t *testing.T) {
	stub := &stubEngineInstalls{job: apitypes.EngineInstall{
		ID: testJobID, Engine: "basalt", Version: "0.10.0", State: apitypes.EngineInstallRunning,
	}}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = stub })
	reqs := installRequests(h)

	releases := h.serve(reqs[0])
	wantStatus(t, releases, http.StatusOK)
	for _, want := range []string{`"can_install":true`, `"releases":[]`} {
		if !strings.Contains(releases.Body.String(), want) {
			t.Errorf("releases body lacks %s: %s", want, releases.Body.String())
		}
	}

	install := h.serve(reqs[1])
	wantStatus(t, install, http.StatusAccepted)
	for _, want := range []string{`"steps":[]`, `"log_tail":[]`, `"warnings":[]`} {
		if !strings.Contains(install.Body.String(), want) {
			t.Errorf("install body lacks %s: %s", want, install.Body.String())
		}
	}

	list := h.serve(reqs[2])
	wantStatus(t, list, http.StatusOK)
	if !strings.Contains(list.Body.String(), `"installs":[]`) {
		t.Errorf("list body lacks an empty installs list: %s", list.Body.String())
	}

	wantStatus(t, h.serve(reqs[3]), http.StatusOK)

	want := []string{"releases basalt true", "install basalt 0.10.0 true", "installs basalt", "cancel basalt " + testJobID}
	if strings.Join(stub.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q, want %q", stub.calls, want)
	}
}

func TestEngineReleasesWithoutRefreshAskNoPublisher(t *testing.T) {
	stub := &stubEngineInstalls{}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = stub })
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/engines/basalt/releases", withBearer(h.token), withHost(h.host))), http.StatusOK)
	if strings.Join(stub.calls, "|") != "releases basalt false" {
		t.Errorf("calls = %q, want one read without refresh", stub.calls)
	}
}

func TestEngineInstallRefusalsKeepTheirCodes(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"channel", &enginemgr.Error{Code: apitypes.CodeEngineChannelNotFound, Message: "Example refusal."}, http.StatusNotFound, apitypes.CodeEngineChannelNotFound},
		{"release", &enginemgr.Error{Code: apitypes.CodeEngineReleaseNotFound, Message: "Example refusal."}, http.StatusNotFound, apitypes.CodeEngineReleaseNotFound},
		{"job", &enginemgr.Error{Code: apitypes.CodeEngineInstallNotFound, Message: "Example refusal."}, http.StatusNotFound, apitypes.CodeEngineInstallNotFound},
		{"version", &enginemgr.Error{Code: apitypes.CodeEngineVersionInvalid, Message: "Example refusal."}, http.StatusBadRequest, apitypes.CodeEngineVersionInvalid},
		{"installed", &enginemgr.Error{Code: apitypes.CodeEngineVersionInstalled, Message: "Example refusal."}, http.StatusConflict, apitypes.CodeEngineVersionInstalled},
		{"ended", &enginemgr.Error{Code: apitypes.CodeEngineInstallEnded, Message: "Example refusal."}, http.StatusConflict, apitypes.CodeEngineInstallEnded},
		{"feed", &enginemgr.Error{Code: apitypes.CodeEngineFeedFailed, Message: "Example refusal."}, http.StatusBadGateway, apitypes.CodeEngineFeedFailed},
		{"failure", errors.New("example failure"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = &stubEngineInstalls{err: tt.err} })
			wantError(t, h.serve(installRequests(h)[1]), tt.status, tt.code)
		})
	}
}

func TestEngineInstallRunningRefusalCarriesTheJob(t *testing.T) {
	err := &enginemgr.Error{Code: apitypes.CodeEngineInstallRunning, Message: "Example refusal.",
		Detail: map[string]any{"job": testJobID}}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = &stubEngineInstalls{err: err} })
	info := wantError(t, h.serve(installRequests(h)[1]), http.StatusConflict, apitypes.CodeEngineInstallRunning)
	if info.Detail["job"] != testJobID {
		t.Errorf("detail = %v, want the job %s", info.Detail, testJobID)
	}
}

func TestANetworkSessionCannotStartOrCancelAnInstall(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubEngineInstalls{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.EngineInstalls = stub })
	network := h.signInFrom(testRemote)

	install := request(http.MethodPost, "/api/v1/engines/basalt/installs", withBearer(network), withRemote(testRemote),
		withJSON(`{"version":"0.10.0"}`))
	wantError(t, h.serve(install), http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	cancel := request(http.MethodDelete, "/api/v1/engines/basalt/installs/"+testJobID, withBearer(network), withRemote(testRemote))
	wantError(t, h.serve(cancel), http.StatusForbidden, apitypes.CodeLocalSessionRequired)

	releases := h.serve(request(http.MethodGet, "/api/v1/engines/basalt/releases", withBearer(network), withRemote(testRemote)))
	wantStatus(t, releases, http.StatusOK)
	if !strings.Contains(releases.Body.String(), `"can_install":false`) {
		t.Errorf("releases body lacks can_install false: %s", releases.Body.String())
	}
	if strings.Join(stub.calls, "|") != "releases basalt false" {
		t.Errorf("calls = %q, want only the read of the releases", stub.calls)
	}

	local := h.signInFrom("127.0.0.1:4000")
	wantStatus(t, h.serve(request(http.MethodPost, "/api/v1/engines/basalt/installs", withBearer(local),
		withRemote("127.0.0.1:4000"), withJSON(`{"version":"0.10.0"}`))), http.StatusAccepted)
}

// TestANetworkSessionRefreshesNoReleases: the publisher is asked only for a
// session of this machine.
func TestANetworkSessionRefreshesNoReleases(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubEngineInstalls{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.EngineInstalls = stub })
	network := h.signInFrom(testRemote)

	rec := h.serve(request(http.MethodGet, "/api/v1/engines/basalt/releases?refresh=true", withBearer(network), withRemote(testRemote)))
	wantStatus(t, rec, http.StatusOK)
	if strings.Join(stub.calls, "|") != "releases basalt false" {
		t.Errorf("calls = %q, want a read without refresh", stub.calls)
	}
}

// TestRemovingACopyThatSparkInstalledNeedsThisMachine: the remove of a copy
// that Spork installed deletes its folder, so a network session may not; the
// remove of a copy the owner registered only forgets it.
func TestRemovingACopyThatSparkInstalledNeedsThisMachine(t *testing.T) {
	m := newNetworkMachine()
	copies := &stubEngineCopies{}
	engines := &stubEngines{out: apitypes.EnginesResponse{Engines: []apitypes.Engine{{
		ID: "basalt", Installations: []apitypes.EngineInstallation{
			{ID: "c-registered", Adopted: true},
			{ID: "c-managed", Adopted: false},
		},
	}}}}
	h := newHarness(t, onEveryAddress(m), func(o *Options) {
		o.Services.EngineCopies = copies
		o.Services.Engines = engines
	})
	network := h.signInFrom(testRemote)
	remove := func(id string, bearer string, remote string) *httptest.ResponseRecorder {
		return h.serve(request(http.MethodDelete, "/api/v1/engines/basalt/installations/"+id,
			withBearer(bearer), withRemote(remote)))
	}

	wantError(t, remove("c-managed", network, testRemote), http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	wantError(t, remove("c-unknown", network, testRemote), http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	wantStatus(t, remove("c-registered", network, testRemote), http.StatusNoContent)

	local := h.signInFrom("127.0.0.1:4000")
	wantStatus(t, remove("c-managed", local, "127.0.0.1:4000"), http.StatusNoContent)

	if strings.Join(copies.calls, "|") != "remove basalt c-registered|remove basalt c-managed" {
		t.Errorf("remove calls = %q", copies.calls)
	}
}

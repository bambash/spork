package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
	// req is the last request that Install got.
	req apitypes.EngineInstallRequest
}

var _ EngineInstalls = (*stubEngineInstalls)(nil)

func (s *stubEngineInstalls) Releases(_ context.Context, engineID string, refresh bool) (apitypes.EngineReleases, error) {
	s.calls = append(s.calls, fmt.Sprintf("releases %s %t", engineID, refresh))
	return s.releases, s.err
}

func (s *stubEngineInstalls) Install(_ context.Context, engineID string, req apitypes.EngineInstallRequest) (apitypes.EngineInstall, error) {
	s.calls = append(s.calls, fmt.Sprintf("install %s %s %t", engineID, req.Version, req.MakeDefault))
	s.req = req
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
		route  int // the index of the request in installRequests
		err    error
		status int
		code   string
	}{
		{"channel", 1, &enginemgr.Error{Code: apitypes.CodeEngineChannelNotFound, Message: "Example refusal."}, http.StatusNotFound, apitypes.CodeEngineChannelNotFound},
		{"release", 1, &enginemgr.Error{Code: apitypes.CodeEngineReleaseNotFound, Message: "Example refusal."}, http.StatusNotFound, apitypes.CodeEngineReleaseNotFound},
		{"job", 3, &enginemgr.Error{Code: apitypes.CodeEngineInstallNotFound, Message: "Example refusal."}, http.StatusNotFound, apitypes.CodeEngineInstallNotFound},
		{"version", 1, &enginemgr.Error{Code: apitypes.CodeEngineVersionInvalid, Message: "Example refusal."}, http.StatusBadRequest, apitypes.CodeEngineVersionInvalid},
		{"installed", 1, &enginemgr.Error{Code: apitypes.CodeEngineVersionInstalled, Message: "Example refusal."}, http.StatusConflict, apitypes.CodeEngineVersionInstalled},
		{"ended", 3, &enginemgr.Error{Code: apitypes.CodeEngineInstallEnded, Message: "Example refusal."}, http.StatusConflict, apitypes.CodeEngineInstallEnded},
		{"feed", 1, &enginemgr.Error{Code: apitypes.CodeEngineFeedFailed, Message: "Example refusal."}, http.StatusBadGateway, apitypes.CodeEngineFeedFailed},
		{"repository", 1, &enginemgr.Error{Code: apitypes.CodeEngineRepositoryChanged, Message: "Example refusal."}, http.StatusConflict, apitypes.CodeEngineRepositoryChanged},
		{"failure", 1, errors.New("example failure"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = &stubEngineInstalls{err: tt.err} })
			wantError(t, h.serve(installRequests(h)[tt.route]), tt.status, tt.code)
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
	wantError(t, h.serveBelowTransport(install), http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	cancel := request(http.MethodDelete, "/api/v1/engines/basalt/installs/"+testJobID, withBearer(network), withRemote(testRemote))
	wantError(t, h.serveBelowTransport(cancel), http.StatusForbidden, apitypes.CodeLocalSessionRequired)

	releases := h.serveBelowTransport(request(http.MethodGet, "/api/v1/engines/basalt/releases", withBearer(network), withRemote(testRemote)))
	wantStatus(t, releases, http.StatusOK)
	if !strings.Contains(releases.Body.String(), `"can_install":false`) {
		t.Errorf("releases body lacks can_install false: %s", releases.Body.String())
	}
	if strings.Join(stub.calls, "|") != "releases basalt false" {
		t.Errorf("calls = %q, want only the read of the releases", stub.calls)
	}

	local := h.signInFrom("127.0.0.1:4000")
	wantStatus(t, h.serveBelowTransport(request(http.MethodPost, "/api/v1/engines/basalt/installs", withBearer(local),
		withRemote("127.0.0.1:4000"), withJSON(`{"version":"0.10.0"}`))), http.StatusAccepted)
}

// TestANetworkSessionRefreshesNoReleases: the publisher is asked only for a
// session of this machine.
func TestANetworkSessionRefreshesNoReleases(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubEngineInstalls{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.EngineInstalls = stub })
	network := h.signInFrom(testRemote)

	rec := h.serveBelowTransport(request(http.MethodGet, "/api/v1/engines/basalt/releases?refresh=true", withBearer(network), withRemote(testRemote)))
	wantStatus(t, rec, http.StatusOK)
	if strings.Join(stub.calls, "|") != "releases basalt false" {
		t.Errorf("calls = %q, want a read without refresh", stub.calls)
	}
}

// TestEngineReleasesCarryTheChannelAndTheChecksum: the release list names the
// source of the repository and the checksum label of each release, as the
// service gives them.
func TestEngineReleasesCarryTheChannelAndTheChecksum(t *testing.T) {
	stub := &stubEngineInstalls{releases: apitypes.EngineReleases{
		Engine: "llamacpp", Channel: "upstream", Repository: "ggml-org/llama.cpp",
		Releases: []apitypes.EngineRelease{{Version: "b13504", Tag: "b13504", Checksum: apitypes.EngineChecksumForge}},
	}}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = stub })
	get := h.serve(request(http.MethodGet, "/api/v1/engines/llamacpp/releases", withBearer(h.token), withHost(h.host)))
	wantStatus(t, get, http.StatusOK)
	for _, want := range []string{`"channel":"upstream"`, `"checksum":"forge_digest"`} {
		if !strings.Contains(get.Body.String(), want) {
			t.Errorf("releases body lacks %s: %s", want, get.Body.String())
		}
	}

	// A repository that no source names has an empty channel, and a release
	// that has no checksum has an empty label. Both keys are still present.
	stub.releases = apitypes.EngineReleases{Engine: "llamacpp", Releases: []apitypes.EngineRelease{{Version: "b13504", Tag: "b13504"}}}
	get = h.serve(request(http.MethodGet, "/api/v1/engines/llamacpp/releases", withBearer(h.token), withHost(h.host)))
	for _, want := range []string{`"channel":""`, `"checksum":""`} {
		if !strings.Contains(get.Body.String(), want) {
			t.Errorf("releases body lacks %s: %s", want, get.Body.String())
		}
	}
}

// TestInstallUnconfirmedStatusIs409: the refusal of an install that lacks the
// confirmation keeps its status and its code.
func TestInstallUnconfirmedStatusIs409(t *testing.T) {
	err := &enginemgr.Error{Code: apitypes.CodeEngineInstallUnconfirmed, Message: "Example refusal."}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = &stubEngineInstalls{err: err} })
	wantError(t, h.serve(installRequests(h)[1]), http.StatusConflict, apitypes.CodeEngineInstallUnconfirmed)
}

// TestInstallRepositoryReachesTheService: the repository that the request
// names reaches the service, and a request without it reaches the service
// with an empty repository.
func TestInstallRepositoryReachesTheService(t *testing.T) {
	stub := &stubEngineInstalls{job: apitypes.EngineInstall{ID: testJobID, Engine: "basalt", Version: "0.10.0", State: apitypes.EngineInstallRunning}}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = stub })
	named := h.serve(request(http.MethodPost, "/api/v1/engines/basalt/installs", withBearer(h.token), withHost(h.host),
		withJSON(`{"version":"0.10.0","repository":"example-owner/example-repo"}`)))
	wantStatus(t, named, http.StatusAccepted)
	if stub.req.Repository != "example-owner/example-repo" {
		t.Errorf("the service got repository %q, want the named one", stub.req.Repository)
	}
	plain := h.serve(request(http.MethodPost, "/api/v1/engines/basalt/installs", withBearer(h.token), withHost(h.host),
		withJSON(`{"version":"0.10.0"}`)))
	wantStatus(t, plain, http.StatusAccepted)
	if stub.req.Repository != "" {
		t.Errorf("the service got repository %q, want none", stub.req.Repository)
	}
}

// TestInstallConfirmedStarts: confirm: true reaches the service, and a request
// without it reaches the service with confirm false.
func TestInstallConfirmedStarts(t *testing.T) {
	stub := &stubEngineInstalls{job: apitypes.EngineInstall{ID: testJobID, Engine: "vllm", Version: "0.2.2", State: apitypes.EngineInstallRunning}}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = stub })
	confirmed := h.serve(request(http.MethodPost, "/api/v1/engines/vllm/installs", withBearer(h.token), withHost(h.host),
		withJSON(`{"version":"0.2.2","confirm":true}`)))
	wantStatus(t, confirmed, http.StatusAccepted)
	if !stub.req.Confirm {
		t.Errorf("the service got confirm false, want true")
	}
	plain := h.serve(request(http.MethodPost, "/api/v1/engines/basalt/installs", withBearer(h.token), withHost(h.host),
		withJSON(`{"version":"0.10.0"}`)))
	wantStatus(t, plain, http.StatusAccepted)
	if stub.req.Confirm {
		t.Errorf("the service got confirm true, want false")
	}
}

// TestReleasesCarryInstallFacts: the releases answer carries the install facts
// of the service, and an empty list of hosts is an empty list, not null.
func TestReleasesCarryInstallFacts(t *testing.T) {
	stub := &stubEngineInstalls{releases: apitypes.EngineReleases{Engine: "vllm"}}
	h := newHarness(t, func(o *Options) { o.Services.EngineInstalls = stub })
	get := func() string {
		rec := h.serve(request(http.MethodGet, "/api/v1/engines/vllm/releases", withBearer(h.token), withHost(h.host)))
		wantStatus(t, rec, http.StatusOK)
		return rec.Body.String()
	}
	const none = `"install":{"advanced":false,"needs_confirm":false,"download_bytes":0,"disk_bytes":0,"minutes":0,"hosts":[],"unpinned_packages":false}`
	if body := get(); !strings.Contains(body, none) {
		t.Errorf("releases body lacks %s: %s", none, body)
	}

	stub.releases.Install = apitypes.EngineInstallFacts{Advanced: true, NeedsConfirm: true, Hosts: []string{"github.com"}, UnpinnedPackages: true}
	const some = `"install":{"advanced":true,"needs_confirm":true,"download_bytes":0,"disk_bytes":0,"minutes":0,"hosts":["github.com"],"unpinned_packages":true}`
	if body := get(); !strings.Contains(body, some) {
		t.Errorf("releases body lacks %s: %s", some, body)
	}
}

// TestInstallStillNeedsLocalSession: a session that was made from another
// machine cannot start an install, even with confirm: true, and the service is
// not asked.
func TestInstallStillNeedsLocalSession(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubEngineInstalls{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.EngineInstalls = stub })
	network := h.signInFrom(testRemote)
	install := request(http.MethodPost, "/api/v1/engines/vllm/installs", withBearer(network), withRemote(testRemote),
		withJSON(`{"version":"0.2.2","confirm":true}`))
	wantError(t, h.serveBelowTransport(install), http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	if len(stub.calls) != 0 {
		t.Errorf("calls = %q, want none", stub.calls)
	}
}

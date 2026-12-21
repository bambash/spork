package api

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

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/gateway"
)

// stubGatewayKeys is the key service of a test. Without err every call
// works. Invented values.
type stubGatewayKeys struct {
	mu      sync.Mutex
	list    []apitypes.GatewayKey
	err     error
	created []apitypes.GatewayKeyCreateRequest
	revoked []string
}

var _ GatewayKeys = (*stubGatewayKeys)(nil)

var stubCreatedAt = time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)

func (s *stubGatewayKeys) ListKeys(context.Context) ([]apitypes.GatewayKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list), s.err
}

func (s *stubGatewayKeys) CreateKey(_ context.Context, req apitypes.GatewayKeyCreateRequest) (apitypes.GatewayKeyCreated, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.created = append(s.created, req)
	if s.err != nil {
		return apitypes.GatewayKeyCreated{}, s.err
	}
	key := apitypes.GatewayKey{ID: "a1b2c3d4e5f6", Name: req.Name, Scope: req.Scope, CreatedAt: stubCreatedAt}
	return apitypes.GatewayKeyCreated{Key: key, Value: "example-value-not-a-key"}, nil
}

func (s *stubGatewayKeys) RevokeKey(_ context.Context, id string) (apitypes.GatewayKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revoked = append(s.revoked, id)
	if s.err != nil {
		return apitypes.GatewayKey{}, s.err
	}
	return apitypes.GatewayKey{ID: id, Name: "ci-runner", Scope: apitypes.GatewayScopeInference, CreatedAt: stubCreatedAt}, nil
}

func (s *stubGatewayKeys) requests() ([]apitypes.GatewayKeyCreateRequest, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.created), slices.Clone(s.revoked)
}

func TestGatewayKeyRoutesWithoutTheService(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodGet, "/api/v1/gateway/keys", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/gateway/keys", withBearer(h.token), withHost(h.host),
			withJSON(`{"name":"ci-runner","scope":"inference"}`)),
		request(http.MethodDelete, "/api/v1/gateway/keys/a1b2c3d4e5f6", withBearer(h.token), withHost(h.host)),
	} {
		rec := h.serve(req)
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != gatewayKeysFeature {
			t.Errorf("%s %s: detail %v, want feature %s", req.Method, req.URL.Path, info.Detail, gatewayKeysFeature)
		}
	}
}

func TestGatewayKeyRoutes(t *testing.T) {
	stub := &stubGatewayKeys{list: []apitypes.GatewayKey{
		{ID: "a1b2c3d4e5f6", Name: "ci-runner", Scope: apitypes.GatewayScopeInference, CreatedAt: stubCreatedAt},
	}}
	h := newHarness(t, func(o *Options) { o.Services.GatewayKeys = stub })

	rec := h.serve(request(http.MethodGet, "/api/v1/gateway/keys", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	list := decode[apitypes.GatewayKeyList](t, rec)
	if len(list.Keys) != 1 || list.Keys[0].ID != "a1b2c3d4e5f6" {
		t.Fatalf("keys = %+v, want the one stub key", list.Keys)
	}
	if strings.Contains(rec.Body.String(), `"value"`) {
		t.Fatalf("the list holds a value: %s", rec.Body.String())
	}

	stub.mu.Lock()
	stub.list = nil
	stub.mu.Unlock()
	rec = h.serve(request(http.MethodGet, "/api/v1/gateway/keys", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"keys":[]}` {
		t.Fatalf("empty list body = %s, want {\"keys\":[]}", got)
	}

	rec = h.serve(request(http.MethodPost, "/api/v1/gateway/keys", withBearer(h.token), withHost(h.host),
		withJSON(`{"name":"ci-runner","scope":"inference+models"}`)))
	wantStatus(t, rec, http.StatusCreated)
	created := decode[apitypes.GatewayKeyCreated](t, rec)
	if created.Value != "example-value-not-a-key" {
		t.Fatalf("value = %q", created.Value)
	}
	if reqs, _ := stub.requests(); len(reqs) != 1 || reqs[0].Name != "ci-runner" || reqs[0].Scope != "inference+models" {
		t.Fatalf("create requests = %+v", reqs)
	}

	rec = h.serve(request(http.MethodDelete, "/api/v1/gateway/keys/a1b2c3d4e5f6", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if _, revoked := stub.requests(); !slices.Equal(revoked, []string{"a1b2c3d4e5f6"}) {
		t.Fatalf("revoked = %v", revoked)
	}
}

func TestGatewayKeyErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		method string
		path   string
		status int
		code   string
		field  string
	}{
		{
			"a bad name",
			&gateway.Error{Code: gateway.CodeKeyNameInvalid, Message: "m"},
			http.MethodPost, "/api/v1/gateway/keys", http.StatusBadRequest, "key_name_invalid", "name",
		},
		{
			"a bad scope",
			&gateway.Error{Code: gateway.CodeKeyScopeInvalid, Message: "m"},
			http.MethodPost, "/api/v1/gateway/keys", http.StatusBadRequest, "key_scope_invalid", "scope",
		},
		{
			"an unknown key",
			&gateway.Error{Code: gateway.CodeKeyNotFound, Message: "m"},
			http.MethodDelete, "/api/v1/gateway/keys/a1b2c3d4e5f6", http.StatusNotFound, "key_not_found", "",
		},
		{
			"the last key on the LAN",
			&gateway.Error{Code: gateway.CodeKeyLastOnLAN, Message: "m"},
			http.MethodDelete, "/api/v1/gateway/keys/a1b2c3d4e5f6", http.StatusConflict, "key_last_on_lan", "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &stubGatewayKeys{err: tt.err}
			h := newHarness(t, func(o *Options) { o.Services.GatewayKeys = stub })
			body := withJSON(`{"name":"ci-runner","scope":"inference"}`)
			rec := h.serve(request(tt.method, tt.path, withBearer(h.token), withHost(h.host), body))
			info := wantError(t, rec, tt.status, tt.code)
			if tt.field != "" && info.Detail["field"] != tt.field {
				t.Errorf("detail field = %v, want %s", info.Detail["field"], tt.field)
			}
			if tt.field == "" && len(info.Detail) != 0 {
				t.Errorf("detail = %v, want none", info.Detail)
			}
		})
	}

	stub := &stubGatewayKeys{err: errors.New("disk is gone")}
	h := newHarness(t, func(o *Options) { o.Services.GatewayKeys = stub })
	rec := h.serve(request(http.MethodGet, "/api/v1/gateway/keys", withBearer(h.token), withHost(h.host)))
	wantError(t, rec, http.StatusInternalServerError, "internal_error")
	if strings.Contains(rec.Body.String(), "disk is gone") {
		t.Fatalf("the answer shows the cause: %s", rec.Body.String())
	}
	var sink json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &sink); err != nil {
		t.Fatalf("the answer is not JSON: %v", err)
	}
}

// TestANetworkSessionCannotCreateOrRevokeAKey: a key of the gateway lets a
// program connect, so only this machine makes or revokes one. A network
// session may list the keys.
func TestANetworkSessionCannotCreateOrRevokeAKey(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubGatewayKeys{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.GatewayKeys = stub })
	network := h.signInFrom(testRemote)
	local := h.signInFrom("127.0.0.1:4000")

	routes := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/gateway/keys", `{"name":"ci-runner","scope":"inference"}`},
		{http.MethodDelete, "/api/v1/gateway/keys/a1b2c3d4e5f6", ""},
	}
	for _, tt := range routes {
		rec := h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(network), withRemote(testRemote)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	}
	if created, revoked := stub.requests(); len(created) != 0 || len(revoked) != 0 {
		t.Errorf("the service got %d creates and %d revokes, want none", len(created), len(revoked))
	}
	get := h.serveBelowTransport(request(http.MethodGet, "/api/v1/gateway/keys", withBearer(network), withRemote(testRemote)))
	wantStatus(t, get, http.StatusOK)

	for _, tt := range routes {
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(h.token), withHost(h.host))))
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(local), withRemote("127.0.0.1:4000"))))
	}
}

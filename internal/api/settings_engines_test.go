package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// stubEngineFolders is the engine folders service of a test. It records the
// requests, and gives the answers that the test sets.
type stubEngineFolders struct {
	mu  sync.Mutex
	out apitypes.EngineFolders
	err error
	got []apitypes.EngineFoldersRequest
}

var _ EngineFolders = (*stubEngineFolders)(nil)

func (s *stubEngineFolders) EngineFolders(context.Context) (apitypes.EngineFolders, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out, s.err
}

func (s *stubEngineFolders) ApplyEngineFolders(_ context.Context, req apitypes.EngineFoldersRequest) (apitypes.EngineFolders, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, req)
	return s.out, s.err
}

// requests returns a copy of the requests that the service got.
func (s *stubEngineFolders) requests() []apitypes.EngineFoldersRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]apitypes.EngineFoldersRequest(nil), s.got...)
}

// engineFoldersBody is a body of PUT /api/v1/settings/engines. Invented paths.
const engineFoldersBody = `{"dirs":["/engines/basalt"]}`

// newEngineFoldersHarness builds a server whose engine folders service is a
// stub.
func newEngineFoldersHarness(t *testing.T) (*harness, *stubEngineFolders) {
	t.Helper()
	stub := &stubEngineFolders{out: apitypes.EngineFolders{Dirs: []string{"/engines/basalt"}}}
	return newHarness(t, func(o *Options) { o.Services.EngineFolders = stub }), stub
}

func TestEngineFoldersRoutesWithoutTheService(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodGet, "/api/v1/settings/engines", withBearer(h.token), withHost(h.host)),
		request(http.MethodPut, "/api/v1/settings/engines", withBearer(h.token), withHost(h.host), withJSON(engineFoldersBody)),
	} {
		rec := h.serve(req)
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != "engine_folders" {
			t.Errorf("detail = %v, want the feature engine_folders", info.Detail)
		}
	}
}

func TestEngineFoldersRoutesNeedASignIn(t *testing.T) {
	h, stub := newEngineFoldersHarness(t)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		rec := h.serve(request(method, "/api/v1/settings/engines", withHost(h.host), withJSON(engineFoldersBody)))
		wantError(t, rec, http.StatusUnauthorized, "unauthorized")
	}
	if got := stub.requests(); len(got) != 0 {
		t.Errorf("the service got %v, want no request", got)
	}
}

func TestEngineFoldersTakeTheSessionOfAWorkbench(t *testing.T) {
	h, _ := newEngineFoldersHarness(t)
	session := h.signIn()
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/engines", withBearer(session), withHeader("Origin", testOrigin)))
	wantStatus(t, rec, http.StatusOK)
	rec = h.serve(request(http.MethodPut, "/api/v1/settings/engines", withBearer(session), withHeader("Origin", testOrigin),
		withJSON(engineFoldersBody)))
	wantStatus(t, rec, http.StatusOK)
}

// TestANetworkSessionCannotChangeTheEngineFolders: an engine folder names
// programs that Spork starts, so only this machine may change the list. A
// network session may read it.
func TestANetworkSessionCannotChangeTheEngineFolders(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubEngineFolders{out: apitypes.EngineFolders{Dirs: []string{"/engines/basalt"}}}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.EngineFolders = stub })
	network := h.signInFrom(testRemote)

	put := request(http.MethodPut, "/api/v1/settings/engines", withBearer(network), withRemote(testRemote),
		withJSON(engineFoldersBody))
	wantError(t, h.serveBelowTransport(put), http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	if got := stub.requests(); len(got) != 0 {
		t.Errorf("ApplyEngineFolders got %d requests, want none", len(got))
	}

	get := h.serveBelowTransport(request(http.MethodGet, "/api/v1/settings/engines", withBearer(network), withRemote(testRemote)))
	wantStatus(t, get, http.StatusOK)
}

func TestEngineFoldersGet(t *testing.T) {
	h, stub := newEngineFoldersHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/engines", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if got := decode[apitypes.EngineFolders](t, rec); !reflect.DeepEqual(got, stub.out) {
		t.Errorf("folders = %+v, want %+v", got, stub.out)
	}
}

func TestEngineFoldersPutPassesTheBody(t *testing.T) {
	h, stub := newEngineFoldersHarness(t)
	rec := h.serve(request(http.MethodPut, "/api/v1/settings/engines", withBearer(h.token), withHost(h.host),
		withJSON(engineFoldersBody)))
	wantStatus(t, rec, http.StatusOK)
	want := []apitypes.EngineFoldersRequest{{Dirs: []string{"/engines/basalt"}}}
	if got := stub.requests(); !reflect.DeepEqual(got, want) {
		t.Errorf("the service got %v, want %v", got, want)
	}

	// The route takes the folders and nothing else.
	rec = h.serve(request(http.MethodPut, "/api/v1/settings/engines", withBearer(h.token), withHost(h.host),
		withJSON(`{"dirs":[],"install":true}`)))
	wantError(t, rec, http.StatusBadRequest, "invalid_json")
	if got := stub.requests(); len(got) != 1 {
		t.Errorf("the service got %d requests, want 1", len(got))
	}
}

func TestEngineFoldersErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
		field  string
	}{
		{
			"a folder that is not a full path",
			config.Problem{Code: config.CodePathNotAbsolute, Key: "engines.dirs", Message: "m"},
			http.StatusBadRequest, "path_not_absolute", "dirs",
		},
		{
			"a folder that does not exist",
			config.Problem{Code: apitypes.CodeFolderNotFound, Key: "engines.dirs", Message: "m"},
			http.StatusBadRequest, "folder_not_found", "dirs",
		},
		{
			"a folder given twice, with another problem after it",
			errors.Join(
				config.Problem{Code: apitypes.CodeFolderRepeated, Key: "engines.dirs", Message: "m"},
				config.Problem{Code: apitypes.CodeFolderNotFound, Key: "engines.dirs", Message: "m"},
			),
			http.StatusBadRequest, "folder_repeated", "dirs",
		},
		{
			"a problem of another setting",
			config.Problem{Code: config.CodeInvalidFile, Message: "m"},
			http.StatusInternalServerError, "invalid_file", "",
		},
		{
			"a file that cannot be written",
			fmt.Errorf("save: %w", config.Problem{Code: config.CodeFileUnwritable, Message: "m"}),
			http.StatusInternalServerError, "file_unwritable", "",
		},
		{
			"a failure of the daemon",
			errors.New("boom"),
			http.StatusInternalServerError, "internal_error", "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stub := newEngineFoldersHarness(t)
			stub.mu.Lock()
			stub.err = tt.err
			stub.mu.Unlock()
			rec := h.serve(request(http.MethodPut, "/api/v1/settings/engines", withBearer(h.token), withHost(h.host),
				withJSON(engineFoldersBody)))
			info := wantError(t, rec, tt.status, tt.code)
			field, has := info.Detail["field"]
			switch {
			case tt.field != "" && field != tt.field:
				t.Errorf("detail.field = %v, want %s", field, tt.field)
			case tt.field == "" && has:
				t.Errorf("detail.field = %v, want no field", field)
			}
		})
	}
}

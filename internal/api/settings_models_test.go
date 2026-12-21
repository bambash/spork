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

// stubModelFolders is the model folders service of a test. It records the
// requests, and gives the answers that the test sets.
type stubModelFolders struct {
	mu  sync.Mutex
	out apitypes.ModelFolders
	err error
	got []apitypes.ModelFoldersRequest
}

var _ ModelFolders = (*stubModelFolders)(nil)

func (s *stubModelFolders) ModelFolders(context.Context) (apitypes.ModelFolders, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out, s.err
}

func (s *stubModelFolders) ApplyModelFolders(_ context.Context, req apitypes.ModelFoldersRequest) (apitypes.ModelFolders, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, req)
	return s.out, s.err
}

// requests returns a copy of the requests that the service got.
func (s *stubModelFolders) requests() []apitypes.ModelFoldersRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]apitypes.ModelFoldersRequest(nil), s.got...)
}

// foldersBody is a body of PUT /api/v1/settings/models. Invented paths.
const foldersBody = `{"dir":"/models/main","extra_dirs":["/models/more"]}`

// newModelFoldersHarness builds a server whose model folders service is a
// stub.
func newModelFoldersHarness(t *testing.T) (*harness, *stubModelFolders) {
	t.Helper()
	stub := &stubModelFolders{out: apitypes.ModelFolders{Dir: "/models/main", ExtraDirs: []string{"/models/more"}}}
	return newHarness(t, func(o *Options) { o.Services.ModelFolders = stub }), stub
}

func TestModelFoldersRoutesWithoutTheService(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodGet, "/api/v1/settings/models", withBearer(h.token), withHost(h.host)),
		request(http.MethodPut, "/api/v1/settings/models", withBearer(h.token), withHost(h.host), withJSON(foldersBody)),
	} {
		rec := h.serve(req)
		info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != "model_folders" {
			t.Errorf("detail = %v, want the feature model_folders", info.Detail)
		}
	}
}

func TestModelFoldersRoutesNeedASignIn(t *testing.T) {
	h, stub := newModelFoldersHarness(t)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		rec := h.serve(request(method, "/api/v1/settings/models", withHost(h.host), withJSON(foldersBody)))
		wantError(t, rec, http.StatusUnauthorized, "unauthorized")
	}
	if got := stub.requests(); len(got) != 0 {
		t.Errorf("the service got %v, want no request", got)
	}
}

func TestModelFoldersTakeTheSessionOfAWorkbench(t *testing.T) {
	h, _ := newModelFoldersHarness(t)
	session := h.signIn()
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/models", withBearer(session), withHeader("Origin", testOrigin)))
	wantStatus(t, rec, http.StatusOK)
	rec = h.serve(request(http.MethodPut, "/api/v1/settings/models", withBearer(session), withHeader("Origin", testOrigin),
		withJSON(foldersBody)))
	wantStatus(t, rec, http.StatusOK)
}

// TestANetworkSessionCannotChangeTheModelFolders: the model folders say where
// Spork reads and writes on the disk, so only this machine may change them. A
// network session may read them.
func TestANetworkSessionCannotChangeTheModelFolders(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubModelFolders{out: apitypes.ModelFolders{Dir: "/models/main", ExtraDirs: []string{"/models/more"}}}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.ModelFolders = stub })
	network := h.signInFrom(testRemote)

	put := request(http.MethodPut, "/api/v1/settings/models", withBearer(network), withRemote(testRemote),
		withJSON(foldersBody))
	wantError(t, h.serve(put), http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	if got := stub.requests(); len(got) != 0 {
		t.Errorf("ApplyModelFolders got %d requests, want none", len(got))
	}

	get := h.serve(request(http.MethodGet, "/api/v1/settings/models", withBearer(network), withRemote(testRemote)))
	wantStatus(t, get, http.StatusOK)
}

func TestModelFoldersGet(t *testing.T) {
	h, stub := newModelFoldersHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/models", withBearer(h.token), withHost(h.host)))
	wantStatus(t, rec, http.StatusOK)
	if got := decode[apitypes.ModelFolders](t, rec); !reflect.DeepEqual(got, stub.out) {
		t.Errorf("folders = %+v, want %+v", got, stub.out)
	}
}

func TestModelFoldersPutPassesTheBody(t *testing.T) {
	h, stub := newModelFoldersHarness(t)
	rec := h.serve(request(http.MethodPut, "/api/v1/settings/models", withBearer(h.token), withHost(h.host),
		withJSON(foldersBody)))
	wantStatus(t, rec, http.StatusOK)
	want := []apitypes.ModelFoldersRequest{{Dir: "/models/main", ExtraDirs: []string{"/models/more"}}}
	if got := stub.requests(); !reflect.DeepEqual(got, want) {
		t.Errorf("the service got %v, want %v", got, want)
	}

	// The route takes the folders and nothing else.
	rec = h.serve(request(http.MethodPut, "/api/v1/settings/models", withBearer(h.token), withHost(h.host),
		withJSON(`{"dir":"","extra_dirs":[],"scan":true}`)))
	wantError(t, rec, http.StatusBadRequest, "invalid_json")
	if got := stub.requests(); len(got) != 1 {
		t.Errorf("the service got %d requests, want 1", len(got))
	}
}

func TestModelFoldersErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
		field  string
	}{
		{
			"a main folder that is not a full path",
			config.Problem{Code: config.CodePathNotAbsolute, Key: "models.dir", Message: "m"},
			http.StatusBadRequest, "path_not_absolute", "dir",
		},
		{
			"a folder that does not exist",
			config.Problem{Code: apitypes.CodeFolderNotFound, Key: "models.extra_dirs", Message: "m"},
			http.StatusBadRequest, "folder_not_found", "extra_dirs",
		},
		{
			"a folder given twice, with another problem beside it",
			errors.Join(
				config.Problem{Code: apitypes.CodeFolderRepeated, Key: "models.extra_dirs", Message: "m"},
				config.Problem{Code: config.CodePathNotAbsolute, Key: "models.dir", Message: "m"},
			),
			http.StatusBadRequest, "folder_repeated", "extra_dirs",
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
			h, stub := newModelFoldersHarness(t)
			stub.mu.Lock()
			stub.err = tt.err
			stub.mu.Unlock()
			rec := h.serve(request(http.MethodPut, "/api/v1/settings/models", withBearer(h.token), withHost(h.host),
				withJSON(foldersBody)))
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

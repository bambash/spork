package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/models"
)

// fakeModelDelete records the calls of the delete routes.
type fakeModelDelete struct {
	err   error
	id    string
	token string
}

func (f *fakeModelDelete) PreviewDelete(_ context.Context, id string) (apitypes.ModelDeletePreview, error) {
	f.id = id
	return apitypes.ModelDeletePreview{Model: id, Token: "example-token"}, f.err
}

func (f *fakeModelDelete) DeleteModel(_ context.Context, id, token string) (apitypes.ModelDeleteResult, error) {
	f.id, f.token = id, token
	return apitypes.ModelDeleteResult{Model: id}, f.err
}

func modelDeleteHarness(t *testing.T, service ModelDelete) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) { o.Services.ModelDelete = service })
}

// deleteRoute is the delete route of an invented model.
const deleteRoute = "/api/v1/library/gguf-tern-9b-0a1b2c3d/delete"

func TestModelDeleteWithoutTheServiceIsNotAvailable(t *testing.T) {
	h := newHarness(t)
	for _, req := range []*http.Request{
		request(http.MethodPost, deleteRoute+"/preview", withBearer(h.token)),
		request(http.MethodPost, deleteRoute, withBearer(h.token), withJSON(`{"token":"x"}`)),
	} {
		got := wantError(t, h.serve(req), http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
		if got.Detail["feature"] != "model_delete" {
			t.Errorf("detail = %v, want the feature model_delete", got.Detail)
		}
	}
}

func TestModelDeletePreviewAnswers(t *testing.T) {
	fake := &fakeModelDelete{}
	h := modelDeleteHarness(t, fake)
	rec := h.serve(request(http.MethodPost, deleteRoute+"/preview", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.ModelDeletePreview](t, rec)
	if fake.id != "gguf-tern-9b-0a1b2c3d" || got.Token != "example-token" {
		t.Errorf("preview = %+v for the ID %q, want the fake answer", got, fake.id)
	}
	if got.Paths == nil {
		t.Error("the paths are null, want an empty list")
	}
}

func TestModelDeletePassesTheIDAndTheToken(t *testing.T) {
	fake := &fakeModelDelete{}
	h := modelDeleteHarness(t, fake)
	rec := h.serve(request(http.MethodPost, deleteRoute, withBearer(h.token), withJSON(`{"token":"example-token"}`)))
	wantStatus(t, rec, http.StatusOK)
	if fake.id != "gguf-tern-9b-0a1b2c3d" || fake.token != "example-token" {
		t.Errorf("delete got id %q, token %q", fake.id, fake.token)
	}
	if got := decode[apitypes.ModelDeleteResult](t, rec); got.Deleted == nil {
		t.Error("the deleted paths are null, want an empty list")
	}
}

func TestModelDeleteRefusesAPathInTheBody(t *testing.T) {
	fake := &fakeModelDelete{}
	h := modelDeleteHarness(t, fake)
	rec := h.serve(request(http.MethodPost, deleteRoute, withBearer(h.token),
		withJSON(`{"token":"x","path":"/elsewhere"}`)))
	wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidJSON)
	if fake.id != "" {
		t.Error("the service ran for a body with a field that the route does not know")
	}
}

func TestModelDeleteErrorsKeepTheirCodes(t *testing.T) {
	// The preview never answers model_delete_stale: only the delete compares
	// the files with the preview. So that code goes through the delete alone.
	tests := []struct {
		code    string
		status  int
		preview bool
	}{
		{apitypes.CodeModelNotFound, http.StatusNotFound, true},
		{apitypes.CodeModelNotManaged, http.StatusConflict, true},
		{apitypes.CodeModelInUse, http.StatusConflict, true},
		{apitypes.CodeModelDownloading, http.StatusConflict, true},
		{apitypes.CodeModelPathLink, http.StatusConflict, true},
		{apitypes.CodeModelPathOutside, http.StatusConflict, true},
		{apitypes.CodeModelDeleteStale, http.StatusConflict, false},
		{apitypes.CodeModelDeleteTooLarge, http.StatusConflict, true},
		{apitypes.CodeModelHoldsAnother, http.StatusConflict, true},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			h := modelDeleteHarness(t, &fakeModelDelete{err: &models.Error{Code: tt.code, Message: "Example message."}})
			if tt.preview {
				wantError(t, h.serve(request(http.MethodPost, deleteRoute+"/preview", withBearer(h.token))), tt.status, tt.code)
			}
			wantError(t, h.serve(request(http.MethodPost, deleteRoute, withBearer(h.token), withJSON(`{"token":"x"}`))),
				tt.status, tt.code)
		})
	}
}

func TestModelDeleteIncompleteNamesThePathsThatRemain(t *testing.T) {
	fake := &fakeModelDelete{err: &models.Error{Code: apitypes.CodeModelDeleteIncomplete, Message: "Example message.",
		Remaining: []string{"/models/main/tern-9b.gguf"}}}
	h := modelDeleteHarness(t, fake)
	rec := h.serve(request(http.MethodPost, deleteRoute, withBearer(h.token), withJSON(`{"token":"x"}`)))
	got := wantError(t, rec, http.StatusInternalServerError, apitypes.CodeModelDeleteIncomplete)
	remaining, ok := got.Detail[apitypes.ModelDeleteDetailRemaining].([]any)
	if !ok || len(remaining) != 1 || remaining[0] != "/models/main/tern-9b.gguf" {
		t.Errorf("detail = %v, want the remaining path", got.Detail)
	}
}

// fakeModelStorage answers the storage route.
type fakeModelStorage struct {
	out apitypes.LibraryStorage
	err error
}

func (f *fakeModelStorage) Storage(context.Context) (apitypes.LibraryStorage, error) {
	return f.out, f.err
}

// storageRoute is the route of the storage view.
const storageRoute = "/api/v1/library/storage"

func TestLibraryStorageWithoutTheServiceIsNotAvailable(t *testing.T) {
	h := newHarness(t)
	got := wantError(t, h.serve(request(http.MethodGet, storageRoute, withBearer(h.token))),
		http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if got.Detail["feature"] != "model_storage" {
		t.Errorf("detail = %v, want the feature model_storage", got.Detail)
	}
}

func TestLibraryStorageAnswersWithListsThatAreNeverNull(t *testing.T) {
	fake := &fakeModelStorage{out: apitypes.LibraryStorage{
		Folders: []apitypes.StorageFolder{{Path: "/models/main", Managed: true}},
	}}
	h := newHarness(t, func(o *Options) { o.Services.ModelStorage = fake })
	rec := h.serve(request(http.MethodGet, storageRoute, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	for _, want := range []string{`"duplicates":[]`, `"models":[]`, `"free_bytes":null`, `"path":"/models/main"`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer %s holds no %s", body, want)
		}
	}
}

func TestLibraryStorageFailureIsAnInternalError(t *testing.T) {
	fake := &fakeModelStorage{err: errors.New("example failure")}
	h := newHarness(t, func(o *Options) { o.Services.ModelStorage = fake })
	wantError(t, h.serve(request(http.MethodGet, storageRoute, withBearer(h.token))),
		http.StatusInternalServerError, apitypes.CodeInternalError)
}

// fakeModelNotes answers the notes route.
type fakeModelNotes struct {
	out apitypes.LibraryNotes
	err error
}

func (f *fakeModelNotes) Notes(context.Context) (apitypes.LibraryNotes, error) {
	return f.out, f.err
}

// notesRoute is the route of the notes of the model folders.
const notesRoute = "/api/v1/library/notes"

func TestLibraryNotesWithoutTheServiceIsNotAvailable(t *testing.T) {
	h := newHarness(t)
	got := wantError(t, h.serve(request(http.MethodGet, notesRoute, withBearer(h.token))),
		http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if got.Detail["feature"] != "model_notes" {
		t.Errorf("detail = %v, want the feature model_notes", got.Detail)
	}
}

func TestLibraryNotesAnswersWithAListThatIsNeverNull(t *testing.T) {
	fake := &fakeModelNotes{out: apitypes.LibraryNotes{UnlistedCount: 0}}
	h := newHarness(t, func(o *Options) { o.Services.ModelNotes = fake })
	rec := h.serve(request(http.MethodGet, notesRoute, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if !strings.Contains(body, `"unlisted":[]`) || !strings.Contains(body, `"unlisted_count":0`) {
		t.Errorf("answer %s holds no empty list and a zero count", body)
	}
	if !strings.Contains(body, `"slow_folders":[]`) {
		t.Errorf("answer %s holds no empty list of slow folders", body)
	}
}

func TestLibraryNotesAnswersTheItemsWithTheirReason(t *testing.T) {
	fake := &fakeModelNotes{out: apitypes.LibraryNotes{
		Unlisted:      []apitypes.UnlistedEntry{{Folder: "/models/main", Name: "linked-repo", Reason: apitypes.UnlistedLink}},
		UnlistedCount: 1,
	}}
	h := newHarness(t, func(o *Options) { o.Services.ModelNotes = fake })
	rec := h.serve(request(http.MethodGet, notesRoute, withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	for _, want := range []string{`"name":"linked-repo"`, `"reason":"link"`, `"unlisted_count":1`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer %s holds no %s", body, want)
		}
	}
}

func TestLibraryNotesFailureIsAnInternalError(t *testing.T) {
	fake := &fakeModelNotes{err: errors.New("example failure")}
	h := newHarness(t, func(o *Options) { o.Services.ModelNotes = fake })
	wantError(t, h.serve(request(http.MethodGet, notesRoute, withBearer(h.token))),
		http.StatusInternalServerError, apitypes.CodeInternalError)
}

func TestLibraryNotesNeedsASession(t *testing.T) {
	fake := &fakeModelNotes{}
	h := newHarness(t, func(o *Options) { o.Services.ModelNotes = fake })
	rec := h.serve(request(http.MethodGet, notesRoute))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status without a session = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

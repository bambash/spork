package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// TestWriteFailureNamesAFileThatWasNotRead: a change that a file which cannot be
// read refused answers 503 with the code and the name of the file. The body holds
// no path of the home folder.
func TestWriteFailureNamesAFileThatWasNotRead(t *testing.T) {
	// The home folder is in the path of the cause and in the text of the wrapping
	// error, so the body would hold it if the mapping copied either.
	home := t.TempDir()
	path := filepath.Join(home, "state", "prep.json")
	cause := &store.NotReadError{File: `state\prep.json`, Err: &fs.PathError{Op: "open", Path: path, Err: errors.New("held by another program")}}
	rec := httptest.NewRecorder()
	writeFailure(rec, fmt.Errorf("write the prep state at %s: %w", path, cause), "The prep state could not be saved.")

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var body apitypes.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("the body is not an error answer: %v", err)
	}
	if body.Error.Code != apitypes.CodeStateUnreadable {
		t.Errorf("code = %q, want %q", body.Error.Code, apitypes.CodeStateUnreadable)
	}
	if got := body.Error.Detail["file"]; got != `state\prep.json` {
		t.Errorf("detail file = %v, want the name of the file", got)
	}
	if !strings.Contains(body.Error.Message, "did not do this") || !strings.Contains(body.Error.Message, "Do not delete the file.") {
		t.Errorf("message = %q, want the message of the plan", body.Error.Message)
	}
	if strings.Contains(rec.Body.String(), home) {
		t.Error("the body holds a folder of the home")
	}
}

// TestWriteFailureKeepsTheInternalCodeForOtherErrors: an error that is not a file
// that cannot be read keeps the answer that it had.
func TestWriteFailureKeepsTheInternalCodeForOtherErrors(t *testing.T) {
	rec := httptest.NewRecorder()
	writeFailure(rec, errors.New("invented failure"), "The thing failed.")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if !strings.Contains(rec.Body.String(), apitypes.CodeInternalError) {
		t.Errorf("body = %q, want the internal code", rec.Body.String())
	}
}

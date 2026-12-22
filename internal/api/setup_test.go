package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

const setupPath = "/api/v1/setup"

// getSetup reads the setup state with the admin token.
func getSetup(t *testing.T, h *harness) apitypes.SetupState {
	t.Helper()
	rec := h.serve(request(http.MethodGet, setupPath, withBearer(h.token), withRemote(testLocal)))
	wantStatus(t, rec, http.StatusOK)
	return decodeSetup(t, rec)
}

// putSetup replaces the setup state with a body and returns the answer.
func putSetup(t *testing.T, h *harness, body string) *httptest.ResponseRecorder {
	t.Helper()
	return h.serve(requestWithBody(http.MethodPut, setupPath, body, withBearer(h.token), withRemote(testLocal)))
}

// decodeSetup reads the state of an answer that has the status 200.
func decodeSetup(t *testing.T, rec *httptest.ResponseRecorder) apitypes.SetupState {
	t.Helper()
	var state apitypes.SetupState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatalf("decode the setup state %s: %v", rec.Body.String(), err)
	}
	return state
}

// setupFileOf returns the path of the setup state file of a harness.
func setupFileOf(h *harness) string {
	return filepath.Join(h.layout.StateDir(), setupFileName)
}

// A setup file that cannot be read keeps its bytes. Setup shows no choice, and
// a save answers 503 with the file's name. The save goes through when the file
// can be read.
func TestSetupSaveKeepsAFileThatCannotBeRead(t *testing.T) {
	first := newHarness(t)
	wantStatus(t, putSetup(t, first, `{"finished":true}`), http.StatusOK)
	path := setupFileOf(first)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var held atomic.Bool
	held.Store(true)
	h := newHarnessIn(t, first.layout, func(o *Options) { o.seams = storeSeams{read: heldStoreReads(&held)} })
	if got := getSetup(t, h); got.Finished {
		t.Error("setup shows a choice from a file that cannot be read")
	}
	info := wantError(t, putSetup(t, h, `{"replied":true}`), http.StatusServiceUnavailable, apitypes.CodeStateUnreadable)
	if got := info.Detail["file"]; got != filepath.Join("state", "setup.json") {
		t.Errorf("detail.file = %v, want the file in the home folder", got)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, before) {
		t.Error("a save changed the setup file while it cannot be read")
	}

	held.Store(false)
	h.clock.Advance(2 * time.Second)
	wantStatus(t, putSetup(t, h, `{"replied":true}`), http.StatusOK)
	if got, _ := os.ReadFile(path); bytes.Equal(got, before) {
		t.Error("the save did not write the file when it can be read")
	}
}

// A save whose write fails answers 500 on every system. The state folder exists,
// and the test fails the write.
func TestSetupSaveAnswersAFailedWrite(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.seams = storeSeams{beforeWrite: func() error { return errors.New("the write is held") }}
	})
	info := wantError(t, putSetup(t, h, `{"replied":true}`), http.StatusInternalServerError, apitypes.CodeInternalError)
	if !strings.HasPrefix(info.Message, "Spork could not save the setup state.") {
		t.Errorf("message = %q, want the save failure", info.Message)
	}
}

func TestSetupGetWithoutFile(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodGet, setupPath, withBearer(h.token), withRemote(testLocal)))
	wantStatus(t, rec, http.StatusOK)
	for _, want := range []string{`"skipped":[]`, `"updated_at":null`, `"dismissed":false`, `"finished":false`, `"replied":false`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("the empty state %s lacks %s", rec.Body.String(), want)
		}
	}
	if _, err := os.Stat(setupFileOf(h)); !os.IsNotExist(err) {
		t.Errorf("GET wrote a file: %v", err)
	}
}

func TestSetupPutThenGet(t *testing.T) {
	h := newHarness(t)
	rec := putSetup(t, h, `{"dismissed":false,"finished":false,"replied":true,"skipped":["folder"]}`)
	wantStatus(t, rec, http.StatusOK)
	saved := decodeSetup(t, rec)
	if !saved.Replied || saved.Dismissed || saved.Finished {
		t.Errorf("the answer of PUT = %+v, want replied only", saved)
	}
	if want := h.clock.Now().UTC().Format("2006-01-02T15:04:05Z07:00"); saved.UpdatedAt == nil || *saved.UpdatedAt != want {
		t.Errorf("updated_at = %v, want %s", saved.UpdatedAt, want)
	}
	if got := getSetup(t, h); !reflect.DeepEqual(got, saved) {
		t.Errorf("GET after PUT = %+v, want %+v", got, saved)
	}
}

func TestSetupSurvivesRestart(t *testing.T) {
	h := newHarness(t)
	rec := putSetup(t, h, `{"dismissed":true,"finished":false,"replied":false,"skipped":["engine","connect"]}`)
	wantStatus(t, rec, http.StatusOK)
	saved := decodeSetup(t, rec)

	restarted := newHarnessIn(t, h.layout)
	if got := getSetup(t, restarted); !reflect.DeepEqual(got, saved) {
		t.Errorf("a new server reads %+v, want %+v", got, saved)
	}
}

func TestSetupFileHoldsItsVersion(t *testing.T) {
	h := newHarness(t)
	wantStatus(t, putSetup(t, h, `{"finished":true}`), http.StatusOK)
	data, err := os.ReadFile(setupFileOf(h))
	if err != nil {
		t.Fatalf("read the setup state file: %v", err)
	}
	var file map[string]any
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("the file is not JSON: %v", err)
	}
	if file["version"] != float64(setupFileVersion) {
		t.Errorf("version = %v, want %d", file["version"], setupFileVersion)
	}
	if file["finished"] != true {
		t.Errorf("finished = %v, want true", file["finished"])
	}
}

func TestSetupPutOrdersSkipped(t *testing.T) {
	h := newHarness(t)
	rec := putSetup(t, h, `{"skipped":["connect","engine","reply"]}`)
	wantStatus(t, rec, http.StatusOK)
	got := decodeSetup(t, rec).Skipped
	want := []apitypes.SetupStep{apitypes.SetupStepEngine, apitypes.SetupStepReply, apitypes.SetupStepConnect}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("skipped = %v, want %v", got, want)
	}
}

func TestSetupPutRefusesUnknownStep(t *testing.T) {
	h := newHarness(t)
	rec := putSetup(t, h, `{"skipped":["engine","install"]}`)
	info := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
	if info.Detail["step"] != "install" {
		t.Errorf("detail = %v, want the step install", info.Detail)
	}
	if _, err := os.Stat(setupFileOf(h)); !os.IsNotExist(err) {
		t.Errorf("a refused PUT wrote the file: %v", err)
	}
}

func TestSetupPutRefusesRepeatedStep(t *testing.T) {
	h := newHarness(t)
	rec := putSetup(t, h, `{"skipped":["model","model"]}`)
	wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
}

func TestSetupPutRefusesMoreThanSixSteps(t *testing.T) {
	h := newHarness(t)
	rec := putSetup(t, h, `{"skipped":["engine","engine","engine","engine","engine","engine","engine"]}`)
	wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
}

func TestSetupPutRefusesAWrongTypeAndAnUnknownField(t *testing.T) {
	h := newHarness(t)
	rec := putSetup(t, h, `{"dismissed":"yes"}`)
	info := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidJSON)
	if info.Detail["field"] != "dismissed" {
		t.Errorf("detail = %v, want the field dismissed", info.Detail)
	}
	wantError(t, putSetup(t, h, `{"step":"engine"}`), http.StatusBadRequest, apitypes.CodeInvalidJSON)
	wantError(t, putSetup(t, h, `{"skipped":"engine"}`), http.StatusBadRequest, apitypes.CodeInvalidJSON)
}

func TestSetupPutRefusesAnOversizedBody(t *testing.T) {
	h := newHarness(t)
	body := `{"skipped":[],"note":"` + strings.Repeat("a", 2<<20) + `"}`
	wantError(t, putSetup(t, h, body), http.StatusRequestEntityTooLarge, apitypes.CodeBodyTooLarge)
}

// TestSetupGetBrokenFile: a file that cannot be used gives the empty state,
// and the next PUT replaces it.
func TestSetupGetBrokenFile(t *testing.T) {
	tests := []struct {
		name  string
		write func(t *testing.T, path string)
	}{
		{"not JSON", func(t *testing.T, path string) { writeSetupTestFile(t, path, "{not json") }},
		{"an unknown version", func(t *testing.T, path string) {
			writeSetupTestFile(t, path, `{"version":2,"finished":true,"skipped":[]}`)
		}},
		{"an unknown step", func(t *testing.T, path string) {
			writeSetupTestFile(t, path, `{"version":1,"skipped":["install"]}`)
		}},
		{"a step twice", func(t *testing.T, path string) {
			writeSetupTestFile(t, path, `{"version":1,"skipped":["engine","engine"]}`)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			tt.write(t, setupFileOf(h))
			rec := h.serve(request(http.MethodGet, setupPath, withBearer(h.token), withRemote(testLocal)))
			wantStatus(t, rec, http.StatusOK)
			if got := decodeSetup(t, rec); got.Replied || got.Finished || got.Dismissed || len(got.Skipped) != 0 || got.UpdatedAt != nil {
				t.Errorf("a broken file gives %+v, want the empty state", got)
			}
			if !strings.Contains(h.logs.String(), "the setup state file is not usable") {
				t.Errorf("the log has no warning: %s", h.logs.String())
			}
			wantStatus(t, putSetup(t, h, `{"replied":true}`), http.StatusOK)
			if got := getSetup(t, h); !got.Replied {
				t.Errorf("after the next PUT the state is %+v, want replied", got)
			}
		})
	}
}

// TestSetupGetFolderInPlaceOfFile: a folder where the file should be is not a
// setup state, and it gives the empty state.
func TestSetupGetFolderInPlaceOfFile(t *testing.T) {
	h := newHarness(t)
	if err := os.Mkdir(setupFileOf(h), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := getSetup(t, h); got.Replied || len(got.Skipped) != 0 || got.UpdatedAt != nil {
		t.Errorf("a folder gives %+v, want the empty state", got)
	}
}

// writeSetupTestFile writes a test file with the owner's access.
func writeSetupTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestSetupPutWriteFails: a file where the state folder should be gives 500.
func TestSetupPutWriteFails(t *testing.T) {
	h := newHarness(t)
	if err := os.RemoveAll(h.layout.StateDir()); err != nil {
		t.Fatal(err)
	}
	writeSetupTestFile(t, h.layout.StateDir(), "not a folder")
	rec := putSetup(t, h, `{"replied":true}`)
	// The answer follows what the read of the path returns. A path that is
	// missing is written, and the write fails. A path that cannot be read for
	// another cause, such as a path under a plain file, is not read: the save
	// answers 503 and changes nothing.
	if _, statErr := os.Lstat(setupFileOf(h)); statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeStateUnreadable)
		return
	}
	info := wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if !strings.HasPrefix(info.Message, "Spork could not save the setup state.") {
		t.Errorf("message = %q, want the save failure", info.Message)
	}
}

func TestSetupNeedsASignIn(t *testing.T) {
	h := newHarness(t)
	wantError(t, h.serve(request(http.MethodGet, setupPath, withRemote(testLocal))), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	wantError(t, h.serve(requestWithBody(http.MethodPut, setupPath, `{}`, withRemote(testLocal))), http.StatusUnauthorized, apitypes.CodeUnauthorized)
}

func TestSetupRefusesAnotherOrigin(t *testing.T) {
	h := newHarness(t)
	cross := []func(*http.Request){
		withHeader("Origin", "https://attacker.example"),
		withHeader("Sec-Fetch-Site", "cross-site"),
	}
	get := request(http.MethodGet, setupPath, append([]func(*http.Request){withBearer(h.token), withRemote(testLocal)}, cross...)...)
	wantError(t, h.serve(get), http.StatusForbidden, apitypes.CodeForbiddenOrigin)
	put := requestWithBody(http.MethodPut, setupPath, `{"replied":true}`, append([]func(*http.Request){withBearer(h.token), withRemote(testLocal)}, cross...)...)
	wantError(t, h.serve(put), http.StatusForbidden, apitypes.CodeForbiddenOrigin)
	if _, err := os.Stat(setupFileOf(h)); !os.IsNotExist(err) {
		t.Errorf("a refused PUT wrote the file: %v", err)
	}
}

// TestSetupLimitedSession: a session that signed in over plain HTTP from the
// network may save the choices of setup, as the route is in openToLimited. The
// transport check still refuses its plain request.
func TestSetupLimitedSession(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	own := h.plainNetworkSession()
	body := `{"skipped":["engine"]}`

	rec := h.serveBelowTransport(requestWithBody(http.MethodPut, setupPath, body, withBearer(own), withRemote(testRemote)))
	wantStatus(t, rec, http.StatusOK)

	rec = h.serve(requestWithBody(http.MethodPut, setupPath, body, withBearer(own), withRemote(testRemote)))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeHTTPSRequired)
}

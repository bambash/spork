package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// fakeList answers the calls of spork models list. lists are the answers of
// FitList in turn, and the last one repeats.
type fakeList struct {
	models      []apitypes.Model
	modelsErr   error
	fleet       []apitypes.Instance
	fleetErr    error
	lists       []apitypes.FitListResponse
	fitErr      error
	settingsErr error

	fitCalls int
	settings []string
	closed   bool
}

func (f *fakeList) Models(context.Context) ([]apitypes.Model, error) {
	return f.models, f.modelsErr
}

func (f *fakeList) Fleet(context.Context) ([]apitypes.Instance, error) {
	return f.fleet, f.fleetErr
}

func (f *fakeList) FitList(context.Context) (apitypes.FitListResponse, error) {
	f.fitCalls++
	if f.fitErr != nil {
		return apitypes.FitListResponse{}, f.fitErr
	}
	if len(f.lists) == 0 {
		return apitypes.FitListResponse{Models: []apitypes.FitListEntry{}}, nil
	}
	return f.lists[min(f.fitCalls, len(f.lists))-1], nil
}

func (f *fakeList) ModelSettings(_ context.Context, model string) (apitypes.ModelSettingsResponse, error) {
	f.settings = append(f.settings, model)
	return apitypes.ModelSettingsResponse{Model: model}, f.settingsErr
}

func (f *fakeList) Close() { f.closed = true }

// listRig returns the deps of the list command with the fake daemon.
func listRig(t *testing.T, api *fakeList) *listDeps {
	t.Helper()
	return &listDeps{
		layout: func() (config.Layout, error) { return config.Layout{Home: t.TempDir()}, nil },
		api:    func(config.Layout) (listAPI, error) { return api, nil },
	}
}

// listFixture returns a library of invented models. Each model has a path in
// a temporary folder, so a test can prove that no output holds it.
func listFixture(t *testing.T) *fakeList {
	t.Helper()
	dir := t.TempDir()
	path := func(file string) string { return filepath.Join(dir, file) }
	ready := apitypes.InstanceReady
	return &fakeList{
		models: []apitypes.Model{
			{ID: "basalt-tern-9b-1a2b3c4d", Name: "Tern 9B", Engine: "basalt", Format: "gguf",
				Kind: apitypes.ModelKindModel, SizeBytes: 2_000_000_000, ContextLength: 8192, Path: path("tern.gguf")},
			{ID: "basalt-plover-3b-5e6f7a8b", Name: "Plover 3B", Engine: "basalt", Format: "gguf",
				Kind: apitypes.ModelKindModel, SizeBytes: 1_000_000_000, Path: path("plover.gguf")},
			{ID: "basalt-lumen-1b-9c0d1e2f", Name: "Lumen 1B", Engine: "basalt", Format: "gguf",
				Kind: apitypes.ModelKindModel, SizeBytes: 500_000_000, Path: path("lumen.gguf")},
			{ID: "basalt-quail-7b-3a4b5c6d", Name: "Quail 7B", Engine: "basalt", Format: "gguf",
				Kind: apitypes.ModelKindModel, SizeBytes: 4_000_000_000, Path: path("quail.gguf")},
			{ID: "basalt-noted-1b-7e8f9a0b", Name: "Noted 1B", Engine: "basalt", Format: "gguf",
				Kind: apitypes.ModelKindModel, SizeBytes: 600_000_000, Path: path("noted.gguf")},
			{ID: "basalt-future-2b-1c2d3e4f", Name: "Future 2B", Engine: "basalt", Format: "gguf",
				Kind: apitypes.ModelKindModel, SizeBytes: 700_000_000, Path: path("future.gguf")},
			{ID: "basalt-plover-draft-4f5a6b7c", Name: "Plover Draft", Engine: "basalt", Format: "gguf",
				Kind: apitypes.ModelKindDraft, SizeBytes: 300_000_000, Path: path("draft.gguf")},
			{ID: "gguf-mystery-8d9e0f1a", Name: "Mystery", Engine: "", Format: "gguf",
				Kind: apitypes.ModelKindOther, SizeBytes: 200_000_000, Path: path("mystery.gguf")},
		},
		fleet: []apitypes.Instance{
			{ID: "inst-tern-1", Model: "basalt-tern-9b-1a2b3c4d", ModelName: "Tern 9B", State: ready},
			{ID: "inst-plover-1", Model: "basalt-plover-3b-5e6f7a8b", ModelName: "Plover 3B", State: apitypes.InstanceLoading},
			{ID: "inst-lumen-1", Model: "basalt-lumen-1b-9c0d1e2f", ModelName: "Lumen 1B", State: apitypes.InstanceStopping},
			// An instance that ended, whose stop Spork cannot confirm, still
			// holds memory, so the list shows it as spork ps does.
			{ID: "inst-quail-1", Model: "basalt-quail-7b-3a4b5c6d", ModelName: "Quail 7B", State: apitypes.InstanceStopped,
				StopUnconfirmed: &apitypes.InstanceStopUnconfirmed{Message: "Example message."}},
		},
		lists: []apitypes.FitListResponse{{Models: []apitypes.FitListEntry{
			fitTestEntry("basalt-tern-9b-1a2b3c4d", fitTestLabel(apitypes.FitLabelFits), nil),
			fitTestEntry("basalt-plover-3b-5e6f7a8b", fitTestLabel(apitypes.FitLabelTight), nil),
			fitTestEntry("basalt-lumen-1b-9c0d1e2f", fitTestLabel(apitypes.FitLabelStreams), nil),
			fitTestEntry("basalt-quail-7b-3a4b5c6d", fitTestLabel(apitypes.FitLabelWillNotFit), nil),
			fitTestEntry("basalt-noted-1b-7e8f9a0b", nil, fitTestUnavailable(apitypes.FitUnavailableCheckFailed)),
			fitTestEntry("basalt-future-2b-1c2d3e4f", fitTestLabel(apitypes.FitLabel("future_label")), nil),
		}}},
	}
}

// runList runs spork models list with the fake daemon.
func runList(t *testing.T, api *fakeList, args ...string) result {
	t.Helper()
	return runCmd(t, newModelsListCmd(listRig(t, api)), args...)
}

// rowOf returns the line of the table that starts with the model ID.
func rowOf(t *testing.T, out, id string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, id) {
			return line
		}
	}
	t.Fatalf("the table has no row for %s:\n%s", id, out)
	return ""
}

// TestModelsListTable checks each fit label, the dash of a missing fit, each
// state of an instance, a draft, and a file of an unknown type.
func TestModelsListTable(t *testing.T) {
	got := runList(t, listFixture(t))
	got.wantCode(t, ExitOK)
	header := strings.Fields(strings.Split(got.stdout, "\n")[0])
	if strings.Join(header, " ") != "MODEL NAME SIZE ENGINE FIT STATE" {
		t.Errorf("header = %q, want the six columns", header)
	}
	checks := []struct {
		id    string
		words []string
	}{
		{"basalt-tern-9b-1a2b3c4d", []string{"Tern 9B", "1.9 GB", "basalt", "Fits", "ready"}},
		{"basalt-plover-3b-5e6f7a8b", []string{"Plover 3B", "Tight", "loading"}},
		{"basalt-lumen-1b-9c0d1e2f", []string{"Lumen 1B", "Streams from disk", "stopping"}},
		{"basalt-quail-7b-3a4b5c6d", []string{"Quail 7B", "Will not fit", "stopped (unload not confirmed)"}},
		{"basalt-future-2b-1c2d3e4f", []string{"Future 2B", "Not known"}},
		{"basalt-plover-draft-4f5a6b7c", []string{"Plover Draft (draft)", "not loaded"}},
		{"gguf-mystery-8d9e0f1a", []string{"Mystery (unknown type)", "not loaded"}},
	}
	for _, c := range checks {
		row := rowOf(t, got.stdout, c.id)
		for _, w := range c.words {
			if !strings.Contains(row, w) {
				t.Errorf("row %s = %q, want it to hold %q", c.id, row, w)
			}
		}
	}
	// A model whose fit is not known shows a dash in the FIT column, which
	// is the cell before the state.
	for _, id := range []string{"basalt-noted-1b-7e8f9a0b", "basalt-plover-draft-4f5a6b7c"} {
		fields := strings.Fields(rowOf(t, got.stdout, id))
		if n := len(fields); n < 3 || fields[n-3] != "-" {
			t.Errorf("row %s = %v, want a dash in the FIT column", id, fields)
		}
	}
}

// TestModelsListJSON checks the keys, that loaded is true only for a ready
// model, and that an unavailable fit keeps its reason.
func TestModelsListJSON(t *testing.T) {
	got := runList(t, listFixture(t), "--json")
	got.wantCode(t, ExitOK)
	var obj struct {
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &obj); err != nil {
		t.Fatalf("list --json: %v\n%s", err, got.stdout)
	}
	if len(obj.Models) != 8 {
		t.Fatalf("list --json holds %d models, want 8", len(obj.Models))
	}
	keys := []string{"id", "name", "engine", "format", "kind", "size_bytes", "context_length", "vision", "demo", "loaded", "state", "fit"}
	byID := make(map[string]map[string]any)
	for _, m := range obj.Models {
		wantKeys(t, m, keys)
		byID[m["id"].(string)] = m
	}
	loaded := map[string]bool{
		"basalt-tern-9b-1a2b3c4d":   true,
		"basalt-plover-3b-5e6f7a8b": false,
		"basalt-lumen-1b-9c0d1e2f":  false,
		"basalt-quail-7b-3a4b5c6d":  false,
	}
	for id, want := range loaded {
		if byID[id]["loaded"] != want {
			t.Errorf("%s loaded = %v, want %v", id, byID[id]["loaded"], want)
		}
	}
	if s := byID["basalt-plover-3b-5e6f7a8b"]["state"]; s != "loading" {
		t.Errorf("plover state = %v, want loading", s)
	}
	if s := byID["basalt-quail-7b-3a4b5c6d"]["state"]; s != "stopped" {
		t.Errorf("quail state = %v, want stopped: an unconfirmed stop is not not_loaded", s)
	}
	if s := byID["basalt-noted-1b-7e8f9a0b"]["state"]; s != stateNotLoaded {
		t.Errorf("noted state = %v, want %s", s, stateNotLoaded)
	}
	noted, ok := byID["basalt-noted-1b-7e8f9a0b"]["fit"].(map[string]any)
	if !ok {
		t.Fatalf("noted fit = %v, want an object", byID["basalt-noted-1b-7e8f9a0b"]["fit"])
	}
	if noted["unavailable"] != string(apitypes.FitUnavailableCheckFailed) || noted["label"] != nil {
		t.Errorf("noted fit = %v, want the unavailable code and a null label", noted)
	}
	if byID["gguf-mystery-8d9e0f1a"]["fit"] != nil {
		t.Errorf("mystery fit = %v, want null", byID["gguf-mystery-8d9e0f1a"]["fit"])
	}
}

// TestModelsListPrintsNoPath checks that neither the table nor the JSON holds
// the path of a model or its folder.
func TestModelsListPrintsNoPath(t *testing.T) {
	api := listFixture(t)
	dir := filepath.Dir(api.models[0].Path)
	for _, args := range [][]string{nil, {"--json"}} {
		got := runList(t, api, args...)
		got.wantCode(t, ExitOK)
		for _, text := range []string{got.stdout, got.stderr} {
			if strings.Contains(text, dir) || strings.Contains(text, strings.ReplaceAll(dir, `\`, `\\`)) {
				t.Errorf("list %v prints the model folder:\n%s", args, text)
			}
			for _, m := range api.models {
				if strings.Contains(text, m.Path) || strings.Contains(text, strings.ReplaceAll(m.Path, `\`, `\\`)) {
					t.Errorf("list %v prints the path of %s:\n%s", args, m.ID, text)
				}
			}
		}
	}
}

// TestModelsListWithoutFit checks that a failed fit route keeps the list: the
// command exits 0, names the code on stderr, and leaves each fit null.
func TestModelsListWithoutFit(t *testing.T) {
	api := listFixture(t)
	api.fitErr = &client.Error{Status: http.StatusServiceUnavailable, Code: apitypes.CodeNotAvailable, Message: "Example message."}
	got := runList(t, api)
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stderr, "could not check the fit") || !strings.Contains(got.stderr, "["+string(apitypes.CodeNotAvailable)+"]") {
		t.Errorf("stderr = %q, want the note with the code", got.stderr)
	}
	if !strings.Contains(got.stdout, "Tern 9B") {
		t.Errorf("stdout = %q, want the list", got.stdout)
	}
	jsonGot := runList(t, api, "--json")
	jsonGot.wantCode(t, ExitOK)
	var obj struct {
		Models []struct {
			ID  string `json:"id"`
			Fit any    `json:"fit"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(jsonGot.stdout), &obj); err != nil {
		t.Fatalf("list --json: %v", err)
	}
	for _, m := range obj.Models {
		if m.Fit != nil {
			t.Errorf("%s fit = %v, want null", m.ID, m.Fit)
		}
	}
}

// TestModelsListNotRunning checks the exit codes of a daemon that is stopped
// or silent, at the list, the fleet and the fit route.
func TestModelsListNotRunning(t *testing.T) {
	cases := []struct {
		name string
		set  func(*fakeList)
		want int
		code string
	}{
		{"stopped at the list", func(f *fakeList) { f.modelsErr = client.ErrNotRunning }, exitNotRunning, codeNotRunning},
		{"silent at the list", func(f *fakeList) { f.modelsErr = client.ErrNoAnswer }, exitNoAnswer, codeNoAnswer},
		{"stopped at the fit", func(f *fakeList) { f.fitErr = client.ErrNotRunning }, exitNotRunning, codeNotRunning},
		{"silent at the fit", func(f *fakeList) { f.fitErr = client.ErrNoAnswer }, exitNoAnswer, codeNoAnswer},
		{"stopped at the fleet", func(f *fakeList) { f.fleetErr = client.ErrNotRunning }, exitNotRunning, codeNotRunning},
		{"silent at the fleet", func(f *fakeList) { f.fleetErr = client.ErrNoAnswer }, exitNoAnswer, codeNoAnswer},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := listFixture(t)
			c.set(api)
			got := runList(t, api)
			got.wantCode(t, c.want)
			if !strings.Contains(got.stderr, "["+c.code+"]") {
				t.Errorf("stderr = %q, want the code %s", got.stderr, c.code)
			}
		})
	}
}

// TestModelsListIsEmpty checks the sentence of an empty library, and the
// JSON of one.
func TestModelsListIsEmpty(t *testing.T) {
	empty := &fakeList{}
	got := runList(t, empty)
	got.wantCode(t, ExitOK)
	if got.stdout != "No model is installed. Download one with spork pull.\n" {
		t.Errorf("stdout = %q, want the sentence", got.stdout)
	}
	js := runList(t, &fakeList{}, "--json")
	js.wantCode(t, ExitOK)
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(js.stdout), &obj); err != nil {
		t.Fatalf("list --json: %v\n%s", err, js.stdout)
	}
	if string(obj["models"]) != "[]" {
		t.Errorf("models = %s, want []", obj["models"])
	}
}

// TestModelsListEscapes checks that a name with an escape character prints no
// control character, in the table or in the JSON.
func TestModelsListEscapes(t *testing.T) {
	api := listFixture(t)
	api.models[0].ID = "basalt-tern-\x1b[0m9b"
	api.models[0].Engine = "bas\x1bal"
	api.models[0].Name = "Tern\x1b[31m 9B\u009b\u007f\u202e"
	got := runList(t, api)
	got.wantCode(t, ExitOK)
	assertNoEscape(t, got.stdout)
	// Each text is written with its escapes in plain form: the name, the ID
	// and the engine of the first row.
	for _, plainForm := range []string{`Tern\u001b[31m 9B`, `basalt-tern-\u001b[0m9b`, `bas\u001bal`} {
		if !strings.Contains(got.stdout, plainForm) {
			t.Errorf("stdout = %q, want the escape of %q in plain form", got.stdout, plainForm)
		}
	}
	js := runList(t, api, "--json")
	js.wantCode(t, ExitOK)
	assertNoEscape(t, js.stdout)
	for _, r := range js.stdout {
		if r != '\n' && unsafeRune(r) {
			t.Fatalf("the JSON holds the raw character %U: %q", r, js.stdout)
		}
	}
}

// TestModelsListLeavesFilesOfAnUnknownTypeOutOfTheFitRead checks that a file
// of an unknown type is not asked about its engine. The file is the first
// model of its engine, so a read that included it would ask about it first.
func TestModelsListLeavesFilesOfAnUnknownTypeOutOfTheFitRead(t *testing.T) {
	unchecked := fitTestUnavailable(apitypes.FitUnavailableEngineNotChecked)
	api := &fakeList{
		models: []apitypes.Model{
			{ID: "gguf-mystery-8d9e0f1a", Name: "Mystery", Engine: "other", Kind: apitypes.ModelKindOther},
			{ID: "basalt-tern-9b-1a2b3c4d", Name: "Tern 9B", Engine: "basalt", Kind: apitypes.ModelKindModel},
		},
		lists: []apitypes.FitListResponse{{Models: []apitypes.FitListEntry{
			fitTestEntry("gguf-mystery-8d9e0f1a", nil, unchecked),
			fitTestEntry("basalt-tern-9b-1a2b3c4d", nil, unchecked),
		}}},
	}
	got := runList(t, api)
	got.wantCode(t, ExitOK)
	if len(api.settings) != 1 || api.settings[0] != "basalt-tern-9b-1a2b3c4d" {
		t.Errorf("settings = %v, want the one read of the ordinary model and none for the file", api.settings)
	}
}

// TestModelsListFindsAnEngineCopy checks that a label found after the first
// read of an engine reaches the list. The first read says that no copy is
// known, the settings read finds one, and the second read has the label.
func TestModelsListFindsAnEngineCopy(t *testing.T) {
	unchecked := fitTestUnavailable(apitypes.FitUnavailableEngineNotChecked)
	api := &fakeList{
		models: []apitypes.Model{
			{ID: "basalt-tern-9b-1a2b3c4d", Name: "Tern 9B", Engine: "basalt", Kind: apitypes.ModelKindModel, SizeBytes: 2_000_000_000},
		},
		lists: []apitypes.FitListResponse{
			{Models: []apitypes.FitListEntry{fitTestEntry("basalt-tern-9b-1a2b3c4d", nil, unchecked)}},
			{Models: []apitypes.FitListEntry{fitTestEntry("basalt-tern-9b-1a2b3c4d", fitTestLabel(apitypes.FitLabelFits), nil)}},
		},
	}
	got := runList(t, api)
	got.wantCode(t, ExitOK)
	if !strings.Contains(rowOf(t, got.stdout, "basalt-tern-9b-1a2b3c4d"), "Fits") {
		t.Errorf("stdout = %q, want the label Fits", got.stdout)
	}
	if len(api.settings) != 1 || api.settings[0] != "basalt-tern-9b-1a2b3c4d" || api.fitCalls != 2 {
		t.Errorf("settings = %v, fit reads = %d, want one settings read and two list reads", api.settings, api.fitCalls)
	}
}

// TestModelsListLeavesDraftsOutOfTheFitRead checks that a draft is not asked
// about its engine: the engine's first model is the ordinary one, so the
// settings read goes to it and never to the draft.
func TestModelsListLeavesDraftsOutOfTheFitRead(t *testing.T) {
	unchecked := fitTestUnavailable(apitypes.FitUnavailableEngineNotChecked)
	api := &fakeList{
		models: []apitypes.Model{
			{ID: "draft-only-1a2b", Name: "Draft Only", Engine: "other", Kind: apitypes.ModelKindDraft},
			{ID: "basalt-tern-9b-1a2b3c4d", Name: "Tern 9B", Engine: "basalt", Kind: apitypes.ModelKindModel},
		},
		lists: []apitypes.FitListResponse{{Models: []apitypes.FitListEntry{
			fitTestEntry("draft-only-1a2b", nil, unchecked),
			fitTestEntry("basalt-tern-9b-1a2b3c4d", nil, unchecked),
		}}},
	}
	got := runList(t, api)
	got.wantCode(t, ExitOK)
	for _, id := range api.settings {
		if id == "draft-only-1a2b" {
			t.Errorf("settings were read for the draft: %v", api.settings)
		}
	}
	if len(api.settings) != 1 || api.settings[0] != "basalt-tern-9b-1a2b3c4d" {
		t.Errorf("settings = %v, want the one read of the ordinary model", api.settings)
	}
}

// TestModelsListAgainstDemoDaemon runs the command against the demo daemon of
// this process, and checks that its models are listed.
func TestModelsListAgainstDemoDaemon(t *testing.T) {
	startTestDaemon(t)
	got := runCmd(t, newModelsListCmd(nil))
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stdout, "Mirepoix 9B") {
		t.Errorf("stdout = %q, want the demo model Mirepoix 9B", got.stdout)
	}
	js := runCmd(t, newModelsListCmd(nil), "--json")
	js.wantCode(t, ExitOK)
	var obj struct {
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal([]byte(js.stdout), &obj); err != nil || len(obj.Models) == 0 {
		t.Errorf("list --json = %q: %v, want the demo models", js.stdout, err)
	}
}

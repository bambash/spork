package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fakeFitReader answers the list from the lists in order, and repeats the
// last one. It records each call as "list" or "settings:<model>".
type fakeFitReader struct {
	lists       []apitypes.FitListResponse
	settingsErr error
	calls       []string
	listCalls   int
}

func (f *fakeFitReader) FitList(context.Context) (apitypes.FitListResponse, error) {
	f.calls = append(f.calls, "list")
	i := min(f.listCalls, len(f.lists)-1)
	f.listCalls++
	return f.lists[i], nil
}

func (f *fakeFitReader) ModelSettings(_ context.Context, model string) (apitypes.ModelSettingsResponse, error) {
	f.calls = append(f.calls, "settings:"+model)
	return apitypes.ModelSettingsResponse{Model: model}, f.settingsErr
}

// fitTestEntry is a list entry with a label or with a reason for no label.
func fitTestEntry(model string, label *apitypes.FitLabel, unavailable *apitypes.FitUnavailable) apitypes.FitListEntry {
	return apitypes.FitListEntry{Model: model, Label: label, Unavailable: unavailable}
}

// fitTestLabel returns a pointer to a label, for a list entry.
func fitTestLabel(l apitypes.FitLabel) *apitypes.FitLabel { return &l }

// fitTestUnavailable returns a pointer to a code, for a list entry.
func fitTestUnavailable(u apitypes.FitUnavailable) *apitypes.FitUnavailable { return &u }

// fitTestModels returns the models of two engines: A and B run on the engine
// one, and C runs on the engine two.
func fitTestModels() []apitypes.Model {
	return []apitypes.Model{
		{ID: "demo-a", Engine: "one", Kind: apitypes.ModelKindModel},
		{ID: "demo-b", Engine: "one", Kind: apitypes.ModelKindModel},
		{ID: "demo-c", Engine: "two", Kind: apitypes.ModelKindModel},
	}
}

// TestReadFitListFindsACopy checks that an engine whose listed models all say
// that no copy is known gets one settings read, for its first model, and that
// the list is read once more.
func TestReadFitListFindsACopy(t *testing.T) {
	unchecked := fitTestUnavailable(apitypes.FitUnavailableEngineNotChecked)
	before := apitypes.FitListResponse{Models: []apitypes.FitListEntry{
		fitTestEntry("demo-a", nil, unchecked),
		fitTestEntry("demo-b", nil, unchecked),
		fitTestEntry("demo-c", fitTestLabel(apitypes.FitLabelFits), nil),
	}}
	after := apitypes.FitListResponse{Models: []apitypes.FitListEntry{
		fitTestEntry("demo-a", fitTestLabel(apitypes.FitLabelTight), nil),
		fitTestEntry("demo-b", fitTestLabel(apitypes.FitLabelTight), nil),
		fitTestEntry("demo-c", fitTestLabel(apitypes.FitLabelFits), nil),
	}}
	api := &fakeFitReader{lists: []apitypes.FitListResponse{before, after}}
	got, err := readFitList(context.Background(), api, fitTestModels())
	if err != nil {
		t.Fatalf("readFitList: %v", err)
	}
	want := []string{"list", "settings:demo-a", "list"}
	if !sameCalls(api.calls, want) {
		t.Errorf("calls = %v, want %v", api.calls, want)
	}
	if len(got.Models) != 3 || got.Models[0].Label == nil || *got.Models[0].Label != apitypes.FitLabelTight {
		t.Errorf("list = %+v, want the second list", got)
	}
}

// TestReadFitListReadsOnce checks that an engine with a label makes no
// settings read, and that a list with a label for each engine costs one request.
func TestReadFitListReadsOnce(t *testing.T) {
	unchecked := fitTestUnavailable(apitypes.FitUnavailableEngineNotChecked)
	list := apitypes.FitListResponse{Models: []apitypes.FitListEntry{
		fitTestEntry("demo-a", fitTestLabel(apitypes.FitLabelFits), nil),
		fitTestEntry("demo-b", nil, unchecked),
		fitTestEntry("demo-c", fitTestLabel(apitypes.FitLabelTight), nil),
	}}
	api := &fakeFitReader{lists: []apitypes.FitListResponse{list}}
	if _, err := readFitList(context.Background(), api, fitTestModels()); err != nil {
		t.Fatalf("readFitList: %v", err)
	}
	want := []string{"list"}
	if !sameCalls(api.calls, want) {
		t.Errorf("calls = %v, want %v", api.calls, want)
	}
}

// TestReadFitListKeepsAFailedSearch checks that a failed settings read is not
// an error of the list: the list is read again and says what it says.
func TestReadFitListKeepsAFailedSearch(t *testing.T) {
	unchecked := fitTestUnavailable(apitypes.FitUnavailableEngineNotChecked)
	list := apitypes.FitListResponse{Models: []apitypes.FitListEntry{
		fitTestEntry("demo-a", nil, unchecked),
		fitTestEntry("demo-b", nil, unchecked),
		fitTestEntry("demo-c", nil, unchecked),
	}}
	api := &fakeFitReader{lists: []apitypes.FitListResponse{list}, settingsErr: errors.New("no copy")}
	got, err := readFitList(context.Background(), api, fitTestModels())
	if err != nil {
		t.Fatalf("readFitList: %v, want no error", err)
	}
	want := []string{"list", "settings:demo-a", "settings:demo-c", "list"}
	if !sameCalls(api.calls, want) {
		t.Errorf("calls = %v, want %v", api.calls, want)
	}
	if len(got.Models) != 3 {
		t.Errorf("list = %+v, want the three models", got)
	}
}

// TestUncheckedEngineModelsNeedsEveryModel checks that one checked model of an
// engine keeps the engine out of the search, and that a model with no entry
// does not count.
func TestUncheckedEngineModelsNeedsEveryModel(t *testing.T) {
	unchecked := fitTestUnavailable(apitypes.FitUnavailableEngineNotChecked)
	list := apitypes.FitListResponse{Models: []apitypes.FitListEntry{
		fitTestEntry("demo-a", nil, unchecked),
		fitTestEntry("demo-b", fitTestLabel(apitypes.FitLabelFits), nil),
		fitTestEntry("demo-c", nil, fitTestUnavailable(apitypes.FitUnavailableMachineSettling)),
	}}
	if got := uncheckedEngineModels(fitTestModels(), list); len(got) != 0 {
		t.Errorf("uncheckedEngineModels = %v, want none", got)
	}
	short := apitypes.FitListResponse{Models: []apitypes.FitListEntry{
		fitTestEntry("demo-b", nil, unchecked),
	}}
	if got := uncheckedEngineModels(fitTestModels(), short); len(got) != 1 || got[0] != "demo-b" {
		t.Errorf("uncheckedEngineModels = %v, want [demo-b]", got)
	}
}

// sameCalls reports whether two call lists are equal.
func sameCalls(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

package prep

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

func TestVersionOf(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"v0.10.0", "0.10.0"},
		{"0.10.0", "0.10.0"},
		{" v0.10.0 ", "0.10.0"},
		{"vv0.10.0", "v0.10.0"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := versionOf(tt.in); got != tt.want {
			t.Errorf("versionOf(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// pinnedHarness returns a harness with the pinned converters of the fake
// repository, and a copy of Basalt that reports version. The pin is the one of
// 0.10.0. The second result is the folder of the converters.
func pinnedHarness(t *testing.T, version string) (*harness, *fakeRepo, string) {
	t.Helper()
	repo := newFakeRepo(t)
	dir := t.TempDir()
	pc := repo.converters(t, dir, map[string]ConverterPin{"0.10.0": testPin()})
	h := newHarness(t, nil, func(o *Options, h *harness) {
		h.engines.eng.Version = version
		h.engines.eng.Default = true
		o.Converters = pc
	})
	return h, repo, dir
}

// TestBasaltVersionWithAVIsPinned: a copy that reports v0.10.0 gets the pin of
// 0.10.0, and its recipes, its plan and its job use that version.
func TestBasaltVersionWithAVIsPinned(t *testing.T) {
	h, repo, dir := pinnedHarness(t, "v0.10.0")
	ctx := context.Background()

	ov, err := h.svc.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ov.Engine.Version != "0.10.0" {
		t.Errorf("engine version = %q, want 0.10.0", ov.Engine.Version)
	}
	if ov.Engine.Converter == apitypes.PrepConverterNotSupported {
		t.Errorf("converter = %s, want download or ready", ov.Engine.Converter)
	}
	if len(ov.Sources) != 1 || !slices.Equal(ov.Sources[0].Recipes, []string{"gguf-deepseek41"}) {
		t.Errorf("sources = %+v, want the recipe gguf-deepseek41", ov.Sources)
	}

	plan, err := h.svc.Plan(ctx, h.request())
	if err != nil {
		t.Fatal(err)
	}
	if plan.EngineVersion != "0.10.0" {
		t.Errorf("plan engine version = %q, want 0.10.0", plan.EngineVersion)
	}
	for _, b := range plan.Blockers {
		if b.Code == apitypes.CodePrepConverterMissing || b.Code == apitypes.CodePrepRecipeNotForSource {
			t.Errorf("plan has blocker %s, want none", b.Code)
		}
	}

	if _, err := h.svc.Start(ctx, h.request()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	end := h.waitEnd()
	if end.State != apitypes.PrepJobDone || end.Code != "" {
		t.Fatalf("job ended with state %q code %q (%s)", end.State, end.Code, end.Message)
	}
	if repo.requests.Load() == 0 {
		t.Errorf("the job made no request for the converter files")
	}
	if _, err := os.Stat(filepath.Join(dir, "0.10.0")); err != nil {
		t.Errorf("the converter folder of 0.10.0 is missing: %v", err)
	}
	st := stateOf(t, h)
	if len(st.History) != 1 || st.History[0].EngineVersion != "0.10.0" {
		t.Errorf("history = %+v, want one record with engine version 0.10.0", st.History)
	}
}

// TestVersionWithoutAPinIsNotSupported: a version with no pin gives not_supported,
// with the v and without it.
func TestVersionWithoutAPinIsNotSupported(t *testing.T) {
	for _, version := range []string{"0.9.0", "v0.9.0", " v0.9.0 "} {
		t.Run(version, func(t *testing.T) {
			h, _, _ := pinnedHarness(t, version)
			ov, err := h.svc.Overview(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if ov.Engine.Converter != apitypes.PrepConverterNotSupported {
				t.Errorf("converter = %s, want not_supported", ov.Engine.Converter)
			}
		})
	}
}

// TestPlanNamesTheVersionThatHasNoRecipe: a copy whose version no recipe supports
// gives one blocker, the converter with the version. The model is not the reason,
// so no recipe blocker is added.
func TestPlanNamesTheVersionThatHasNoRecipe(t *testing.T) {
	h, _, _ := pinnedHarness(t, "99.0.0")
	plan, err := h.svc.Plan(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Blockers) != 1 {
		t.Fatalf("blockers = %+v, want exactly one", plan.Blockers)
	}
	b := plan.Blockers[0]
	if b.Code != apitypes.CodePrepConverterMissing {
		t.Errorf("blocker code = %s, want %s", b.Code, apitypes.CodePrepConverterMissing)
	}
	if got := b.Detail["version"]; got != "99.0.0" {
		t.Errorf("blocker version = %v, want 99.0.0", got)
	}
}

// TestStartNamesTheVersionThatHasNoRecipe: a start for that copy is refused with the
// converter code, and no process starts.
func TestStartNamesTheVersionThatHasNoRecipe(t *testing.T) {
	h, _, _ := pinnedHarness(t, "99.0.0")
	_, err := h.svc.Start(context.Background(), h.request())
	if got := errorCode(err); got != apitypes.CodePrepConverterMissing {
		t.Fatalf("Start error code = %q (%v), want %q", got, err, apitypes.CodePrepConverterMissing)
	}
	if h.procs.startedSpecs() != nil {
		t.Errorf("a refused start ran a process")
	}
}

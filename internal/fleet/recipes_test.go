package fleet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/store"
)

// recipeNames returns the names of the recipes of a model, in their order.
func recipeNames(recipes []SavedRecipe) []string {
	names := make([]string, 0, len(recipes))
	for _, r := range recipes {
		names = append(names, r.Name)
	}
	return names
}

func TestRecipesRoundTrip(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	if _, err := h.m.SaveRecipe(ctx, demoModel, "short", map[string]any{"context": 2048}); err != nil {
		t.Fatalf("SaveRecipe short: %v", err)
	}
	got, err := h.m.SaveRecipe(ctx, demoModel, "long", map[string]any{"load-time": 0.5})
	if err != nil {
		t.Fatalf("SaveRecipe long: %v", err)
	}
	if want := []string{"long", "short"}; !slices.Equal(recipeNames(got.Recipes), want) {
		t.Fatalf("recipes = %v, want %v, sorted by name", recipeNames(got.Recipes), want)
	}
	// A save with the same name replaces the recipe and adds none.
	got, err = h.m.SaveRecipe(ctx, demoModel, "long", map[string]any{"load-time": 0.75})
	if err != nil {
		t.Fatalf("replace long: %v", err)
	}
	if len(got.Recipes) != 2 || got.Recipes[0].Options["load-time"] != engine.Float(0.75) {
		t.Fatalf("after a replace = %+v, want two recipes and long at 0.75", got.Recipes)
	}
	got, err = h.m.DeleteRecipe(ctx, demoModel, "short")
	if err != nil {
		t.Fatalf("DeleteRecipe short: %v", err)
	}
	if want := []string{"long"}; !slices.Equal(recipeNames(got.Recipes), want) {
		t.Fatalf("after a delete = %v, want %v", recipeNames(got.Recipes), want)
	}

	again := h.restart()
	settings, err := again.m.Settings(ctx, demoModel)
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Recipes) != 1 || settings.Recipes[0].Name != "long" || settings.Recipes[0].Options["load-time"] != engine.Float(0.75) {
		t.Errorf("recipes after a restart = %+v, want long at 0.75", settings.Recipes)
	}
}

func TestAClearKeepsTheRecipes(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	if _, err := h.m.SaveRecipe(ctx, demoModel, "long", map[string]any{"load-time": 0.5}); err != nil {
		t.Fatal(err)
	}
	h.save(map[string]any{"context": 4096})
	got, err := h.m.ClearSettings(ctx, demoModel)
	if err != nil {
		t.Fatalf("ClearSettings: %v", err)
	}
	if got.Saved != nil || !slices.Equal(recipeNames(got.Recipes), []string{"long"}) {
		t.Errorf("after the clear = saved %v, recipes %+v; want no saved settings and the recipe", got.Saved, got.Recipes)
	}

	dir := t.TempDir()
	s, _ := openSavedIn(t, dir)
	if err := s.setRecipe("demo-alder-3b", "long", engine.Options{"load-time": engine.Float(0.5)}); err != nil {
		t.Fatal(err)
	}
	if err := s.setIgnored("demo-alder-3b", true); err != nil {
		t.Fatal(err)
	}
	if err := s.setIgnored("demo-alder-3b", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.recipe("demo-alder-3b", "long"); !ok {
		t.Error("the recipe is gone after the proposal was set and unset")
	}
}

func TestAFailedSaveOfARecipeChangesNothing(t *testing.T) {
	dir := t.TempDir()
	s, _ := openSavedIn(t, dir)
	const id = "demo-alder-3b"
	if err := s.setRecipe(id, "long", engine.Options{"load-time": engine.Float(0.5)}); err != nil {
		t.Fatal(err)
	}
	live := s.models[id].Recipes
	s.write = func(string, []byte, os.FileMode) error { return errors.New("the disk is full") }

	if err := s.setRecipe(id, "long", engine.Options{"load-time": engine.Float(0.75)}); err == nil {
		t.Fatal("setRecipe with a failed write succeeded")
	}
	if err := s.deleteRecipe(id, "long"); err == nil {
		t.Fatal("deleteRecipe with a failed write succeeded")
	}
	if got, ok := s.recipe(id, "long"); !ok || got["load-time"] != engine.Float(0.5) {
		t.Errorf("recipe after a failed write = %v, %v; want the old value", got, ok)
	}
	if live["long"].Options["load-time"] != engine.Float(0.5) {
		t.Error("the map that the readers see was changed by a failed write")
	}
}

func TestAFileOfAnEarlierVersionLoads(t *testing.T) {
	dir := t.TempDir()
	writeSavedJSON(t, dir, map[string]any{"version": savedSettingsVersion, "models": map[string]any{
		"demo-alder-3b": savedJSONEntry(map[string]any{"context": 4096}),
	}})
	s, logs := openSavedIn(t, dir)
	if got := s.get("demo-alder-3b"); !reflect.DeepEqual(got, engine.Options{"context": engine.Int(4096)}) {
		t.Errorf("get = %v, want the saved settings", got)
	}
	if got := s.recipes("demo-alder-3b"); got != nil {
		t.Errorf("recipes = %+v, want none", got)
	}
	if logs.Len() != 0 {
		t.Errorf("log = %q, want nothing", logs.String())
	}
}

func TestBadRecipesInTheFileAreDropped(t *testing.T) {
	dir := t.TempDir()
	tooLong := strings.Repeat("x", apitypes.StartOptionTextMaxBytes+1)
	writeSavedJSON(t, dir, map[string]any{"version": savedSettingsVersion, "models": map[string]any{
		"demo-alder-3b": map[string]any{
			"options": map[string]any{"context": 4096},
			"changed": "2031-03-04T05:06:07Z",
			"recipes": map[string]any{
				"long":  map[string]any{"options": map[string]any{"load-time": 0.5}},
				"Bad":   map[string]any{"options": map[string]any{"load-time": 0.5}},
				"empty": map[string]any{"options": map[string]any{}},
				"over":  map[string]any{"options": map[string]any{"chat-template": tooLong}},
			},
		},
		"demo-brook-1b": map[string]any{
			"changed": "2031-03-04T05:06:07Z",
			"recipes": map[string]any{"Bad": map[string]any{"options": map[string]any{"load-time": 0.5}}},
		},
	}})
	s, logs := openSavedIn(t, dir)
	if got := s.get("demo-alder-3b"); !reflect.DeepEqual(got, engine.Options{"context": engine.Int(4096)}) {
		t.Errorf("saved settings = %v, want the saved ones to stay", got)
	}
	if got := recipeNames(s.recipes("demo-alder-3b")); !slices.Equal(got, []string{"long"}) {
		t.Errorf("recipes = %v, want only long", got)
	}
	if got := s.recipes("demo-brook-1b"); got != nil {
		t.Errorf("the entry with only a bad recipe has %+v, want it dropped", got)
	}
	if !strings.Contains(logs.String(), "dropped=5") {
		t.Errorf("log = %q, want dropped=5: four recipes and one entry", logs.String())
	}
}

func TestSaveRecipeRefuses(t *testing.T) {
	long := strings.Repeat("a", 33)
	tests := []struct {
		name    string
		recipe  string
		options map[string]any
		code    string
		field   string
	}{
		{"an empty name", "", map[string]any{"load-time": 0.5}, apitypes.CodeRecipeInvalid, "name"},
		{"33 characters", long, map[string]any{"load-time": 0.5}, apitypes.CodeRecipeInvalid, "name"},
		{"a slash", "a/b", map[string]any{"load-time": 0.5}, apitypes.CodeRecipeInvalid, "name"},
		{"a backslash", `a\b`, map[string]any{"load-time": 0.5}, apitypes.CodeRecipeInvalid, "name"},
		{"a dot-dot", "..", map[string]any{"load-time": 0.5}, apitypes.CodeRecipeInvalid, "name"},
		{"a colon", "a:b", map[string]any{"load-time": 0.5}, apitypes.CodeRecipeInvalid, "name"},
		{"a space", "a b", map[string]any{"load-time": 0.5}, apitypes.CodeRecipeInvalid, "name"},
		{"an upper-case letter", "Long", map[string]any{"load-time": 0.5}, apitypes.CodeRecipeInvalid, "name"},
		{"a control character", "a\x01b", map[string]any{"load-time": 0.5}, apitypes.CodeRecipeInvalid, "name"},
		{"no settings", "long", map[string]any{}, apitypes.CodeRecipeInvalid, "options"},
		{"a value that the engine does not take", "long", map[string]any{"no-such-key": 1}, apitypes.CodeOptionValueInvalid, ""},
		{"a text over the limit", "long", map[string]any{"chat-template": strings.Repeat("x", apitypes.StartOptionTextMaxBytes+1)}, apitypes.CodeInvalidRequest, "options"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			_, err := h.m.SaveRecipe(t.Context(), demoModel, tt.recipe, tt.options)
			coded := wantCode(t, err, tt.code)
			if tt.field != "" && coded.Detail["field"] != tt.field {
				t.Errorf("detail = %v, want the field %q", coded.Detail, tt.field)
			}
			if _, err := os.Stat(filepath.Join(h.layout.StateDir(), savedSettingsFile)); !os.IsNotExist(err) {
				t.Errorf("a refused save wrote the file: %v", err)
			}
		})
	}

	t.Run("an unknown model", func(t *testing.T) {
		h := newHarness(t)
		_, err := h.m.SaveRecipe(t.Context(), "demo-not-here", "long", map[string]any{"load-time": 0.5})
		wantCode(t, err, apitypes.CodeModelNotFound)
	})

	t.Run("a draft model", func(t *testing.T) {
		draft := fake.DemoModels()[0]
		models, err := NewStaticModels([]ModelEntry{{Engine: engine.Fake, Ref: draft.Ref, Title: draft.Title, Kind: KindDraft}})
		if err != nil {
			t.Fatal(err)
		}
		h := newHarness(t, func(d *Deps) { d.Models = models })
		_, err = h.m.SaveRecipe(t.Context(), draft.Ref.ID, "long", map[string]any{"load-time": 0.5})
		wantCode(t, err, apitypes.CodeModelIsDraft)
	})
}

func TestAModelHasSixteenRecipesAtMost(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	for i := range apitypes.RecipesMax {
		if _, err := h.m.SaveRecipe(ctx, demoModel, fmt.Sprintf("r%02d", i), map[string]any{"load-time": 0.5}); err != nil {
			t.Fatalf("recipe %d: %v", i, err)
		}
	}
	_, err := h.m.SaveRecipe(ctx, demoModel, "one-more", map[string]any{"load-time": 0.5})
	wantCode(t, err, apitypes.CodeRecipeInvalid)
	// A save with the name of a recipe that exists is no new recipe.
	if _, err := h.m.SaveRecipe(ctx, demoModel, "r00", map[string]any{"load-time": 0.75}); err != nil {
		t.Errorf("replace at the limit: %v", err)
	}
}

func TestDeleteOfAnUnknownRecipeChangesNothing(t *testing.T) {
	h := newHarness(t)
	_, err := h.m.DeleteRecipe(t.Context(), demoModel, "long")
	coded := wantCode(t, err, apitypes.CodeRecipeNotFound)
	if coded.Detail["recipe"] != "long" || coded.Detail["model"] != demoModel {
		t.Errorf("detail = %v, want the model and the recipe", coded.Detail)
	}
	if _, err := os.Stat(filepath.Join(h.layout.StateDir(), savedSettingsFile)); !os.IsNotExist(err) {
		t.Errorf("a refused delete wrote the file: %v", err)
	}
}

func TestARecipeNeedsASettledFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), savedSettingsFile)
	var held atomic.Bool
	held.Store(true)
	file := store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: savedSettingsMaxBytes, Now: tickingNow(), ReadFile: heldReader(&held)})
	var logs bytes.Buffer
	s := openSavedSettingsWith(file, tickingNow(), slog.New(slog.NewTextHandler(&logs, nil)))
	if err := s.setRecipe("demo-alder-3b", "long", engine.Options{"load-time": engine.Float(0.5)}); !refusedUnread(err) {
		t.Fatalf("setRecipe = %v, want the refusal of a file that cannot be read", err)
	}
	if err := s.deleteRecipe("demo-alder-3b", "long"); !refusedUnread(err) {
		t.Fatalf("deleteRecipe = %v, want the refusal of a file that cannot be read", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused save wrote the file: %v", err)
	}
}

func TestAStartWithARecipeSendsItsSettings(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	h.save(map[string]any{"load-time": 0.5})
	if _, err := h.m.SaveRecipe(ctx, demoModel, "long", map[string]any{"speed": 50.0}); err != nil {
		t.Fatalf("SaveRecipe: %v", err)
	}
	started, err := h.m.Start(ctx, StartRequest{Model: demoModel, Recipe: "long"})
	if err != nil {
		t.Fatalf("Start with a recipe: %v", err)
	}
	if v, ok := h.argValue("--speed"); !ok || v != "50" {
		t.Errorf("--speed = %q, %v; want 50 from the recipe", v, ok)
	}
	if _, ok := h.argValue("--load-time"); ok {
		t.Error("the start sent the saved load time beside the recipe")
	}
	if want := map[string]string{"speed": apitypes.SettingSourceRecipe}; !reflect.DeepEqual(started.SettingSources, want) {
		t.Errorf("sources = %v, want %v", started.SettingSources, want)
	}
	if started.Recipe != "long" {
		t.Errorf("Recipe = %q, want long", started.Recipe)
	}
}

// TestAStartWithARecipeGetsNoProposal checks that a start with a recipe sends
// no proposal when the model has no saved settings: the recipe is the only
// source.
func TestAStartWithARecipeGetsNoProposal(t *testing.T) {
	h := newHarness(t)
	if _, err := h.m.SaveRecipe(t.Context(), demoModel, "long", map[string]any{"speed": 50.0}); err != nil {
		t.Fatalf("SaveRecipe: %v", err)
	}
	started, err := h.m.Start(t.Context(), StartRequest{Model: demoModel, Recipe: "long"})
	if err != nil {
		t.Fatalf("Start with a recipe: %v", err)
	}
	if want := map[string]string{"speed": apitypes.SettingSourceRecipe}; !reflect.DeepEqual(started.SettingSources, want) {
		t.Errorf("sources = %v, want only the recipe: %v", started.SettingSources, want)
	}
}

func TestARecipeLeavesOutWhatTheEngineNoLongerTakes(t *testing.T) {
	h := newHarness(t)
	options := engine.Options{"warp-drive": engine.Bool(true), "speed": engine.Float(50)}
	if err := h.m.saved.setRecipe(demoModel, "long", options); err != nil {
		t.Fatalf("save the recipe: %v", err)
	}
	started, err := h.m.Start(t.Context(), StartRequest{Model: demoModel, Recipe: "long"})
	if err != nil {
		t.Fatalf("Start with a recipe that holds a value the engine does not take: %v", err)
	}
	if keys := problemKeys(started.LeftOut); !slices.Equal(keys, []string{"warp-drive"}) {
		t.Errorf("left out = %v, want warp-drive", keys)
	}
	if slices.Contains(h.procs.specs()[0].Args, "--warp-drive") {
		t.Error("the start sent the value that the engine does not take")
	}
	if v, ok := h.argValue("--speed"); !ok || v != "50" {
		t.Errorf("--speed = %q, %v; want the value that the engine takes", v, ok)
	}
}

func TestAnUnknownRecipeStartsAndStopsNothing(t *testing.T) {
	h := newHarness(t)
	ready := h.readyDemo()
	ctx := t.Context()

	wantCode(t, mustErr(h.m.Start(ctx, StartRequest{Model: demoModel, Recipe: "nosuch"})), apitypes.CodeRecipeNotFound)
	wantCode(t, mustErr(h.m.Start(ctx, StartRequest{Model: demoModel, Recipe: "nosuch", Replace: ready.ID})), apitypes.CodeRecipeNotFound)
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the loaded model is %s, want ready: nothing may stop", got.State)
	}
	if n := len(h.m.List()); n != 1 {
		t.Errorf("instances = %d, want the one that was loaded", n)
	}
}

// mustErr returns the error of a call that must fail.
func mustErr(_ apitypes.Instance, err error) error {
	return err
}

func TestAReplacementKeepsTheRecipe(t *testing.T) {
	h, _ := newReplaceRig(t)
	ctx := t.Context()
	old := h.readyDemo()
	if _, err := h.m.SaveRecipe(ctx, demoModel, "long", map[string]any{"speed": 50.0}); err != nil {
		t.Fatalf("SaveRecipe: %v", err)
	}
	queued, err := h.m.Start(ctx, StartRequest{Model: demoModel, Recipe: "long", Replace: old.ID})
	if err != nil {
		t.Fatalf("replace with a recipe: %v", err)
	}
	if queued.Recipe != "long" {
		t.Errorf("the queued instance has the recipe %q, want long", queued.Recipe)
	}
	loaded := h.untilState(queued.ID, apitypes.InstanceReady)
	if loaded.Recipe != "long" {
		t.Errorf("the loaded instance has the recipe %q, want long", loaded.Recipe)
	}
}

func TestTheRecipeOfAnInstanceSurvivesARestart(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	if _, err := h.m.SaveRecipe(ctx, demoModel, "long", map[string]any{"speed": 50.0}); err != nil {
		t.Fatalf("SaveRecipe: %v", err)
	}
	started, err := h.m.Start(ctx, StartRequest{Model: demoModel, Recipe: "long"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.untilState(started.ID, apitypes.InstanceReady)
	again := h.restart()
	if got := again.get(started.ID); got.Recipe != "long" {
		t.Errorf("after a restart the recipe is %q, want long", got.Recipe)
	}
}

// TestTheFitOfAReplacementUsesTheRecipe checks that the fit of a load with a
// recipe uses the settings of the recipe. The recipe holds a value that does
// not parse for the fit, so its verdict is tight with input_invalid, while the
// load without the recipe is not.
func TestTheFitOfAReplacementUsesTheRecipe(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	h, samples := floatSettingHarness(t, []ModelEntry{entry})
	*samples = append(*samples, fitSample(h.clock.Now(), 16*fitGiBTest))
	ctx := t.Context()

	fractional, err := engine.OptionsFrom(map[string]any{"max-context": 4096.5})
	if err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	if err := h.m.saved.setRecipe(fitModelName, "long", fractional); err != nil {
		t.Fatalf("save the recipe: %v", err)
	}
	withRecipe, err := h.m.fitLoad(ctx, fitModelName, "long", nil)
	if err != nil || withRecipe.Verdict == nil {
		t.Fatalf("fit with the recipe: %v, %+v", err, withRecipe)
	}
	assertInvalidTight(t, "the fit with the recipe", string(withRecipe.Verdict.Label), withRecipe.Verdict.Reasons)

	plain, err := h.m.fitLoad(ctx, fitModelName, "", nil)
	if err != nil || plain.Verdict == nil {
		t.Fatalf("fit without the recipe: %v, %+v", err, plain)
	}
	for _, r := range plain.Verdict.Reasons {
		if r == apitypes.FitReasonInputInvalid {
			t.Errorf("the fit without the recipe gives input_invalid: the recipe must be the only source")
		}
	}
	_, err = h.m.fitLoad(ctx, fitModelName, "nosuch", nil)
	wantCode(t, err, apitypes.CodeRecipeNotFound)
}

// TestAReplacementWithARecipeThatWillNotFitIsRefused checks that a replacement
// with a recipe is refused by the fit of the recipe, and not by the saved
// settings, which fit. The loaded model stays ready, and nothing is queued.
func TestAReplacementWithARecipeThatWillNotFitIsRefused(t *testing.T) {
	entry := fitEntry(engine.Basalt, fitModelName)
	entry.Ref.ContextLength = 1048576
	entry.SizeBytes = 56422 << 20
	entry.Fit.SizeBytes = 56422 << 20
	entry.Fit.ContextTokens = 1048576
	entry.Fit.Geometry = fit.Geometry{Layers: 63, KVLayers: 63, KVHeads: 4, KeyDim: 128, ValueDim: 128}
	kept := keptCopy(t, engine.Basalt)
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{entry}, keptStartInstalls{kept})
	sample := fitSample(h.clock.Now(), 96*fitGiBTest)
	sample.Memory.TotalBytes = ptrInt(32742236160)
	sample.Memory.AvailableBytes = ptrInt(8 * fitGiBTest)
	sample.Memory.CommitChargeBytes = ptrInt(79 * fitGiBTest)
	sample.Memory.CommitLimitBytes = ptrInt(129536 << 20)
	*samples = append(*samples, sample)
	ctx := t.Context()

	if err := h.m.saved.set(fitModelName, engine.Options{"max-context": engine.Int(4096)}); err != nil {
		t.Fatalf("save the settings: %v", err)
	}
	if err := h.m.saved.setRecipe(fitModelName, "long", engine.Options{
		"max-context": engine.Int(1048576), "kv-pool": engine.String("full"),
	}); err != nil {
		t.Fatalf("save the recipe: %v", err)
	}
	// A start keeps the machine reading before its instance loads, and the fit
	// of a replacement uses that reading. The loaded instance is ready. Nothing
	// starts in this test: the refusal comes before a load is queued.
	h.m.keepFitReading("")
	h.addInstance("i-loaded01", apitypes.InstanceReady, nil)

	// The premise: the recipe does not fit, and the saved settings do.
	withRecipe, err := h.m.fitLoad(ctx, fitModelName, "long", nil)
	if err != nil || withRecipe.Verdict == nil {
		t.Fatalf("fit with the recipe: %v, %+v", err, withRecipe)
	}
	if withRecipe.Verdict.Label != apitypes.FitLabelWillNotFit {
		t.Fatalf("the recipe gives %q, want will_not_fit: the premise of the test", withRecipe.Verdict.Label)
	}
	saved, err := h.m.fitLoad(ctx, fitModelName, "", nil)
	if err != nil || saved.Verdict == nil {
		t.Fatalf("fit with the saved settings: %v, %+v", err, saved)
	}
	if saved.Verdict.Label == apitypes.FitLabelWillNotFit {
		t.Fatalf("the saved settings give will_not_fit: the premise of the test")
	}

	_, err = h.m.Start(ctx, StartRequest{Model: fitModelName, Recipe: "long", Replace: "i-loaded01"})
	wantCode(t, err, apitypes.CodeModelWontFit)
	if got := h.get("i-loaded01"); got.State != apitypes.InstanceReady {
		t.Errorf("the loaded model is %s, want ready: a refused replacement stops nothing", got.State)
	}
	if n := len(h.m.List()); n != 1 {
		t.Errorf("instances = %d, want only the loaded one: nothing may be queued", n)
	}
}

// keptStartInstalls is the kept copy of testInstalls for a start. A start
// reads the copy from Installation, which testInstalls refuses, so this one
// answers from the kept copy.
type keptStartInstalls struct{ *testInstalls }

// Installation returns the kept copy of the engine.
func (s keptStartInstalls) Installation(ctx context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error) {
	in, ok := s.Kept(id)
	if !ok {
		return engine.Installation{}, engine.Capabilities{}, fmt.Errorf("search: %w", ErrNotInstalled)
	}
	return in.Installation, in.Capabilities, nil
}

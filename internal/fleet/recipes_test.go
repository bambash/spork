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

// saveRecipeFor saves a recipe of a model and fails the test on an error.
func (h *harness) saveRecipeFor(model, name string, options map[string]any) {
	h.t.Helper()
	if _, err := h.m.SaveRecipe(h.t.Context(), model, name, options); err != nil {
		h.t.Fatalf("SaveRecipe %s:%s: %v", model, name, err)
	}
}

// readyWith starts the model with the recipe and returns the instance once it
// is ready.
func (h *harness) readyWith(model, recipe string) apitypes.Instance {
	h.t.Helper()
	started, err := h.m.Start(h.t.Context(), StartRequest{Model: model, Recipe: recipe})
	if err != nil {
		h.t.Fatalf("Start %s with the recipe %s: %v", model, recipe, err)
	}
	return h.untilState(started.ID, apitypes.InstanceReady)
}

func TestASwapToAnotherRecipeOfTheLoadedModel(t *testing.T) {
	h := newHarness(t)
	h.saveRecipeFor(demoModel, "short", map[string]any{"speed": 42.0})
	h.saveRecipeFor(demoModel, "long", map[string]any{"speed": 7.0})
	old := h.readyWith(demoModel, "short")

	got, err := h.m.Swap(t.Context(), Want{Model: demoModel, Recipe: "long"}, old.ID)
	if err != nil {
		t.Fatalf("Swap to the recipe long: %v", err)
	}
	if got.ID == old.ID || got.Recipe != "long" || got.StartReason != apitypes.StartReasonOnDemand {
		t.Errorf("Swap = %+v, want a new instance with the recipe long and the start reason on_demand", got)
	}
	if stopped := h.get(old.ID); stopped.State != apitypes.InstanceStopped || stopped.StopReason != apitypes.StopReasonSwap {
		t.Errorf("the old instance = %+v, want it stopped with the reason swap", stopped)
	}
	h.untilState(got.ID, apitypes.InstanceReady)
}

func TestAPlainRequestTakesTheLoadedRecipe(t *testing.T) {
	h := newHarness(t)
	h.saveRecipeFor(demoModel, "long", map[string]any{"speed": 7.0})
	ready := h.readyWith(demoModel, "long")
	starts, stops := len(h.procs.specs()), len(h.procs.stops())

	got, err := h.m.Swap(t.Context(), Want{Model: demoModel}, "")
	if err != nil || got.ID != ready.ID {
		t.Fatalf("Swap of the plain name = %s, %v; want the loaded instance %s", got.ID, err, ready.ID)
	}
	if n := len(h.procs.specs()); n != starts {
		t.Errorf("%d engine starts, want %d: the plain name must not reload", n, starts)
	}
	if n := len(h.procs.stops()); n != stops {
		t.Errorf("%d stops, want %d", n, stops)
	}
}

func TestAPinRefusesAnotherRecipeOfTheSameModel(t *testing.T) {
	h := newHarness(t)
	h.saveRecipeFor(demoModel, "short", map[string]any{"speed": 42.0})
	h.saveRecipeFor(demoModel, "long", map[string]any{"speed": 7.0})
	h.setPolicy(0, demoModel)
	ready := h.readyWith(demoModel, "short")
	want := Want{Model: demoModel, Recipe: "long"}

	wantCode(t, h.m.PrepareLoad(t.Context(), want), apitypes.CodeModelPinned)
	_, err := h.m.Swap(t.Context(), want, ready.ID)
	wantCode(t, err, apitypes.CodeModelPinned)
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the loaded instance is %s, want ready", got.State)
	}
}

// TestAFailedRecipeBringsTheOldRecipeBack: the model that a swap stopped comes
// back with the name of its recipe and the settings of its instance, also
// when the recipe was changed or deleted while the model ran.
func TestAFailedRecipeBringsTheOldRecipeBack(t *testing.T) {
	cases := []struct {
		name   string
		change func(h *harness)
	}{
		{"the recipe is unchanged", func(*harness) {}},
		{"the recipe is changed", func(h *harness) {
			h.saveRecipeFor(demoModel, "short", map[string]any{"speed": 9.0})
		}},
		{"the recipe is deleted", func(h *harness) {
			if _, err := h.m.DeleteRecipe(h.t.Context(), demoModel, "short"); err != nil {
				h.t.Fatalf("DeleteRecipe: %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.saveRecipeFor(demoModel, "short", map[string]any{"speed": 42.0})
			h.saveRecipeFor(otherModel, "bad", map[string]any{"fail": string(fake.FailRefuse)})
			old := h.readyWith(demoModel, "short")
			tc.change(h)

			swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel, Recipe: "bad"}, old.ID)
			if err != nil {
				t.Fatalf("Swap: %v", err)
			}
			wantFailure(t, h.ended(swapped.ID), apitypes.FailureEngineExited, engine.ExitRefusedSetting)

			back := h.newest()
			if back.Model != demoModel || back.Recipe != "short" || back.StartReason != apitypes.StartReasonSwapFailed {
				t.Fatalf("the newest instance = %+v, want %s with the recipe short and the start reason %s",
					back, demoModel, apitypes.StartReasonSwapFailed)
			}
			h.untilState(back.ID, apitypes.InstanceReady)
			if !reflect.DeepEqual(back.Settings, old.Settings) {
				t.Errorf("the settings of the model that came back = %v, want those of the old instance %v", back.Settings, old.Settings)
			}
			if v, ok := h.argValue("--speed"); !ok || v != "42" {
				t.Errorf("--speed of the model that came back = %q, %v; want 42, the value of the instance", v, ok)
			}
		})
	}
}

// TestTheMarksOfTwoRecipesAreApart: a failed load of one recipe marks that
// recipe only. A plain name loads, and the other recipe is still refused until
// its own settings change.
func TestTheMarksOfTwoRecipesAreApart(t *testing.T) {
	h := newHarness(t)
	h.saveRecipeFor(otherModel, "long", map[string]any{"fail": string(fake.FailRefuse)})
	long := Want{Model: otherModel, Recipe: "long"}
	started, err := h.m.Swap(t.Context(), long, "")
	if err != nil {
		t.Fatalf("Swap to the recipe long: %v", err)
	}
	if failed := h.ended(started.ID); failed.State != apitypes.InstanceFailed {
		t.Fatalf("the load of the recipe long ended as %s, want failed", failed.State)
	}
	wantMarked(t, h.m.CheckLoad(t.Context(), long), otherModel)

	if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); err != nil {
		t.Fatalf("CheckLoad of the plain name = %v, want nil: the mark belongs to the recipe", err)
	}
	plain, err := h.m.Swap(t.Context(), Want{Model: otherModel}, "")
	if err != nil {
		t.Fatalf("Swap to the plain name: %v", err)
	}
	h.untilState(plain.ID, apitypes.InstanceReady)
	wantMarked(t, h.m.CheckLoad(t.Context(), long), otherModel)

	h.saveRecipeFor(otherModel, "long", map[string]any{"fail": string(fake.FailRefuse), "speed": 5.0})
	if err := h.m.CheckLoad(t.Context(), long); err != nil {
		t.Errorf("CheckLoad after a change of the recipe = %v, want nil", err)
	}
}

func TestAnUnknownRecipeOnDemandStopsNothing(t *testing.T) {
	h := newHarness(t)
	ready := h.readyDemo()
	want := Want{Model: otherModel, Recipe: "nosuch"}

	wantCode(t, h.m.CheckLoad(t.Context(), want), apitypes.CodeRecipeNotFound)
	wantCode(t, h.m.PrepareLoad(t.Context(), want), apitypes.CodeRecipeNotFound)
	_, err := h.m.Swap(t.Context(), want, ready.ID)
	wantCode(t, err, apitypes.CodeRecipeNotFound)
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the loaded instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

// TestARecipeThatWillNotFitKeepsTheLoadedModel: a load with a recipe is
// checked like a load with the saved settings. The fit of the model refuses
// it while a ready instance would be unloaded, and nothing is refused when
// nothing is loaded.
func TestARecipeThatWillNotFitKeepsTheLoadedModel(t *testing.T) {
	h, _ := wontFitHarness(t)
	h.saveRecipeFor(fitModelName, "long", map[string]any{"max-context": 4096})
	want := Want{Model: fitModelName, Recipe: "long"}
	if err := h.m.PrepareLoad(t.Context(), want); err != nil {
		t.Fatalf("PrepareLoad with nothing loaded = %v, want nil: nothing would be unloaded", err)
	}

	ready := h.readyDemo()
	h.wantFit(apitypes.FitLabelWillNotFit)
	var refused *LoadError
	if err := h.m.PrepareLoad(t.Context(), want); !errors.As(err, &refused) || refused.Class != wontFitLoadClass {
		t.Fatalf("PrepareLoad = %v, want the will-not-fit *LoadError", err)
	}
	_, err := h.m.Swap(t.Context(), want, ready.ID)
	if !errors.As(err, &refused) || refused.Class != wontFitLoadClass {
		t.Fatalf("Swap = %v, want the will-not-fit *LoadError", err)
	}
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the loaded instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

// TestARecipeOfTheLoadedModelIsRefusedWhenItWillNotFit: another recipe of the
// model that runs is a load that unloads it, so the fit refuses it as it
// refuses another model. The loaded instance stays.
func TestARecipeOfTheLoadedModelIsRefusedWhenItWillNotFit(t *testing.T) {
	h, _ := wontFitHarness(t)
	h.saveRecipeFor(fitModelName, "long", map[string]any{"max-context": 4096})
	// A ready instance of the model, put in the list as a start does. The fit
	// fake does not plan a start, so the instance is made by hand.
	h.addInstance("i-loaded02", apitypes.InstanceReady, nil)
	h.m.mu.Lock()
	h.m.findLocked("i-loaded02").snap.Model = fitModelName
	h.m.mu.Unlock()
	// A start keeps the machine reading before its instance loads, and the fit
	// uses that reading. The premise: the model with its saved settings does
	// not fit.
	h.m.keepFitReading("")
	h.wantFit(apitypes.FitLabelWillNotFit)
	ready := h.get("i-loaded02")
	want := Want{Model: fitModelName, Recipe: "long"}

	var refused *LoadError
	if err := h.m.PrepareLoad(t.Context(), want); !errors.As(err, &refused) || refused.Class != wontFitLoadClass {
		t.Fatalf("PrepareLoad = %v, want the will-not-fit *LoadError", err)
	}
	_, err := h.m.Swap(t.Context(), want, ready.ID)
	if !errors.As(err, &refused) || refused.Class != wontFitLoadClass {
		t.Fatalf("Swap = %v, want the will-not-fit *LoadError", err)
	}
	if got := h.get(ready.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the loaded instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

// TestTheContextOfTheRecipeDecidesItsFit: the saved settings of the model will
// not fit, and the smaller context of the recipe does. A load with the recipe
// goes on, and a load with the saved settings is refused.
func TestTheContextOfTheRecipeDecidesItsFit(t *testing.T) {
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

	if err := h.m.saved.set(fitModelName, engine.Options{"max-context": engine.Int(1048576), "kv-pool": engine.String("full")}); err != nil {
		t.Fatalf("save the settings: %v", err)
	}
	if err := h.m.saved.setRecipe(fitModelName, "short", engine.Options{"max-context": engine.Int(4096), "kv-pool": engine.String("full")}); err != nil {
		t.Fatalf("save the recipe: %v", err)
	}
	h.m.keepFitReading("")
	h.addInstance("i-loaded01", apitypes.InstanceReady, nil)

	// The premise: the saved settings do not fit, and the recipe does.
	saved, err := h.m.fitLoad(ctx, fitModelName, "", nil)
	if err != nil || saved.Verdict == nil || saved.Verdict.Label != apitypes.FitLabelWillNotFit {
		t.Fatalf("the saved settings give %+v, %v; want will_not_fit: the premise of the test", saved.Verdict, err)
	}
	withRecipe, err := h.m.fitLoad(ctx, fitModelName, "short", nil)
	if err != nil || (withRecipe.Verdict != nil && withRecipe.Verdict.Label == apitypes.FitLabelWillNotFit) {
		t.Fatalf("the recipe gives %+v, %v; want a verdict that is not will_not_fit: the premise of the test", withRecipe.Verdict, err)
	}

	if err := h.m.PrepareLoad(ctx, Want{Model: fitModelName, Recipe: "short"}); err != nil {
		t.Errorf("PrepareLoad with the recipe = %v, want nil: the recipe fits", err)
	}
	var refused *LoadError
	if err := h.m.PrepareLoad(ctx, Want{Model: fitModelName}); !errors.As(err, &refused) || refused.Class != wontFitLoadClass {
		t.Errorf("PrepareLoad with the saved settings = %v, want the will-not-fit *LoadError", err)
	}
}

// TestALoadingInstanceOfTheSameModelWithAnotherRecipeIsBusy: while the model
// loads with one recipe, a request for another recipe of it gets busy. A
// request for the plain name takes the loading instance.
func TestALoadingInstanceOfTheSameModelWithAnotherRecipeIsBusy(t *testing.T) {
	h := newHarness(t)
	h.saveRecipeFor(demoModel, "short", map[string]any{"speed": 42.0})
	h.saveRecipeFor(demoModel, "long", map[string]any{"speed": 7.0})
	started, err := h.m.Start(t.Context(), StartRequest{Model: demoModel, Recipe: "short"})
	if err != nil {
		t.Fatalf("Start with the recipe short: %v", err)
	}

	_, err = h.m.Swap(t.Context(), Want{Model: demoModel, Recipe: "long"}, "")
	wantCode(t, err, apitypes.CodeBusy)
	got, err := h.m.Swap(t.Context(), Want{Model: demoModel}, "")
	if err != nil || got.ID != started.ID {
		t.Errorf("Swap of the plain name = %s, %v; want the loading instance %s", got.ID, err, started.ID)
	}
	if n := len(h.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}

// TestAComebackOfAnInstanceWithoutShownSettingsDropsItsRecipe: an instance
// that an earlier daemon started shows only the settings that differ from the
// defaults. Without any, its comeback reads the saved settings, so the name of
// its recipe is dropped. With shown settings, the name stays.
func TestAComebackOfAnInstanceWithoutShownSettingsDropsItsRecipe(t *testing.T) {
	cases := []struct {
		name  string
		shown map[string]any
		want  string
	}{
		{"no setting is shown", nil, ""},
		{"a setting is shown", map[string]any{"speed": 42.0}, "short"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.saveRecipeFor(demoModel, "short", map[string]any{"speed": 42.0})
			h.saveRecipeFor(otherModel, "bad", map[string]any{"fail": string(fake.FailRefuse)})
			h.save(map[string]any{"speed": 7.0})
			old := h.readyWith(demoModel, "short")
			// The instance is as an earlier daemon left it: this daemon knows
			// none of its options, and its snapshot shows only the given settings.
			h.m.mu.Lock()
			in := h.m.findLocked(old.ID)
			in.options = nil
			in.snap.Settings = tc.shown
			h.m.mu.Unlock()

			swapped, err := h.m.Swap(t.Context(), Want{Model: otherModel, Recipe: "bad"}, old.ID)
			if err != nil {
				t.Fatalf("Swap: %v", err)
			}
			wantFailure(t, h.ended(swapped.ID), apitypes.FailureEngineExited, engine.ExitRefusedSetting)
			back := h.newest()
			if back.Model != demoModel || back.StartReason != apitypes.StartReasonSwapFailed {
				t.Fatalf("the newest instance = %+v, want %s after the failed swap", back, demoModel)
			}
			if back.Recipe != tc.want {
				t.Errorf("the recipe of the model that came back = %q, want %q", back.Recipe, tc.want)
			}
		})
	}
}

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// sentinelValue is a setting value that no output of list or rm may hold.
const sentinelValue = "sentinel-value-71"

// fakeRecipes is a fake daemon for the recipes commands. It records the model
// IDs that the settings and the deletes name.
type fakeRecipes struct {
	*fakeFleet
	asked     []string
	deletes   []string
	deleteErr error
	saves     []savedRecipe
	saveErr   error
}

// savedRecipe is one save that the fake received.
type savedRecipe struct {
	model, name string
	options     map[string]any
}

// SaveRecipe records the save. It answers with the settings of the fake and
// the saved recipe in them, sorted by name, or with saveErr.
func (f *fakeRecipes) SaveRecipe(_ context.Context, model, name string, options map[string]any) (apitypes.ModelSettingsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves = append(f.saves, savedRecipe{model: model, name: name, options: options})
	if f.saveErr != nil {
		return apitypes.ModelSettingsResponse{}, f.saveErr
	}
	out := f.settings
	out.Recipes = nil
	for _, r := range f.settings.Recipes {
		if r.Name != name {
			out.Recipes = append(out.Recipes, r)
		}
	}
	out.Recipes = append(out.Recipes, apitypes.LaunchRecipe{Name: name, Options: options})
	slices.SortFunc(out.Recipes, func(a, b apitypes.LaunchRecipe) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// ModelSettings records the model ID that the command asks for.
func (f *fakeRecipes) ModelSettings(ctx context.Context, model string) (apitypes.ModelSettingsResponse, error) {
	f.mu.Lock()
	f.asked = append(f.asked, model)
	f.mu.Unlock()
	return f.fakeFleet.ModelSettings(ctx, model)
}

// DeleteRecipe records the delete and answers with deleteErr.
func (f *fakeRecipes) DeleteRecipe(_ context.Context, model, name string) (apitypes.ModelSettingsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, model+" "+name)
	return apitypes.ModelSettingsResponse{}, f.deleteErr
}

// sourdoughRecipes is a daemon with one model that has two recipes. The
// value of one setting is the sentinel.
func sourdoughRecipes() *fakeRecipes {
	return &fakeRecipes{fakeFleet: &fakeFleet{
		models: []apitypes.Model{
			{ID: "sourdough-7b", Name: "Sourdough 7B", ServedName: "sourdough-served", Alias: "sourdough"},
			{ID: "tern-9b", Name: "Tern 9B"},
		},
		settings: apitypes.ModelSettingsResponse{Model: "sourdough-7b", Recipes: []apitypes.LaunchRecipe{
			{Name: "long", Options: map[string]any{"max-context": float64(32768), "resident-budget-gib": float64(8)}},
			{Name: "short", Options: map[string]any{"max-context": float64(4096), "api-note": sentinelValue}},
		}},
	}}
}

// recipesDepsFor returns the dependencies of the recipes commands for a fake
// daemon, with a terminal or without one.
func recipesDepsFor(f *fakeRecipes, terminal bool) *recipesDeps {
	serve := fakeServeDeps(f.fakeFleet)
	serve.isTerminal = func(any) bool { return terminal }
	return &recipesDeps{
		serveDeps: serve,
		recipes:   func(config.Layout) (recipesAPI, error) { return f, nil },
	}
}

// runRecipes runs spork recipes with the arguments.
func runRecipes(t *testing.T, deps *recipesDeps, in string, args ...string) result {
	t.Helper()
	cmd := newRecipesCmd(deps)
	var out, errOut bytes.Buffer
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetIn(strings.NewReader(in))
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return result{code: exitCodeOf(err, &errOut), stdout: out.String(), stderr: errOut.String()}
}

// TestRecipesList checks the table of the names of the settings.
func TestRecipesList(t *testing.T) {
	r := runRecipes(t, recipesDepsFor(sourdoughRecipes(), false), "", "list", "sourdough-7b")
	r.wantCode(t, ExitOK)
	want := "RECIPE  SETTINGS\n" +
		"long    max-context, resident-budget-gib\n" +
		"short   api-note, max-context\n"
	if r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
}

// TestRecipesListEmpty checks the line of a model with no recipes.
func TestRecipesListEmpty(t *testing.T) {
	f := sourdoughRecipes()
	f.settings.Recipes = nil
	r := runRecipes(t, recipesDepsFor(f, false), "", "list", "sourdough-7b")
	r.wantCode(t, ExitOK)
	if want := "Sourdough 7B has no recipes. Save one with spork recipes set.\n"; r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
}

// TestRecipesListJSON checks the document, and that an empty list is [].
func TestRecipesListJSON(t *testing.T) {
	r := runRecipes(t, recipesDepsFor(sourdoughRecipes(), false), "", "list", "sourdough-7b", "--json")
	r.wantCode(t, ExitOK)
	var got any
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	want := map[string]any{
		"model": "sourdough-7b", "model_name": "Sourdough 7B",
		"recipes": []any{
			map[string]any{"name": "long", "settings": []any{"max-context", "resident-budget-gib"}},
			map[string]any{"name": "short", "settings": []any{"api-note", "max-context"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("JSON = %v, want %v", got, want)
	}
	f := sourdoughRecipes()
	f.settings.Recipes = nil
	empty := runRecipes(t, recipesDepsFor(f, false), "", "list", "sourdough-7b", "--json")
	if !strings.Contains(empty.stdout, `"recipes": []`) {
		t.Errorf("empty JSON = %s, want \"recipes\": []", empty.stdout)
	}
}

// TestRecipesListPrintsNoValue: a value is in no output of list and rm, and in
// no log line. Only show prints one.
func TestRecipesListPrintsNoValue(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	listed := runRecipes(t, recipesDepsFor(sourdoughRecipes(), false), "", "list", "sourdough-7b")
	listedJSON := runRecipes(t, recipesDepsFor(sourdoughRecipes(), false), "", "list", "sourdough-7b", "--json")
	deleted := runRecipes(t, recipesDepsFor(sourdoughRecipes(), true), "delete\n", "rm", "sourdough-7b", "short")
	deleted.wantCode(t, ExitOK)
	for name, out := range map[string]string{"list": listed.stdout, "list --json": listedJSON.stdout,
		"rm": deleted.stdout, "rm stderr": deleted.stderr, "list stderr": listed.stderr} {
		if strings.Contains(out, sentinelValue) {
			t.Errorf("%s holds the value: %q", name, out)
		}
	}
	if strings.Contains(logs.String(), sentinelValue) {
		t.Errorf("a log line holds the value: %q", logs.String())
	}
}

// TestRecipesShow checks the table of the values, sorted by name.
func TestRecipesShow(t *testing.T) {
	r := runRecipes(t, recipesDepsFor(sourdoughRecipes(), false), "", "show", "sourdough-7b", "long")
	r.wantCode(t, ExitOK)
	want := "SETTING              VALUE\n" +
		"max-context          32768\n" +
		"resident-budget-gib  8\n"
	if r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
}

// TestRecipesShowJSON checks the document of one recipe.
func TestRecipesShowJSON(t *testing.T) {
	r := runRecipes(t, recipesDepsFor(sourdoughRecipes(), false), "", "show", "sourdough-7b", "long", "--json")
	r.wantCode(t, ExitOK)
	var got any
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	want := map[string]any{"model": "sourdough-7b", "model_name": "Sourdough 7B", "name": "long",
		"options": map[string]any{"max-context": float64(32768), "resident-budget-gib": float64(8)}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("JSON = %v, want %v", got, want)
	}
}

// TestRecipesShowUnknown checks the refusal and its list of the saved recipes.
func TestRecipesShowUnknown(t *testing.T) {
	r := runRecipes(t, recipesDepsFor(sourdoughRecipes(), false), "", "show", "sourdough-7b", "medium")
	r.wantCode(t, exitRefused)
	if !strings.Contains(r.stderr, "[recipe_not_found]") || !strings.Contains(r.stderr, "long") {
		t.Errorf("stderr = %q, want the code and the saved recipes", r.stderr)
	}
}

// TestRecipesRm checks the answers to the question. A delete is sent only for
// the flag and for the word.
func TestRecipesRm(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		answer     string
		wantDelete bool
		wantLine   string
	}{
		{name: "the flag", args: []string{"rm", "sourdough-7b", "long", "--yes"}, wantDelete: true},
		{name: "the word", args: []string{"rm", "sourdough-7b", "long"}, answer: "delete\n", wantDelete: true},
		{name: "enter", args: []string{"rm", "sourdough-7b", "long"}, answer: "\n"},
		{name: "another word", args: []string{"rm", "sourdough-7b", "long"}, answer: "remove\n"},
		{name: "no answer at all", args: []string{"rm", "sourdough-7b", "long"}, answer: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := sourdoughRecipes()
			r := runRecipes(t, recipesDepsFor(f, true), tt.answer, tt.args...)
			r.wantCode(t, ExitOK)
			if !strings.Contains(r.stdout, `Delete the recipe "long" of Sourdough 7B (sourdough-7b).`) {
				t.Errorf("stdout lacks the preview:\n%s", r.stdout)
			}
			if tt.wantDelete {
				if !slices.Equal(f.deletes, []string{"sourdough-7b long"}) {
					t.Errorf("deletes = %q, want one delete of long", f.deletes)
				}
				if !strings.Contains(r.stdout, `Deleted the recipe "long" of Sourdough 7B.`) {
					t.Errorf("stdout lacks the result:\n%s", r.stdout)
				}
				return
			}
			if len(f.deletes) != 0 {
				t.Errorf("deletes = %q, want none", f.deletes)
			}
			if !strings.Contains(r.stdout, "Nothing was deleted.") {
				t.Errorf("stdout lacks the refusal line:\n%s", r.stdout)
			}
		})
	}
}

// TestRecipesRmWithoutATerminal: without --yes and a terminal, the command
// refuses before any request.
func TestRecipesRmWithoutATerminal(t *testing.T) {
	f := sourdoughRecipes()
	r := runRecipes(t, recipesDepsFor(f, false), "delete\n", "rm", "sourdough-7b", "long")
	r.wantCode(t, ExitError)
	if !strings.Contains(r.stderr, "[confirm_needed]") {
		t.Errorf("stderr = %q, want [confirm_needed]", r.stderr)
	}
	if f.modelsCalls != 0 || f.settingsCalls != 0 || len(f.deletes) != 0 {
		t.Errorf("calls: models %d, settings %d, deletes %q; want none", f.modelsCalls, f.settingsCalls, f.deletes)
	}
}

// TestRecipesRmUnknownAndGoneMeanwhile: an unknown name is refused before the
// delete, and a recipe that another program deleted first gets its code.
func TestRecipesRmUnknownAndGoneMeanwhile(t *testing.T) {
	f := sourdoughRecipes()
	r := runRecipes(t, recipesDepsFor(f, true), "", "rm", "sourdough-7b", "medium", "--yes")
	r.wantCode(t, exitRefused)
	if !strings.Contains(r.stderr, "[recipe_not_found]") || len(f.deletes) != 0 {
		t.Errorf("unknown: stderr = %q, deletes = %q", r.stderr, f.deletes)
	}

	g := sourdoughRecipes()
	g.deleteErr = &client.Error{Status: 404, Code: apitypes.CodeRecipeNotFound, Message: "The model has no such recipe."}
	r = runRecipes(t, recipesDepsFor(g, true), "", "rm", "sourdough-7b", "long", "--yes")
	r.wantCode(t, exitRefused)
	if !strings.Contains(r.stderr, "[recipe_not_found]") {
		t.Errorf("gone: stderr = %q, want [recipe_not_found]", r.stderr)
	}
}

// TestRecipesRmLate: a delete that runs out of time says that the recipe may
// be deleted, and exits with 4.
func TestRecipesRmLate(t *testing.T) {
	f := sourdoughRecipes()
	f.deleteErr = context.DeadlineExceeded
	r := runRecipes(t, recipesDepsFor(f, true), "", "rm", "sourdough-7b", "long", "--yes")
	r.wantCode(t, exitNoAnswer)
	if !strings.Contains(r.stderr, "The recipe may be deleted.") {
		t.Errorf("stderr = %q, want the words for a late delete", r.stderr)
	}
}

// TestRecipesTakeTheNamesOfAModel: the ID, the served name, the short name and
// the display name find the model. A name that two models share exits with 5.
func TestRecipesTakeTheNamesOfAModel(t *testing.T) {
	for _, arg := range []string{"sourdough-7b", "sourdough-served", "sourdough", "Sourdough 7B"} {
		f := sourdoughRecipes()
		r := runRecipes(t, recipesDepsFor(f, false), "", "list", arg)
		r.wantCode(t, ExitOK)
		if !slices.Equal(f.asked, []string{"sourdough-7b"}) {
			t.Errorf("%s: settings asked for %q, want sourdough-7b", arg, f.asked)
		}
	}

	f := sourdoughRecipes()
	f.models = []apitypes.Model{
		{ID: "alpha-1", Name: "Alpha", ServedName: "shared"},
		{ID: "beta-1", Name: "Beta", ServedName: "shared"},
	}
	r := runRecipes(t, recipesDepsFor(f, false), "", "list", "shared")
	r.wantCode(t, exitNotFound)
	if len(f.asked) != 0 {
		t.Errorf("settings asked for %q, want none", f.asked)
	}
}

// TestRecipesNotRunning: each command exits with 3 when Spork does not run.
func TestRecipesNotRunning(t *testing.T) {
	for _, args := range [][]string{
		{"list", "sourdough-7b"},
		{"show", "sourdough-7b", "long"},
		{"rm", "sourdough-7b", "long", "--yes"},
	} {
		f := sourdoughRecipes()
		f.modelsErr = client.ErrNotRunning
		r := runRecipes(t, recipesDepsFor(f, true), "", args...)
		r.wantCode(t, exitNotRunning)
	}
}

// TestRecipesUsage: a wrong number of arguments and an empty NAME exit with 2,
// before any request.
func TestRecipesUsage(t *testing.T) {
	for _, args := range [][]string{
		{"list"},
		{"list", "sourdough-7b", "extra"},
		{"show", "sourdough-7b"},
		{"show", "sourdough-7b", " "},
		{"rm", "sourdough-7b"},
		{"rm", "sourdough-7b", ""},
	} {
		f := sourdoughRecipes()
		r := runRecipes(t, recipesDepsFor(f, true), "", args...)
		r.wantCode(t, ExitUsage)
		if f.modelsCalls != 0 || f.settingsCalls != 0 || len(f.deletes) != 0 {
			t.Errorf("%q: calls made; want none", args)
		}
		if strings.Contains(r.stdout+r.stderr, sentinelValue) {
			t.Errorf("%q: output holds a value", args)
		}
	}
}

// TestRecipesCompletion: the first argument completes the models, the second
// one the recipes of the model, and nothing comes after that.
func TestRecipesCompletion(t *testing.T) {
	deps := recipesDepsFor(sourdoughRecipes(), false)
	models := runCompletion(t, newRecipesCmd(deps), "recipes", "show", "")
	if !strings.Contains(models, "sourdough-7b") || strings.Contains(models, "long") {
		t.Errorf("first argument = %q, want the models only", models)
	}
	names := runCompletion(t, newRecipesCmd(deps), "recipes", "show", "sourdough-7b", "")
	if !strings.Contains(names, "long") || !strings.Contains(names, "short") {
		t.Errorf("second argument = %q, want the recipe names", names)
	}
	after := runCompletion(t, newRecipesCmd(deps), "recipes", "show", "sourdough-7b", "long", "")
	if strings.Contains(after, "long") || strings.Contains(after, "sourdough") {
		t.Errorf("after the NAME = %q, want nothing", after)
	}
}

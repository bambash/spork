package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// setSettings are the launch settings of the engine of the sourdough model,
// one of each type that the value of a setting can have.
func setSettings() []apitypes.Setting {
	return []apitypes.Setting{
		{Key: "max-context", Type: apitypes.SettingInt},
		{Key: "rope-scale", Type: apitypes.SettingFloat},
		{Key: "keep-warm", Type: apitypes.SettingBool},
		{Key: "mode", Type: apitypes.SettingChoice, Choices: []string{"fast", "slow"}},
		{Key: "label", Type: apitypes.SettingString},
		{Key: "api-note", Type: apitypes.SettingString},
		{Key: "resident-budget-gib", Type: apitypes.SettingFloat},
	}
}

// setFake returns the sourdough daemon with the settings that the set tests use.
func setFake() *fakeRecipes {
	f := sourdoughRecipes()
	f.settings.Settings = setSettings()
	return f
}

// proposedCap is a proposal of the RAM cap that the rules make for the model.
func proposedCap(value float64) apitypes.LaunchProposal {
	return apitypes.LaunchProposal{
		Status:  apitypes.ProposalProposed,
		Applies: true,
		Values: []apitypes.ProposedSetting{{
			Key: ramCapKey, Value: value, Rule: apitypes.ProposalRuleResidentBudget30,
		}},
	}
}

// withStatus returns the proposal with another status.
func withStatus(p apitypes.LaunchProposal, status string) apitypes.LaunchProposal {
	p.Status = status
	return p
}

// TestRecipesSetSendsTypedValues: each value gets the JSON type of its setting,
// and a text setting keeps digits and an "=" as text.
func TestRecipesSetSendsTypedValues(t *testing.T) {
	f := setFake()
	r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", "long",
		"max-context=32768", "rope-scale=0.5", "keep-warm=true", "mode=fast", "label=2024", "api-note=a=b")
	r.wantCode(t, ExitOK)
	if len(f.saves) != 1 {
		t.Fatalf("saves = %d, want 1", len(f.saves))
	}
	want := map[string]any{"max-context": int64(32768), "rope-scale": 0.5, "keep-warm": true,
		"mode": "fast", "label": "2024", "api-note": "a=b"}
	if got := f.saves[0].options; !reflect.DeepEqual(got, want) {
		t.Errorf("options = %#v, want %#v", got, want)
	}
}

// TestRecipesSetLeavesABadValueToTheDaemon: a value that does not fit its type,
// a value NaN, and a key that the engine does not list are sent as text. The
// daemon refuses them with its code.
func TestRecipesSetLeavesABadValueToTheDaemon(t *testing.T) {
	f := setFake()
	r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", "long",
		"max-context=many", "rope-scale=NaN", "nope=1")
	r.wantCode(t, ExitOK)
	want := map[string]any{"max-context": "many", "rope-scale": "NaN", "nope": "1"}
	if got := f.saves[0].options; !reflect.DeepEqual(got, want) {
		t.Errorf("options = %#v, want %#v", got, want)
	}

	g := setFake()
	g.saveErr = &client.Error{Status: 400, Code: apitypes.CodeOptionValueInvalid, Message: "The engine does not take this value."}
	r = runRecipes(t, recipesDepsFor(g, false), "", "set", "sourdough-7b", "long", "max-context=many")
	r.wantCode(t, exitRefused)
	if !strings.Contains(r.stderr, "[option_value_invalid]") {
		t.Errorf("stderr = %q, want [option_value_invalid]", r.stderr)
	}
}

// TestRecipesSetUsage: each wrong use exits with 2, makes no request, and prints
// no value, not even the text of an argument that has no "=".
func TestRecipesSetUsage(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// text, when set, is a message that the wrong use must print.
		text string
	}{
		{name: "fewer than two arguments", args: []string{"set", "sourdough-7b"}},
		{name: "empty MODEL", args: []string{"set", " ", "long", "max-context=1"}},
		{name: "empty NAME", args: []string{"set", "sourdough-7b", "", "max-context=1"}},
		{name: "no pair and no --from-current", args: []string{"set", "sourdough-7b", "long"}},
		{name: "an argument without =", args: []string{"set", "sourdough-7b", "long", sentinelValue}},
		{name: "an empty key", args: []string{"set", "sourdough-7b", "long", "=" + sentinelValue}},
		{name: "an empty value", args: []string{"set", "sourdough-7b", "long", "max-context="}},
		{name: "a key twice", args: []string{"set", "sourdough-7b", "long", "max-context=" + sentinelValue, "max-context=2"}},
		{name: "the second of two pairs without =", args: []string{"set", "sourdough-7b", "long", "max-context=1", sentinelValue}},
		{name: "a value without its key, ending in =", args: []string{"set", "sourdough-7b", "long", sentinelValue + "="}},
		{name: "a dash after a valid pair", args: []string{"set", "sourdough-7b", "long", "max-context=1", "-max-context=" + sentinelValue}, text: setFlagText},
		{name: "a pair with one dash", args: []string{"set", "sourdough-7b", "long", "-max-context=" + sentinelValue}, text: setFlagText},
		{name: "a flag that does not exist", args: []string{"set", "sourdough-7b", "long", "--nope=" + sentinelValue}, text: setFlagText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := setFake()
			r := runRecipes(t, recipesDepsFor(f, false), "", tt.args...)
			r.wantCode(t, ExitUsage)
			if f.modelsCalls != 0 || f.settingsCalls != 0 || len(f.saves) != 0 {
				t.Errorf("calls: models %d, settings %d, saves %d; want none", f.modelsCalls, f.settingsCalls, len(f.saves))
			}
			if strings.Contains(r.stdout+r.stderr, sentinelValue) {
				t.Errorf("output holds a value: %q %q", r.stdout, r.stderr)
			}
			if tt.text != "" && !strings.Contains(r.stderr, tt.text) {
				t.Errorf("stderr = %q, want %q", r.stderr, tt.text)
			}
		})
	}
}

// TestRecipesSetNumbersThePairs: a wrong use names a pair by its place, and
// counts the pairs from 1.
func TestRecipesSetNumbersThePairs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "no =", args: []string{"max-context=1", "bad"}, want: "setting 2 does not have the form KEY=VALUE"},
		{name: "no value", args: []string{"max-context=1", "api-note=" + sentinelValue + "x", "label="}, want: "setting 3 has no value"},
		{name: "a key twice", args: []string{"max-context=1", "label=a", "max-context=2"}, want: "settings 1 and 3 name the same setting"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := setFake()
			args := append([]string{"set", "sourdough-7b", "long"}, tt.args...)
			r := runRecipes(t, recipesDepsFor(f, false), "", args...)
			r.wantCode(t, ExitUsage)
			if !strings.Contains(r.stderr, tt.want) {
				t.Errorf("stderr = %q, want %q", r.stderr, tt.want)
			}
		})
	}
}

// TestRecipesSetFlagsStillWork: the help and the flags of the command still work
// with the flag error text.
func TestRecipesSetFlagsStillWork(t *testing.T) {
	f := setFake()
	help := runRecipes(t, recipesDepsFor(f, false), "", "set", "--help")
	help.wantCode(t, ExitOK)
	if !strings.Contains(help.stdout, "--from-current") {
		t.Errorf("help lacks --from-current:\n%s", help.stdout)
	}
	r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", "long", "--from-current", "--json", "max-context=4096")
	r.wantCode(t, ExitOK)
	if len(f.saves) != 1 {
		t.Errorf("saves = %d, want 1", len(f.saves))
	}
}

// TestRecipesSetName: a name that the rule refuses exits with 6 and
// [recipe_invalid] before any request.
func TestRecipesSetName(t *testing.T) {
	for _, name := range []string{"Long", "a:b", ".."} {
		f := setFake()
		r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", name, "max-context=1")
		r.wantCode(t, exitRefused)
		if !strings.Contains(r.stderr, "[recipe_invalid]") {
			t.Errorf("%q: stderr = %q, want [recipe_invalid]", name, r.stderr)
		}
		if f.settingsCalls != 0 || len(f.saves) != 0 {
			t.Errorf("%q: settings %d, saves %d; want none", name, f.settingsCalls, len(f.saves))
		}
	}
}

// TestRecipesSetFromCurrent: the save holds every setting in use, the full
// context included, with the changed pair.
func TestRecipesSetFromCurrent(t *testing.T) {
	f := setFake()
	f.settings.Effective = []apitypes.EffectiveSetting{
		{Key: "max-context", Value: float64(32768), Source: apitypes.SettingSourceDefaultContext},
		{Key: "resident-budget-gib", Value: float64(8), Source: apitypes.SettingSourceProposal},
	}
	f.settings.Proposal = proposedCap(8)
	r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", "short", "--from-current", "max-context=4096")
	r.wantCode(t, ExitOK)
	want := map[string]any{"max-context": int64(4096), "resident-budget-gib": float64(8)}
	if len(f.saves) != 1 || !reflect.DeepEqual(f.saves[0].options, want) {
		t.Errorf("saves = %#v, want one save with %#v", f.saves, want)
	}
	if strings.Contains(r.stderr, "Caution:") {
		t.Errorf("stderr = %q, want no caution: the cap is held", r.stderr)
	}
}

// TestRecipesSetFromCurrentWithSavedSettings: the saved settings are the
// settings in use, so the proposal does not add its cap to the recipe.
func TestRecipesSetFromCurrentWithSavedSettings(t *testing.T) {
	f := setFake()
	f.settings.Effective = []apitypes.EffectiveSetting{
		{Key: "max-context", Value: float64(8192), Source: apitypes.SettingSourceSaved},
	}
	f.settings.Proposal = proposedCap(8)
	r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", "long", "--from-current")
	r.wantCode(t, ExitOK)
	want := map[string]any{"max-context": float64(8192)}
	if len(f.saves) != 1 || !reflect.DeepEqual(f.saves[0].options, want) {
		t.Errorf("saves = %#v, want one save with %#v", f.saves, want)
	}
}

// TestRecipesSetCaution: the caution prints only when the proposal holds a RAM
// cap, the proposal is not ignored, and the recipe holds no cap.
func TestRecipesSetCaution(t *testing.T) {
	ignored := proposedCap(8)
	ignored.Ignored = true
	savedNoCap := []apitypes.EffectiveSetting{{Key: "max-context", Value: float64(8192), Source: apitypes.SettingSourceSaved}}
	heldNoRule := []apitypes.EffectiveSetting{
		{Key: "max-context", Value: float64(32768), Source: apitypes.SettingSourceDefaultContext},
		{Key: ramCapKey, Value: float64(8), Source: apitypes.SettingSourceProposal},
	}
	tests := []struct {
		name      string
		args      []string
		effective []apitypes.EffectiveSetting
		proposal  apitypes.LaunchProposal
		want      bool
	}{
		{name: "proposed and not held", args: []string{"max-context=4096"}, proposal: proposedCap(8), want: true},
		{name: "held by a pair", args: []string{"max-context=4096", "resident-budget-gib=8"}, proposal: proposedCap(8)},
		{name: "held with another value", args: []string{"resident-budget-gib=6"}, proposal: proposedCap(8)},
		{name: "held by --from-current", args: []string{"--from-current"}, effective: heldNoRule, proposal: proposedCap(8)},
		{name: "saved settings without the cap and --from-current", args: []string{"--from-current"},
			effective: savedNoCap, proposal: proposedCap(8), want: true},
		{name: "ignored", args: []string{"max-context=4096"}, proposal: ignored},
		// The values are set on purpose: the status alone must stop the caution.
		{name: "status no_rule", args: []string{"max-context=4096"},
			proposal: withStatus(proposedCap(8), apitypes.ProposalNoRule)},
		{name: "status not_spark", args: []string{"max-context=4096"},
			proposal: withStatus(proposedCap(8), apitypes.ProposalNotSpark)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := setFake()
			f.settings.Proposal = tt.proposal
			f.settings.Effective = tt.effective
			args := append([]string{"set", "sourdough-7b", "long"}, tt.args...)
			r := runRecipes(t, recipesDepsFor(f, false), "", args...)
			r.wantCode(t, ExitOK)
			if got := strings.Contains(r.stderr, "Caution:"); got != tt.want {
				t.Errorf("caution = %v, want %v; stderr = %q", got, tt.want, r.stderr)
			}
			if len(f.saves) != 1 {
				t.Errorf("saves = %d, want 1: the caution does not stop the save", len(f.saves))
			}
		})
	}
}

// TestRecipesSetCautionText: the caution names the model, the cap, and the
// pair that adds it.
func TestRecipesSetCautionText(t *testing.T) {
	f := setFake()
	f.settings.Proposal = proposedCap(8)
	r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", "long", "max-context=4096")
	r.wantCode(t, ExitOK)
	for _, w := range []string{
		"Caution: Spork proposes a RAM cap for Sourdough 7B on this machine: resident-budget-gib=8.",
		`The recipe "long" holds none, so a load with it has no RAM cap and can fail.`,
		"To add the cap, run this command again with resident-budget-gib=8.",
	} {
		if !strings.Contains(r.stderr, w) {
			t.Errorf("stderr lacks %q:\n%s", w, r.stderr)
		}
	}
}

// orderFake records whether the caution was printed before the save.
type orderFake struct {
	*fakeRecipes
	errOut   *bytes.Buffer
	sawFirst bool
}

// SaveRecipe notes the caution on standard error, then saves.
func (o *orderFake) SaveRecipe(ctx context.Context, model, name string, options map[string]any) (apitypes.ModelSettingsResponse, error) {
	o.sawFirst = strings.Contains(o.errOut.String(), "Caution:")
	return o.fakeRecipes.SaveRecipe(ctx, model, name, options)
}

// TestRecipesSetCautionComesBeforeTheSave: the caution is on standard error
// before the request that saves the recipe.
func TestRecipesSetCautionComesBeforeTheSave(t *testing.T) {
	f := setFake()
	f.settings.Proposal = proposedCap(8)
	var errOut bytes.Buffer
	o := &orderFake{fakeRecipes: f, errOut: &errOut}
	deps := &recipesDeps{
		serveDeps: fakeServeDeps(f.fakeFleet),
		recipes:   func(config.Layout) (recipesAPI, error) { return o, nil },
	}
	cmd := newRecipesCmd(deps)
	var out bytes.Buffer
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"set", "sourdough-7b", "long", "max-context=4096"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("set: %v", err)
	}
	if !o.sawFirst {
		t.Errorf("the caution was not printed before the save; stderr = %q", errOut.String())
	}
}

// TestRecipesSetJSON: standard output holds one document; the first line and
// the caution go to standard error.
func TestRecipesSetJSON(t *testing.T) {
	f := setFake()
	f.settings.Proposal = proposedCap(8)
	r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", "long", "max-context=4096", "--json")
	r.wantCode(t, ExitOK)
	var got map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, r.stdout)
	}
	want := map[string]any{"model": "sourdough-7b", "model_name": "Sourdough 7B", "name": "long",
		"options": map[string]any{"max-context": float64(4096)}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("JSON = %v, want %v", got, want)
	}
	if !strings.Contains(r.stderr, "Caution:") || !strings.Contains(r.stderr, `Saved the recipe "long" of Sourdough 7B.`) {
		t.Errorf("stderr = %q, want the caution and the first line", r.stderr)
	}
}

// TestRecipesSetReplaces: a name that exists is replaced, and the first line says so.
func TestRecipesSetReplaces(t *testing.T) {
	r := runRecipes(t, recipesDepsFor(setFake(), false), "", "set", "sourdough-7b", "long", "max-context=4096")
	r.wantCode(t, ExitOK)
	if !strings.Contains(r.stdout, `Saved the recipe "long" of Sourdough 7B. It replaces the recipe that had this name.`) {
		t.Errorf("stdout = %q, want the replace words", r.stdout)
	}

	fresh := runRecipes(t, recipesDepsFor(setFake(), false), "", "set", "sourdough-7b", "fresh", "max-context=4096")
	fresh.wantCode(t, ExitOK)
	if strings.Contains(fresh.stdout, "replaces") {
		t.Errorf("stdout = %q, want no replace words for a new name", fresh.stdout)
	}
	if !strings.Contains(fresh.stdout, "Load it with spork load sourdough-7b --recipe fresh.") {
		t.Errorf("stdout = %q, want the load hint", fresh.stdout)
	}
}

// TestRecipesSetLate: a save that runs out of time says that the recipe may be
// saved, and exits with 4.
func TestRecipesSetLate(t *testing.T) {
	f := setFake()
	f.saveErr = context.DeadlineExceeded
	r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", "long", "max-context=4096")
	r.wantCode(t, exitNoAnswer)
	if !strings.Contains(r.stderr, "The recipe may be saved.") {
		t.Errorf("stderr = %q, want the words for a late save", r.stderr)
	}
}

// TestRecipesSetLogsNoValue: the value is on standard output, and in no other
// output and no log line.
func TestRecipesSetLogsNoValue(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	f := setFake()
	f.settings.Proposal = proposedCap(8)
	r := runRecipes(t, recipesDepsFor(f, false), "", "set", "sourdough-7b", "long", "api-note="+sentinelValue)
	r.wantCode(t, ExitOK)
	if !strings.Contains(r.stdout, sentinelValue) {
		t.Errorf("stdout = %q, want the value in the table", r.stdout)
	}
	if strings.Contains(r.stderr, sentinelValue) {
		t.Errorf("stderr holds the value: %q", r.stderr)
	}
	if strings.Contains(logs.String(), sentinelValue) {
		t.Errorf("a log line holds the value: %q", logs.String())
	}
}

// TestRecipesAgainstDemoDaemon saves a recipe in the terminal, checks it with
// the settings route and the gateway list, then loads with it and deletes it.
// The demo model has no RAM cap proposal, so the save prints no caution.
func TestRecipesAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.1})
	rd := defaultRecipesDeps()
	rd.serveDeps = fastDeps()

	saved := runCmd(t, newRecipesCmd(rd), "set", "demo-mirepoix-9b", "long", "--from-current", "load-time=0.1")
	saved.wantCode(t, ExitOK)
	if !strings.Contains(saved.stdout, `Saved the recipe "long" of`) {
		t.Errorf("stdout = %q, want the saved line", saved.stdout)
	}
	if strings.Contains(saved.stderr, "Caution:") {
		t.Errorf("stderr = %q, want no caution on the demo", saved.stderr)
	}

	c, err := client.New(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	s, err := c.ModelSettings(ctx, "demo-mirepoix-9b")
	if err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	long, ok := recipeNamed(s.Recipes, "long")
	if !ok {
		t.Fatalf("settings = %+v, want the recipe long", s.Recipes)
	}
	// The same options, saved through the API, must read back the same.
	if err := c.Do(ctx, http.MethodPut, "/api/v1/models/demo-mirepoix-9b/recipes/api",
		apitypes.RecipeRequest{Options: long.Options}, nil); err != nil {
		t.Fatalf("save the recipe through the API: %v", err)
	}
	s, err = c.ModelSettings(ctx, "demo-mirepoix-9b")
	if err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	api, ok := recipeNamed(s.Recipes, "api")
	if !ok || !reflect.DeepEqual(api.Options, long.Options) {
		t.Errorf("api = %+v, want the options of long %+v", api, long.Options)
	}

	// The gateway list names the same recipes as the settings route. It names
	// the model by its served name, which the demo sets to mirepoix-9b.
	info, err := client.ReadRunInfo(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://" + info.GatewayAddr + "/v1/models")
	if err != nil {
		t.Fatalf("GET /v1/models: %v", err)
	}
	defer resp.Body.Close()
	var list struct {
		Data []struct {
			ID      string   `json:"id"`
			Recipes []string `json:"recipes"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode /v1/models: %v", err)
	}
	var gateway []string
	for _, m := range list.Data {
		if m.ID == "mirepoix-9b" {
			gateway = m.Recipes
		}
	}
	listed := runCmd(t, newRecipesCmd(rd), "list", "demo-mirepoix-9b", "--json")
	listed.wantCode(t, ExitOK)
	var doc recipesListDoc
	if err := json.Unmarshal([]byte(listed.stdout), &doc); err != nil {
		t.Fatalf("list --json = %q: %v", listed.stdout, err)
	}
	var names []string
	for _, r := range doc.Recipes {
		names = append(names, r.Name)
	}
	if !slices.Equal(gateway, names) || !slices.Equal(names, []string{"api", "long"}) {
		t.Errorf("gateway recipes = %q, list names = %q, want api and long", gateway, names)
	}

	load := runCmd(t, newLoadCmd(fastDeps()), "demo-mirepoix-9b", "--recipe", "long")
	load.wantCode(t, ExitOK)
	ps := runCmd(t, newPsCmd(fastDeps()), "--json")
	ps.wantCode(t, ExitOK)
	if !strings.Contains(ps.stdout, `"recipe": "long"`) {
		t.Errorf("ps --json = %q, want the recipe long", ps.stdout)
	}

	del := runCmd(t, newRecipesCmd(rd), "rm", "demo-mirepoix-9b", "api", "--yes")
	del.wantCode(t, ExitOK)
}

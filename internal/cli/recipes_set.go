package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/modelname"
)

// ramCapKey is the setting that caps the RAM that the engine keeps.
const ramCapKey = "resident-budget-gib"

// recipeNameText is the refusal of a name that a recipe cannot have. It is the
// rule of internal/modelname in words.
const recipeNameText = "The name of a recipe must have 1 to 32 lower case letters, digits, dots or dashes, and must start and end with a letter or a digit."

// newRecipesSetCmd builds spork recipes set. It saves the launch settings that
// it names as a recipe, and it loads nothing.
func newRecipesSetCmd(deps *recipesDeps) *cobra.Command {
	var fromCurrent, asJSON bool
	cmd := &cobra.Command{
		Use:   "set MODEL NAME [KEY=VALUE...]",
		Short: "Save launch settings as a recipe of a model",
		Long: "Save launch settings as a recipe. " + modelArgHelp + "\n\n" +
			"The recipe holds only the settings that you name. A recipe with the same NAME is replaced as\n" +
			"a whole. With --from-current, the recipe starts from the settings that a load without a recipe\n" +
			"uses now, and each KEY=VALUE changes one of them.\n\n" +
			"The command loads nothing. A change takes effect at the next load with the recipe.",
		Args:              recipeSetArgs,
		ValidArgsFunction: completeRecipeArgs(deps.serveDeps),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRecipesSet(commandContext(cmd), deps, args, fromCurrent, asJSON, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&fromCurrent, "from-current", false, "start from the settings that a load without a recipe uses now")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the saved recipe as JSON")
	// The flag library repeats the argument in its error, and a setting can
	// hold a private value. This text names no argument.
	cmd.SetFlagErrorFunc(func(*cobra.Command, error) error {
		return usageError{setFlagError{}}
	})
	return cmd
}

// setFlagText is the wrong use of a pair that starts with a dash, or of a flag
// that the command does not have. It repeats neither.
const setFlagText = "spork recipes set does not know a flag that was given. A setting has the form KEY=VALUE, with no dash before it."

// setFlagError is the error of setFlagText. It is a type of its own, so that
// the text can end in a full stop.
type setFlagError struct{}

// Error returns setFlagText.
func (setFlagError) Error() string { return setFlagText }

// recipeSetArgs checks that MODEL and NAME are present. A wrong use never
// prints the text of an argument, because a value can be private.
func recipeSetArgs(cmd *cobra.Command, args []string) error {
	if len(args) < 2 {
		// The dots are an argument, so that the message keeps them and the
		// error-strings rule still sees a text that does not end in punctuation.
		return usageError{fmt.Errorf("%s takes MODEL NAME KEY=VALUE%s", cmd.CommandPath(), "...")}
	}
	if strings.TrimSpace(args[0]) == "" {
		return usageError{fmt.Errorf("%s: the MODEL is empty", cmd.CommandPath())}
	}
	if strings.TrimSpace(args[1]) == "" {
		return usageError{fmt.Errorf("%s: the NAME is empty", cmd.CommandPath())}
	}
	return nil
}

// recipePair is one KEY=VALUE of the command. The value is text, as typed.
type recipePair struct {
	key, value string
}

// parseRecipePairs reads the KEY=VALUE arguments. It cuts each one at its first
// "=", so a value can hold more of them. The messages name a pair by its place,
// counted from 1, and never by its text: a key can hold a private value.
func parseRecipePairs(words []string) ([]recipePair, error) {
	first := make(map[string]int, len(words))
	pairs := make([]recipePair, 0, len(words))
	for i, w := range words {
		n := i + 1
		key, value, ok := strings.Cut(w, "=")
		if !ok || key == "" {
			return nil, usageError{fmt.Errorf("setting %d does not have the form KEY=VALUE", n)}
		}
		if value == "" {
			return nil, usageError{fmt.Errorf("setting %d has no value", n)}
		}
		if at, dup := first[key]; dup {
			return nil, usageError{fmt.Errorf("settings %d and %d name the same setting", at, n)}
		}
		first[key] = n
		pairs = append(pairs, recipePair{key: key, value: value})
	}
	return pairs, nil
}

// runRecipesSet checks the arguments, reads the settings of the model, and saves
// the recipe. The caution about a RAM cap goes to stderr before the save.
func runRecipesSet(ctx context.Context, deps *recipesDeps, args []string, fromCurrent, asJSON bool, stdout, stderr io.Writer) error {
	model, name := args[0], args[1]
	pairs, err := parseRecipePairs(args[2:])
	if err != nil {
		return err
	}
	if len(pairs) == 0 && !fromCurrent {
		return usageError{errors.New("recipes set needs a KEY=VALUE or --from-current")}
	}
	if err := modelname.CheckRecipe(name); err != nil {
		return serveError{exit: exitRefused, code: apitypes.CodeRecipeInvalid, message: recipeNameText}
	}
	api, ref, s, err := openRecipes(ctx, deps, model)
	if err != nil {
		return err
	}
	defer api.Close()

	options := map[string]any{}
	if fromCurrent {
		for _, e := range s.Effective {
			options[e.Key] = e.Value
		}
	}
	for _, p := range pairs {
		options[p.key] = recipeValue(s.Settings, p.key, p.value)
	}
	_, replaces := recipeNamed(s.Recipes, name)

	if v, ok := missingCap(s.Proposal, options); ok {
		fmt.Fprintf(stderr, "Caution: Spork proposes a RAM cap for %s on this machine: %s=%s. "+
			"The recipe \"%s\" holds none, so a load with it has no RAM cap and can fail. "+
			"To add the cap, run this command again with %s=%s.\n",
			displayRef(ref), ramCapKey, valueText(v), plain(name), ramCapKey, valueText(v))
	}

	saved, err := bounded(ctx, func(c context.Context) (apitypes.ModelSettingsResponse, error) {
		return api.SaveRecipe(c, ref.ID, name, options)
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return lateAction("The recipe may be saved. See spork recipes list " + plain(ref.ID) + ".")
		}
		return apiError(err)
	}
	r, ok := recipeNamed(saved.Recipes, name)
	if !ok {
		return fmt.Errorf("save a recipe: the answer of Spork has no recipe %q", plain(name))
	}

	first := fmt.Sprintf("Saved the recipe \"%s\" of %s.", plain(name), displayRef(ref))
	if replaces {
		first += " It replaces the recipe that had this name."
	}
	if asJSON {
		fmt.Fprintln(stderr, first)
		return writeJSON(stdout, recipeDocOf(ref, r))
	}
	fmt.Fprintln(stdout, first)
	fmt.Fprintln(stdout)
	if err := printRecipeValues(stdout, r); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "\nLoad it with spork load %s --recipe %s.\n", plain(ref.ID), plain(name))
	return err
}

// missingCap returns the RAM cap that Spork proposes for the model when the
// recipe holds none. A person who ignores the proposal gets no caution (D1606-2).
func missingCap(p apitypes.LaunchProposal, options map[string]any) (any, bool) {
	if _, held := options[ramCapKey]; held || p.Ignored || p.Status != apitypes.ProposalProposed {
		return nil, false
	}
	for _, v := range p.Values {
		if v.Key == ramCapKey {
			return v.Value, true
		}
	}
	return nil, false
}

// recipeValue turns the text of a value into the JSON type of its setting. A
// text that does not fit, and a key that the engine does not list, stay text:
// the daemon refuses them with its own words.
func recipeValue(settings []apitypes.Setting, key, text string) any {
	for _, s := range settings {
		if s.Key != key {
			continue
		}
		switch s.Type {
		case apitypes.SettingBool:
			if text == "true" || text == "false" {
				return text == "true"
			}
		case apitypes.SettingInt:
			if n, err := strconv.ParseInt(text, 10, 64); err == nil {
				return n
			}
		case apitypes.SettingFloat:
			if f, err := strconv.ParseFloat(text, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				return f
			}
		}
		return text
	}
	return text
}

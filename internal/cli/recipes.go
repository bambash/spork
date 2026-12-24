package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// recipesAPI is what the recipes commands ask of the daemon. It has no method
// that starts or stops an instance.
type recipesAPI interface {
	Models(ctx context.Context) ([]apitypes.Model, error)
	Fleet(ctx context.Context) ([]apitypes.Instance, error)
	ModelSettings(ctx context.Context, model string) (apitypes.ModelSettingsResponse, error)
	SaveRecipe(ctx context.Context, model, name string, options map[string]any) (apitypes.ModelSettingsResponse, error)
	DeleteRecipe(ctx context.Context, model, name string) (apitypes.ModelSettingsResponse, error)
	Close()
}

// recipesDeps are the parts of the recipes commands that tests replace. The
// serve dependencies give the layout, the terminal check and the completion.
type recipesDeps struct {
	*serveDeps
	recipes func(config.Layout) (recipesAPI, error)
}

// defaultRecipesDeps returns the real dependencies.
func defaultRecipesDeps() *recipesDeps {
	return &recipesDeps{
		serveDeps: defaultServeDeps(),
		recipes: func(layout config.Layout) (recipesAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
	}
}

// newRecipesCmd builds spork recipes, with its subcommands.
func newRecipesCmd(deps *recipesDeps) *cobra.Command {
	if deps == nil {
		deps = defaultRecipesDeps()
	}
	cmd := &cobra.Command{
		Use:   "recipes",
		Short: "Manage the recipes of a model",
		Long: "A recipe is a named set of launch settings of one model. Load a model with one:\n" +
			"spork load MODEL --recipe NAME. The settings of a recipe replace the saved settings.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(newRecipesListCmd(deps))
	cmd.AddCommand(newRecipesShowCmd(deps))
	cmd.AddCommand(newRecipesSetCmd(deps))
	cmd.AddCommand(newRecipesRmCmd(deps))
	return cmd
}

// newRecipesListCmd builds spork recipes list. It prints the names of the
// settings of each recipe and never a value.
func newRecipesListCmd(deps *recipesDeps) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list MODEL",
		Short: "List the recipes of a model",
		Long: "List the recipes of a model, with the names of their settings. Spork must be running.\n" +
			"Use spork recipes show for the values.\n\n" + modelArgHelp,
		Args:              engineArgs("MODEL"),
		ValidArgsFunction: completeModels(deps.serveDeps, libraryRefs),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRecipesList(commandContext(cmd), deps, args[0], asJSON, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the recipes as JSON")
	return cmd
}

// newRecipesShowCmd builds spork recipes show, the one command that prints
// the values of a recipe.
func newRecipesShowCmd(deps *recipesDeps) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show MODEL NAME",
		Short: "Show the launch settings of a recipe",
		Long: "Show the launch settings of a recipe, with their values. Spork must be running.\n\n" +
			modelArgHelp + " NAME is the name of the recipe.",
		Args:              engineArgs("MODEL", "NAME"),
		ValidArgsFunction: completeRecipeArgs(deps.serveDeps),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRecipesShow(commandContext(cmd), deps, args[0], args[1], asJSON, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the recipe as JSON")
	return cmd
}

// newRecipesRmCmd builds spork recipes rm. It follows spork models rm: a
// preview, the word that confirms, and --yes for scripts.
func newRecipesRmCmd(deps *recipesDeps) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm MODEL NAME",
		Short: "Delete a recipe of a model",
		Long: "Delete a recipe of a model. Spork must be running.\n\n" + modelArgHelp + " NAME is the name of the recipe.\n" +
			"The command prints the names of the settings of the recipe. On a terminal it then asks\n" +
			"you to type \"delete\". Without a terminal it needs --yes.\n" +
			"A delete is final. A model that is loaded with the recipe stays loaded.",
		Args:              engineArgs("MODEL", "NAME"),
		ValidArgsFunction: completeRecipeArgs(deps.serveDeps),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRecipesRm(commandContext(cmd), deps, args[0], args[1], yes, cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "delete without a question, for scripts; the preview is still printed")
	return cmd
}

// completeRecipeArgs completes the MODEL of a command that takes a MODEL and a
// NAME, and then the NAME of that model. Nothing is offered after the NAME.
func completeRecipeArgs(deps *serveDeps) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	models := completeModels(deps, libraryRefs)
	recipes := completeRecipes(deps, 0)
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		switch len(args) {
		case 0:
			return models(cmd, args, toComplete)
		case 1:
			return recipes(cmd, args, toComplete)
		}
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
}

// openRecipes connects, matches MODEL as spork load does, and reads the launch
// settings of the model. The caller closes the API when err is nil. MODEL is a
// model only: MODEL:NAME is not taken here.
func openRecipes(ctx context.Context, deps *recipesDeps, arg string) (recipesAPI, modelRef, apitypes.ModelSettingsResponse, error) {
	layout, err := deps.layout()
	if err != nil {
		return nil, modelRef{}, apitypes.ModelSettingsResponse{}, err
	}
	api, err := deps.recipes(layout)
	if err != nil {
		return nil, modelRef{}, apitypes.ModelSettingsResponse{}, apiError(err)
	}
	fail := func(err error) (recipesAPI, modelRef, apitypes.ModelSettingsResponse, error) {
		api.Close()
		return nil, modelRef{}, apitypes.ModelSettingsResponse{}, err
	}
	models, err := bounded(ctx, api.Models)
	if err != nil {
		return fail(apiError(err))
	}
	var ref modelRef
	err = matchLibrary(ctx, models, api.Fleet, func(cands []modelRef) error {
		found, merr := matchModel(cands, arg)
		ref = found
		return merr
	})
	if err != nil {
		return fail(err)
	}
	s, err := bounded(ctx, func(c context.Context) (apitypes.ModelSettingsResponse, error) {
		return api.ModelSettings(c, ref.ID)
	})
	if err != nil {
		return fail(apiError(err))
	}
	return api, ref, s, nil
}

// recipeSummary is one recipe in the list: its name and the names of its
// settings. It holds no value.
type recipeSummary struct {
	Name     string   `json:"name"`
	Settings []string `json:"settings"`
}

// recipesListDoc is the JSON of spork recipes list.
type recipesListDoc struct {
	Model     string          `json:"model"`
	ModelName string          `json:"model_name"`
	Recipes   []recipeSummary `json:"recipes"`
}

// recipeDoc is the JSON of spork recipes show, and the recipe that spork
// recipes set prints.
type recipeDoc struct {
	Model     string         `json:"model"`
	ModelName string         `json:"model_name"`
	Name      string         `json:"name"`
	Options   map[string]any `json:"options"`
}

// runRecipesList prints the recipes of a model with the names of their
// settings, as a table or as JSON.
func runRecipesList(ctx context.Context, deps *recipesDeps, arg string, asJSON bool, stdout io.Writer) error {
	api, ref, s, err := openRecipes(ctx, deps, arg)
	if err != nil {
		return err
	}
	defer api.Close()
	if asJSON {
		doc := recipesListDoc{Model: ref.ID, ModelName: modelNameOf(ref), Recipes: []recipeSummary{}}
		for _, r := range s.Recipes {
			doc.Recipes = append(doc.Recipes, recipeSummary{Name: r.Name, Settings: optionNames(r.Options)})
		}
		return writeJSON(stdout, doc)
	}
	if len(s.Recipes) == 0 {
		_, err := fmt.Fprintf(stdout, "%s has no recipes. Save one with spork recipes set.\n", displayRef(ref))
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "RECIPE\tSETTINGS")
	for _, r := range s.Recipes {
		fmt.Fprintf(tw, "%s\t%s\n", plain(r.Name), plain(strings.Join(optionNames(r.Options), ", ")))
	}
	return tw.Flush()
}

// runRecipesShow prints the launch settings of one recipe, with their values,
// as a table or as JSON.
func runRecipesShow(ctx context.Context, deps *recipesDeps, arg, name string, asJSON bool, stdout io.Writer) error {
	api, ref, s, err := openRecipes(ctx, deps, arg)
	if err != nil {
		return err
	}
	defer api.Close()
	r, ok := recipeNamed(s.Recipes, name)
	if !ok {
		return unknownRecipe(displayRef(ref), name, s.Recipes)
	}
	if asJSON {
		return writeJSON(stdout, recipeDocOf(ref, r))
	}
	return printRecipeValues(stdout, r)
}

// printRecipeValues prints the launch settings of a recipe as a table, with
// their values.
func printRecipeValues(w io.Writer, r apitypes.LaunchRecipe) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SETTING\tVALUE")
	for _, k := range optionNames(r.Options) {
		fmt.Fprintf(tw, "%s\t%s\n", plain(k), valueText(r.Options[k]))
	}
	return tw.Flush()
}

// runRecipesRm deletes a recipe after a preview. The preview names the
// settings and prints no value. Without --yes, the command asks for the word
// that confirms, and any other answer deletes nothing.
func runRecipesRm(ctx context.Context, deps *recipesDeps, arg, name string, yes bool, in io.Reader, out io.Writer) error {
	// The question needs a person. The check comes first, so a script without
	// --yes learns it before any request.
	if !yes && !deps.isTerminal(in) {
		return confirmNeeded("The input is not a terminal, so spork recipes rm cannot ask. Pass --yes to delete without a question. Nothing was deleted.")
	}
	api, ref, s, err := openRecipes(ctx, deps, arg)
	if err != nil {
		return err
	}
	defer api.Close()
	r, ok := recipeNamed(s.Recipes, name)
	if !ok {
		return unknownRecipe(displayRef(ref), name, s.Recipes)
	}
	fmt.Fprintf(out, "Delete the recipe %q of %s (%s).\n", plain(r.Name), displayRef(ref), plain(ref.ID))
	fmt.Fprintf(out, "It holds these settings: %s.\n", plain(strings.Join(optionNames(r.Options), ", ")))
	fmt.Fprintln(out, "A request that names this recipe gets an error. A model that is loaded with it stays loaded.")
	if !yes {
		fmt.Fprintf(out, "Type %q to delete it, or press Enter to keep it: ", confirmWord)
		answer, _ := bufio.NewReader(in).ReadString('\n')
		if strings.TrimSpace(answer) != confirmWord {
			_, err := fmt.Fprintln(out, "Nothing was deleted.")
			return err
		}
	}
	_, err = bounded(ctx, func(c context.Context) (apitypes.ModelSettingsResponse, error) {
		return api.DeleteRecipe(c, ref.ID, name)
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return lateAction("The recipe may be deleted. See spork recipes list " + plain(ref.ID) + ".")
		}
		return apiError(err)
	}
	_, err = fmt.Fprintf(out, "Deleted the recipe %q of %s.\n", plain(name), displayRef(ref))
	return err
}

// recipeDocOf returns the JSON shape of one recipe of a model.
func recipeDocOf(ref modelRef, r apitypes.LaunchRecipe) recipeDoc {
	options := r.Options
	if options == nil {
		options = map[string]any{}
	}
	return recipeDoc{Model: ref.ID, ModelName: modelNameOf(ref), Name: r.Name, Options: options}
}

// optionNames returns the names of the settings of a recipe, sorted.
func optionNames(options map[string]any) []string {
	names := make([]string, 0, len(options))
	for k := range options {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// modelNameOf returns the name of a model for a document, or its ID when it
// has no name.
func modelNameOf(ref modelRef) string {
	if ref.Name != "" {
		return ref.Name
	}
	return ref.ID
}

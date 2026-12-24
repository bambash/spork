package cli

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
)

// completeLimit is the longest wait for the daemon while a shell completes a
// model name. The shell waits for the list, so a slow daemon gives no list.
const completeLimit = time.Second

// refLister returns the models that a completion offers. It makes one call of
// the daemon.
type refLister func(ctx context.Context, api fleetAPI) ([]modelRef, error)

// libraryRefs lists the models of the library, drafts marked. It serves load
// and run. Only the kind draft marks a draft: an empty kind, from an older
// daemon, is a model.
func libraryRefs(ctx context.Context, api fleetAPI) ([]modelRef, error) {
	models, err := api.Models(ctx)
	if err != nil {
		return nil, err
	}
	return modelRefs(models, nil), nil
}

// instanceRefs lists the models of the instances. Without endedToo, the
// instances that have ended do not count. unload offers the loaded models,
// and logs offers the models that have an instance, ended or not.
func instanceRefs(endedToo bool) refLister {
	return func(ctx context.Context, api fleetAPI) ([]modelRef, error) {
		fleet, err := api.Fleet(ctx)
		if err != nil {
			return nil, err
		}
		var refs []modelRef
		for _, in := range fleet {
			if !endedToo && isEnded(in) {
				continue
			}
			ref := modelRef{ID: in.Model, Name: displayName(in)}
			// The served name counts only for an instance that unload can name.
			// A load and a log match a name against the library, where a
			// name that an ended instance has may belong to two models.
			if unloadable(in) {
				ref.ServedName = in.ServedName
			}
			refs = append(refs, ref)
		}
		return refs, nil
	}
}

// completeModels returns the ValidArgsFunction of a command whose first
// argument is a MODEL. Only the first argument is completed. The directive
// is always "no file completion".
func completeModels(deps *serveDeps, list refLister) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		if len(args) > 0 {
			return nil, directive
		}
		return completeEntries(commandContext(cmd), deps, list), directive
	}
}

// completeEntries returns the entries of the models that list returns,
// drafts left out. It returns none when anything fails: Spork is not running, the token is
// missing, or the answer is late. A completion never starts the daemon and
// never loads a model, and it prints nothing.
func completeEntries(ctx context.Context, deps *serveDeps, list refLister) []string {
	layout, err := deps.layout()
	if err != nil {
		return nil
	}
	api, err := deps.api(layout)
	if err != nil {
		return nil
	}
	defer api.Close()

	limit := deps.completeWait
	if limit <= 0 {
		limit = completeLimit
	}
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	refs, err := list(cctx, api)
	if err != nil {
		return nil
	}

	// A completion offers only what a load can take, and each ID once.
	var unique []modelRef
	index := map[string]int{}
	for _, r := range refs {
		if r.Draft {
			continue
		}
		if i, ok := index[r.ID]; ok {
			// A later instance of the model can state the served name that an
			// earlier, ended instance does not.
			if unique[i].ServedName == "" {
				unique[i].ServedName = r.ServedName
			}
			continue
		}
		index[r.ID] = len(unique)
		unique = append(unique, r)
	}

	// The IDs come first, in their order. The names follow.
	entries := make([]string, 0, 2*len(unique))
	seen := map[string]bool{}
	for _, r := range unique {
		seen[r.ID] = true
		if e, ok := completionEntry(r); ok {
			entries = append(entries, e)
		}
	}
	for _, r := range unique {
		for _, name := range []string{r.Alias, r.ServedName} {
			if name == "" || seen[name] {
				continue
			}
			// A name that two models share is not offered: the command refuses it.
			if got, err := matchModel(unique, name); err != nil || got.ID != r.ID {
				continue
			}
			seen[name] = true
			if e, ok := completionEntry(modelRef{ID: name, Name: r.Name}); ok {
				entries = append(entries, e)
			}
		}
	}
	return entries
}

// completeRecipes returns a completion of the names of the recipes of a model.
// The argument at the index model names the model. It offers nothing when no
// model is named yet or anything fails, and it never offers a file.
func completeRecipes(deps *serveDeps, model int) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		if len(args) <= model {
			return nil, directive
		}
		return recipeEntries(commandContext(cmd), deps, args[model]), directive
	}
}

// recipeEntries returns the names of the recipes of the model that arg names.
// It makes at most three calls of the daemon, all within the limit of completeLimit. It
// returns none when anything fails, and it prints nothing.
func recipeEntries(ctx context.Context, deps *serveDeps, arg string) []string {
	layout, err := deps.layout()
	if err != nil {
		return nil
	}
	api, err := deps.api(layout)
	if err != nil {
		return nil
	}
	defer api.Close()

	limit := deps.completeWait
	if limit <= 0 {
		limit = completeLimit
	}
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	models, err := api.Models(cctx)
	if err != nil {
		return nil
	}
	var id string
	err = matchLibrary(cctx, models, api.Fleet, func(cands []modelRef) error {
		ref, merr := matchModel(cands, arg)
		id = ref.ID
		return merr
	})
	if err != nil {
		return nil
	}
	s, err := api.ModelSettings(cctx, id)
	if err != nil {
		return nil
	}
	var names []string
	for _, r := range s.Recipes {
		if safeID(r.Name) {
			names = append(names, r.Name)
		}
	}
	return names
}

// maxNameRunes is the longest description that a completion entry carries.
const maxNameRunes = 80

// completionEntry is the text of one entry: the ID, a tab, and the
// description. The entry is left out when the ID is not safe. The description
// is dropped, and the entry keeps the ID alone, when it is not safe. A shell
// expands a word list, braces, a tilde, a dollar sign, and a pattern, so the
// rules name the characters that pass, and refuse everything else.
func completionEntry(r modelRef) (string, bool) {
	if !safeID(r.ID) {
		return "", false
	}
	name := plain(r.Name)
	if name == "" || !safeName(name) {
		return r.ID, true
	}
	return r.ID + "\t" + name, true
}

// safeID reports whether every character of id is an ASCII letter, an ASCII
// digit, '.', '_', or '-', and id is not empty and does not start with '-'.
// Spork makes its model IDs from these characters, so the rule drops no real
// model.
func safeID(id string) bool {
	if id == "" || strings.HasPrefix(id, "-") {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// safeName reports whether every rune of name is a Unicode letter or digit, a
// space, '.', '_', '-', or '+', and name is at most maxNameRunes runes.
func safeName(name string) bool {
	n := 0
	for _, r := range name {
		n++
		if n > maxNameRunes {
			return false
		}
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
		case r == ' ', r == '.', r == '_', r == '-', r == '+':
		default:
			return false
		}
	}
	return true
}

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

// libraryRefs lists the models of the library. It serves load and run.
func libraryRefs(ctx context.Context, api fleetAPI) ([]modelRef, error) {
	models, err := api.Models(ctx)
	if err != nil {
		return nil, err
	}
	refs := make([]modelRef, 0, len(models))
	for _, m := range models {
		refs = append(refs, modelRef{ID: m.ID, Name: m.Name})
	}
	return refs, nil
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
			refs = append(refs, modelRef{ID: in.Model, Name: displayName(in)})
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

// completeEntries returns the entries of the models that list returns. It
// returns none when anything fails: Spork is not running, the token is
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

	entries := make([]string, 0, len(refs))
	seen := map[string]bool{}
	for _, r := range refs {
		if seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		if e, ok := completionEntry(r); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

// completionEntry is the text of one entry: the ID, a tab, and the name. The
// name passes plain, so a control character is an escape. An ID with a
// character that a shell would act on is left out of the list: the shell
// would split it, quote it, or run part of it. The name stays, escaped.
func completionEntry(r modelRef) (string, bool) {
	if r.ID == "" || strings.IndexFunc(r.ID, shellRune) >= 0 {
		return "", false
	}
	name := plain(r.Name)
	if name == "" {
		return r.ID, true
	}
	return r.ID + "\t" + name, true
}

// shellRune reports whether a shell would act on r inside a word: white
// space, a control character, a quote, or one of the characters that expand,
// separate, or redirect a command.
func shellRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("'\"`$;&|<>\\", r)
}

// Package modelname holds the rule of the names that a request can use in the
// model field. The gateway resolves a name with it, the fleet checks a short
// name with it at the save, and the model list shows the name to send. So the
// three cannot disagree. The package imports only the standard library.
package modelname

import (
	"errors"
	"strings"
)

// MaxAlias is the longest short name, in bytes.
const MaxAlias = 64

// ErrAlias is the error of a text that cannot be a short name.
var ErrAlias = errors.New("the short name is not valid")

// MaxRecipe is the longest name of a recipe, in bytes.
const MaxRecipe = 32

// ErrRecipe is the error of a text that cannot be the name of a recipe.
var ErrRecipe = errors.New("the name of the recipe is not valid")

// Entry is one model with the names that a request can use.
type Entry struct {
	ID     string // the model ID
	Served string // the served name; two models can share it
	Alias  string // the owner's short name, or empty
	Draft  bool   // a draft: its short name does not count
}

// Resolve returns the indexes of the entries that name fits: none, one, or,
// for an ambiguous short name, two or more in the order of entries. A model
// ID returns at once. Else the ordinary entries whose served name or alias
// is name. Else the drafts whose served name is name, but only when there is
// exactly one.
func Resolve(entries []Entry, name string) []int {
	if name == "" {
		return nil
	}
	for i, e := range entries {
		if e.ID == name {
			return []int{i}
		}
	}
	var hits []int
	for i, e := range entries {
		if !e.Draft && (e.Served == name || e.Alias == name) {
			hits = append(hits, i)
		}
	}
	if len(hits) > 0 {
		return hits
	}
	for i, e := range entries {
		if e.Draft && e.Served == name {
			hits = append(hits, i)
		}
	}
	if len(hits) == 1 {
		return hits
	}
	return nil
}

// Split cuts a name at its last colon into the name of a model and the name
// of a recipe. ok is false when either part is empty. The caller tries the
// whole text first, so a model whose ID holds a colon keeps its name. Split
// does not check the shape of the recipe: a text that is no valid name is in
// no store.
func Split(name string) (base, recipe string, ok bool) {
	i := strings.LastIndexByte(name, ':')
	if i <= 0 || i == len(name)-1 {
		return "", "", false
	}
	return name[:i], name[i+1:], true
}

// Public returns the name to send for each entry, in the order of entries.
// A draft gets its ID. An ordinary model gets its alias when Resolve gives
// that model alone for it, else its served name under the same test, else its
// ID. Resolve(entries, Public(entries)[i]) gives entry i alone.
func Public(entries []Entry) []string {
	owner := make(map[string]int, len(entries))
	for i, e := range entries {
		owner[e.ID] = i
	}
	count := map[string]int{}
	for _, e := range entries {
		if e.Draft {
			continue
		}
		if e.Served != "" {
			count[e.Served]++
		}
		if e.Alias != "" && e.Alias != e.Served {
			count[e.Alias]++
		}
	}
	unique := func(name string, i int) bool {
		if j, ok := owner[name]; ok && j != i {
			return false
		}
		return count[name] == 1
	}
	out := make([]string, len(entries))
	for i, e := range entries {
		switch {
		case e.Draft:
			out[i] = e.ID
		case e.Alias != "" && unique(e.Alias, i):
			out[i] = e.Alias
		case e.Served != "" && unique(e.Served, i):
			out[i] = e.Served
		default:
			out[i] = e.ID
		}
	}
	return out
}

// CheckAlias says why a text cannot be a short name, or returns nil. A short
// name has 1 to MaxAlias bytes of lower case letters, digits, dots and
// dashes. It starts with a letter or a digit, and it ends with a letter or a
// digit. It holds no colon and no slash, so a request can still split at a
// colon (see the names of a request).
func CheckAlias(alias string) error {
	if !plainName(alias, MaxAlias) {
		return ErrAlias
	}
	return nil
}

// CheckRecipe says why a text cannot be the name of a recipe, or returns
// nil. The characters are those of a short name, so the name holds no colon,
// no path and no setting.
func CheckRecipe(name string) error {
	if !plainName(name, MaxRecipe) {
		return ErrRecipe
	}
	return nil
}

// plainName reports whether text has 1 to most bytes of lower case letters,
// digits, dots and dashes, and starts and ends with a letter or a digit.
func plainName(text string, most int) bool {
	if text == "" || len(text) > most {
		return false
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '.' || c == '-') && i > 0 && i < len(text)-1:
		default:
			return false
		}
	}
	return true
}

// Taken returns the index of another entry whose ID, served name or alias is
// alias, or -1. id is the model that asks, so its own names do not count. An
// empty alias is taken by no entry.
func Taken(entries []Entry, id, alias string) int {
	if alias == "" {
		return -1
	}
	for i, e := range entries {
		if e.ID == id {
			continue
		}
		if e.ID == alias || e.Served == alias || e.Alias == alias {
			return i
		}
	}
	return -1
}

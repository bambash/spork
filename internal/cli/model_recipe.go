package cli

import (
	"errors"
	"slices"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/modelname"
)

// matchModelRecipe finds the model and the recipe that arg names. The whole
// text is matched as a model first. Only when it names none is it split at
// the last colon (D1440-3). flag is the value of --recipe, or empty. The
// caller checks that the model has the recipe.
func matchModelRecipe(cands []modelRef, arg, flag string) (modelRef, string, error) {
	ref, err := matchModel(cands, arg)
	if err == nil {
		return ref, flag, nil
	}
	var se serveError
	if !errors.As(err, &se) || se.code != apitypes.CodeModelNotFound {
		return modelRef{}, "", err
	}
	base, name, ok := modelname.Split(arg)
	if !ok {
		return modelRef{}, "", err
	}
	// The loaded model does not own the name before a colon (D1440-3).
	plainRefs := slices.Clone(cands)
	for i := range plainRefs {
		plainRefs[i].Loaded = false
	}
	ref, err = matchModel(plainRefs, base)
	if err != nil {
		return modelRef{}, "", err
	}
	if flag != "" {
		return modelRef{}, "", usageError{errors.New("name the recipe once: with --recipe or after the colon")}
	}
	return ref, name, nil
}

package cli

import (
	"errors"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestMatchModelRecipe checks how a name with a colon is read: an ID with a
// colon is a model, a colon after a model names a recipe, and a recipe named
// twice is a usage error.
func TestMatchModelRecipe(t *testing.T) {
	cands := []modelRef{
		{ID: "colon:1", Name: "Colon One"},
		{ID: "demo-a", Name: "Demo A"},
		{ID: "demo-1", Name: "Demo Pair"},
		{ID: "demo-2", Name: "Demo Pair Two"},
	}
	tests := []struct {
		name     string
		arg      string
		flag     string
		wantID   string
		wantRec  string
		wantCode string
		usage    bool
	}{
		{name: "an ID with a colon is a model", arg: "colon:1", wantID: "colon:1"},
		{name: "a colon names the recipe", arg: "demo-a:long", wantID: "demo-a", wantRec: "long"},
		{name: "the flag names the recipe", arg: "demo-a", flag: "long", wantID: "demo-a", wantRec: "long"},
		{name: "a recipe named twice", arg: "demo-a:long", flag: "short", usage: true},
		{name: "an unknown model before the colon", arg: "nope:long", wantCode: apitypes.CodeModelNotFound},
		{name: "an unknown model", arg: "nope", wantCode: apitypes.CodeModelNotFound},
		{name: "an ambiguous model before the colon", arg: "demo-:long", wantCode: codeModelAmbiguous},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ref, recipe, err := matchModelRecipe(cands, tt.arg, tt.flag)
			if tt.usage {
				var ue usageError
				if !errors.As(err, &ue) {
					t.Fatalf("error = %v, want a usage error", err)
				}
				return
			}
			if tt.wantCode != "" {
				var se serveError
				if !errors.As(err, &se) || se.code != tt.wantCode {
					t.Fatalf("error = %v, want code %s", err, tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("matchModelRecipe: %v", err)
			}
			if ref.ID != tt.wantID || recipe != tt.wantRec {
				t.Errorf("got model %q recipe %q, want %q %q", ref.ID, recipe, tt.wantID, tt.wantRec)
			}
		})
	}
}

// TestMatchModelRecipeSharedName checks a served name that two models share,
// with a colon and without one. A loaded model owns the name only without the
// colon, because the part before the colon does not count a loaded model (D1440-3).
func TestMatchModelRecipeSharedName(t *testing.T) {
	cands := []modelRef{
		{ID: "demo-1", Name: "Demo One", ServedName: "shared"},
		{ID: "demo-2", Name: "Demo Two", ServedName: "shared", Loaded: true},
	}
	ref, recipe, err := matchModelRecipe(cands, "shared", "")
	if err != nil || ref.ID != "demo-2" || recipe != "" {
		t.Errorf("without a colon: got %q %q, %v; want the loaded demo-2", ref.ID, recipe, err)
	}
	_, _, err = matchModelRecipe(cands, "shared:long", "")
	var se serveError
	if !errors.As(err, &se) || se.code != codeModelAmbiguous {
		t.Errorf("with a colon: error = %v, want %s", err, codeModelAmbiguous)
	}
}

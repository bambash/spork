package catalog_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/catalog"
	"github.com/bambash/spork/internal/hub"
)

// embedded parses the embedded catalog with the name rules of the Hub
// client, as the daemon does.
func embedded(t *testing.T) apitypes.Catalog {
	t.Helper()
	cat, err := catalog.Embedded(catalog.Names{RepoID: hub.ValidRepoID, FilePath: hub.ValidFilePath})
	if err != nil {
		t.Fatalf("the embedded catalog: %v", err)
	}
	return cat.Read(t.Context())
}

func TestEmbeddedCatalogPassesValidation(t *testing.T) {
	if c := embedded(t); len(c.Families) == 0 {
		t.Error("the embedded catalog holds no family")
	}
}

// The catalog is published. It names no folder and no host of a machine.
func TestEmbeddedCatalogNamesNoPrivatePathOrHost(t *testing.T) {
	raw, err := os.ReadFile("catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	refused := []struct {
		name string
		re   *regexp.Regexp
	}{
		{"a backslash", regexp.MustCompile(`\\`)},
		{"a drive letter", regexp.MustCompile(`(?i)\b[a-z]:[\\/]`)},
		{"a folder of users", regexp.MustCompile(`(?i)(^|[^a-z])(users|home|documents)/`)},
		{"an address", regexp.MustCompile(`://`)},
		{"a local host", regexp.MustCompile(`(?i)localhost|\.local\b|\.lan\b|\.internal\b|\b127\.0\.0\.1\b|\b192\.168\.|\b10\.\d+\.\d+\.\d+\b`)},
	}
	for _, r := range refused {
		if loc := r.re.FindIndex(raw); loc != nil {
			t.Errorf("the catalog holds %s: %q", r.name, raw[loc[0]:loc[1]])
		}
	}
}

func TestEmbeddedCatalogPinsEveryRevision(t *testing.T) {
	commit := regexp.MustCompile(`^[0-9a-f]{40}$`)
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			if v.Download != nil && !commit.MatchString(v.Download.Revision) {
				t.Errorf("variant %s: revision %q is not a full commit hash", v.ID, v.Download.Revision)
			}
		}
	}
}

// A measured speed names where it was measured and with which engine: the
// engine that the variant was verified with.
func TestEmbeddedSpeedsNameTheMachineAndTheEngine(t *testing.T) {
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			for _, m := range v.Measurements {
				if m.Device == "" || m.Engine != v.Engine {
					t.Errorf("variant %s: measurement %+v names no device or another engine", v.ID, m)
				}
			}
		}
	}
}

// The field notes mark one row of the reference speeds as larger than
// memory. A reader of the speeds needs that caveat.
func TestEmbeddedCatalogKeepsTheCaveatOfTheNotes(t *testing.T) {
	for _, f := range embedded(t).Families {
		for _, v := range f.Variants {
			if v.ID == "deepseek-v4.1-flash-iq1-m" && v.Note == "" {
				t.Errorf("variant %s has no note", v.ID)
			}
		}
	}
}

// Every field note that the catalog cites is in docs/field-notes.md.
func TestEmbeddedCatalogCitesFieldNotesThatExist(t *testing.T) {
	notes, err := os.ReadFile("../../docs/field-notes.md")
	if err != nil {
		t.Fatal(err)
	}
	var cited []string
	add := func(p apitypes.CatalogProvenance) {
		if p.FieldNote != "" {
			cited = append(cited, p.FieldNote)
		}
	}
	for _, f := range embedded(t).Families {
		if f.GoodAtProvenance != nil {
			add(*f.GoodAtProvenance)
		}
		for _, v := range f.Variants {
			add(v.EngineProvenance)
			if v.Download != nil {
				add(v.Download.Provenance)
			}
			for _, m := range v.Measurements {
				add(m.Provenance)
			}
			if v.NoteProvenance != nil {
				add(*v.NoteProvenance)
			}
		}
	}
	if len(cited) == 0 {
		t.Fatal("the catalog cites no field note")
	}
	for _, id := range cited {
		if !strings.Contains(string(notes), "| "+id+" |") {
			t.Errorf("the catalog cites %s, which the field notes do not have", id)
		}
	}
}

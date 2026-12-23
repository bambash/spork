package doctor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// unlistedFixtureNames are the names of the fixture items. No finding may show
// one of them.
var unlistedFixtureNames = []string{"secret-link.gguf", "private-repo", "readme-part.basalt"}

// fixtureItems returns n items of the given reason, with the names of the
// fixture.
func fixtureItems(n int, reason apitypes.UnlistedReason) []apitypes.UnlistedEntry {
	out := make([]apitypes.UnlistedEntry, 0, n)
	for i := range n {
		out = append(out, apitypes.UnlistedEntry{
			Folder: fixtureFolder + `\Models`,
			Name:   unlistedFixtureNames[i%len(unlistedFixtureNames)],
			Reason: reason,
		})
	}
	return out
}

// TestStorageUnlisted checks the grade and the text of storage.unlisted for each
// set of items. The grade is information in every case that names an item.
func TestStorageUnlisted(t *testing.T) {
	cases := []struct {
		name    string
		notes   apitypes.LibraryNotes
		err     error
		status  apitypes.DoctorStatus
		summary string
		labels  []string
		values  []string
	}{
		{
			name:    "nothing",
			status:  apitypes.DoctorOK,
			summary: "Spork leaves out no model file of the model folders.",
		},
		{
			name:    "one link",
			notes:   apitypes.LibraryNotes{Unlisted: fixtureItems(1, apitypes.UnlistedLink), UnlistedCount: 1},
			status:  apitypes.DoctorInfo,
			summary: "1 item in the model folders is not listed.",
			labels:  []string{"links"},
			values:  []string{"1"},
		},
		{
			name: "more, by reason",
			notes: apitypes.LibraryNotes{
				Unlisted:      append(fixtureItems(2, apitypes.UnlistedRedirect), fixtureItems(1, apitypes.UnlistedChanging)...),
				UnlistedCount: 3,
			},
			status:  apitypes.DoctorInfo,
			summary: "3 items in the model folders are not listed.",
			labels:  []string{"junctions or files of a cloud drive", "still being written"},
			values:  []string{"2", "1"},
		},
		{
			name:    "cut list",
			notes:   apitypes.LibraryNotes{Unlisted: fixtureItems(2, apitypes.UnlistedIncomplete), UnlistedCount: 60},
			status:  apitypes.DoctorInfo,
			summary: "60 items in the model folders are not listed.",
			labels:  []string{"incomplete"},
			values:  []string{"at least 2"},
		},
		{
			name:    "unreadable",
			notes:   apitypes.LibraryNotes{Unlisted: fixtureItems(1, apitypes.UnlistedUnreadable), UnlistedCount: 1},
			status:  apitypes.DoctorInfo,
			summary: "1 item in the model folders is not listed.",
			labels:  []string{"cannot be read"},
			values:  []string{"1"},
		},
		{
			name:    "read fails",
			err:     errors.New("example failure"),
			status:  apitypes.DoctorInfo,
			summary: "Spork could not read the model folders, so it cannot tell.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check := storageUnlisted(func(context.Context) (apitypes.LibraryNotes, error) {
				return tc.notes, tc.err
			}, time.Second)
			if check.ID != "storage.unlisted" || check.Group != GroupStorage {
				t.Fatalf("check = %s in %s, want storage.unlisted in storage", check.ID, check.Group)
			}
			got := check.Run(context.Background())
			if got.Status != tc.status {
				t.Errorf("status = %s, want %s", got.Status, tc.status)
			}
			if got.Summary != tc.summary {
				t.Errorf("summary = %q, want %q", got.Summary, tc.summary)
			}
			if len(got.Evidence) != len(tc.labels) {
				t.Fatalf("evidence = %+v, want %d rows", got.Evidence, len(tc.labels))
			}
			for i, e := range got.Evidence {
				if e.Label != tc.labels[i] || e.Value != tc.values[i] {
					t.Errorf("evidence %d = %+v, want %s = %s", i, e, tc.labels[i], tc.values[i])
				}
			}
			text := got.Summary + " " + got.Explanation
			for _, e := range got.Evidence {
				text += " " + e.Label + " " + e.Value
			}
			for _, name := range unlistedFixtureNames {
				if strings.Contains(text, name) {
					t.Errorf("the finding shows the name %q: %s", name, text)
				}
			}
		})
	}
}

// TestStorageUnlistedStopsWaiting checks that a read that runs past the wait
// gives information, and that the check does not wait for the read.
func TestStorageUnlistedStopsWaiting(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	check := storageUnlisted(func(context.Context) (apitypes.LibraryNotes, error) {
		<-block
		return apitypes.LibraryNotes{}, nil
	}, 10*time.Millisecond)
	got := check.Run(context.Background())
	if got.Status != apitypes.DoctorInfo {
		t.Errorf("status = %s, want info", got.Status)
	}
	if want := "Spork did not finish reading the model folders, so it cannot tell. Run Doctor again."; got.Summary != want {
		t.Errorf("summary = %q, want %q", got.Summary, want)
	}
}

// TestRegistryHasTheUnlistedCheckOnlyWithNotes checks that storage.unlisted is
// in the registry after storage.space, and only when the deps give the notes.
func TestRegistryHasTheUnlistedCheckOnlyWithNotes(t *testing.T) {
	ids := func(deps Deps) []string {
		var out []string
		for _, c := range Registry(deps) {
			out = append(out, c.ID)
		}
		return out
	}
	without := ids(Deps{GOOS: "windows"})
	for _, id := range without {
		if id == "storage.unlisted" {
			t.Fatal("storage.unlisted is in the registry without the notes")
		}
	}
	notes := func(context.Context) (apitypes.LibraryNotes, error) { return apitypes.LibraryNotes{}, nil }
	with := ids(Deps{GOOS: "windows", ModelNotes: notes})
	at := -1
	for i, id := range with {
		if id == "storage.unlisted" {
			at = i
		}
	}
	if at < 1 || with[at-1] != "storage.space" {
		t.Fatalf("registry = %s, want storage.unlisted directly after storage.space", fmt.Sprint(with))
	}
	if len(with) != len(without)+1 {
		t.Errorf("the notes add %d checks, want 1", len(with)-len(without))
	}
}

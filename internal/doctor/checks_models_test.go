package doctor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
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
			notes:   apitypes.LibraryNotes{Counts: map[apitypes.UnlistedReason]int{}},
			status:  apitypes.DoctorOK,
			summary: "Spork leaves out no model file of the model folders.",
		},
		{
			name: "one link",
			notes: apitypes.LibraryNotes{Unlisted: fixtureItems(1, apitypes.UnlistedLink), UnlistedCount: 1,
				Counts: map[apitypes.UnlistedReason]int{apitypes.UnlistedLink: 1}},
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
				Counts:        map[apitypes.UnlistedReason]int{apitypes.UnlistedRedirect: 2, apitypes.UnlistedChanging: 1},
			},
			status:  apitypes.DoctorInfo,
			summary: "3 items in the model folders are not listed.",
			labels:  []string{"junctions or files of a cloud drive", "still being written"},
			values:  []string{"2", "1"},
		},
		{
			name: "cut list counts every item",
			notes: apitypes.LibraryNotes{Unlisted: fixtureItems(2, apitypes.UnlistedIncomplete), UnlistedCount: 60,
				Counts: map[apitypes.UnlistedReason]int{apitypes.UnlistedIncomplete: 60}},
			status:  apitypes.DoctorInfo,
			summary: "60 items in the model folders are not listed.",
			labels:  []string{"incomplete"},
			values:  []string{"60"},
		},
		{
			name: "reason only after the cut",
			notes: apitypes.LibraryNotes{Unlisted: fixtureItems(50, apitypes.UnlistedLink), UnlistedCount: 51,
				Counts: map[apitypes.UnlistedReason]int{apitypes.UnlistedLink: 50, apitypes.UnlistedUnreadable: 1}},
			status:  apitypes.DoctorInfo,
			summary: "51 items in the model folders are not listed.",
			labels:  []string{"links", "cannot be read"},
			values:  []string{"50", "1"},
		},
		{
			name: "unreadable",
			notes: apitypes.LibraryNotes{Unlisted: fixtureItems(1, apitypes.UnlistedUnreadable), UnlistedCount: 1,
				Counts: map[apitypes.UnlistedReason]int{apitypes.UnlistedUnreadable: 1}},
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

// TestStorageUnlistedKeepsTheReadGoing checks that a read which runs past the
// wait gives information, that the read is not cancelled when the wait ends,
// that it finishes, and that a later run gets the answer at once.
func TestStorageUnlistedKeepsTheReadGoing(t *testing.T) {
	release := make(chan struct{})
	started := make(chan context.Context, 1)
	finished := make(chan bool, 1)
	slow := func(ctx context.Context) (apitypes.LibraryNotes, error) {
		started <- ctx
		<-release
		// The read finishes only when it is not cancelled.
		finished <- ctx.Err() == nil
		return apitypes.LibraryNotes{Counts: map[apitypes.UnlistedReason]int{}}, nil
	}
	got := storageUnlisted(slow, 10*time.Millisecond).Run(context.Background())
	if got.Status != apitypes.DoctorInfo {
		t.Errorf("status = %s, want info", got.Status)
	}
	if want := "Spork did not finish reading the model folders, so it cannot tell. Run Doctor again."; got.Summary != want {
		t.Errorf("summary = %q, want %q", got.Summary, want)
	}
	readCtx := <-started
	if err := readCtx.Err(); err != nil {
		t.Fatalf("the read was cancelled when the wait ended: %v", err)
	}
	close(release)
	if ok := <-finished; !ok {
		t.Fatal("the read was cancelled before it finished")
	}

	fast := storageUnlisted(func(context.Context) (apitypes.LibraryNotes, error) {
		return apitypes.LibraryNotes{Counts: map[apitypes.UnlistedReason]int{}}, nil
	}, time.Minute)
	if got := fast.Run(context.Background()); got.Status != apitypes.DoctorOK {
		t.Errorf("a later run: status = %s, want ok", got.Status)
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

// wsl2Main and wsl2Other are the model folders of the drive tests. The names
// are invented, and no finding may show them.
const (
	wsl2Main  = "/srv/fixture-main"
	wsl2Other = "/srv/fixture-other"
)

// TestStorageWSL2 checks the grade and the text of storage.wsl2 for each set of
// folders. The grade is a warning when a folder is on a Windows drive, and no
// text names a folder.
func TestStorageWSL2(t *testing.T) {
	cases := []struct {
		name    string
		notes   apitypes.LibraryNotes
		err     error
		status  apitypes.DoctorStatus
		summary string
		labels  []string
	}{
		{
			name:    "none",
			notes:   apitypes.LibraryNotes{SlowFolders: []string{}},
			status:  apitypes.DoctorOK,
			summary: "No model folder is on a Windows drive under WSL2.",
		},
		{
			name:    "the main folder",
			notes:   apitypes.LibraryNotes{SlowFolders: []string{wsl2Main}},
			status:  apitypes.DoctorWarn,
			summary: "A model folder is on a Windows drive. Loads from it are slow under WSL2.",
			labels:  []string{"a model folder"},
		},
		{
			name:    "another folder",
			notes:   apitypes.LibraryNotes{SlowFolders: []string{wsl2Other}},
			status:  apitypes.DoctorWarn,
			summary: "A model folder is on a Windows drive. Loads from it are slow under WSL2.",
			labels:  []string{"a model folder"},
		},
		{
			name:    "two folders",
			notes:   apitypes.LibraryNotes{SlowFolders: []string{wsl2Main, wsl2Other}},
			status:  apitypes.DoctorWarn,
			summary: "2 model folders are on a Windows drive. Loads from them are slow under WSL2.",
			labels:  []string{"a model folder", "a model folder"},
		},
		{
			name:    "cannot read the mount table",
			notes:   apitypes.LibraryNotes{SlowFolders: []string{}, SlowUnknown: true},
			status:  apitypes.DoctorInfo,
			summary: "Spork cannot tell whether a model folder is on a Windows drive under WSL2, because it cannot read the mount table.",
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
			check := storageWSL2(func(context.Context) (apitypes.LibraryNotes, error) {
				return tc.notes, tc.err
			}, time.Second)
			if check.ID != "storage.wsl2" || check.Group != GroupStorage {
				t.Fatalf("check = %s in %s, want storage.wsl2 in storage", check.ID, check.Group)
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
				if e.Label != tc.labels[i] || e.Value != "on a Windows drive" {
					t.Errorf("evidence %d = %+v, want %s = on a Windows drive", i, e, tc.labels[i])
				}
			}
			text := got.Summary + " " + got.Explanation
			for _, e := range got.Evidence {
				text += " " + e.Label + " " + e.Value
			}
			for _, folder := range []string{wsl2Main, wsl2Other, "fixture-main", "fixture-other"} {
				if strings.Contains(text, folder) {
					t.Errorf("the finding shows the folder %q: %s", folder, text)
				}
			}
		})
	}
}

// TestStorageWSL2Waits checks that a read that runs past the wait gives the
// information, as storage.unlisted does.
func TestStorageWSL2Waits(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	slow := func(context.Context) (apitypes.LibraryNotes, error) {
		<-release
		return apitypes.LibraryNotes{}, nil
	}
	got := storageWSL2(slow, 10*time.Millisecond).Run(context.Background())
	if got.Status != apitypes.DoctorInfo || got.Summary != "Spork could not read the model folders, so it cannot tell." {
		t.Errorf("result = %+v, want the information of a read that did not finish", got)
	}
}

// TestSharedNotesUsesTheReadThatRuns checks that a check gets the answer of a
// read that runs, and does not start a read of its own, and that a read that
// has ended is not kept.
func TestSharedNotesUsesTheReadThatRuns(t *testing.T) {
	var reads atomic.Int32
	shared := &sharedNotes{read: func(context.Context) (apitypes.LibraryNotes, error) {
		reads.Add(1)
		return apitypes.LibraryNotes{UnlistedCount: 7}, nil
	}}
	running := &notesRead{done: make(chan struct{})}
	shared.cur = running
	got := make(chan apitypes.LibraryNotes, 1)
	go func() {
		n, _ := shared.get(context.Background())
		got <- n
	}()
	running.notes = apitypes.LibraryNotes{UnlistedCount: 3}
	close(running.done)
	if n := <-got; n.UnlistedCount != 3 {
		t.Errorf("get = %d, want the answer of the read that ran (3)", n.UnlistedCount)
	}
	if reads.Load() != 0 {
		t.Errorf("get started %d reads, want none while a read runs", reads.Load())
	}
	// run clears the read when it ends; the test does the same step by hand.
	shared.mu.Lock()
	shared.cur = nil
	shared.mu.Unlock()
	n, err := shared.get(context.Background())
	if err != nil || n.UnlistedCount != 7 || reads.Load() != 1 {
		t.Errorf("get after the read = %d, %v (%d reads), want a new read with 7", n.UnlistedCount, err, reads.Load())
	}
}

// TestRegistryHasTheWSL2CheckOnlyOnLinuxWithNotes checks that storage.wsl2 is
// in the registry after storage.unlisted, on Linux and with the notes only.
func TestRegistryHasTheWSL2CheckOnlyOnLinuxWithNotes(t *testing.T) {
	ids := func(deps Deps) []string {
		var out []string
		for _, c := range Registry(deps) {
			out = append(out, c.ID)
		}
		return out
	}
	notes := func(context.Context) (apitypes.LibraryNotes, error) { return apitypes.LibraryNotes{}, nil }
	if has(ids(Deps{GOOS: "windows", ModelNotes: notes}), "storage.wsl2") {
		t.Error("storage.wsl2 is in the registry on Windows")
	}
	if has(ids(Deps{GOOS: "linux"}), "storage.wsl2") {
		t.Error("storage.wsl2 is in the registry without the notes")
	}
	linux := ids(Deps{GOOS: "linux", ModelNotes: notes})
	at := -1
	for i, id := range linux {
		if id == "storage.wsl2" {
			at = i
		}
	}
	if at < 1 || linux[at-1] != "storage.unlisted" {
		t.Fatalf("registry = %s, want storage.wsl2 directly after storage.unlisted", fmt.Sprint(linux))
	}
}

// has reports whether a list of check IDs holds id.
func has(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

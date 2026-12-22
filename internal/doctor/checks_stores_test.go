package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
)

// TestStoresReadableCheck gives the files of the stores in each state and the
// result of the check for each. A folder in the place of a file cannot be read
// on any system, and it is never a decode error.
func TestStoresReadableCheck(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(t *testing.T, layout config.Layout)
		want     apitypes.DoctorStatus
		summary  string
		evidence []string // the values of the evidence, in order
	}{
		{
			name:    "no file",
			setup:   func(*testing.T, config.Layout) {},
			want:    apitypes.DoctorOK,
			summary: "Spork can read its files.",
		},
		{
			name: "a good file",
			setup: func(t *testing.T, layout config.Layout) {
				writeStoreFile(t, filepath.Join(layout.StateDir(), "notifications.json"), `{"version":1}`)
			},
			want:    apitypes.DoctorOK,
			summary: "Spork can read its files.",
		},
		{
			name: "a folder in the place of a file",
			setup: func(t *testing.T, layout config.Layout) {
				makeStoreFolder(t, filepath.Join(layout.StateDir(), "notifications.json"))
			},
			want:     apitypes.DoctorWarn,
			summary:  "Spork cannot read 1 of its files.",
			evidence: []string{filepath.Join("state", "notifications.json")},
		},
		{
			name: "the sessions file cannot be read",
			setup: func(t *testing.T, layout config.Layout) {
				makeStoreFolder(t, layout.SessionsFile())
			},
			want:     apitypes.DoctorWarn,
			summary:  "Spork cannot read 1 of its files.",
			evidence: []string{filepath.Join("run", "sessions.json")},
		},
		{
			name: "the admin token file cannot be read",
			setup: func(t *testing.T, layout config.Layout) {
				makeStoreFolder(t, layout.AdminTokenFile())
			},
			want:     apitypes.DoctorWarn,
			summary:  "Spork cannot read 1 of its files.",
			evidence: []string{filepath.Join("run", "admin.token")},
		},
		{
			name: "the password file cannot be read",
			setup: func(t *testing.T, layout config.Layout) {
				makeStoreFolder(t, layout.WorkbenchPasswordFile())
			},
			want:     apitypes.DoctorWarn,
			summary:  "Spork cannot read 1 of its files.",
			evidence: []string{filepath.Join("run", "password.json")},
		},
		{
			// The check reads the token, and its evidence names no content.
			name: "a good admin token file shows nothing",
			setup: func(t *testing.T, layout config.Layout) {
				writeStoreFile(t, layout.AdminTokenFile(), "invented-token-text\n")
			},
			want:    apitypes.DoctorOK,
			summary: "Spork can read its files.",
		},
		{
			name: "a file moved aside is named",
			setup: func(t *testing.T, layout config.Layout) {
				writeStoreFile(t, filepath.Join(layout.StateDir(), "prep.unreadable-20261222T080000Z.json"), `{`)
			},
			want:     apitypes.DoctorWarn,
			summary:  "Spork moved a damaged file aside.",
			evidence: []string{filepath.Join("state", "prep.unreadable-20261222T080000Z.json")},
		},
		{
			name: "a file of the fleet moved aside is left to its own check",
			setup: func(t *testing.T, layout config.Layout) {
				writeStoreFile(t, filepath.Join(layout.StateDir(), "fleet.unreadable-20261222T080000Z.json"), `{`)
			},
			want:    apitypes.DoctorOK,
			summary: "Spork can read its files.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := config.Layout{Home: t.TempDir()}
			if err := layout.Ensure(); err != nil {
				t.Fatal(err)
			}
			tt.setup(t, layout)
			c := storesReadable(layout)
			if c.ID != "stores-readable" || c.Group != GroupSpork {
				t.Fatalf("the check is %s in %s, want stores-readable in spork", c.ID, c.Group)
			}
			got := c.Run(context.Background())
			if got.Status != tt.want || got.Summary != tt.summary {
				t.Errorf("result = %s %q, want %s %q", got.Status, got.Summary, tt.want, tt.summary)
			}
			if tt.want == apitypes.DoctorFail {
				t.Errorf("the check failed: a check of the files never fails the run")
			}
			for i, want := range tt.evidence {
				if i >= len(got.Evidence) || !strings.Contains(got.Evidence[i].Value, want) {
					t.Errorf("evidence %d = %v, want it to hold %q", i, got.Evidence, want)
				}
			}
			for _, e := range got.Evidence {
				if strings.Contains(e.Value, layout.Home) {
					t.Errorf("evidence %q holds the home folder", e.Value)
				}
			}
		})
	}
}

// writeStoreFile writes a file of the test home, with the mode of the store.
func writeStoreFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// makeStoreFolder makes a folder in the place of a file, so that the file cannot be read.
func makeStoreFolder(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

// TestStoresReadableCheckNamesADayFileThatCannotBeRead proves that the usage
// history is part of the check: a day file that another program holds is named.
func TestStoresReadableCheckNamesADayFileThatCannotBeRead(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	writeStoreFile(t, filepath.Join(layout.HistoryDir(), "usage-2031-03-04.jsonl"), "{}\n")
	makeStoreFolder(t, filepath.Join(layout.HistoryDir(), "usage-2031-03-05.jsonl"))
	got := storesReadable(layout).Run(context.Background())
	if got.Status != apitypes.DoctorWarn || got.Summary != "Spork cannot read 1 of its files." {
		t.Fatalf("result = %s %q, want a warning for one file", got.Status, got.Summary)
	}
	if len(got.Evidence) == 0 || got.Evidence[0].Value != filepath.Join("history", "usage-2031-03-05.jsonl") {
		t.Errorf("evidence = %v, want the day file that cannot be read", got.Evidence)
	}
}

// TestStoresReadableCheckSaysWhenAFolderCannotBeListed proves that a folder that
// cannot be listed is a warning with its own sentence, not the sentence of no
// moved files.
func TestStoresReadableCheckSaysWhenAFolderCannotBeListed(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	list := func(dir string) ([]os.DirEntry, error) {
		if dir == layout.StateDir() {
			return nil, errors.New("the folder cannot be listed")
		}
		return os.ReadDir(dir)
	}
	got := storesReadableWith(layout, list, store.ReadFileContext, readBudget).Run(context.Background())
	if got.Status != apitypes.DoctorWarn || got.Summary != "Spork cannot list a folder of its files." {
		t.Fatalf("result = %s %q, want the listing warning", got.Status, got.Summary)
	}
}

// TestStoresReadableCheckNamesAMovedFileWhileAFileIsUnread proves that a file that
// was moved aside is named together with a file that cannot be read.
func TestStoresReadableCheckNamesAMovedFileWhileAFileIsUnread(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	makeStoreFolder(t, filepath.Join(layout.StateDir(), "setup.json"))
	writeStoreFile(t, filepath.Join(layout.StateDir(), "notifications.unreadable-20261222T080000Z.json"), "{")
	got := storesReadable(layout).Run(context.Background())
	if got.Status != apitypes.DoctorWarn || got.Summary != "Spork cannot read 1 of its files." {
		t.Fatalf("result = %s %q, want the unread warning", got.Status, got.Summary)
	}
	named := false
	for _, e := range got.Evidence {
		if e.Value == filepath.Join("state", "notifications.unreadable-20261222T080000Z.json") {
			named = true
		}
	}
	if !named {
		t.Errorf("evidence = %v, want the file that was moved aside", got.Evidence)
	}
}

// TestStoresReadableCheckCapsTheNamedFiles proves that the check reads many day
// files with a fixed number of readers, names at most maxNamedFiles of those
// that cannot be read, and counts the rest.
func TestStoresReadableCheckCapsTheNamedFiles(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	const n = 50
	day := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range n {
		name := "usage-" + day.AddDate(0, 0, i).Format("2006-01-02") + ".jsonl"
		makeStoreFolder(t, filepath.Join(layout.HistoryDir(), name))
	}
	got := storesReadable(layout).Run(context.Background())
	if got.Status != apitypes.DoctorWarn || got.Summary != "Spork cannot read 50 of its files." {
		t.Fatalf("result = %s %q, want a warning for 50 files", got.Status, got.Summary)
	}
	var named, more int
	for _, e := range got.Evidence {
		switch e.Label {
		case "file":
			named++
		case "more":
			if e.Value != "and 30 more" {
				t.Errorf("the count line = %q, want %q", e.Value, "and 30 more")
			}
			more++
		}
	}
	if named != maxNamedFiles || more != 1 {
		t.Errorf("named %d files and %d count lines, want %d and 1", named, more, maxNamedFiles)
	}
}

// errHeldForTest is the cause that the held read of the tests reports.
var errHeldForTest = errors.New("another program holds the file")

// heldRead is a read of a day file that another program holds, in the shape of
// store.ReadFileContext: one try, then a wait for as long as ctx allows, then
// the error of the file joined with the error of ctx. Any other file is read
// from the disk. waited counts the reads that waited.
func heldRead(waited *atomic.Int64) readFunc {
	return func(ctx context.Context, path string) ([]byte, error) {
		if !isUsageDay(filepath.Base(path)) {
			return os.ReadFile(path)
		}
		if ctx.Err() == nil {
			waited.Add(1)
			<-ctx.Done()
		}
		held := &fs.PathError{Op: "open", Path: path, Err: errHeldForTest}
		return nil, fmt.Errorf("%w: %w", held, ctx.Err())
	}
}

// writeDayFiles writes n day files of the usage history and returns nothing: a
// test reads them through the check.
func writeDayFiles(t *testing.T, layout config.Layout, n int) {
	t.Helper()
	day := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range n {
		name := "usage-" + day.AddDate(0, 0, i).Format("2006-01-02") + ".jsonl"
		writeStoreFile(t, filepath.Join(layout.HistoryDir(), name), "{}\n")
	}
}

// TestStoresReadableCheckNamesManyHeldFiles proves that the waits for held
// files share one budget. With a wait for each file, a history of many held
// days would outlast the time limit of a check, and the result would name no
// file. Here the budget ends once: only the readers that had a file then
// waited, every file is counted, and the evidence gives the cause of the file
// and not the end of the budget.
func TestStoresReadableCheckNamesManyHeldFiles(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	const n = 400
	writeDayFiles(t, layout, n)
	var waited atomic.Int64
	got := storesReadableWith(layout, os.ReadDir, heldRead(&waited), 20*time.Millisecond).Run(context.Background())
	if got.Status != apitypes.DoctorWarn || got.Summary != "Spork cannot read 400 of its files." {
		t.Fatalf("result = %s %q, want a warning for 400 files", got.Status, got.Summary)
	}
	if w := waited.Load(); w < 1 || w > readsAtOnce {
		t.Errorf("%d reads waited, want between 1 and %d: the waits share one budget", w, readsAtOnce)
	}
	var named int
	for _, e := range got.Evidence {
		switch e.Label {
		case "file":
			named++
		case "error":
			if e.Value != errHeldForTest.Error() {
				t.Errorf("cause = %q, want the cause of the file", e.Value)
			}
		case "more":
			if e.Value != "and 380 more" {
				t.Errorf("the count line = %q, want %q", e.Value, "and 380 more")
			}
		}
	}
	if named != maxNamedFiles {
		t.Errorf("named %d files, want %d", named, maxNamedFiles)
	}
}

// TestStoresReadableCheckSaysWhenItWasStopped proves that a run that was told
// to stop names no file and does not say that the files can be read.
func TestStoresReadableCheckSaysWhenItWasStopped(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	writeDayFiles(t, layout, 40)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var waited atomic.Int64
	got := storesReadableWith(layout, os.ReadDir, heldRead(&waited), readBudget).Run(ctx)
	if got.Status != apitypes.DoctorWarn || got.Summary != "The check stopped before it had read every file, so Spork cannot tell." {
		t.Fatalf("result = %s %q, want the stopped warning", got.Status, got.Summary)
	}
	if len(got.Evidence) != 0 {
		t.Errorf("evidence = %v, want none", got.Evidence)
	}
	if w := waited.Load(); w != 0 {
		t.Errorf("%d reads waited after the stop, want none", w)
	}
}

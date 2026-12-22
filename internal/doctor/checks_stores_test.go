package doctor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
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
	got := storesReadableWith(layout, list).Run(context.Background())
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
// that cannot be read, counts the rest, and ends within its bound.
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
	start := time.Now()
	got := storesReadable(layout).Run(context.Background())
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Errorf("the check took %v, want it to end within its bound", elapsed)
	}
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

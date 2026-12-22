package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

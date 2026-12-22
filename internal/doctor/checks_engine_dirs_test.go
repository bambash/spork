package doctor

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// TestEngineDirsAccess checks each kind of folder and that no text holds a
// path.
func TestEngineDirsAccess(t *testing.T) {
	open := filepath.Join(t.TempDir(), "open-dir")
	private := filepath.Join(t.TempDir(), "private-dir")
	read := filepath.Join(t.TempDir(), "read-dir")
	missing := filepath.Join(t.TempDir(), "missing-dir")
	unknown := filepath.Join(t.TempDir(), "unknown-dir")
	reads := map[string]config.FolderAccess{
		open:    {Open: config.Openness{Change: true, Reason: config.Reason{Holder: config.HolderOther, Right: config.RightChange}}},
		private: {},
		read:    {Open: config.Openness{Read: true, Reason: config.Reason{Holder: config.HolderOther, Right: config.RightRead}}},
		missing: {Err: &fs.PathError{Op: "stat", Path: missing, Err: fs.ErrNotExist}},
		unknown: {Err: errors.New("access is denied")},
	}
	fold := func(path string) config.FolderAccess { return reads[path] }
	dirs := []string{open, "", private, read, missing, unknown}

	r := engineDirsResult(dirs, fold)
	if r.Status != apitypes.DoctorWarn {
		t.Errorf("status = %s, want warn", r.Status)
	}
	if !strings.Contains(r.Summary, "1 engine folder that you added") {
		t.Errorf("summary = %q", r.Summary)
	}
	if got := dirEvidence(r, "engines.dirs 1"); got != "another account can change it" {
		t.Errorf("evidence of the open folder = %q", got)
	}
	if got := dirEvidence(r, "engines.dirs 3"); got != "private" {
		t.Errorf("evidence of the private folder = %q", got)
	}
	if got := dirEvidence(r, "engines.dirs 5"); got != "not found" {
		t.Errorf("evidence of the missing folder = %q", got)
	}
	if got := dirEvidence(r, "engines.dirs 6"); got != "unknown" {
		t.Errorf("evidence of the unknown folder = %q", got)
	}
	for _, text := range append([]string{r.Summary, r.Explanation}, evidenceValues(r)...) {
		for _, path := range dirs {
			if path != "" && strings.Contains(text, path) {
				t.Errorf("a text holds a path: %q", text)
			}
		}
	}

	// Without an open folder, an unknown folder is information.
	info := engineDirsResult([]string{private, unknown}, fold)
	if info.Status != apitypes.DoctorInfo {
		t.Errorf("status with an unknown folder = %s, want info", info.Status)
	}
	// A read right alone is not a warning.
	ok := engineDirsResult([]string{private, read}, fold)
	if ok.Status != apitypes.DoctorOK {
		t.Errorf("status with a read right = %s, want ok", ok.Status)
	}
}

func dirEvidence(r Result, label string) string {
	for _, e := range r.Evidence {
		if e.Label == label {
			return e.Value
		}
	}
	return ""
}

func evidenceValues(r Result) []string {
	var out []string
	for _, e := range r.Evidence {
		out = append(out, e.Value)
	}
	return out
}

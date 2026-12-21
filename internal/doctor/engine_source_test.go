package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
)

// fakeAdapter is an adapter with only an ID and a name. RecordedEngines calls
// no other method.
type fakeAdapter struct {
	engine.Engine
	id   engine.ID
	name string
}

func (a fakeAdapter) ID() engine.ID { return a.id }
func (a fakeAdapter) Name() string  { return a.name }

// basaltAdapters are the adapters of the record tests.
func basaltAdapters() []engine.Engine {
	return []engine.Engine{
		fakeAdapter{id: engine.Basalt, name: "Basalt"},
		fakeAdapter{id: engine.LlamaCpp, name: "llama.cpp"},
	}
}

// noteBasalt records a runnable Basalt copy in the folder dir, with the record
// file at path.
func noteBasalt(t *testing.T, path, dir, version string, health engine.Health) enginemgr.Record {
	t.Helper()
	store := enginemgr.Open(path, nil, nil, nil)
	r, err := store.Note(engine.Basalt, dir, engine.Installation{Engine: engine.Basalt, Version: version,
		Root: dir, Executable: filepath.Join(dir, "basalt.exe"), Health: health})
	if err != nil {
		t.Fatalf("note the copy: %v", err)
	}
	return r
}

func TestRecordedEnginesReadsTheRecordFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), enginemgr.FileName)
	inside := filepath.Join(t.TempDir(), "engines")
	outside := filepath.Join(t.TempDir(), "elsewhere")
	kept := noteBasalt(t, path, inside, "0.10.0", engine.HealthOK)
	noteBasalt(t, path, outside, "0.9.0", engine.HealthOK)
	store := enginemgr.Open(path, nil, nil, nil)
	if err := store.SetDefault(engine.Basalt, kept.ID); err != nil {
		t.Fatalf("set the default: %v", err)
	}

	src := RecordedEngines(basaltAdapters(), path, []string{inside})
	if len(src.Engines) != 2 || src.Engines[0] != (EngineRef{ID: engine.Basalt, Name: "Basalt"}) {
		t.Fatalf("engines = %v, want Basalt first", src.Engines)
	}
	records, saved, err := src.Copies(context.Background(), engine.Basalt)
	if err != nil {
		t.Fatalf("copies: %v", err)
	}
	if len(records) != 1 || records[0].ID != kept.ID {
		t.Errorf("records = %v, want only the copy in the engine folder", records)
	}
	if saved != kept.ID {
		t.Errorf("saved default = %q, want %q", saved, kept.ID)
	}
	if none, _, err := src.Copies(context.Background(), engine.LlamaCpp); err != nil || len(none) != 0 {
		t.Errorf("llama.cpp copies = %v, %v, want none and no error", none, err)
	}
}

// TestRecordedEnginesOrdersCopiesAsAStartDoes checks the rule with two runnable
// copies in two folders: the copy in the first folder is the one a start uses
// when no default is saved. The daemon's startCopyID follows the same order.
func TestRecordedEnginesOrdersCopiesAsAStartDoes(t *testing.T) {
	path := filepath.Join(t.TempDir(), enginemgr.FileName)
	first := filepath.Join(t.TempDir(), "first")
	second := filepath.Join(t.TempDir(), "second")
	a := noteBasalt(t, path, second, "0.10.0", engine.HealthOK)
	b := noteBasalt(t, path, first, "0.10.0", engine.HealthOK)

	src := RecordedEngines(basaltAdapters(), path, []string{first, second})
	records, saved, err := src.Copies(context.Background(), engine.Basalt)
	if err != nil || len(records) != 2 {
		t.Fatalf("copies = %d, %v; want 2", len(records), err)
	}
	if records[0].ID != b.ID || records[1].ID != a.ID {
		t.Errorf("order = %s, %s; want the first folder, then the second", records[0].ID, records[1].ID)
	}
	if got, _ := startCopy(records, saved); got.ID != b.ID {
		t.Errorf("the start copy = %s, want the copy in the first folder", got.ID)
	}
}

// TestRecordedEnginesCountsAFolderOnce checks that a folder listed twice, or
// listed with another spelling, does not count its copy twice.
func TestRecordedEnginesCountsAFolderOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), enginemgr.FileName)
	dir := filepath.Join(t.TempDir(), "engines")
	noteBasalt(t, path, dir, "0.10.0", engine.HealthOK)

	src := RecordedEngines(basaltAdapters(), path, []string{dir, dir + string(filepath.Separator), "", filepath.Join(dir, ".")})
	records, _, err := src.Copies(context.Background(), engine.Basalt)
	if err != nil || len(records) != 1 {
		t.Errorf("copies = %d, %v; want one copy", len(records), err)
	}
}

// TestRecordedEnginesWithAMissingFile checks that a missing record gives no
// copies and no error, and that it creates neither the file nor its folder.
func TestRecordedEnginesWithAMissingFile(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(state, enginemgr.FileName)
	src := RecordedEngines(basaltAdapters(), path, []string{t.TempDir()})
	records, saved, err := src.Copies(context.Background(), engine.Basalt)
	if err != nil || len(records) != 0 || saved != "" {
		t.Errorf("copies = %v, %q, %v; want none, no default and no error", records, saved, err)
	}
	assertAbsent(t, state)
	assertAbsent(t, path)
}

// TestRecordedEnginesWithABrokenFile checks that an empty file and a file that
// is not JSON are errors, and that the checks then say that the record cannot
// be read. Neither the file nor its folder is changed.
func TestRecordedEnginesWithABrokenFile(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{"an empty file", ""},
		{"a file of spaces", "  \n"},
		{"a file that is not JSON", "{engines: ["},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			path := filepath.Join(state, enginemgr.FileName)
			if err := os.WriteFile(path, []byte(tt.data), 0o600); err != nil {
				t.Fatalf("write the file: %v", err)
			}
			src := RecordedEngines(basaltAdapters(), path, []string{t.TempDir()})
			if _, _, err := src.Copies(context.Background(), engine.Basalt); err == nil {
				t.Fatal("copies: no error, want one")
			}
			for _, c := range engineChecks(src, newProfileSource(nil, nil)) {
				r := c.Run(context.Background())
				if r.Status != "warn" || !strings.Contains(r.Summary, "could not read the record") {
					t.Errorf("%s = %s %q, want warn about the record", c.ID, r.Status, r.Summary)
				}
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != tt.data {
				t.Errorf("the file changed: %q, %v", data, err)
			}
		})
	}
}

// TestRecordedEnginesReadsOnce checks that a run sees one read of the record:
// a file removed after the first read does not change what the checks see.
func TestRecordedEnginesReadsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), enginemgr.FileName)
	dir := filepath.Join(t.TempDir(), "engines")
	noteBasalt(t, path, dir, "0.10.0", engine.HealthOK)
	src := RecordedEngines(basaltAdapters(), path, []string{dir})
	first, _, err := src.Copies(context.Background(), engine.Basalt)
	if err != nil || len(first) != 1 {
		t.Fatalf("first read = %d, %v; want one copy", len(first), err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove the file: %v", err)
	}
	second, _, err := src.Copies(context.Background(), engine.Basalt)
	if err != nil || len(second) != 1 {
		t.Errorf("second read = %d, %v; want the same one copy", len(second), err)
	}
}

// assertAbsent fails when the path exists.
func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s exists after the read, or cannot be checked: %v", path, err)
	}
}

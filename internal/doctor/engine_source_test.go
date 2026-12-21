package doctor

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
)

// fakeAdapter is an adapter with only an ID and a name. RecordedEngines
// calls no other method.
type fakeAdapter struct {
	engine.Engine
	id   engine.ID
	name string
}

func (a fakeAdapter) ID() engine.ID { return a.id }
func (a fakeAdapter) Name() string  { return a.name }

func TestRecordedEnginesReadsTheRecordFile(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(state, enginemgr.FileName)
	inside := filepath.Join(t.TempDir(), "engines")
	outside := filepath.Join(t.TempDir(), "elsewhere")
	store := enginemgr.Open(path, nil, nil, nil)
	inst := func(root string, health engine.Health) engine.Installation {
		return engine.Installation{Engine: engine.Basalt, Version: "0.10.0", Root: root,
			Executable: filepath.Join(root, "basalt.exe"), Health: health}
	}
	kept, err := store.Note(engine.Basalt, inside, inst(filepath.Join(inside, "basalt-0.10.0"), engine.HealthOK))
	if err != nil {
		t.Fatalf("note the copy: %v", err)
	}
	if _, err := store.Note(engine.Basalt, outside, inst(filepath.Join(outside, "basalt-0.9.0"), engine.HealthOK)); err != nil {
		t.Fatalf("note the copy outside: %v", err)
	}
	if err := store.SetDefault(engine.Basalt, kept.ID); err != nil {
		t.Fatalf("set the default: %v", err)
	}

	adapters := []engine.Engine{
		fakeAdapter{id: engine.Basalt, name: "Basalt"},
		fakeAdapter{id: engine.LlamaCpp, name: "llama.cpp"},
	}
	src := RecordedEngines(adapters, path, []string{inside})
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

func TestRecordedEnginesWithAMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), enginemgr.FileName)
	src := RecordedEngines([]engine.Engine{fakeAdapter{id: engine.Basalt, name: "Basalt"}}, path, []string{t.TempDir()})
	records, saved, err := src.Copies(context.Background(), engine.Basalt)
	if err != nil || len(records) != 0 || saved != "" {
		t.Errorf("copies = %v, %q, %v; want none, no default and no error", records, saved, err)
	}
}

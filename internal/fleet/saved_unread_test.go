package fleet

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/store"
)

// heldReader fails the reads of a file while held is set, as a file that
// another program holds does. Otherwise it reads the file.
func heldReader(held *atomic.Bool) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		if held.Load() {
			return nil, &fs.PathError{Op: "open", Path: path, Err: errors.New("held by another program")}
		}
		return os.ReadFile(path)
	}
}

// refusedUnread reports whether err is the refusal of a file that was not read.
func refusedUnread(err error) bool {
	var unread *store.NotReadError
	return errors.As(err, &unread)
}

// A saved settings file that cannot be read keeps its bytes. A change is
// refused, and nothing is written. The saved settings join when the file can
// be read, and a change after that keeps the other models.
func TestSavedSettingsThatCannotBeReadAreKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, savedSettingsFile)
	writeSavedJSON(t, dir, savedFile{Version: savedSettingsVersion, Models: map[string]savedEntry{
		"demo-alder-3b": {Options: engine.Options{"context": engine.Int(4096)}, Changed: tickingNow()()},
	}})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var held atomic.Bool
	held.Store(true)
	file := store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: savedSettingsMaxBytes, Now: tickingNow(), ReadFile: heldReader(&held)})
	s := openSavedSettingsWith(file, tickingNow(), slog.New(slog.DiscardHandler))
	if got := s.get("demo-alder-3b"); got != nil {
		t.Errorf("get = %v while the file cannot be read, want nothing", got)
	}
	if err := s.known(); !refusedUnread(err) {
		t.Fatalf("known = %v, want the file that cannot be read", err)
	}

	refused := map[string]error{
		"a new setting": s.set("demo-brook-1b", engine.Options{"context": engine.Int(2048)}),
		"a clear":       s.set("demo-alder-3b", nil),
		"the proposal":  s.setIgnored("demo-alder-3b", true),
	}
	for what, err := range refused {
		if !refusedUnread(err) {
			t.Errorf("%s = %v, want the refusal of a file that cannot be read", what, err)
		}
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, before) {
		t.Error("a refused change changed the saved settings file")
	}

	held.Store(false)
	if err := s.known(); err != nil {
		t.Fatalf("known after the hold: %v", err)
	}
	if s.get("demo-alder-3b") == nil {
		t.Error("the saved settings did not join when the file could be read")
	}
	if err := s.set("demo-brook-1b", engine.Options{"context": engine.Int(2048)}); err != nil {
		t.Fatalf("set after the hold: %v", err)
	}
	again, _ := openSavedIn(t, dir)
	if again.get("demo-alder-3b") == nil || again.get("demo-brook-1b") == nil {
		t.Error("the file does not hold both models after the change")
	}
}

// A facts file that cannot be read keeps its bytes. A save is refused, and
// nothing is written. The facts join when the file can be read, and a save
// after that keeps the other models.
func TestFactsThatCannotBeReadAreKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, factsFile)
	if err := os.WriteFile(path, []byte(`{"version":1,"models":{"model-a":{"facts":{"vision":true},"changed":"2031-03-04T05:06:07Z"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var held atomic.Bool
	held.Store(true)
	file := store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: factsMaxBytes, Now: tickingNow(), ReadFile: heldReader(&held)})
	s := openSavedFactsWith(file, tickingNow(), slog.New(slog.DiscardHandler))
	if !s.get("model-a").isEmpty() {
		t.Error("get holds facts while the file cannot be read")
	}
	if err := s.known(); !refusedUnread(err) {
		t.Fatalf("known = %v, want the file that cannot be read", err)
	}
	if err := s.set("model-b", OwnerFacts{Vision: factBool(true)}); !refusedUnread(err) {
		t.Errorf("set = %v, want the refusal of a file that cannot be read", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, before) {
		t.Error("a refused save changed the facts file")
	}

	held.Store(false)
	if err := s.known(); err != nil {
		t.Fatalf("known after the hold: %v", err)
	}
	if s.get("model-a").isEmpty() {
		t.Error("the facts did not join when the file could be read")
	}
	if err := s.set("model-b", OwnerFacts{Vision: factBool(true)}); err != nil {
		t.Fatalf("set after the hold: %v", err)
	}
	if reopened, _ := openFactsIn(t, dir); reopened.get("model-a").isEmpty() || reopened.get("model-b").isEmpty() {
		t.Error("the facts file does not hold both models after the save")
	}
}

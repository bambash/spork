package fleet

import (
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/store"
)

// discardLog returns a logger whose lines nobody reads.
func discardLog() *slog.Logger { return slog.New(slog.DiscardHandler) }

// The saved settings are in place while the file is read: the hook runs under
// the lock of the file, before the file counts as read, and it sees the saved
// settings. A read that swapped the map after the retry would show an empty map
// in the hook.
func TestSavedSettingsAreInPlaceWhenTheFileCountsAsRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, savedSettingsFile)
	writeSavedJSON(t, dir, savedFile{Version: savedSettingsVersion, Models: map[string]savedEntry{
		"demo-alder-3b": {Options: engine.Options{"context": engine.Int(4096)}, Changed: tickingNow()()},
	}})
	var held atomic.Bool
	held.Store(true)
	file := store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: savedSettingsMaxBytes, Now: tickingNow(), ReadFile: heldReader(&held)})
	s := openSavedSettingsWith(file, tickingNow(), discardLog())
	held.Store(false)

	var inPlace, hooked atomic.Bool
	s.settledHook = func() {
		s.mu.RLock()
		inPlace.Store(len(s.models) == 1)
		s.mu.RUnlock()
		hooked.Store(true)
	}
	if err := s.known(); err != nil {
		t.Fatalf("known = %v", err)
	}
	if !hooked.Load() {
		t.Fatal("the read did not run the settled hook")
	}
	if !inPlace.Load() {
		t.Error("the saved settings are not in place when the file counts as read")
	}
	if s.get("demo-alder-3b") == nil {
		t.Error("the saved settings are missing after the read")
	}
}

// The facts are in place while the file is read, as the saved settings are.
func TestFactsAreInPlaceWhenTheFileCountsAsRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, factsFile)
	if err := os.WriteFile(path, []byte(`{"version":1,"models":{"model-a":{"facts":{"vision":true},"changed":"2031-03-04T05:06:07Z"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var held atomic.Bool
	held.Store(true)
	file := store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: factsMaxBytes, Now: tickingNow(), ReadFile: heldReader(&held)})
	s := openSavedFactsWith(file, tickingNow(), discardLog())
	held.Store(false)

	var inPlace, hooked atomic.Bool
	s.settledHook = func() {
		s.mu.RLock()
		inPlace.Store(len(s.models) == 1)
		s.mu.RUnlock()
		hooked.Store(true)
	}
	if err := s.known(); err != nil {
		t.Fatalf("known = %v", err)
	}
	if !hooked.Load() {
		t.Fatal("the read did not run the settled hook")
	}
	if !inPlace.Load() {
		t.Error("the facts are not in place when the file counts as read")
	}
	if s.get("model-a").isEmpty() {
		t.Error("the facts are missing after the read")
	}
}

// The model list shows the owner's facts once the facts file can be read,
// with no call of the facts route in between.
func TestTheModelListShowsTheFactsOnceTheFileCanBeRead(t *testing.T) {
	h := newHarness(t)
	path := filepath.Join(h.layout.StateDir(), factsFile)
	body := `{"version":1,"models":{"` + demoModel + `":{"facts":{"vision":true},"changed":"2031-03-04T05:06:07Z"}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var held atomic.Bool
	held.Store(true)
	file := store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: factsMaxBytes, Now: tickingNow(), ReadFile: heldReader(&held)})
	h.m.facts = openSavedFactsWith(file, tickingNow(), discardLog())

	ownerVision := func() bool {
		list, err := h.m.Advertised(t.Context())
		if err != nil {
			t.Fatalf("Advertised: %v", err)
		}
		for _, a := range list {
			if a.Entry.Ref.ID == demoModel {
				return a.Facts.Owner.Vision != nil
			}
		}
		t.Fatalf("the list holds no %s", demoModel)
		return false
	}
	if ownerVision() {
		t.Fatal("the list shows the facts while the file cannot be read")
	}
	held.Store(false)
	if !ownerVision() {
		t.Error("the list does not show the facts once the file can be read")
	}
}

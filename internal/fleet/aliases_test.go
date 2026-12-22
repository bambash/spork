package fleet

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/store"
)

// demoServed is the served name of demoModel, and demoOther is the ID of the
// second demo model.
var (
	demoServed = fake.DemoModels()[0].Ref.Name
	demoOther  = fake.DemoModels()[1].Ref.ID
)

func TestTheOwnerSetsAnAlias(t *testing.T) {
	h := newHarness(t)
	saved := h.saveFacts(demoModel, OwnerFacts{Alias: "coder"})
	if saved.RequestName != "coder" || saved.Owner.Alias != "coder" {
		t.Errorf("after the save: request name %q, owner alias %q; want coder", saved.RequestName, saved.Owner.Alias)
	}
	if got := h.facts(demoModel); got.RequestName != "coder" {
		t.Errorf("Facts: request name %q, want coder", got.RequestName)
	}
	if owners, err := h.m.AliasOwners("coder"); err != nil || !slices.Equal(owners, []string{demoModel}) {
		t.Errorf("AliasOwners(coder) = %q, %v; want %q", owners, err, demoModel)
	}
	if owners, err := h.m.AliasOwners("nobody"); err != nil || len(owners) != 0 {
		t.Errorf("AliasOwners(nobody) = %q, %v; want none", owners, err)
	}
	if adv := h.advertisedFacts()[demoModel]; adv.Owner.Alias != "coder" {
		t.Errorf("the gateway reads alias %q, want coder", adv.Owner.Alias)
	}

	cleared, err := h.m.ClearFacts(h.t.Context(), demoModel)
	if err != nil {
		t.Fatalf("ClearFacts: %v", err)
	}
	if cleared.RequestName != demoServed {
		t.Errorf("after the clear: request name %q, want the served name %q", cleared.RequestName, demoServed)
	}
}

func TestAnAliasOfAnotherModelIsRefused(t *testing.T) {
	h := newHarness(t)
	h.saveFacts(demoModel, OwnerFacts{Alias: "coder"})
	for _, alias := range []string{"coder", demoServed, demoModel} {
		_, err := h.m.SaveFacts(h.t.Context(), demoOther, OwnerFacts{Alias: alias})
		if code := CodeOf(err); code != apitypes.CodeFactInvalid {
			t.Errorf("alias %q on another model: code %q, want %s (err %v)", alias, code, apitypes.CodeFactInvalid, err)
		}
	}
	// A model keeps its own served name as its short name.
	if _, err := h.m.SaveFacts(h.t.Context(), demoModel, OwnerFacts{Alias: demoServed}); err != nil {
		t.Errorf("the own served name as short name: %v", err)
	}
}

func TestAnAliasMustBeAValidName(t *testing.T) {
	h := newHarness(t)
	for _, alias := range []string{"Coder", "a:b", "a/b", "-x", "x-", "x y"} {
		_, err := h.m.SaveFacts(h.t.Context(), demoModel, OwnerFacts{Alias: alias})
		if code := CodeOf(err); code != apitypes.CodeFactInvalid {
			t.Errorf("alias %q: code %q, want %s", alias, code, apitypes.CodeFactInvalid)
		}
	}
	if got := h.facts(demoModel); got.Owner.Alias != "" {
		t.Errorf("a refused alias was kept: %q", got.Owner.Alias)
	}
}

func TestAnAliasOutlivesARestart(t *testing.T) {
	h := newHarness(t)
	h.saveFacts(demoModel, OwnerFacts{Alias: "coder"})
	h = h.restart()
	if got := h.facts(demoModel); got.Owner.Alias != "coder" || got.RequestName != "coder" {
		t.Errorf("after the restart: alias %q, request name %q; want coder", got.Owner.Alias, got.RequestName)
	}
}

func TestAnEditedFileCannotBringABadAlias(t *testing.T) {
	dir := t.TempDir()
	writeFactsJSON(t, dir, map[string]any{
		"version": factsVersion,
		"models": map[string]any{
			"bad":  map[string]any{"facts": map[string]any{"alias": "Bad:Name"}, "changed": "2031-03-04T05:06:07Z"},
			"good": map[string]any{"facts": map[string]any{"alias": "fine"}, "changed": "2031-03-04T05:06:07Z"},
		},
	})
	s, _ := openFactsIn(t, dir)
	if _, ok := s.models["bad"]; ok {
		t.Error("the file kept an entry with a bad short name")
	}
	if got := s.get("good").Alias; got != "fine" {
		t.Errorf("the good alias = %q, want fine", got)
	}
}

func TestAliasOwnerWhileTheFactsAreUnread(t *testing.T) {
	h := newHarness(t)
	path := filepath.Join(h.layout.StateDir(), factsFile)
	body := `{"version":1,"models":{"` + demoModel + `":{"facts":{"alias":"coder"},"changed":"2031-03-04T05:06:07Z"}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var held atomic.Bool
	held.Store(true)
	file := store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: factsMaxBytes, Now: tickingNow(), ReadFile: heldReader(&held)})
	h.m.facts = openSavedFactsWith(file, tickingNow(), discardLog())

	_, err := h.m.AliasOwners("coder")
	var unread *store.NotReadError
	if !errors.As(err, &unread) {
		t.Fatalf("AliasOwner while unread: error %v, want a *store.NotReadError", err)
	}
	held.Store(false)
	if owners, err := h.m.AliasOwners("coder"); err != nil || !slices.Equal(owners, []string{demoModel}) {
		t.Errorf("AliasOwners once read = %q, %v; want %q", owners, err, demoModel)
	}
}

// TestAliasOwnersListsEveryOwner checks that the owner lookup returns every
// model whose facts hold the short name, in order. A removed model keeps its
// facts in the file, so the gateway must see it too.
func TestAliasOwnersListsEveryOwner(t *testing.T) {
	dir := t.TempDir()
	writeFactsJSON(t, dir, map[string]any{
		"version": factsVersion,
		"models": map[string]any{
			"lib/b": map[string]any{"facts": map[string]any{"alias": "coder"}, "changed": "2031-03-04T05:06:07Z"},
			"lib/a": map[string]any{"facts": map[string]any{"alias": "coder"}, "changed": "2031-03-04T05:06:07Z"},
			"lib/z": map[string]any{"facts": map[string]any{"alias": "other"}, "changed": "2031-03-04T05:06:07Z"},
		},
	})
	s, _ := openFactsIn(t, dir)
	if got := s.aliasOwners("coder"); !slices.Equal(got, []string{"lib/a", "lib/b"}) {
		t.Errorf("aliasOwners(coder) = %v, want every owner in order", got)
	}
	if got := s.aliasOwners(""); len(got) != 0 {
		t.Errorf("aliasOwners(empty) = %v, want none", got)
	}
}

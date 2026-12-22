package fleet

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/store"
)

// heldWrite replaces the write of a store with one that reports when it
// starts and waits until release is closed, then writes for real.
func heldWrite(real func(string, []byte, os.FileMode) error, entered chan<- struct{}, release <-chan struct{}) func(string, []byte, os.FileMode) error {
	return func(path string, data []byte, perm os.FileMode) error {
		entered <- struct{}{}
		<-release
		return real(path, data, perm)
	}
}

// readWhileWriting starts a read in a goroutine and reports whether it
// returns while the write that holds entered is still blocked.
func readWhileWriting(t *testing.T, read func() bool, entered <-chan struct{}, release chan struct{}, done <-chan error) {
	t.Helper()
	<-entered
	got := make(chan bool, 1)
	go func() { got <- read() }()
	select {
	case ok := <-got:
		if !ok {
			t.Error("the read returned the wrong answer")
		}
	case <-time.After(5 * time.Second):
		t.Error("the read waited for the write of the file")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("the write: %v", err)
	}
}

func TestAFactsReadPassesAWriteThatIsStillOnDisk(t *testing.T) {
	dir := t.TempDir()
	s, _ := openFactsIn(t, dir)
	if err := s.set("model-a", OwnerFacts{Vision: factBool(true)}); err != nil {
		t.Fatalf("set: %v", err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	s.write = heldWrite(store.WriteFileAtomic, entered, release)
	done := make(chan error, 1)
	go func() { done <- s.set("model-b", OwnerFacts{Vision: factBool(true)}) }()
	readWhileWriting(t, func() bool { return !s.get("model-a").isEmpty() }, entered, release, done)
	if s.get("model-b").isEmpty() {
		t.Error("model-b is not kept after its write succeeded")
	}
}

func TestASavedSettingsReadPassesAWriteThatIsStillOnDisk(t *testing.T) {
	dir := t.TempDir()
	s, _ := openSavedIn(t, dir)
	if err := s.set("demo-alder-3b", engine.Options{"context": engine.Int(4096)}); err != nil {
		t.Fatalf("set: %v", err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	s.write = heldWrite(store.WriteFileAtomic, entered, release)
	done := make(chan error, 1)
	go func() { done <- s.set("demo-brook-1b", engine.Options{"context": engine.Int(2048)}) }()
	readWhileWriting(t, func() bool { return s.get("demo-alder-3b") != nil }, entered, release, done)
	if s.get("demo-brook-1b") == nil {
		t.Error("demo-brook-1b is not kept after its write succeeded")
	}
}

func TestAFailedWriteLeavesTheFactsAsTheyWere(t *testing.T) {
	dir := t.TempDir()
	s, _ := openFactsIn(t, dir)
	if err := s.set("model-a", OwnerFacts{Vision: factBool(true)}); err != nil {
		t.Fatalf("set: %v", err)
	}
	s.write = func(string, []byte, os.FileMode) error { return errors.New("disk full") }
	if err := s.set("model-a", OwnerFacts{Vision: factBool(false)}); err == nil {
		t.Fatal("set: want the error of the write")
	}
	if s.get("model-a").Vision == nil || !*s.get("model-a").Vision {
		t.Error("a failed write changed the facts in memory")
	}
}

func TestTheFactsFileStaysUnderItsSizeBound(t *testing.T) {
	dir := t.TempDir()
	s, _ := openFactsIn(t, dir)
	long := strings.Repeat("m", 600)
	for i := range 400 {
		if err := s.set(fmt.Sprintf("%s-%03d", long, i), OwnerFacts{Vision: factBool(true), MaxOutputTokens: factInt(4096)}); err != nil {
			t.Fatalf("set %d: %v", i, err)
		}
	}
	info, err := os.Stat(filepath.Join(dir, factsFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > factsMaxBytes {
		t.Errorf("the file holds %d bytes, want at most %d", info.Size(), factsMaxBytes)
	}
	reopened, logs := openFactsIn(t, dir)
	if len(reopened.models) >= 400 {
		t.Errorf("the file keeps %d models, want the oldest to leave", len(reopened.models))
	}
	if !reopened.get(long + "-000").isEmpty() {
		t.Error("the oldest change is kept, want it dropped")
	}
	if reopened.get(fmt.Sprintf("%s-399", long)).isEmpty() {
		t.Error("the newest change is dropped")
	}
	if strings.Contains(logs.String(), "dropped=") {
		t.Errorf("the file was read as damaged: %q", logs.String())
	}
}

func TestReasoningLevelsNeedReasoningYes(t *testing.T) {
	h := newHarness(t)
	for name, facts := range map[string]OwnerFacts{
		"reasoning false":   {Reasoning: factBool(false), ReasoningLevels: []string{"low"}},
		"reasoning not set": {ReasoningLevels: []string{"low"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := h.m.SaveFacts(t.Context(), demoModel, facts)
			wantFactInvalid(t, err, apitypes.FactFieldReasoningLevels)
		})
	}
	if f := h.facts(demoModel); len(f.ReasoningLevels) != 0 || f.Reasoning != nil {
		t.Errorf("after the refused saves: reasoning %v, levels %v", f.Reasoning, f.ReasoningLevels)
	}
	f := h.saveFacts(demoModel, OwnerFacts{Reasoning: factBool(true), ReasoningLevels: []string{"low"}})
	if f.Reasoning == nil || !*f.Reasoning || len(f.ReasoningLevels) != 1 || f.ReasoningLevels[0] != "low" {
		t.Errorf("a save with reasoning true: reasoning %v, levels %v", f.Reasoning, f.ReasoningLevels)
	}
}

func TestAnOwnerReplyNotBelowTheContextStatesTheDefault(t *testing.T) {
	h := newHarness(t)
	h.saveFacts(demoModel, OwnerFacts{MaxOutputTokens: factInt(8000)})
	h.save(map[string]any{"context": 2048})
	f := h.facts(demoModel)
	wantContext(t, f, 2048, apitypes.ContextSourceSaved)
	if f.MaxOutputTokens != 512 || f.MaxOutputSource != apitypes.FactSourceDefault {
		t.Errorf("reply = %d from %q, want 512 from the default", f.MaxOutputTokens, f.MaxOutputSource)
	}
	if f.Owner.MaxOutputTokens == nil || *f.Owner.MaxOutputTokens != 8000 {
		t.Errorf("the stored owner value = %v, want 8000 kept", f.Owner.MaxOutputTokens)
	}
	f = h.saveFacts(demoModel, OwnerFacts{MaxOutputTokens: factInt(1000)})
	if f.MaxOutputTokens != 1000 || f.MaxOutputSource != apitypes.FactSourceOwner {
		t.Errorf("reply = %d from %q, want 1000 from the owner", f.MaxOutputTokens, f.MaxOutputSource)
	}
}

func TestTheReplyLimitIsNotStatedBelowATinyContext(t *testing.T) {
	for _, length := range []int{1, 2, 3} {
		entry := bareEntry()
		entry.Ref.ContextLength = length
		h := newHarness(t, withModels(&scannedModels{entries: []ModelEntry{entry}}))
		// The owner's value is the whole context, so it is not stated.
		f := h.saveFacts("demo-bare-1b", OwnerFacts{MaxOutputTokens: factInt(length)})
		wantContext(t, f, length, apitypes.ContextSourceModel)
		if f.MaxOutputTokens != 0 || f.MaxOutputSource != apitypes.FactSourceNone || f.MaxOutputDefault != 0 {
			t.Errorf("context %d: reply = %d from %q, default %d; want no reply limit",
				length, f.MaxOutputTokens, f.MaxOutputSource, f.MaxOutputDefault)
		}
	}
}

func TestTheSmallestLiveContextOfAModelIsStated(t *testing.T) {
	large := &instance{snap: apitypes.Instance{Model: "demo-chat", State: apitypes.InstanceReady, ContextLength: 4096}}
	small := &instance{snap: apitypes.Instance{Model: "demo-chat", State: apitypes.InstanceLoading, ContextLength: 2048}}
	unknown := &instance{snap: apitypes.Instance{Model: "demo-chat", State: apitypes.InstanceQueued}}
	for _, tt := range []struct {
		name string
		list []*instance
		want int
	}{
		{"the larger first", []*instance{large, small}, 2048},
		{"the smaller first", []*instance{small, large}, 2048},
		{"an unknown one beside a known one", []*instance{unknown, large}, 4096},
		{"an unknown one beside two known ones", []*instance{large, unknown, small}, 2048},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := &Manager{list: tt.list}
			if got := m.instanceContexts()["demo-chat"]; got != tt.want {
				t.Errorf("context = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestAStoppingOrFailedInstanceDoesNotStateItsContext(t *testing.T) {
	m := &Manager{list: []*instance{
		{snap: apitypes.Instance{Model: "demo-chat", State: apitypes.InstanceStopping, ContextLength: 1024}},
		{snap: apitypes.Instance{Model: "demo-chat", State: apitypes.InstanceFailed, ContextLength: 2048}},
	}}
	if got := m.instanceContexts(); len(got) != 0 {
		t.Errorf("instanceContexts = %v, want none: a stopping or failed instance is not counted", got)
	}
}

func TestASaveForAnUnknownModelWritesNoFile(t *testing.T) {
	layout := newLayout(t)
	h := newHarnessIn(t, layout)
	_, err := h.m.SaveFacts(t.Context(), "demo-no-such", OwnerFacts{Vision: factBool(true)})
	if code := CodeOf(err); code != apitypes.CodeModelNotFound {
		t.Fatalf("code %q, want %s", code, apitypes.CodeModelNotFound)
	}
	if _, err := os.Stat(filepath.Join(layout.StateDir(), factsFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the facts file exists after a refused save: %v", err)
	}
}

func TestADamagedFactsFileIsMovedAsideAndTheNextSaveWritesANewOne(t *testing.T) {
	layout := newLayout(t)
	path := filepath.Join(layout.StateDir(), factsFile)
	damaged := []byte("{ not the facts")
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarnessIn(t, layout)
	h.facts(demoModel)
	// The damaged file is moved aside with its bytes, and the place is free.
	aside, err := filepath.Glob(filepath.Join(layout.StateDir(), "model-facts.unreadable-*.json"))
	if err != nil || len(aside) != 1 {
		t.Fatalf("the files moved aside = %v (%v), want one", aside, err)
	}
	if got, _ := os.ReadFile(aside[0]); !bytes.Equal(got, damaged) {
		t.Errorf("the file moved aside holds %q, want the damaged bytes", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the damaged file is still in place: %v", err)
	}
	h.saveFacts(demoModel, OwnerFacts{Vision: factBool(true)})
	if got, _ := os.ReadFile(path); bytes.Equal(got, damaged) || len(got) == 0 {
		t.Error("the next save did not write a new file")
	}
}

func TestASavedContextAboveTheModelFileIsStatedAsSaved(t *testing.T) {
	h := newHarness(t)
	h.save(map[string]any{"context": 65536})
	wantContext(t, h.facts(demoModel), 65536, apitypes.ContextSourceSaved)
}

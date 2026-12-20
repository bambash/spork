package fleet

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
)

// scannedModels is a model source whose list a test changes, as a scan of
// the library does.
type scannedModels struct {
	mu      sync.Mutex
	entries []ModelEntry
}

func (c *scannedModels) List(context.Context) ([]ModelEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.entries), nil
}

func (c *scannedModels) Resolve(_ context.Context, id string) (ModelEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e.Ref.ID == id {
			return e, nil
		}
	}
	return ModelEntry{}, fmt.Errorf("resolve %q: %w", id, ErrModelNotFound)
}

// set replaces the list.
func (c *scannedModels) set(entries ...ModelEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = slices.Clone(entries)
}

// withModels puts the source in the place of the demo models.
func withModels(source ModelSource) func(*Deps) {
	return func(d *Deps) { d.Models = source }
}

// bareEntry is a model of the fake engine whose files state no context.
// Invented.
func bareEntry() ModelEntry {
	return ModelEntry{Engine: engine.Fake, Title: "Bare 1B", Ref: engine.ModelRef{ID: "demo-bare-1b", Name: "bare-1b", Format: engine.FormatFake}}
}

// demoEntry is the first demo model, demoModel, as the demo source lists
// it.
func demoEntry() ModelEntry {
	m := fake.DemoModels()[0]
	return ModelEntry{Engine: engine.Fake, Ref: m.Ref, Title: m.Title, SizeBytes: m.SizeBytes, Demo: true}
}

func factInt(n int) *int    { return &n }
func factBool(b bool) *bool { return &b }

// facts returns the facts of the model, and fails the test on an error.
func (h *harness) facts(model string) ModelFacts {
	h.t.Helper()
	f, err := h.m.Facts(h.t.Context(), model)
	if err != nil {
		h.t.Fatalf("Facts(%s): %v", model, err)
	}
	return f
}

// saveFacts saves the facts of the model, and fails the test on an error.
func (h *harness) saveFacts(model string, facts OwnerFacts) ModelFacts {
	h.t.Helper()
	f, err := h.m.SaveFacts(h.t.Context(), model, facts)
	if err != nil {
		h.t.Fatalf("SaveFacts(%s): %v", model, err)
	}
	return f
}

// advertisedFacts returns the facts of every model by model ID, as the
// gateway reads them.
func (h *harness) advertisedFacts() map[string]ModelFacts {
	h.t.Helper()
	list, err := h.m.Advertised(h.t.Context())
	if err != nil {
		h.t.Fatalf("Advertised: %v", err)
	}
	out := map[string]ModelFacts{}
	for _, a := range list {
		if a.Facts.Model != a.Entry.Ref.ID {
			h.t.Errorf("the facts of %s name the model %s", a.Entry.Ref.ID, a.Facts.Model)
		}
		out[a.Entry.Ref.ID] = a.Facts
	}
	return out
}

// wantContext checks the context that the list states, and its source.
func wantContext(t *testing.T, f ModelFacts, length int, source string) {
	t.Helper()
	if f.ContextLength != length || f.ContextSource != source {
		t.Errorf("context of %s = %d from %q, want %d from %q", f.Model, f.ContextLength, f.ContextSource, length, source)
	}
}

// wantFactInvalid checks that err has the code fact_invalid and names the
// field.
func wantFactInvalid(t *testing.T, err error, field string) {
	t.Helper()
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeFactInvalid || coded.Detail["field"] != field {
		t.Errorf("error = %v, want the code %s with the field %s", err, apitypes.CodeFactInvalid, field)
	}
}

func TestTheContextIsTheOneARequestGets(t *testing.T) {
	h := newHarness(t)
	wantContext(t, h.facts(demoModel), 32768, apitypes.ContextSourceModel)

	h.save(map[string]any{"context": 16384})
	wantContext(t, h.facts(demoModel), 16384, apitypes.ContextSourceSaved)

	// A load with its own settings counts while it loads and once it is
	// ready.
	started := h.start(map[string]any{"context": 4096})
	wantContext(t, h.facts(demoModel), 4096, apitypes.ContextSourceInstance)
	h.untilState(started.ID, apitypes.InstanceReady)
	wantContext(t, h.facts(demoModel), 4096, apitypes.ContextSourceInstance)

	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	wantContext(t, h.facts(demoModel), 16384, apitypes.ContextSourceSaved)
}

func TestASavedContextThatTheSettingRefusesCountsAsNone(t *testing.T) {
	layout := newLayout(t)
	// The context setting of the fake engine takes 256 at least.
	writeSavedFor(t, layout, demoModel, map[string]any{"context": 64})
	h := newHarnessIn(t, layout)
	wantContext(t, h.facts(demoModel), 32768, apitypes.ContextSourceModel)
}

func TestTheFullContextRuleGivesTheContextOfTheModel(t *testing.T) {
	h := newHarness(t, growingContext(t))
	wantContext(t, h.facts(demoModel), 32768, apitypes.ContextSourceModel)
	settings, err := h.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if settings.ContextDefault != 32768 {
		t.Errorf("a start with no settings sends %d, want the 32768 that the list states", settings.ContextDefault)
	}
	h.save(map[string]any{"context": 2048})
	wantContext(t, h.facts(demoModel), 2048, apitypes.ContextSourceSaved)
}

func TestAModelWithNoKnownContextStatesNone(t *testing.T) {
	h := newHarness(t, withModels(&scannedModels{entries: []ModelEntry{bareEntry()}}))
	f := h.facts("demo-bare-1b")
	wantContext(t, f, 0, apitypes.ContextSourceNone)
	if f.MaxOutputTokens != 0 || f.MaxOutputSource != apitypes.FactSourceNone || f.MaxOutputDefault != 0 {
		t.Errorf("reply = %d from %q, default %d; want none", f.MaxOutputTokens, f.MaxOutputSource, f.MaxOutputDefault)
	}
	f = h.saveFacts("demo-bare-1b", OwnerFacts{MaxOutputTokens: factInt(4096)})
	if f.MaxOutputTokens != 4096 || f.MaxOutputSource != apitypes.FactSourceOwner {
		t.Errorf("reply = %d from %q, want 4096 from the owner", f.MaxOutputTokens, f.MaxOutputSource)
	}
	_, err := h.m.SaveFacts(t.Context(), "demo-bare-1b", OwnerFacts{MaxOutputTokens: factInt(apitypes.MaxOutputMost + 1)})
	wantFactInvalid(t, err, apitypes.FactFieldMaxOutputTokens)
}

func TestTheDefaultReplyIsAQuarterOfTheContext(t *testing.T) {
	for _, tt := range []struct{ context, want int }{
		{0, 0}, {-1, 0}, {3, 0}, {256, 64}, {32768, 8192}, {131072, 32768}, {1 << 20, 32768},
	} {
		if got := defaultMaxOutput(tt.context); got != tt.want {
			t.Errorf("defaultMaxOutput(%d) = %d, want %d", tt.context, got, tt.want)
		}
	}
	h := newHarness(t)
	for model, want := range map[string]int{demoModel: 8192, "demo-brioche-27b": 32768} {
		f := h.facts(model)
		if f.MaxOutputTokens != want || f.MaxOutputSource != apitypes.FactSourceDefault || f.MaxOutputDefault != want {
			t.Errorf("%s: reply = %d from %q, default %d; want %d from the default", model, f.MaxOutputTokens, f.MaxOutputSource, f.MaxOutputDefault, want)
		}
	}
}

func TestTheOwnerSetsTheReplyUpToTheContext(t *testing.T) {
	h := newHarness(t)
	f := h.saveFacts(demoModel, OwnerFacts{MaxOutputTokens: factInt(1000)})
	if f.MaxOutputTokens != 1000 || f.MaxOutputSource != apitypes.FactSourceOwner || f.MaxOutputDefault != 8192 {
		t.Errorf("reply = %d from %q, default %d; want 1000 from the owner, default 8192", f.MaxOutputTokens, f.MaxOutputSource, f.MaxOutputDefault)
	}
	for _, bad := range []int{0, -5, 32769} {
		_, err := h.m.SaveFacts(t.Context(), demoModel, OwnerFacts{MaxOutputTokens: factInt(bad)})
		wantFactInvalid(t, err, apitypes.FactFieldMaxOutputTokens)
	}
	if f := h.facts(demoModel); f.MaxOutputTokens != 1000 {
		t.Errorf("after the refused saves the reply is %d, want 1000", f.MaxOutputTokens)
	}
	// A saved context that is not above the owner's value is stated with the
	// default reply instead, and the owner's value stays.
	h.save(map[string]any{"context": 512})
	f = h.facts(demoModel)
	if f.MaxOutputTokens != 128 || f.MaxOutputSource != apitypes.FactSourceDefault || f.Owner.MaxOutputTokens == nil || *f.Owner.MaxOutputTokens != 1000 {
		t.Errorf("reply = %d from %q, owner %v; want 128 from the default and the owner's 1000 kept", f.MaxOutputTokens, f.MaxOutputSource, f.Owner.MaxOutputTokens)
	}
}

func TestVisionComesFromTheModelUnlessTheOwnerSetsIt(t *testing.T) {
	h := newHarness(t)
	const seeing = "demo-garnish-2b-vision"
	if f := h.facts(seeing); !f.Vision || f.VisionSource != apitypes.FactSourceDetected || !f.VisionDetected {
		t.Errorf("%s: vision %v from %q, want true as detected", seeing, f.Vision, f.VisionSource)
	}
	if f := h.saveFacts(seeing, OwnerFacts{Vision: factBool(false)}); f.Vision || f.VisionSource != apitypes.FactSourceOwner || !f.VisionDetected {
		t.Errorf("%s: vision %v from %q, detected %v; want false from the owner, detected true", seeing, f.Vision, f.VisionSource, f.VisionDetected)
	}
	if f := h.facts(demoModel); f.Vision || f.VisionSource != apitypes.FactSourceDetected {
		t.Errorf("%s: vision %v from %q, want false as detected", demoModel, f.Vision, f.VisionSource)
	}
	if f := h.saveFacts(demoModel, OwnerFacts{Vision: factBool(true)}); !f.Vision || f.VisionSource != apitypes.FactSourceOwner {
		t.Errorf("%s: vision %v from %q, want true from the owner", demoModel, f.Vision, f.VisionSource)
	}
}

func TestReasoningIsUnknownUntilTheOwnerSetsIt(t *testing.T) {
	h := newHarness(t)
	f := h.facts(demoModel)
	if f.Reasoning != nil || f.ReasoningSource != apitypes.FactSourceNone || f.ReasoningLevels == nil || len(f.ReasoningLevels) != 0 {
		t.Errorf("reasoning = %v from %q, levels %#v; want unknown and an empty list", f.Reasoning, f.ReasoningSource, f.ReasoningLevels)
	}
	f = h.saveFacts(demoModel, OwnerFacts{Reasoning: factBool(true), ReasoningLevels: []string{"high", "low", "max"}})
	if f.Reasoning == nil || !*f.Reasoning || f.ReasoningSource != apitypes.FactSourceOwner {
		t.Errorf("reasoning = %v from %q, want true from the owner", f.Reasoning, f.ReasoningSource)
	}
	if !slices.Equal(f.ReasoningLevels, []string{"low", "high", "max"}) {
		t.Errorf("levels = %v, want them in the order of the levels", f.ReasoningLevels)
	}
	for _, bad := range [][]string{
		{"loud"},
		{"low", "low"},
		{"none", "minimal", "low", "medium", "high", "xhigh", "max", "none", "low"},
	} {
		_, err := h.m.SaveFacts(t.Context(), demoModel, OwnerFacts{Reasoning: factBool(true), ReasoningLevels: bad})
		wantFactInvalid(t, err, apitypes.FactFieldReasoningLevels)
	}
	if f := h.facts(demoModel); !slices.Equal(f.ReasoningLevels, []string{"low", "high", "max"}) {
		t.Errorf("after the refused saves the levels are %v", f.ReasoningLevels)
	}
	// A save replaces every fact that the owner set before.
	f = h.saveFacts(demoModel, OwnerFacts{Reasoning: factBool(false)})
	if f.Reasoning == nil || *f.Reasoning || len(f.ReasoningLevels) != 0 {
		t.Errorf("reasoning = %v, levels %v; want false and no levels", f.Reasoning, f.ReasoningLevels)
	}
}

func TestFactsAndLaunchSettingsAreKeptApart(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	h.save(map[string]any{"load-time": 0.5})
	h.saveFacts(demoModel, OwnerFacts{Vision: factBool(true)})
	if _, err := h.m.ClearFacts(ctx, demoModel); err != nil {
		t.Fatalf("ClearFacts: %v", err)
	}
	settings, err := h.m.Settings(ctx, demoModel)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if _, ok := settings.Saved["load-time"]; !ok {
		t.Errorf("a clear of the facts cleared the launch settings: %v", settings.Saved)
	}
	h.saveFacts(demoModel, OwnerFacts{Vision: factBool(true)})
	if _, err := h.m.ClearSettings(ctx, demoModel); err != nil {
		t.Fatalf("ClearSettings: %v", err)
	}
	if f := h.facts(demoModel); f.VisionSource != apitypes.FactSourceOwner {
		t.Errorf("a clear of the launch settings cleared the facts: vision from %q", f.VisionSource)
	}
	// A fact changes no start.
	started := h.start(nil)
	if len(started.SettingSources) != 0 {
		t.Errorf("sources = %v, want none", started.SettingSources)
	}
}

func TestTheFactsFollowEveryChangeAtOnce(t *testing.T) {
	source := &scannedModels{entries: []ModelEntry{bareEntry()}}
	h := newHarness(t, withModels(source))
	if got := h.advertisedFacts(); len(got) != 1 {
		t.Fatalf("Advertised = %v, want one model", got)
	}
	// A scan of the library that finds a model.
	source.set(bareEntry(), demoEntry())
	wantContext(t, h.advertisedFacts()[demoModel], 32768, apitypes.ContextSourceModel)
	// A save of a fact, and of a launch setting.
	h.saveFacts(demoModel, OwnerFacts{MaxOutputTokens: factInt(100)})
	if f := h.advertisedFacts()[demoModel]; f.MaxOutputTokens != 100 {
		t.Errorf("reply = %d after the save, want 100", f.MaxOutputTokens)
	}
	h.save(map[string]any{"context": 1024})
	wantContext(t, h.advertisedFacts()[demoModel], 1024, apitypes.ContextSourceSaved)
	// A load and an unload.
	started := h.start(map[string]any{"context": 2048})
	wantContext(t, h.advertisedFacts()[demoModel], 2048, apitypes.ContextSourceInstance)
	h.untilState(started.ID, apitypes.InstanceReady)
	if err := h.m.Stop(t.Context(), started.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	wantContext(t, h.advertisedFacts()[demoModel], 1024, apitypes.ContextSourceSaved)
}

func TestTheFactsOutliveARestart(t *testing.T) {
	h := newHarness(t)
	h.saveFacts(demoModel, OwnerFacts{MaxOutputTokens: factInt(2048), Reasoning: factBool(true), ReasoningLevels: []string{"medium"}})
	h = h.restart()
	f := h.facts(demoModel)
	if f.MaxOutputTokens != 2048 || f.Reasoning == nil || !*f.Reasoning || !slices.Equal(f.ReasoningLevels, []string{"medium"}) {
		t.Errorf("after the restart: reply %d, reasoning %v, levels %v", f.MaxOutputTokens, f.Reasoning, f.ReasoningLevels)
	}
}

func TestFactsOfAnUnknownModel(t *testing.T) {
	h := newHarness(t)
	for name, call := range map[string]func() error{
		"Facts":      func() error { _, err := h.m.Facts(t.Context(), "demo-no-such"); return err },
		"SaveFacts":  func() error { _, err := h.m.SaveFacts(t.Context(), "demo-no-such", OwnerFacts{}); return err },
		"ClearFacts": func() error { _, err := h.m.ClearFacts(t.Context(), "demo-no-such"); return err },
	} {
		if code := CodeOf(call()); code != apitypes.CodeModelNotFound {
			t.Errorf("%s: code %q, want %s", name, code, apitypes.CodeModelNotFound)
		}
	}
}

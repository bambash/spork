package fleet

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/recipe"
)

// proposedLoadTime is the value that the rule of these tests proposes for
// the fake engine.
const proposedLoadTime = 0.5

// sparkMachine returns a machine profile with the verdict. The sizes are
// invented.
func sparkMachine(kind machine.VerdictKind) machine.Profile {
	return machine.Profile{
		GPU:     &machine.GPU{Name: "Sample GPU", MemoryShareBytes: 96 << 30},
		Memory:  &machine.Memory{VisibleBytes: 30 << 30},
		Verdict: machine.Verdict{Kind: kind, Reason: "A sample reason."},
	}
}

// machineReader gives a profile or an error, and counts its reads.
type machineReader struct {
	profile machine.Profile
	err     error
	reads   atomic.Int32
}

func (r *machineReader) read(context.Context) (machine.Profile, error) {
	r.reads.Add(1)
	return r.profile, r.err
}

// withProposals gives the fleet the machine of reader and one rule that
// proposes a load time for the fake engine.
func withProposals(t *testing.T, reader *machineReader) func(*Deps) {
	t.Helper()
	rules, err := recipe.NewRules(recipe.Rule{
		ID: "test-load-time", Engine: engine.Fake, Key: "load-time", Note: "FN-39", Reason: "A sample reason.",
		Value: func(recipe.Facts) (engine.Value, bool) { return engine.Float(proposedLoadTime), true },
	})
	if err != nil {
		t.Fatalf("build the rules: %v", err)
	}
	return func(d *Deps) {
		d.Machine = reader.read
		d.Recipes = &rules
	}
}

func TestStartWithNothingSavedUsesTheProposal(t *testing.T) {
	h := newHarness(t, withProposals(t, &machineReader{profile: sparkMachine(machine.VerdictSpark)}))
	started := h.start(nil)
	if v, ok := h.argValue("--load-time"); !ok || v != "0.5" {
		t.Errorf("--load-time = %q, %v; want the proposed 0.5", v, ok)
	}
	if want := map[string]string{"load-time": apitypes.SettingSourceProposal}; !reflect.DeepEqual(started.SettingSources, want) {
		t.Errorf("sources = %v, want %v", started.SettingSources, want)
	}
}

func TestTheOwnerAlwaysWinsOverTheProposal(t *testing.T) {
	tests := []struct {
		name    string
		saved   map[string]any
		options map[string]any
		ignore  bool
		sources map[string]string
	}{
		{"a request of another key", nil, map[string]any{"speed": 50.0}, false,
			map[string]string{"speed": apitypes.SettingSourceRequest}},
		{"a request of the same key", nil, map[string]any{"load-time": 1.5}, false,
			map[string]string{"load-time": apitypes.SettingSourceRequest}},
		{"saved settings", map[string]any{"speed": 50.0}, nil, false,
			map[string]string{"speed": apitypes.SettingSourceSaved}},
		{"an ignored proposal", nil, nil, true, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, withProposals(t, &machineReader{profile: sparkMachine(machine.VerdictSpark)}))
			if tt.saved != nil {
				h.save(tt.saved)
			}
			if tt.ignore {
				if _, err := h.m.IgnoreProposal(t.Context(), demoModel, true); err != nil {
					t.Fatalf("IgnoreProposal: %v", err)
				}
			}
			started := h.start(tt.options)
			if !reflect.DeepEqual(started.SettingSources, tt.sources) {
				t.Errorf("sources = %v, want %v", started.SettingSources, tt.sources)
			}
			if v, ok := h.argValue("--load-time"); ok && v == "0.5" {
				t.Errorf("--load-time = %q: the proposal reached a start that the owner decided", v)
			}
		})
	}
}

func TestNoProposalOnAMachineThatIsNotAnRTXSpark(t *testing.T) {
	tests := []struct {
		name   string
		reader *machineReader
		status string
	}{
		{"not an RTX Spark", &machineReader{profile: sparkMachine(machine.VerdictNotSpark)}, apitypes.ProposalNotSpark},
		{"an unknown verdict", &machineReader{profile: sparkMachine(machine.VerdictUnknown)}, apitypes.ProposalMachineUnknown},
		{"a profile that cannot be read", &machineReader{err: context.Canceled}, apitypes.ProposalMachineUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, withProposals(t, tt.reader))
			settings, err := h.m.Settings(t.Context(), demoModel)
			if err != nil {
				t.Fatalf("Settings: %v", err)
			}
			if p := settings.Proposal; p.Status != tt.status || len(p.Proposals) != 0 || p.Applies {
				t.Errorf("proposal = %+v, want the status %s and no value", p, tt.status)
			}
			if started := h.start(nil); len(started.SettingSources) != 0 {
				t.Errorf("sources = %v, want none", started.SettingSources)
			}
		})
	}
}

func TestSettingsShowTheProposal(t *testing.T) {
	h := newHarness(t, withProposals(t, &machineReader{profile: sparkMachine(machine.VerdictSparkUntested)}))
	settings, err := h.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	p := settings.Proposal
	if p.Status != apitypes.ProposalProposed || !p.Applies || p.Ignored || len(p.Proposals) != 1 {
		t.Fatalf("proposal = %+v, want one value that a start uses", p)
	}
	if got := p.Proposals[0]; got.Key != "load-time" || got.Value != engine.Float(proposedLoadTime) || got.ReplacesSource != apitypes.ReplacesDefault {
		t.Errorf("proposed = %+v, want load-time 0.5 in place of the default of the engine", got)
	}
	if want := (engine.Options{"load-time": engine.Float(proposedLoadTime)}); !reflect.DeepEqual(settings.Effective.Options, want) {
		t.Errorf("effective = %v, want %v", settings.Effective.Options, want)
	}
	if want := map[string]string{"load-time": apitypes.SettingSourceProposal}; !reflect.DeepEqual(settings.Effective.Sources, want) {
		t.Errorf("sources = %v, want %v", settings.Effective.Sources, want)
	}
}

func TestSavedSettingsComeBeforeTheProposal(t *testing.T) {
	h := newHarness(t, withProposals(t, &machineReader{profile: sparkMachine(machine.VerdictSpark)}))
	h.save(map[string]any{"load-time": 1.5})
	settings, err := h.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	p := settings.Proposal
	if p.Status != apitypes.ProposalProposed || p.Applies || len(p.Proposals) != 1 {
		t.Fatalf("proposal = %+v, want one value that a start does not use", p)
	}
	if got := p.Proposals[0]; got.ReplacesSource != apitypes.ReplacesSaved || got.Replaces != engine.Float(1.5) {
		t.Errorf("proposed = %+v, want it to name the saved 1.5 that it would replace", got)
	}
	if got := settings.Effective.Sources["load-time"]; got != apitypes.SettingSourceSaved {
		t.Errorf("source of load-time = %q, want the saved value", got)
	}
}

func TestAnIgnoredProposalIsKeptUntilTheSettingsAreCleared(t *testing.T) {
	reader := &machineReader{profile: sparkMachine(machine.VerdictSpark)}
	h := newHarness(t, withProposals(t, reader))
	settings, err := h.m.IgnoreProposal(t.Context(), demoModel, true)
	if err != nil {
		t.Fatalf("IgnoreProposal: %v", err)
	}
	if !settings.Proposal.Ignored || settings.Proposal.Applies || len(settings.Effective.Options) != 0 {
		t.Fatalf("after the ignore: proposal %+v and effective %v, want an ignored proposal and nothing sent", settings.Proposal, settings.Effective.Options)
	}

	h = h.restart(withProposals(t, reader))
	settings, err = h.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if !settings.Proposal.Ignored {
		t.Error("the ignore did not survive a restart of the fleet")
	}

	settings, err = h.m.ClearSettings(t.Context(), demoModel)
	if err != nil {
		t.Fatalf("ClearSettings: %v", err)
	}
	if settings.Proposal.Ignored || !settings.Proposal.Applies {
		t.Errorf("after the clear: proposal %+v, want it to apply again", settings.Proposal)
	}

	if _, err := h.m.IgnoreProposal(t.Context(), demoModel, true); err != nil {
		t.Fatalf("IgnoreProposal: %v", err)
	}
	settings, err = h.m.IgnoreProposal(t.Context(), demoModel, false)
	if err != nil {
		t.Fatalf("IgnoreProposal: %v", err)
	}
	if settings.Proposal.Ignored || !settings.Proposal.Applies {
		t.Errorf("after the choice is taken back: proposal %+v, want it to apply again", settings.Proposal)
	}
}

// The fleet of a demo daemon: the fake engine, the built-in rules and no
// restore. No rule covers the fake engine, so a demo model gets no proposal
// and the machine is never read.
func TestTheFleetReadsTheMachineOnlyForAnEngineWithRules(t *testing.T) {
	reader := &machineReader{profile: sparkMachine(machine.VerdictSpark)}
	builtin := recipe.Builtin()
	h := newHarness(t, func(d *Deps) {
		d.Machine = reader.read
		d.Recipes = &builtin
		d.NoRestore = true
	})
	settings, err := h.m.Settings(t.Context(), demoModel)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if settings.Proposal.Status != apitypes.ProposalNoRule {
		t.Errorf("status = %q, want %q", settings.Proposal.Status, apitypes.ProposalNoRule)
	}
	h.start(nil)
	if n := reader.reads.Load(); n != 0 {
		t.Errorf("the fleet read the machine %d times, want none: no rule covers the fake engine", n)
	}
}

// A load on demand sends the proposal, so its mark must compare the same
// options, or the mark would never hold.
func TestAMarkHoldsWithTheProposedValues(t *testing.T) {
	h := newHarness(t, withProposals(t, &machineReader{profile: sparkMachine(machine.VerdictSpark)}))
	found, err := h.m.resolve(t.Context(), otherModel)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	schema := found.adapter.Schema(found.capabilities)
	proposed := h.m.startProposals(t.Context(), found, schema, nil)
	if len(proposed) != 1 {
		t.Fatalf("proposed = %+v, want one value", proposed)
	}
	options := launchOptions(nil, nil, proposed, schema, found.model.Ref.ContextLength).Options
	h.m.markRefusedStart(startNote{onDemand: true}, found, options, "")
	var failed *LoadError
	if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); !errors.As(err, &failed) || !failed.Marked {
		t.Fatalf("CheckLoad = %v, want a marked LoadError", err)
	}
}

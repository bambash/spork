// Package recipe proposes the launch settings of a model from the machine
// and the model.
//
// A rule is data: one setting of one engine, the field note that proves the
// value (docs/field-notes.md), whether the value was measured on the
// reference machine, and a small function of the facts that gives the
// value. Propose runs the rules for one model. It reads no file, starts
// nothing and keeps nothing, so a test gives it any machine and any model.
//
// Propose proposes values only on an RTX Spark, because the field notes
// hold what was measured on one. Which value a start sends, the owner's or
// the proposed one, is the rule of the fleet (design 6.1).
package recipe

import (
	"errors"
	"fmt"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/machine"
)

// Facts are what a rule reads about the machine and the model. A fact that
// Spork does not know is 0 or empty.
type Facts struct {
	// WindowsRAMBytes is the memory that Windows sees, in bytes. Under WSL2 it
	// is the RAM that Linux reports.
	WindowsRAMBytes int64
	// WSL2 says that the verdict is an RTX Spark under WSL2 (D1573).
	WSL2 bool
	// GPUShareBytes is the memory share of the GPU, in bytes.
	GPUShareBytes int64
	// Format is the format of the model files.
	Format engine.Format
	// SizeBytes is the size of the model files on the disk, in bytes.
	SizeBytes int64
}

// Rule proposes one value for one setting of one engine.
type Rule struct {
	// ID names the rule: one of the ProposalRule constants of package
	// apitypes. The workbench writes its words from it.
	ID string
	// Engine is the engine whose setting the rule proposes.
	Engine engine.ID
	// Key is the option name of the setting. A rule never sets the context
	// key of the schema: the full-context rule of the fleet owns it, and
	// Propose skips such a rule.
	Key string
	// Note is the ID of the field note that proves the value, such as
	// "FN-46".
	Note string
	// Verified says that the value was measured on the reference machine of
	// the field notes.
	Verified bool
	// WSL2 says that the rule is for an RTX Spark under WSL2. A rule without
	// it is for Windows. The RAM of the facts is the RAM of the virtual
	// machine under WSL2, so no rule serves both.
	WSL2 bool
	// Reason says why, in English, for people who read the API and the log.
	Reason string
	// Value returns the value for the facts, and false when the rule does
	// not apply to them.
	Value func(Facts) (engine.Value, bool)
}

// Proposal is one value that a rule proposes for a model.
type Proposal struct {
	// Key is the option name.
	Key string
	// Value is the proposed value. The setting of the schema takes it.
	Value engine.Value
	// Rule is the ID of the rule.
	Rule string
	// Note is the field note of the rule.
	Note string
	// Verified says that the value was measured on the reference machine.
	Verified bool
	// Reason is the reason of the rule.
	Reason string
	// Replaces is the value that the setting has without the proposal: the
	// saved value, else the default of the engine. It is zero when the
	// engine decides.
	Replaces engine.Value
	// ReplacesSource is apitypes.ReplacesSaved, ReplacesDefault or
	// ReplacesNone.
	ReplacesSource string
}

// Result is what Spork proposes for one model.
type Result struct {
	// Status is one of the Proposal constants of package apitypes. It is
	// apitypes.ProposalProposed when Proposals holds a value.
	Status string
	// Reason says why Spork proposes nothing, in English. It is empty for
	// apitypes.ProposalProposed.
	Reason string
	// Proposals are the proposed values, in the order of the rules. It is
	// never nil.
	Proposals []Proposal
}

// Input is what Propose reads.
type Input struct {
	// Machine is the profile of the machine, or nil when Spork could not
	// read it.
	Machine *machine.Profile
	// Engine is the engine that serves the model.
	Engine engine.ID
	// Model is the model.
	Model engine.ModelRef
	// SizeBytes is the size of the model files on the disk, or 0.
	SizeBytes int64
	// Schema holds the settings that the copy of the engine takes.
	Schema engine.Schema
	// Saved holds the saved settings of the model, or nil. Propose reads
	// them only to say what a proposal replaces.
	Saved engine.Options
}

// Rules is a set of rules. The zero value holds none. It is safe for use by
// several goroutines.
type Rules struct {
	list []Rule
}

// Builtin returns the rules of this version of Spork.
func Builtin() Rules {
	return Rules{list: builtinRules()}
}

// NewRules returns a set of the rules, in the order given. It fails for a
// rule with no ID, engine, key, note or value function, and for two rules
// with the same ID. Two rules may set the same setting of one engine, as
// the bands of one measured value do: the first in the order that gives a
// value wins.
func NewRules(list ...Rule) (Rules, error) {
	ids := make(map[string]bool, len(list))
	for _, rule := range list {
		switch {
		case rule.ID == "":
			return Rules{}, errors.New("build the recipe rules: a rule has no ID")
		case rule.Engine == "" || rule.Key == "" || rule.Note == "" || rule.Value == nil:
			return Rules{}, fmt.Errorf("build the recipe rules: the rule %q needs an engine, a key, a note and a value", rule.ID)
		case ids[rule.ID]:
			return Rules{}, fmt.Errorf("build the recipe rules: the ID %q is used twice", rule.ID)
		}
		ids[rule.ID] = true
	}
	return Rules{list: append([]Rule(nil), list...)}, nil
}

// Covers reports whether a rule proposes a setting of the engine. A caller
// reads the machine profile only for such an engine.
func (r Rules) Covers(id engine.ID) bool {
	for _, rule := range r.list {
		if rule.Engine == id {
			return true
		}
	}
	return false
}

// Propose returns what the rules propose for the model of the input.
//
// It proposes nothing for an engine that no rule covers, for a machine that
// it cannot read or that is not an RTX Spark, and for a model whose format
// it does not know. A rule is silent when the schema does not offer its
// setting, as an older build of the engine does, when the setting refuses
// its value, when its key is the context key of the schema, and when an
// earlier rule already proposed a value for its setting.
func (r Rules) Propose(in Input) Result {
	if !r.Covers(in.Engine) {
		return nothing(apitypes.ProposalNoRule, "Spork has no proposed settings for this engine.")
	}
	if in.Machine == nil {
		return nothing(apitypes.ProposalMachineUnknown,
			"Spork could not read the profile of this machine, so it proposes no launch settings.")
	}
	switch verdict := in.Machine.Verdict; verdict.Kind {
	case machine.VerdictSpark, machine.VerdictSparkUntested, machine.VerdictSparkWSL2:
	case machine.VerdictNotSpark, machine.VerdictRTXLinux:
		return nothing(apitypes.ProposalNotSpark,
			withCause("Spork proposes launch settings only on an RTX Spark.", verdict.Reason))
	default:
		return nothing(apitypes.ProposalMachineUnknown,
			withCause("Spork could not tell whether this machine is an RTX Spark, so it proposes no launch settings.", verdict.Reason))
	}
	if in.Model.Format == "" {
		return nothing(apitypes.ProposalModelUnreadable,
			"Spork could not read the format of the model files, so it proposes no launch settings.")
	}
	facts := factsOf(*in.Machine, in)
	out := Result{Status: apitypes.ProposalProposed, Proposals: []Proposal{}}
	proposed := map[string]bool{}
	for _, rule := range r.list {
		if rule.Engine != in.Engine || rule.WSL2 != facts.WSL2 || rule.Key == in.Schema.ContextKey || proposed[rule.Key] {
			continue
		}
		st, ok := in.Schema.Lookup(rule.Key)
		if !ok {
			continue
		}
		value, ok := rule.Value(facts)
		if !ok || st.Check(value) != nil {
			continue
		}
		replaces, source := replaced(st, in.Saved)
		proposed[rule.Key] = true
		out.Proposals = append(out.Proposals, Proposal{
			Key:            rule.Key,
			Value:          value,
			Rule:           rule.ID,
			Note:           rule.Note,
			Verified:       rule.Verified,
			Reason:         rule.Reason,
			Replaces:       replaces,
			ReplacesSource: source,
		})
	}
	if len(out.Proposals) == 0 {
		return nothing(apitypes.ProposalNoRule, "No rule of Spork applies to this model on this machine.")
	}
	return out
}

// nothing returns a result with no proposal.
func nothing(status, reason string) Result {
	return Result{Status: status, Reason: reason, Proposals: []Proposal{}}
}

// withCause returns the sentence, then the cause when there is one.
func withCause(sentence, cause string) string {
	if cause == "" {
		return sentence
	}
	return sentence + " " + cause
}

// factsOf returns the facts that the rules read.
func factsOf(profile machine.Profile, in Input) Facts {
	facts := Facts{Format: in.Model.Format, SizeBytes: in.SizeBytes, WSL2: profile.Verdict.Kind == machine.VerdictSparkWSL2}
	if profile.Memory != nil {
		facts.WindowsRAMBytes = profile.Memory.VisibleBytes
	}
	if profile.GPU != nil {
		facts.GPUShareBytes = profile.GPU.MemoryShareBytes
	}
	return facts
}

// replaced returns the value that the setting has without a proposal, and
// where it comes from.
func replaced(st engine.Setting, saved engine.Options) (engine.Value, string) {
	if value, ok := saved[st.Key]; ok {
		return value, apitypes.ReplacesSaved
	}
	if !st.Default.IsZero() {
		return st.Default, apitypes.ReplacesDefault
	}
	return engine.Value{}, apitypes.ReplacesNone
}

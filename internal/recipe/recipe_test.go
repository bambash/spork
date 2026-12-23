package recipe

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/machine"
)

// The two measured splits of FN-46: the GPU share and the RAM that Windows
// saw with it on the reference machine.
const (
	share96 int64 = 96 << 30
	ram96   int64 = 31_222 << 20 // 30.49 GiB
	share80 int64 = 80 << 30
	ram80   int64 = 47_609 << 20 // 46.49 GiB
)

// profile returns a machine profile with the verdict, the Windows RAM and
// the GPU share. The GPU name is invented.
func profile(kind machine.VerdictKind, ramBytes, shareBytes int64) *machine.Profile {
	return &machine.Profile{
		GPU:     &machine.GPU{Name: "Sample GPU", MemoryShareBytes: shareBytes},
		Memory:  &machine.Memory{VisibleBytes: ramBytes},
		Verdict: machine.Verdict{Kind: kind, Reason: "A sample reason."},
	}
}

// spark returns the profile of a tested RTX Spark.
func spark(ramBytes, shareBytes int64) *machine.Profile {
	return profile(machine.VerdictSpark, ramBytes, shareBytes)
}

// noMemory returns the profile of an RTX Spark that does not hold the
// memory that Windows sees.
func noMemory() *machine.Profile {
	p := spark(0, share96)
	p.Memory = nil
	return p
}

// noGPU returns the profile of an RTX Spark at the 80 GB split that does
// not hold the GPU.
func noGPU() *machine.Profile {
	p := spark(ram80, share80)
	p.GPU = nil
	return p
}

// samplePack is an invented Basalt pack.
func samplePack() engine.ModelRef {
	return engine.ModelRef{ID: "sample-pack", Name: "sample-pack", Format: engine.FormatBasaltPack, ContextLength: 262144}
}

// basaltSchema stands for a Basalt build that offers the context and the
// resident budget. budgetMax is the largest budget that it takes.
func basaltSchema(budgetMax float64) engine.Schema {
	return engine.Schema{
		Settings: []engine.Setting{
			{Key: "max-context", Type: engine.TypeInt, Min: engine.Known(256.0), Max: engine.Known(4194304.0), Default: engine.Int(8192)},
			{Key: "resident-budget-gib", Type: engine.TypeInt, Min: engine.Known(0.0), Max: engine.Known(budgetMax)},
		},
		ContextKey:   "max-context",
		ContextGrows: true,
	}
}

func TestPropose(t *testing.T) {
	const (
		small = 58 << 30  // a pack that fits either share
		large = 200 << 30 // a pack larger than either share
	)
	eight := engine.Options{"resident-budget-gib": engine.Int(8)}
	sixteen := engine.Options{"resident-budget-gib": engine.Int(16)}
	gguf := samplePack()
	gguf.Format = engine.FormatGGUF
	unreadable := samplePack()
	unreadable.Format = ""
	older := basaltSchema(1 << 20)
	older.Settings = older.Settings[:1]
	tests := []struct {
		name    string
		profile *machine.Profile
		engine  engine.ID
		model   engine.ModelRef
		size    int64
		schema  engine.Schema
		status  string
		want    engine.Options
	}{
		// The 96 GB split: every pack.
		{"96 GB split: a pack that fits the share", spark(ram96, share96),
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalProposed, eight},
		{"96 GB split: a pack larger than the share", spark(ram96, share96),
			engine.Basalt, samplePack(), large, basaltSchema(1 << 20), apitypes.ProposalProposed, eight},
		{"96 GB split: an RTX Spark that is not tested yet", profile(machine.VerdictSparkUntested, ram96, share96),
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalProposed, eight},
		{"96 GB split: the least RAM of the band", spark(29<<30, share96),
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalProposed, eight},
		{"96 GB split: just under the band", spark(29<<30-1, share96),
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},
		{"96 GB split: the most RAM of the band", spark(32<<30, share96),
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalProposed, eight},
		{"between the bands: just over the 96 GB band", spark(32<<30+1, share96),
			engine.Basalt, samplePack(), large, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},

		// The 80 GB split: only a pack larger than the share.
		{"80 GB split: a pack larger than the share", spark(ram80, share80),
			engine.Basalt, samplePack(), large, basaltSchema(1 << 20), apitypes.ProposalProposed, sixteen},
		{"80 GB split: a pack just above the share", spark(ram80, share80),
			engine.Basalt, samplePack(), share80 + 1, basaltSchema(1 << 20), apitypes.ProposalProposed, sixteen},
		{"80 GB split: a pack as large as the share", spark(ram80, share80),
			engine.Basalt, samplePack(), share80, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},
		{"80 GB split: a pack just below the share", spark(ram80, share80),
			engine.Basalt, samplePack(), share80 - 1, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},
		{"80 GB split: a pack of unknown size", spark(ram80, share80),
			engine.Basalt, samplePack(), 0, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},
		{"80 GB split: a profile without the GPU", noGPU(),
			engine.Basalt, samplePack(), large, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},
		{"between the bands: just under the 80 GB band", spark(45<<30-1, share80),
			engine.Basalt, samplePack(), large, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},
		{"80 GB split: the least RAM of the band", spark(45<<30, share80),
			engine.Basalt, samplePack(), large, basaltSchema(1 << 20), apitypes.ProposalProposed, sixteen},
		{"80 GB split: the most RAM of the band", spark(48<<30, share80),
			engine.Basalt, samplePack(), large, basaltSchema(1 << 20), apitypes.ProposalProposed, sixteen},
		{"a split that was never measured: just over the 80 GB band", spark(48<<30+1, 64<<30),
			engine.Basalt, samplePack(), large, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},

		// Machines and models that get nothing.
		{"a profile without the memory", noMemory(),
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},
		{"a machine that is not an RTX Spark", profile(machine.VerdictNotSpark, ram96, share96),
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalNotSpark, nil},
		{"a Linux machine with an RTX GPU", profile(machine.VerdictRTXLinux, ram96, share96),
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalNotSpark, nil},
		{"a machine whose verdict is unknown", profile(machine.VerdictUnknown, ram96, share96),
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalMachineUnknown, nil},
		{"a machine that Spork could not read", nil,
			engine.Basalt, samplePack(), small, basaltSchema(1 << 20), apitypes.ProposalMachineUnknown, nil},
		{"a model that Spork cannot read", spark(ram96, share96),
			engine.Basalt, unreadable, small, basaltSchema(1 << 20), apitypes.ProposalModelUnreadable, nil},
		{"a model that is no Basalt pack", spark(ram96, share96),
			engine.Basalt, gguf, small, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},
		{"an older build without the setting", spark(ram96, share96),
			engine.Basalt, samplePack(), small, older, apitypes.ProposalNoRule, nil},
		{"a build that refuses the value", spark(ram96, share96),
			engine.Basalt, samplePack(), small, basaltSchema(4), apitypes.ProposalNoRule, nil},
		{"an engine with no rule needs no machine", nil,
			engine.LlamaCpp, gguf, small, basaltSchema(1 << 20), apitypes.ProposalNoRule, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Builtin().Propose(Input{
				Machine: tt.profile, Engine: tt.engine, Model: tt.model, SizeBytes: tt.size, Schema: tt.schema,
			})
			if got.Status != tt.status {
				t.Errorf("status = %q, want %q", got.Status, tt.status)
			}
			if got.Proposals == nil {
				t.Fatal("the proposals are nil, want a list")
			}
			values := engine.Options{}
			for _, p := range got.Proposals {
				values[p.Key] = p.Value
			}
			want := tt.want
			if want == nil {
				want = engine.Options{}
			}
			if !reflect.DeepEqual(values, want) {
				t.Errorf("values = %v, want %v", values, want)
			}
			if (got.Status == apitypes.ProposalProposed) == (got.Reason != "") {
				t.Errorf("reason = %q: a proposal has no reason, and a status without a proposal has one", got.Reason)
			}
		})
	}
}

// Each band names its own rule, so the workbench says what it was
// measured with.
func TestEachBandNamesItsRule(t *testing.T) {
	tests := []struct {
		profile *machine.Profile
		size    int64
		rule    string
	}{
		{spark(ram96, share96), 58 << 30, apitypes.ProposalRuleResidentBudget30},
		{spark(ram80, share80), 200 << 30, apitypes.ProposalRuleResidentBudget46},
	}
	for _, tt := range tests {
		got := Builtin().Propose(Input{
			Machine: tt.profile, Engine: engine.Basalt, Model: samplePack(), SizeBytes: tt.size, Schema: basaltSchema(1 << 20),
		})
		if len(got.Proposals) != 1 {
			t.Fatalf("proposals = %+v, want one", got.Proposals)
		}
		if p := got.Proposals[0]; p.Rule != tt.rule || p.Note != "FN-46" || !p.Verified || p.Reason == "" {
			t.Errorf("proposal = %+v, want the rule %s of FN-46, verified, with a reason", p, tt.rule)
		}
	}
}

// The proposal names what it replaces. The owner's saved value is named
// here; the fleet tests show that a start sends the saved value.
func TestProposeSaysWhatAValueReplaces(t *testing.T) {
	withDefault := basaltSchema(1 << 20)
	withDefault.Settings[1].Default = engine.Int(16)
	tests := []struct {
		name   string
		schema engine.Schema
		saved  engine.Options
		value  engine.Value
		source string
	}{
		{"the engine decides", basaltSchema(1 << 20), nil, engine.Value{}, apitypes.ReplacesNone},
		{"the default of the engine", withDefault, nil, engine.Int(16), apitypes.ReplacesDefault},
		{"the saved value of the owner", withDefault, engine.Options{"resident-budget-gib": engine.Int(4)}, engine.Int(4), apitypes.ReplacesSaved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Builtin().Propose(Input{
				Machine: spark(ram96, share96), Engine: engine.Basalt, Model: samplePack(),
				Schema: tt.schema, Saved: tt.saved,
			})
			if len(got.Proposals) != 1 {
				t.Fatalf("proposals = %+v, want one", got.Proposals)
			}
			if p := got.Proposals[0]; p.Replaces != tt.value || p.ReplacesSource != tt.source {
				t.Errorf("replaces %v from %q, want %v from %q", p.Replaces, p.ReplacesSource, tt.value, tt.source)
			}
		})
	}
}

func TestARuleNeverSetsTheContextLength(t *testing.T) {
	rules, err := NewRules(Rule{
		ID: "test-context", Engine: engine.Basalt, Key: "max-context", Note: "FN-46",
		Value: func(Facts) (engine.Value, bool) { return engine.Int(65536), true },
	})
	if err != nil {
		t.Fatalf("NewRules: %v", err)
	}
	got := rules.Propose(Input{
		Machine: spark(ram96, share96), Engine: engine.Basalt, Model: samplePack(), Schema: basaltSchema(1 << 20),
	})
	if got.Status != apitypes.ProposalNoRule || len(got.Proposals) != 0 {
		t.Errorf("result = %+v, want no proposal for the context key", got)
	}
}

func TestTheFirstRuleOfASettingWins(t *testing.T) {
	rule := func(id string, value int64) Rule {
		return Rule{ID: id, Engine: engine.Basalt, Key: "resident-budget-gib", Note: "FN-46",
			Value: func(Facts) (engine.Value, bool) { return engine.Int(value), true }}
	}
	rules, err := NewRules(rule("test-first", 4), rule("test-second", 6))
	if err != nil {
		t.Fatalf("NewRules: %v", err)
	}
	got := rules.Propose(Input{
		Machine: spark(ram96, share96), Engine: engine.Basalt, Model: samplePack(), Schema: basaltSchema(1 << 20),
	})
	if len(got.Proposals) != 1 || got.Proposals[0].Rule != "test-first" || got.Proposals[0].Value != engine.Int(4) {
		t.Errorf("proposals = %+v, want the value of the first rule alone", got.Proposals)
	}
}

func TestARuleReadsTheFacts(t *testing.T) {
	var seen Facts
	rules, err := NewRules(Rule{
		ID: "test-facts", Engine: engine.Basalt, Key: "resident-budget-gib", Note: "FN-46",
		Value: func(f Facts) (engine.Value, bool) {
			seen = f
			return engine.Value{}, false
		},
	})
	if err != nil {
		t.Fatalf("NewRules: %v", err)
	}
	rules.Propose(Input{
		Machine: spark(ram96, share96), Engine: engine.Basalt, Model: samplePack(),
		SizeBytes: 21 << 30, Schema: basaltSchema(1 << 20),
	})
	want := Facts{WindowsRAMBytes: ram96, GPUShareBytes: share96, Format: engine.FormatBasaltPack, SizeBytes: 21 << 30}
	if seen != want {
		t.Errorf("facts = %+v, want %+v", seen, want)
	}
}

func TestNewRules(t *testing.T) {
	value := func(Facts) (engine.Value, bool) { return engine.Int(1), true }
	good := Rule{ID: "test-a", Engine: engine.Basalt, Key: "kv", Note: "FN-46", Value: value}
	with := func(change func(*Rule)) Rule {
		r := good
		change(&r)
		return r
	}
	tests := []struct {
		name string
		list []Rule
		ok   bool
	}{
		{"one good rule", []Rule{good}, true},
		{"no rule", nil, true},
		{"no ID", []Rule{with(func(r *Rule) { r.ID = "" })}, false},
		{"no engine", []Rule{with(func(r *Rule) { r.Engine = "" })}, false},
		{"no key", []Rule{with(func(r *Rule) { r.Key = "" })}, false},
		{"no note", []Rule{with(func(r *Rule) { r.Note = "" })}, false},
		{"no value", []Rule{with(func(r *Rule) { r.Value = nil })}, false},
		{"one ID twice", []Rule{good, with(func(r *Rule) { r.Key = "spec" })}, false},
		{"two bands of one setting", []Rule{good, with(func(r *Rule) { r.ID = "test-b" })}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewRules(tt.list...); (err == nil) != tt.ok {
				t.Errorf("NewRules = %v, want ok %v", err, tt.ok)
			}
		})
	}
}

func TestBuiltinRules(t *testing.T) {
	note := regexp.MustCompile(`^FN-\d+$`)
	list := builtinRules()
	if _, err := NewRules(list...); err != nil {
		t.Fatalf("the built-in rules: %v", err)
	}
	for _, rule := range list {
		if !note.MatchString(rule.Note) || strings.TrimSpace(rule.Reason) == "" {
			t.Errorf("rule %q: note %q and reason %q, want a field note ID and a reason", rule.ID, rule.Note, rule.Reason)
		}
	}
	rules := Builtin()
	if !rules.Covers(engine.Basalt) || rules.Covers(engine.Fake) || rules.Covers(engine.LlamaCpp) || rules.Covers(engine.VLLM) {
		t.Error("the built-in rules cover Basalt alone")
	}
	if (Rules{}).Covers(engine.Basalt) {
		t.Error("the zero Rules cover an engine")
	}
}

// The key and the type of the rules are the ones of the Basalt adapter.
func TestTheRulesFitTheBasaltAdapter(t *testing.T) {
	adapter := basalt.New(basalt.Options{})
	schema := adapter.Schema(engine.NewCapabilities([]string{"max-context", "resident-budget-gib"}, nil, nil))
	tests := []struct {
		profile *machine.Profile
		size    int64
		want    engine.Value
	}{
		{spark(ram96, share96), 58 << 30, engine.Int(8)},
		{spark(ram80, share80), 200 << 30, engine.Int(16)},
	}
	for _, tt := range tests {
		got := Builtin().Propose(Input{
			Machine: tt.profile, Engine: adapter.ID(), Model: samplePack(), SizeBytes: tt.size, Schema: schema,
		})
		if got.Status != apitypes.ProposalProposed || len(got.Proposals) != 1 || got.Proposals[0].Value != tt.want {
			t.Errorf("result = %+v, want resident-budget-gib %v from the schema of the adapter", got, tt.want)
		}
	}
}

// TestProposeUnderWSL2 checks that no rule of Windows proposes a value under
// WSL2. A measured load took 8.77 GiB of RAM under WSL2 with the RAM that
// Linux reports, and it left Windows too little (D1573). This pull request
// adds no rule for WSL2, so every pack of the test catalog gets no proposal
// there, at both RAM sizes of the rules of Windows.
func TestProposeUnderWSL2(t *testing.T) {
	gguf := samplePack()
	gguf.Format = engine.FormatGGUF
	catalog := []struct {
		name  string
		model engine.ModelRef
		size  int64
	}{
		{"a Basalt pack that fits the share", samplePack(), 58 << 30},
		{"a Basalt pack larger than the share", samplePack(), 200 << 30},
		{"a GGUF file", gguf, 58 << 30},
	}
	bands := []struct {
		name  string
		ram   int64
		share int64
	}{
		{"29 to 32 GiB, 96 GB given to the GPU", 30 << 30, share96},
		{"45 to 48 GiB, 80 GB given to the GPU", 46 << 30, share80},
	}
	for _, band := range bands {
		for _, pack := range catalog {
			t.Run(band.name+", "+pack.name, func(t *testing.T) {
				p := profile(machine.VerdictSparkWSL2, band.ram, band.share)
				got := Builtin().Propose(Input{Machine: p, Engine: engine.Basalt, Model: pack.model, SizeBytes: pack.size, Schema: basaltSchema(1 << 20)})
				if got.Status != apitypes.ProposalNoRule || len(got.Proposals) != 0 {
					t.Errorf("result = %s %+v, want no rule and no proposal", got.Status, got.Proposals)
				}
				if got.Reason != "No rule of Spork applies to this model on this machine." {
					t.Errorf("reason = %q", got.Reason)
				}
			})
		}
	}
	// The same RAM under Windows gets its value, so the check above is not
	// empty by accident.
	windows := Builtin().Propose(Input{Machine: spark(30<<30, share96), Engine: engine.Basalt, Model: samplePack(), SizeBytes: 58 << 30, Schema: basaltSchema(1 << 20)})
	if windows.Status != apitypes.ProposalProposed || len(windows.Proposals) != 1 {
		t.Errorf("the same RAM under Windows: %s %+v, want one proposal", windows.Status, windows.Proposals)
	}
}

// TestARuleIsForOneSystem checks that a rule with WSL2 set runs only for an
// RTX Spark under WSL2, and a rule without it only elsewhere. The two rules
// share one setting, and the first one in the order must not take both.
func TestARuleIsForOneSystem(t *testing.T) {
	const key = "resident-budget-gib"
	underWSL2 := Rule{ID: "test-wsl2", Engine: engine.Basalt, Key: key, Note: "FN-92", WSL2: true,
		Value: func(Facts) (engine.Value, bool) { return engine.Int(2), true }}
	onWindows := Rule{ID: "test-windows", Engine: engine.Basalt, Key: key, Note: "FN-46",
		Value: func(Facts) (engine.Value, bool) { return engine.Int(8), true }}
	rules, err := NewRules(underWSL2, onWindows)
	if err != nil {
		t.Fatal(err)
	}
	wsl := profile(machine.VerdictSparkWSL2, 15<<30, share96)
	windows := spark(ram96, share96)
	tests := []struct {
		name    string
		profile *machine.Profile
		rule    string
		value   int64
	}{
		{"under WSL2", wsl, "test-wsl2", 2},
		{"on Windows", windows, "test-windows", 8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := rules.Propose(Input{Machine: tt.profile, Engine: engine.Basalt, Model: samplePack(), SizeBytes: 58 << 30, Schema: basaltSchema(1 << 20)})
			if len(got.Proposals) != 1 {
				t.Fatalf("proposals = %+v, want one", got.Proposals)
			}
			if p := got.Proposals[0]; p.Rule != tt.rule || p.Value != engine.Int(tt.value) {
				t.Errorf("proposal = %+v, want the rule %s with %d", p, tt.rule, tt.value)
			}
		})
	}
}

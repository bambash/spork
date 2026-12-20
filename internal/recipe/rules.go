package recipe

import (
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// builtinRules returns the rules of this version, in the order that the
// workbench lists their values. Each rule names the field note that proves
// its value. A rule whose value was not measured on the reference machine
// has Verified false. Two rules of one setting hold disjoint bands, so at
// most one of them gives a value.
func builtinRules() []Rule {
	return []Rule{
		{
			ID:       apitypes.ProposalRuleResidentBudget30,
			Engine:   engine.Basalt,
			Key:      "resident-budget-gib",
			Note:     "FN-46",
			Verified: true,
			Reason: "The driver page-locks only part of the RAM that Windows sees (FN-08). With 96 GB given to the GPU, " +
				"packs failed to load without a cap on the experts in RAM and with 12 or 16 GiB, and loaded with 8 GiB (FN-46).",
			Value: residentBudgetAt30,
		},
		{
			ID:       apitypes.ProposalRuleResidentBudget46,
			Engine:   engine.Basalt,
			Key:      "resident-budget-gib",
			Note:     "FN-46",
			Verified: true,
			Reason: "The driver page-locks only part of the RAM that Windows sees (FN-08). With 80 GB given to the GPU, " +
				"a pack larger than the share failed to load without a cap and with 20 GiB, and loaded with 16 GiB; " +
				"a pack that fits the share loaded without a cap (FN-46).",
			Value: residentBudgetAt46,
		},
	}
}

// The two splits of FN-46 and the RAM that Windows sees with each. A split
// leaves Windows 32 GiB (96 GB to the GPU) or 48 GiB (80 GB to the GPU),
// and the firmware keeps a part of it: Windows saw 30.49 GiB and 46.49 GiB
// on the reference machine. Each band runs from 3 GiB under the RAM that
// the split leaves up to that RAM. The driver locks a part of that RAM and
// not a fixed amount (FN-08), so a cap is proven only at the split it was
// measured with: every other split gets no proposal.
const (
	ram30Least = 29 << 30 // bytes
	ram30Most  = 32 << 30 // bytes
	ram46Least = 45 << 30 // bytes
	ram46Most  = 48 << 30 // bytes
)

// residentBudgetAt30 proposes 8 GiB for every Basalt pack at the 96 GB
// split. A pack that fits the share failed there without the cap too.
func residentBudgetAt30(f Facts) (engine.Value, bool) {
	if f.Format != engine.FormatBasaltPack || f.WindowsRAMBytes < ram30Least || f.WindowsRAMBytes > ram30Most {
		return engine.Value{}, false
	}
	return engine.Int(8), true
}

// residentBudgetAt46 proposes 16 GiB at the 80 GB split, only for a pack
// whose size on disk is larger than the GPU share. A pack that fits the
// share loaded there without a cap, so it gets nothing.
func residentBudgetAt46(f Facts) (engine.Value, bool) {
	if f.Format != engine.FormatBasaltPack || f.WindowsRAMBytes < ram46Least || f.WindowsRAMBytes > ram46Most {
		return engine.Value{}, false
	}
	if f.GPUShareBytes <= 0 || f.SizeBytes <= f.GPUShareBytes {
		return engine.Value{}, false
	}
	return engine.Int(16), true
}

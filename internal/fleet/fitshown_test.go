package fleet

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fit"
)

// shownLimit returns a limit with the given status and its sum.
func shownLimit(code fit.LimitCode, status fit.Status, sum, tightAbove int64, terms ...fit.Term) fit.Limit {
	return fit.Limit{Code: code, Status: status, SumBytes: sum, TightAboveBytes: tightAbove, CapacityKnown: true, CapacityBytes: 1 << 40, Terms: terms}
}

// knownTerm returns a known part of a sum.
func knownTerm(code fit.TermCode) fit.Term {
	return fit.Term{Code: code, Known: true}
}

func kindOf[T ~string](v *T) string {
	if v == nil {
		return "<nil>"
	}
	return string(*v)
}

// TestShownOf checks each rule of the page: the label, the limit, the reason and
// the next step. A nil value is "<nil>" in the table.
func TestShownOf(t *testing.T) {
	ctxs := []fit.ContextFit{
		{KType: "q8_0", VType: "q8_0", Tokens: 8192, Label: fit.LabelFits},
		{KType: "f16", VType: "f16", Tokens: 4096, Label: fit.LabelFits},
	}
	launchQ8 := fitLaunch{ContextTokens: 32768, ContextKnown: true, KType: "q8_0", VType: "q8_0"}
	kvLimit := shownLimit(fit.LimitGPUMemory, fit.StatusOver, 9<<30, 7<<30, knownTerm(fit.TermKVCache))
	// softCache is a growing cache of 6 GiB beside 3 GiB of weights: the limit is
	// tight by the cache alone.
	softCache := fit.Term{Code: fit.TermKVCache, Known: true, Soft: true, Bytes: 6 << 30}
	cacheLimit := fit.Limit{Code: fit.LimitGPUMemory, Status: fit.StatusTight, CapacityKnown: true, CapacityBytes: 8 << 30,
		TightAboveBytes: 7 << 30, SumBytes: 9 << 30, Terms: []fit.Term{{Code: fit.TermWeightsGPU, Known: true, Bytes: 3 << 30}, softCache}}
	// fullLimit has 8 GiB of weights, above the tight threshold without the cache.
	fullLimit := fit.Limit{Code: fit.LimitGPUMemory, Status: fit.StatusTight, CapacityKnown: true, CapacityBytes: 8 << 30,
		TightAboveBytes: 7 << 30, SumBytes: 14 << 30, Terms: []fit.Term{{Code: fit.TermWeightsGPU, Known: true, Bytes: 8 << 30}, softCache}}
	launchSoft := fitLaunch{ContextTokens: 32768, ContextKnown: true, softTokens: 20480}
	// commitLimit is a commit sum above its tight threshold, from the weights of a
	// pack larger than the share.
	commitLimit := fit.Limit{Code: fit.LimitCommit, Status: fit.StatusTight, CapacityKnown: true, CapacityBytes: 40,
		SumBytes: 30, TightAboveBytes: 20, Terms: []fit.Term{knownTerm(fit.TermCommitCharge)}}
	// commitCache is a commit sum that the soft cache alone puts above its tight
	// threshold: without the 6 GiB cache it is 16 GiB, below the 20 GiB threshold.
	commitCache := fit.Limit{Code: fit.LimitCommit, Status: fit.StatusTight, CapacityKnown: true, CapacityBytes: 40,
		SumBytes: 22, TightAboveBytes: 20, Terms: []fit.Term{knownTerm(fit.TermCommitCharge), softCache}}
	tests := []struct {
		name    string
		v       fit.Verdict
		ctxs    []fit.ContextFit
		eng     fit.Engine
		launch  fitLaunch
		limit   string
		reason  string
		step    string
		tokens  string
		context string
		// sys is the system of the machine. The zero value is Windows.
		sys fit.System
	}{
		{name: "fits shows the context only", v: fit.Verdict{Label: fit.LabelFits}, launch: launchQ8,
			limit: "<nil>", reason: "<nil>", step: "<nil>", tokens: "<nil>", context: "32768"},
		{name: "streams shows the slower step", v: fit.Verdict{Label: fit.LabelStreams}, launch: launchQ8,
			limit: "<nil>", reason: "<nil>", step: "expect_slower", tokens: "<nil>", context: "32768"},
		{name: "a refused gpu limit gives a smaller model", v: fit.Verdict{Label: fit.LabelWillNotFit, Binding: fit.LimitGPUMemory,
			Limits: []fit.Limit{shownLimit(fit.LimitGPUMemory, fit.StatusOver, 20, 10)}}, launch: launchQ8,
			limit: "gpu_memory", reason: "<nil>", step: "smaller_model", tokens: "<nil>", context: "32768"},
		{name: "weights larger than the GPU memory give the model step", v: fit.Verdict{Label: fit.LabelWillNotFit,
			Binding: fit.LimitGPUMemory, Reasons: []fit.Reason{fit.ReasonWeightsGPUOnly},
			Limits: []fit.Limit{shownLimit(fit.LimitGPUMemory, fit.StatusOver, 20, 10)}}, launch: launchQ8,
			limit: "gpu_memory", reason: "weights_gpu_only", step: "choose_model", tokens: "<nil>", context: "32768"},
		{name: "the same reason with another limit binding still names the GPU memory", v: fit.Verdict{Label: fit.LabelWillNotFit,
			Binding: fit.LimitWindowsRAM, Reasons: []fit.Reason{fit.ReasonWeightsGPUOnly},
			Limits: []fit.Limit{shownLimit(fit.LimitWindowsRAM, fit.StatusOver, 20, 10), shownLimit(fit.LimitGPUMemory, fit.StatusOver, 20, 10)}},
			ctxs: ctxs, launch: launchQ8,
			limit: "gpu_memory", reason: "weights_gpu_only", step: "choose_model", tokens: "<nil>", context: "32768"},
		{name: "a kv limit gives the largest shorter context of the same types", v: fit.Verdict{Label: fit.LabelWillNotFit,
			Binding: fit.LimitGPUMemory, Limits: []fit.Limit{kvLimit}}, ctxs: ctxs, launch: launchQ8,
			limit: "gpu_memory", reason: "<nil>", step: "shorter_context", tokens: "8192", context: "32768"},
		{name: "the assumed cache type is never matched", v: fit.Verdict{Label: fit.LabelWillNotFit,
			Binding: fit.LimitGPUMemory, Limits: []fit.Limit{kvLimit}}, ctxs: ctxs,
			launch: fitLaunch{ContextTokens: 32768, ContextKnown: true},
			limit:  "gpu_memory", reason: "<nil>", step: "smaller_model", tokens: "<nil>", context: "32768"},
		{name: "an unknown context gives no shorter context", v: fit.Verdict{Label: fit.LabelWillNotFit,
			Binding: fit.LimitGPUMemory, Limits: []fit.Limit{kvLimit}}, ctxs: ctxs,
			launch: fitLaunch{KType: "q8_0", VType: "q8_0"},
			limit:  "gpu_memory", reason: "<nil>", step: "smaller_model", tokens: "<nil>", context: "<nil>"},
		{name: "a commit limit below the share gives a larger page file", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitCommit, Limits: []fit.Limit{{Code: fit.LimitCommit, Status: fit.StatusTight, CapacityKnown: true,
				CapacityBytes: 40, SumBytes: 10, TightAboveBytes: 20, PageFileBelowShare: true, Terms: []fit.Term{knownTerm(fit.TermCommitCharge)}}}},
			launch: launchQ8, limit: "commit_limit", reason: "page_file_below_share", step: "larger_page_file", tokens: "<nil>", context: "32768"},
		{name: "a gpu limit tight by the reserve gives the default context", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitGPUMemory, Limits: []fit.Limit{{Code: fit.LimitGPUMemory, Status: fit.StatusTight, CapacityKnown: true,
				CapacityBytes: 40, SumBytes: 10, TightAboveBytes: 20, ReserveTight: true, Terms: []fit.Term{knownTerm(fit.TermWeightsGPU)}}}},
			launch: launchQ8, limit: "gpu_memory", reason: "kv_inside_reserve", step: "keep_default_context", tokens: "<nil>", context: "32768"},
		{name: "a tight rule with an unknown part is not a rule", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitCommit, Limits: []fit.Limit{{Code: fit.LimitCommit, Status: fit.StatusTight, CapacityKnown: true,
				CapacityBytes: 40, SumBytes: 10, TightAboveBytes: 20, PageFileBelowShare: true, Terms: []fit.Term{{Code: fit.TermCommitCharge}}}}},
			launch: launchQ8, limit: "commit_limit", reason: "<nil>", step: "larger_page_file", tokens: "<nil>", context: "32768"},
		{name: "an unmodeled setting with every limit passing gives its reason", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitDisk, Limits: []fit.Limit{shownLimit(fit.LimitDisk, fit.StatusPass, 1, 10)},
			Reasons: []fit.Reason{fit.ReasonSettingNotModeled}}, launch: launchQ8,
			limit: "<nil>", reason: "setting_not_modeled", step: "remove_setting", tokens: "<nil>", context: "32768"},
		{name: "input_invalid comes before the other reasons", v: fit.Verdict{Label: fit.LabelTight,
			Reasons: []fit.Reason{fit.ReasonSettingNotModeled, fit.ReasonInputInvalid}}, launch: launchQ8,
			limit: "<nil>", reason: "input_invalid", step: "check_settings", tokens: "<nil>", context: "32768"},
		{name: "a cache too small on llama.cpp keeps the default context", v: fit.Verdict{Label: fit.LabelTight,
			Reasons: []fit.Reason{fit.ReasonKVCacheTooSmall}}, eng: fit.EngineLlamaCpp, launch: launchQ8,
			limit: "<nil>", reason: "kv_cache_too_small", step: "keep_default_context", tokens: "<nil>", context: "32768"},
		{name: "a cache too small on vLLM asks for a larger cache", v: fit.Verdict{Label: fit.LabelTight,
			Reasons: []fit.Reason{fit.ReasonKVCacheTooSmall}}, eng: fit.EngineVLLM, launch: launchQ8,
			limit: "<nil>", reason: "kv_cache_too_small", step: "larger_kv_cache", tokens: "<nil>", context: "32768"},
		{name: "a limit tight by a growing cache alone gives the context where the cache fits", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitGPUMemory, Limits: []fit.Limit{cacheLimit}}, eng: fit.EngineBasalt, launch: launchSoft,
			limit: "gpu_memory", reason: "<nil>", step: "shorter_context", tokens: "20480", context: "32768"},
		{name: "a limit tight by a growing cache alone with no such context gives no step", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitGPUMemory, Limits: []fit.Limit{cacheLimit}}, eng: fit.EngineBasalt,
			launch: fitLaunch{ContextTokens: 32768, ContextKnown: true},
			limit:  "gpu_memory", reason: "<nil>", step: "<nil>", tokens: "<nil>", context: "32768"},
		{name: "a limit tight by its weights keeps the step of the limit", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitGPUMemory, Limits: []fit.Limit{fullLimit}}, eng: fit.EngineBasalt, launch: launchSoft,
			limit: "gpu_memory", reason: "<nil>", step: "smaller_model", tokens: "<nil>", context: "32768"},
		{name: "fits shows the longest conversation that fits when the whole context does not", v: fit.Verdict{Label: fit.LabelFits},
			launch: fitLaunch{ContextTokens: 1048576, ContextKnown: true, roomTokens: 20480},
			limit:  "<nil>", reason: "<nil>", step: "<nil>", tokens: "20480", context: "1048576"},
		{name: "fits shows no conversation length when the whole context fits", v: fit.Verdict{Label: fit.LabelFits},
			launch: fitLaunch{ContextTokens: 32768, ContextKnown: true, roomTokens: 0},
			limit:  "<nil>", reason: "<nil>", step: "<nil>", tokens: "<nil>", context: "32768"},
		{name: "streams shows the longest conversation that fits too", v: fit.Verdict{Label: fit.LabelStreams},
			launch: fitLaunch{ContextTokens: 1048576, ContextKnown: true, roomTokens: 20480},
			limit:  "<nil>", reason: "<nil>", step: "expect_slower", tokens: "20480", context: "1048576"},
		{name: "a tight label with no reason shows nothing", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitDisk, Limits: []fit.Limit{shownLimit(fit.LimitDisk, fit.StatusUnknown, 0, 0)}}, launch: launchQ8,
			limit: "<nil>", reason: "<nil>", step: "<nil>", tokens: "<nil>", context: "32768"},
		{name: "a tight pack larger than the memory has the reason and the slow step", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitGPUMemory, Reasons: []fit.Reason{fit.ReasonWeightsExceedMemory},
			Limits: []fit.Limit{shownLimit(fit.LimitGPUMemory, fit.StatusTight, 20, 10)}}, launch: launchQ8,
			limit: "<nil>", reason: "weights_exceed_memory", step: "expect_slow_replies", tokens: "<nil>", context: "32768"},
		{name: "invalid input comes before the reason of a pack larger than the memory", v: fit.Verdict{Label: fit.LabelTight,
			Reasons: []fit.Reason{fit.ReasonInputInvalid, fit.ReasonWeightsExceedMemory}}, launch: launchQ8,
			limit: "<nil>", reason: "input_invalid", step: "check_settings", tokens: "<nil>", context: "32768"},
		{name: "a refused pack larger than the memory keeps the limit step and no reason", v: fit.Verdict{Label: fit.LabelWillNotFit,
			Binding: fit.LimitGPUMemory, Reasons: []fit.Reason{fit.ReasonWeightsExceedMemory},
			Limits: []fit.Limit{shownLimit(fit.LimitGPUMemory, fit.StatusOver, 20, 10)}}, launch: launchQ8,
			limit: "gpu_memory", reason: "<nil>", step: "smaller_model", tokens: "<nil>", context: "32768"},
		{name: "a commit limit tight with streamed weights gives a smaller model", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitCommit, StreamedBytes: 1 << 30, Limits: []fit.Limit{commitLimit}}, eng: fit.EngineBasalt, launch: launchQ8,
			limit: "commit_limit", reason: "<nil>", step: "smaller_model", tokens: "<nil>", context: "32768"},
		{name: "the same on Linux gives the free RAM step", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitCommit, StreamedBytes: 1 << 30, Limits: []fit.Limit{commitLimit}}, eng: fit.EngineBasalt, launch: launchQ8,
			sys: fit.SystemLinux, limit: "commit_limit", reason: "<nil>", step: "free_ram", tokens: "<nil>", context: "32768"},
		{name: "a commit sum tight only by the soft cache of a streamed pack gives the smaller model", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitCommit, StreamedBytes: 1 << 30, Limits: []fit.Limit{commitCache}}, eng: fit.EngineBasalt, launch: launchQ8,
			limit: "commit_limit", reason: "<nil>", step: "smaller_model", tokens: "<nil>", context: "32768"},
		{name: "a commit sum tight only by the soft cache of a pack that does not stream keeps the shorter context", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitCommit, Limits: []fit.Limit{commitCache}}, eng: fit.EngineBasalt, launch: launchSoft,
			limit: "commit_limit", reason: "<nil>", step: "shorter_context", tokens: "20480", context: "32768"},
		{name: "a streamed pack with a page file below the share keeps the larger page file", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitCommit, StreamedBytes: 1 << 30, Limits: []fit.Limit{{Code: fit.LimitCommit, Status: fit.StatusTight, CapacityKnown: true, CapacityBytes: 40,
				SumBytes: 30, TightAboveBytes: 20, PageFileBelowShare: true, Terms: []fit.Term{knownTerm(fit.TermCommitCharge)}}}},
			eng: fit.EngineBasalt, launch: launchQ8,
			limit: "commit_limit", reason: "<nil>", step: "larger_page_file", tokens: "<nil>", context: "32768"},
		{name: "a commit limit tight with no streamed weights gives a larger page file", v: fit.Verdict{Label: fit.LabelTight,
			Binding: fit.LimitCommit, Limits: []fit.Limit{commitLimit}}, eng: fit.EngineBasalt, launch: launchQ8,
			limit: "commit_limit", reason: "<nil>", step: "larger_page_file", tokens: "<nil>", context: "32768"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shownOf(tt.v, tt.ctxs, tt.eng, tt.launch, tt.sys)
			checks := map[string][2]string{
				"limit":   {kindOf(got.Limit), tt.limit},
				"reason":  {kindOf(got.Reason), tt.reason},
				"step":    {kindOf(got.NextStep), tt.step},
				"tokens":  {numOf(got.Tokens), tt.tokens},
				"context": {numOf(got.ContextTokens), tt.context},
			}
			for field, pair := range checks {
				if pair[0] != pair[1] {
					t.Errorf("%s = %s, want %s", field, pair[0], pair[1])
				}
			}
		})
	}
}

// numOf returns the value of a number pointer, or "<nil>".
func numOf(p *int64) string {
	if p == nil {
		return "<nil>"
	}
	return strconv.FormatInt(*p, 10)
}

// TestShownOfStaysWithCodes checks that a shown result holds codes and numbers
// only, and that a fits verdict holds no step.
func TestShownOfStaysWithCodes(t *testing.T) {
	got := shownOf(fit.Verdict{Label: fit.LabelFits}, nil, fit.EngineBasalt, fitLaunch{}, fit.SystemWindows)
	want := apitypes.FitShown{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("shown = %+v, want an empty answer when the context is not known", got)
	}
}

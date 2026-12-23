package apitypes

import (
	"encoding/json"
	"testing"
)

// TestFitVerdictWireForm pins the JSON of a verdict. The numbers are invented.
// An unknown number is null, an empty list is [], and a negative margin is a
// negative number.
func TestFitVerdictWireForm(t *testing.T) {
	verdict := FitVerdict{
		Label:   FitLabelWillNotFit,
		Binding: ptr(FitLimitWindowsRAM),
		Limits: []FitLimit{
			{
				Code:            FitLimitGPUMemory,
				Status:          FitStatusUnknown,
				CapacityBytes:   nil,
				CapacitySource:  nil,
				TightAboveBytes: nil,
				SumBytes:        0,
				MarginBytes:     nil,
				Terms: []FitTerm{
					{Code: FitTermWeightsGPU, Bytes: nil, Source: FitSourceMeasured, FieldNote: ""},
				},
			},
			{
				Code:               FitLimitWindowsRAM,
				Status:             FitStatusOver,
				CapacityBytes:      ptr(int64(1000)),
				CapacitySource:     ptr(FitSourceMeasured),
				TightAboveBytes:    ptr(int64(900)),
				SumBytes:           1100,
				MarginBytes:        ptr(int64(-100)),
				PageFileBelowShare: false,
				Terms: []FitTerm{
					{Code: FitTermWeightsRAM, Bytes: ptr(int64(1000)), Source: FitSourceEngine, Refuses: false, FieldNote: "FN-46"},
					{Code: FitTermRAMFloor, Bytes: ptr(int64(100)), Source: FitSourceSetting, Refuses: true, FieldNote: ""},
				},
			},
			{
				Code:            FitLimitLockedRAM,
				Status:          FitStatusPass,
				CapacityBytes:   ptr(int64(500)),
				CapacitySource:  ptr(FitSourceEstimate),
				TightAboveBytes: ptr(int64(400)),
				SumBytes:        0,
				MarginBytes:     ptr(int64(500)),
				Terms:           []FitTerm{},
			},
		},
		StreamedBytes: 0,
		EnginePlan:    FitPlanNone,
		Reasons:       []FitReason{FitReasonReadingMissing},
		LargestContext: []FitContext{
			{KType: "int8", VType: "int8", Tokens: ptr(int64(4096)), Label: ptr(FitLabelTight), Reason: nil, BoundBy: ptr(FitLimitModelContext)},
			{KType: "fp16", VType: "fp16", Tokens: nil, Label: nil, Reason: ptr(FitReasonNoContextFits), BoundBy: ptr(FitLimitWindowsRAM)},
		},
	}
	want := `{"label":"will_not_fit","binding":"windows_ram",` +
		`"limits":[` +
		`{"code":"gpu_memory","status":"unknown","capacity_bytes":null,"capacity_source":null,"tight_above_bytes":null,"sum_bytes":0,"margin_bytes":null,"page_file_below_share":false,` +
		`"terms":[{"code":"weights_gpu","bytes":null,"source":"measured","refuses":false,"field_note":""}]},` +
		`{"code":"windows_ram","status":"over","capacity_bytes":1000,"capacity_source":"measured","tight_above_bytes":900,"sum_bytes":1100,"margin_bytes":-100,"page_file_below_share":false,` +
		`"terms":[{"code":"weights_ram","bytes":1000,"source":"engine","refuses":false,"field_note":"FN-46"},{"code":"ram_floor","bytes":100,"source":"setting","refuses":true,"field_note":""}]},` +
		`{"code":"locked_ram","status":"pass","capacity_bytes":500,"capacity_source":"estimate","tight_above_bytes":400,"sum_bytes":0,"margin_bytes":500,"page_file_below_share":false,"terms":[]}` +
		`],` +
		`"streamed_bytes":0,"engine_plan":"none","reasons":["reading_missing"],` +
		`"largest_context":[` +
		`{"k_type":"int8","v_type":"int8","tokens":4096,"label":"tight","reason":null,"bound_by":"model_context"},` +
		`{"k_type":"fp16","v_type":"fp16","tokens":null,"label":null,"reason":"no_context_fits","bound_by":"windows_ram"}` +
		`]}`
	got, err := json.Marshal(verdict)
	if err != nil {
		t.Fatalf("marshal the verdict: %v", err)
	}
	if string(got) != want {
		t.Errorf("the verdict JSON is\n%s\nwant\n%s", got, want)
	}
}

// TestFitNames pins every code string of the fit model. A client writes these
// words, so a change to one is a change of the API.
func TestFitNames(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"label fits", string(FitLabelFits), "fits"},
		{"label streams", string(FitLabelStreams), "streams_from_disk"},
		{"label tight", string(FitLabelTight), "tight"},
		{"label will not fit", string(FitLabelWillNotFit), "will_not_fit"},

		{"status pass", string(FitStatusPass), "pass"},
		{"status tight", string(FitStatusTight), "tight"},
		{"status over", string(FitStatusOver), "over"},
		{"status unknown", string(FitStatusUnknown), "unknown"},

		{"limit gpu memory", string(FitLimitGPUMemory), "gpu_memory"},
		{"limit windows RAM", string(FitLimitWindowsRAM), "windows_ram"},
		{"limit locked RAM", string(FitLimitLockedRAM), "locked_ram"},
		{"limit commit", string(FitLimitCommit), "commit_limit"},
		{"limit disk", string(FitLimitDisk), "disk"},
		{"limit model context", string(FitLimitModelContext), "model_context"},
		{"limit settings context", string(FitLimitSettingsContext), "settings_context"},

		{"source measured", string(FitSourceMeasured), "measured"},
		{"source engine", string(FitSourceEngine), "engine"},
		{"source setting", string(FitSourceSetting), "setting"},
		{"source estimate", string(FitSourceEstimate), "estimate"},

		{"term weights GPU", string(FitTermWeightsGPU), "weights_gpu"},
		{"term expert cache", string(FitTermExpertCache), "expert_cache"},
		{"term expert reserve", string(FitTermExpertReserve), "expert_cache_reserve"},
		{"term KV cache", string(FitTermKVCache), "kv_cache"},
		{"term GPU overhead", string(FitTermGPUOverhead), "gpu_overhead"},
		{"term RAM tier", string(FitTermRAMTier), "ram_tier"},
		{"term KV locked", string(FitTermKVLocked), "kv_locked"},
		{"term KV RAM", string(FitTermKVRAM), "kv_ram"},
		{"term weights RAM", string(FitTermWeightsRAM), "weights_ram"},
		{"term engine process", string(FitTermEngineProcess), "engine_process"},
		{"term RAM floor", string(FitTermRAMFloor), "ram_floor"},
		{"term commit charge", string(FitTermCommitCharge), "commit_charge"},
		{"term GPU allocations", string(FitTermGPUAllocations), "gpu_allocations"},
		{"term engine RAM", string(FitTermEngineRAM), "engine_ram"},
		{"term download", string(FitTermDownload), "download"},
		{"term engine cache", string(FitTermEngineCache), "engine_cache"},
		{"term KV cache shortfall", string(FitTermKVCacheShortfall), "kv_cache_shortfall"},

		{"reason RAM tier engine decides", string(FitReasonRAMTierEngineDecides), "ram_tier_engine_decides"},
		{"reason KV geometry unknown", string(FitReasonKVGeometryUnknown), "kv_geometry_unknown"},
		{"reason KV type unknown", string(FitReasonKVTypeUnknown), "kv_type_unknown"},
		{"reason coefficient missing", string(FitReasonCoefficientMissing), "coefficient_missing"},
		{"reason reading missing", string(FitReasonReadingMissing), "reading_missing"},
		{"reason split untested", string(FitReasonSplitUntested), "split_untested"},
		{"reason KV inside reserve", string(FitReasonKVInsideReserve), "kv_inside_reserve"},
		{"reason plan GPU busy", string(FitReasonPlanGPUBusy), "plan_gpu_busy"},
		{"reason input invalid", string(FitReasonInputInvalid), "input_invalid"},
		{"reason context unknown", string(FitReasonContextUnknown), "context_unknown"},
		{"reason expert share unknown", string(FitReasonExpertShareUnknown), "expert_share_unknown"},
		{"reason KV cache too small", string(FitReasonKVCacheTooSmall), "kv_cache_too_small"},
		{"reason no context fits", string(FitReasonNoContextFits), "no_context_fits"},
		{"reason limit ignores context", string(FitReasonLimitIgnoresContext), "limit_ignores_context"},
		{"reason page file below share", string(FitReasonPageFileBelowShare), "page_file_below_share"},
		{"reason weights GPU only", string(FitReasonWeightsGPUOnly), "weights_gpu_only"},
		{"reason weights exceed memory", string(FitReasonWeightsExceedMemory), "weights_exceed_memory"},
		{"next step choose model", string(FitNextStepChooseModel), "choose_model"},
		{"next step expect slow replies", string(FitNextStepExpectSlowReplies), "expect_slow_replies"},

		{"plan none", string(FitPlanNone), "none"},
		{"plan used", string(FitPlanUsed), "used"},
		{"plan ignored GPU busy", string(FitPlanIgnoredGPUBusy), "ignored_gpu_busy"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s is %q, want %q", tt.name, tt.got, tt.want)
		}
	}
}

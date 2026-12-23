package apitypes

// FitVerdict is the answer of the fit model for one load: whether the model
// fits, which limit binds, and the arithmetic behind each limit. A client
// shows the words of a code and the numbers of the trail. It writes no
// number that the trail does not hold.
type FitVerdict struct {
	// Label is the verdict: one of the FitLabel constants.
	Label FitLabel `json:"label"`
	// Binding is the limit with the worst status. It is null when no limit
	// was evaluated, because the engine has no coefficients.
	Binding *FitLimitCode `json:"binding" tstype:"FitLimitCode | null,required"`
	// Limits holds the limits that apply, in the order gpu_memory, windows_ram,
	// locked_ram, commit_limit and disk. Windows has all five. Linux leaves out
	// locked_ram when nothing is locked, and commit_limit when it is not enforced.
	// It is never null.
	Limits []FitLimit `json:"limits"`
	// StreamedBytes is the part of the weights that the SSD serves while the
	// model runs, in bytes. It is 0 when no part streams.
	StreamedBytes int64 `json:"streamed_bytes"`
	// EnginePlan says whether the engine's own plan changed the verdict.
	EnginePlan FitPlanUse `json:"engine_plan"`
	// Reasons lists the facts that limit the verdict, once each. It is never
	// null. A client shows the reason and the next step for each one.
	Reasons []FitReason `json:"reasons"`
	// LargestContext holds one entry for each cache type of the engine. It is
	// never null.
	LargestContext []FitContext `json:"largest_context"`
}

// FitLimit is the result of one limit of a load.
type FitLimit struct {
	// Code names the limit: one of the FitLimitCode constants.
	Code FitLimitCode `json:"code"`
	// Status is pass, tight, over or unknown.
	Status FitStatus `json:"status"`
	// CapacityBytes is the capacity, in bytes. It is null when the capacity is
	// not known. For locked_ram it is the smallest whole number of bytes that
	// reaches the capacity, so a sum at this value is over.
	CapacityBytes *int64 `json:"capacity_bytes" tstype:"number | null,required"`
	// CapacitySource says where the capacity comes from. It is null when the
	// capacity is not known.
	CapacitySource *FitSource `json:"capacity_source" tstype:"FitSource | null,required"`
	// TightAboveBytes is the sum above which the status is tight, in bytes. It
	// is null when the capacity is not known. For locked_ram it is the largest
	// whole number of bytes that passes.
	TightAboveBytes *int64 `json:"tight_above_bytes" tstype:"number | null,required"`
	// SumBytes is the sum of the known terms, in bytes. It saturates at the
	// largest int64, and a saturated sum is over.
	SumBytes int64 `json:"sum_bytes"`
	// MarginBytes is the capacity less the sum, in bytes. It is negative when
	// the sum is over the capacity. It is null when the capacity is not known.
	MarginBytes *int64 `json:"margin_bytes" tstype:"number | null,required"`
	// PageFileBelowShare says the status was made at least tight because the
	// page file, the commit limit less the Windows RAM, is smaller than the
	// GPU share. It is true only for commit_limit.
	PageFileBelowShare bool `json:"page_file_below_share"`
	// Terms are the parts of the sum, in the order that the fit model lists
	// them. It is never null.
	Terms []FitTerm `json:"terms"`
}

// FitTerm is one part of the sum of a limit.
type FitTerm struct {
	// Code names the part: one of the FitTermCode constants.
	Code FitTermCode `json:"code"`
	// Bytes is the size of the part, in bytes. It is null when the part is
	// unknown. A known part of 0 bytes is 0, not null.
	Bytes *int64 `json:"bytes" tstype:"number | null,required"`
	// Source says where the size comes from.
	Source FitSource `json:"source"`
	// Refuses says the engine refuses the load when this known part is in the
	// sum, so the limit is over whatever the sum is.
	Refuses bool `json:"refuses"`
	// FieldNote is the ID of the field note that backs the size, such as
	// "FN-46". It is "" when no field note backs it.
	FieldNote string `json:"field_note"`
}

// FitContext is the largest context that fits for one cache type of the
// engine. Its answer and its no-answer form have different fields filled.
type FitContext struct {
	// KType and VType name the cache types of the keys and the values.
	KType string `json:"k_type"`
	VType string `json:"v_type"`
	// Tokens is the largest context that is not will_not_fit. It is a multiple
	// of 256. It is null when there is no answer, and never 0 for an answer.
	Tokens *int64 `json:"tokens" tstype:"number | null,required"`
	// Label is the label at Tokens. It is null when there is no answer.
	Label *FitLabel `json:"label" tstype:"FitLabel | null,required"`
	// Reason says why there is no answer. It is null when Tokens is an answer.
	Reason *FitReason `json:"reason" tstype:"FitReason | null,required"`
	// BoundBy is the limit that binds one step above Tokens, or the context
	// that stopped the search: model_context or settings_context. It is null
	// when the search did not say.
	BoundBy *FitLimitCode `json:"bound_by" tstype:"FitLimitCode | null,required"`
}

// FitLabel is the verdict of a load. The labels run from the best to the
// worst.
type FitLabel string

// The labels of FitVerdict.Label.
const (
	// FitLabelFits: every limit passes and no part streams from the SSD.
	FitLabelFits FitLabel = "fits"
	// FitLabelStreams: every limit passes, and a part of the weights streams
	// from the SSD while the model runs. The model is slower, not refused.
	FitLabelStreams FitLabel = "streams_from_disk"
	// FitLabelTight: a limit is tight or unknown, and none is over. The load
	// may fail.
	FitLabelTight FitLabel = "tight"
	// FitLabelWillNotFit: a limit is over. The load fails.
	FitLabelWillNotFit FitLabel = "will_not_fit"
)

// FitStatus is the result of one limit.
type FitStatus string

// The statuses of FitLimit.Status.
const (
	// FitStatusPass: the sum is below the tight threshold.
	FitStatusPass FitStatus = "pass"
	// FitStatusTight: the sum is between the tight threshold and the capacity.
	FitStatusTight FitStatus = "tight"
	// FitStatusOver: the sum is above the capacity, or a known part refuses the load.
	FitStatusOver FitStatus = "over"
	// FitStatusUnknown: a part of the sum or the capacity is not known.
	FitStatusUnknown FitStatus = "unknown"
)

// FitLimitCode names a limit, or the context that stopped a search.
type FitLimitCode string

// The codes of FitLimit.Code, FitVerdict.Binding and FitContext.BoundBy.
const (
	// FitLimitGPUMemory is the memory of the GPU.
	FitLimitGPUMemory FitLimitCode = "gpu_memory"
	// FitLimitWindowsRAM is the RAM that Windows can give out at once.
	FitLimitWindowsRAM FitLimitCode = "windows_ram"
	// FitLimitLockedRAM is the page-locked RAM that the driver allows.
	FitLimitLockedRAM FitLimitCode = "locked_ram"
	// FitLimitCommit is the commit limit of Windows.
	FitLimitCommit FitLimitCode = "commit_limit"
	// FitLimitDisk is the free space of the disk that holds the models.
	FitLimitDisk FitLimitCode = "disk"
	// FitLimitModelContext says a context search stopped at the context that
	// the model states. It is a value of FitContext.BoundBy only.
	FitLimitModelContext FitLimitCode = "model_context"
	// FitLimitSettingsContext says a context search stopped at the context of
	// the launch settings, because the model states none. It is a value of
	// FitContext.BoundBy only.
	FitLimitSettingsContext FitLimitCode = "settings_context"
)

// FitSource says where a number comes from.
type FitSource string

// The sources of a number.
const (
	// FitSourceMeasured: the value was read from this machine or from the model files.
	FitSourceMeasured FitSource = "measured"
	// FitSourceEngine: the value is a rule of the engine, or its documented default.
	FitSourceEngine FitSource = "engine"
	// FitSourceSetting: the value is set by the launch settings.
	FitSourceSetting FitSource = "setting"
	// FitSourceEstimate: the value is a coefficient that no measurement backs yet.
	FitSourceEstimate FitSource = "estimate"
)

// FitTermCode names a part of a sum.
type FitTermCode string

// The codes of FitTerm.Code.
const (
	// FitTermWeightsGPU is the part of the weights that the GPU holds.
	FitTermWeightsGPU FitTermCode = "weights_gpu"
	// FitTermExpertCache is the expert cache that the GPU holds, with cpu-moe.
	FitTermExpertCache FitTermCode = "expert_cache"
	// FitTermExpertReserve is the reserve that the engine keeps for the experts.
	FitTermExpertReserve FitTermCode = "expert_cache_reserve"
	// FitTermKVCache is the key and value cache that the GPU holds.
	FitTermKVCache FitTermCode = "kv_cache"
	// FitTermGPUOverhead is the memory of the GPU that the engine uses besides the weights and the cache.
	FitTermGPUOverhead FitTermCode = "gpu_overhead"
	// FitTermRAMTier is the RAM tier of the engine, the part of the weights that it keeps in RAM.
	FitTermRAMTier FitTermCode = "ram_tier"
	// FitTermKVLocked is the part of the cache that lives in page-locked RAM.
	FitTermKVLocked FitTermCode = "kv_locked"
	// FitTermKVRAM is the part of the cache that lives in RAM.
	FitTermKVRAM FitTermCode = "kv_ram"
	// FitTermWeightsRAM is the part of the weights that lives in RAM.
	FitTermWeightsRAM FitTermCode = "weights_ram"
	// FitTermEngineProcess is the RAM of the engine process.
	FitTermEngineProcess FitTermCode = "engine_process"
	// FitTermRAMFloor is the RAM that the launch settings keep free.
	FitTermRAMFloor FitTermCode = "ram_floor"
	// FitTermCommitCharge is the memory that Windows has committed now.
	FitTermCommitCharge FitTermCode = "commit_charge"
	// FitTermGPUAllocations is the GPU memory that the engine allocates in total.
	FitTermGPUAllocations FitTermCode = "gpu_allocations"
	// FitTermEngineRAM is the RAM that the engine uses.
	FitTermEngineRAM FitTermCode = "engine_ram"
	// FitTermDownload is the size of the model files that a download needs on disk.
	FitTermDownload FitTermCode = "download"
	// FitTermEngineCache is the disk space that the engine keeps for its cache.
	FitTermEngineCache FitTermCode = "engine_cache"
	// FitTermKVCacheShortfall is the part of a fixed vLLM cache that the model length needs beyond it.
	FitTermKVCacheShortfall FitTermCode = "kv_cache_shortfall"
)

// FitReason names a fact that limits a verdict or a context. A client shows
// the words of the reason and the next step, and no number that the reason
// does not back.
type FitReason string

// The codes of FitVerdict.Reasons and FitContext.Reason.
const (
	// FitReasonRAMTierEngineDecides: Basalt sizes its RAM tier itself, and no
	// cap or plan gives the tier.
	FitReasonRAMTierEngineDecides FitReason = "ram_tier_engine_decides"
	// FitReasonKVGeometryUnknown: the model's metadata does not give the cache shape.
	FitReasonKVGeometryUnknown FitReason = "kv_geometry_unknown"
	// FitReasonKVTypeUnknown: no cache type is set, and the engine has no default.
	FitReasonKVTypeUnknown FitReason = "kv_type_unknown"
	// FitReasonCoefficientMissing: the table of coefficients lacks the entry.
	FitReasonCoefficientMissing FitReason = "coefficient_missing"
	// FitReasonReadingMissing: a value of the machine was not read.
	FitReasonReadingMissing FitReason = "reading_missing"
	// FitReasonSplitUntested: the Windows RAM is outside the measured splits.
	FitReasonSplitUntested FitReason = "split_untested"
	// FitReasonKVInsideReserve: the cache of the expert mode lies in the measured reserve.
	FitReasonKVInsideReserve FitReason = "kv_inside_reserve"
	// FitReasonPlanGPUBusy: the engine's plan was given, but the GPU was not free,
	// so the plan was not used.
	FitReasonPlanGPUBusy FitReason = "plan_gpu_busy"
	// FitReasonInputInvalid: a value was negative, and the fit model read it as unset.
	FitReasonInputInvalid FitReason = "input_invalid"
	// FitReasonContextUnknown: no context length is known.
	FitReasonContextUnknown FitReason = "context_unknown"
	// FitReasonExpertShareUnknown: cpu-moe is set without an expert cache size, so
	// the share of the expert weights is not known.
	FitReasonExpertShareUnknown FitReason = "expert_share_unknown"
	// FitReasonKVCacheTooSmall: the fixed KV cache of vLLM is smaller than the
	// cache that the model length needs.
	FitReasonKVCacheTooSmall FitReason = "kv_cache_too_small"
	// FitReasonNoContextFits: even the smallest context is will_not_fit, and the
	// binding limit depends on the context.
	FitReasonNoContextFits FitReason = "no_context_fits"
	// FitReasonLimitIgnoresContext: even the smallest context is will_not_fit, and
	// the binding limit does not depend on the context.
	FitReasonLimitIgnoresContext FitReason = "limit_ignores_context"
	// FitReasonPageFileBelowShare: the page file is smaller than the GPU share.
	// The arithmetic of one load cannot show every failure of that kind.
	FitReasonPageFileBelowShare FitReason = "page_file_below_share"
	// FitReasonSettingNotModeled: a launch setting holds memory that the fit
	// model does not count, so the label is at most tight.
	FitReasonSettingNotModeled FitReason = "setting_not_modeled"
	// FitReasonWeightsGPUOnly: the weights that the engine keeps in the GPU
	// memory are larger than it.
	FitReasonWeightsGPUOnly FitReason = "weights_gpu_only"
	// FitReasonWeightsExceedMemory: the model is larger than the GPU memory and
	// the available RAM together, so the engine can read a part of it from the
	// disk while it replies.
	FitReasonWeightsExceedMemory FitReason = "weights_exceed_memory"
)

// FitPlanUse says whether the engine's own plan changed a verdict.
type FitPlanUse string

// The values of FitVerdict.EnginePlan.
const (
	// FitPlanNone: the engine gave no plan, or the plan was not needed.
	FitPlanNone FitPlanUse = "none"
	// FitPlanUsed: the engine's plan replaced an estimate of the verdict.
	FitPlanUsed FitPlanUse = "used"
	// FitPlanIgnoredGPUBusy: the engine gave a plan, but the GPU was busy, so
	// the plan was ignored.
	FitPlanIgnoredGPUBusy FitPlanUse = "ignored_gpu_busy"
)

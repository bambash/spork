package fit

// Engine names an inference engine. The values are the engine names of Spork.
type Engine string

// The engines that the fit model knows.
const (
	EngineBasalt   Engine = "basalt"
	EngineLlamaCpp Engine = "llamacpp"
	EngineVLLM     Engine = "vllm"
)

// Input is what Evaluate needs about one load: the engine, the model, the
// launch settings, one sample of the machine and, when the engine planned the
// load, the plan.
type Input struct {
	Engine   Engine
	Model    Model
	Settings Settings
	Machine  Machine
	// Plan is the engine's own plan of the load, or nil when there is none.
	Plan *EnginePlan
	// CacheReads are the measured sizes of the cache of this model. Only the
	// search for the conversation that fits reads them, never a label (D1749).
	CacheReads []CacheRead
}

// CacheRead is one measured size of a conversation cache.
type CacheRead struct {
	// Tokens is the length of the conversation.
	Tokens int64
	// Slots is the number of slots of the load.
	Slots int64
	// Bytes is the rise of the GPU memory of the engine over the load.
	Bytes int64
}

// Model holds the facts of a model that the fit model uses.
type Model struct {
	// Format names the file format: "basalt_pack", "gguf" or "safetensors", the
	// values of the engine's model formats. The fit model does not branch on it.
	Format string
	// SizeBytes is the size of the weights on disk. A value that is not
	// positive makes the size unknown.
	SizeBytes int64
	// OnDisk says whether the files are in the models folder already.
	OnDisk bool
	// Quant names the quantization, such as "IQ1_M".
	Quant string
	// ContextTokens is the context length that the model states. 0 is unknown.
	ContextTokens int64
	Geometry      Geometry
	// GPUOnlyBytes is the least size of the weights that the engine always
	// keeps in the GPU memory. 0 is unknown.
	GPUOnlyBytes int64
	// LoadBytes is the size of the weights that the engine loads, when it is
	// smaller than SizeBytes. It is used only on a machine whose GPU shares its
	// memory (D1294-2). 0 is unknown, and the fit then uses SizeBytes.
	LoadBytes int64
}

// Geometry holds the cache shape of a model. A field that is 0 is unknown.
type Geometry struct {
	// Layers is the number of transformer layers.
	Layers int64
	// KVLayers is the number of layers that keep a cache. It is Layers, or
	// Layers divided by the full attention interval of a hybrid model.
	KVLayers int64
	// KVHeads is the number of key and value heads.
	KVHeads int64
	// KeyDim and ValueDim are the head sizes of the keys and the values.
	KeyDim   int64
	ValueDim int64
	// LatentDim is the MLA rank plus the rope size. It is 0 when the model
	// does not use MLA.
	LatentDim int64
}

// Settings holds the launch settings that change the memory of a load. A nil
// pointer, a zero value or an empty name means the setting is not set. The
// engine's default then applies.
type Settings struct {
	// ContextTokens is the context length of the launch. For Basalt it is
	// max-context. For llama.cpp it is ctx-size. For vLLM it is
	// max-model-len.
	ContextTokens int64
	// KType and VType name the cache types of the keys and the values.
	KType string
	VType string
	// MaxRunning is Basalt's max-running. It multiplies the context.
	MaxRunning int64

	// ResidentBudgetBytes is Basalt's resident-budget-gib, in bytes.
	ResidentBudgetBytes *int64
	// VRAMReserveBytes is Basalt's vram-reserve-mib, in bytes.
	VRAMReserveBytes *int64
	// RAMReserveBytes is Basalt's ram-reserve-mib, in bytes.
	RAMReserveBytes *int64
	// KVResidentTokens is the count of cache cells that stay on the GPU.
	// The cells above it live in page-locked RAM.
	KVResidentTokens int64
	// KVGrows says that Basalt's cache pool grows with the conversations:
	// kv-pool is unset or on. The load then holds less than the cache of the
	// whole context.
	KVGrows bool

	// GPULayers is llama.cpp's n-gpu-layers.
	GPULayers *int
	// CPUMoE is llama.cpp's cpu-moe.
	CPUMoE bool
	// ExpertCacheBytes is llama.cpp's expert cache, in bytes. It applies with
	// CPUMoE.
	ExpertCacheBytes *int64
	// MMap is llama.cpp's load-mode mmap. The default is true.
	MMap *bool
	// KVOffload is llama.cpp's kv-offload. The default is true.
	KVOffload *bool

	// GPUMemoryUtilization is vLLM's gpu-memory-utilization, from 0 to 1.
	// A value outside that range is not set.
	GPUMemoryUtilization float64
	// KVCacheBytes is vLLM's kv-cache-memory-bytes. It fixes the cache.
	KVCacheBytes *int64

	// Unmodeled lists the launch settings that hold memory the fit model does
	// not count. A non-empty list adds ReasonSettingNotModeled, and a label of
	// fits or streams_from_disk becomes tight. No sum changes.
	Unmodeled []string
	// DrafterChanged says that a setting turns Basalt's drafter off or picks
	// another one, so Model.GPUOnlyBytes does not apply.
	DrafterChanged bool
}

// System names the system whose memory rules a machine follows.
type System string

// The systems. The zero value is Windows.
const (
	SystemWindows System = ""
	SystemLinux   System = "linux"
)

// Machine holds one sample of the machine. A value that is 0 or nil was not
// read.
type Machine struct {
	// GPUShareBytes is the memory that the GPU takes from the machine.
	GPUShareBytes int64
	// WindowsRAMBytes is the physical memory that Windows sees.
	WindowsRAMBytes int64
	// AvailableRAMBytes is the memory that Windows can give out at once.
	AvailableRAMBytes *int64
	// CommitChargeBytes is the memory that is committed now.
	CommitChargeBytes *int64
	// CommitLimitBytes is the most that can be committed.
	CommitLimitBytes *int64
	// DiskFreeBytes is the free space of the disk that holds the models.
	DiskFreeBytes *int64
	// System says which memory rules apply. On Linux a nil commit limit means
	// that the system enforces none.
	System System
	// DedicatedGPU says that the GPU has memory of its own. False also means
	// not known.
	DedicatedGPU bool
	// SharedGPU says that the GPU shares its memory with the CPU. False also
	// means not known.
	SharedGPU bool
}

// EnginePlan is the memory plan that an engine gives for a load. It is used
// only when the GPU is free, because the engine opens the GPU to make it.
type EnginePlan struct {
	// GPUFree says the GPU is free, so the plan may be made and used.
	GPUFree bool
	// Each field replaces the estimate of one term. A nil field keeps the
	// estimate.
	WeightsGPUBytes  *int64
	KVCacheBytes     *int64
	GPUOverheadBytes *int64
	RAMTierBytes     *int64
	LockedBytes      *int64
}

// Label is the verdict of a load.
type Label string

// The four labels, from the best to the worst.
const (
	LabelFits       Label = "fits"
	LabelStreams    Label = "streams_from_disk"
	LabelTight      Label = "tight"
	LabelWillNotFit Label = "will_not_fit"
)

// Status is the result of one limit.
type Status string

// The four statuses of a limit.
const (
	StatusPass    Status = "pass"
	StatusTight   Status = "tight"
	StatusOver    Status = "over"
	StatusUnknown Status = "unknown"
)

// LimitCode names a limit.
type LimitCode string

// The limits, and the model context that stops a context search.
const (
	LimitGPUMemory  LimitCode = "gpu_memory"
	LimitWindowsRAM LimitCode = "windows_ram"
	LimitLockedRAM  LimitCode = "locked_ram"
	LimitCommit     LimitCode = "commit_limit"
	LimitDisk       LimitCode = "disk"
	// LimitModelContext says a context search stopped at the context that
	// the model states, and not at a limit.
	LimitModelContext LimitCode = "model_context"
	// LimitSettingsContext says a context search stopped at the context of the
	// settings, because the model states none.
	LimitSettingsContext LimitCode = "settings_context"
)

// Source says where a number comes from.
type Source string

// The sources of a number.
const (
	// SourceMeasured is a value read from this machine or from the model files.
	SourceMeasured Source = "measured"
	// SourceEngine is a rule of the engine, or its documented default.
	SourceEngine Source = "engine"
	// SourceSetting is a value that the launch settings set.
	SourceSetting Source = "setting"
	// SourceEstimate is a coefficient that no measurement backs yet.
	SourceEstimate Source = "estimate"
)

// TermCode names a part of a sum.
type TermCode string

// The terms of the limits.
const (
	TermWeightsGPU       TermCode = "weights_gpu"
	TermExpertCache      TermCode = "expert_cache"
	TermExpertReserve    TermCode = "expert_cache_reserve"
	TermKVCache          TermCode = "kv_cache"
	TermGPUOverhead      TermCode = "gpu_overhead"
	TermRAMTier          TermCode = "ram_tier"
	TermKVLocked         TermCode = "kv_locked"
	TermKVRAM            TermCode = "kv_ram"
	TermWeightsRAM       TermCode = "weights_ram"
	TermEngineProcess    TermCode = "engine_process"
	TermRAMFloor         TermCode = "ram_floor"
	TermCommitCharge     TermCode = "commit_charge"
	TermGPUAllocations   TermCode = "gpu_allocations"
	TermEngineRAM        TermCode = "engine_ram"
	TermDownload         TermCode = "download"
	TermEngineCache      TermCode = "engine_cache"
	TermKVCacheShortfall TermCode = "kv_cache_shortfall"
)

// Reason names a fact that limits a verdict. A caller shows the reason and
// the next step, and never a number that the reason does not back.
type Reason string

// The reasons.
const (
	// ReasonRAMTierEngineDecides: Basalt sizes its RAM tier itself, and no
	// cap or plan gives the tier.
	ReasonRAMTierEngineDecides Reason = "ram_tier_engine_decides"
	// ReasonKVGeometryUnknown: the model's metadata does not give the cache shape.
	ReasonKVGeometryUnknown Reason = "kv_geometry_unknown"
	// ReasonKVTypeUnknown: no cache type is set and the engine has no default.
	ReasonKVTypeUnknown Reason = "kv_type_unknown"
	// ReasonCoefficientMissing: a table of the coefficients lacks the entry.
	ReasonCoefficientMissing Reason = "coefficient_missing"
	// ReasonReadingMissing: a value of the machine was not read.
	ReasonReadingMissing Reason = "reading_missing"
	// ReasonSplitUntested: the Windows RAM is outside the measured splits.
	ReasonSplitUntested Reason = "split_untested"
	// ReasonKVInsideReserve: the expert-cache mode of llama.cpp. The cache lies in
	// the measured reserve, which FN-51 gives no context for.
	ReasonKVInsideReserve Reason = "kv_inside_reserve"
	// ReasonPlanGPUBusy: the engine's plan was given, but the GPU was not free.
	ReasonPlanGPUBusy Reason = "plan_gpu_busy"
	// ReasonInputInvalid: a value was negative, and the fit model read it as unset.
	ReasonInputInvalid Reason = "input_invalid"
	// ReasonContextUnknown: no context length is known.
	ReasonContextUnknown Reason = "context_unknown"
	// ReasonExpertShareUnknown: cpu-moe is set without an expert cache size, so
	// the expert weights stay in RAM and their share is not known.
	ReasonExpertShareUnknown Reason = "expert_share_unknown"
	// ReasonKVCacheTooSmall: the room for the cache is smaller than the cache. That
	// is the fixed KV cache of vLLM, or the expert-cache reserve of llama.cpp.
	ReasonKVCacheTooSmall Reason = "kv_cache_too_small"
	// ReasonNoContextFits: even the smallest context is will_not_fit, and the
	// binding limit depends on the context.
	ReasonNoContextFits Reason = "no_context_fits"
	// ReasonLimitIgnoresContext: even the smallest context is will_not_fit, and
	// the binding limit does not depend on the context.
	ReasonLimitIgnoresContext Reason = "limit_ignores_context"
	// ReasonPageFileBelowShare: the page file, the commit limit less the Windows
	// RAM, is smaller than the GPU share. FN-07 records loads that fail with free
	// GPU memory in that case, and the arithmetic of one load cannot show it.
	ReasonPageFileBelowShare Reason = "page_file_below_share"
	// ReasonSettingNotModeled: a launch setting holds memory that the fit model
	// does not count, so the label is at most tight.
	ReasonSettingNotModeled Reason = "setting_not_modeled"
	// ReasonWeightsGPUOnly: the weights that Basalt keeps in the GPU memory are
	// larger than the whole GPU memory, so the load fails at any context (D1459).
	ReasonWeightsGPUOnly Reason = "weights_gpu_only"
	// ReasonWeightsExceedMemory: on a GPU with memory of its own, the pack is
	// larger than the GPU memory and the available RAM together, so Basalt can
	// read a part of its weights from the disk while it replies (D1517-3).
	ReasonWeightsExceedMemory Reason = "weights_exceed_memory"
)

// PlanUse says whether the engine's plan changed the verdict.
type PlanUse string

// The plan uses.
const (
	PlanNone           PlanUse = "none"
	PlanUsed           PlanUse = "used"
	PlanIgnoredGPUBusy PlanUse = "ignored_gpu_busy"
)

// Verdict is the answer for one load.
type Verdict struct {
	Label Label
	// Binding is the limit with the worst status. It is "" when no limit
	// was evaluated, because the engine has no coefficients.
	Binding LimitCode
	// Limits holds the limits that apply, in the order gpu_memory, windows_ram,
	// locked_ram, commit_limit and disk. Windows has all five. Linux leaves out
	// locked_ram when nothing is locked, and commit_limit when it is not enforced.
	Limits []Limit
	// StreamedBytes is the part of the weights that is read from the SSD while
	// the model runs. It is 0 when no part streams.
	StreamedBytes int64
	Plan          PlanUse
	Reasons       []Reason
}

// Limit is the result of one limit.
type Limit struct {
	Code   LimitCode
	Status Status
	// CapacityBytes is the capacity. It is 0 when CapacityKnown is false.
	// For locked_ram it is the smallest whole number of bytes that reaches
	// the capacity, so a sum at this value is over.
	CapacityBytes  int64
	CapacityKnown  bool
	CapacitySource Source
	// TightAboveBytes is the threshold above which the status is tight. For
	// locked_ram it is the largest whole number of bytes that passes.
	TightAboveBytes int64
	// SumBytes is the sum of the known terms.
	SumBytes int64
	Terms    []Term
	// PageFileBelowShare says the commit limit was made at least tight because
	// the page file is smaller than the GPU share (ReasonPageFileBelowShare).
	PageFileBelowShare bool
	// ReserveTight says the GPU limit is at least tight by the expert-cache rule
	// (ReasonKVInsideReserve).
	ReserveTight bool
}

// ContextFit is the largest context that fits for one cache type.
type ContextFit struct {
	KType string
	VType string
	// Tokens is the largest context whose label is not will_not_fit. It is a
	// multiple of 256, and 0 when no context is answered.
	Tokens int64
	// Label is the label at Tokens.
	Label Label
	// Reason is "" when Tokens is an answer. Otherwise it says why there is no
	// answer: ReasonNoContextFits or ReasonLimitIgnoresContext when even the
	// smallest context is will_not_fit, or the reason of the geometry, the
	// expert cache, or the missing context.
	Reason Reason
	// BoundBy is the limit that binds one step above Tokens, or the context
	// that stopped the search: LimitModelContext or LimitSettingsContext.
	BoundBy LimitCode
}

// Evaluate returns the verdict of one load. It never fails and never panics:
// a value that is missing, negative or huge makes a term unknown or saturates
// a sum, and the verdict says so.
func Evaluate(in Input, c Coefficients) Verdict {
	return evaluate(in, c, false)
}

// evaluate is Evaluate. With wholeCache, a cache that grows with the
// conversations counts at its full size on every machine.
func evaluate(in Input, c Coefficients, wholeCache bool) Verdict {
	st := newState(in, c)
	st.wholeCache = wholeCache
	if !st.engineOK {
		return st.missingEngine()
	}
	p := st.place()
	limits := st.limits(p)
	label := labelOf(limits, p.streamed)
	if len(st.s.Unmodeled) > 0 && (label == LabelFits || label == LabelStreams) {
		label = LabelTight
	}
	v := Verdict{
		Limits:        limits,
		StreamedBytes: p.streamed,
		Plan:          st.planUse,
		Reasons:       st.reasons.list(),
		Label:         label,
		Binding:       bindingOf(limits),
	}
	return v
}

// labelOf applies the rules of the labels. A tight load can fail, and a
// streaming load is only slower, so tight comes first.
func labelOf(limits []Limit, streamed int64) Label {
	var over, tight bool
	for _, l := range limits {
		switch l.Status {
		case StatusOver:
			over = true
		case StatusTight, StatusUnknown:
			tight = true
		}
	}
	switch {
	case over:
		return LabelWillNotFit
	case tight:
		return LabelTight
	case streamed > 0:
		return LabelStreams
	}
	return LabelFits
}

// tieOrder returns the order of limits that tie on margin. Most failures on the
// reference machine are RAM failures, so RAM comes first.
func tieOrder() []LimitCode {
	return []LimitCode{LimitLockedRAM, LimitWindowsRAM, LimitCommit, LimitGPUMemory, LimitDisk}
}

// statusRank orders statuses from the worst (0) to the best.
func statusRank(s Status) int {
	switch s {
	case StatusOver:
		return 0
	case StatusTight:
		return 1
	case StatusUnknown:
		return 2
	}
	return 3
}

// bindingOf returns the limit with the worst status. Ties go to the smallest
// margin relative to the capacity. A tie between unknown limits has no
// margin, so it goes to the order of tieOrder.
func bindingOf(limits []Limit) LimitCode {
	byCode := make(map[LimitCode]Limit, len(limits))
	for _, l := range limits {
		byCode[l.Code] = l
	}
	var best *Limit
	for _, code := range tieOrder() {
		l, ok := byCode[code]
		if !ok {
			continue
		}
		if best == nil {
			best = &l
			continue
		}
		rl, rb := statusRank(l.Status), statusRank(best.Status)
		if rl < rb {
			best = &l
			continue
		}
		if rl == rb && rl != statusRank(StatusUnknown) && marginLess(l, *best) {
			best = &l
		}
	}
	if best == nil {
		return ""
	}
	return best.Code
}

// marginLess reports whether the margin of a is smaller than the margin of b,
// relative to each capacity. A capacity of 0 uses 1 as its denominator, so the
// comparison falls back to the margin alone.
func marginLess(a, b Limit) bool {
	da, db := denom(a), denom(b)
	return cmpFrac(a.CapacityBytes-a.SumBytes, da, b.CapacityBytes-b.SumBytes, db) < 0
}

func denom(l Limit) int64 {
	if l.CapacityBytes <= 0 {
		return 1
	}
	return l.CapacityBytes
}

// reasonSet keeps the reasons of one verdict, once each, in the order they were
// found.
type reasonSet []Reason

func (r *reasonSet) add(x Reason) {
	for _, y := range *r {
		if y == x {
			return
		}
	}
	*r = append(*r, x)
}

func (r reasonSet) list() []Reason {
	if r == nil {
		return []Reason{}
	}
	return append([]Reason(nil), r...)
}

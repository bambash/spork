package fit

import (
	"strings"
)

// evalState holds what one Evaluate resolves once: the coefficients of the
// engine, the cleaned inputs and the context that the engine's terms need.
// The values that a term needs are read from here, and never from Input, so
// a negative value is read as unset in one place.
type evalState struct {
	in       Input
	c        Coefficients
	ec       EngineCoefficients
	engineOK bool
	s        Settings
	m        Machine
	geom     Geometry
	reasons  reasonSet
	planUse  PlanUse
	// plan is set only when the plan is used.
	plan *EnginePlan
	// wholeCache counts the cache of one full conversation, also where the start
	// pool is measured.
	wholeCache bool

	size      int64
	sizeKnown bool
	// load is the size of the weights that the engine loads. It is size, unless
	// resolveLoad takes the smaller size of the catalog (D1294-2).
	load     int64
	modelCtx int64
	// tokens is the number of cache cells of one request. It is the context
	// times the slots of the engine.
	tokens   int64
	tokensOK bool

	// kName and vName are the cache type names of the launch, the settings
	// first and then the engine's default.
	kName, vName string
	kt, vt       cacheType
	typesOK      bool
	typeReason   Reason
	utilPerMill  int64
	// utilInvalid says the vLLM utilization was given and is out of range.
	utilInvalid bool
	// layersBad says n-gpu-layers was negative. The placement is then unknown.
	layersBad bool

	gpuCap    int64
	gpuCapOK  bool
	gpuCapSrc Source
}

// cacheType is the size of one element of a cache, as a fraction of bytes.
type cacheType struct {
	num int64
	den int64
}

func newState(in Input, c Coefficients) *evalState {
	st := &evalState{in: in, c: c, planUse: PlanNone}
	if !knownEngine(in.Engine) {
		st.reasons.add(ReasonInputInvalid)
		return st
	}
	ec, ok := c.engine(in.Engine)
	if !ok {
		return st
	}
	st.ec = ec
	st.engineOK = true
	st.cleanModel()
	st.cleanMachine()
	st.resolveLoad()
	st.cleanSettings()
	st.cleanPlan()
	st.resolveContext()
	st.resolveTypes()
	st.resolveGPUCap()
	return st
}

func (st *evalState) missingEngine() Verdict {
	if knownEngine(st.in.Engine) {
		st.reasons.add(ReasonCoefficientMissing)
	}
	// On Linux the locked-RAM limit is left out: without coefficients Spork
	// cannot tell whether a load locks RAM. The commit limit is left out when
	// the system does not enforce it, which a nil reading shows.
	order := []LimitCode{LimitGPUMemory, LimitWindowsRAM, LimitLockedRAM, LimitCommit, LimitDisk}
	if st.in.Machine.System == SystemLinux {
		order = []LimitCode{LimitGPUMemory, LimitWindowsRAM}
		if cleanReading(st.in.Machine.CommitLimitBytes) != nil {
			order = append(order, LimitCommit)
		}
		order = append(order, LimitDisk)
	}
	limits := make([]Limit, 0, len(order))
	for _, code := range order {
		limits = append(limits, Limit{Code: code, Status: StatusUnknown})
	}
	return Verdict{
		Label:   LabelTight,
		Limits:  limits,
		Plan:    PlanNone,
		Reasons: st.reasons.list(),
	}
}

func (st *evalState) cleanModel() {
	m := st.in.Model
	switch {
	case m.SizeBytes > 0:
		st.size, st.sizeKnown = m.SizeBytes, true
	case m.SizeBytes < 0:
		st.reasons.add(ReasonInputInvalid)
	default:
		// A size of 0 is a size that was not read.
		st.reasons.add(ReasonReadingMissing)
	}
	if m.ContextTokens < 0 {
		st.reasons.add(ReasonInputInvalid)
	} else {
		st.modelCtx = m.ContextTokens
	}
	st.geom = st.cleanGeometry(m.Geometry)
}

// cleanGeometry sets a field that is negative, or too large for the arithmetic,
// to unknown. Such a field makes the cache unknown.
func (st *evalState) cleanGeometry(g Geometry) Geometry {
	fix := func(v int64) int64 {
		if v < 0 || v > maxGeometryValue {
			st.reasons.add(ReasonInputInvalid)
			return 0
		}
		return v
	}
	return Geometry{
		Layers:    fix(g.Layers),
		KVLayers:  fix(g.KVLayers),
		KVHeads:   fix(g.KVHeads),
		KeyDim:    fix(g.KeyDim),
		ValueDim:  fix(g.ValueDim),
		LatentDim: fix(g.LatentDim),
	}
}

// resolveLoad sets the size of the weights that the engine loads. It is the
// size of the files, unless the catalog knows a smaller one and the machine is
// one that the number applies to (D1294-2).
func (st *evalState) resolveLoad() {
	st.load = st.size
	if n := st.in.Model.LoadBytes; st.sharedWindows() && n > 0 && n < st.size {
		st.load = n
	}
}

// sharedWindows reports whether the machine is a Windows machine whose GPU
// shares its memory. The loads of FN-46 to FN-48 were measured on one.
func (st *evalState) sharedWindows() bool {
	return st.m.SharedGPU && !st.m.DedicatedGPU && st.m.System == SystemWindows
}

// cleanMachine keeps the readings that are positive. A reading that is not
// positive is not read.
func (st *evalState) cleanMachine() {
	m := st.in.Machine
	out := Machine{System: m.System, DedicatedGPU: m.DedicatedGPU, SharedGPU: m.SharedGPU}
	if m.GPUShareBytes > 0 {
		out.GPUShareBytes = m.GPUShareBytes
	}
	if m.WindowsRAMBytes > 0 {
		out.WindowsRAMBytes = m.WindowsRAMBytes
	}
	out.AvailableRAMBytes = cleanReading(m.AvailableRAMBytes)
	out.CommitChargeBytes = cleanReading(m.CommitChargeBytes)
	out.CommitLimitBytes = cleanReading(m.CommitLimitBytes)
	out.DiskFreeBytes = cleanReading(m.DiskFreeBytes)
	st.m = out
}

func cleanReading(p *int64) *int64 {
	if p == nil || *p < 0 {
		return nil
	}
	v := *p
	return &v
}

// cleanSettings keeps each setting that is positive, and sets the others to
// unset. A negative value adds the reason input_invalid.
func (st *evalState) cleanSettings() {
	s := st.in.Settings
	out := Settings{
		KType:     s.KType,
		VType:     s.VType,
		CPUMoE:    s.CPUMoE,
		MMap:      s.MMap,
		KVOffload: s.KVOffload,
		KVGrows:   s.KVGrows,
	}
	out.DrafterChanged = s.DrafterChanged
	if len(s.Unmodeled) > 0 {
		out.Unmodeled = append([]string(nil), s.Unmodeled...)
		st.reasons.add(ReasonSettingNotModeled)
	}
	out.ContextTokens = st.posInt(s.ContextTokens)
	out.MaxRunning = st.posInt(s.MaxRunning)
	out.KVResidentTokens = st.posInt(s.KVResidentTokens)
	out.ResidentBudgetBytes = st.posPtr(s.ResidentBudgetBytes)
	out.VRAMReserveBytes = st.posPtr(s.VRAMReserveBytes)
	out.RAMReserveBytes = st.posPtr(s.RAMReserveBytes)
	out.ExpertCacheBytes = st.posPtr(s.ExpertCacheBytes)
	out.KVCacheBytes = st.posPtr(s.KVCacheBytes)
	if s.GPULayers != nil {
		// Zero is kept: it is a setting. Only a nil pointer is unset.
		if *s.GPULayers < 0 {
			st.reasons.add(ReasonInputInvalid)
			st.layersBad = true
		} else {
			n := *s.GPULayers
			out.GPULayers = &n
		}
	}
	st.s = out
	// Zero is not set. A value above 1, below 0, NaN, or below a thousandth is invalid.
	switch {
	case s.GPUMemoryUtilization == 0:
	case s.GPUMemoryUtilization > 0 && s.GPUMemoryUtilization <= 1:
		st.utilPerMill = thousandths(s.GPUMemoryUtilization)
		st.utilInvalid = st.utilPerMill == 0
	default:
		st.utilInvalid = true
	}
	if st.utilInvalid {
		st.reasons.add(ReasonInputInvalid)
	}
}

func (st *evalState) posInt(v int64) int64 {
	if v < 0 {
		st.reasons.add(ReasonInputInvalid)
		return 0
	}
	return v
}

func (st *evalState) posPtr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	if *p < 0 {
		st.reasons.add(ReasonInputInvalid)
		return nil
	}
	if *p == 0 {
		return nil
	}
	v := *p
	return &v
}

// cleanPlan keeps the plan only when the GPU is free. A negative value in the
// plan is read as unset.
func (st *evalState) cleanPlan() {
	p := st.in.Plan
	if p == nil {
		return
	}
	if !p.GPUFree {
		st.planUse = PlanIgnoredGPUBusy
		st.reasons.add(ReasonPlanGPUBusy)
		return
	}
	out := &EnginePlan{GPUFree: true}
	out.WeightsGPUBytes = nonNegPtr(p.WeightsGPUBytes, st)
	out.KVCacheBytes = nonNegPtr(p.KVCacheBytes, st)
	out.GPUOverheadBytes = nonNegPtr(p.GPUOverheadBytes, st)
	out.RAMTierBytes = nonNegPtr(p.RAMTierBytes, st)
	out.LockedBytes = nonNegPtr(p.LockedBytes, st)
	st.plan = out
	st.planUse = PlanUsed
}

func nonNegPtr(p *int64, st *evalState) *int64 {
	if p == nil {
		return nil
	}
	if *p < 0 {
		st.reasons.add(ReasonInputInvalid)
		return nil
	}
	v := *p
	return &v
}

// resolveContext sets the context of the launch and the cache cells of one
// request. The launch context comes from the settings, then the engine's
// default, then the model's stated context.
func (st *evalState) resolveContext() {
	ctx, ok := st.launchContext()
	if !ok {
		st.tokensOK = false
		return
	}
	tokens := ctx
	if st.in.Engine == EngineBasalt {
		slots := st.s.MaxRunning
		if slots == 0 {
			slots = st.ec.DefaultMaxRunning
		}
		if slots <= 0 {
			return
		}
		tokens = satMul(ctx, slots)
	}
	st.tokens = tokens
	st.tokensOK = true
}

// launchContext returns the context of the launch, before any slot count. It
// is the setting, then the engine's default, then the model's stated context.
// The second value is false when none of them is positive.
func (st *evalState) launchContext() (int64, bool) {
	ctx := st.s.ContextTokens
	if ctx == 0 {
		ctx = st.ec.DefaultContextTokens
	}
	if ctx == 0 {
		ctx = st.modelCtx
	}
	return ctx, ctx > 0
}

// resolveTypes looks up the cache types of the keys and the values. A type
// that the table lacks makes each term that uses it unknown.
func (st *evalState) resolveTypes() {
	st.kName, st.vName = st.launchTypes()
	var kr, vr Reason
	var kok, vok bool
	st.kt, kr, kok = st.lookupType(st.kName)
	st.vt, vr, vok = st.lookupType(st.vName)
	st.typesOK = kok && vok
	switch {
	case !kok:
		st.typeReason = kr
	case !vok:
		st.typeReason = vr
	}
}

// launchTypes returns the names of the cache types of the keys and the values:
// the settings first, then the engine's default. An empty name means none.
func (st *evalState) launchTypes() (string, string) {
	k, v := st.s.KType, st.s.VType
	if k == "" {
		k = st.ec.DefaultKVType
	}
	if v == "" {
		v = st.ec.DefaultKVType
	}
	return k, v
}

func (st *evalState) lookupType(name string) (cacheType, Reason, bool) {
	if name == "" {
		return cacheType{}, ReasonKVTypeUnknown, false
	}
	for _, t := range st.ec.KVTypes {
		if t.Name == name && t.Num > 0 && t.Den > 0 {
			return cacheType{num: t.Num, den: t.Den}, "", true
		}
	}
	return cacheType{}, ReasonCoefficientMissing, false
}

// resolveGPUCap sets the capacity of the GPU limit. For vLLM without a fixed
// cache it is the share that the engine takes, and otherwise the whole share.
func (st *evalState) resolveGPUCap() {
	share := st.m.GPUShareBytes
	if share <= 0 {
		st.gpuCapOK = false
		return
	}
	if st.in.Engine != EngineVLLM || st.s.KVCacheBytes != nil {
		st.gpuCap, st.gpuCapOK, st.gpuCapSrc = share, true, SourceMeasured
		return
	}
	if st.utilInvalid {
		// An invalid utilization makes the capacity unknown. It does not fall back to the default.
		st.gpuCapOK = false
		return
	}
	pm := st.utilPerMill
	if pm == 0 {
		pm = st.ec.GPUMemoryUtilizationPerMille
	}
	if pm <= 0 {
		st.gpuCapOK = false
		st.reasons.add(ReasonCoefficientMissing)
		return
	}
	st.gpuCap = floorMulDiv(share, pm, 1000)
	st.gpuCapOK = true
	st.gpuCapSrc = SourceEngine
}

// cacheTerm returns the bytes of a cache of the given tokens, as one term.
func (st *evalState) cacheTerm(code TermCode, tokens int64, tokOK bool) Term {
	t := unknown(code, SourceEstimate)
	if !tokOK {
		st.reasons.add(ReasonContextUnknown)
		return t
	}
	b, ok := st.cacheBytes(tokens)
	if !ok {
		return t
	}
	return known(code, b, SourceEstimate, "")
}

// cacheBytes returns the bytes of a cache of the given tokens. It adds the
// reason of a missing type or geometry.
func (st *evalState) cacheBytes(tokens int64) (int64, bool) {
	if !st.typesOK {
		st.reasons.add(st.typeReason)
		return 0, false
	}
	b, ok := kvBytes(tokens, st.geom, st.kt, st.vt)
	if !ok {
		st.reasons.add(ReasonKVGeometryUnknown)
	}
	return b, ok
}

// measuredCache returns the smallest measured cache of a conversation that is
// at least as long as the launch context. A longer conversation holds at least
// as much, so the value is an upper bound. It returns false above the longest
// measured length, and wherever the sizes were not measured: outside the search
// for the conversation that fits, on a machine other than Windows with a shared
// GPU, with a plan, with a resident cache, with a pool held from the start, with
// a cache type that a person set, and with a drafter that a setting changes
// (D1749). A load with more slots than a measurement does not use it.
func (st *evalState) measuredCache() (int64, bool) {
	s := st.s
	if !st.wholeCache || !st.sharedWindows() || st.plan != nil ||
		!s.KVGrows || s.KVResidentTokens != 0 || s.KType != "" || s.VType != "" ||
		s.DrafterChanged {
		return 0, false
	}
	ctx, ok := st.launchContext()
	if !ok {
		return 0, false
	}
	slots := s.MaxRunning
	if slots == 0 {
		slots = st.ec.DefaultMaxRunning
	}
	var least int64
	for _, r := range st.in.CacheReads {
		if r.Tokens <= 0 || r.Slots <= 0 || r.Bytes <= 0 {
			continue
		}
		if slots > r.Slots {
			// No load with more slots was measured, so the point does not apply.
			continue
		}
		if ctx <= r.Tokens && (least == 0 || r.Bytes < least) {
			least = r.Bytes
		}
	}
	return least, least > 0
}

// coefTerm returns a term of a coefficient in MiB. Its source comes from the
// provenance of the coefficient.
func (st *evalState) coefTerm(code TermCode, c Coefficient) Term {
	return known(code, mibBytes(c.Value), c.Provenance.source(), c.Provenance.FieldNote)
}

// diskTerms returns the terms of the disk limit: the download and the cache
// that the engine builds.
func (st *evalState) diskTerms() []Term {
	var dl Term
	switch {
	case st.in.Model.OnDisk:
		dl = known(TermDownload, 0, SourceMeasured, "")
	case st.sizeKnown:
		dl = known(TermDownload, st.size, SourceMeasured, "")
	default:
		dl = unknown(TermDownload, SourceMeasured)
	}
	return []Term{dl, st.coefTerm(TermEngineCache, st.ec.EngineCacheMiB)}
}

// fitIn returns the part of a want that fits in a room: the threshold of a
// capacity minus the fixed terms, rounded down at 0. It is unknown when a
// size, the capacity or a fixed term is unknown.
func (st *evalState) fitIn(code TermCode, want int64, wantOK bool, capBytes int64, capOK bool, fixed []Term) Term {
	t := unknown(code, SourceEngine)
	if !wantOK || !capOK || anyUnknown(fixed) {
		return t
	}
	thr := threshold(capBytes, st.c.TightMargin.PerMille, anyEstimate(fixed))
	room := thr - sumKnown(fixed)
	if room < 0 {
		room = 0
	}
	if want < room {
		return known(code, want, SourceEngine, "")
	}
	return known(code, room, SourceEngine, "")
}

// nonNegBytes clamps a value to 0 or more.
func nonNegBytes(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

// quantPrefixMatch reports whether a quantization name starts with a prefix.
// The comparison ignores case, because the names of the files do not agree on it.
func quantPrefixMatch(quant, prefix string) bool {
	return prefix != "" && strings.HasPrefix(strings.ToUpper(quant), strings.ToUpper(prefix))
}

// aboveDefaultContext says the launch context is above the engine's default. With
// no setting, the launch context is the default. The default is the table's value,
// or the model's stated context when the table names none (0). With no default to
// compare with, the context counts as above it.
func (st *evalState) aboveDefaultContext() bool {
	if st.s.ContextTokens == 0 {
		return false
	}
	def := st.ec.DefaultContextTokens
	if def == 0 {
		def = st.modelCtx
	}
	if def <= 0 {
		return true
	}
	return st.s.ContextTokens > def
}

package fit

// placement is what one engine puts into each limit. The lists are the terms
// of the sums. The commit lists are the parts of the two commit terms.
type placement struct {
	// reserveTight says the GPU limit is at least tight by the expert-cache rule.
	reserveTight bool
	gpu          []Term
	ram          []Term
	locked       []Term
	disk         []Term
	commitGPU    []Term
	commitRAM    []Term
	streamed     int64
	// softCharge says the commit charge of the reading is a soft term.
	softCharge bool
}

// place returns the terms of the engine of the load.
func (st *evalState) place() placement {
	switch st.in.Engine {
	case EngineBasalt:
		return st.placeBasalt()
	case EngineLlamaCpp:
		return st.placeLlama()
	case EngineVLLM:
		return st.placeVLLM()
	}
	// place runs only for an engine of the three, so this is not reached.
	return placement{}
}

// placeBasalt places the packs of Basalt. The GPU holds the cache and the
// weights that fit beside it, the RAM tier holds weights up to its cap, and the
// rest streams from the disk.
//
// When the pool grows with the conversations (Settings.KVGrows), the load holds
// less than the cache term, which is the cache of one conversation of the whole
// context (FN-47). That term is soft, and the weights take the GPU without it.
// On a Windows machine whose GPU shares its memory, the term is the pool that a
// load takes at its start, at most basaltStartPoolMiB (D1294). The weights then
// leave room for that pool, so a pack larger than the share ends at the tight
// threshold. The term stays soft.
// The terms of the Windows RAM limit are soft: Windows pages other memory out to
// give the tier its RAM, and an engine at its RAM floor runs slower and does not
// fail (FN-09). The commit charge is soft: a pack larger than the GPU share loaded
// although the commit sum of the fit model, with the charge of an idle machine,
// passes the commit limit. The sum is the model's, not a measured one (FN-21,
// FN-46).
func (st *evalState) placeBasalt() placement {
	var p placement
	s := st.s
	pl := st.plan
	resident := s.KVResidentTokens
	gpuTok, lockTok := st.tokens, int64(0)
	if resident > 0 && st.tokensOK && st.tokens > resident {
		gpuTok, lockTok = resident, st.tokens-resident
	}

	kv := st.cacheTerm(TermKVCache, gpuTok, st.tokensOK)
	if b, ok := st.measuredCache(); ok && kv.Known && b < kv.Bytes {
		kv = known(TermKVCache, b, SourceEstimate, "")
	}
	atStart := false
	if pl != nil && pl.KVCacheBytes != nil {
		kv = known(TermKVCache, *pl.KVCacheBytes, SourceEngine, "")
	} else if s.KVGrows {
		kv.Soft = true
		// An unknown cache shape keeps the soft path, as before.
		if st.startPoolRule() && kv.Known {
			atStart = true
			if kv.Bytes > mibBytes(basaltStartPoolMiB) {
				kv = known(TermKVCache, mibBytes(basaltStartPoolMiB), SourceMeasured, "FN-47")
				kv.Soft = true
			}
		}
	}

	var oh Term
	if s.VRAMReserveBytes != nil {
		oh = known(TermGPUOverhead, *s.VRAMReserveBytes, SourceSetting, "")
	} else {
		oh = st.coefTerm(TermGPUOverhead, st.ec.GPUOverheadMiB)
	}
	if pl != nil && pl.GPUOverheadBytes != nil {
		oh = known(TermGPUOverhead, *pl.GPUOverheadBytes, SourceEngine, "")
	}

	var w Term
	switch {
	case pl != nil && pl.WeightsGPUBytes != nil:
		w = known(TermWeightsGPU, *pl.WeightsGPUBytes, SourceEngine, "")
	case kv.Soft && !atStart:
		w = st.fitIn(TermWeightsGPU, st.load, st.sizeKnown, st.gpuCap, st.gpuCapOK, []Term{oh})
	default:
		w = st.fitIn(TermWeightsGPU, st.load, st.sizeKnown, st.gpuCap, st.gpuCapOK, []Term{kv, oh})
	}
	if need, ok := st.gpuOnlyWeights(); ok {
		st.reasons.add(ReasonWeightsGPUOnly)
		w = known(TermWeightsGPU, need, SourceEngine, "")
	} else if st.weightsExceedMemory() {
		st.reasons.add(ReasonWeightsExceedMemory)
	}

	tier, placed := st.basaltTier(w)
	ramLocked := []Term{tier}
	ramPlaced := []Term{placed}
	if resident > 0 {
		kvl := st.cacheTerm(TermKVLocked, lockTok, st.tokensOK)
		if pl != nil && pl.LockedBytes != nil {
			kvl = known(TermKVLocked, *pl.LockedBytes, SourceEngine, "")
		}
		ramLocked = append(ramLocked, kvl)
		ramPlaced = append(ramPlaced, kvl)
	}

	proc := st.coefTerm(TermEngineProcess, st.ec.EngineProcessMiB)
	floor := st.coefTerm(TermRAMFloor, st.ec.RAMFloorMiB)
	if s.RAMReserveBytes != nil {
		floor = known(TermRAMFloor, *s.RAMReserveBytes, SourceSetting, "")
	}

	p.gpu = []Term{w, kv, oh}
	p.commitGPU = p.gpu
	p.locked = ramLocked
	p.ram = softened(append(append(append([]Term{}, ramPlaced...), proc), floor))
	p.commitRAM = append(append([]Term{}, ramPlaced...), proc)
	p.disk = st.diskTerms()
	p.softCharge = true

	if st.sizeKnown && w.Known {
		rest := st.load - w.Bytes
		if placed.Known {
			rest -= placed.Bytes
		}
		p.streamed = nonNegBytes(rest)
	}
	return p
}

// gpuOnlyWeights returns the weights that Basalt must keep in the GPU memory,
// when they are larger than the whole GPU memory. The load then fails at any
// context. It returns false when the machine shares its memory, when a fact is
// not known, with a plan, and when a setting changes the drafter (D1459).
func (st *evalState) gpuOnlyWeights() (int64, bool) {
	need := st.in.Model.GPUOnlyBytes
	switch {
	case !st.m.DedicatedGPU, st.plan != nil, st.s.DrafterChanged:
		return 0, false
	case need <= 0, !st.sizeKnown || need > st.size, !st.gpuCapOK || need <= st.gpuCap:
		return 0, false
	}
	return need, true
}

// weightsExceedMemory reports whether the pack is larger than the whole GPU
// memory and the available RAM together, on a GPU with memory of its own. It
// compares the file size with those two facts only: a setting that caps the
// experts in RAM does not change the answer. It returns false with a plan and
// when a fact is not known. The file size is an upper bound of the weights, so
// the answer adds a reason and changes no limit and no label (D1517-3).
func (st *evalState) weightsExceedMemory() bool {
	if !st.m.DedicatedGPU || st.plan != nil || !st.sizeKnown || !st.gpuCapOK || st.m.AvailableRAMBytes == nil {
		return false
	}
	ram := *st.m.AvailableRAMBytes
	return ram >= 0 && st.size > satAdd(st.gpuCap, ram)
}

// basaltStartPoolMiB is the most that the cache pool held right after a load,
// with kv-pool on (FN-47).
const basaltStartPoolMiB = 3072

// startPoolRule reports whether a growing cache counts as the pool that a load
// takes at its start (D1294). FN-47 records it on a machine that shares its
// memory, with no resident cache.
func (st *evalState) startPoolRule() bool {
	return !st.wholeCache && st.sharedWindows() && st.plan == nil && st.s.KVResidentTokens == 0
}

// basaltHostWeightsMiB is the part of the weights that Basalt placed in RAM
// when the GPU held every expert, in the one load that FN-48 records.
const basaltHostWeightsMiB = 1536

// The load of FN-46 that ended well with no cap: a pack of this size, at the
// 80 GB split. The Windows RAM band is the one of the recipe rule of that split.
// The least share leaves room for a driver that reports a little less than 80 GiB.
const (
	basaltUncappedPackBytes  int64 = 61871688510
	basaltUncappedRAMLeast   int64 = 45 << 30
	basaltUncappedRAMMost    int64 = 48 << 30
	basaltUncappedShareLeast int64 = 78 << 30
)

// uncappedTier returns the RAM tier of a load with no cap, for the one case
// that FN-46 records as loaded. No measurement says how much RAM the engine
// took, so the term is the most that a recorded load locked at this Windows
// RAM. The term is soft in every limit that counts it, so the estimate can make
// a label tight but never will not fit. It returns false outside that case, with
// a plan, and with a resident cache, which FN-46 does not record. The tier then
// stays unknown.
func (st *evalState) uncappedTier(w Term) (Term, bool) {
	wr := st.m.WindowsRAMBytes
	switch {
	case st.m.System == SystemLinux:
		return Term{}, false
	case st.plan != nil:
		return Term{}, false
	case st.s.KVResidentTokens > 0:
		return Term{}, false
	case !st.sizeKnown || st.size > basaltUncappedPackBytes:
		return Term{}, false
	case !w.Known || w.Bytes != st.load:
		return Term{}, false
	case wr < basaltUncappedRAMLeast || wr > basaltUncappedRAMMost:
		return Term{}, false
	case st.m.GPUShareBytes < basaltUncappedShareLeast:
		return Term{}, false
	}
	loaded, _, ok := st.lockedBounds()
	if !ok {
		return Term{}, false
	}
	b := min(st.load, floorMulDiv(loaded.lockedMiB, wr, loaded.windowsMiB))
	tier := known(TermRAMTier, b, SourceEstimate, "FN-46")
	tier.Soft = true
	return tier, true
}

// basaltTier returns the RAM tier of Basalt twice. The first term is the one
// that the locked-RAM limit counts: the cap, because the engine checks the cap
// at the start (FN-46). The second term is the one that the Windows RAM and the
// commit limits count: the weights that the placement leaves off the GPU, at
// least the part that FN-48 records in RAM, and at most the cap. With no cap and
// no plan, the engine sizes the tier, and both terms are unknown (FN-46), except
// in the one case that uncappedTier measures.
func (st *evalState) basaltTier(w Term) (Term, Term) {
	s, pl := st.s, st.plan
	switch {
	case s.ResidentBudgetBytes != nil:
		capBytes := *s.ResidentBudgetBytes
		tier := known(TermRAMTier, capBytes, SourceSetting, "")
		if !st.sizeKnown || !w.Known {
			return tier, tier
		}
		rest := nonNegBytes(st.load - w.Bytes)
		host := min(mibBytes(basaltHostWeightsMiB), st.load)
		switch {
		case rest >= capBytes || host >= capBytes:
			return tier, tier
		case rest >= host:
			return tier, known(TermRAMTier, rest, SourceEngine, "")
		}
		return tier, known(TermRAMTier, host, SourceEstimate, "FN-48")
	case pl != nil && pl.RAMTierBytes != nil:
		tier := known(TermRAMTier, *pl.RAMTierBytes, SourceEngine, "")
		return tier, tier
	}
	if tier, ok := st.uncappedTier(w); ok {
		return tier, tier
	}
	st.reasons.add(ReasonRAMTierEngineDecides)
	tier := unknown(TermRAMTier, SourceEngine)
	return tier, tier
}

// placeLlama places a GGUF model in llama.cpp. Two modes exist. With
// cpu-moe and an expert cache, the cache and a measured reserve make the
// GPU share, and the experts outside the cache are read from the mapped
// file. Otherwise the GPU takes the layers that fit, and the rest is in RAM.
func (st *evalState) placeLlama() placement {
	s := st.s
	mmap := true
	if s.MMap != nil {
		mmap = *s.MMap
	}
	proc := st.coefTerm(TermEngineProcess, st.ec.EngineProcessMiB)
	if s.CPUMoE && s.ExpertCacheBytes != nil {
		return st.placeExpertCache(mmap, proc)
	}
	// cpu-moe without a cache keeps the expert weights in RAM. Their share is not
	// in the model facts, so the weights on the GPU and in RAM are unknown.
	expertUnknown := s.CPUMoE && s.ExpertCacheBytes == nil
	if expertUnknown {
		st.reasons.add(ReasonExpertShareUnknown)
	}

	kvOnGPU := true
	if s.KVOffload != nil {
		kvOnGPU = *s.KVOffload
	}
	var kvTerm Term
	var kvRAM []Term
	if kvOnGPU {
		kvTerm = st.cacheTerm(TermKVCache, st.tokens, st.tokensOK)
	} else {
		kvRAM = []Term{st.cacheTerm(TermKVRAM, st.tokens, st.tokensOK)}
	}
	oh := st.coefTerm(TermGPUOverhead, st.ec.GPUOverheadMiB)

	var w Term
	partial := false
	gpuFixed := []Term{oh}
	if kvOnGPU {
		gpuFixed = append(gpuFixed, kvTerm)
	}
	if expertUnknown || st.layersBad {
		w = unknown(TermWeightsGPU, SourceSetting)
	} else if s.GPULayers != nil {
		// Zero is a setting: every layer stays off the GPU.
		n := int64(*s.GPULayers)
		layers := st.geom.Layers
		if n == 0 {
			w = known(TermWeightsGPU, 0, SourceSetting, "")
		} else if st.sizeKnown && layers > 0 {
			capped := n
			if capped > layers+1 {
				capped = layers + 1
			}
			w = known(TermWeightsGPU, floorMulDiv(st.size, capped, layers+1), SourceSetting, "")
			// The even split across layers is a rule, not a setting, so a partial split is an estimate.
			partial = capped <= layers
		} else {
			w = unknown(TermWeightsGPU, SourceSetting)
			st.reasons.add(ReasonKVGeometryUnknown)
		}
	} else {
		w = st.fitIn(TermWeightsGPU, st.size, st.sizeKnown, st.gpuCap, st.gpuCapOK, gpuFixed)
	}

	if partial {
		w.Source = SourceEstimate
	}
	var gpu []Term
	gpu = append(gpu, w)
	if kvOnGPU {
		gpu = append(gpu, kvTerm)
	}
	gpu = append(gpu, oh)

	var p placement
	p.gpu = gpu
	p.commitGPU = gpu
	wr, streamed := st.placeOffGPU(mmap, w, []Term{proc}, kvRAM)
	if partial {
		wr.Source = SourceEstimate
	}
	ram := append([]Term{}, kvRAM...)
	ram = append(ram, wr, proc)
	p.ram = ram
	commitRAM := append([]Term{}, kvRAM...)
	commitRAM = append(commitRAM, proc)
	if !mmap {
		commitRAM = append(commitRAM, wr)
	}
	p.commitRAM = commitRAM
	p.disk = st.diskTerms()
	p.streamed = streamed
	return p
}

// placeOffGPU returns the weights that stay in the Windows RAM, and the bytes
// that stream from the disk. With the mapped file, the weights that do not
// fit the room of Windows RAM stream. Without it, the whole part counts.
func (st *evalState) placeOffGPU(mmap bool, gpuW Term, fixedRAM []Term, extraRAM []Term) (Term, int64) {
	offOK := st.sizeKnown && gpuW.Known
	off := int64(0)
	if offOK {
		off = nonNegBytes(st.size - gpuW.Bytes)
	}
	fixed := append(append([]Term{}, fixedRAM...), extraRAM...)
	if !mmap {
		if !offOK {
			return unknown(TermWeightsRAM, SourceEngine), 0
		}
		return known(TermWeightsRAM, off, SourceEngine, ""), 0
	}
	var avail int64
	availOK := st.m.AvailableRAMBytes != nil
	if availOK {
		avail = *st.m.AvailableRAMBytes
	}
	wr := st.fitIn(TermWeightsRAM, off, offOK, avail, availOK, fixed)
	var streamed int64
	if wr.Known && off > wr.Bytes {
		streamed = off - wr.Bytes
	}
	return wr, streamed
}

// placeExpertCache places llama.cpp with the GPU expert cache. The cache is
// set, and the measured reserve covers the rest of the GPU share. FN-51 gives no
// context for the reserve, so the cache of the keys and the values is counted
// as follows:
//   - kv-offload off: the cache is a RAM term in the Windows RAM and commit sums.
//   - kv-offload on: the cache lies inside the reserve. An unknown cache makes the
//     GPU limit unknown. A cache above the reserve adds its excess to the GPU
//     sum, and the GPU limit is at least tight. A cache inside the reserve makes
//     the GPU limit at least tight when the launch context is above the engine's
//     default.
func (st *evalState) placeExpertCache(mmap bool, proc Term) placement {
	var p placement
	cache := known(TermExpertCache, *st.s.ExpertCacheBytes, SourceSetting, "")
	reserve := st.expertReserve()
	gpu := []Term{cache, reserve}
	st.reasons.add(ReasonKVInsideReserve)

	var kvRAM []Term
	if st.s.KVOffload != nil && !*st.s.KVOffload {
		kvRAM = []Term{st.cacheTerm(TermKVRAM, st.tokens, st.tokensOK)}
	} else {
		kv := st.cacheTerm(TermKVCache, st.tokens, st.tokensOK)
		var extra []Term
		extra, p.reserveTight = st.expertCacheFit(kv, reserve)
		gpu = append(gpu, extra...)
	}

	offOK := st.sizeKnown && cache.Known
	wr, streamed := st.placeOffGPU(mmap, Term{Known: offOK, Bytes: cache.Bytes}, []Term{proc}, kvRAM)
	p.gpu = gpu
	p.commitGPU = gpu
	p.ram = append(append([]Term{}, kvRAM...), wr, proc)
	commitRAM := append(append([]Term{}, kvRAM...), proc)
	if !mmap {
		commitRAM = append(commitRAM, wr)
	}
	p.commitRAM = commitRAM
	p.disk = st.diskTerms()
	p.streamed = streamed
	return p
}

// expertCacheFit returns the GPU terms that the cache adds to the expert cache
// and the reserve, with kv-offload on. It also says whether the GPU limit is at
// least tight. That is so for a cache above the reserve, because the other
// contents of the reserve are not known, and for a cache inside the reserve above
// the default context. The GPU limit is over only when its sum passes the share.
func (st *evalState) expertCacheFit(kv, reserve Term) ([]Term, bool) {
	if !kv.Known || !reserve.Known {
		return []Term{unknown(TermKVCacheShortfall, SourceEstimate)}, false
	}
	if kv.Bytes > reserve.Bytes {
		st.reasons.add(ReasonKVCacheTooSmall)
		return []Term{known(TermKVCacheShortfall, kv.Bytes-reserve.Bytes, SourceEstimate, "")}, true
	}
	return nil, st.aboveDefaultContext()
}

// expertReserve returns the reserve of the expert cache for the quantization
// of the model. A quantization that the table lacks makes the term unknown.
func (st *evalState) expertReserve() Term {
	for _, r := range st.ec.ExpertCacheReserves {
		for _, prefix := range r.QuantPrefixes {
			if quantPrefixMatch(st.in.Model.Quant, prefix) {
				return known(TermExpertReserve, mibBytes(r.ReserveMiB), SourceMeasured, r.FieldNote)
			}
		}
	}
	st.reasons.add(ReasonCoefficientMissing)
	return unknown(TermExpertReserve, SourceMeasured)
}

// placeVLLM places a checkpoint in vLLM. vLLM never streams, and a weight that
// does not fit the GPU share makes the GPU limit over. Without a fixed cache the
// engine takes the whole budget, so the budget counts as the GPU allocations.
func (st *evalState) placeVLLM() placement {
	var p placement
	need := st.cacheTerm(TermKVCache, st.tokens, st.tokensOK)
	kv := need
	var shortfall []Term
	if fixed := st.s.KVCacheBytes; fixed != nil {
		// The fixed cache is the cache. A need above it refuses the load. A need
		// that is unknown leaves the shortfall unknown, so the label is not fits.
		kv = known(TermKVCache, *fixed, SourceSetting, "")
		switch {
		case need.Known && need.Bytes > *fixed:
			sf := known(TermKVCacheShortfall, need.Bytes-*fixed, SourceEstimate, "")
			sf.Refuses = true
			shortfall = []Term{sf}
			st.reasons.add(ReasonKVCacheTooSmall)
		case !need.Known:
			shortfall = []Term{unknown(TermKVCacheShortfall, SourceEstimate)}
		}
	}
	oh := st.coefTerm(TermGPUOverhead, st.ec.GPUOverheadMiB)
	w := unknown(TermWeightsGPU, SourceMeasured)
	if st.sizeKnown {
		w = known(TermWeightsGPU, st.size, SourceMeasured, "")
	}
	gpu := append([]Term{w, kv}, shortfall...)
	gpu = append(gpu, oh)
	p.gpu = gpu
	if st.s.KVCacheBytes != nil {
		p.commitGPU = gpu
	} else {
		budget := unknown(TermGPUAllocations, SourceEngine)
		if st.gpuCapOK {
			budget = known(TermGPUAllocations, st.gpuCap, SourceEngine, "")
		}
		p.commitGPU = []Term{budget}
	}
	proc := st.coefTerm(TermEngineProcess, st.ec.EngineProcessMiB)
	p.ram = []Term{proc}
	p.commitRAM = []Term{proc}
	p.disk = st.diskTerms()
	return p
}

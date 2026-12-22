package fit

import "math/bits"

// limits builds the limits of a placement, in the order of Verdict.Limits.
// Windows has all five.
func (st *evalState) limits(p placement) []Limit {
	gpuSrc := st.gpuCapSrc
	gpu := st.finish(LimitGPUMemory, st.gpuCapOK, st.gpuCap, gpuSrc, p.gpu)
	gpu.ReserveTight = p.reserveTight
	if p.reserveTight && gpu.Status == StatusPass {
		gpu.Status = StatusTight
	}

	avail := st.m.AvailableRAMBytes
	var availB int64
	if avail != nil {
		availB = *avail
	}
	win := st.finish(LimitWindowsRAM, avail != nil, availB, SourceMeasured, p.ram)

	out := []Limit{gpu, win}
	if st.m.System == SystemLinux {
		out = append(out, st.linuxLimits(p)...)
	} else {
		out = append(out, st.lockedLimit(p.locked), st.commitLimit(p))
	}

	var free int64
	if st.m.DiskFreeBytes != nil {
		free = *st.m.DiskFreeBytes
	}
	disk := st.finish(LimitDisk, st.m.DiskFreeBytes != nil, free, SourceMeasured, p.disk)

	return append(out, disk)
}

// linuxLimits returns the locked-RAM limit and the commit limit of Linux, each
// only when it applies. The page-lock ratio and the page-file rule are measured
// on Windows, so neither runs here.
func (st *evalState) linuxLimits(p placement) []Limit {
	var out []Limit
	if len(p.locked) > 0 {
		sum := sumKnown(p.locked)
		total := st.m.WindowsRAMBytes
		if total > 0 && sum > total {
			// No system locks more than its physical RAM, so this needs no measured
			// ratio. The Windows rule adds no reason for an over limit, and none is
			// added here.
			out = append(out, Limit{
				Code:            LimitLockedRAM,
				Terms:           p.locked,
				SumBytes:        sum,
				CapacityKnown:   true,
				CapacityBytes:   total,
				CapacitySource:  SourceMeasured,
				TightAboveBytes: total,
				Status:          StatusOver,
			})
		} else {
			// The ratio is measured with the Windows driver, so it can prove neither a
			// pass nor a failure here.
			st.reasons.add(ReasonSplitUntested)
			out = append(out, Limit{
				Code:     LimitLockedRAM,
				Terms:    p.locked,
				SumBytes: sum,
				Status:   StatusUnknown,
			})
		}
	}
	if st.m.CommitLimitBytes != nil {
		// The GPU allocations of a CUDA process are not measured, so the commit sum
		// leaves them out and holds an unknown term in their place. The limit can
		// then never pass.
		terms := []Term{st.commitCharge(p), unknown(TermGPUAllocations, SourceMeasured)}
		terms = append(terms, p.commitRAM...)
		out = append(out, st.finish(LimitCommit, true, *st.m.CommitLimitBytes, SourceMeasured, terms))
	}
	return out
}

// commitLimit applies the commit rule of Windows: the commit charge and the
// terms of the placement against the commit limit, then the page-file rule.
func (st *evalState) commitLimit(p placement) Limit {
	charge := st.commitCharge(p)
	// The parts stay separate, so a known part still counts when another part is
	// unknown.
	commitTerms := append([]Term{charge}, p.commitGPU...)
	commitTerms = append(commitTerms, p.commitRAM...)
	var commitCap int64
	if st.m.CommitLimitBytes != nil {
		commitCap = *st.m.CommitLimitBytes
	}
	commit := st.finish(LimitCommit, st.m.CommitLimitBytes != nil, commitCap, SourceMeasured, commitTerms)
	if st.m.CommitLimitBytes != nil && st.m.WindowsRAMBytes > 0 && st.m.GPUShareBytes > 0 {
		// The page file is the commit limit less the RAM. A commit limit below the
		// RAM counts as a page file of 0.
		pageFile := *st.m.CommitLimitBytes - st.m.WindowsRAMBytes
		if pageFile < 0 {
			pageFile = 0
		}
		if pageFile < st.m.GPUShareBytes {
			commit.PageFileBelowShare = true
			st.reasons.add(ReasonPageFileBelowShare)
			if commit.Status == StatusPass {
				commit.Status = StatusTight
			}
		}
	}
	return commit
}

// commitCharge returns the commit charge as a term. The term is unknown when
// the reading is missing, and then the reason says so.
func (st *evalState) commitCharge(p placement) Term {
	if st.m.CommitChargeBytes == nil {
		st.reasons.add(ReasonReadingMissing)
		return unknown(TermCommitCharge, SourceMeasured)
	}
	charge := known(TermCommitCharge, *st.m.CommitChargeBytes, SourceMeasured, "")
	charge.Soft = p.softCharge
	return charge
}

// finish builds a limit whose threshold follows the margin rule: the tight
// threshold sits below the capacity when a known term is an estimate. A sum
// that passes the capacity only with soft terms is tight.
func (st *evalState) finish(code LimitCode, capOK bool, capBytes int64, capSrc Source, terms []Term) Limit {
	l := Limit{Code: code, Terms: terms, SumBytes: sumKnown(terms), CapacitySource: capSrc}
	if !capOK {
		st.reasons.add(ReasonReadingMissing)
		l.Status = StatusUnknown
		return l
	}
	l.CapacityKnown = true
	l.CapacityBytes = capBytes
	l.TightAboveBytes = threshold(capBytes, st.c.TightMargin.PerMille, anyEstimate(terms))
	l.Status = statusFor(true, capBytes, l.TightAboveBytes, l.SumBytes, anyUnknown(terms))
	if anyRefuses(terms) {
		l.Status = StatusOver
	} else if l.Status == StatusOver && sumHard(terms) <= capBytes {
		// Only soft terms pass the capacity, and they cannot prove a failure.
		l.Status = StatusTight
	}
	return l
}

// statusFor applies the rule of the fit model: over above the
// capacity, then unknown when a term is unknown, then tight above the
// threshold, and pass otherwise.
func statusFor(capOK bool, capBytes, tightAbove, sum int64, unk bool) Status {
	switch {
	case !capOK:
		return StatusUnknown
	case sum > capBytes:
		return StatusOver
	case unk:
		return StatusUnknown
	case sum > tightAbove:
		return StatusTight
	}
	return StatusPass
}

// lockedPoint is one measured point of the page-lock rule. The ratio of the
// locked bytes to the Windows RAM is what the driver allows.
type lockedPoint struct {
	windowsMiB int64
	lockedMiB  int64
}

// lockedBounds returns the best loaded point and the least failed point. It
// reports false when the table has no usable point of either kind.
func (st *evalState) lockedBounds() (loaded, failed lockedPoint, ok bool) {
	var haveLoaded, haveFailed bool
	for _, pt := range st.c.LockedRAMPoints {
		if pt.WindowsRAMMiB <= 0 || pt.LockedMiB < 0 {
			continue
		}
		cur := lockedPoint{windowsMiB: pt.WindowsRAMMiB, lockedMiB: pt.LockedMiB}
		if pt.Loaded {
			if !haveLoaded || cmpFrac(cur.lockedMiB, cur.windowsMiB, loaded.lockedMiB, loaded.windowsMiB) > 0 {
				loaded, haveLoaded = cur, true
			}
		} else {
			if !haveFailed || cmpFrac(cur.lockedMiB, cur.windowsMiB, failed.lockedMiB, failed.windowsMiB) < 0 {
				failed, haveFailed = cur, true
			}
		}
	}
	return loaded, failed, haveLoaded && haveFailed
}

// lockedLimit applies the page-lock rule. A sum is over when its ratio to the
// Windows RAM reaches the least failed ratio, and tight above the best loaded
// ratio. Both comparisons use 128-bit products.
func (st *evalState) lockedLimit(terms []Term) Limit {
	l := Limit{Code: LimitLockedRAM, Terms: terms, SumBytes: sumKnown(terms)}
	loaded, failed, ok := st.lockedBounds()
	if !ok {
		st.reasons.add(ReasonCoefficientMissing)
		l.Status = StatusUnknown
		return l
	}
	wr := st.in.Machine.WindowsRAMBytes
	if wr <= 0 {
		st.reasons.add(ReasonReadingMissing)
		l.Status = StatusUnknown
		return l
	}
	l.CapacityKnown = true
	// The capacity and the threshold are ratios times the Windows RAM in bytes.
	// Both are whole numbers of bytes, so a sum compares with them directly.
	l.CapacityBytes = ceilMulDiv(failed.lockedMiB, wr, failed.windowsMiB)
	l.TightAboveBytes = floorMulDiv(loaded.lockedMiB, wr, loaded.windowsMiB)
	const lo, hi = 29 * 1024, 48 * 1024
	l.CapacitySource = SourceMeasured
	// The band applies only to an engine with a locked term. Outside the band,
	// the rule is not tested, so a pass is tight.
	outside := wr < lo*mib || wr > hi*mib
	if outside {
		l.CapacitySource = SourceEstimate
		if len(terms) > 0 {
			st.reasons.add(ReasonSplitUntested)
		}
	}

	sum := l.SumBytes
	fhi, flo := bits.Mul64(uint64(sum), uint64(failed.windowsMiB))
	ghi, glo := bits.Mul64(uint64(failed.lockedMiB), uint64(wr))
	lhi, llo := bits.Mul64(uint64(sum), uint64(loaded.windowsMiB))
	phi, plo := bits.Mul64(uint64(loaded.lockedMiB), uint64(wr))
	switch {
	case cmp128(fhi, flo, ghi, glo) >= 0:
		l.Status = StatusOver
	case anyUnknown(terms):
		l.Status = StatusUnknown
	case cmp128(lhi, llo, phi, plo) > 0:
		l.Status = StatusTight
	default:
		l.Status = StatusPass
	}
	if outside && len(terms) > 0 && l.Status == StatusPass {
		l.Status = StatusTight
	}
	return l
}

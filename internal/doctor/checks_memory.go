package doctor

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// bytesPerMB is the unit of the page file sizes in the settings of Windows.
const bytesPerMB = 1 << 20

// basaltPinPercent is the part of the RAM that Linux reports that Basalt
// v0.10.0 locks in one buffer at most, under WSL2 with no resident budget. The
// engine printed "at most 45% of the 11.65 GiB total RAM" in a trial on an RTX
// Spark (FN-88). A memory limit does not change this part. It can lower the
// buffer through the free RAM.
const basaltPinPercent = 45

// wsl2PinWarnBytes is the size of 45% of the RAM that Linux reports, the most
// that the buffer can be, from which the check warns. At a memory value of 12 GB
// that is 5.24 GiB (45% of 11.65 GiB), and a load with a 2.97 GiB buffer ran to
// the end. At 20 GB it is 8.77 GiB, and a trial stopped a load with that buffer
// while the free RAM of Windows fell (FN-88). Nothing between those two sizes is
// measured.
const wsl2PinWarnBytes = 8 << 30

// memoryShare explains the memory share of the GPU: what the GPU gets, what
// Windows keeps, and the tool that changes the share (FN-06). It gives
// information only: the field notes give no share that is right for every
// model.
func memoryShare(profile *profileSource) Check {
	return Check{
		ID: "memory.share", Title: "The memory share of the GPU", Group: GroupMemory,
		Run: func(ctx context.Context) Result {
			p, err := profile.get(ctx)
			if skip, skipped := onlyOnSpark(p, err); skipped {
				return skip
			}
			if p.Verdict.Kind == machine.VerdictSparkWSL2 {
				return memoryShareWSL2(p)
			}
			share := p.GPU.MemoryShareBytes
			evidence := []apitypes.DoctorEvidence{{Label: "GPU share", Value: sizeText(share)}}
			summary := fmt.Sprintf("The GPU has a share of %s.", sizeText(share))
			if p.Memory != nil {
				evidence = append(evidence, apitypes.DoctorEvidence{Label: "Windows sees", Value: sizeText(p.Memory.VisibleBytes)})
				summary = fmt.Sprintf("The GPU has a share of %s, and Windows sees %s.", sizeText(share), sizeText(p.Memory.VisibleBytes))
			}
			return Result{Status: apitypes.DoctorInfo, Summary: summary, Evidence: evidence, FieldNote: "FN-06",
				Explanation: "The firmware gives the GPU a fixed share of the memory, and Windows sees only the rest. " +
					"A larger share holds larger models on the GPU. It leaves Windows less RAM, and an engine needs free Windows RAM even when every weight is on the GPU. " +
					"A change of the share needs a restart. Change it in " + shareTool(p.Device) + "."}
		},
	}
}

// memoryShareWSL2 explains the memory share of an RTX Spark under WSL2. The
// RAM of the profile is the RAM that Linux sees, so no word names Windows
// as the system that sees it. The words name the tools of Windows, because
// Spork changes no setting of Windows from WSL (D1573).
func memoryShareWSL2(p machine.Profile) Result {
	share := p.GPU.MemoryShareBytes
	evidence := []apitypes.DoctorEvidence{{Label: "GPU share", Value: sizeText(share)}}
	summary := fmt.Sprintf("The GPU has a share of %s.", sizeText(share))
	if p.Memory != nil {
		evidence = append(evidence, apitypes.DoctorEvidence{Label: "Linux sees", Value: sizeText(p.Memory.VisibleBytes)})
		summary = fmt.Sprintf("The GPU has a share of %s, and Linux sees %s.", sizeText(share), sizeText(p.Memory.VisibleBytes))
	}
	return Result{Status: apitypes.DoctorInfo, Summary: summary, Evidence: evidence, FieldNote: "FN-06",
		Explanation: "The firmware gives the GPU a fixed share of the memory. Windows sees only the rest, and Linux gets a part of what Windows sees. " +
			"A larger share holds larger models on the GPU and leaves Windows and Linux less RAM. " +
			"A change of the share needs a restart of Windows. Change it on Windows in the tool of the maker of the device, or in the NVIDIA app."}
}

// shareTool names the tool that changes the memory share on a device. The
// field notes name MyASUS for the devices of ASUS (FN-06). The NVIDIA app
// changes it on every RTX Spark.
func shareTool(device *machine.Device) string {
	if device != nil && strings.HasPrefix(strings.ToUpper(strings.TrimSpace(device.Maker)), "ASUS") {
		return "MyASUS, or in the NVIDIA app"
	}
	return "the tool of the maker of the device, or in the NVIDIA app"
}

// memoryPagefile checks the page file against the memory share. Windows
// charges the allocations of the GPU to the commit limit, RAM plus page
// file, so the page file needs an initial size of at least the share, or
// loads fail while the GPU has free memory (FN-07). It reads the settings,
// which Windows applies at its next start. It changes nothing: the finding
// gives the steps.
func memoryPagefile(profile *profileSource) Check {
	return Check{
		ID: "memory.pagefile", Title: "The page file holds the GPU share", Group: GroupMemory,
		Run: func(ctx context.Context) Result {
			p, err := profile.get(ctx)
			if skip, skipped := onlyOnSpark(p, err); skipped {
				return skip
			}
			share := p.GPU.MemoryShareBytes
			needMB := (share + bytesPerMB - 1) / bytesPerMB
			why := "Windows counts the memory of the GPU against its commit limit: RAM plus page file. " +
				"A page file that starts smaller than the GPU share makes a load fail while the GPU still has free memory. " +
				pagefileSteps(needMB)
			evidence := []apitypes.DoctorEvidence{
				{Label: "GPU share", Value: sizeText(share)},
				{Label: "initial size needed", Value: fmt.Sprintf("%d MB", needMB)},
			}
			if p.PageFiles == nil {
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork could not read the page file settings.",
					Explanation: absentText(p.PageFilesAbsent) + " " + why, Evidence: evidence, FieldNote: "FN-07"}
			}
			var initial, maximum int64
			chosenByWindows := false
			for _, s := range p.PageFiles.Settings {
				if s.Size == nil {
					chosenByWindows = true
					continue
				}
				initial += s.Size.InitialBytes
				maximum += s.Size.MaximumBytes
			}
			evidence = append(evidence,
				apitypes.DoctorEvidence{Label: "page files set", Value: strconv.Itoa(len(p.PageFiles.Settings))},
				apitypes.DoctorEvidence{Label: "fixed initial size", Value: sizeText(initial)},
				apitypes.DoctorEvidence{Label: "fixed maximum size", Value: sizeText(maximum)},
				apitypes.DoctorEvidence{Label: "size chosen by Windows", Value: yesNo(chosenByWindows)},
				apitypes.DoctorEvidence{Label: "page files in use", Value: strconv.Itoa(len(p.PageFiles.Existing))},
			)
			r := Result{Evidence: evidence, Explanation: why, FieldNote: "FN-07"}
			switch {
			case len(p.PageFiles.Settings) == 0:
				r.Status, r.Summary = apitypes.DoctorFail, "Windows is set to run without a page file."
			case initial >= share:
				r.Status = apitypes.DoctorOK
				r.Summary = fmt.Sprintf("The page file starts at %s, which holds the GPU share of %s.", sizeText(initial), sizeText(share))
				r.Explanation = "Windows applies the page file settings when it starts, so a change since the last start is not in use yet."
			case chosenByWindows:
				r.Status, r.Summary = apitypes.DoctorWarn, "Windows chooses the size of the page file, so it can start smaller than the GPU share."
			default:
				r.Status = apitypes.DoctorFail
				r.Summary = fmt.Sprintf("The page file starts at %s, less than the GPU share of %s.", sizeText(initial), sizeText(share))
			}
			return r
		},
	}
}

// pagefileSteps gives the steps that set the page file to the initial size
// that the share needs. Spork does not change the page file itself.
func pagefileSteps(needMB int64) string {
	return fmt.Sprintf("To change it, open System Properties (run sysdm.cpl) and choose Advanced, then Settings under Performance, then Advanced, then Change under Virtual memory. "+
		"Clear \"Automatically manage paging file size for all drives\", choose the system drive, choose Custom size, and set the initial size and the maximum size to at least %d MB. "+
		"Choose Set and OK, then restart Windows.", needMB)
}

// wsl2RAMSentence replaces the last sentence of the explanation of Linux under
// WSL2. Linux takes its RAM from Windows, so the words say where the RAM goes.
const wsl2RAMSentence = "Linux takes this RAM from Windows, and its file cache counts too. Spork cannot see how much RAM Windows has free."

// linuxHeadroom reports the free RAM and the swap of a Linux system. It gives
// information only, except in two cases. With the overcommit mode 2 the kernel
// refuses memory above the commit limit, so a charge at the limit makes a
// load fail, and the check warns. The mode must be read as 2 for that. On an
// RTX Spark under WSL2 with no memory limit on Spork, a buffer that Basalt
// locks at this size can take the RAM that Windows needs, and the check warns
// too (D1573-5). The commit rows appear only when the system enforces its
// limit. p is the machine profile, or nil when it could not be read.
func linuxHeadroom(status winsys.MemoryStatus, p *machine.Profile) Result {
	lin := status.Linux
	available := clampBytes(status.PhysicalAvailableBytes)
	swapFree := clampBytes(lin.SwapFreeBytes)
	evidence := []apitypes.DoctorEvidence{
		{Label: "available RAM", Value: sizeText(available)},
		{Label: "total RAM", Value: sizeText(clampBytes(status.PhysicalTotalBytes))},
		{Label: "swap free", Value: sizeText(swapFree)},
		{Label: "swap size", Value: sizeText(clampBytes(lin.SwapTotalBytes))},
		{Label: "memory limit of Spork", Value: limitText(lin)},
	}
	wsl2 := p != nil && p.Linux != nil && p.Linux.WSL2
	sparkWSL2 := p != nil && p.Verdict.Kind == machine.VerdictSparkWSL2
	explanation := "An engine needs free RAM even when every weight is on the GPU. " +
		"Close programs that hold much RAM before a load. "
	if wsl2 {
		explanation += wsl2RAMSentence
	} else {
		explanation += "Under WSL2 these numbers are those of the virtual machine, and the host can have less."
	}
	r := Result{
		Status:      apitypes.DoctorInfo,
		Summary:     fmt.Sprintf("Linux has %s of RAM available and %s of swap free.", sizeText(available), sizeText(swapFree)),
		Explanation: explanation,
		Evidence:    evidence,
		FieldNote:   "FN-78",
	}
	if lin.CommitEnforced {
		r.Evidence = append(r.Evidence,
			apitypes.DoctorEvidence{Label: "commit charge", Value: sizeText(clampBytes(status.CommitChargeBytes))},
			apitypes.DoctorEvidence{Label: "commit limit", Value: sizeText(clampBytes(status.CommitLimitBytes))},
		)
	}
	if lin.CommitStrict && status.CommitChargeBytes >= status.CommitLimitBytes {
		r.Status = apitypes.DoctorWarn
		r.Summary = "Linux cannot commit more memory now, so a load fails."
		r.Explanation = "The system refuses memory above its commit limit, because vm.overcommit_memory is 2. " +
			"Close programs that hold much memory, then run the doctor again. " + r.Explanation
	}
	if !sparkWSL2 {
		return r
	}
	pin := status.PhysicalTotalBytes * basaltPinPercent / 100
	most := min(pin, status.PhysicalAvailableBytes)
	if lin.LimitRead && lin.LimitBytes > 0 {
		// The limit of the unit bounds the buffer too, through the memory that the
		// unit can still take.
		most = min(most, lin.LimitBytes, lin.LimitAvailableBytes)
	}
	r.Evidence = append(r.Evidence, apitypes.DoctorEvidence{Label: "most that Basalt locks by itself",
		Value: "up to " + sizeText(clampBytes(most))})
	// The strict-commit warning comes first and hides this one: its status is
	// already a warning here.
	if r.Status == apitypes.DoctorInfo && lin.LimitRead && lin.LimitBytes == 0 && pin >= wsl2PinWarnBytes {
		r.Status = apitypes.DoctorWarn
		r.Summary = "Basalt can take more RAM than Windows can spare."
		r.Explanation = fmt.Sprintf("Linux reports %s of RAM, and Spork has no memory limit. "+
			"Without the setting resident-budget-gib, Basalt locks up to %s of it in one buffer, and a load needs more RAM beside that. "+
			"On an RTX Spark, a trial stopped a load with an 8.77 GiB buffer while the free RAM of Windows fell. 4,079 MiB was left. "+
			"To lower the RAM, set resident-budget-gib in the launch settings of the model, "+
			"or set a lower memory value in .wslconfig on Windows, or set MemoryMax on the systemd unit that runs Spork. "+
			"Spork sets none of these. Doctor does not read the launch settings, so this warning stays after you set resident-budget-gib.", sizeText(clampBytes(status.PhysicalTotalBytes)), sizeText(clampBytes(pin)))
		r.FieldNote = "FN-88"
	}
	return r
}

// limitText gives the memory limit of the control group of Spork for the
// evidence: its size, none, or not read.
func limitText(lin *winsys.LinuxMemory) string {
	switch {
	case !lin.LimitRead:
		return "not read"
	case lin.LimitBytes == 0:
		return "none"
	default:
		return sizeText(clampBytes(lin.LimitBytes))
	}
}

// memoryHeadroom reports the free RAM and the free commit of the system now.
// On Linux it reports the free RAM and the swap instead: see linuxHeadroom.
// An engine needs free Windows RAM even when every weight is on the GPU
// (FN-09). The field notes give no number for that floor, so the check
// gives the values as information. It warns only when Windows cannot commit
// more memory at all, because then every load fails. linux says that the
// system is Linux, so the words name Linux.
func memoryHeadroom(profile *profileSource, read func() (winsys.MemoryStatus, error), linux bool) Check {
	system := "Windows"
	if linux {
		system = "Linux"
	}
	return Check{
		ID: "memory.headroom", Title: "The system has free memory for an engine", Group: GroupMemory,
		Run: func(ctx context.Context) Result {
			if read == nil {
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork has no reader of the memory of " + system + ", so it cannot tell.",
					Explanation: "This is a fault in Spork."}
			}
			status, err := read()
			switch {
			case errors.Is(err, winsys.ErrUnsupported) && linux:
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork cannot read the memory counters of this system."}
			case errors.Is(err, winsys.ErrUnsupported):
				return Result{Status: apitypes.DoctorInfo, Summary: "This check reads the memory of Windows, and this system is not Windows."}
			case err != nil:
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork could not read the memory of " + system + ".",
					Explanation: "Run the doctor again in a moment.",
					Evidence:    []apitypes.DoctorEvidence{{Label: "error", Value: err.Error()}}}
			}
			if status.Linux != nil {
				// A profile that cannot be read leaves out the WSL2 facts, and the
				// check gives the words that it gave before.
				p, perr := profile.get(ctx)
				if perr != nil {
					p = machine.Profile{}
				}
				return linuxHeadroom(status, &p)
			}
			if linux {
				// Linux memory always has the Linux facts. A status without them
				// cannot tell the free commit of the system, so it is not read.
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork could not read the memory of Linux.",
					Explanation: "Run the doctor again in a moment."}
			}
			var commitFree uint64
			if status.CommitLimitBytes > status.CommitChargeBytes {
				commitFree = status.CommitLimitBytes - status.CommitChargeBytes
			}
			available := clampBytes(status.PhysicalAvailableBytes)
			r := Result{FieldNote: "FN-09",
				Explanation: "An engine needs free Windows RAM even when every weight is on the GPU: with too little, prompt processing slows down many times. " +
					"Close programs that hold much RAM before a load. " +
					"Windows also counts the memory of the GPU against the commit limit, so a load needs free commit for what it puts on the GPU.",
				Evidence: []apitypes.DoctorEvidence{
					{Label: "available RAM", Value: sizeText(available)},
					{Label: "RAM that Windows sees", Value: sizeText(clampBytes(status.PhysicalTotalBytes))},
					{Label: "commit charge", Value: sizeText(clampBytes(status.CommitChargeBytes))},
					{Label: "commit limit", Value: sizeText(clampBytes(status.CommitLimitBytes))},
					{Label: "commit free", Value: sizeText(clampBytes(commitFree))},
				}}
			if commitFree == 0 {
				r.Status, r.Summary = apitypes.DoctorWarn, "Windows cannot commit more memory now, so a load fails."
				return r
			}
			r.Status = apitypes.DoctorInfo
			r.Summary = fmt.Sprintf("Windows has %s of RAM available and %s of commit free.", sizeText(available), sizeText(clampBytes(commitFree)))
			return r
		},
	}
}

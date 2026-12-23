package doctor

import "github.com/bambash/spork/internal/machine"

// basaltPlatformGuide is the page of Basalt that names its needs. It is
// pinned to the release that the rules of Linux were read from.
const basaltPlatformGuide = "https://github.com/jesdga95/basalt/blob/v0.10.0/docs/platforms.md"

// linuxInstallGuide lists what Basalt needs on Linux.
const linuxInstallGuide = "https://github.com/bambash/spork/blob/main/docs/guide/install.md#linux-and-wsl2"

// onRTXLinux reports whether the profile shows Linux on x86-64 with an NVIDIA
// RTX GPU. The checks of Linux read the driver only then.
func onRTXLinux(p machine.Profile) bool {
	return p.Verdict.Kind == machine.VerdictRTXLinux && p.GPU != nil
}

// basaltArch returns the processor architecture whose Basalt archive this
// Linux system takes, and false when Spork has no rules for the system.
func basaltArch(p machine.Profile) (string, bool) {
	switch {
	case p.GPU == nil:
		return "", false
	case p.Verdict.Kind == machine.VerdictRTXLinux:
		return machine.ArchAMD64, true
	case p.Verdict.Kind == machine.VerdictSparkWSL2:
		return machine.ArchARM64, true
	}
	return "", false
}

// underWSL2 reports whether the profile shows WSL2, from the Linux part of
// the profile. known is false when the profile has no Linux part. An unknown
// state reads as not WSL2.
func underWSL2(p machine.Profile) (wsl2, known bool) {
	if p.Linux == nil {
		return false, false
	}
	return p.Linux.WSL2, true
}

// wsl2Text is the evidence value of the WSL2 state: "yes", "no" or "not read".
func wsl2Text(wsl2, known bool) string {
	if !known {
		return "not read"
	}
	return yesNo(wsl2)
}
